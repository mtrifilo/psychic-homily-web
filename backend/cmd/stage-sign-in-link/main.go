// stage-sign-in-link mints a sign-in link for one of the two stage test
// accounts, so an agent can sign in on stage without anyone's real
// credentials.
//
// It reads stage's signing key and database address from Railway at run time
// and keeps them in memory only. It refuses to run unless Railway describes
// stage and the database is not production's, and it mints only for the
// accounts on the allowlist in guard.go (mayMintFor).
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
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
	authsvc "psychic-homily-backend/internal/services/auth"
	"psychic-homily-backend/internal/services/contracts"
)

// Railway service names in the stage environment. Service names differ
// between environments (passionate-art is the stage backend's generated name),
// so these are not reusable for any other environment.
const (
	backendService  = "passionate-art"
	databaseService = "Postgres"
)

// Variable names read from Railway that config does not name.
const (
	railwayEnvironmentNameVar = "RAILWAY_ENVIRONMENT_NAME"
	railwayPrivateDomainVar   = "RAILWAY_PRIVATE_DOMAIN"
	databasePublicURLVar      = "DATABASE_PUBLIC_URL"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr, railwayVariables, openStageDatabase); err != nil {
		fmt.Fprintf(os.Stderr, "stage-sign-in-link: %v\n", err)
		os.Exit(1)
	}
}

// variableSource returns one Railway service's variables in the stage
// environment.
type variableSource func(service string) (map[string]string, error)

// databaseOpener connects to the database at a URL checkTarget has accepted.
type databaseOpener func(databaseURL string) (*gorm.DB, error)

type options struct {
	role    string
	account testAccount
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
	account, err := accountFor(o.role)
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
func run(args []string, stdout, stderr io.Writer, variables variableSource, openDatabase databaseOpener) (err error) {
	var secrets []string
	defer func() {
		if err != nil {
			err = errors.New(scrub(err.Error(), secrets))
		}
	}()

	opts, err := parseOptions(args, stderr)
	if err != nil {
		return err
	}
	if contracts.MagicLinkTokenTTL > maxLinkLifetime {
		return fmt.Errorf("the backend's magic-link lifetime %s exceeds this tool's limit %s", contracts.MagicLinkTokenTTL, maxLinkLifetime)
	}

	backend, err := variables(backendService)
	if err != nil {
		return err
	}
	database, err := variables(databaseService)
	if err != nil {
		return err
	}
	signingKey := backend[config.EnvJWTSecretKey]
	databaseURL := database[databasePublicURLVar]
	backendDatabaseURL := backend[config.EnvDatabaseURL]
	secrets = append(secrets, signingKey)
	secrets = append(secrets, urlSecrets(databaseURL)...)
	secrets = append(secrets, urlSecrets(backendDatabaseURL)...)

	t := target{
		environment:                backend[config.EnvEnvironment],
		backendRailwayEnvironment:  backend[railwayEnvironmentNameVar],
		databaseRailwayEnvironment: database[railwayEnvironmentNameVar],
		frontendURL:                strings.TrimSuffix(backend[config.EnvFrontendURL], "/"),
		databaseURL:                databaseURL,
		backendDatabaseURL:         backendDatabaseURL,
		databasePrivateHost:        database[railwayPrivateDomainVar],
	}
	if err := checkTarget(t); err != nil {
		return fmt.Errorf("refusing: %w", err)
	}
	if signingKey == "" {
		return errors.New("refusing: the stage backend has no signing key")
	}
	note(stderr, "Target: ENVIRONMENT=%s railway=%s db=%s frontend=%s\n",
		t.environment, t.backendRailwayEnvironment, databaseHostPort(databaseURL), t.frontendURL)

	conn, err := openDatabase(databaseURL)
	if err != nil {
		return err
	}
	defer closeDatabase(conn)
	user, anchor, err := findAccounts(conn, opts.role)
	if err != nil {
		return err
	}
	if err := mayMintFor(opts.role, user, anchor); err != nil {
		return fmt.Errorf("refusing: %w", err)
	}
	note(stderr, "Account: role=%s id=%d tag=%s@ is_admin=%t email_verified=%t\n",
		opts.role, user.ID, opts.account.tag, user.IsAdmin, user.EmailVerified)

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

// closeDatabase releases the connection pool; nil is allowed for tests that
// stub the opener.
func closeDatabase(conn *gorm.DB) {
	if conn == nil {
		return
	}
	if sqlDB, err := conn.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

// railwayVariables reads one service's variables from the stage environment
// with the Railway CLI. The CLI's stdout carries secrets and is never
// included in an error.
func railwayVariables(service string) (map[string]string, error) {
	cmd := exec.Command("railway", "variables", "--json", "-s", service, "-e", railwayEnvironment)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("railway variables for %s in %s failed (run from backend/, where the CLI is linked): %w: %s",
			service, railwayEnvironment, err, strings.TrimSpace(stderr.String()))
	}
	var vars map[string]string
	if err := json.Unmarshal(out, &vars); err != nil {
		return nil, fmt.Errorf("railway variables for %s: output is not a JSON object of strings", service)
	}
	return vars, nil
}

// openStageDatabase connects with SQL logging off, so no query text reaches
// the terminal.
func openStageDatabase(databaseURL string) (*gorm.DB, error) {
	cfg := &config.Config{Database: config.DatabaseConfig{
		URL:             databaseURL,
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: time.Minute,
	}}
	if err := db.Connect(cfg); err != nil {
		return nil, fmt.Errorf("connect to the stage database at %s: %w", databaseHostPort(databaseURL), err)
	}
	return db.GetDB().Session(&gorm.Session{Logger: gormlogger.Default.LogMode(gormlogger.Silent)}), nil
}

// findAccounts returns role's account and the anchor it is pinned to (see
// anchorRole). The anchor is the one admin-flagged account carrying the admin
// tag, so a public sign-up with that tag can neither be chosen nor block the
// lookup. Role's account is then looked up by the exact address mayMintFor
// requires. No match and more than one match are both refusals: the tool
// never chooses between accounts. Soft-deleted rows are included, so
// mayMintFor refuses them instead of the lookup hiding them.
func findAccounts(conn *gorm.DB, role string) (account, anchor *authm.User, err error) {
	anchorTag := testAccounts[anchorRole].tag + "@"
	anchor, err = exactlyOne(conn.Where("strpos(lower(email), ?) > 0 AND is_admin", anchorTag),
		"admin-flagged account carrying the "+anchorTag+" tag")
	if err != nil {
		return nil, nil, err
	}
	if role == anchorRole {
		return anchor, anchor, nil
	}
	address, err := addressFor(role, anchor)
	if err != nil {
		return nil, nil, fmt.Errorf("refusing: %w", err)
	}
	account, err = exactlyOne(conn.Where(authm.EmailIdentityWhere, address),
		"account at the admin test account's mailbox with the "+testAccounts[role].tag+"@ tag")
	if err != nil {
		return nil, nil, err
	}
	return account, anchor, nil
}

// exactlyOne runs query against users and returns its only row; what names
// the row in a refusal.
func exactlyOne(query *gorm.DB, what string) (*authm.User, error) {
	var users []authm.User
	if err := query.Limit(2).Find(&users).Error; err != nil {
		return nil, fmt.Errorf("look up the %s: %w", what, err)
	}
	switch len(users) {
	case 0:
		return nil, fmt.Errorf("refusing: no stage %s", what)
	case 1:
		return &users[0], nil
	default:
		return nil, fmt.Errorf("refusing: more than one stage %s", what)
	}
}

// mintLink mints a magic-link token with the backend's own minter and returns
// the stage frontend URL that signs it in with the moment it stops working.
// The claims and lifetime are those of the checkout the tool is built from,
// which must match the commit deployed on stage for the link to work. The
// token names no outbox row, so the link has no destination. user has passed
// mayMintFor.
func mintLink(signingKey string, user *authm.User) (string, time.Time, error) {
	jwtService := authsvc.NewJWTService(nil, &config.Config{JWT: config.JWTConfig{SecretKey: signingKey}}, nil)
	expires := time.Now().Add(contracts.MagicLinkTokenTTL)
	token, err := jwtService.CreateMagicLinkToken(user.ID, *user.Email, 0)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("mint the link: %w", err)
	}
	return stageFrontendURL + "/auth/magic-link?token=" + url.QueryEscape(token), expires, nil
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

// urlSecrets returns a database URL and its password, the parts of it that
// must never be printed.
func urlSecrets(raw string) []string {
	secrets := []string{raw}
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		if password, ok := u.User.Password(); ok {
			secrets = append(secrets, password)
		}
	}
	return secrets
}

// scrub replaces every non-empty secret in msg.
func scrub(msg string, secrets []string) string {
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "<redacted>")
		}
	}
	return msg
}
