// Command propose-musicbrainz-labels lists which of our labels an unpacked
// MusicBrainz download has on an album of ours that lacks them here. It only
// reports: the database session is read-only, there is no step that saves, and it
// never opens a connection to MusicBrainz.
//
// Usage:
//
//	go run ./cmd/propose-musicbrainz-labels --env <file> --dump <dir> --out labels.json \
//	    [--labels <mapping.json>] [--new-from-year 2026] [--exclude <file.json>]... \
//	    [--exclude-releases <file.json>]... [--exclude-albums <file.json>]...
//
// First it finds which MusicBrainz labels are ours. No label of ours has a
// MusicBrainz id, so every label with the name of one of ours, or nearly, is a
// candidate. What we have on the label, our albums and the artists on its roster,
// decides: at least three of those and one in ten must be on the candidate, and five
// times those of any other record label among them. Both of two are enough for the
// only record label. A company is
// never taken, and one with more than the winner leaves the label undecided. Nothing
// is proposed for a label that is not decided. The place and the years of both sides
// are shown and not used.
// --labels names a file that decides instead of the rule, for the labels it has,
// in the format that albumlabels.Mapping describes. The report has the choices of
// the rule in that format too, apart, for a person to confirm.
//
// Then it looks at the releases with a release group id. An album is on a label
// when an official or a promotional pressing is: bootlegs, pseudo-releases,
// withdrawn pressings and those without a status do not count. A label is proposed
// when it is on the earliest dated pressing that counts, or on every one. A label
// that is only on later pressings, such as those of a reissue or for another
// country, is listed apart, and so is one where the pressings do not show the order.
// An album can be on several of our labels, and each of them is a row of its own.
//
// A row is held back when a file excludes the release, the album for an artist it
// has here, or an artist it has here, when none of its artists here has a
// MusicBrainz id that is safe to act on, and when MusicBrainz credits none of the
// safe ones. Such an album is no evidence for a label either.
//
// A label stored on an album that the download does not have on it is listed and
// nothing else. The rosters of our labels are read as evidence and never proposed.
//
// --exclude, --exclude-releases and --exclude-albums name JSON lists in the
// formats that mbtool.Exclusion, mbtool.ReleaseExclusion and
// mbtool.AlbumExclusion describe. An exclusion of an artist who is gone counts for
// those of ours with the name.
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
	"slices"
	"syscall"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct {
	envFile, dumpDir, outPath, mappingPath string
	newFromYear                            int
	excludePaths                           []string
	excludeReleasePaths                    []string
	excludeAlbumPaths                      []string
}

// parseOptions refuses a stray argument: Go stops reading flags at the first,
// so the flags after it would be dropped without a word.
func parseOptions(args []string) (options, error) {
	opts := options{excludePaths: []string{}, excludeReleasePaths: []string{}, excludeAlbumPaths: []string{}}
	flags := flag.NewFlagSet("propose-musicbrainz-labels", flag.ContinueOnError)
	flags.StringVar(&opts.envFile, "env", "", "Path to the .env file that names the database and its ENVIRONMENT; its values override the shell (required)")
	flags.StringVar(&opts.dumpDir, "dump", "", "The unpacked MusicBrainz download: the directory that holds SCHEMA_SEQUENCE and mbdump/ (required)")
	flags.StringVar(&opts.outPath, "out", "", "New file to receive the report as JSON (required; never overwritten)")
	flags.StringVar(&opts.mappingPath, "labels", "", "JSON list of our labels with the MusicBrainz labels that each one is; it decides for those it names")
	flags.IntVar(&opts.newFromYear, "new-from-year", 2026, "The first year of the albums counted as new")
	mbtool.FilesFlag(flags, &opts.excludePaths, "exclude", "JSON list of artists whose MusicBrainz id is not to be trusted")
	mbtool.FilesFlag(flags, &opts.excludeReleasePaths, "exclude-releases", "JSON list of releases that get no label")
	mbtool.FilesFlag(flags, &opts.excludeAlbumPaths, "exclude-albums", "JSON list of albums (release groups), each with the artist who must not have it")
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
	r := albumlabels.Report{DryRun: true, GeneratedAt: time.Now().UTC(), NewFromYear: opts.newFromYear, MappingFile: opts.mappingPath, ExclusionFiles: opts.excludePaths,
		ReleaseExclusionFiles: opts.excludeReleasePaths, AlbumExclusionFiles: opts.excludeAlbumPaths, FieldExclusions: excluded.FieldEntries, Rules: rules}
	r.Download.Directory, r.Download.ExportedAt = opts.dumpDir, dump.ExportedAt.UTC()
	if r.Database, err = mbtool.Target(database, environment); err != nil {
		return err
	}
	mbtool.Say(w, "=== Our labels missing on our albums, from MusicBrainz: PROPOSALS (no database writes) ===\n")
	mbtool.Say(w, "Target: %s\nDownload: %s, exported %s\nMapping of the labels: %s\n", r.Database, opts.dumpDir, r.Download.ExportedAt.Format(time.RFC3339), cmp.Or(opts.mappingPath, "none, by the rule alone"))
	mbtool.Say(w, "Excluded artists: %d, from %d files; entries on one field, which count for nothing here: %d\n",
		len(excluded.Artists), len(opts.excludePaths), excluded.FieldEntries)
	mbtool.Say(w, "Excluded releases: %d, from %d files\n", len(excludedReleases), len(opts.excludeReleasePaths))
	mbtool.Say(w, "Excluded albums, each for one artist: %d, from %d files\n\n", len(excludedAlbums), len(opts.excludeAlbumPaths))

	from, err := loadOurs(database.WithContext(ctx))
	if err != nil {
		return err
	}
	names := map[uint]string{}
	var artistIDs, releaseGroupIDs []string
	for _, a := range from.artists {
		names[a.ArtistID] = a.Name
		if a.MBID != "" {
			artistIDs = append(artistIDs, a.MBID)
		}
	}
	if err := cmp.Or(excluded.CheckNames(names), excludedAlbums.CheckNames(names)); err != nil {
		return err
	}
	for _, release := range from.releases {
		if release.ReleaseGroupID != "" {
			releaseGroupIDs = append(releaseGroupIDs, release.ReleaseGroupID)
		}
	}
	switch {
	case len(from.labels) == 0:
		return errors.New("this database has no label; nothing to report")
	case len(releaseGroupIDs) == 0:
		return errors.New("no release in this database has a MusicBrainz release group id; nothing to report")
	}
	confirmed, err := albumlabels.ReadMapping(opts.mappingPath, from.labelNames())
	if err != nil {
		return err
	}

	ourNames := map[string]bool{}
	for _, l := range from.labels {
		ourNames[mbtool.ShortLabelName(l.Name)] = true
	}
	found, err := dump.FindLabels(ctx, func(name string) bool { return ourNames[mbtool.ShortLabelName(name)] }, confirmed.IDs())
	if err != nil {
		return err
	}
	if err := confirmed.ToCurrent(found.Current); err != nil {
		return err
	}
	var labelIDs, excludedIDs []string
	for _, l := range found.Labels {
		labelIDs = append(labelIDs, l.MBID)
	}
	for _, e := range excludedAlbums {
		excludedIDs = append(excludedIDs, e.ReleaseGroupID)
	}
	onLabels, onLabelsRows, err := dump.ReleaseGroupsOnLabels(ctx, labelIDs)
	if err != nil {
		return err
	}
	theirs, err := dump.LoadAlbumCredits(ctx, slices.Concat(releaseGroupIDs, excludedIDs), artistIDs)
	if err != nil {
		return err
	}
	pressings, err := dump.LoadAlbumPressings(ctx, slices.Concat(releaseGroupIDs, onLabels), artistIDs)
	if err != nil {
		return err
	}
	r.Download.Rows = mbdump.DistinctRows(found.Rows, onLabelsRows, theirs.Rows, pressings.Rows)

	d := newDecider(&r, from, theirs, pressings, exclusions{artists: excluded, releases: excludedReleases, albums: excludedAlbums})
	if err := d.weigh(candidatesOf(from.labels, found.Labels, confirmed), onLabels, confirmed); err != nil {
		return err
	}
	if err := d.decide(); err != nil {
		return err
	}
	count(&r)
	r.Sample = drawSample(r.Proposed, r.NewFromYear, sampleSize)
	printReport(w, r)
	if err := mbtool.WriteReport(opts.outPath, r); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}
	mbtool.Say(w, "\nReport written to %s. Nothing was written to the database.\n", opts.outPath)
	return nil
}
