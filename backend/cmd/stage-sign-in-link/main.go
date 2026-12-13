// stage-sign-in-link manages the stage test accounts (internal/stageguard),
// so an agent can sign in on stage without anyone's real credentials:
//
//   - with no command, it mints a sign-in link for one account;
//   - revoke ends every session one account, or every account, holds;
//   - create registers a missing account a command may create (user2,
//     unverified) through stage's own sign-up, and puts the unverified
//     account back into its unverified state.
//
// It reads stage's signing key and database address from Railway at run time
// and keeps them in memory only. It refuses to run unless Railway describes
// stage and the database is not production's, and it acts only for the
// accounts stageguard accepts. revoke and create are dry runs unless
// --confirm is given. Nothing it prints names an address.
//
// The link is a credential until it expires (the backend's magic-link
// lifetime, at most 15 minutes). By default it goes to a mode-600 file named
// by --out, so it stays out of terminals and transcripts; --stdout prints it
// instead. Never paste it into a PR, ticket, comment or log.
//
// Run from backend/, where the Railway CLI is linked to the project:
//
//	go run ./cmd/stage-sign-in-link --role user --dry-run
//	go run ./cmd/stage-sign-in-link --role admin --out /path/to/link.txt
//	go run ./cmd/stage-sign-in-link --role user --stdout
//	go run ./cmd/stage-sign-in-link revoke --role user            # dry run
//	go run ./cmd/stage-sign-in-link revoke --all --confirm
//	go run ./cmd/stage-sign-in-link create --role unverified      # dry run
//	go run ./cmd/stage-sign-in-link create --role user2 --confirm
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/stageguard"
)

// environment is everything a run reaches outside the process, so tests can
// replace each part.
type environment struct {
	variables    stageguard.VariableSource
	openDatabase stageguard.DatabaseOpener
	register     registrar
	now          func() time.Time
}

func main() {
	env := environment{
		variables:    stageguard.RailwayVariables,
		openDatabase: stageguard.OpenDatabase,
		register:     stageRegistrar(registerClient()),
		now:          time.Now,
	}
	if err := run(os.Args[1:], os.Stdout, os.Stderr, env); err != nil {
		fmt.Fprintf(os.Stderr, "stage-sign-in-link: %v\n", err)
		os.Exit(1)
	}
}

// run returns errors with every secret it read replaced, so main can print
// them. A first argument that is not a flag names the command; flags alone
// mint a link.
func run(args []string, stdout, stderr io.Writer, env environment) (err error) {
	var secrets []string
	defer func() {
		if err != nil {
			err = errors.New(stageguard.Scrub(err.Error(), secrets))
		}
	}()

	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return runMint(args, stdout, stderr, env, &secrets)
	}
	switch args[0] {
	case createCommand:
		return runCreate(args[1:], stdout, stderr, env, &secrets)
	case revokeCommand:
		return runRevoke(args[1:], stdout, stderr, env, &secrets)
	}
	return fmt.Errorf("unknown command %q: use %s, %s, or flags alone to mint a sign-in link", args[0], createCommand, revokeCommand)
}

// openStage resolves and checks stage's target, prints it to w, runs check
// on it (nil for none), and only then opens stage's database. Every secret it
// read is added to secrets before an error can carry one. The caller closes
// the database.
func openStage(env environment, w io.Writer, secrets *[]string, check func(stageguard.Stage) error) (stageguard.Stage, *gorm.DB, error) {
	stage, err := stageguard.Resolve(env.variables)
	*secrets = append(*secrets, stage.Secrets()...)
	if err != nil {
		return stage, nil, err
	}
	note(w, "Target: %s\n", stage.Describe())
	if check != nil {
		if err := check(stage); err != nil {
			return stage, nil, err
		}
	}
	conn, err := env.openDatabase(stage.Target.DatabaseURL)
	return stage, conn, err
}

// roleList names the roles for a flag's help text.
func roleList() string {
	return strings.Join(stageguard.Roles(), ", ")
}

// writeModeFlags registers --confirm and --dry-run on fs, the stage-seed
// convention. The returned function, called after parsing, reports whether
// the run is a dry run: it is unless --confirm was given.
func writeModeFlags(fs *flag.FlagSet) func() (dryRun bool, err error) {
	confirm := fs.Bool("confirm", false, "write; without it the run only prints what it would change")
	dryRun := fs.Bool("dry-run", false, "print what would change and write nothing (the default)")
	return func() (bool, error) {
		if *confirm && *dryRun {
			return false, errors.New("choose one of --confirm and --dry-run")
		}
		return !*confirm, nil
	}
}

// modeLabel names a run's write mode in its first line of output.
func modeLabel(dryRun bool) string {
	if dryRun {
		return "DRY RUN (read-only transaction; add --confirm to write)"
	}
	return "CONFIRMED"
}

// parseNoPositionals parses args into fs and refuses anything left over.
func parseNoPositionals(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return nil
}

// inTransaction runs body in one transaction with bounded statement and lock
// waits. A read-only transaction (every dry run, and every read after a
// write) cannot write even by mistake. Lines body writes to its report reach
// out only once the transaction has committed, so the output never claims a
// write that rolled back.
func inTransaction(conn *gorm.DB, out io.Writer, readOnly bool, body func(tx *gorm.DB, report io.Writer) error) error {
	var report bytes.Buffer
	err := conn.Transaction(func(tx *gorm.DB) error {
		statements := []string{"SET LOCAL statement_timeout = '30s'", "SET LOCAL lock_timeout = '10s'"}
		if readOnly {
			statements = append([]string{"SET TRANSACTION READ ONLY"}, statements...)
		}
		for _, stmt := range statements {
			if err := tx.Exec(stmt).Error; err != nil {
				return fmt.Errorf("%s: %w", stmt, err)
			}
		}
		return body(tx, &report)
	})
	if err != nil {
		return err
	}
	_, _ = report.WriteTo(out)
	return nil
}

// describeAccount prints role's account by id, tag and state, never by
// address.
func describeAccount(w io.Writer, role string, account *authm.User) {
	acct, _ := stageguard.AccountFor(role)
	note(w, "Account: role=%s id=%d tag=%s@ is_admin=%t email_verified=%t\n",
		role, account.ID, acct.Tag, account.IsAdmin, account.EmailVerified)
}

// note writes a progress line for the operator. A failed write has nowhere
// better to be reported, so it is ignored.
func note(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
