// Command dedup-kexp-plays removes the extra stored copies of KEXP plays: a
// play (one KEXP play id on one KEXP station) stored under more than one
// episode keeps exactly one row and loses the others.
//
// Which copy stays:
//
//  1. KEXP's filing. Every episode holding a copy is fetched from KEXP with
//     the provider's FetchPlaylist, which returns the plays KEXP files under
//     that broadcast. When exactly one holder's answer returns the play, that
//     holder keeps its row.
//  2. The clock, when every holder answered but the answers name no holder or
//     several: the copy in the episode that started most recently at or
//     before the play's air time stays.
//  3. Equal starts: the copy in the episode with the lower id stays.
//
// A play is left alone, and listed, when its copies carry two different
// non-empty links in artist_id, release_id or label_id (a conflict); when a
// holder started less than filingSettleTime before the plan run; when any
// holder's fetch failed or a holder has no KEXP broadcast id; or, for a play
// the clock must decide, when a holder has no start, the copies disagree on
// the air time, or the clock cannot place it. Differences in KEXP's other
// per-row data never leave a play alone.
//
// Before a copy is removed, the kept row takes, in the same transaction, a
// link it lacks and every empty fill column a removed copy has a value in
// (the MusicBrainz ids and KEXP's text fields and release year), from the
// most recently created such copy; a non-empty value is never overwritten
// (see planKeptRowUpdate). That UPDATE of the kept row is the only write
// besides the deletes. No row is inserted or moved to another episode, and
// no dedup_key and no position is written.
//
// Usage:
//
//	go run ./cmd/dedup-kexp-plays --out plan.json --cache-dir kexp-cache    # plan (default): writes nothing to the database
//	go run ./cmd/dedup-kexp-plays --confirm --plan plan.json                # apply that plan
//	go run ./cmd/dedup-kexp-plays ... --env .env.stage                      # target a specific env
//
// The plan step reads the database in one read-only transaction, then fetches
// each affected episode from KEXP one at a time through the importer's
// provider, whose requests wait on its rate limiter. Each answer that lists
// plays for a broadcast that started at least a day earlier is saved in
// --cache-dir with the API it came from and when, and reused by a later run
// asking the same API, so an interrupted plan resumes; failed fetches, empty
// answers and answers for recent broadcasts are not saved and are asked
// again. The plan file names the database it was made against, every row to
// remove, the row kept for it, and the rule that decided.
//
// The apply step refuses a plan made against another database. It removes
// exactly the plan's rows, in batches of --batch-size plays, each batch in its
// own transaction; it never calls KEXP and never decides anything. Each row is
// re-checked first, and what fails a check is skipped and counted:
//
//   - the kept row is gone or is no longer the same KEXP play under the same
//     episode: the whole play is skipped;
//   - the kept row gained a different link than the one the plan moves onto
//     it: the whole play is skipped;
//   - a removed row is gone: that row is skipped;
//   - a removed row is no longer the same KEXP play under the same episode:
//     that row is skipped;
//   - a removed row carries a link, an admin mark, or a value in a fill column
//     the kept row would still have empty after its update: that row is
//     skipped. The plan fills every such column, so this happens only when
//     the rows changed since the plan.
//
// A failed batch rolls back and stops the run. Applying the same plan again
// removes nothing. Whenever a batch committed, episode play counts are
// reconciled.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"time"

	"github.com/joho/godotenv"
	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/catalog"
)

const (
	defaultBatchSize = 200
	maxBatchSize     = 5000
)

// options are the parsed command-line choices.
type options struct {
	confirm     bool
	planPath    string
	outPath     string
	cacheDir    string
	envFile     string
	kexpBaseURL string
	batchSize   int
}

func main() {
	var opts options
	flag.BoolVar(&opts.confirm, "confirm", false, "Apply the plan given with --plan (default: plan only, no database writes)")
	flag.StringVar(&opts.planPath, "plan", "", "Plan file to apply (with --confirm)")
	flag.StringVar(&opts.outPath, "out", "", "New file to receive the plan (plan step; never overwritten)")
	flag.StringVar(&opts.cacheDir, "cache-dir", "", "Directory holding each broadcast's KEXP answer, reused by a re-run (plan step)")
	flag.StringVar(&opts.envFile, "env", "", "Path to a .env file whose values override the shell; without it, .env.development or else .env fills only unset variables")
	flag.StringVar(&opts.kexpBaseURL, "kexp-base-url", "", "Loopback base URL of a fake KEXP API, for local testing only (plan step)")
	flag.IntVar(&opts.batchSize, "batch-size", defaultBatchSize, "Plays per apply transaction")
	flag.Parse()

	if err := validateOptions(opts); err != nil {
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
	database := db.GetDB()
	target, err := databaseIdentity(database)
	if err != nil {
		log.Fatalf("identify database: %v", err)
	}

	if opts.confirm {
		fmt.Printf("=== Remove doubled KEXP plays: APPLY ===\nTarget: ENVIRONMENT=%q db=%s\n\n", os.Getenv(config.EnvEnvironment), target)
		if err := runApply(database, opts, target, os.Stdout); err != nil {
			log.Fatalf("apply: %v", err)
		}
		return
	}

	fmt.Printf("=== Remove doubled KEXP plays: PLAN (no database writes) ===\nTarget: ENVIRONMENT=%q db=%s\n\n", os.Getenv(config.EnvEnvironment), target)
	counter := &countingTransport{base: http.DefaultTransport}
	provider, err := newProvider(opts.kexpBaseURL, counter)
	if err != nil {
		log.Fatal(err)
	}
	defer provider.Close()
	if err := runPlan(database, provider, counter, opts, target, os.Stdout); err != nil {
		log.Fatalf("plan: %v", err)
	}
}

// validateOptions rejects flag combinations the command refuses to run.
func validateOptions(opts options) error {
	switch {
	case opts.confirm && opts.planPath == "":
		return errors.New("--confirm requires --plan <file>: apply removes only the rows a reviewed plan names")
	case !opts.confirm && opts.planPath != "":
		return errors.New("--plan applies only with --confirm")
	case opts.confirm && (opts.outPath != "" || opts.cacheDir != "" || opts.kexpBaseURL != ""):
		return errors.New("--out, --cache-dir and --kexp-base-url belong to the plan step; apply reads only --plan")
	case !opts.confirm && opts.outPath == "":
		return errors.New("the plan step requires --out <new file>")
	case !opts.confirm && opts.cacheDir == "":
		return errors.New("the plan step requires --cache-dir <directory>")
	case opts.batchSize < 1 || opts.batchSize > maxBatchSize:
		return fmt.Errorf("--batch-size must be between 1 and %d", maxBatchSize)
	}
	if opts.kexpBaseURL != "" {
		if err := requireLoopback(opts.kexpBaseURL); err != nil {
			return err
		}
	}
	return nil
}

// requireLoopback accepts only an http(s) URL on a loopback host: a fake KEXP
// API is fetched with no rate limit, so the real API is never reached this way.
func requireLoopback(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("--kexp-base-url %q is not an http(s) URL", raw)
	}
	host := u.Hostname()
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("--kexp-base-url must be a loopback address, got host %q", host)
}

// newProvider returns the importer's KEXP provider, or one aimed at a local
// fake API. Both send every request through counter.
func newProvider(fakeBaseURL string, counter *countingTransport) (*catalog.KEXPProvider, error) {
	if fakeBaseURL == "" {
		// The real API: NewKEXPProvider paces every request on its own rate
		// limiter, as the importer does. Its client sets no Transport, so it
		// sends through http.DefaultTransport, which counter replaces; this
		// process makes no other HTTP requests, so every counted request is
		// one of the provider's.
		http.DefaultTransport = counter
		return catalog.NewKEXPProvider(), nil
	}
	return catalog.NewKEXPProviderWithClient(&http.Client{Timeout: 30 * time.Second, Transport: counter}, fakeBaseURL), nil
}

// countingTransport counts HTTP requests, the 404 answers among them, and the
// failures (a transport error or any other status than 200 and 404).
// FetchPlaylist reads a 404 on the broadcast detail as an empty answer and a
// 404 on a plays page as a failed fetch, so a 404 is counted on its own.
type countingTransport struct {
	base     http.RoundTripper
	requests atomic.Int64
	notFound atomic.Int64
	failures atomic.Int64
}

func (c *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.requests.Add(1)
	resp, err := c.base.RoundTrip(req)
	switch {
	case err != nil:
		c.failures.Add(1)
	case resp.StatusCode == http.StatusNotFound:
		c.notFound.Add(1)
	case resp.StatusCode != http.StatusOK:
		c.failures.Add(1)
	}
	return resp, err
}

// runPlan computes the plan and writes it to opts.outPath. It writes nothing
// to the database.
func runPlan(database *gorm.DB, fetcher playlistFetcher, counter *countingTransport, opts options, target string, w io.Writer) error {
	if _, err := os.Stat(opts.outPath); err == nil {
		return fmt.Errorf("plan file %s already exists; choose a new path", opts.outPath)
	}
	source := realKEXPSource
	if opts.kexpBaseURL != "" {
		source = opts.kexpBaseURL
	}
	cache, err := newAnswerCache(opts.cacheDir, source, time.Now)
	if err != nil {
		return err
	}
	// now is the plan run's time: it decides which holders started too
	// recently, and the plan records it as generated_at.
	now := time.Now().UTC()
	snap, err := loadSnapshot(database)
	if err != nil {
		return err
	}
	toFetch := episodesToFetch(snap, now)
	_, _ = fmt.Fprintf(w, "Doubled plays: %d, held by %d episodes; %d episodes to ask KEXP about (cache: %s)\n\n",
		len(snap.Plays), len(snap.Episodes), len(toFetch), opts.cacheDir)

	answers, stats, err := fetchAnswers(toFetch, snap.Episodes, fetcher, cache, w)
	if err != nil {
		return err
	}
	plan := buildPlan(snap, answers, stats, target, now)
	if counter != nil {
		plan.Summary.KEXPHTTPRequests = int(counter.requests.Load())
		plan.Summary.KEXPHTTPNotFound = int(counter.notFound.Load())
		plan.Summary.KEXPHTTPFailures = int(counter.failures.Load())
	}
	if err := writePlanFile(opts.outPath, plan); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(w)
	printSummary(w, plan.Summary)
	_, _ = fmt.Fprintf(w, "\nPlan written to %s. Nothing was written to the database.\nApply it with: --confirm --plan %s\n", opts.outPath, opts.outPath)
	return nil
}

// runApply removes the rows a plan names, then reconciles episode play counts
// whenever any batch committed, including when a later batch failed. target
// is the connected database's identity; a plan made against another database
// is refused before anything is read or written.
func runApply(database *gorm.DB, opts options, target string, w io.Writer) error {
	plan, err := readPlanFile(opts.planPath)
	if err != nil {
		return err
	}
	if plan.Database != target {
		return fmt.Errorf("plan %s was made against %q, but this run is connected to %q; make a new plan against this database (cached KEXP answers make it quick)",
			opts.planPath, plan.Database, target)
	}
	_, _ = fmt.Fprintf(w, "Plan %s: generated %s against %s; %d plays, %d rows to remove\n\n",
		opts.planPath, plan.GeneratedAt.Format(time.RFC3339), plan.Database, len(plan.Plays), plan.Summary.RowsToRemove)

	stats, applyErr := applyPlan(database, plan, opts.batchSize, w)
	printApplyStats(w, stats)
	if applyErr != nil {
		_, _ = fmt.Fprintf(w, "\nSTOPPED: %v\nThe batches above are committed. Applying the same plan again skips the rows already removed and goes on.\n", applyErr)
	}
	if stats.BatchesCommitted > 0 {
		corrected, err := catalog.NewRadioService(database).ReconcilePlayCounts()
		if err != nil {
			return errors.Join(applyErr, fmt.Errorf("rows removed, but reconciling episode play counts failed (the nightly radio janitor reconciles them): %w", err))
		}
		_, _ = fmt.Fprintf(w, "\nEpisode play counts reconciled: %d episodes corrected.\n", corrected)
		_, _ = fmt.Fprint(w, staleDerivedData)
	}
	return applyErr
}

// staleDerivedData names the data derived from radio_plays that still counts
// the removed rows until its own job next runs.
const staleDerivedData = `
Still stale until their own jobs next run:
  - derived tracks (radio_tracks): rebuilt by the radio tracks rebuild loop (RADIO_TRACKS_REBUILD_INTERVAL_HOURS)
  - radio co-play between artists (radio_artist_affinity and the artist links synced from it): rebuilt by the affinity cycle (RADIO_AFFINITY_INTERVAL_HOURS)
`

func printApplyStats(w io.Writer, s applyStats) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
	p("\n=== Apply result ===\n")
	p("Batches committed:                            %d\n", s.BatchesCommitted)
	p("Plays checked (kept row present):             %d\n", s.PlaysChecked)
	p("Rows removed:                                 %d\n", s.RowsRemoved)
	p("Kept rows updated:                            %d (artist %d, release %d, label %d, admin mark %d, rows with a value filled %d)\n",
		s.MovesApplied.PlaysWithMove, s.MovesApplied.Artist, s.MovesApplied.Release, s.MovesApplied.Label,
		s.MovesApplied.AdminSource, s.MovesApplied.KeptRowsWithFill)
	for _, col := range fillColumns {
		if n := s.MovesApplied.Fills[col]; n > 0 {
			p("  %-44s %d filled\n", col, n)
		}
	}
	p("Plays skipped, kept row gone or changed:      %d\n", s.PlaysSkippedKeptChanged)
	p("Plays skipped, match changed since the plan:  %d\n", s.PlaysSkippedMatchChanged)
	p("Rows skipped, already gone:                   %d\n", s.RowsSkippedGone)
	p("Rows skipped, changed since the plan:         %d\n", s.RowsSkippedChanged)
	p("Rows skipped, would lose a match:             %d\n", s.RowsSkippedWouldLoseMatch)
}

// databaseIdentity names the connected database as the server reports it,
// with no credentials: the database name and the cluster's system identifier,
// which a restore into another cluster does not carry, or the server address
// when the role may not read the identifier. Apply refuses a plan whose
// identity differs, so a plan made on one database never removes rows on
// another.
func databaseIdentity(database *gorm.DB) (string, error) {
	var name string
	if err := database.Raw(`SELECT current_database()`).Scan(&name).Error; err != nil {
		return "", fmt.Errorf("reading the database name: %w", err)
	}
	var system string
	if err := database.Raw(`SELECT system_identifier::text FROM pg_control_system()`).Scan(&system).Error; err == nil && system != "" {
		return fmt.Sprintf("%s (cluster %s)", name, system), nil
	}
	var addr *string
	if err := database.Raw(`SELECT host(inet_server_addr())`).Scan(&addr).Error; err != nil {
		return "", fmt.Errorf("reading the server address: %w", err)
	}
	where := "local socket"
	if addr != nil {
		where = *addr
	}
	return fmt.Sprintf("%s at %s", name, where), nil
}

// loadEnv loads an explicit --env file over the shell's environment, or else
// the first of .env.development / .env without overriding it.
func loadEnv(envFile string) {
	if envFile != "" {
		if err := godotenv.Overload(envFile); err != nil {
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
	log.Println("no .env loaded; using process environment")
}
