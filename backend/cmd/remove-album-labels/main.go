// Command remove-album-labels takes wrong labels off albums, from a list that a
// person reviewed, and can put them back.
//
// Usage:
//
//	# Dry run (default): prints the plan and its digest.
//	go run ./cmd/remove-album-labels --env <file> --list <list.json>
//	go run ./cmd/remove-album-labels --env <file> --undo <record.jsonl>
//
//	# Write exactly the reviewed plan: the same command, and
//	    --confirm --expect-plan <digest> --record <new file.jsonl>
//
// The list is a JSON list with one entry for each album label:
//
//	[{"release_id": 5, "slug": "...", "title": "...", "label_id": 7, "label": "..."}]
//
// It deletes the row of release_labels for exactly that album and label, and with it
// the rows of release_label_assertions that say where it came from. The album, the
// label, the roster of the label, the tags and every other label of the album stay.
//
// It removes only an album label from before sources were kept: its one source is
// "unknown", without a person or a time. release_labels has no timestamp, and every
// later writer records itself as a source, so any other source means that the row was
// added again or confirmed after it was reviewed, and it is skipped. So is one whose
// album or label is gone or renamed, whose album has another address, or that is gone
// already. An undo puts the one source back as it was, so what it put back can be
// removed again.
//
// --confirm plans again with the albums, the labels and what is between them closed
// to other writers, and writes only when the digest equals --expect-plan, in one
// transaction. Reads go on. The changes, with a full copy of each deleted row, go to
// --record before the commit; its last line says "applied" once the commit succeeded.
// That file is the only copy: keep it, outside the repository, which is public.
//
// The undo puts back both rows with every value they had. It skips an album label
// that is there again, and one whose album or label is gone. A new name of either
// keeps nothing back.
//
// It opens no connection but to the database. What follows from a removal, and the
// other way round from an undo:
//
//   - The pages of the album and of the label are refreshed, by the triggers on the
//     table. The page of an artist shows a label for each album too, and follows when
//     its stored copy runs out.
//   - No count is stored: the number of albums of a label is counted when it is read.
//   - Nobody is told of an album label that an undo puts back. The weekly roundup of
//     followed labels has only what the writer of a label puts in
//     label_release_alert_batch, which this command does not.
//   - The lists that show one label of an album show another one, or none. No read is
//     ordered, so after an undo they can show another one than before.
//   - A notification filter on a label matches a show when an artist on it has an
//     album on the label or is on its roster. It matches fewer later shows. The dry
//     run counts those filters.
//   - No revision and no audit entry is written, and updated_at does not move, as with
//     the other commands that write a reviewed plan.
//
// Nothing stored says that a label was refused, so it can be added again. By a person
// or the ph CLI it counts as a new label, and on an album of these days it is in the
// roundup, as it is by apply-musicbrainz-labels when the album has its exact day.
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

	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct {
	mbtool.ApplyOptions

	listPath string
	undoPath string
}

func parseOptions(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("remove-album-labels", flag.ContinueOnError)
	o.AddFlags(flags)
	flags.StringVar(&o.listPath, "list", "", "The reviewed list of album labels to remove")
	flags.StringVar(&o.undoPath, "undo", "", "Instead of --list: the record of the removal to undo")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if err := o.Check(flags); err != nil {
		return options{}, err
	}
	if (o.listPath == "") == (o.undoPath == "") {
		return options{}, errors.New("give either --list <list> or --undo <record>")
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

// source is what a run plans from: a list to remove, or a removal to undo.
type source struct {
	intro string
	// named are the album labels it names, before the database was looked at.
	named []albumLabel
	plan  func(stored) plan
}

func openList(path string) (source, error) {
	var list []albumLabel
	digest, err := mbtool.ReadReviewed(path, "list of album labels", &list)
	if err != nil {
		return source{}, err
	}
	if err := checkList(list); err != nil {
		return source{}, fmt.Errorf("%s: %w", path, err)
	}
	return source{
		intro: fmt.Sprintf("List: %s, digest %s, %d album labels\n", path, digest, len(list)),
		named: list,
		plan:  func(now stored) plan { return planRemoval(list, now) },
	}, nil
}

func openSaved(path, target string) (source, error) {
	saved, applied, err := mbtool.ReadSaved(path, checkSaved)
	if err != nil {
		return source{}, err
	}
	if saved.Target != target {
		return source{}, fmt.Errorf("the removal was made on %q, not on this database, %q", saved.Target, target)
	}
	from := source{
		intro: fmt.Sprintf("Record: %s, plan %q, %d removed\n", path, saved.Plan, len(saved.Changes)),
		plan:  func(now stored) plan { return planUndo(saved.Changes, now) },
	}
	if !applied {
		from.intro += "NOTE: the record does not say that this removal was committed. An album label it lists may have been removed by another writer.\n"
	}
	for _, c := range saved.Changes {
		from.named = append(from.named, c.albumLabel)
	}
	return from, nil
}

// run prints the plan and, on confirm, applies it. An error before the commit
// means nothing was written.
func run(ctx context.Context, database *gorm.DB, environment string, opts options, w io.Writer) error {
	database = mbtool.QuietSession(ctx, database)
	target, err := mbtool.Target(database, environment)
	if err != nil {
		return err
	}
	var from source
	if opts.undoPath != "" {
		from, err = openSaved(opts.undoPath, target)
	} else {
		from, err = openList(opts.listPath)
	}
	if err != nil {
		return err
	}
	return mbtool.ApplyRun[change, plan]{
		Title: "Wrong labels on our albums", Target: target, Intro: from.intro,
		Lock: mbtool.LockAlbumLabels,
		Make: func(tx *gorm.DB) (plan, error) {
			now, err := loadStored(tx, from.named)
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
