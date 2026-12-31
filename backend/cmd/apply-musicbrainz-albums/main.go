// Command apply-musicbrainz-albums creates the albums and EPs that a reviewed
// report of propose-musicbrainz-albums proposes, and can undo that.
//
// Usage:
//
//	# Dry run (default): prints the plan and its digest.
//	go run ./cmd/apply-musicbrainz-albums --env <file> --albums <report.json> --era new --exclude <list.json> [--limit 25]
//	go run ./cmd/apply-musicbrainz-albums --env <file> --undo <record.jsonl>
//
//	# Write exactly the reviewed plan: the same command, and
//	    --confirm --expect-plan <digest> --record <new file.jsonl>
//
// It takes the proposals of one era of the report, in the report's order: "new",
// "older" or "undated". --limit stops after that many new albums; the same command
// again goes on behind them, since what we have by now is passed over. A run that
// finds everything here writes nothing.
//
// --exclude names artists whose albums stay out, in the format of
// propose-musicbrainz-albums, and at least one file is required, so that a
// forgotten one is noticed. An album that also credits another artist of ours
// stays out whole.
//
// Each album is compared with the database again. It is left out, with the
// reason, when
//
//   - a release has its MusicBrainz id, or one that the report did not know has
//     nearly its title and can be the same album;
//   - an artist of ours on it is gone, renamed, without an id or with another one,
//     shares the id, or is excluded; or an artist whom the report says we lack can
//     be one we have now;
//   - its label is gone, renamed, or no longer the only one with the name;
//   - its title cannot be stored or gives no page address of its own: a page
//     address of digits alone opens the release with that number.
//
// A release gets its title, type, credits, MusicBrainz id, slug and date, with
// MusicBrainz as its source, and the one label that is ours for certain, with
// MusicBrainz as the source of that. Of a date without its day only the year is
// stored, as the database has no place for a month.
//
// --confirm plans again, and writes only when the digest equals --expect-plan, in
// one transaction. A round trip or more per album goes to the database, so
// hundreds of them take minutes. The site can write in that time: only before the
// commit are its releases, labels and artists closed to other writers, for the
// seconds that it takes to plan once more. If the plan is another one then,
// nothing is written. The changes go to --record before the commit, with the ids of
// the new releases; its last line says "applied" once the commit succeeded.
//
// The undo deletes a release only while it is as the save made it: the same row,
// credits and label, and in nobody's collection, saves, tags, comments, edits,
// reports, requests, links or radio plays. The radio matcher links plays to
// releases by itself, so an undo reaches fewer albums the later it comes.
//
// It opens no connection but to the database, looks for no cover and queues no
// search for one. What the site does with the new releases:
//
//   - The weekly roundup of new releases, one message in the site's inbox for each
//     follower and week, gets the albums that catalog.ReleaseAnnounceable calls new
//     and whose day is known. It goes out after the week of the save has closed, so
//     a save of hundreds makes it longer and sends no more messages. An album with
//     a year or a month alone never goes in. With DISABLE_ARTIST_RELEASE_ALERTS=1
//     in --env or the shell, none does.
//   - The personal Atom feed of a follower lists every release added in the last 90
//     days, old ones too, up to 100 entries: many of them push shows out of it.
//   - The new releases of the charts are ordered by day, and an album without one
//     stands there under the day it was saved.
//   - The pages of the artists and labels are refreshed by the database's triggers,
//     and the sitemap and IndexNow treat the releases like any other.
//   - Only with ENABLE_IMAGE_ENRICH_SWEEP=1 and ENABLE_RELEASE_LINKS_SWEEP=1 on the
//     server: its jobs look for covers and links of releases without them, at the
//     Cover Art Archive and MusicBrainz.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	engagementm "psychic-homily-backend/internal/models/engagement"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/shared"
)

type options struct {
	mbtool.ApplyOptions

	albumsPath   string
	era          albums.Era
	limit        int
	excludePaths []string
	undoPath     string
}

func parseOptions(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("apply-musicbrainz-albums", flag.ContinueOnError)
	o.AddFlags(flags)
	flags.StringVar(&o.albumsPath, "albums", "", "The reviewed report of propose-musicbrainz-albums to save from")
	flags.StringVar((*string)(&o.era), "era", "", `With --albums: which part of the report to save, "new", "older" or "undated"`)
	flags.IntVar(&o.limit, "limit", 0, "With --albums: the most albums to save in this run (default: all of the era)")
	mbtool.FilesFlag(flags, &o.excludePaths, "exclude", "With --albums, required: JSON list of artists whose albums stay out")
	flags.StringVar(&o.undoPath, "undo", "", "Instead of --albums: the record of the save to undo")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if err := o.Check(flags); err != nil {
		return options{}, err
	}
	limited := false
	flags.Visit(func(f *flag.Flag) { limited = limited || f.Name == "limit" })
	switch {
	case (o.albumsPath == "") == (o.undoPath == ""):
		return options{}, errors.New("give either --albums <report> or --undo <record>")
	case o.undoPath != "" && (o.era != "" || limited || len(o.excludePaths) > 0):
		return options{}, errors.New("--era, --limit and --exclude go with --albums; an undo takes the whole record")
	case o.undoPath != "":
		return o, nil
	case !slices.Contains(albums.Eras, o.era):
		return options{}, fmt.Errorf("--era is one of %q", albums.Eras)
	case limited && o.limit < 1:
		return options{}, errors.New("--limit is at least 1")
	case len(o.excludePaths) == 0:
		return options{}, errors.New("--exclude <list> is required: the artists whose albums stay out")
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
	lock  func(tx *gorm.DB) error
	plan  func(tx *gorm.DB) (plan, error)
	// effects prints what else a plan does.
	effects func(out *bytes.Buffer, tx *gorm.DB, p plan) error
	// prepare completes a confirmed plan before it is recorded, or is nil.
	prepare func(tx *gorm.DB, p plan) (plan, error)
}

func openSource(opts options, target string) (source, error) {
	if opts.undoPath != "" {
		return openSaved(opts.undoPath, target)
	}
	r, err := albums.Read(opts.albumsPath)
	if err != nil {
		return source{}, err
	}
	if r.Database != target {
		return source{}, fmt.Errorf("the report was made from %q, not from this database, %q", r.Database, target)
	}
	excluded, err := mbtool.ReadExclusions(opts.excludePaths)
	if err != nil {
		return source{}, err
	}
	s := selection{report: r, era: opts.era, limit: opts.limit, excluded: excluded}
	limit := "none"
	if opts.limit > 0 {
		limit = fmt.Sprint(opts.limit)
	}
	return source{
		intro: fmt.Sprintf("Report: %s, made %s, from the download exported %s\nProposed albums of the era %s: %d; limit of this run: %s\nExcluded artists: %d, from %d files\n",
			opts.albumsPath, r.GeneratedAt.UTC().Format(time.RFC3339), r.Download.ExportedAt.UTC().Format(time.RFC3339),
			opts.era, r.Counts.Proposed[opts.era].Albums, limit, len(excluded.Artists), len(opts.excludePaths)),
		// The plan's own recheck locks, once the albums are written.
		lock: func(*gorm.DB) error { return nil },
		plan: func(tx *gorm.DB) (plan, error) {
			ours, err := albums.ReadOurs(tx)
			if err != nil {
				return plan{}, err
			}
			return s.planSave(ours, time.Now())
		},
		effects: printReach,
		prepare: reserve,
	}, nil
}

func openSaved(path, target string) (source, error) {
	record, applied, err := mbtool.ReadSaved(path, checkSaved)
	if err != nil {
		return source{}, err
	}
	if record.Target != target {
		return source{}, fmt.Errorf("the save was made on %q, not on this database, %q", record.Target, target)
	}
	s := source{
		intro:   fmt.Sprintf("Record: %s, plan %q, %d created\n", path, record.Plan, len(record.Changes)),
		lock:    lockSaved(record.Changes),
		plan:    func(tx *gorm.DB) (plan, error) { return planUndo(tx, record.Changes) },
		effects: printTold,
	}
	if !applied {
		s.intro += "NOTE: the record does not say that this save was committed.\n"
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
		Title: "Albums and EPs from MusicBrainz", Target: target, Intro: from.intro,
		Lock: from.lock, Make: from.plan, Print: printPlan,
		Preview: func(out *bytes.Buffer, tx *gorm.DB, p plan) error {
			printPlan(out, p)
			return from.effects(out, tx, p)
		},
		Prepare: from.prepare,
	}.Run(database, opts.ApplyOptions, w)
}

// printPlan lists every change and skip. Names are quoted, which also escapes
// characters that could rewrite or reorder the line.
func printPlan(out *bytes.Buffer, p plan) {
	verb := "create"
	if p.Kind == mbtool.KindUndo {
		verb = "delete"
	}
	fmt.Fprintf(out, "To %s: %d\n", verb, len(p.Changes))
	for _, c := range p.Changes {
		fmt.Fprintf(out, "  %s\n", c)
	}
	fmt.Fprintf(out, "\nSkipped: %d\n", len(p.Skips))
	for _, s := range p.Skips {
		fmt.Fprintf(out, "  %s %q: %s\n", s.ReleaseGroupID, s.Title, s.Reason)
	}
	if p.Kind == mbtool.KindSave {
		fmt.Fprintf(out, "\nHere already: %d\nLeft for another run by --limit: %d\n", p.Here, p.Later)
	}
	fmt.Fprintln(out)
}

// printReach says who hears of the new albums.
func printReach(out *bytes.Buffer, tx *gorm.DB, p plan) error {
	type row struct {
		Album    int  `json:"album"`
		ArtistID uint `json:"artist_id"`
		Roundup  bool `json:"roundup"`
	}
	rows := []row{}
	fresh, noDay := 0, 0
	for i, c := range p.Changes {
		if c.Roundup {
			fresh++
		}
		if c.ReleaseDate == nil {
			noDay++
		}
		for _, a := range c.Artists {
			rows = append(rows, row{Album: i, ArtistID: a.ArtistID, Roundup: c.Roundup})
		}
	}
	doc, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	var reach struct{ Albums, Followers, Told, ToldFollowers int }
	if err := tx.Raw(`
SELECT count(DISTINCT v.album) AS albums, count(DISTINCT b.user_id) AS followers,
       count(DISTINCT v.album) FILTER (WHERE v.roundup) AS told, count(DISTINCT b.user_id) FILTER (WHERE v.roundup) AS told_followers
FROM jsonb_to_recordset(CAST(? AS jsonb)) AS v(album int, artist_id bigint, roundup boolean)
JOIN user_bookmarks b ON b.entity_type = ? AND b.action = ? AND b.entity_id = v.artist_id
JOIN users u ON u.id = b.user_id AND u.is_active AND u.deleted_at IS NULL`, string(doc), engagementm.BookmarkEntityArtist, engagementm.BookmarkActionFollow).Scan(&reach).Error; err != nil {
		return fmt.Errorf("counting followers: %w", err)
	}
	fmt.Fprintf(out, `Weekly roundup of the week from Monday %s: %d albums are new and have their day; %d of them are by an artist somebody follows,
  and %d followers get them in their one message for that week. Not in it: %d without a day, %d too old or too far ahead.
Personal Atom feed: %d albums are by an artist somebody follows, and go in the feeds of %d followers.
New releases of the charts: the %d without a day stand there under the day of the save.
`, catalog.AlertWeekStart(time.Now()).Format(time.DateOnly), fresh, reach.Told, reach.ToldFollowers, noDay, len(p.Changes)-fresh-noDay, reach.Albums, reach.Followers, noDay)
	if shared.EnvServiceDisabled(notificationm.ArtistReleaseAlertsDisableFlag) {
		fmt.Fprintf(out, "NOTE: %s=1 is set for this run, so nothing goes in the roundup.\n", notificationm.ArtistReleaseAlertsDisableFlag)
	}
	fmt.Fprintln(out)
	return nil
}

// printTold says how many of the albums to delete the roundup has.
func printTold(out *bytes.Buffer, tx *gorm.DB, p plan) error {
	var roundup struct{ Waiting, Told int }
	if err := tx.Raw(`
SELECT count(DISTINCT release_id) FILTER (WHERE dispatched_at IS NULL) AS waiting, count(DISTINCT release_id) FILTER (WHERE dispatched_at IS NOT NULL) AS told
FROM artist_release_alert_batch WHERE release_id IN ?`, releaseIDs(p.Changes)).Scan(&roundup).Error; err != nil {
		return fmt.Errorf("reading the roundup: %w", err)
	}
	fmt.Fprintf(out, "In a weekly roundup that was not sent yet, and leave it: %d. In one that was sent, and disappear from it: %d.\n\n", roundup.Waiting, roundup.Told)
	return nil
}
