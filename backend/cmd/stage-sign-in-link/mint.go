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

	hasKey := func(s stageguard.Stage) error {
		if s.SigningKey() == "" {
			return errors.New("refusing: the stage backend has no signing key")
		}
		return nil
	}
	stage, conn, err := openStage(env, stderr, secrets, hasKey)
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

	link, expires, err := mintLink(stage.SigningKey(), user)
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
