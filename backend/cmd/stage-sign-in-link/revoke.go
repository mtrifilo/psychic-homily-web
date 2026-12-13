package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/contracts"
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
	_, conn, err := openStage(env, stdout, secrets, nil)
	if err != nil {
		return err
	}
	defer stageguard.CloseDatabase(conn)
	return revoke(conn, stdout, j, env.now())
}

// revoke ends every session each account of j holds, in one transaction,
// through shared.RevokeAllSessions, so a refusal or failure for any account
// writes nothing and prints none of its lines (inTransaction). Under --all an
// account that does not exist yet is skipped; a named role that does not
// exist is a refusal. It is the run below the stage checks, so tests drive it
// against a local database.
//
// It ends sessions only. A sign-in link minted before it still signs in until
// the link expires, and API tokens, calendar feeds, passkeys and connected
// providers are untouched; the closing lines say so, because revoke is the
// response to a leak.
func revoke(conn *gorm.DB, out io.Writer, j revokeJob, now time.Time) error {
	note(out, "%s, %s\n", revokeCommand, modeLabel(j.dryRun))
	return inTransaction(conn, out, j.dryRun, func(tx *gorm.DB, report io.Writer) error {
		ended := 0
		for _, role := range j.roles {
			account, _, err := stageguard.FindManagedAccount(tx, role)
			if err != nil {
				return err
			}
			if account == nil {
				if !j.all {
					return fmt.Errorf("refusing: the %s test account does not exist, so it has no sessions to end", role)
				}
				note(report, "Skipped: role=%s has no account yet.\n", role)
				continue
			}
			ended++
			if j.dryRun {
				note(report, "Would revoke: role=%s id=%d sessions_valid_after=%s\n", role, account.ID, instant(account.SessionsValidAfter))
				continue
			}
			if err := shared.RevokeAllSessions(tx, account, now); err != nil {
				return err
			}
			note(report, "Revoked: role=%s id=%d sessions_valid_after=%s\n", role, account.ID, instant(account.SessionsValidAfter))
		}
		if j.dryRun {
			note(report, "Accounts whose sessions would end: %d; nothing written.\n", ended)
			return nil
		}
		note(report, "Accounts whose sessions ended: %d. Sessions minted from now on work.\n", ended)
		note(report, "A sign-in link minted before now still signs in until it expires (by %s); if one may have leaked, run revoke again after that.\n",
			now.Add(contracts.MagicLinkTokenTTL).UTC().Format(time.RFC3339))
		note(report, "Untouched: API tokens, calendar feeds, passkeys and connected providers. A leaked session could have added one, so report any leak to the owner as well.\n")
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
