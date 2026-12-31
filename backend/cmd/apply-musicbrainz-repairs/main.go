// Command apply-musicbrainz-repairs takes back what came from a wrong match:
// artists of ours that got the MusicBrainz id of another act with the same name,
// and with it that act's links, place and releases. It can undo what it did. It
// also removes single pieces that a person reviewed, where no stored data proves
// the match wrong.
//
// Usage:
//
//	# Dry run (default): prints every change, and the plan's digest.
//	go run ./cmd/apply-musicbrainz-repairs --env <file> --repairs <plan.json>
//	go run ./cmd/apply-musicbrainz-repairs --env <file> --removals <list.json>
//	go run ./cmd/apply-musicbrainz-repairs --env <file> --undo <record.jsonl>
//
//	# Write exactly the reviewed plan: the same command, and
//	    --confirm --expect-plan <digest> --record <new file.jsonl>
//
// The plan is a JSON list with one entry for each artist: "id", "name", "mbid"
// (the wrong MusicBrainz id), "releases" (the ids of ours to delete),
// "place_before" and "place_after" ([city, state, country], null for empty) and
// "links" ({field: [before, after]}). Its "match", "why", "desc", "soon" and
// "mixed" are for the reviewer and are not read.
//
// For each artist it
//
//   - empties the MusicBrainz id. An artist that is gone, renamed, or has another
//     id by now gets nothing at all, since the plan was judged for that match;
//   - gives each listed link, and the place with the metro that follows from it,
//     the value after, only while the value before is still stored. The three
//     parts of a place go together. A new link that another of our artists has is
//     not written;
//   - deletes the listed releases as the API does, except one that is credited to
//     anybody else by now or that a person did something with: saved, collected,
//     commented on, tagged, reported, edited, added by hand, or linked to a play or
//     a label by hand. The old address answers 404, as after any deletion.
//
// Everything left out is named with its reason, and the rest of the artist goes on.
// Radio plays of a deleted release stay and lose that link alone.
//
// --clear-derived takes a list of what jobs made from the wrong match, each only
// where the stored data proves it: "players" (an album player from a deleted
// release or on the Bandcamp page that goes; the next one by the catalog's rule
// takes its place, and none where that one is on the same page), "marks" (when the discography and the links were last read
// from MusicBrainz) and "members" (computed links to bandmates that no other
// source gives). Without it the dry run lists them and they stay. It works in a
// later run too. A later run fills no link or place that was empty before the
// first one, not even one the first left out: it cannot tell that from one a person
// emptied since. Photos and roster labels are listed and never cleared, since
// nothing stored tells which match they came from.
//
// --removals takes a list of its own, with any of these three:
//
//	{"players": [{"id": 1, "name": "...", "now": "<the address of the player>"}],
//	 "photos": [{"id": 1, "name": "...", "now": "<the address of the photo>"}],
//	 "releases": [{"id": 5, "title": "...", "artist_id": 1, "reviewed": true}]}
//
// A player and a photo go with every column that says where they came from, only
// while the address is the one of the list. The match, the links and the place of
// the artist stay. A release goes as above. "reviewed" lifts what an admin's import
// of it leaves: its entry in the admin log, the tags and votes of that same admin,
// and every label. Whatever else a person did with it, or a second credited
// artist, keeps it all the same. An album player that came from a deleted release is
// replaced by the next one by the catalog's rule, or emptied. The dry run says what
// could put a player or a photo in again, or create a release again.
//
// --confirm plans again with the artists table and the releases closed to other
// writers, and writes only when the digest equals --expect-plan, in one
// transaction. Reads go on. The changes, with a full copy of each deleted row, go
// to --record before the commit; its last line says "applied" once the commit
// succeeded. That file is the only copy: keep it, outside the repository, which is
// public.
//
// The undo puts back a value only where the one from the repair is still stored,
// and each release with its old id, address, times, credits, labels, tags and links,
// unless another release has the address or the MusicBrainz id by now. A label or a
// tag that is gone since stays off, and so does the name of a closed account. Each record
// is undone by itself, in any order; where two runs wrote the same field, undo the
// later one first, since the earlier one no longer finds its own value.
//
// It opens no connection but to the database. As with apply-musicbrainz-fills, no
// revision and no audit entry is written, updated_at moves for each artist with a
// changed column, and an
// artist page shows new links once its cached copy has expired, an hour at most.
// The pages of deleted releases, and of their artists, are refreshed by the
// triggers on those tables.
//
// data_source stays "musicbrainz" on these artists, on purpose: the enrichment of
// newly imported shows passes such an artist over, and would else match it by name
// again.
//
// The wrong match can come back by name, since an empty id says nothing about why:
// with ENABLE_ARTIST_LOCATION_SWEEP=1 for an artist without a city, by the
// enrichment of newly imported shows for an artist whose data source is not
// musicbrainz, by backfill-artist-location and propose-musicbrainz-ids, which a
// person runs, and by an admin who accepts a waiting link suggestion, which
// sweep-link-suggestions can make anew. The dry run lists the waiting ones that came
// from the wrong id.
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
	"strings"
	"syscall"

	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct {
	mbtool.ApplyOptions

	repairsPath  string
	removalsPath string
	undoPath     string
	// clear lists the derived data to clear, in the order of clearable.
	clear []string
}

func parseOptions(args []string) (options, error) {
	var o options
	var clear string
	flags := flag.NewFlagSet("apply-musicbrainz-repairs", flag.ContinueOnError)
	o.AddFlags(flags)
	flags.StringVar(&o.repairsPath, "repairs", "", "The reviewed plan of repairs")
	flags.StringVar(&o.removalsPath, "removals", "", "Instead of --repairs: a list of reviewed pieces to remove")
	flags.StringVar(&o.undoPath, "undo", "", "Instead of --repairs: the record of the run to undo")
	flags.StringVar(&clear, "clear-derived", "", "With --repairs: what to clear of the data that jobs made from the wrong match, of "+strings.Join(clearable, ","))
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if err := o.Check(flags); err != nil {
		return options{}, err
	}
	given := 0
	for _, path := range []string{o.repairsPath, o.removalsPath, o.undoPath} {
		if path != "" {
			given++
		}
	}
	if given != 1 {
		return options{}, errors.New("give one of --repairs <plan>, --removals <list> and --undo <record>")
	}
	if clear == "" {
		return o, nil
	}
	if o.repairsPath == "" {
		return options{}, errors.New("--clear-derived goes with --repairs; a removal has its own list, and an undo puts back what the record has")
	}
	named := strings.Split(clear, ",")
	for _, name := range named {
		if !slices.Contains(clearable, name) {
			return options{}, fmt.Errorf("--clear-derived: %q is none of %s", name, strings.Join(clearable, ","))
		}
	}
	for _, name := range clearable {
		if slices.Contains(named, name) {
			o.clear = append(o.clear, name)
		}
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

// run prints the plan and, on confirm, applies it. An error before the commit
// means nothing was written.
func run(ctx context.Context, database *gorm.DB, environment string, opts options, w io.Writer) error {
	database = mbtool.QuietSession(ctx, database)
	target, err := mbtool.Target(database, environment)
	if err != nil {
		return err
	}
	open := openRepairs
	switch {
	case opts.removalsPath != "":
		open = openRemovals
	case opts.undoPath != "":
		open = openSaved
	}
	r, err := open(opts, target)
	if err != nil {
		return err
	}
	r.Target = target
	r.Print = printPlan
	return r.Run(database, opts.ApplyOptions, w)
}

func openRepairs(opts options, _ string) (mbtool.ApplyRun[change, plan], error) {
	in, err := readInput(opts.repairsPath)
	if err != nil {
		return mbtool.ApplyRun[change, plan]{}, err
	}
	artists, releases := idsOf(in.entries)
	cleared := "nothing"
	if len(opts.clear) > 0 {
		cleared = strings.Join(opts.clear, ", ")
	}
	var now stored
	return mbtool.ApplyRun[change, plan]{
		Title: "Repair of artists matched to another act",
		Intro: fmt.Sprintf("Plan file: %s, digest %s, %d artists, %d releases\nDerived data to clear: %s\n", opts.repairsPath, in.digest, len(in.entries), len(releases), cleared),
		Lock:  func(tx *gorm.DB) error { return lockStored(tx, artists, releases) },
		Make: func(tx *gorm.DB) (p plan, err error) {
			if now, err = loadStored(tx, in.entries, opts.clear); err != nil {
				return plan{}, err
			}
			return planRepairs(in, opts.clear, now), nil
		},
		Preview: func(out *bytes.Buffer, tx *gorm.DB, p plan) error {
			printPlan(out, p)
			if err := printDerived(out, tx, in.entries, p, now); err != nil {
				return err
			}
			return printEffects(out, tx, p)
		},
	}, nil
}

func openSaved(opts options, target string) (mbtool.ApplyRun[change, plan], error) {
	fail := func(err error) (mbtool.ApplyRun[change, plan], error) { return mbtool.ApplyRun[change, plan]{}, err }
	saved, applied, err := mbtool.ReadSaved(opts.undoPath, checkSaved)
	if err != nil {
		return fail(err)
	}
	if saved.Target != target {
		return fail(fmt.Errorf("the run was made on %q, not on this database, %q", saved.Target, target))
	}
	intro := fmt.Sprintf("Record: %s, a %s, plan %q, %d artists\n", opts.undoPath, saved.Kind, saved.Plan, len(saved.Changes))
	if !applied {
		intro += "NOTE: the record does not say that this run was committed. What it lists may have come from another writer.\n"
	}
	return mbtool.ApplyRun[change, plan]{
		Title: fmt.Sprintf("Undo of a %s", saved.Kind), Intro: intro,
		Lock: func(tx *gorm.DB) error {
			var tags []uint
			for _, c := range saved.Changes {
				for _, r := range c.Releases {
					tags = append(tags, r.names()["tags"]...)
				}
			}
			if len(tags) == 0 {
				return nil
			}
			return lockTags(tx, `id IN ?`, tags)
		},
		Make: func(tx *gorm.DB) (plan, error) {
			now, err := loadStoredForUndo(tx, saved.Changes)
			if err != nil {
				return plan{}, err
			}
			return planUndo(saved.Changes, now), nil
		},
		Preview: func(out *bytes.Buffer, tx *gorm.DB, p plan) error {
			printPlan(out, p)
			return printEffects(out, tx, p)
		},
	}, nil
}
