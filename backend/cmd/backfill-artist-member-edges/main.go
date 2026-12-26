// Command backfill-artist-member-edges derives member_of / side_project edges
// from MusicBrainz artist-rels for artists that have a musicbrainz_artist_id
// (PSY-1382).
//
// Mapping (documented in catalog/mb_artist_rels.go):
//
//	"member of band" → member_of
//	"is person"      → side_project (performance-name / legal-name links)
//
// Ended memberships are included. Peers without a local MBID match are skipped.
// A full run (no --limit) upserts and reconciles via PSY-1332; a --limit run
// upserts only (so it cannot wipe edges outside the sample).
//
// Artists are looked up in the nightly job's order: those with no recorded
// MusicBrainz answer for their current id first, then the oldest answer
// first, so --limit N takes the first N in that order. A --confirm run that
// saves its links records each definite answer, which moves those artists
// behind the rest in the next pass, the nightly one included; a dry run
// records nothing.
//
// Usage:
//
//	go run ./cmd/backfill-artist-member-edges                 # dry-run (default)
//	go run ./cmd/backfill-artist-member-edges --confirm       # apply + full reconcile
//	go run ./cmd/backfill-artist-member-edges --limit 20      # sample look-ups (dry-run)
//	go run ./cmd/backfill-artist-member-edges --env .env.stage
//
// With --dump the links come from an unpacked MusicBrainz download instead, and
// nothing is sent to MusicBrainz; dump.go says how that run differs:
//
//	go run ./cmd/backfill-artist-member-edges --dump <dir>    # dry run: prints the plan and its digest
//	go run ./cmd/backfill-artist-member-edges --dump <dir> --confirm --expect-plan <digest>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/signal"
	"syscall"

	"github.com/joho/godotenv"
	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbadapter"
	"psychic-homily-backend/internal/services/pipeline"
)

type options struct {
	confirm bool
	limit   int
	envFile string
	// fromDump is set when --dump was given, even with an empty value.
	fromDump          bool
	dumpDir           string
	expectPlan        string
	allowManyRemovals bool
}

// parseOptions reads the command line. The command takes no positional
// arguments, and one is refused rather than ignored: Go stops reading flags at
// the first, so a stray word, or a --dump whose dashes were mangled, would
// otherwise turn a run over a download into a live run against MusicBrainz.
func parseOptions(name string, args []string) (options, error) {
	var opts options
	flags := flag.NewFlagSet(name, flag.ExitOnError)
	flags.BoolVar(&opts.confirm, "confirm", false, "Apply changes (default: dry-run only)")
	flags.IntVar(&opts.limit, "limit", 0, "Max MBID artists to look up, oldest answer first (0 = all). Partial confirm upserts without stale-reconcile.")
	flags.StringVar(&opts.envFile, "env", "", "Path to .env file (defaults to .env.development / .env)")
	flags.StringVar(&opts.dumpDir, "dump", "", "Read the links from this unpacked MusicBrainz download (the directory that holds SCHEMA_SEQUENCE and mbdump/) and never call MusicBrainz")
	flags.StringVar(&opts.expectPlan, "expect-plan", "", "With --dump --confirm: the plan digest the reviewed dry run printed")
	flags.BoolVar(&opts.allowManyRemovals, "allow-many-removals", false, "With --dump --confirm: accept a plan that removes more links than the limit")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	flags.Visit(func(f *flag.Flag) { opts.fromDump = opts.fromDump || f.Name == "dump" })
	if flags.NArg() > 0 {
		return options{}, fmt.Errorf("unexpected argument %q; any flags after it were not read", flags.Arg(0))
	}
	return opts, opts.validate()
}

// validate refuses flags that do not fit together. An empty --dump, as an
// unset shell variable gives, is refused and not taken for no --dump.
func (o options) validate() error {
	if !o.fromDump {
		if o.dumpDir != "" || o.expectPlan != "" || o.allowManyRemovals {
			return errors.New("--expect-plan and --allow-many-removals go with --dump")
		}
		return nil
	}
	switch {
	case o.dumpDir == "":
		return errors.New("--dump needs the directory of an unpacked MusicBrainz download")
	case o.limit != 0:
		return errors.New("--limit does not go with --dump, which always plans every artist")
	case o.confirm && o.expectPlan == "":
		return errors.New("--confirm with --dump needs --expect-plan <digest from the reviewed dry run>")
	case !o.confirm && (o.expectPlan != "" || o.allowManyRemovals):
		return errors.New("--expect-plan and --allow-many-removals go with --confirm; a dry run writes nothing")
	}
	return nil
}

func main() {
	opts, err := parseOptions(os.Args[0], os.Args[1:])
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
	target := fmt.Sprintf("ENVIRONMENT=%q  db=%s", os.Getenv(config.EnvEnvironment), redactDBHost(cfg.Database.URL))
	if err := run(ctx, db.GetDB(), target, opts, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// run writes the --dump report to w; a run against MusicBrainz prints to stdout.
func run(ctx context.Context, database *gorm.DB, target string, opts options, w io.Writer) error {
	if opts.fromDump {
		return runFromDump(ctx, database, target, opts, w)
	}
	return runFromMusicBrainz(ctx, database, target, opts)
}

func runFromMusicBrainz(ctx context.Context, database *gorm.DB, target string, opts options) error {
	mode := "DRY RUN"
	if opts.confirm {
		mode = "LIVE"
	}
	fmt.Printf("=== Artist Member / Side-Project Edges from MusicBrainz (%s) — PSY-1382 ===\n", mode)
	fmt.Printf("Target: %s\n", target)
	if opts.limit > 0 {
		fmt.Printf("Limit: %d artists (lookup); peer resolution uses full MBID map\n", opts.limit)
	}
	fmt.Println()

	svc := catalog.NewArtistRelationshipService(database)
	// The adapter gives the pass its own retrying view of the client; it takes
	// the plain client because its send-once lookups use the client as given.
	svc.SetArtistRelsClient(mbadapter.NewArtistRelsAdapter(pipeline.NewMusicBrainzClient()))

	result, err := svc.DeriveMusicBrainzArtistRelsWithOptions(ctx, catalog.MusicBrainzArtistRelsOptions{
		Limit:  opts.limit,
		DryRun: !opts.confirm,
	})
	if err != nil {
		return fmt.Errorf("derive: %w", err)
	}

	fmt.Printf("Artists scanned:       %d\n", result.ArtistsScanned)
	fmt.Printf("Requests sent:         %d\n", result.RequestsSent)
	fmt.Printf("Lookups not attempted: %d\n", result.LookupsNotAttempted)
	fmt.Printf("Lookups failed:        %d\n", result.LookupsFailed)
	fmt.Printf("  gave up (declined):  %d\n", result.LookupsGaveUp)
	fmt.Printf("  not found:           %d\n", result.LookupsNotFound)
	fmt.Printf("Declined, recovered:   %d\n", result.LookupsDeclinedRecovered)
	fmt.Printf("Retries:               %d\n", result.LookupRetries)
	fmt.Printf("Back-off wait:         %s\n", result.BackoffWait)
	fmt.Printf("Wait limit reached:    %t\n", result.BackoffWaitLimitReached)
	fmt.Printf("Lookups after limit:   %d\n", result.LookupsAfterWaitLimit)
	fmt.Printf("Peers skipped:         %d\n", result.PeersSkipped)
	fmt.Printf("member_of upserted:    %d\n", result.MemberOfUpserted)
	fmt.Printf("side_project upserted: %d\n", result.SideProjectUpserted)
	if !opts.confirm {
		fmt.Println("\nDry-run only — re-run with --confirm to write.")
	}
	return nil
}

func loadEnv(envFile string) {
	if envFile != "" {
		if err := godotenv.Load(envFile); err != nil {
			log.Fatalf("load env file %s: %v", envFile, err)
		}
		log.Printf("loaded env from %s", envFile)
		return
	}
	for _, ef := range []string{".env.development", ".env"} {
		if err := godotenv.Load(ef); err == nil {
			log.Printf("loaded env from %s", ef)
			return
		}
	}
}

func redactDBHost(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.Host == "" {
		return "(unparsed)"
	}
	return u.Host + u.Path
}
