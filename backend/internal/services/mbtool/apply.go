package mbtool

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"psychic-homily-backend/internal/config"
)

// Connect opens the database that envFile names with open. The environment that
// the file names is in the process's own environment afterwards.
func Connect(envFile string, open func(*config.Config) error) error {
	if err := LoadNamedEnv(envFile, config.EnvDatabaseURL, config.EnvEnvironment); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	// Before connecting, whose error quotes a string it cannot parse.
	if _, err := pgconn.ParseConfig(cfg.Database.URL); err != nil {
		return fmt.Errorf("%s cannot be parsed", config.EnvDatabaseURL)
	}
	if err := open(cfg); err != nil {
		return fmt.Errorf("connect db: %w", err)
	}
	return nil
}

// ApplyOptions are the flags of a command that writes a reviewed plan with ApplyRun.
type ApplyOptions struct {
	EnvFile    string
	Confirm    bool
	ExpectPlan string
	RecordPath string
}

func (o *ApplyOptions) AddFlags(flags *flag.FlagSet) {
	flags.StringVar(&o.EnvFile, "env", "", "Required, dry run included: the .env file that names the database")
	flags.BoolVar(&o.Confirm, "confirm", false, "Write the plan (default: dry run only)")
	flags.StringVar(&o.ExpectPlan, "expect-plan", "", "With --confirm: the plan digest the reviewed dry run printed")
	flags.StringVar(&o.RecordPath, "record", "", "With --confirm: a NEW file that receives the changes")
}

// Check refuses flags that do not go together. It refuses a stray argument too:
// Go stops reading flags at the first, so those after it would be dropped
// without a word.
func (o ApplyOptions) Check(flags *flag.FlagSet) error {
	switch {
	case flags.NArg() > 0:
		return fmt.Errorf("unexpected argument %q; any flags after it were not read", flags.Arg(0))
	case o.EnvFile == "":
		return errors.New("--env is required, dry run included: the file that names the database")
	case o.Confirm && (o.ExpectPlan == "" || o.RecordPath == ""):
		return errors.New("--confirm needs --expect-plan <digest from the reviewed dry run> and --record <new file>")
	case !o.Confirm && (o.ExpectPlan != "" || o.RecordPath != ""):
		return errors.New("--expect-plan and --record go with --confirm; a dry run writes nothing")
	}
	return nil
}

// The kinds of plan.
const (
	// KindSave fills what is empty.
	KindSave = "save"
	// KindCorrect replaces values by a list.
	KindCorrect = "correct"
	// KindRepair takes back what came from a wrong match.
	KindRepair = "repair"
	// KindRemoval removes what a person reviewed, piece by piece.
	KindRemoval = "removal"
	KindUndo    = "undo"
)

// Plan is everything a confirmed run writes.
type Plan[C any] interface {
	// PlanKind is one of the kinds above.
	PlanKind() string
	// PlanChanges go into the record file.
	PlanChanges() []C
	Digest(target string) (string, error)
	// Write makes exactly the plan's changes, or returns an error for the caller
	// to roll back on.
	Write(tx *gorm.DB) error
}

// DigestOf names a plan against one database, so a plan reviewed on one cannot
// authorize writes on another. label begins it, for a person to read.
func DigestOf(label, target string, plan any) (string, error) {
	doc, err := json.Marshal(struct {
		Target string
		Plan   any
	}{target, plan})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(doc)
	return fmt.Sprintf("%s-%s", label, hex.EncodeToString(sum[:8])), nil
}

// ApplyRun is one run of a command that writes a reviewed plan.
type ApplyRun[C any, P Plan[C]] struct {
	Title, Target, Intro string
	// Lock keeps other writers from what the plan reads besides the artists table.
	// Only a confirmed run calls it, before the artists are locked: the API locks a
	// release before it writes to its artists, and the opposite order could
	// deadlock with it. It can be nil.
	Lock func(tx *gorm.DB) error
	// Make reads the database and plans. A confirmed run calls it again once it
	// has the lock.
	Make func(tx *gorm.DB) (P, error)
	// Print lists the plan. It runs with the lock held.
	Print func(out *bytes.Buffer, p P)
	// Preview prints the plan and what else a dry run says about it.
	Preview func(out *bytes.Buffer, tx *gorm.DB, p P) error
	// Prepare, when set, fills in what only a confirmed run has, such as the ids of
	// new rows. It runs after the digest was compared and before the record is
	// written.
	Prepare func(tx *gorm.DB, p P) (P, error)
}

// QuietSession gives a handle that logs nothing. The configured logger prints a
// slow or failed statement whole, with every artist in it, and to the output,
// where a slow reader would hold it up.
func QuietSession(ctx context.Context, database *gorm.DB) *gorm.DB {
	return database.WithContext(ctx).Session(&gorm.Session{Logger: gormlogger.Discard})
}

// Run prints the plan and, on confirm, writes it. An error before the commit
// means nothing was written.
func (a ApplyRun[C, P]) Run(database *gorm.DB, opts ApplyOptions, w io.Writer) error {
	// The plan is printed after the transaction, so that a slow reader of the
	// output cannot hold the lock.
	var out bytes.Buffer
	mode, run := "DRY RUN", a.dryRun
	if opts.Confirm {
		mode, run = "LIVE", a.confirm
	}
	fmt.Fprintf(&out, "=== %s (%s) ===\nTarget: %s\n%s\n", a.Title, mode, a.Target, a.Intro)
	err := run(database, opts, &out)
	_, printErr := w.Write(out.Bytes())
	return errors.Join(err, printErr)
}

func (a ApplyRun[C, P]) plan(tx *gorm.DB) (p P, digest string, err error) {
	if p, err = a.Make(tx); err != nil {
		return p, "", err
	}
	digest, err = p.Digest(a.Target)
	return p, digest, err
}

func (a ApplyRun[C, P]) dryRun(database *gorm.DB, _ ApplyOptions, out *bytes.Buffer) error {
	return database.Transaction(func(tx *gorm.DB) error {
		p, digest, err := a.plan(tx)
		if err != nil {
			return err
		}
		if err := a.Preview(out, tx, p); err != nil {
			return err
		}
		fmt.Fprintf(out, "Plan digest: %s\n\nDRY RUN: nothing was written. To write exactly this plan, run the same command with\n  --confirm --expect-plan %s --record <new file>\n", digest, digest)
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

func (a ApplyRun[C, P]) confirm(database *gorm.DB, opts ApplyOptions, out *bytes.Buffer) error {
	var file *os.File
	defer func() {
		if file != nil {
			_ = file.Close()
		}
	}()
	// Set once every statement succeeded, so an error after it came from the
	// COMMIT, whose outcome a lost connection leaves unknown.
	committing := false
	err := database.Transaction(func(tx *gorm.DB) error {
		if err := SetWriteTimeouts(tx); err != nil {
			return err
		}
		if a.Lock != nil {
			if err := a.Lock(tx); err != nil {
				return err
			}
		}
		if err := LockArtists(tx); err != nil {
			return err
		}
		p, digest, err := a.plan(tx)
		if err != nil {
			return err
		}
		a.Print(out, p)
		if digest != opts.ExpectPlan {
			return fmt.Errorf("the plan is now %s, not the reviewed %s", digest, opts.ExpectPlan)
		}
		if len(p.PlanChanges()) == 0 {
			return errors.New("the plan changes nothing")
		}
		if a.Prepare != nil {
			if p, err = a.Prepare(tx, p); err != nil {
				return err
			}
		}
		if file, err = os.OpenFile(opts.RecordPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil {
			return fmt.Errorf("record file: %w", err)
		}
		if err := appendLine(file, Record[C]{Kind: p.PlanKind(), Target: a.Target, Plan: digest, Changes: p.PlanChanges()}); err != nil {
			return err
		}
		if err := p.Write(tx); err != nil {
			return err
		}
		committing = true
		return nil
	})
	switch {
	case err != nil && committing:
		return fmt.Errorf("the commit failed and may or may not have been applied; a dry run shows which: %w", err)
	case err != nil:
		return fmt.Errorf("not applied: %w", err)
	}
	fmt.Fprintf(out, "LIVE: committed. The changes are in %s\n", opts.RecordPath)
	if err := appendLine(file, completion{Applied: true}); err != nil {
		return fmt.Errorf("the changes ARE committed, but the record's last line was not written: %w", err)
	}
	return nil
}

// LockArtists closes the artists table to other writers until the transaction
// ends, while reads go on. Row locks would not keep another writer from giving a
// planned value to an artist outside the plan.
func LockArtists(tx *gorm.DB) error {
	if err := tx.Exec(`LOCK TABLE artists IN SHARE ROW EXCLUSIVE MODE`).Error; err != nil {
		return fmt.Errorf("locking the artists: %w", err)
	}
	return nil
}

// LockAlbumLabels closes the albums, the labels, the credits, what is between them and the
// artists to other writers. Plain reads go on.
//
// It waits for the first table only. The site writes these tables in more than one
// order, so a wait for one while others are held could deadlock with a request; it
// gives up instead, and can be run again.
//
// The site also takes an album or a label FOR UPDATE and writes it in a later
// statement. Only the stronger mode keeps that out, and without it the insert could
// wait for a request that waits for this lock.
func LockAlbumLabels(tx *gorm.DB) error {
	for _, sql := range []string{
		`LOCK TABLE releases IN EXCLUSIVE MODE`,
		`LOCK TABLE labels IN EXCLUSIVE MODE NOWAIT`,
		`LOCK TABLE artist_releases, release_labels, release_label_assertions, artists IN SHARE ROW EXCLUSIVE MODE NOWAIT`,
	} {
		if err := tx.Exec(sql).Error; err != nil {
			return fmt.Errorf("another writer, or the database's own cleanup, is at work on the albums, labels or artists; run the same command again: %w", err)
		}
	}
	return nil
}

// SetWriteTimeouts bounds how long the site's writers can be kept waiting: this
// gives up when it cannot get the lock soon, and the server ends the transaction
// when a statement runs away or this side stops talking.
func SetWriteTimeouts(tx *gorm.DB) error {
	if err := tx.Exec(`SELECT set_config('lock_timeout', '5s', true), set_config('statement_timeout', '15s', true),
		set_config('idle_in_transaction_session_timeout', '15s', true)`).Error; err != nil {
		return fmt.Errorf("setting the transaction's timeouts: %w", err)
	}
	return nil
}
