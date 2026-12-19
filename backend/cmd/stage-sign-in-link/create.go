package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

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
	var apiOrigin string
	checkAPI := func(s stageguard.Stage) (err error) {
		apiOrigin, err = s.APIOrigin()
		return err
	}
	_, conn, err := openStage(env, stdout, secrets, checkAPI)
	if err != nil {
		return err
	}
	defer stageguard.CloseDatabase(conn)
	return create(conn, stdout, j, env.register, apiOrigin, secrets)
}

// create brings role's account to the state its role requires, writing
// nothing when it is already there:
//   - no account: register one through the sign-up at apiOrigin, which
//     leaves the address unverified and sends the product's verification
//     email;
//   - the unverified role's account with a verified address: set
//     email_verified back to false, in one guarded single-row update (no
//     product path un-verifies an address);
//   - an account awaiting verification for a verified role: report it; the
//     address is verified by following the product's email, never here.
//
// The address is added to secrets, so no error can print it. It is the run
// below the stage checks, so tests drive it against a local database.
func create(conn *gorm.DB, out io.Writer, j createJob, register registrar, apiOrigin string, secrets *[]string) error {
	acct, err := stageguard.AccountFor(j.role)
	if err != nil || !acct.Creatable {
		return fmt.Errorf("refusing: %s is not a role create makes", j.role)
	}
	note(out, "%s role=%s tag=%s@, %s\n", createCommand, j.role, acct.Tag, modeLabel(j.dryRun))

	var registerAddress string
	err = inTransaction(conn, out, j.dryRun, func(tx *gorm.DB, report io.Writer) error {
		account, address, err := stageguard.FindManagedAccount(tx, j.role)
		if err != nil {
			return err
		}
		*secrets = append(*secrets, address)
		if account == nil {
			if j.dryRun {
				note(report, "Would register: no %s account exists; it would be signed up through %s/auth/register, and stage would email its verification link to the %s@ address.\n",
					j.role, apiOrigin, acct.Tag)
				return nil
			}
			registerAddress = address
			return nil
		}
		describeAccount(report, j.role, account)
		note(report, "Existing account: registered %s, not by this run. Use it only if its id and registered time match the record in the psy-stage-verify skill (The test accounts), or the owner says so.\n",
			account.CreatedAt.UTC().Format(time.RFC3339))
		return converge(tx, report, j, acct, account)
	})
	if err != nil || registerAddress == "" {
		return err
	}

	note(out, "Registering the %s account through %s/auth/register.\n", j.role, apiOrigin)
	// After a failed sign-up nobody can tell from here whether this run, or
	// someone signing up the same address at the same time, made an account,
	// so no failure from here on calls the account safe to use or verify.
	unsure := func(err error) error {
		return fmt.Errorf("%w; an account may now exist at the %s@ address, made by this run or by someone else: do not verify or use it, and tell the owner what create reports as a dry run",
			err, acct.Tag)
	}
	if err := register(apiOrigin, registerAddress); err != nil {
		if errors.Is(err, errAddressTaken) {
			return fmt.Errorf("refusing: someone else registered the %s@ address between this run's check and its sign-up; do not verify or use that account, and tell the owner", acct.Tag)
		}
		return unsure(err)
	}
	return inTransaction(conn, out, true, func(tx *gorm.DB, report io.Writer) error {
		account, _, err := stageguard.FindManagedAccount(tx, j.role)
		if err != nil {
			return unsure(err)
		}
		if account == nil {
			return unsure(errors.New("sign-up answered success, but no account has the address"))
		}
		describeAccount(report, j.role, account)
		if account.EmailVerified || !account.CanSignIn() {
			return fmt.Errorf("account %d was registered but is not unverified and usable as a new sign-up should be", account.ID)
		}
		if err := stageguard.CheckCommandMade(tx, j.role, account); err != nil {
			return err
		}
		note(report, "Registered by this run. %s\n", standing(j.role, acct, account, true))
		return nil
	})
}

// converge handles an account that exists. It writes only to restore the
// unverified role's state, and never for an account create could not have
// made (stageguard.CheckCommandMade).
func converge(tx *gorm.DB, out io.Writer, j createJob, acct stageguard.TestAccount, account *authm.User) error {
	if !account.CanSignIn() {
		return fmt.Errorf("refusing: account %d may not sign in (inactive or deleted), and create does not reopen accounts", account.ID)
	}
	if err := stageguard.CheckCommandMade(tx, j.role, account); err != nil {
		return err
	}
	if acct.Verified || !account.EmailVerified {
		note(out, "No changes. %s\n", standing(j.role, acct, account, false))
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

// standing says where role's account stands when create writes nothing for
// it: in its required state, or, for a verified role, awaiting the product's
// verification email. registeredNow is true only right after this run's own
// sign-up; an account this run did not register may be a stranger's, so it
// is never called safe to verify. It is never called for the unverified
// role's account with a verified address, which create restores.
func standing(role string, acct stageguard.TestAccount, account *authm.User, registeredNow bool) string {
	if account.EmailVerified == acct.Verified {
		return fmt.Sprintf("The %s account is in the state its role requires (email_verified=%t).", role, acct.Verified)
	}
	if registeredNow {
		return fmt.Sprintf("The %s account's address is not verified yet. Verify it by following the verification email stage just sent to the %s@ address (psy-stage-verify skill, The test accounts); this command never verifies an address.", role, acct.Tag)
	}
	return fmt.Sprintf("The %s account's address is not verified yet, and this run did not register it: %s.", role, stageguard.VerifyHint)
}
