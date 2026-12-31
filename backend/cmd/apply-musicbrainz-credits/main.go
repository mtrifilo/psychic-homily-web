// Command apply-musicbrainz-credits saves the credits that a reviewed report of
// propose-musicbrainz-credits proposes, and can undo that.
//
// Usage:
//
//	# Dry run (default): prints the plan and its digest.
//	go run ./cmd/apply-musicbrainz-credits --env <file> --credits <report.json>
//	go run ./cmd/apply-musicbrainz-credits --env <file> --undo <record.jsonl>
//
//	# Write exactly the reviewed plan: the same command, and
//	    --confirm --expect-plan <digest> --record <new file.jsonl>
//
// It saves every proposal of the report and nothing that the report holds back.
// It adds rows to artist_releases, each after the credits that the album has. It
// changes no other row: a credit the album has keeps its role and its place.
//
// It checks the report against the database again. A credit is skipped, with the
// reason, when the album or the artist is gone, renamed or has another MusicBrainz
// id by now, when another artist of ours has the id of that artist or of one the
// album credits, when the album's type, or its credits with the names and ids of
// their artists, are not those of the report, and when the artist is credited there by
// now in any role. The report must be as it was written: one with a verdict in its
// sample is refused.
//
// The undo removes a credit only while it is as it was saved, with the same role
// and place, and the album still has every credit it had before the save. One that
// was removed and put back by hand in the same place cannot be told apart. Undo a
// later save first: what an earlier one added is among the credits before it.
//
// --confirm plans again with the artists, the albums and their credits closed to
// other writers, and writes only when the digest equals --expect-plan, in one
// transaction. Reads go on. The changes go to --record before the commit; its last
// line says "applied" once the commit succeeded.
//
// It opens no connection but to the database. The API has no way to add a credit
// to an album that exists. What it does when it creates one with credits:
//
//   - The pages of the album and the artist are refreshed. That is done here too,
//     by the triggers on the table.
//   - The weekly roundup of new releases gets a new album. It gets none here:
//     nothing is added to artist_release_alert_batch. A credit whose artist and
//     album are in that table already is skipped, since with the credit back the
//     roundup could tell people of the album.
//   - An artist without a Bandcamp player gets the album's. That is not done: the
//     owner approved credits, and an undo would have to take it back. The next
//     Bandcamp link that somebody adds to the album does it.
//   - The album is queued for a cover, and an audit entry names the user. Neither
//     is about a credit. The record file is the history.
//
// What follows from a credit without another write: the album is on the artist's
// page, in search by the artist's name, in the charts and in the graph of a collection that has both. Then
//
//   - people who follow the artist and use the private feed of followed artists see
//     the album there if it was added to the site within the feed's window. The
//     dry run counts those albums;
//   - the list of releases says "Various Artists" in place of the names on an album
//     with more than three credits. The dry run lists the albums that get there;
//   - a notification filter on a label matches later shows of the artist, once an
//     album of that label credits them. The dry run counts those filters;
//   - radio plays of the artist can be linked to the album. A play whose artist we
//     do not know by id is linked only to an album with one artist, so it gets no
//     link to one that has two now, and backfill-radio-release-links takes away the
//     link it has. The dry run counts those plays. The undo changes no link;
//   - a Bandcamp link added to the album later can become the artist's player. The
//     undo leaves it, and its dry run lists the artists.
//
// The sitemap's date of the pages does not move. With SITEMAP_OMIT_IDLE_ARTISTS=1
// an artist without shows is in the sitemap from their first credit on.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-credits/credits"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct {
	mbtool.ApplyOptions

	creditsPath string
	undoPath    string
}

func parseOptions(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("apply-musicbrainz-credits", flag.ContinueOnError)
	o.AddFlags(flags)
	flags.StringVar(&o.creditsPath, "credits", "", "The reviewed report of propose-musicbrainz-credits to save from")
	flags.StringVar(&o.undoPath, "undo", "", "Instead of --credits: the record of the save to undo")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if err := o.Check(flags); err != nil {
		return options{}, err
	}
	if (o.creditsPath == "") == (o.undoPath == "") {
		return options{}, errors.New("give either --credits <report> or --undo <record>")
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
	if err := mbtool.Connect(opts.EnvFile, db.Connect); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, db.GetDB(), os.Getenv(config.EnvEnvironment), opts, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// source is what a run plans from: a report to save, or a save to undo.
type source struct {
	intro string
	of    subjects
	plan  func(stored) plan
}

func openSource(opts options, target string) (source, error) {
	if opts.undoPath != "" {
		return openSaved(opts.undoPath, target)
	}
	return openReport(opts.creditsPath, target)
}

func openReport(path, target string) (source, error) {
	r, err := credits.Read(path)
	if err != nil {
		return source{}, err
	}
	if r.Database != target {
		return source{}, fmt.Errorf("the report was made from %q, not from this database, %q", r.Database, target)
	}
	return source{
		intro: fmt.Sprintf(`Report: %s, made %s
  proposed: %d, held back and never saved: %d
  made without the artists of %s
  and without the albums of %s
`, path, r.GeneratedAt.UTC().Format(time.RFC3339), len(r.Proposed), len(r.Held), listFiles(r.ExclusionFiles), listFiles(r.ReleaseExclusionFiles)),
		of:   subjectsOf(r.Proposed),
		plan: func(now stored) plan { return planSave(r.Proposed, now) },
	}, nil
}

func listFiles(paths []string) string {
	if len(paths) == 0 {
		return "NO exclusion file"
	}
	return fmt.Sprintf("%q", paths)
}

func openSaved(path, target string) (source, error) {
	saved, applied, err := mbtool.ReadSaved(path, checkSaved)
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
		s.intro += "NOTE: the record does not say that this save was committed. A credit it lists may have come from another writer.\n"
	}
	for _, c := range saved.Changes {
		s.of.releaseIDs = append(s.of.releaseIDs, c.ReleaseID)
		s.of.artistIDs = append(s.of.artistIDs, c.ArtistID)
	}
	return s, nil
}

// run prints the plan and, on confirm, applies it. An error before the commit
// means nothing was written.
func run(ctx context.Context, database *gorm.DB, environment string, opts options, w io.Writer) error {
	database = mbtool.QuietSession(ctx, database)
	target, err := mbtool.Target(database, environment)
	if err != nil {
		return err
	}
	from, err := openSource(opts, target)
	if err != nil {
		return err
	}
	return mbtool.ApplyRun[change, plan]{
		Title: "MusicBrainz credits on our albums", Target: target, Intro: from.intro,
		Lock: lockCatalog,
		Make: func(tx *gorm.DB) (plan, error) {
			now, err := loadStored(tx, from.of)
			if err != nil {
				return plan{}, err
			}
			return from.plan(now), nil
		},
		Print: printPlan,
		Preview: func(out *bytes.Buffer, tx *gorm.DB, p plan) error {
			printPlan(out, p)
			return printEffects(out, tx, p)
		},
	}.Run(database, opts.ApplyOptions, w)
}

// printPlan lists every change and skip. Names are quoted, which also escapes
// characters that could rewrite or reorder the line.
func printPlan(out *bytes.Buffer, p plan) {
	verb := "add"
	if p.Kind == mbtool.KindUndo {
		verb = "remove"
	}
	albums, artists := map[uint]bool{}, map[uint]bool{}
	for _, c := range p.Changes {
		albums[c.ReleaseID], artists[c.ArtistID] = true, true
	}
	fmt.Fprintf(out, "To %s: %d credits, of %d artists on %d albums\n", verb, len(p.Changes), len(artists), len(albums))
	for _, c := range p.Changes {
		fmt.Fprintf(out, "  release %d %q: artist %d %q, %s, place %d\n", c.ReleaseID, c.Title, c.ArtistID, c.Name, c.Role, c.Position)
	}
	fmt.Fprintf(out, "\nSkipped: %d\n", len(p.Skips))
	for _, s := range p.Skips {
		fmt.Fprintf(out, "  release %d %q: artist %d %q: %s\n", s.ReleaseID, s.Title, s.ArtistID, s.Name, s.Reason)
	}
	fmt.Fprintln(out)
}
