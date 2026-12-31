// Command propose-musicbrainz-albums lists the albums and EPs by artists of ours
// that an unpacked MusicBrainz download has and we lack, with their first date,
// credits and label. It only reports: the database session is read-only, there is
// no step that saves, and it never opens a connection to MusicBrainz.
//
// Usage:
//
//	go run ./cmd/propose-musicbrainz-albums --env <file> --dump <dir> --out albums.json \
//	    [--new-from-year 2026] [--exclude <file.json>]... [--exclude-releases <file.json>]... \
//	    [--exclude-albums <file.json>]...
//
// An album is a MusicBrainz release group of the type Album or EP without a
// secondary type such as Live or Compilation, that credits an artist of ours whose
// MusicBrainz id is safe: on no other artist of ours, not excluded, and in the
// download. We have it when a release of ours has its id, or an old id merged into
// it. One with nothing but bootlegs and pseudo-releases is left out.
//
// An album is held back, with the reasons, when it is excluded for an artist it
// credits, when a release of ours without an id that can be compared has nearly the
// same title and the same artist, when one with another id or another album of the
// report has the title, artist and type, whatever the year, when a release that has
// its id is excluded, when the credit names another artist of ours whose id is not safe,
// when an artist of ours does not have the credited name and another one does,
// when all of ours on it are guests, when it has no official pressing, when it
// may be older than its date, and when a joining word of the credit is
// not in the rule of mbtool.ReadCredit. Artists that we lack are named and never
// proposed.
//
// The date is the earliest one of the official pressings, with a month or a day
// only where MusicBrainz has them.
//
// A label is proposed when exactly one label on the pressings, bootlegs left out,
// has the name of one of ours and no other label has that name. Two or more, and
// names that are shared or only nearly the same, are listed and not proposed.
//
// --exclude names a JSON list of artists and --exclude-releases one of releases,
// in the formats that mbtool.Exclusion and mbtool.ReleaseExclusion describe.
// --exclude-albums names a list of mbtool.AlbumExclusion: albums that one artist of
// ours must not get. One that also credits another artist of ours is held back
// too. An exclusion of an artist who is gone counts for those of ours with the name.
package main

import (
	"cmp"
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

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct {
	envFile, dumpDir, outPath string
	newFromYear               int
	excludePaths              []string
	excludeReleasePaths       []string
	excludeAlbumPaths         []string
}

// parseOptions refuses a stray argument: Go stops reading flags at the first,
// so the flags after it would be dropped without a word.
func parseOptions(args []string) (options, error) {
	opts := options{excludePaths: []string{}, excludeReleasePaths: []string{}, excludeAlbumPaths: []string{}}
	flags := flag.NewFlagSet("propose-musicbrainz-albums", flag.ContinueOnError)
	flags.StringVar(&opts.envFile, "env", "", "Path to the .env file that names the database and its ENVIRONMENT; its values override the shell (required)")
	flags.StringVar(&opts.dumpDir, "dump", "", "The unpacked MusicBrainz download: the directory that holds SCHEMA_SEQUENCE and mbdump/ (required)")
	flags.StringVar(&opts.outPath, "out", "", "New file to receive the report as JSON (required; never overwritten)")
	flags.IntVar(&opts.newFromYear, "new-from-year", 2026, "The first year of the albums listed as new, ahead of the older ones")
	mbtool.FilesFlag(flags, &opts.excludePaths, "exclude", "JSON list of artists whose MusicBrainz id is not to be trusted")
	mbtool.FilesFlag(flags, &opts.excludeReleasePaths, "exclude-releases", "JSON list of releases that may be there for the wrong artist")
	mbtool.FilesFlag(flags, &opts.excludeAlbumPaths, "exclude-albums", "JSON list of albums (release groups), each with the artist who must not get it")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	switch {
	case flags.NArg() > 0:
		return options{}, fmt.Errorf("unexpected argument %q; any flags after it were not read", flags.Arg(0))
	case opts.envFile == "":
		return options{}, errors.New("--env <file> is required; it names the database to read")
	case opts.dumpDir == "":
		return options{}, errors.New("--dump <directory of an unpacked MusicBrainz download> is required")
	case opts.outPath == "":
		return options{}, errors.New("--out <new file> is required")
	case opts.newFromYear < mbdump.MinYear || opts.newFromYear > mbdump.MaxYear:
		return options{}, fmt.Errorf("--new-from-year is a year from %d to %d", mbdump.MinYear, mbdump.MaxYear)
	}
	return opts, nil
}

func main() {
	opts, err := parseOptions(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		log.Fatal(err)
	}
	if err := mbtool.Connect(opts.envFile, db.ConnectReadOnly); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, db.GetDB(), os.Getenv(config.EnvEnvironment), opts, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, database *gorm.DB, environment string, opts options, w io.Writer) error {
	if err := mbtool.CheckOutPath(opts.outPath); err != nil {
		return err
	}
	excluded, err := mbtool.ReadExclusions(opts.excludePaths)
	if err != nil {
		return err
	}
	excludedReleases, err := mbtool.ReadReleaseExclusions(opts.excludeReleasePaths)
	if err != nil {
		return err
	}
	excludedAlbums, err := mbtool.ReadAlbumExclusions(opts.excludeAlbumPaths)
	if err != nil {
		return err
	}
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return err
	}
	r := albums.Report{DryRun: true, GeneratedAt: time.Now().UTC(), NewFromYear: opts.newFromYear, ExclusionFiles: opts.excludePaths,
		ReleaseExclusionFiles: opts.excludeReleasePaths, AlbumExclusionFiles: opts.excludeAlbumPaths, FieldExclusions: excluded.FieldEntries, Upcoming: mbtool.UpcomingRule, Rules: rules}
	r.Download.Directory, r.Download.ExportedAt = opts.dumpDir, dump.ExportedAt.UTC()
	if r.Database, err = mbtool.Target(database, environment); err != nil {
		return err
	}
	mbtool.Say(w, "=== Albums and EPs we lack, from MusicBrainz: PROPOSALS (no database writes) ===\n")
	mbtool.Say(w, "Target: %s\nDownload: %s, exported %s\n", r.Database, opts.dumpDir, r.Download.ExportedAt.Format(time.RFC3339))
	mbtool.Say(w, "Excluded artists: %d, from %d files; entries on one field, which count for nothing here: %d\n",
		len(excluded.Artists), len(opts.excludePaths), excluded.FieldEntries)
	mbtool.Say(w, "Excluded releases: %d, from %d files\n", len(excludedReleases), len(opts.excludeReleasePaths))
	mbtool.Say(w, "Excluded albums, each for one artist: %d, from %d files\n\n", len(excludedAlbums), len(opts.excludeAlbumPaths))

	from, err := loadOurs(database.WithContext(ctx))
	if err != nil {
		return err
	}
	names := map[uint]string{}
	var artistIDs []string
	for _, a := range from.artists {
		names[a.ArtistID] = a.Name
		if a.MBID != "" {
			artistIDs = append(artistIDs, a.MBID)
		}
	}
	if err := cmp.Or(excluded.CheckNames(names), excludedAlbums.CheckNames(names)); err != nil {
		return err
	}
	if len(artistIDs) == 0 {
		return errors.New("no artist in this database has a MusicBrainz id; nothing to report")
	}

	labels := newOurLabels(from.labels)
	found, err := dump.FindAlbums(ctx, artistIDs, labels.isLike)
	if err != nil {
		return err
	}
	var groups []string
	for _, f := range found.Albums {
		groups = append(groups, f.MBID)
	}
	for _, release := range from.releases {
		if release.ReleaseGroupID != "" {
			groups = append(groups, release.ReleaseGroupID)
		}
	}
	for _, e := range excludedAlbums {
		groups = append(groups, e.ReleaseGroupID)
	}
	theirs, err := dump.LoadAlbumCredits(ctx, groups, artistIDs)
	if err != nil {
		return err
	}
	d := newDecider(&r, from, labels, found, theirs, exclusions{artists: excluded, releases: excludedReleases, albums: excludedAlbums})
	candidates := d.choose(found.Albums, theirs)
	groups = nil
	for _, c := range candidates {
		groups = append(groups, c.MBID)
	}
	pressings, err := dump.LoadAlbumPressings(ctx, groups, nil)
	if err != nil {
		return err
	}
	r.Download.Rows = tableRows(found.Rows, theirs.Rows, pressings.Rows)
	if err := d.decide(candidates, pressings.OfReleaseGroup); err != nil {
		return err
	}
	count(&r)
	r.Sample = drawSample(r.Proposed, sampleSize)
	printReport(w, r)
	if err := mbtool.WriteReport(opts.outPath, r); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}
	mbtool.Say(w, "\nReport written to %s. Nothing was written to the database.\n", opts.outPath)
	return nil
}

// tableRows gives each table once, in the order first read.
func tableRows(reads ...[]mbdump.TableRows) []mbdump.TableRows {
	out, seen := []mbdump.TableRows{}, map[string]bool{}
	for _, read := range reads {
		for _, t := range read {
			if !seen[t.Table] {
				out, seen[t.Table] = append(out, t), true
			}
		}
	}
	return out
}
