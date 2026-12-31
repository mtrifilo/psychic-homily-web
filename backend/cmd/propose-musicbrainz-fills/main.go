// Command propose-musicbrainz-fills lists the empty links and places of our
// artists that an unpacked MusicBrainz download could fill. It only reports: the
// database session is read-only, there is no step that saves, and it never opens
// a connection to MusicBrainz or to any site it lists.
//
// Usage:
//
//	go run ./cmd/propose-musicbrainz-fills --env <file> --dump <dir> --out fills.json
//
// It looks at the artists that have a MusicBrainz id: first those with an
// upcoming show, the soonest first, then all others. An id that several of our
// artists have is left out and counted, and so is one that the download does not
// have or has merged into another.
//
// A field that has any value is never proposed for. For an empty link field:
//
//   - Only links that MusicBrainz does not mark as ended count, and only those
//     whose kind says that they are the artist's own page.
//   - The link must be a profile: no album, track, playlist, post or search.
//   - One that fits is proposed. When there are several, none is.
//   - One that another of our artists has, or would get, is not proposed, and
//     nor is one that MusicBrainz has at another artist too.
//
// A place is proposed only for an artist without city, state and country: the
// city where the artist began, or else the city of its area, with the state only
// in the US. A US state or a country alone is proposed where MusicBrainz has no
// more. That is the order of the artist location job, read more strictly: where
// the area is a district or a region, that job would store the country alone, and
// this lists the artist without a proposal. For a person, where the artist began
// is the place of birth, and a place that rests on nothing else is marked.
//
// Nothing is proposed for an artist whose stored links or country contradict the
// MusicBrainz artist, since the stored id may be wrong.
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

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

type options struct{ envFile, dumpDir, outPath string }

// parseOptions refuses a stray argument: Go stops reading flags at the first,
// so the flags after it would be dropped without a word.
func parseOptions(args []string) (options, error) {
	var opts options
	flags := flag.NewFlagSet("propose-musicbrainz-fills", flag.ContinueOnError)
	flags.StringVar(&opts.envFile, "env", "", "Path to the .env file that names the database and its ENVIRONMENT; its values override the shell (required)")
	flags.StringVar(&opts.dumpDir, "dump", "", "The unpacked MusicBrainz download: the directory that holds SCHEMA_SEQUENCE and mbdump/ (required)")
	flags.StringVar(&opts.outPath, "out", "", "New file to receive the report as JSON (required; never overwritten)")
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
	if err := mbtool.LoadNamedEnv(opts.envFile, config.EnvDatabaseURL, config.EnvEnvironment); err != nil {
		log.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	// Before connecting, whose error quotes a string it cannot parse.
	if _, err := pgconn.ParseConfig(cfg.Database.URL); err != nil {
		log.Fatalf("%s cannot be parsed", config.EnvDatabaseURL)
	}
	if err := db.ConnectReadOnly(cfg); err != nil {
		log.Fatalf("connect db: %v", err)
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
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return err
	}
	r := fills.Report{DryRun: true, GeneratedAt: time.Now().UTC(), Upcoming: mbtool.UpcomingRule, Rules: rules}
	r.Download.Directory, r.Download.ExportedAt = opts.dumpDir, dump.ExportedAt.UTC()
	if r.Database, err = mbtool.Target(database, environment); err != nil {
		return err
	}
	mbtool.Say(w, "=== Empty links and places that MusicBrainz could fill: PROPOSALS (no database writes) ===\n")
	mbtool.Say(w, "Target: %s\nDownload: %s, exported %s\n\n", r.Database, opts.dumpDir, r.Download.ExportedAt.Format(time.RFC3339))

	ours, err := loadArtists(database.WithContext(ctx))
	if err != nil {
		return err
	}
	var ids []string
	for _, a := range ours {
		if a.MBID != "" {
			ids = append(ids, a.MBID)
		}
	}
	if len(ids) == 0 {
		return errors.New("no artist in this database has a MusicBrainz id; nothing to report")
	}
	theirs, err := dump.LoadArtists(ctx, ids)
	if err != nil {
		return err
	}
	r.Download.Rows = theirs.Rows
	r.Artists, r.LeftOut = decideAll(ours, theirs)
	r.Counts = count(r.Artists, r.LeftOut)
	r.Sample = drawSample(r.Artists, sampleSize)
	printReport(w, r)
	if err := mbtool.WriteReport(opts.outPath, r); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}
	mbtool.Say(w, "\nReport written to %s. Nothing was written to the database.\n", opts.outPath)
	return nil
}
