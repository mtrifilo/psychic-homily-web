// Command refetch-kexp-playlists re-fetches, once, the KEXP playlists that
// settled 'complete' inside their settle tail: a complete KEXP episode with a
// stored end whose last playlist fetch ran before ends_at +
// catalogm.RadioPlaylistSettleTail. KEXP can file a play under a broadcast
// after that fetch, and a complete playlist is never fetched again, so such a
// play is stored nowhere until this step fetches the episode once more.
//
// Which episodes are listed: on a station whose playlist source is KEXP's API,
// playlist_state 'complete', an external id and an ends_at, a
// playlist_fetched_at inside [--since, --until) and before ends_at plus the
// settle tail, and a tail that has passed when the run starts. Episodes in the
// window whose tail has not passed are counted and reported as not listed yet,
// with the instant from which a run includes them, so run the step at least one
// settle tail after the server that settles inside the tail has stopped.
// Episodes with no stored end have no tail and are never listed.
//
// Usage:
//
//	go run ./cmd/refetch-kexp-playlists --env FILE --since 2026-12-21T05:30:00Z                          # dry run (default): lists, fetches nothing, writes nothing
//	go run ./cmd/refetch-kexp-playlists --env FILE --since 2026-12-21T05:30:00Z --confirm --expect N     # re-fetch each listed episode once
//	go run ./cmd/refetch-kexp-playlists ... --until 2026-12-23T00:00:00Z                                 # end of the window (default: now)
//
// --expect is required with --confirm: the number of episodes the dry run
// listed. A live run that lists a different number refuses to fetch anything,
// so it never acts on an episode the operator was not shown.
//
// --env is required on every run, dry run included: the file names the
// database, overrides an exported DATABASE_URL, and is refused when it sets no
// DATABASE_URL. Dry-run with the same --env you will confirm with. The target
// (ENVIRONMENT and host/dbname, no credentials) is printed before anything is
// read.
//
// --confirm fetches each listed episode from KEXP one at a time through the
// importer's provider, whose requests wait on its own rate limiter (not shared
// with a running server's, so KEXP can see both at once), and inserts
// the plays the episode does not hold yet (ON CONFLICT DO NOTHING), then
// matches them. For each episode it prints how many plays it added. When the
// fetch returned plays it sets play_count to at least the stored row count
// and stamps playlist_fetched_at with the run's start, which is past the
// episode's tail, so a later run does not list it again; running the step
// twice adds nothing the second time. An episode whose fetch returned no plays
// is left listed. The first fetch that fails stops the run; the episodes
// re-fetched before it stay done and are no longer listed, so dry-run again
// and confirm with the new count to go on.
// playlist_state is not written: a listed episode stays 'complete'.
//
// Run order with cmd/dedup-kexp-plays: a re-fetch inserts every play KEXP's
// answer lists for the episode, including one that dedup removed from this
// episode because another episode on the station holds the same KEXP play id.
// The run counts, for each re-fetched episode, the stored plays another episode
// on the station also holds; run the dedup plan step after this step when it
// reports any, and again once every holder started more than 24 hours earlier
// (dedup leaves younger holders alone).
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/catalog"
)

// options are the parsed command-line choices.
type options struct {
	envFile     string
	confirm     bool
	since       time.Time
	until       time.Time // zero: the run's start
	expect      int       // with confirm: the episode count the dry run listed; -1 when unset
	kexpBaseURL string
}

func main() {
	var (
		opts             options
		sinceRaw, untilR string
	)
	flag.StringVar(&opts.envFile, "env", "", "Path to the .env file that names the database (required, on dry runs too)")
	flag.BoolVar(&opts.confirm, "confirm", false, "Re-fetch each listed episode once (default: dry run, list only)")
	flag.StringVar(&sinceRaw, "since", "", "Start of the window, RFC 3339 (required): episodes whose playlist settled at or after it")
	flag.StringVar(&untilR, "until", "", "End of the window, RFC 3339, exclusive (default: now)")
	flag.IntVar(&opts.expect, "expect", -1, "With --confirm (required): the number of episodes the dry run listed")
	flag.StringVar(&opts.kexpBaseURL, "kexp-base-url", "", "Loopback base URL of a fake KEXP API (an IP literal), for local testing only")
	flag.Parse()

	if err := parseOptions(&opts, sinceRaw, untilR); err != nil {
		log.Fatal(err)
	}
	if err := loadNamedEnv(opts.envFile); err != nil {
		log.Fatal(err)
	}
	log.Printf("loaded env from %s (authoritative)", opts.envFile)
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if err := db.Connect(cfg); err != nil {
		log.Fatalf("connect db: %v", err)
	}

	mode := "DRY RUN"
	if opts.confirm {
		mode = "LIVE"
	}
	fmt.Printf("=== Re-fetch KEXP playlists settled inside their tail (%s) ===\n", mode)
	fmt.Printf("Target: ENVIRONMENT=%q db=%s\n\n", os.Getenv(config.EnvEnvironment), redactDBHost(cfg.Database.URL))

	// A dry run gets no provider, so it cannot fetch.
	var provider catalog.RadioPlaylistProvider
	if opts.confirm {
		kexp := newProvider(opts.kexpBaseURL)
		defer kexp.Close()
		provider = kexp
	}
	if err := run(db.GetDB(), provider, opts, time.Now().UTC(), os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// parseOptions checks the flags and fills the window from the raw values.
func parseOptions(opts *options, sinceRaw, untilRaw string) error {
	if strings.TrimSpace(opts.envFile) == "" {
		return errors.New("--env is required on every run, dry run included: the file that names the database; " +
			"dry-run with the same --env you will confirm with")
	}
	if strings.TrimSpace(sinceRaw) == "" {
		return errors.New("--since is required: the start of the window, RFC 3339 (for example 2026-12-21T05:30:00Z)")
	}
	since, err := time.Parse(time.RFC3339, sinceRaw)
	if err != nil {
		return fmt.Errorf("--since %q is not an RFC 3339 time: %w", sinceRaw, err)
	}
	opts.since = since.UTC()
	if strings.TrimSpace(untilRaw) != "" {
		until, err := time.Parse(time.RFC3339, untilRaw)
		if err != nil {
			return fmt.Errorf("--until %q is not an RFC 3339 time: %w", untilRaw, err)
		}
		if !until.After(since) {
			return fmt.Errorf("--until %s is not after --since %s", untilRaw, sinceRaw)
		}
		opts.until = until.UTC()
	}
	if opts.confirm && opts.expect < 0 {
		return errors.New("--confirm needs --expect N: the number of episodes the dry run listed")
	}
	if !opts.confirm && opts.expect >= 0 {
		return errors.New("--expect applies only with --confirm")
	}
	if opts.kexpBaseURL != "" {
		if !opts.confirm {
			return errors.New("--kexp-base-url applies only with --confirm: a dry run fetches nothing")
		}
		if err := requireLoopback(opts.kexpBaseURL); err != nil {
			return err
		}
	}
	return nil
}

// newProvider returns the importer's KEXP provider, or one aimed at a local
// fake API that reaches only loopback hosts.
func newProvider(fakeBaseURL string) *catalog.KEXPProvider {
	if fakeBaseURL == "" {
		return catalog.NewKEXPProvider()
	}
	return catalog.NewKEXPProviderWithClient(&http.Client{Timeout: 30 * time.Second, Transport: loopbackOnly{base: http.DefaultTransport}}, fakeBaseURL)
}

// requireLoopback accepts only an http(s) URL on a loopback IP literal: a fake KEXP
// API is fetched with no rate limit, so the real API is never reached this way.
func requireLoopback(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("--kexp-base-url %q is not an http(s) URL", raw)
	}
	if host := u.Hostname(); !isLoopbackHost(host) {
		return fmt.Errorf("--kexp-base-url must be a loopback IP address such as 127.0.0.1, got host %q", host)
	}
	return nil
}

// isLoopbackHost accepts loopback IP literals only; a name such as "localhost"
// is resolved elsewhere and could point anywhere.
func isLoopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackOnly sends only requests to loopback hosts, so an absolute next link
// or a redirect from a fake KEXP API never reaches the real one.
type loopbackOnly struct{ base http.RoundTripper }

func (l loopbackOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if !isLoopbackHost(req.URL.Hostname()) {
		return nil, fmt.Errorf("refusing a request to %s: with --kexp-base-url only loopback hosts are reached", req.URL.Host)
	}
	return l.base.RoundTrip(req)
}

// loadNamedEnv makes the file named by --env decide the database. It uses
// Overload, not Load, because Load skips keys already set in the process, so an
// exported DATABASE_URL would win over the file. Overload sets only the keys
// the file defines, so a file without DATABASE_URL is refused rather than
// leaving the shell's or the default database in charge.
func loadNamedEnv(envFile string) error {
	values, err := godotenv.Read(envFile)
	if err != nil {
		// The parser's error can quote the offending line, which may hold a secret.
		return fmt.Errorf("read env file %s: it could not be read or parsed (details withheld; they may quote a secret)", envFile)
	}
	if strings.TrimSpace(values["DATABASE_URL"]) == "" {
		return fmt.Errorf("env file %s sets no DATABASE_URL; it must name the database", envFile)
	}
	if err := godotenv.Overload(envFile); err != nil {
		return fmt.Errorf("load env file %s: it could not be loaded", envFile)
	}
	return nil
}

// redactDBHost returns "host[/dbname]" from a database URL, dropping the
// credentials, so the target can be printed for confirmation.
func redactDBHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(unparseable)"
	}
	if name := strings.TrimPrefix(u.Path, "/"); name != "" {
		return u.Host + "/" + name
	}
	return u.Host
}
