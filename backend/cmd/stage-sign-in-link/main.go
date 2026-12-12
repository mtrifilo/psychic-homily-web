// stage-sign-in-link mints a sign-in link for one of the two stage test
// accounts, so an agent can sign in on stage without anyone's real
// credentials.
//
// It reads stage's signing key and database address from Railway at run time
// and keeps them in memory only. It refuses to run unless Railway describes
// stage and the database is not production's, and it mints only for the
// accounts stageguard.CheckAccount accepts.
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
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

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

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr, stageguard.RailwayVariables, stageguard.OpenDatabase); err != nil {
		fmt.Fprintf(os.Stderr, "stage-sign-in-link: %v\n", err)
		os.Exit(1)
	}
}

type options struct {
	role    string
	account stageguard.TestAccount
	out     string
	stdout  bool
	dryRun  bool
}

func parseOptions(args []string, stderr io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("stage-sign-in-link", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.role, "role", "", "test account to sign in as: user or admin")
	fs.StringVar(&o.out, "out", "", "file to write the link to, created or replaced with mode 600")
	fs.BoolVar(&o.stdout, "stdout", false, "print the link on stdout instead of writing --out")
	fs.BoolVar(&o.dryRun, "dry-run", false, "print the target and the account, mint nothing")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	account, err := stageguard.AccountFor(o.role)
	if err != nil {
		return o, err
	}
	o.account = account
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

// run returns errors with every secret it read replaced, so main can print
// them.
func run(args []string, stdout, stderr io.Writer, variables stageguard.VariableSource, openDatabase stageguard.DatabaseOpener) (err error) {
	var secrets []string
	defer func() {
		if err != nil {
			err = errors.New(stageguard.Scrub(err.Error(), secrets))
		}
	}()

	opts, err := parseOptions(args, stderr)
	if err != nil {
		return err
	}
	if contracts.MagicLinkTokenTTL > maxLinkLifetime {
		return fmt.Errorf("the backend's magic-link lifetime %s exceeds this tool's limit %s", contracts.MagicLinkTokenTTL, maxLinkLifetime)
	}

	stage, err := stageguard.Resolve(variables)
	secrets = append(secrets, stage.Secrets()...)
	if err != nil {
		return err
	}
	signingKey := stage.Backend[config.EnvJWTSecretKey]
	if signingKey == "" {
		return errors.New("refusing: the stage backend has no signing key")
	}
	note(stderr, "Target: %s\n", stage.Describe())

	conn, err := openDatabase(stage.Target.DatabaseURL)
	if err != nil {
		return err
	}
	defer stageguard.CloseDatabase(conn)
	user, anchor, err := stageguard.FindAccounts(conn, opts.role)
	if err != nil {
		return err
	}
	if err := stageguard.CheckAccount(opts.role, user, anchor); err != nil {
		return fmt.Errorf("refusing: %w", err)
	}
	note(stderr, "Account: role=%s id=%d tag=%s@ is_admin=%t email_verified=%t\n",
		opts.role, user.ID, opts.account.Tag, user.IsAdmin, user.EmailVerified)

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

// note writes a progress line for the operator. A failed write to stderr has
// nowhere better to be reported, so it is ignored.
func note(stderr io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(stderr, format, args...)
}

// mintLink mints a magic-link token with the backend's own minter and returns
// the stage frontend URL that signs it in with the moment it stops working.
// The claims and lifetime are those of the checkout the tool is built from,
// which must match the commit deployed on stage for the link to work. The
// token names no outbox row, so the link has no destination. user has passed
// stageguard.CheckAccount.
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
