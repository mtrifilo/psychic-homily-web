// Command apply-musicbrainz-ids saves the MusicBrainz ids that a reviewed
// report of propose-musicbrainz-ids proposes, and can undo that.
//
// Usage:
//
//	# Dry run (default): prints the plan and its digest.
//	go run ./cmd/apply-musicbrainz-ids --env <file> --proposals <report.json> --dump <dir>
//	go run ./cmd/apply-musicbrainz-ids --env <file> --undo <record.jsonl>
//
//	# Write exactly the reviewed plan: the same command, and
//	    --confirm --expect-plan <digest> --record <new file.jsonl>
//
// It saves the proposals of tiers 1 and 2 with no evidence against them, and no
// other. It writes artists.musicbrainz_artist_id alone, and only where it is
// empty. An artist that is gone, renamed or has an id by now is skipped, and so
// is one whose proposed id, or an old id merged into it, another artist of ours
// has. --dump is the download the report was made from; it holds the old ids.
// The report must be as it was written: one with a verdict in its sample is
// refused, whatever the verdict says.
//
// The undo empties an id only where it is still the one saved.
//
// --confirm plans again with the artists table closed to other writers, and
// writes only when the digest equals --expect-plan, in one transaction. The
// changes go to --record before the commit; its last line says "applied" once
// the commit succeeded.
//
// It never contacts MusicBrainz, and does not call the hook that other writers
// of the column call, which can start a discography import. The server's own
// jobs read the column on their schedule:
//
//   - The radio import and the weekly rematch link plays that carry a saved id.
//     The undo leaves those links, and does not put back a play that a rematch
//     by label name moved here from another artist.
//   - The nightly relationship derivation asks MusicBrainz about every artist
//     with an id, unless DISABLE_MUSICBRAINZ_ARTIST_LINKS=1 or
//     DISABLE_RELATIONSHIP_DERIVATION=1.
//   - The discography and artist link sweeps ask MusicBrainz too, only with
//     ENABLE_ARTIST_DISCOGRAPHY_SWEEP=1 and ENABLE_ARTIST_LINKS_SWEEP=1.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/joho/godotenv"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"psychic-homily-backend/cmd/propose-musicbrainz-ids/proposals"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct {
	envFile string

	proposalsPath string
	dumpDir       string
	undoPath      string

	confirm    bool
	expectPlan string
	recordPath string
}

func parseOptions(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("apply-musicbrainz-ids", flag.ContinueOnError)
	flags.StringVar(&o.envFile, "env", "", "Required, dry run included: the .env file that names the database")
	flags.StringVar(&o.proposalsPath, "proposals", "", "The reviewed report of propose-musicbrainz-ids to save from")
	flags.StringVar(&o.dumpDir, "dump", "", "With --proposals: the unpacked MusicBrainz download the report was made from")
	flags.StringVar(&o.undoPath, "undo", "", "Instead of --proposals: the record of the save to undo")
	flags.BoolVar(&o.confirm, "confirm", false, "Write the plan (default: dry run only)")
	flags.StringVar(&o.expectPlan, "expect-plan", "", "With --confirm: the plan digest the reviewed dry run printed")
	flags.StringVar(&o.recordPath, "record", "", "With --confirm: a NEW file that receives the changes")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	switch {
	case flags.NArg() > 0:
		return options{}, fmt.Errorf("unexpected argument %q; any flags after it were not read", flags.Arg(0))
	case o.envFile == "":
		return options{}, errors.New("--env is required, dry run included: the file that names the database")
	case (o.proposalsPath == "") == (o.undoPath == ""):
		return options{}, errors.New("give either --proposals <report> or --undo <record>")
	case (o.proposalsPath == "") != (o.dumpDir == ""):
		return options{}, errors.New("--dump <directory> goes with --proposals, and --proposals needs it")
	case o.confirm && (o.expectPlan == "" || o.recordPath == ""):
		return options{}, errors.New("--confirm needs --expect-plan <digest from the reviewed dry run> and --record <new file>")
	case !o.confirm && (o.expectPlan != "" || o.recordPath != ""):
		return options{}, errors.New("--expect-plan and --record go with --confirm; a dry run writes nothing")
	}
	return o, nil
}

func main() {
	opts, err := parseOptions(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		log.Fatal(err)
	}
	if err := loadNamedEnv(opts.envFile); err != nil {
		log.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	// Before db.Connect, whose error quotes a string it cannot parse.
	if _, err := pgconn.ParseConfig(cfg.Database.URL); err != nil {
		log.Fatalf("%s cannot be parsed", config.EnvDatabaseURL)
	}
	if err := db.Connect(cfg); err != nil {
		log.Fatalf("connect db: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, db.GetDB(), os.Getenv(config.EnvEnvironment), opts, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// loadNamedEnv makes the --env file decide the database and the name of its
// environment, over values already exported in the shell. A file that sets only
// one of them is refused, since the other could then name another place.
func loadNamedEnv(envFile string) error {
	values, err := godotenv.Read(envFile)
	if err != nil {
		// The parser's error quotes the line, which may hold a secret.
		return fmt.Errorf("env file %s could not be read or parsed", envFile)
	}
	for _, key := range []string{config.EnvDatabaseURL, config.EnvEnvironment} {
		if strings.TrimSpace(values[key]) == "" {
			return fmt.Errorf("env file %s sets no %s; it must name the database and its environment", envFile, key)
		}
	}
	return godotenv.Overload(envFile)
}

// source is what a run plans from: a report to save, or a save to undo.
type source struct {
	intro     string
	artistIDs []uint
	plan      func(stored) plan
}

func openSource(ctx context.Context, opts options, target string) (source, error) {
	if opts.undoPath != "" {
		return openSaved(opts.undoPath, target)
	}
	return openProposals(ctx, opts, target)
}

// openProposals reads the report and the old ids of the MusicBrainz artists it
// may save.
func openProposals(ctx context.Context, opts options, target string) (source, error) {
	r, err := proposals.Read(opts.proposalsPath)
	if err != nil {
		return source{}, err
	}
	for _, e := range r.Sample.Entries {
		if e.Verdict != "" {
			return source{}, fmt.Errorf("the report's sample has a verdict filled in for artist %d, %q: %q. This command cannot weigh verdicts; give it the report as it was written, and only once every verdict is good",
				e.ArtistID, e.Name, e.Verdict)
		}
	}
	if r.Database != target {
		return source{}, fmt.Errorf("the report was made from %q, not from this database, %q", r.Database, target)
	}
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return source{}, err
	}
	if !dump.ExportedAt.Equal(r.Download.ExportedAt) {
		return source{}, fmt.Errorf("the report was made from the download exported %s, not %s",
			r.Download.ExportedAt.UTC().Format(time.RFC3339), dump.ExportedAt.UTC().Format(time.RFC3339))
	}
	chosen, intro := choose(r)
	artistIDs, mbids := make([]uint, len(chosen)), make([]string, len(chosen))
	for i, e := range chosen {
		artistIDs[i], mbids[i] = e.ArtistID, e.Proposed.MBID
	}
	merged, err := dump.MergedArtistIDs(ctx, mbids)
	if err != nil {
		return source{}, err
	}
	return source{
		intro:     fmt.Sprintf("Report: %s, made %s\n%s", opts.proposalsPath, r.GeneratedAt.UTC().Format(time.RFC3339), intro),
		artistIDs: artistIDs,
		plan:      func(now stored) plan { return planSave(chosen, merged, now) },
	}, nil
}

// choose returns the entries that may be saved, and says why each kind of the
// others is not.
func choose(r *proposals.Report) ([]proposals.Entry, string) {
	var chosen []proposals.Entry
	var contradicted strings.Builder
	perTier := map[int]int{}
	against, nameOnly, noTier := 0, 0, 0
	for _, e := range r.Artists {
		switch {
		case mayBeSaved(e):
			chosen = append(chosen, e)
			perTier[e.Tier]++
		case e.Tier == 0:
			noTier++
		case e.Tier == proposals.TierName:
			nameOnly++
		default:
			against++
			fmt.Fprintf(&contradicted, "    artist %d %q -> %s\n", e.ArtistID, e.Name, e.Proposed.MBID)
			for _, a := range e.Proposed.Against {
				fmt.Fprintf(&contradicted, "      against: %q\n", a.Text)
			}
		}
	}
	return chosen, fmt.Sprintf(`Artists in the report: %d
  tier 1 or 2 and nothing against it: %d (tier 1: %d, tier 2: %d)
  never saved, only the name agrees (tier 3): %d
  never saved, no proposal: %d
  never saved, tier 1 or 2 with evidence against it: %d
%s`, len(r.Artists), len(chosen), perTier[proposals.TierLink], perTier[proposals.TierFact], nameOnly, noTier, against, contradicted.String())
}

func openSaved(path, target string) (source, error) {
	saved, applied, err := readSaved(path)
	if err != nil {
		return source{}, err
	}
	if saved.Target != target {
		return source{}, fmt.Errorf("the save was made on %q, not on this database, %q", saved.Target, target)
	}
	s := source{
		intro: fmt.Sprintf("Record: %s, plan %q, %d saved\n", path, saved.Plan, len(saved.Changes)),
		plan:  func(now stored) plan { return planUndo(saved.Changes, now) },
	}
	if !applied {
		s.intro += "NOTE: the record does not say that this save was committed. An id it lists may have come from another writer.\n"
	}
	for _, c := range saved.Changes {
		s.artistIDs = append(s.artistIDs, c.ArtistID)
	}
	return s, nil
}

// run prints the plan and, on confirm, applies it. An error before the commit
// means nothing was written.
func run(ctx context.Context, database *gorm.DB, environment string, opts options, w io.Writer) error {
	// The configured logger prints a slow or failed statement whole, with every
	// artist in it, and to the output, where a slow reader would hold it up.
	database = database.WithContext(ctx).Session(&gorm.Session{Logger: gormlogger.Discard})
	target, err := mbtool.Target(database, environment)
	if err != nil {
		return err
	}
	from, err := openSource(ctx, opts, target)
	if err != nil {
		return err
	}

	// The plan is printed after the transaction, so that a slow reader of the
	// output cannot hold the lock.
	var out bytes.Buffer
	mode := "DRY RUN"
	if opts.confirm {
		mode = "LIVE"
	}
	fmt.Fprintf(&out, "=== MusicBrainz ids for our artists (%s) ===\nTarget: %s\n%s\n", mode, target, from.intro)

	if opts.confirm {
		err = confirm(database, from, target, opts, &out)
	} else {
		err = dryRun(database, from, target, &out)
	}
	_, printErr := w.Write(out.Bytes())
	return errors.Join(err, printErr)
}

func dryRun(database *gorm.DB, from source, target string, out *bytes.Buffer) error {
	return database.Transaction(func(tx *gorm.DB) error {
		p, digest, err := makePlan(tx, from, target)
		if err != nil {
			return err
		}
		perArtist, err := p.loadPlays(tx)
		if err != nil {
			return err
		}
		printPlan(out, p, perArtist)
		printPlays(out, p, perArtist)
		fmt.Fprintf(out, "Plan digest: %s\n\nDRY RUN: nothing was written. To write exactly this plan, run the same command with\n  --confirm --expect-plan %s --record <new file>\n", digest, digest)
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

func confirm(database *gorm.DB, from source, target string, opts options, out *bytes.Buffer) error {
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
		if err := setTimeouts(tx); err != nil {
			return err
		}
		// Row locks would not keep another writer from giving a planned id to an
		// artist outside the plan. Reads go on, and writers wait.
		if err := tx.Exec(`LOCK TABLE artists IN SHARE ROW EXCLUSIVE MODE`).Error; err != nil {
			return fmt.Errorf("locking the artists: %w", err)
		}
		p, digest, err := makePlan(tx, from, target)
		if err != nil {
			return err
		}
		printPlan(out, p, nil)
		if digest != opts.expectPlan {
			return fmt.Errorf("the plan is now %s, not the reviewed %s", digest, opts.expectPlan)
		}
		if len(p.Changes) == 0 {
			return errors.New("the plan changes nothing")
		}
		if file, err = os.OpenFile(opts.recordPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil {
			return fmt.Errorf("record file: %w", err)
		}
		if err := appendLine(file, record{Kind: p.Kind, Target: target, Plan: digest, Changes: p.Changes}); err != nil {
			return err
		}
		if err := p.write(tx); err != nil {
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
	fmt.Fprintf(out, "LIVE: committed. The changes are in %s\n", opts.recordPath)
	if err := appendLine(file, completion{Applied: true}); err != nil {
		return fmt.Errorf("the changes ARE committed, but the record's last line was not written: %w", err)
	}
	return nil
}

// setTimeouts bounds how long the site's writers can be kept waiting: this gives
// up when it cannot get the lock soon, and the server ends the transaction when
// a statement runs away or this side stops talking.
func setTimeouts(tx *gorm.DB) error {
	if err := tx.Exec(`SELECT set_config('lock_timeout', '5s', true), set_config('statement_timeout', '15s', true),
		set_config('idle_in_transaction_session_timeout', '15s', true)`).Error; err != nil {
		return fmt.Errorf("setting the transaction's timeouts: %w", err)
	}
	return nil
}

func makePlan(tx *gorm.DB, from source, target string) (plan, string, error) {
	now, err := loadStored(tx, from.artistIDs)
	if err != nil {
		return plan{}, "", err
	}
	p := from.plan(now)
	digest, err := p.digest(target)
	return p, digest, err
}

// printPlan lists every change and skip. Names are quoted, which also escapes
// characters that could rewrite or reorder the line.
func printPlan(out *bytes.Buffer, p plan, perArtist map[uint]plays) {
	verb, arrow := "save", "->"
	if p.Kind == kindUndo {
		verb, arrow = "clear", "loses"
	}
	fmt.Fprintf(out, "To %s: %d\n", verb, len(p.Changes))
	for _, c := range p.Changes {
		fmt.Fprintf(out, "  artist %d %q %s %s", c.ArtistID, c.Name, arrow, p.mbid(c))
		if n := perArtist[c.ArtistID]; p.Kind == kindSave && n.Waiting+n.SetAside+n.Elsewhere > 0 {
			fmt.Fprintf(out, "  (plays not linked to it: %d)", n.Waiting+n.SetAside+n.Elsewhere)
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintf(out, "\nSkipped: %d\n", len(p.Skips))
	for _, s := range p.Skips {
		fmt.Fprintf(out, "  artist %d %q, %s: %s\n", s.ArtistID, s.Name, s.MBID, s.Reason)
	}
	fmt.Fprintln(out)
}

func printPlays(out *bytes.Buffer, p plan, perArtist map[uint]plays) {
	var sum plays
	artists := 0
	for _, n := range perArtist {
		sum.Linked += n.Linked
		sum.Waiting += n.Waiting
		sum.SetAside += n.SetAside
		sum.Elsewhere += n.Elsewhere
		if n.Waiting+n.SetAside+n.Elsewhere > 0 {
			artists++
		}
	}
	if p.Kind == kindUndo {
		fmt.Fprintf(out, "Radio plays that carry one of these ids and are linked to its artist: %d. The undo leaves the links.\n\n", sum.Linked)
		return
	}
	fmt.Fprintf(out, `Radio plays that carry a planned id and are not linked to its artist: %d, of %d artists
  no artist yet, and the next scheduled rematch tries them: %d
  no artist after an earlier try; the scheduled rematch tries them only with a waiting play of the same credit: %d
  linked to another artist, which the scheduled rematch leaves: %d
Already linked to its artist: %d

Before --confirm, check the server's switches. Its nightly job asks MusicBrainz about every artist
with an id unless %s=1 or DISABLE_RELATIONSHIP_DERIVATION=1. The sweeps
ENABLE_ARTIST_DISCOGRAPHY_SWEEP=1 and ENABLE_ARTIST_LINKS_SWEEP=1 ask it about such artists too.

`, sum.Waiting+sum.SetAside+sum.Elsewhere, artists, sum.Waiting, sum.SetAside, sum.Elsewhere, sum.Linked,
		contracts.MusicBrainzArtistLinksDisableFlag)
}
