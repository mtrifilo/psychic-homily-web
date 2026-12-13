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
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
	authsvc "psychic-homily-backend/internal/services/auth"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/stageguard"
)

// maxLinkLifetime bounds the link. The token's own lifetime comes from the
// backend (contracts.MagicLinkTokenTTL) and cannot be shortened from here, so
// when that is longer than this the tool refuses rather than mint a
// longer-lived credential.
const maxLinkLifetime = 15 * time.Minute

// registerTimeout bounds the one sign-up request create makes.
const registerTimeout = 60 * time.Second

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
		register:     stageRegistrar(registerClient(), stageguard.StageAPIOrigin),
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

// resolveStage reads and checks stage's target and prints it to w. Every
// secret it read is added to secrets before an error can carry one.
func resolveStage(env environment, w io.Writer, secrets *[]string) (stageguard.Stage, error) {
	stage, err := stageguard.Resolve(env.variables)
	*secrets = append(*secrets, stage.Secrets()...)
	if err != nil {
		return stage, err
	}
	note(w, "Target: %s\n", stage.Describe())
	return stage, nil
}

// registerClient is the HTTP client of the one sign-up request create makes.
// A redirect is answered as it is rather than followed, so the sign-up body
// never goes to any host but stage's API, and it keeps no cookies, so the
// session the sign-up answers with is dropped.
func registerClient() *http.Client {
	return &http.Client{
		Timeout:       registerTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// openStage resolves stage and opens its database. The caller closes it.
func openStage(env environment, w io.Writer, secrets *[]string) (stageguard.Stage, *gorm.DB, error) {
	stage, err := resolveStage(env, w, secrets)
	if err != nil {
		return stage, nil, err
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
// waits. A dry run's transaction is read-only, so it cannot write even by
// mistake.
func inTransaction(conn *gorm.DB, dryRun bool, body func(tx *gorm.DB) error) error {
	return conn.Transaction(func(tx *gorm.DB) error {
		statements := []string{"SET LOCAL statement_timeout = '30s'", "SET LOCAL lock_timeout = '10s'"}
		if dryRun {
			statements = append([]string{"SET TRANSACTION READ ONLY"}, statements...)
		}
		for _, stmt := range statements {
			if err := tx.Exec(stmt).Error; err != nil {
				return fmt.Errorf("%s: %w", stmt, err)
			}
		}
		return body(tx)
	})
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

// ─── Minting a sign-in link (no command) ─────────────────────────────────────

type options struct {
	role   string
	out    string
	stdout bool
	dryRun bool
}

func parseOptions(args []string, stderr io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("stage-sign-in-link", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.role, "role", "", "test account to sign in as: "+roleList())
	fs.StringVar(&o.out, "out", "", "file to write the link to, created or replaced with mode 600")
	fs.BoolVar(&o.stdout, "stdout", false, "print the link on stdout instead of writing --out")
	fs.BoolVar(&o.dryRun, "dry-run", false, "print the target and the account, mint nothing")
	if err := parseNoPositionals(fs, args); err != nil {
		return o, err
	}
	if _, err := stageguard.AccountFor(o.role); err != nil {
		return o, err
	}
	return o, o.checkOutput()
}

// checkOutput refuses an unusable output choice before anything is read from
// Railway.
func (o options) checkOutput() error {
	if o.out != "" && o.stdout {
		return errors.New("choose one of --out and --stdout")
	}
	if !o.dryRun && o.out == "" && !o.stdout {
		return errors.New("--out <file> is required (or --stdout to print the link)")
	}
	// An absolute path keeps the link from landing in whatever directory the
	// tool runs in, which is a checkout where it could be committed.
	if o.out != "" && !filepath.IsAbs(o.out) {
		return fmt.Errorf("--out must be an absolute path, got %q", o.out)
	}
	return nil
}

// runMint writes its progress to stderr: stdout carries the link under
// --stdout.
func runMint(args []string, stdout, stderr io.Writer, env environment, secrets *[]string) error {
	opts, err := parseOptions(args, stderr)
	if err != nil {
		return err
	}
	if contracts.MagicLinkTokenTTL > maxLinkLifetime {
		return fmt.Errorf("the backend's magic-link lifetime %s exceeds this tool's limit %s", contracts.MagicLinkTokenTTL, maxLinkLifetime)
	}

	stage, err := resolveStage(env, stderr, secrets)
	if err != nil {
		return err
	}
	signingKey := stage.SigningKey()
	if signingKey == "" {
		return errors.New("refusing: the stage backend has no signing key")
	}

	conn, err := env.openDatabase(stage.Target.DatabaseURL)
	if err != nil {
		return err
	}
	defer stageguard.CloseDatabase(conn)
	user, err := stageguard.ResolveAccount(conn, opts.role)
	if err != nil {
		return err
	}
	describeAccount(stderr, opts.role, user)

	if opts.dryRun {
		note(stderr, "Dry run: no link minted.\n")
		return nil
	}

	link, expires, err := mintLink(signingKey, user)
	if err != nil {
		return err
	}
	where := "stdout"
	if opts.stdout {
		if _, err := fmt.Fprintln(stdout, link); err != nil {
			return fmt.Errorf("print the link: %w", err)
		}
	} else {
		if err := writeLinkFile(opts.out, link); err != nil {
			return err
		}
		where = opts.out
	}
	note(stderr, "Wrote a sign-in link for the %s account to %s. It works until %s; do not paste it anywhere.\n",
		opts.role, where, expires.UTC().Format("15:04 MST"))
	return nil
}

// mintLink mints a magic-link token with the backend's own minter and returns
// the stage frontend URL that signs it in with the moment it stops working.
// The claims and lifetime are those of the checkout the tool is built from,
// which must match the commit deployed on stage for the link to work. The
// token names no outbox row, so the link has no destination. user has passed
// stageguard.ResolveAccount.
func mintLink(signingKey string, user *authm.User) (string, time.Time, error) {
	jwtService := authsvc.NewJWTService(nil, &config.Config{JWT: config.JWTConfig{SecretKey: signingKey}}, nil)
	expires := time.Now().Add(contracts.MagicLinkTokenTTL)
	token, err := jwtService.CreateMagicLinkToken(user.ID, *user.Email, 0)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("mint the link: %w", err)
	}
	return stageguard.StageFrontendURL + "/auth/magic-link?token=" + url.QueryEscape(token), expires, nil
}

// writeLinkFile writes link to path with mode 600, replacing a regular file
// but refusing a symlink or anything that is not a regular file. O_NONBLOCK
// keeps a FIFO from hanging the open. The chmod covers a file that already
// existed with a wider mode.
func writeLinkFile(path, link string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return fmt.Errorf("refusing: %s is not a regular file", path)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	if _, err := f.WriteString(link + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	return f.Close()
}
