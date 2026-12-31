// Command apply-musicbrainz-labels saves the album labels that a reviewed report of
// propose-musicbrainz-labels lists, and can undo that.
//
// Usage:
//
//	# Dry run (default): prints the plan and its digest.
//	go run ./cmd/apply-musicbrainz-labels --env <file> --report <report.json> \
//	    [--earliest-pressing] [--order-unclear-same-year] [--later-pressing-same-year]
//	go run ./cmd/apply-musicbrainz-labels --env <file> --undo <record.jsonl>
//
//	# Write exactly the reviewed plan: the same command, and
//	    --confirm --expect-plan <digest> --record <new file.jsonl>
//
// It saves the groups of the report that are named, and at least one must be. What
// the report holds back, and what is on our label only in a later year than the
// earliest pressing, or in an order and a year that are not known, cannot be saved. The run is refused
// when the groups have a label whose MusicBrainz labels the mapping file of the
// report did not name: a choice of the rule is not enough.
//
// It adds rows to release_labels, each with a row in release_label_assertions that
// names MusicBrainz as the source, and for those that are news one in
// label_release_alert_batch. It changes no other row and never writes to
// artist_labels. The catalog number stays empty: the one in the report is of a
// single pressing.
//
// It checks the report against the database again. A label is skipped, with the
// reason, when the album or the label is gone or renamed, when the album has
// another MusicBrainz id by now, when an artist it had in the report is no longer on
// it or has another MusicBrainz id, and when the album has the label by now. An
// artist who was added to the album since changes nothing. The report must be as it
// was written: one with a verdict in its sample is refused.
//
// The undo removes an album label only while it is as it was saved: without a
// catalog number, and with MusicBrainz as its only source. When a person adds the
// same label to the album they become a source too, so it stays, and so does the row
// that names MusicBrainz as a source. One that was removed and saved again by this
// command is not told apart.
//
// --confirm plans again with the albums, the labels and what is between them closed
// to other writers, and writes only when the digest equals --expect-plan, in one
// transaction. Reads go on. The changes go to --record before the commit; its last
// line says "applied" once the commit succeeded.
//
// It opens no connection but to the database. What follows from a new album label:
//
//   - The pages of the album and of the label are refreshed, by the triggers on the
//     table. The page of an artist shows a label for each album too, and follows when
//     its stored copy runs out.
//   - Search engines get another description of the album's page, which names one
//     label. When it is too long then, it loses the sentence on where to listen. That
//     of a label's page has its number of albums. The search of the site goes by
//     titles and artists.
//   - The weekly roundup of followed labels gets the albums that
//     catalog.ReleaseAnnounceable calls new and whose day is known, for the
//     followers who turned it on. An album with a year or a month alone never goes
//     in, nor an old one, however many are saved, nor one that a roundup told before.
//     The plan names them. DISABLE_LABEL_RELEASE_ALERTS=1 in --env or the shell keeps
//     all out; the digest tells the two plans apart. A label that was saved without
//     being news then is not news when an editor adds it again.
//   - An undo takes them out of the roundup that was not sent yet, and one that was
//     sent no longer names them.
//   - The weekly roundup of followed artists goes by new albums and gets nothing.
//   - A notification filter on a label matches a show when an artist on it has an
//     album on the label, so it matches later shows of more artists. The dry run
//     counts those filters.
//   - The album is in the label's catalog and count, and in the list of releases
//     when it is filtered by the label. The charts show every label of an album.
//   - The album's page shows all its labels. The lists of releases, the page of an
//     artist, the panel of a collection and the description for search engines show
//     one, the first that the database returns. No read is ordered, so on an album
//     with several labels nothing says which that is. The dry run lists the albums
//     that have another label already, where the one that is shown can change.
//
// The sitemap's date of the pages does not move.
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
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct {
	mbtool.ApplyOptions

	reportPath string
	groups     []albumlabels.Group
	undoPath   string
}

// flagOf is the flag that saves a group.
func flagOf(g albumlabels.Group) string { return strings.ReplaceAll(string(g), "_", "-") }

var usageOf = map[albumlabels.Group]string{
	albumlabels.EarliestPressing:      "Save the labels that are on the earliest dated pressing, or on every pressing, dated or not: the proposals of the report",
	albumlabels.OrderUnclearSameYear:  "Save the labels that have a pressing from the year of the earliest one, where the order within the year is not known",
	albumlabels.LaterPressingSameYear: "Save the labels whose first pressing is later than the earliest one, but from the same year",
}

func parseOptions(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("apply-musicbrainz-labels", flag.ContinueOnError)
	o.AddFlags(flags)
	flags.StringVar(&o.reportPath, "report", "", "The reviewed report of propose-musicbrainz-labels to save from")
	flags.StringVar(&o.undoPath, "undo", "", "Instead of --report: the record of the save to undo")
	named := make([]bool, len(albumlabels.Groups))
	names := make([]string, len(albumlabels.Groups))
	for i, g := range albumlabels.Groups {
		names[i] = "--" + flagOf(g)
		flags.BoolVar(&named[i], flagOf(g), false, usageOf[g])
	}
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if err := o.Check(flags); err != nil {
		return options{}, err
	}
	for i, g := range albumlabels.Groups {
		if named[i] {
			o.groups = append(o.groups, g)
		}
	}
	switch {
	case (o.reportPath == "") == (o.undoPath == ""):
		return options{}, errors.New("give either --report <report> or --undo <record>")
	case o.reportPath != "" && len(o.groups) == 0:
		return options{}, fmt.Errorf("--report needs the groups to save: %s", strings.Join(names, ", "))
	case o.undoPath != "" && len(o.groups) > 0:
		return options{}, errors.New("--undo takes back the whole save; the groups go with --report")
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
	// changes are what it names, before the database was looked at.
	changes     []change
	plan        func([]change, stored) plan
	newFromYear int
}

func openSource(opts options, target string) (source, error) {
	if opts.undoPath != "" {
		return openSaved(opts.undoPath, target)
	}
	return openReport(opts, target)
}

func openReport(opts options, target string) (source, error) {
	r, err := albumlabels.Read(opts.reportPath)
	if err != nil {
		return source{}, err
	}
	if r.Database != target {
		return source{}, fmt.Errorf("the report was made from %q, not from this database, %q", r.Database, target)
	}
	wanted, err := chosen(r, opts.groups)
	if err != nil {
		return source{}, err
	}
	return source{intro: introOf(opts.reportPath, r, opts.groups), changes: wanted, plan: planSave, newFromYear: r.NewFromYear}, nil
}

// introOf says which report it is, what is taken from it and what is not.
func introOf(path string, r *albumlabels.Report, groups []albumlabels.Group) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Report: %s, made %s\n  mapping of the labels: %q\n", path, r.GeneratedAt.UTC().Format(time.RFC3339), r.MappingFile)
	rest := len(r.Proposed) + len(r.Unclear) + len(r.Reissues)
	for _, g := range albumlabels.Groups {
		n := len(r.In(g))
		rest -= n
		word := "left out, its flag was not given"
		if slices.Contains(groups, g) {
			word = "to save"
		}
		fmt.Fprintf(&out, "  %s: %d, %s\n", g, n, word)
	}
	fmt.Fprintf(&out, "  on our label in another year than the first, or in an unknown one: %d, never saved\n  held back: %d, never saved\n", rest, len(r.Held))
	for _, f := range []struct {
		what  string
		paths []string
	}{{"artists", r.ExclusionFiles}, {"releases", r.ReleaseExclusionFiles}, {"albums", r.AlbumExclusionFiles}} {
		list := "NO exclusion file"
		if len(f.paths) > 0 {
			list = fmt.Sprintf("%q", f.paths)
		}
		fmt.Fprintf(&out, "  made without the %s of %s\n", f.what, list)
	}
	return out.String()
}

func openSaved(path, target string) (source, error) {
	saved, applied, err := mbtool.ReadSaved(path, checkSaved)
	if err != nil {
		return source{}, err
	}
	if saved.Target != target {
		return source{}, fmt.Errorf("the save was made on %q, not on this database, %q", saved.Target, target)
	}
	intro := fmt.Sprintf("Record: %s, plan %q, %d saved\n", path, saved.Plan, len(saved.Changes))
	if !applied {
		intro += "NOTE: the record does not say that this save was committed. An album label it lists may have come from another writer.\n"
	}
	return source{intro: intro, changes: saved.Changes, plan: planUndo}, nil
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
		Title: "MusicBrainz labels on our albums", Target: target, Intro: from.intro,
		Lock: mbtool.LockAlbumLabels,
		Make: func(tx *gorm.DB) (plan, error) {
			now, err := loadStored(tx, from.changes)
			if err != nil {
				return plan{}, err
			}
			return from.plan(from.changes, now), nil
		},
		Print: printPlan,
		Preview: func(out *bytes.Buffer, tx *gorm.DB, p plan) error {
			printPlan(out, p)
			return printEffects(out, tx, p, from.newFromYear)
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
	albums, labels := map[uint]bool{}, map[uint]bool{}
	for _, c := range p.Changes {
		albums[c.ReleaseID], labels[c.LabelID] = true, true
	}
	fmt.Fprintf(out, "To %s: %d album labels, of %d labels on %d albums\n", verb, len(p.Changes), len(labels), len(albums))
	for _, c := range p.Changes {
		roundup := ""
		if c.LabelRoundup && p.Kind == mbtool.KindSave {
			roundup = ", in the label roundup"
		}
		fmt.Fprintf(out, "  %s, %s%s\n", c, c.Group, roundup)
	}
	fmt.Fprintf(out, "\nSkipped: %d\n", len(p.Skips))
	for _, s := range p.Skips {
		fmt.Fprintf(out, "  %s: %s\n", s.change, s.Reason)
	}
	fmt.Fprintln(out)
}

func (c change) String() string {
	year := "no year"
	if c.Year != nil {
		year = strconv.Itoa(*c.Year)
	}
	return fmt.Sprintf("release %d %q by %q (%s): label %d %q", c.ReleaseID, c.Title, c.ArtistNames, year, c.LabelID, c.Name)
}
