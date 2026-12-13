package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/stageguard"
)

const revokeCommand = "revoke"

// revokeJob is one parsed revoke: the roles whose sessions end.
type revokeJob struct {
	roles  []string
	all    bool
	dryRun bool
}

func parseRevoke(args []string, stderr io.Writer) (revokeJob, error) {
	fs := flag.NewFlagSet("stage-sign-in-link "+revokeCommand, flag.ContinueOnError)
	fs.SetOutput(stderr)
	role := fs.String("role", "", "the test account whose sessions end: "+roleList())
	all := fs.Bool("all", false, "end the sessions of every test account")
	dryRun := writeModeFlags(fs)
	if err := parseNoPositionals(fs, args); err != nil {
		return revokeJob{}, err
	}
	j := revokeJob{all: *all}
	switch {
	case *all && *role != "":
		return revokeJob{}, errors.New("choose one of --role and --all")
	case *all:
		j.roles = stageguard.Roles()
	default:
		if _, err := stageguard.AccountFor(*role); err != nil {
			return revokeJob{}, err
		}
		j.roles = []string{*role}
	}
	var err error
	j.dryRun, err = dryRun()
	return j, err
}

func runRevoke(args []string, stdout, stderr io.Writer, env environment, secrets *[]string) error {
	j, err := parseRevoke(args, stderr)
	if err != nil {
		return err
	}
	_, conn, err := openStage(env, stdout, secrets)
	if err != nil {
		return err
	}
	defer stageguard.CloseDatabase(conn)
	return revoke(conn, stdout, j, env.now())
}

// revoke ends every session each account of j holds, in one transaction,
// through shared.RevokeAllSessions. Every account is looked up and checked
// before any is written, so a refusal for one writes nothing. Under --all an
// account that does not exist yet is skipped; a named role that does not
// exist is a refusal. It is the run below the stage checks, so tests drive it
// against a local database.
func revoke(conn *gorm.DB, out io.Writer, j revokeJob, now time.Time) error {
	mode := "CONFIRMED"
	if j.dryRun {
		mode = "DRY RUN (read-only transaction; add --confirm to write)"
	}
	note(out, "%s, %s\n", revokeCommand, mode)
	return inTransaction(conn, j.dryRun, func(tx *gorm.DB) error {
		type target struct {
			role    string
			account *authm.User
		}
		var targets []target
		for _, role := range j.roles {
			account, _, err := stageguard.FindAccount(tx, role)
			if err != nil {
				return err
			}
			if account == nil {
				if !j.all {
					return fmt.Errorf("refusing: the %s test account does not exist, so it has no sessions to end", role)
				}
				note(out, "Skipped: role=%s has no account yet.\n", role)
				continue
			}
			targets = append(targets, target{role, account})
		}
		for _, t := range targets {
			if j.dryRun {
				note(out, "Would revoke: role=%s id=%d sessions_valid_after=%s\n", t.role, t.account.ID, instant(t.account.SessionsValidAfter))
				continue
			}
			if err := shared.RevokeAllSessions(tx, t.account, now); err != nil {
				return err
			}
			note(out, "Revoked: role=%s id=%d sessions_valid_after=%s\n", t.role, t.account.ID, instant(t.account.SessionsValidAfter))
		}
		if j.dryRun {
			note(out, "Accounts whose sessions would end: %d; nothing written.\n", len(targets))
		} else {
			note(out, "Accounts whose sessions ended: %d. A session minted from now on works.\n", len(targets))
		}
		return nil
	})
}

// instant prints a revocation instant in UTC, or "none" for an account never
// revoked.
func instant(t *time.Time) string {
	if t == nil {
		return "none"
	}
	return t.UTC().Format(time.RFC3339)
}
