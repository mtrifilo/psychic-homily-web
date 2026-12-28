// Command propose-musicbrainz-ids proposes a MusicBrainz id for each of our
// artists that has an upcoming show and no id, from an unpacked MusicBrainz
// download. It only reports: it reads the database in one read-only
// transaction, has no apply step, and never opens a connection to MusicBrainz.
//
// Usage:
//
//	go run ./cmd/propose-musicbrainz-ids --dump <dir> --out proposals.json
//	go run ./cmd/propose-musicbrainz-ids --dump <dir> --out proposals.json --env .env.stage
//
// Each artist gets one entry, the soonest next show first:
//
//   - Tier 1: the name and a stored web link agree, with one MusicBrainz artist
//     only.
//   - Tier 2: one MusicBrainz artist has the name, and at least one fact that
//     does not come from the name agrees: our stored home city or state, a show
//     in the artist's MusicBrainz city, a shared bill with an artist that
//     MusicBrainz links to it, or a shared label.
//   - Tier 3: one MusicBrainz artist has the name and nothing else is known to
//     agree. A shared name is often a coincidence, so these are not to be
//     applied.
//   - No tier: several MusicBrainz artists may fit, or the name is only another
//     name of one, or none has it. Candidates are listed, never chosen.
//
// Upcoming means approved, not cancelled, and dated at or after the moment of
// the read, as in report-musicbrainz-labels --order next-show.
//
// What we stored from a MusicBrainz artist of the same name agrees with that
// artist by itself, so it is listed as not counted: a home, a label or an
// accepted link suggestion recorded as MusicBrainz's. The origin of any other
// stored link is not recorded, so tier 1 can still hold such a link.
//
// Evidence against, such as another account on the same platform or a home in
// another country, is listed beside the evidence for and does not change the
// tier. A stored home that agrees on the country alone is neither.
//
// The JSON also holds a random sample of tiers 1 and 2 to check by hand.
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
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/mbdump"
)

type options struct{ envFile, dumpDir, outPath string }

// parseOptions refuses a stray argument: Go stops reading flags at the first,
// so the flags after it would be dropped without a word.
func parseOptions(args []string) (options, error) {
	var opts options
	flags := flag.NewFlagSet("propose-musicbrainz-ids", flag.ContinueOnError)
	flags.StringVar(&opts.envFile, "env", "", "Path to a .env file whose values override the shell; without it, .env.development or else .env fills only unset variables")
	flags.StringVar(&opts.dumpDir, "dump", "", "The unpacked MusicBrainz download: the directory that holds SCHEMA_SEQUENCE and mbdump/ (required)")
	flags.StringVar(&opts.outPath, "out", "", "New file to receive the report as JSON (required; never overwritten)")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	switch {
	case flags.NArg() > 0:
		return options{}, fmt.Errorf("unexpected argument %q; any flags after it were not read", flags.Arg(0))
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
	loadEnv(opts.envFile)
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if err := db.Connect(cfg); err != nil {
		log.Fatalf("connect db: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, db.GetDB(), os.Getenv(config.EnvEnvironment), opts, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, database *gorm.DB, environment string, opts options, w io.Writer) error {
	if err := checkOutPath(opts.outPath); err != nil {
		return err
	}
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return err
	}
	r := report{DryRun: true, GeneratedAt: time.Now().UTC(), Limits: limits,
		Upcoming: "approved, not cancelled, dated at or after the moment of the read"}
	r.Download.Directory, r.Download.ExportedAt = opts.dumpDir, dump.ExportedAt.UTC()
	identity, err := databaseIdentity(database)
	if err != nil {
		return err
	}
	r.Database = fmt.Sprintf("ENVIRONMENT=%q db=%s", environment, identity)
	say(w, "=== MusicBrainz ids for artists with an upcoming show: PROPOSALS (no database writes) ===\n")
	say(w, "Target: %s\nDownload: %s, exported %s\n\n", r.Database, opts.dumpDir, r.Download.ExportedAt.Format(time.RFC3339))

	ours, err := loadSnapshot(database.WithContext(ctx))
	if err != nil {
		return err
	}
	found, err := dump.LoadNamesakes(ctx, query(ours))
	if err != nil {
		return err
	}
	r.Download.Rows = found.Rows
	r.Artists = decideAll(ours, found)
	r.Counts = count(r.Artists)
	r.Sample = drawSample(r.Artists, sampleSize)
	printReport(w, r)
	if err := writeReport(opts.outPath, r); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}
	say(w, "\nReport written to %s. Nothing was written to the database.\n", opts.outPath)
	return nil
}

// query asks the download for every name of ours, and for the links to every
// artist that shares a bill with one of them.
func query(ours *snapshot) mbdump.NamesakeQuery {
	q := mbdump.NamesakeQuery{Key: nameKey, Names: map[string]bool{}}
	peers := map[string]bool{}
	for _, a := range ours.Artists {
		q.Names[nameKey(a.Name)] = true
		for mbid := range a.Bills {
			peers[mbid] = true
		}
	}
	q.Peers = sortedKeys(peers)
	return q
}

// databaseIdentity names the database as its server reports it, so a report
// cannot pass for one of another server. A role that may not read the cluster's
// identifier gets the address instead.
func databaseIdentity(database *gorm.DB) (string, error) {
	var name, server string
	if err := database.Raw(`SELECT format('%s (oid %s)', datname, oid) FROM pg_database WHERE datname = current_database()`).Scan(&name).Error; err != nil {
		return "", fmt.Errorf("reading the database's name: %w", err)
	}
	quiet := database.Session(&gorm.Session{Logger: gormlogger.Discard})
	if err := quiet.Raw(`SELECT 'cluster ' || system_identifier FROM pg_control_system()`).Scan(&server).Error; err == nil && server != "" {
		return name + ", " + server, nil
	}
	if err := database.Raw(`SELECT coalesce(host(inet_server_addr()) || ':' || inet_server_port(), 'local socket')`).Scan(&server).Error; err != nil {
		return "", fmt.Errorf("reading the server's address: %w", err)
	}
	return name + " at " + server, nil
}

// loadEnv loads an explicit --env file over the shell's environment, or else
// the first of .env.development and .env without overriding it. An explicit
// file must name the database: only the keys it holds are set, so without one
// the shell's database would be read under the file's ENVIRONMENT.
func loadEnv(envFile string) {
	if envFile != "" {
		if err := loadNamedEnv(envFile); err != nil {
			log.Fatal(err)
		}
		return
	}
	for _, name := range []string{".env.development", ".env"} {
		if godotenv.Load(name) == nil {
			log.Printf("loaded env from %s", name)
			return
		}
	}
	log.Print("no .env loaded; using the process environment")
}

func loadNamedEnv(envFile string) error {
	values, err := godotenv.Read(envFile)
	if err != nil {
		// The parser's error quotes the line, which may hold a secret.
		return fmt.Errorf("env file %s could not be read or parsed", envFile)
	}
	if strings.TrimSpace(values[config.EnvDatabaseURL]) == "" {
		return fmt.Errorf("env file %s sets no %s; it must name the database", envFile, config.EnvDatabaseURL)
	}
	return godotenv.Overload(envFile)
}
