package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/stageguard"
)

const createCommand = "create"

// createJob is one parsed create: a creatable role.
type createJob struct {
	role   string
	dryRun bool
}

// creatableRoles names the roles create accepts.
func creatableRoles() []string {
	var roles []string
	for _, role := range stageguard.Roles() {
		if acct, _ := stageguard.AccountFor(role); acct.Creatable {
			roles = append(roles, role)
		}
	}
	return roles
}

func parseCreate(args []string, stderr io.Writer) (createJob, error) {
	fs := flag.NewFlagSet("stage-sign-in-link "+createCommand, flag.ContinueOnError)
	fs.SetOutput(stderr)
	role := fs.String("role", "", "the test account to create: "+strings.Join(creatableRoles(), ", "))
	dryRun := writeModeFlags(fs)
	if err := parseNoPositionals(fs, args); err != nil {
		return createJob{}, err
	}
	acct, err := stageguard.AccountFor(*role)
	if err != nil {
		return createJob{}, err
	}
	if !acct.Creatable {
		return createJob{}, fmt.Errorf("refusing: create makes only the %s accounts; the %s account is not made by a command",
			strings.Join(creatableRoles(), " and "), *role)
	}
	j := createJob{role: *role}
	j.dryRun, err = dryRun()
	return j, err
}

func runCreate(args []string, stdout, stderr io.Writer, env environment, secrets *[]string) error {
	j, err := parseCreate(args, stderr)
	if err != nil {
		return err
	}
	stage, err := resolveStage(env, stdout, secrets)
	if err != nil {
		return err
	}
	// The API the sign-up goes to must be the one stage's backend says it is
	// served at, as well as the constant the registrar is built with.
	if origin := stage.APIOrigin(); origin != stageguard.StageAPIOrigin {
		return fmt.Errorf("refusing: the stage backend resolves its API origin to %q, not %s", origin, stageguard.StageAPIOrigin)
	}
	conn, err := env.openDatabase(stage.Target.DatabaseURL)
	if err != nil {
		return err
	}
	defer stageguard.CloseDatabase(conn)
	return create(conn, stdout, j, env.register, secrets)
}

// create brings role's account to the state its role requires, writing
// nothing when it is already there:
//   - no account: register one through stage's own sign-up, which leaves the
//     address unverified and sends the product's verification email;
//   - the unverified role's account with a verified address: set
//     email_verified back to false, in one guarded single-row update (no
//     product path un-verifies an address);
//   - an account awaiting verification for a verified role: report it; the
//     address is verified by following the product's email, never here.
//
// The address is added to secrets, so no error can print it. It is the run
// below the stage checks, so tests drive it against a local database.
func create(conn *gorm.DB, out io.Writer, j createJob, register registrar, secrets *[]string) error {
	acct, err := stageguard.AccountFor(j.role)
	if err != nil || !acct.Creatable {
		return fmt.Errorf("refusing: %s is not a role create makes", j.role)
	}
	mode := "CONFIRMED"
	if j.dryRun {
		mode = "DRY RUN (read-only transaction; add --confirm to write)"
	}
	note(out, "%s role=%s tag=%s@, %s\n", createCommand, j.role, acct.Tag, mode)

	var registerAddress string
	err = inTransaction(conn, j.dryRun, func(tx *gorm.DB) error {
		account, address, err := stageguard.FindAccount(tx, j.role)
		if err != nil {
			return err
		}
		*secrets = append(*secrets, address)
		if account == nil {
			if j.dryRun {
				note(out, "Would register: no %s account exists; it would be signed up through %s/auth/register, and stage would email its verification link to the %s@ address.\n",
					j.role, stageguard.StageAPIOrigin, acct.Tag)
				return nil
			}
			registerAddress = address
			return nil
		}
		describeAccount(out, j.role, account)
		return converge(tx, out, j, acct, account)
	})
	if err != nil || registerAddress == "" {
		return err
	}

	note(out, "Registering the %s account through %s/auth/register.\n", j.role, stageguard.StageAPIOrigin)
	if err := register(registerAddress); err != nil {
		return err
	}
	return inTransaction(conn, true, func(tx *gorm.DB) error {
		account, _, err := stageguard.FindAccount(tx, j.role)
		if err != nil {
			return err
		}
		if account == nil {
			return errors.New("sign-up answered success, but no account has the address")
		}
		describeAccount(out, j.role, account)
		if account.EmailVerified || !account.CanSignIn() {
			return fmt.Errorf("account %d was registered but is not unverified and usable as a new sign-up should be", account.ID)
		}
		note(out, "Registered. %s\n", nextStep(j.role, acct, account))
		return nil
	})
}

// converge handles an account that exists. It writes only to restore the
// unverified role's state.
func converge(tx *gorm.DB, out io.Writer, j createJob, acct stageguard.TestAccount, account *authm.User) error {
	if !account.CanSignIn() {
		return fmt.Errorf("refusing: account %d may not sign in (inactive or deleted), and create does not reopen accounts", account.ID)
	}
	if acct.Verified || !account.EmailVerified {
		note(out, "No changes: %s\n", nextStep(j.role, acct, account))
		return nil
	}
	if j.dryRun {
		note(out, "Would restore: set email_verified=false on account %d (role=%s); nothing written.\n", account.ID, j.role)
		return nil
	}
	res := tx.Exec(`UPDATE users SET email_verified = false, updated_at = NOW()
		WHERE id = ? AND email_verified AND NOT is_admin AND `+authm.EmailIdentityWhere,
		account.ID, *account.Email)
	if res.Error != nil {
		return fmt.Errorf("restore account %d to unverified: %w", account.ID, res.Error)
	}
	if res.RowsAffected != 1 {
		return fmt.Errorf("restore account %d to unverified: %d rows matched the guarded update, not 1", account.ID, res.RowsAffected)
	}
	note(out, "Restored: account %d (role=%s) now has email_verified=false.\n", account.ID, j.role)
	return nil
}

// nextStep says where role's account stands once create has nothing more to
// do.
func nextStep(role string, acct stageguard.TestAccount, account *authm.User) string {
	switch {
	case account.EmailVerified == acct.Verified:
		return fmt.Sprintf("the %s account is in the state its role requires (email_verified=%t).", role, acct.Verified)
	case acct.Verified:
		return fmt.Sprintf("the %s account's address is not verified yet. Verify it by following the verification email stage sent to the %s@ address (psy-stage-verify skill, Stage email); this command never verifies an address.", role, acct.Tag)
	default:
		return fmt.Sprintf("the %s account's address is verified; run %s to restore it.", role, stageguard.RestoreCommand(role))
	}
}
