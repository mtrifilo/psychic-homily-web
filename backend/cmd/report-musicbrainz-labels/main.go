// Command report-musicbrainz-labels reports the album labels MusicBrainz
// holds for our albums, and writes nothing to the database. It has no apply
// step: it reads, asks MusicBrainz, counts and lists.
//
// Usage:
//
//	go run ./cmd/report-musicbrainz-labels --cache-dir mb-label-cache --out labels.json             # every artist
//	go run ./cmd/report-musicbrainz-labels --cache-dir mb-label-cache --out labels.json --limit 1   # the first artist by id
//	go run ./cmd/report-musicbrainz-labels ... --order next-show --limit 1000                       # the first 1,000 by next show
//	go run ./cmd/report-musicbrainz-labels ... --env .env.stage                                     # target a specific env
//	go run ./cmd/report-musicbrainz-labels ... --pace 5s                                            # at least 5 s between request starts
//
// It reads, in one read-only transaction, our releases that carry a
// MusicBrainz release group id with their credited artists that carry a
// MusicBrainz artist id, our labels, and our release labels. It walks those
// artists in --order: by id (the default), or with --order next-show those
// with an upcoming show first, the soonest first, then those with only past
// shows, the most recent first, then the rest by id, ties by id. A show
// counts when it is approved and not cancelled, and is upcoming when dated at
// or after the moment of the read; the shows are read in the same
// transaction. The walk covers the first --limit artists in that order when
// --limit is set, and browses each artist's releases with labels, release
// groups and artist credits, keeping the releases of our release groups. A
// browse longer than pipeline.ReleaseLabelBrowseMaxPages pages is reported as
// truncated: an artist browse cut short keeps none of its releases, and a
// release-group browse cut short keeps the pressings it walked. Each covered
// album no kept artist browse returned gets one browse of its release group;
// the report counts the albums taken from artist browses that may lack
// pressings crediting only another of their artists. Every request goes
// through one WithDeclineRetry view of a MusicBrainz client from the pipeline
// package, at its pace, or at the slower --pace: the least time between the
// starts of two requests, retries included. A --pace faster than the
// client's pace, or longer than a minute, is refused before anything is read
// or sent.
//
// Every page MusicBrainz answers with HTTP 200 is saved in --cache-dir and
// never requested again, so a rerun with the same directory sends only what
// is missing. A browse whose pages disagree, as pages saved at different
// moments can, has its saved pages dropped and is sent for again. When
// MusicBrainz keeps declining after the view has suspended its retries, or on
// Ctrl-C or SIGTERM, the run stops sending, keeps the cache, writes the
// partial report, prints artists done and remaining and exits non-zero. A
// run in which any browse failed also writes its report and exits non-zero.
//
// With --dump the pressings come from an unpacked MusicBrainz download, and
// nothing is sent; dump.go says how that run differs:
//
//	go run ./cmd/report-musicbrainz-labels --dump <dir> --out labels.json                       # every artist in the database
//	go run ./cmd/report-musicbrainz-labels --dump <dir> --out new.json --from-report old.json   # an earlier report's artists and albums, no database
//
// The report is printed and written as JSON to --out, which must not exist.
// It says plainly when it is partial, which artists it covers, and how many
// lookups failed. It counts first tries and retries apart, and the declines
// of each, and names the pace.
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

// errLookupsFailed reports that the run reached every artist it set out to
// but some browses failed; the report it wrote counts them.
var errLookupsFailed = errors.New("some MusicBrainz browses failed; the report written counts them, and a rerun with the same --cache-dir sends for them again")

// maxPace is the longest --pace accepted; a longer one is taken for a typo.
const maxPace = time.Minute

// musicBrainzAPI is the API a run asks: its name, recorded in the cache and
// the report, the senders that reach it, and the pace they keep. They are
// built together so a cache is never labelled with one API while holding
// another's pages.
type musicBrainzAPI struct {
	source string
	pages  browsePages
	// pace is the least time between the starts of two requests; zero for
	// senders that are not paced.
	pace time.Duration
}

// newMusicBrainzAPI builds the API opts names: the loopback fake, through a
// loopback-only dialer, when --musicbrainz-base-url is set, else MusicBrainz
// through http.DefaultTransport. Its senders share one WithDeclineRetry view,
// at opts.pace when set, recording into declines. The returned counter
// counts every request sent. It refuses to build one for a --dump run.
func newMusicBrainzAPI(opts options, declines *pipeline.DeclineStats) (musicBrainzAPI, *countingTransport, error) {
	if opts.dumpDir != "" {
		return musicBrainzAPI{}, nil, errors.New("a run with --dump sends nothing to MusicBrainz")
	}
	counter := &countingTransport{base: http.DefaultTransport}
	var transport http.RoundTripper = counter
	source := realMusicBrainzSource
	if opts.mbBaseURL != "" {
		counter.base = loopbackDialTransport()
		transport = loopbackOnly{base: counter}
		source = opts.mbBaseURL
	}
	pace := pipeline.MusicBrainzDefaultPace
	if opts.pace != nil {
		pace = *opts.pace
	}
	client, err := pipeline.NewMusicBrainzClientWithPace(transport, opts.mbBaseURL, pace)
	if err != nil {
		return musicBrainzAPI{}, nil, err
	}
	view := client.WithDeclineRetry().WithDeclineStats(declines)
	return musicBrainzAPI{
		source: source,
		pages:  browsePages{artist: view.FetchArtistReleaseLabelPage, releaseGroup: view.FetchReleaseGroupReleaseLabelPage},
		pace:   view.Pace(),
	}, counter, nil
}

// requestCounts returns the finish step of runReport that adds the requests
// counter saw and what declines recorded.
func requestCounts(counter *countingTransport, declines *pipeline.DeclineStats) func(*labelreport.RunStats) {
	return func(run *labelreport.RunStats) {
		run.HTTPRequests = counter.requests.Load()
		run.Declines, run.Retries = declines.Declines, declines.Retries
		run.FirstTriesSent, run.FirstTriesDeclined = declines.FirstTriesSent, declines.FirstTriesDeclined
		run.RetriesSent, run.RetriesDeclined = declines.RetriesSent, declines.RetriesDeclined
	}
}

// options are the parsed command-line choices.
type options struct {
	envFile  string
	cacheDir string
	outPath  string
	limit    int
	// order is labelreport.OrderByID or labelreport.OrderByNextShow.
	order string
	// mbBaseURL is a loopback fake MusicBrainz API; empty means MusicBrainz.
	mbBaseURL string
	// pace is the --pace given; nil means the client's own pace.
	pace *time.Duration
	// dumpDir is an unpacked MusicBrainz download, and fromReport an earlier
	// report that stands in for the database.
	dumpDir, fromReport string
	// given holds the names of the flags on the command line, so that one with
	// an empty value, as an unset shell variable gives, differs from none.
	given map[string]bool
}

func main() {
	opts, err := parseFlags(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		// The flag set has printed the error and the usage.
		os.Exit(2)
	}
	opts, err = validateOptions(opts)
	if err != nil {
		log.Fatal(err)
	}
	var database *gorm.DB
	var target string
	if opts.fromReport == "" {
		database, target = connect(opts.envFile)
		fmt.Printf("=== MusicBrainz album labels: REPORT (no database writes) ===\nTarget: ENVIRONMENT=%q db=%s\n\n", os.Getenv(config.EnvEnvironment), target)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal a second one ends the process at once.
	go func() { <-ctx.Done(); stop() }()

	if opts.dumpDir != "" {
		load := databaseSource(database, opts.order, target)
		if opts.fromReport != "" {
			load = reportSource(opts.fromReport)
		}
		if err := runDumpReport(ctx, load, opts, os.Stdout); err != nil {
			log.Fatalf("report: %v", err)
		}
		return
	}

	var declines pipeline.DeclineStats
	api, counter, err := newMusicBrainzAPI(opts, &declines)
	if err != nil {
		log.Fatalf("build the MusicBrainz client: %v", err)
	}
	fmt.Printf("MusicBrainz pace: at least %s between request starts, retries included\n\n", api.pace)

	err = runReport(ctx, database, api, opts, target, os.Stdout, requestCounts(counter, &declines))
	if err != nil {
		log.Fatalf("report: %v", err)
	}
}

// connect opens the database the environment names and describes it.
func connect(envFile string) (*gorm.DB, string) {
	loadEnv(envFile)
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
	return database, target
}

// parseFlags reads the command-line arguments after the program name.
func parseFlags(args []string) (options, error) {
	var opts options
	fs := flag.NewFlagSet("report-musicbrainz-labels", flag.ContinueOnError)
	fs.StringVar(&opts.envFile, "env", "", "Path to a .env file whose values override the shell; without it, .env.development or else .env fills only unset variables")
	fs.StringVar(&opts.cacheDir, "cache-dir", "", "Directory holding every MusicBrainz page answered, reused by a rerun (required without --dump, refused with it)")
	fs.StringVar(&opts.outPath, "out", "", "New file to receive the report as JSON (required; never overwritten)")
	fs.IntVar(&opts.limit, "limit", 0, "Browse only the first N artists in --order (0 = all)")
	fs.StringVar(&opts.order, "order", labelreport.OrderByID, fmt.Sprintf("Order the artists are walked in: %q, or %q (upcoming show soonest first, then most recent past show, then by id)", labelreport.OrderByID, labelreport.OrderByNextShow))
	fs.StringVar(&opts.mbBaseURL, "musicbrainz-base-url", "", "Loopback base URL of a fake MusicBrainz API, for local testing only")
	fs.StringVar(&opts.dumpDir, "dump", "", "Read the pressings from this unpacked MusicBrainz download (the directory that holds SCHEMA_SEQUENCE and mbdump/) and never call MusicBrainz")
	fs.StringVar(&opts.fromReport, "from-report", "", "With --dump: take the artists, albums and labels from this earlier report's JSON instead of the database")
	fs.Func("pace", fmt.Sprintf("Least time between the starts of two MusicBrainz requests, retries included, as a Go duration such as 5s (default %s, the client's own pace and the shortest accepted; at most %s)", pipeline.MusicBrainzDefaultPace, maxPace), func(v string) error {
		d, err := time.ParseDuration(v)
		if err != nil {
			return err
		}
		opts.pace = &d
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	opts.given = map[string]bool{}
	fs.Visit(func(f *flag.Flag) { opts.given[f.Name] = true })
	// Parsing stops at the first argument that is not a flag, so a flag
	// after a stray word would be dropped; the stray word is refused instead.
	if fs.NArg() > 0 {
		err := fmt.Errorf("unexpected argument %q: every choice is a flag, such as --limit 100", fs.Arg(0))
		_, _ = fmt.Fprintln(fs.Output(), err)
		fs.Usage()
		return opts, err
	}
	return opts, nil
}

// validateOptions rejects choices the command refuses to run with and
// returns the options with the fake API's trailing slash removed and an
// empty order read as labelreport.OrderByID.
func validateOptions(opts options) (options, error) {
	if err := validateDumpOptions(opts); err != nil {
		return opts, err
	}
	if opts.pace != nil {
		switch pace := *opts.pace; {
		case pace < pipeline.MusicBrainzDefaultPace:
			return opts, fmt.Errorf("--pace %s is shorter than %s, the client's own pace, which keeps a margin under MusicBrainz's rule of one request a second per address; this command never sends faster", pace, pipeline.MusicBrainzDefaultPace)
		case pace > maxPace:
			return opts, fmt.Errorf("--pace %s is longer than %s; is it a typo (5h for 5s)?", pace, maxPace)
		}
	}
	if opts.order == "" {
		opts.order = labelreport.OrderByID
	}
	switch {
	case opts.cacheDir == "" && opts.dumpDir == "":
		return opts, errors.New("--cache-dir <directory> is required: every page MusicBrainz answers is kept there so a rerun resumes")
	case opts.outPath == "":
		return opts, errors.New("--out <new file> is required")
	case opts.limit < 0:
		return opts, errors.New("--limit must be 0 (all artists) or more")
	case opts.order != labelreport.OrderByID && opts.order != labelreport.OrderByNextShow:
		return opts, fmt.Errorf("--order must be %q or %q, got %q", labelreport.OrderByID, labelreport.OrderByNextShow, opts.order)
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

// loopbackDialTransport is a transport that connects only to loopback
// addresses, whatever a host name resolves to, and uses no proxy.
func loopbackDialTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: 30 * time.Second, Control: refuseNonLoopbackAddress}
	return &http.Transport{
		DialContext:           dialer.DialContext,
		MaxIdleConns:          10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// refuseNonLoopbackAddress is a net.Dialer Control that refuses a connection
// to any address that is not a loopback IP.
func refuseNonLoopbackAddress(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("refusing a connection to %s: with --musicbrainz-base-url only loopback addresses are reached", address)
	}
	return nil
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

// runReport reads the database, walks api through the cache, prints the
// report and writes it to opts.outPath. It writes nothing to the database.
// finish adds the request counts the caller holds. After writing the report
// it returns errStopped when the run stopped, or errLookupsFailed when a
// browse failed.
func runReport(ctx context.Context, database *gorm.DB, api musicBrainzAPI, opts options, target string, w io.Writer, finish func(*labelreport.RunStats)) error {
	start := time.Now()
	if err := checkOutPath(opts.outPath); err != nil {
		return err
	}
	cache, err := openPageCache(opts.cacheDir, api.source, w)
	if err != nil {
		return err
	}
	snap, err := loadSnapshot(database, opts.order)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "Artists with a MusicBrainz id credited on an album: %d; their albums: %d (MusicBrainz API: %s, cache: %s)\n\n",
		len(snap.Artists), len(snap.Albums), api.source, opts.cacheDir)

	in := collect(ctx, snap, opts.limit, api.pages, cache, w)
	in.Run.Database = target
	in.Run.MusicBrainzAPI = api.source
	in.Run.PaceSeconds = api.pace.Seconds()
	if finish != nil {
		finish(&in.Run)
	}
	report, err := publish(in, start, opts.outPath, w)
	if err != nil {
		return err
	}
	rerunMayWalkOthers := labelreport.RerunMayWalkOtherArtists(report.Run)
	if report.Run.Stopped {
		resume := "To resume, run the same command again later with the same --cache-dir; saved pages are not requested again, and the remaining and failed artists and the other albums not looked up are browsed.\n"
		if rerunMayWalkOthers {
			resume = fmt.Sprintf("A rerun with the same --cache-dir requests no saved page again, but in next-show order it orders the artists by the shows as they stand when it runs, so its first %d artists may differ from this run's: a remaining or failed artist may fall outside them, and others may come in.\n", opts.limit)
		}
		_, _ = fmt.Fprintf(w, "\nSTOPPED: %s\nArtists done: %d; browse failed: %d; invalid id: %d; remaining: %d; albums not looked up: %d, of them %d with an invalid release group id, which no run browses. The pages saved so far stay in %s.\n"+resume,
			report.Run.StopReason, report.Run.ArtistsDone, len(report.Run.ArtistsFailed), len(report.Run.ArtistsBadMBID),
			report.Run.ArtistsRemaining, report.Albums.NotLookedUp, report.Run.AlbumsWithInvalidReleaseGroupID, opts.cacheDir)
		return errStopped
	}
	if report.LookupsFailed {
		if rerunMayWalkOthers {
			return fmt.Errorf("%w (in next-show order a rerun sends for them only if they are still among its first %d artists)", errLookupsFailed, opts.limit)
		}
		return errLookupsFailed
	}
	return nil
}

// publish builds the report of a run that began at start, prints it and writes
// it to outPath.
func publish(in labelreport.Input, start time.Time, outPath string, w io.Writer) (labelreport.Report, error) {
	in.Run.GeneratedAt = start.UTC()
	in.Run.DurationSeconds = time.Since(start).Seconds()
	report := labelreport.Build(in)
	_, _ = fmt.Fprintln(w)
	labelreport.Print(w, report)
	if err := writeReportFile(outPath, report); err != nil {
		return report, err
	}
	_, _ = fmt.Fprintf(w, "\nReport written to %s. Nothing was written to the database.\n", outPath)
	return report, nil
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
