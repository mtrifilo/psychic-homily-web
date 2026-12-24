// Command cleanup-placeholder-artist takes "Various Artists" off the label
// rosters and radio plays that were linked to it by name.
//
// Usage:
//
//	go run ./cmd/cleanup-placeholder-artist --env <file>      # dry run (default): prints the plan and its digest
//	go run ./cmd/cleanup-placeholder-artist --env <file> --confirm \
//	    --expect-plan <digest> --record <new-file.jsonl>      # remove exactly the reviewed plan
//
// It writes to one artist, --artist-id, and only when that artist's name is
// "Various Artists". It never deletes an artist. Every other artist whose name
// is a placeholder (TBA, TBD, Untitled and the rest of the list in the catalog
// package) is listed with what it holds and is never written to.
//
// Left in place, and listed apart: plays an admin linked by hand (known from
// the audit log, whose writes are best effort, so a hand link with no audit row
// is not recognized), plays an admin linked to an artist that no longer exists
// (merged into this one, as a rule), and plays that neither a placeholder credit
// nor the artist's own MusicBrainz id explains.
//
// Every roster row goes: the source shown beside it is "editor" for a row a
// signed-in person added, and that includes the ph CLI, which resolved names.
//
// An unlinked play keeps its release link here and returns to 'unmatched', so
// the next rematch judges it again. Run --confirm only against a database whose
// backend already refuses placeholder names; an older one links the plays back.
//
// --confirm recomputes the plan with its rows locked and writes only when the
// digest equals --expect-plan, in one transaction. The removed rows go to
// --record, a new file, before the commit; its last line says "applied" once
// the commit succeeded.
//
// Links computed from the removed rows (shared label, radio co-occurrence) go
// away on the next scheduled derivation, not here.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/joho/godotenv"
	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
)

// defaultArtistID is production's "Various Artists". Other databases may hold
// another artist under that id; the name check refuses it there.
const defaultArtistID = 2727

type options struct {
	artistID   uint
	confirm    bool
	expectPlan string
	recordPath string
	target     string
}

// validate refuses a command line that names no complete run.
func (o options) validate() error {
	switch {
	case o.artistID == 0:
		return errors.New("--artist-id must name an artist")
	case o.confirm && (o.expectPlan == "" || o.recordPath == ""):
		return errors.New("--confirm needs --expect-plan <digest from the reviewed dry run> and --record <new file>")
	case !o.confirm && (o.expectPlan != "" || o.recordPath != ""):
		return errors.New("--expect-plan and --record go with --confirm; a dry run writes nothing")
	}
	return nil
}

func main() {
	var (
		opts    options
		envFile string
	)
	flag.UintVar(&opts.artistID, "artist-id", defaultArtistID, "The \"Various Artists\" artist to clean up")
	flag.BoolVar(&opts.confirm, "confirm", false, "Remove the planned rows (default: dry-run only)")
	flag.StringVar(&opts.expectPlan, "expect-plan", "", "With --confirm: the plan digest the reviewed dry run printed")
	flag.StringVar(&opts.recordPath, "record", "", "With --confirm: a NEW file that receives the removed rows")
	flag.StringVar(&envFile, "env", "", "Required, dry run included: the .env file that names the database")
	flag.Parse()

	if flag.NArg() > 0 {
		log.Fatalf("unexpected argument %q", flag.Arg(0))
	}
	if err := opts.validate(); err != nil {
		log.Fatal(err)
	}
	if err := loadNamedEnv(envFile); err != nil {
		log.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	// Before db.Connect, whose error quotes a string it cannot parse.
	address, err := databaseAddress(cfg.Database.URL)
	if err != nil {
		log.Fatal(err)
	}
	if err := db.Connect(cfg); err != nil {
		log.Fatalf("connect db: %v", err)
	}
	identity, err := databaseIdentity(db.GetDB())
	if err != nil {
		log.Fatal(err)
	}
	opts.target = fmt.Sprintf("ENVIRONMENT=%q db=%s, %s", os.Getenv(config.EnvEnvironment), address, identity)
	if err := run(db.GetDB(), opts, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// loadNamedEnv makes the --env file decide the database, over a DATABASE_URL
// already exported in the shell. A file that sets none is refused.
func loadNamedEnv(envFile string) error {
	if envFile == "" {
		return errors.New("--env is required, dry run included: the file that names the database")
	}
	values, err := godotenv.Read(envFile)
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return fmt.Errorf("read env file: %w", err)
		}
		// A parse error quotes the file, which holds credentials.
		return fmt.Errorf("env file %s could not be parsed", envFile)
	}
	if strings.TrimSpace(values["DATABASE_URL"]) == "" {
		return fmt.Errorf("env file %s sets no DATABASE_URL", envFile)
	}
	if err := godotenv.Overload(envFile); err != nil {
		return fmt.Errorf("env file %s could not be loaded", envFile)
	}
	return nil
}

// run prints the plan and, on confirm, applies it. An error before the commit
// means nothing was written.
func run(database *gorm.DB, opts options, w io.Writer) error {
	if err := opts.validate(); err != nil {
		return err
	}
	mode := "DRY RUN"
	if opts.confirm {
		mode = "LIVE"
	}
	say(w, "=== Clean up the placeholder artist (%s) ===\nTarget: %s\n\n", mode, opts.target)

	var record *os.File
	// Set once every statement succeeded, so an error after it came from the
	// COMMIT, whose outcome a lost connection leaves unknown.
	committing := false
	err := database.Transaction(func(tx *gorm.DB) error {
		// A dry run cannot write, and a confirmed run does not queue behind a
		// long job that holds these rows.
		setup := "SET TRANSACTION READ ONLY"
		if opts.confirm {
			setup = "SET LOCAL lock_timeout = '15s'"
		}
		if err := tx.Exec(setup).Error; err != nil {
			return err
		}

		plan, err := loadPlan(tx, opts.artistID, opts.confirm)
		if err != nil {
			return err
		}
		digest, err := plan.digest(opts.target)
		if err != nil {
			return err
		}
		all, err := loadHoldings(tx)
		if err != nil {
			return err
		}
		printPlan(w, plan, digest)
		printHoldings(w, plan.ArtistID, all)

		if !opts.confirm {
			say(w, "DRY RUN: nothing was written. To remove exactly this plan, re-run with\n")
			say(w, "  --confirm --expect-plan %s --record <new file>\n", digest)
			return nil
		}
		if digest != opts.expectPlan {
			return fmt.Errorf("the plan is now %s, not the reviewed %s", digest, opts.expectPlan)
		}
		if record, err = os.OpenFile(opts.recordPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil {
			return fmt.Errorf("record file: %w", err)
		}
		if err := writeRecord(record, map[string]any{
			"target": opts.target, "plan": digest, "artist_id": plan.ArtistID,
			"removed_artist_labels": plan.Rosters, "unlinked_radio_plays": plan.Plays,
		}); err != nil {
			return err
		}
		if err := applyPlan(tx, plan); err != nil {
			return err
		}
		committing = true
		return nil
	})
	if record != nil {
		defer func() { _ = record.Close() }()
	}
	if err != nil {
		if committing {
			return fmt.Errorf("the commit failed and may or may not have been applied; a dry run shows which: %w", err)
		}
		if opts.confirm {
			return fmt.Errorf("not applied: %w", err)
		}
		return err
	}
	if !opts.confirm {
		return nil
	}
	say(w, "LIVE: committed. The removed rows are in %s\n", opts.recordPath)
	if err := writeRecord(record, map[string]any{"applied": true}); err != nil {
		return fmt.Errorf("the cleanup IS committed, but the record's last line was not written: %w", err)
	}
	return nil
}

// writeRecord appends one JSON line and syncs it to disk.
func writeRecord(f *os.File, doc map[string]any) error {
	line, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("record file: %w", err)
	}
	return f.Sync()
}

func printPlan(w io.Writer, p cleanupPlan, digest string) {
	say(w, "Artist %d, %q. The artist itself stays.\n\n", p.ArtistID, clean(p.ArtistName))
	printRosters(w, "Roster rows to remove", p.Rosters)
	printPlays(w, "Play matches to remove", p.Plays)
	printPlays(w, "Play matches kept: an admin linked them by hand", p.HandPlays)
	printPlays(w, "Play matches kept: an admin linked them to an artist that no longer exists", p.RemovedHandPlays)
	printPlays(w, "Play matches kept: neither the credit nor its MusicBrainz id explains them", p.OtherPlays)
	say(w, "To remove: %d roster row(s), %d play match(es). %d of those plays also link a release; this command leaves that link.\n",
		len(p.Rosters), len(p.Plays), p.releaseLinks())
	if kept := len(p.HandPlays) + len(p.RemovedHandPlays) + len(p.OtherPlays); kept > 0 {
		say(w, "Kept: %d play match(es). They can keep radio links to this artist alive.\n", kept)
	}
	say(w, "Plan digest: %s\n\n", digest)
}

func printRosters(w io.Writer, title string, rows []rosterRow) {
	say(w, "%s: %d\n", title, len(rows))
	for _, r := range rows {
		created := "unknown"
		if r.CreatedAt != nil {
			created = r.CreatedAt.UTC().Format("2006-01-02")
		}
		say(w, "  label %d  %s  source=%s created=%s\n", r.LabelID, clean(r.LabelName), r.Source, created)
	}
	say(w, "\n")
}

func printPlays(w io.Writer, title string, rows []playRow) {
	say(w, "%s: %d\n", title, len(rows))
	for _, p := range rows {
		release := ""
		if p.ReleaseID != nil {
			release = fmt.Sprintf("  release=%d", *p.ReleaseID)
		}
		track := "(no title)"
		if p.TrackTitle != nil {
			track = clean(*p.TrackTitle)
		}
		say(w, "  play %d  %s  %s  %q / %s%s\n", p.PlayID, p.AirDate, clean(p.Station), clean(p.ArtistName), track, release)
	}
	say(w, "\n")
}

// printHoldings lists the target's holdings and, apart, those of the artists
// this command never writes to.
func printHoldings(w io.Writer, target uint, all []holdings) {
	line := func(h holdings) {
		say(w, "  artist %d  %q  slug=%s\n    shows=%d festivals=%d rosters=%d release_credits=%d plays=%d aliases=%d follows=%d\n    artist links: %s\n",
			h.ID, clean(h.Name), h.Slug, h.Shows, h.Festivals, h.Rosters, h.ReleaseCredits, h.Plays, h.Aliases, h.Follows, orNone(h.Links))
	}
	say(w, "What artist %d holds now:\n", target)
	others := 0
	for _, h := range all {
		if h.ID == target {
			line(h)
		} else {
			others++
		}
	}
	say(w, "\nOther artists named by a placeholder, listed only, never written: %d\n", others)
	for _, h := range all {
		if h.ID != target {
			line(h)
		}
	}
	say(w, "\n")
}

// databaseIdentity names the connected database as the server reports it: the
// database's oid and, when the role may read it, the cluster's system
// identifier. The digest contains it, so a plan reviewed on one database does
// not authorize writes on a restored dump reached through the same address. A
// physical copy keeps both identifiers.
func databaseIdentity(database *gorm.DB) (string, error) {
	var oid string
	if err := database.Raw(`SELECT oid::text FROM pg_database WHERE datname = current_database()`).Scan(&oid).Error; err != nil {
		return "", fmt.Errorf("read the database's oid: %w", err)
	}
	if oid == "" {
		return "", errors.New("the server reports no oid for the database")
	}
	var cluster string
	if err := database.Raw(`SELECT system_identifier::text FROM pg_control_system()`).Scan(&cluster).Error; err != nil || cluster == "" {
		cluster = "unknown"
	}
	return fmt.Sprintf("oid %s, cluster %s", oid, cluster), nil
}

// databaseAddress returns host:port/dbname as the driver resolves them from a
// connection string, in either form it accepts.
func databaseAddress(dsn string) (string, error) {
	parsed, err := pgconn.ParseConfig(dsn)
	if err != nil || parsed.Host == "" || parsed.Database == "" {
		// The driver's error may quote the string, which holds the password.
		return "", errors.New("DATABASE_URL names no host and database this command can identify")
	}
	return fmt.Sprintf("%s:%d/%s", parsed.Host, parsed.Port, parsed.Database), nil
}

// clean drops characters that could rewrite or reorder the report a person
// reads before confirming, and caps the length.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, s)
	if runes := []rune(s); len(runes) > 200 {
		return string(runes[:200]) + "..."
	}
	return s
}

func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}
