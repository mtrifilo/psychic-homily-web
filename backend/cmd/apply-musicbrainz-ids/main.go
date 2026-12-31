// Command apply-musicbrainz-ids saves MusicBrainz ids for artists of ours: those
// that a reviewed report of propose-musicbrainz-ids proposes, or those of a list
// that a person checked by hand. It can undo either.
//
// Usage:
//
//	# Dry run (default): prints the plan and its digest.
//	go run ./cmd/apply-musicbrainz-ids --env <file> --proposals <report.json> --dump <dir>
//	go run ./cmd/apply-musicbrainz-ids --env <file> --reviewed <list.json> --dump <dir>
//	go run ./cmd/apply-musicbrainz-ids --env <file> --undo <record.jsonl>
//
//	# Write exactly the reviewed plan: the same command, and
//	    --confirm --expect-plan <digest> --record <new file.jsonl>
//
// It writes artists.musicbrainz_artist_id alone, and only where it is empty. An
// artist that is gone, renamed or has an id by now is skipped, and so is one
// whose new id, or an old id merged into it, another artist of ours has. --dump
// is an unpacked MusicBrainz download; it holds the old ids.
//
// Of a report it saves the proposals of tiers 1 and 2 with no evidence against
// them, and no other. --dump is the download the report was made from. The report
// must be as it was written: one with a verdict in its sample is refused, whatever
// the verdict says.
//
// --reviewed takes a list of its own:
//
//	{"database": "<the target of the database that the artist ids are from>",
//	 "download_exported_at": "2026-01-31T00:00:00Z",
//	 "artists": [{"artist_id": 1, "name": "<the artist's name as we have it>",
//	   "musicbrainz_id": "...", "musicbrainz_name": "<the name in the download>",
//	   "reason": "<why this is the same act>", "reviewed": true}]}
//
// Every field is required, and "reviewed" says that a person checked the match.
// With any other text as "database", the refusal gives the right one, quoted as
// JSON needs it. "download_exported_at" is when the download that the list was made
// with was exported. --dump can be a newer one, and an older one is refused, since
// it can lack a merge that shows an id to be on another artist of ours.
//
// The whole list is refused when an artist or an id is there twice, or when one of
// the ids is not the current id of an artist in the download with exactly the
// listed name. The name cannot tell two acts of the same name apart, so the dry run
// also prints what MusicBrainz writes to do that.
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

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-ids/proposals"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct {
	mbtool.ApplyOptions

	proposalsPath string
	reviewedPath  string
	dumpDir       string
	undoPath      string
}

func parseOptions(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("apply-musicbrainz-ids", flag.ContinueOnError)
	o.AddFlags(flags)
	flags.StringVar(&o.proposalsPath, "proposals", "", "The reviewed report of propose-musicbrainz-ids to save from")
	flags.StringVar(&o.reviewedPath, "reviewed", "", "Instead of --proposals: a list of ids that a person checked by hand")
	flags.StringVar(&o.dumpDir, "dump", "", "With --proposals: the unpacked MusicBrainz download the report was made from. With --reviewed: that one or a newer one")
	flags.StringVar(&o.undoPath, "undo", "", "Instead of --proposals: the record of the save to undo")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if err := o.Check(flags); err != nil {
		return options{}, err
	}
	sources := 0
	for _, path := range []string{o.proposalsPath, o.reviewedPath, o.undoPath} {
		if path != "" {
			sources++
		}
	}
	switch {
	case sources != 1:
		return options{}, errors.New("give exactly one of --proposals <report>, --reviewed <list> and --undo <record>")
	case (o.undoPath == "") != (o.dumpDir != ""):
		return options{}, errors.New("--dump <directory> goes with --proposals and --reviewed, and both need it")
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

// source is what a run plans from: a report or a list to save, or a save to undo.
type source struct {
	intro     string
	artistIDs []uint
	plan      func(stored) plan
}

func openSource(ctx context.Context, opts options, target string) (source, error) {
	switch {
	case opts.undoPath != "":
		return openSaved(opts.undoPath, target)
	case opts.reviewedPath != "":
		return openReviewed(ctx, opts, target)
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
	matches := make([]match, len(chosen))
	for i, e := range chosen {
		matches[i] = match{ArtistID: e.ArtistID, Name: e.Name, MBID: e.Proposed.MBID}
	}
	return saveSource(ctx, dump, matches, fmt.Sprintf("Report: %s, made %s\n%s", opts.proposalsPath, r.GeneratedAt.UTC().Format(time.RFC3339), intro))
}

// saveSource plans to save matches. The download gives the old ids of each.
func saveSource(ctx context.Context, dump *mbdump.Dump, matches []match, intro string) (source, error) {
	artistIDs, mbids := make([]uint, len(matches)), make([]string, len(matches))
	for i, m := range matches {
		artistIDs[i], mbids[i] = m.ArtistID, m.MBID
	}
	merged, err := dump.MergedArtistIDs(ctx, mbids)
	if err != nil {
		return source{}, err
	}
	return source{
		intro:     intro,
		artistIDs: artistIDs,
		plan:      func(now stored) plan { return planSave(matches, merged, now) },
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
	database = mbtool.QuietSession(ctx, database)
	target, err := mbtool.Target(database, environment)
	if err != nil {
		return err
	}
	from, err := openSource(ctx, opts, target)
	if err != nil {
		return err
	}
	return mbtool.ApplyRun[change, plan]{
		Title: "MusicBrainz ids for our artists", Target: target, Intro: from.intro,
		Make: func(tx *gorm.DB) (plan, error) {
			now, err := loadStored(tx, from.artistIDs)
			if err != nil {
				return plan{}, err
			}
			return from.plan(now), nil
		},
		Print: func(out *bytes.Buffer, p plan) { printPlan(out, p, nil) },
		Preview: func(out *bytes.Buffer, tx *gorm.DB, p plan) error {
			perArtist, err := p.loadPlays(tx)
			if err != nil {
				return err
			}
			printPlan(out, p, perArtist)
			printPlays(out, p, perArtist)
			return nil
		},
	}.Run(database, opts.ApplyOptions, w)
}

// printPlan lists every change and skip. Names are quoted, which also escapes
// characters that could rewrite or reorder the line.
func printPlan(out *bytes.Buffer, p plan, perArtist map[uint]plays) {
	verb, arrow := "save", "->"
	if p.Kind == mbtool.KindUndo {
		verb, arrow = "clear", "loses"
	}
	fmt.Fprintf(out, "To %s: %d\n", verb, len(p.Changes))
	for _, c := range p.Changes {
		fmt.Fprintf(out, "  artist %d %q %s %s", c.ArtistID, c.Name, arrow, p.mbid(c))
		if n := perArtist[c.ArtistID]; p.Kind == mbtool.KindSave && n.Waiting+n.SetAside+n.Elsewhere > 0 {
			fmt.Fprintf(out, "  (plays not linked to it: %d)", n.Waiting+n.SetAside+n.Elsewhere)
		}
		fmt.Fprintln(out)
		p.printReview(out, c.ArtistID)
	}
	fmt.Fprintf(out, "\nSkipped: %d\n", len(p.Skips))
	for _, s := range p.Skips {
		fmt.Fprintf(out, "  artist %d %q, %s: %s\n", s.ArtistID, s.Name, s.MBID, s.Reason)
		p.printReview(out, s.ArtistID)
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
	if p.Kind == mbtool.KindUndo {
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
