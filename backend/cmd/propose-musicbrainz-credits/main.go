// Command propose-musicbrainz-credits lists the artists of ours that an unpacked
// MusicBrainz download credits on an album of ours that does not credit them. It
// only reports: the database session is read-only, there is no step that saves,
// and it never opens a connection to MusicBrainz.
//
// Usage:
//
//	go run ./cmd/propose-musicbrainz-credits --env <file> --dump <dir> --out credits.json \
//	    [--exclude <file.json>]... [--exclude-releases <file.json>]...
//
// It looks at the releases with a release group id, and takes the credit of the
// release group, not of single pressings. An artist of ours is the credited one
// when it has that artist's MusicBrainz id, or an old id merged into it.
//
// The text between the names decides the role:
//
//   - & , / and vs. x × + meets make the added artist main.
//   - feat. featuring ft. make everybody after the word featured.
//   - Any other text, such as "with" and "presents", is unclear. One unclear word
//     anywhere in a credit, or text after the last name, holds back everybody
//     whom that credit names.
//   - | and ; look like the first group but are not part of the decided rule, so
//     the credits that have one are held back in a group of their own.
//
// A missing credit is also held back when the id of the artist is on several of
// our artists, when the artist or the album is excluded, when the album credits
// another entry with the same name, when only another artist of ours has the
// credited name, when an artist the album has now is unsafe in that way or is not
// in MusicBrainz's credit, and when the album is a compilation.
// An artist of ours with a credited name but no id, or an id that is not to be
// trusted, is listed and never proposed: as held back, or beside the proposal when
// another artist of ours has the credited id.
// Various Artists and MusicBrainz's other special-purpose artists are passed
// over. A credit the album has keeps its role.
//
// --exclude names a JSON list of {"artist_id": 12, "field": "*", "reason": "..."},
// the format mbtool.Exclusion describes. A "name" in it must be ours. An entry on another field than "*" is
// about that field and holds back nothing here. --exclude-releases names a list of
// {"release_id": 34, "reason": "..."}, and holds back every credit on them.
//
// The JSON also holds a random sample of the proposals to check by hand.
package main

import (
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
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct {
	envFile, dumpDir, outPath string
	excludePaths              []string
	excludeReleasePaths       []string
}

// parseOptions refuses a stray argument: Go stops reading flags at the first,
// so the flags after it would be dropped without a word.
func parseOptions(args []string) (options, error) {
	opts := options{excludePaths: []string{}, excludeReleasePaths: []string{}}
	flags := flag.NewFlagSet("propose-musicbrainz-credits", flag.ContinueOnError)
	flags.StringVar(&opts.envFile, "env", "", "Path to the .env file that names the database and its ENVIRONMENT; its values override the shell (required)")
	flags.StringVar(&opts.dumpDir, "dump", "", "The unpacked MusicBrainz download: the directory that holds SCHEMA_SEQUENCE and mbdump/ (required)")
	flags.StringVar(&opts.outPath, "out", "", "New file to receive the report as JSON (required; never overwritten)")
	files := func(name, usage string, into *[]string) {
		flags.Func(name, usage+"; can be given several times", func(path string) error {
			if path == "" {
				return errors.New("it needs a file")
			}
			*into = append(*into, path)
			return nil
		})
	}
	files("exclude", "JSON list of artists whose MusicBrainz id is not to be trusted", &opts.excludePaths)
	files("exclude-releases", "JSON list of releases that get no credit", &opts.excludeReleasePaths)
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
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return err
	}
	r := credits.Report{DryRun: true, GeneratedAt: time.Now().UTC(), ExclusionFiles: opts.excludePaths, ReleaseExclusionFiles: opts.excludeReleasePaths,
		FieldExclusions: excluded.FieldEntries, Upcoming: mbtool.UpcomingRule, Rules: rules}
	r.Download.Directory, r.Download.ExportedAt = opts.dumpDir, dump.ExportedAt.UTC()
	if r.Database, err = mbtool.Target(database, environment); err != nil {
		return err
	}
	mbtool.Say(w, "=== Credits missing on our albums, from MusicBrainz: PROPOSALS (no database writes) ===\n")
	mbtool.Say(w, "Target: %s\nDownload: %s, exported %s\n", r.Database, opts.dumpDir, r.Download.ExportedAt.Format(time.RFC3339))
	mbtool.Say(w, "Excluded artists: %d, from %d files; entries on one field, which count for nothing here: %d\n",
		len(excluded.Artists), len(opts.excludePaths), excluded.FieldEntries)
	mbtool.Say(w, "Excluded albums: %d, from %d files\n\n", len(excludedReleases), len(opts.excludeReleasePaths))

	artists, albums, err := loadOurs(database.WithContext(ctx))
	if err != nil {
		return err
	}
	names := map[uint]string{}
	for _, a := range artists {
		names[a.ArtistID] = a.Name
	}
	if err := excluded.CheckNames(names); err != nil {
		return err
	}
	if len(albums) == 0 {
		return errors.New("no release in this database has a MusicBrainz release group id; nothing to report")
	}
	var artistIDs, releaseGroupIDs []string
	for _, a := range artists {
		if a.MBID != "" {
			artistIDs = append(artistIDs, a.MBID)
		}
	}
	for _, album := range albums {
		releaseGroupIDs = append(releaseGroupIDs, album.ReleaseGroupID)
	}
	theirs, err := dump.LoadAlbumCredits(ctx, releaseGroupIDs, artistIDs)
	if err != nil {
		return err
	}
	r.Download.Rows = theirs.Rows
	decideAll(&r, artists, albums, theirs, exclusions{artists: excluded.Artists, releases: excludedReleases})
	count(&r)
	r.Sample = drawSample(r.Proposed, sampleSize)
	printReport(w, r)
	if err := mbtool.WriteReport(opts.outPath, r); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}
	mbtool.Say(w, "\nReport written to %s. Nothing was written to the database.\n", opts.outPath)
	return nil
}
