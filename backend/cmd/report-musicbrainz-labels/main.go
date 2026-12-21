// Command report-musicbrainz-labels reports the album labels MusicBrainz
// holds for our albums, and writes nothing to the database. It has no apply
// step: it reads, asks MusicBrainz, counts and lists.
//
// Usage:
//
//	go run ./cmd/report-musicbrainz-labels --cache-dir mb-label-cache --out labels.json             # every artist
//	go run ./cmd/report-musicbrainz-labels --cache-dir mb-label-cache --out labels.json --limit 1   # the first artist by id
//	go run ./cmd/report-musicbrainz-labels ... --env .env.stage                                     # target a specific env
//
// It reads, in one read-only transaction, our releases that carry a
// MusicBrainz release group id with their credited artists that carry a
// MusicBrainz artist id, our labels, and our release labels. It walks those
// artists by id, the first --limit of them when --limit is set, and browses
// each artist's releases with labels, release groups and artist credits,
// keeping the releases of our release groups. A browse longer than
// pipeline.ReleaseLabelBrowseMaxPages pages is reported as truncated and none
// of its releases are kept. Each covered album that no kept artist browse
// returned gets one browse of its release group. Every request
// goes through one WithDeclineRetry view of the shared MusicBrainz client,
// at its pace.
//
// Every page MusicBrainz answers with HTTP 200 is saved in --cache-dir and
// never requested again, so a rerun with the same directory sends only what
// is missing. When MusicBrainz keeps declining after the view has suspended
// its retries, or on Ctrl-C or SIGTERM, the run stops sending, keeps the
// cache, writes the partial report, prints artists done and remaining and
// exits non-zero.
//
// The report is printed and written as JSON to --out, which must not exist.
// It says plainly when it is partial and which artists it covers.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/pipeline"
)

// realMusicBrainzSource names MusicBrainz's API in the cache and the report:
// the base URL a client without one sends to.
const realMusicBrainzSource = pipeline.MusicBrainzAPIBaseURL

// errStopped reports that the run stopped before it covered what it set out
// to; the report it wrote is partial.
var errStopped = errors.New("the run stopped early; the report written is partial")

// options are the parsed command-line choices.
type options struct {
	envFile  string
	cacheDir string
	outPath  string
	limit    int
	// mbBaseURL is a loopback fake MusicBrainz API; empty means MusicBrainz.
	mbBaseURL string
}

func main() {
	var opts options
	flag.StringVar(&opts.envFile, "env", "", "Path to a .env file whose values override the shell; without it, .env.development or else .env fills only unset variables")
	flag.StringVar(&opts.cacheDir, "cache-dir", "", "Directory holding every MusicBrainz page answered, reused by a rerun (required)")
	flag.StringVar(&opts.outPath, "out", "", "New file to receive the report as JSON (required; never overwritten)")
	flag.IntVar(&opts.limit, "limit", 0, "Browse only the first N artists by id (0 = all)")
	flag.StringVar(&opts.mbBaseURL, "musicbrainz-base-url", "", "Loopback base URL of a fake MusicBrainz API, for local testing only")
	flag.Parse()

	opts, err := validateOptions(opts)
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
	database := db.GetDB()
	target, err := databaseIdentity(database)
	if err != nil {
		log.Fatalf("identify database: %v", err)
	}
	fmt.Printf("=== MusicBrainz album labels: REPORT (no database writes) ===\nTarget: ENVIRONMENT=%q db=%s\n\n", os.Getenv(config.EnvEnvironment), target)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal a second one ends the process at once.
	go func() { <-ctx.Done(); stop() }()

	counter := &countingTransport{base: http.DefaultTransport}
	var transport http.RoundTripper = counter
	if opts.mbBaseURL != "" {
		transport = loopbackOnly{base: counter}
	}
	var declines pipeline.DeclineStats
	view := pipeline.NewMusicBrainzClientWithTransport(transport, opts.mbBaseURL).WithDeclineRetry().WithDeclineStats(&declines)
	pages := browsePages{artist: view.FetchArtistReleaseLabelPage, releaseGroup: view.FetchReleaseGroupReleaseLabelPage}

	err = runReport(ctx, database, pages, opts, target, os.Stdout, func(run *labelreport.RunStats) {
		run.HTTPRequests = counter.requests.Load()
		run.Declines, run.Retries = declines.Declines, declines.Retries
	})
	if err != nil {
		log.Fatalf("report: %v", err)
	}
}

// validateOptions rejects choices the command refuses to run with and
// returns the options with the fake API's trailing slash removed.
func validateOptions(opts options) (options, error) {
	switch {
	case opts.cacheDir == "":
		return opts, errors.New("--cache-dir <directory> is required: every page MusicBrainz answers is kept there so a rerun resumes")
	case opts.outPath == "":
		return opts, errors.New("--out <new file> is required")
	case opts.limit < 0:
		return opts, errors.New("--limit must be 0 (all artists) or more")
	}
	if opts.mbBaseURL != "" {
		if err := requireLoopback(opts.mbBaseURL); err != nil {
			return opts, err
		}
		opts.mbBaseURL = strings.TrimRight(opts.mbBaseURL, "/")
	}
	return opts, nil
}

// requireLoopback accepts only an http(s) URL on a loopback host with no
// credentials, query or fragment, so MusicBrainz's API is never reached
// through --musicbrainz-base-url.
func requireLoopback(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("--musicbrainz-base-url %q is not an http(s) URL", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("--musicbrainz-base-url %q must carry no credentials, query or fragment", raw)
	}
	if host := u.Hostname(); !isLoopbackHost(host) {
		return fmt.Errorf("--musicbrainz-base-url must be a loopback address, got host %q", host)
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackOnly sends only requests to loopback hosts, so a redirect from a
// fake API never reaches MusicBrainz; every request a client sends, redirects
// included, passes through its Transport.
type loopbackOnly struct{ base http.RoundTripper }

func (l loopbackOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if !isLoopbackHost(req.URL.Hostname()) {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, fmt.Errorf("refusing a request to %s: with --musicbrainz-base-url only loopback hosts are reached", req.URL.Host)
	}
	return l.base.RoundTrip(req)
}

// countingTransport counts the HTTP requests sent, declined attempts and
// retries included.
type countingTransport struct {
	base     http.RoundTripper
	requests atomic.Int64
}

func (c *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.requests.Add(1)
	return c.base.RoundTrip(req)
}

// musicBrainzSource names the API the run asks.
func musicBrainzSource(opts options) string {
	if opts.mbBaseURL != "" {
		return opts.mbBaseURL
	}
	return realMusicBrainzSource
}

// runReport reads the database, walks MusicBrainz through pages and the
// cache, prints the report and writes it to opts.outPath. It writes nothing
// to the database. finish adds the request counts the caller holds. It
// returns errStopped, after writing the partial report, when the run stopped.
func runReport(ctx context.Context, database *gorm.DB, pages browsePages, opts options, target string, w io.Writer, finish func(*labelreport.RunStats)) error {
	start := time.Now()
	if err := checkOutPath(opts.outPath); err != nil {
		return err
	}
	source := musicBrainzSource(opts)
	cache, err := openPageCache(opts.cacheDir, source, w)
	if err != nil {
		return err
	}
	snap, err := loadSnapshot(database)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "Artists with a MusicBrainz id credited on an album: %d; their albums: %d (MusicBrainz API: %s, cache: %s)\n\n",
		len(snap.Artists), len(snap.Albums), source, opts.cacheDir)

	in := collect(ctx, snap, opts.limit, pages, cache, w)
	in.Run.GeneratedAt = start.UTC()
	in.Run.Database = target
	in.Run.MusicBrainzAPI = source
	in.Run.DurationSeconds = time.Since(start).Seconds()
	if finish != nil {
		finish(&in.Run)
	}
	report := labelreport.Build(in)

	_, _ = fmt.Fprintln(w)
	labelreport.Print(w, report)
	if err := writeReportFile(opts.outPath, report); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "\nReport written to %s. Nothing was written to the database.\n", opts.outPath)
	if report.Run.Stopped {
		_, _ = fmt.Fprintf(w, "\nSTOPPED: %s\nArtists done: %d; browse failed: %d; invalid id: %d; remaining: %d. The pages saved so far stay in %s.\n"+
			"To resume, run the same command again later with the same --cache-dir; saved pages are not requested again.\n",
			report.Run.StopReason, report.Run.ArtistsDone, len(report.Run.ArtistsFailed), len(report.Run.ArtistsBadMBID),
			report.Run.ArtistsRemaining, opts.cacheDir)
		return errStopped
	}
	return nil
}

// checkOutPath refuses, before any work, an --out path that exists or whose
// directory does not, so a long run does not fail only at the end.
func checkOutPath(path string) error {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return fmt.Errorf("report file %s already exists; choose a new path", path)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("checking report file %s: %w", path, err)
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || !info.IsDir() {
		return fmt.Errorf("the directory of report file %s does not exist", path)
	}
	return nil
}

// writeReportFile writes the report as JSON to a file that must not exist.
func writeReportFile(path string, report labelreport.Report) error {
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the report: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("creating report file %s (it must not exist): %w", path, err)
	}
	_, werr := f.Write(raw)
	if werr == nil {
		_, werr = f.Write([]byte("\n"))
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("writing report file %s: %w", path, werr)
	}
	return nil
}

// databaseIdentity names the connected database as the server reports it,
// with no credentials: the database name and its oid, then the cluster's
// system identifier, or the server address and port when the role may not
// read the identifier.
func databaseIdentity(database *gorm.DB) (string, error) {
	var dbRow struct {
		Name string `gorm:"column:name"`
		OID  string `gorm:"column:oid"`
	}
	if err := database.Raw(`SELECT datname AS name, oid::text AS oid FROM pg_database WHERE datname = current_database()`).Scan(&dbRow).Error; err != nil {
		return "", fmt.Errorf("reading the database name: %w", err)
	}
	if dbRow.Name == "" || dbRow.OID == "" {
		return "", errors.New("reading the database name: pg_database has no row for the current database")
	}
	// A role that may not read the cluster identifier gets a permission
	// error here, which is expected and not logged.
	var system string
	quiet := database.Session(&gorm.Session{Logger: gormlogger.Discard})
	if err := quiet.Raw(`SELECT system_identifier::text FROM pg_control_system()`).Scan(&system).Error; err == nil && system != "" {
		return fmt.Sprintf("%s (oid %s, cluster %s)", dbRow.Name, dbRow.OID, system), nil
	}
	var server struct {
		Addr *string
		Port *int
	}
	if err := database.Raw(`SELECT host(inet_server_addr()) AS addr, inet_server_port() AS port`).Scan(&server).Error; err != nil {
		return "", fmt.Errorf("reading the server address: %w", err)
	}
	where := "local socket"
	if server.Addr != nil {
		where = *server.Addr
		if server.Port != nil {
			where = fmt.Sprintf("%s:%d", where, *server.Port)
		}
	}
	return fmt.Sprintf("%s (oid %s) at %s", dbRow.Name, dbRow.OID, where), nil
}

// loadEnv loads an explicit --env file over the shell's environment, or else
// the first of .env.development / .env without overriding it.
func loadEnv(envFile string) {
	if envFile != "" {
		if err := godotenv.Overload(envFile); err != nil {
			// The parser's error quotes the offending line, which may hold a
			// secret, so only the file is named.
			log.Fatalf("load env file %s: it could not be read or parsed (details withheld; they may quote a secret)", envFile)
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
