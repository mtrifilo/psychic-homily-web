package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
	"psychic-homily-backend/internal/services/pipeline"
)

func TestValidateOptions(t *testing.T) {
	ok := options{cacheDir: "c", outPath: "o.json"}
	_, err := validateOptions(ok)
	require.NoError(t, err)

	got, err := validateOptions(options{cacheDir: "c", outPath: "o.json", limit: 1, mbBaseURL: "http://127.0.0.1:8099/"})
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:8099", got.mbBaseURL, "trailing slash removed")

	for _, bad := range []options{
		{outPath: "o.json"},
		{cacheDir: "c"},
		{cacheDir: "c", outPath: "o.json", limit: -1},
		{cacheDir: "c", outPath: "o.json", mbBaseURL: "https://musicbrainz.org/ws/2"},
		{cacheDir: "c", outPath: "o.json", mbBaseURL: "http://10.0.0.1:80"},
		{cacheDir: "c", outPath: "o.json", mbBaseURL: "ftp://127.0.0.1"},
		{cacheDir: "c", outPath: "o.json", mbBaseURL: "http://127.0.0.1.musicbrainz.org"},
		{cacheDir: "c", outPath: "o.json", mbBaseURL: "http://user:pw@127.0.0.1:1"},
		{cacheDir: "c", outPath: "o.json", mbBaseURL: "http://127.0.0.1:1/?x=1"},
		{cacheDir: "c", outPath: "o.json", mbBaseURL: "127.0.0.1:1"},
	} {
		_, err := validateOptions(bad)
		assert.Error(t, err, "%+v", bad)
	}

	got, err = validateOptions(ok)
	require.NoError(t, err)
	assert.Equal(t, labelreport.OrderByID, got.order, "no --order is by id")
	for _, order := range []string{labelreport.OrderByID, labelreport.OrderByNextShow} {
		got, err = validateOptions(options{cacheDir: "c", outPath: "o.json", order: order})
		require.NoError(t, err, order)
		assert.Equal(t, order, got.order)
	}
	for _, order := range []string{"next_show", "Next-Show", "name", " id"} {
		_, err := validateOptions(options{cacheDir: "c", outPath: "o.json", order: order})
		assert.ErrorContains(t, err, `--order must be "id" or "next-show"`, order)
	}
	for _, loopback := range []string{"http://127.0.0.1:8080", "http://localhost:1", "http://[::1]:9", "https://127.0.0.2"} {
		assert.NoError(t, requireLoopback(loopback), loopback)
	}
}

// An --out path that exists, or whose directory does not, is refused before
// any work.
func TestCheckOutPath(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, checkOutPath(filepath.Join(dir, "new.json")))
	existing := filepath.Join(dir, "old.json")
	require.NoError(t, os.WriteFile(existing, []byte("x"), 0o644))
	assert.ErrorContains(t, checkOutPath(existing), "already exists")
	assert.ErrorContains(t, checkOutPath(filepath.Join(dir, "missing", "new.json")), "does not exist")
	assert.Error(t, checkOutPath(filepath.Join(existing, "new.json")), "a file is not a directory")
}

// With a fake API, a request to any other host, such as a redirect to
// MusicBrainz, is refused before it is sent.
func TestLoopbackOnlyRefusesOtherHosts(t *testing.T) {
	sent := 0
	rt := loopbackOnly{base: roundTrip(func(*http.Request) (*http.Response, error) {
		sent++
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})}
	req, _ := http.NewRequest(http.MethodGet, "https://musicbrainz.org/ws/2/release", nil)
	_, err := rt.RoundTrip(req)
	assert.Error(t, err)
	assert.Zero(t, sent)

	req, _ = http.NewRequest(http.MethodGet, "http://127.0.0.1:1/release", nil)
	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, 1, sent)
}

// The fake API's dialer connects only to loopback addresses, whatever name
// resolved to them.
func TestRefuseNonLoopbackAddress(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:8099", "[::1]:8099"} {
		assert.NoError(t, refuseNonLoopbackAddress("tcp", ok, nil), ok)
	}
	for _, bad := range []string{"10.0.0.1:443", "192.0.2.10:443", "[2001:db8::1]:443", "localhost:80", "nohost"} {
		assert.Error(t, refuseNonLoopbackAddress("tcp", bad, nil), bad)
	}
}

// Without --musicbrainz-base-url the run names MusicBrainz's API, so its
// cache is labelled as MusicBrainz's; with it, the run names the fake and
// connects through the loopback-only dialer. Building the API sends nothing.
func TestNewMusicBrainzAPI_NamesItsSource(t *testing.T) {
	var declines pipeline.DeclineStats
	mb, counter, err := newMusicBrainzAPI(options{}, &declines)
	require.NoError(t, err)
	assert.Equal(t, realMusicBrainzSource, mb.source)
	assert.Equal(t, pipeline.MusicBrainzAPIBaseURL, mb.source)
	assert.NotNil(t, mb.pages.artist)
	assert.NotNil(t, mb.pages.releaseGroup)
	assert.Zero(t, counter.requests.Load())

	fake, counter, err := newMusicBrainzAPI(options{mbBaseURL: "http://127.0.0.1:9"}, &declines)
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:9", fake.source)
	assert.IsType(t, &http.Transport{}, counter.base)
	assert.Zero(t, counter.requests.Load())
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Without --pace the run keeps the client's own pace of 1.1 s; --pace takes a
// Go duration from 1.1 s to a minute and refuses anything else before any
// work, naming MusicBrainz's rule for a pace too short.
func TestPaceFlag(t *testing.T) {
	opts, err := parseFlags([]string{"--cache-dir", "c", "--out", "o.json"})
	require.NoError(t, err)
	assert.Nil(t, opts.pace, "no --pace")
	opts, err = validateOptions(opts)
	require.NoError(t, err)
	assert.Nil(t, opts.pace)
	var declines pipeline.DeclineStats
	api, _, err := newMusicBrainzAPI(opts, &declines)
	require.NoError(t, err)
	assert.Equal(t, 1100*time.Millisecond, api.pace, "the client's own pace")

	for _, ok := range []string{"1.1s", "1100ms", "5s", "1m"} {
		opts, err := parseFlags([]string{"--cache-dir", "c", "--out", "o.json", "--pace", ok})
		require.NoError(t, err, ok)
		opts, err = validateOptions(opts)
		require.NoError(t, err, ok)
		want, _ := time.ParseDuration(ok)
		api, _, err := newMusicBrainzAPI(opts, &declines)
		require.NoError(t, err, ok)
		assert.Equal(t, want, api.pace, ok)
	}

	for _, short := range []string{"0", "0s", "-5s", "1s", "1099ms"} {
		opts, err := parseFlags([]string{"--cache-dir", "c", "--out", "o.json", "--pace", short})
		require.NoError(t, err, short)
		_, err = validateOptions(opts)
		assert.ErrorContains(t, err, "MusicBrainz's rule of one request a second per address", short)
	}
	for _, long := range []string{"1m0.001s", "61s", "5h"} {
		opts, err := parseFlags([]string{"--cache-dir", "c", "--out", "o.json", "--pace", long})
		require.NoError(t, err, long)
		_, err = validateOptions(opts)
		assert.ErrorContains(t, err, "longer than 1m0s", long)
	}

	_, err = parseFlags([]string{"--pace", "5 seconds"})
	assert.Error(t, err, "not a Go duration")
}

// A word that is not a flag is refused, so a --pace after it is never
// dropped.
func TestParseFlags_RefusesAStrayArgument(t *testing.T) {
	_, err := parseFlags([]string{"--cache-dir", "c", "--out", "o.json", "100", "--limit", "100", "--pace", "5s"})
	assert.ErrorContains(t, err, `unexpected argument "100"`)
}

// The pace given reaches the client: against a fake that declines the first
// request, the retry arrives about a whole 3 s pace after it, later than
// the 2 s back-off alone would allow. The arrivals are seen at the server, so
// the bound leaves room for the first request's connection set-up.
func TestNewMusicBrainzAPI_KeepsThePaceGiven(t *testing.T) {
	var mu sync.Mutex
	var arrivals []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		arrivals = append(arrivals, time.Now())
		first := len(arrivals) == 1
		mu.Unlock()
		if first {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"release-count":0,"release-offset":0,"releases":[]}`))
	}))
	defer srv.Close()
	opts, err := validateOptions(options{cacheDir: "c", outPath: "o.json", mbBaseURL: srv.URL, pace: ptr(3 * time.Second)})
	require.NoError(t, err)
	var declines pipeline.DeclineStats
	api, _, err := newMusicBrainzAPI(opts, &declines)
	require.NoError(t, err)
	assert.Equal(t, 3*time.Second, api.pace)

	_, err = api.pages.artist(context.Background(), mbChelsea, 0)
	require.NoError(t, err)
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, arrivals, 2)
	assert.GreaterOrEqual(t, arrivals[1].Sub(arrivals[0]), 2500*time.Millisecond)
	assert.Equal(t, 1, declines.FirstTriesDeclined)
	assert.Equal(t, 1, declines.RetriesSent)
}

// The counts of a run in which one page gives up after its first try and all
// eleven retries are declined reach the text and the JSON unchanged, beside
// the totals. The stats are given, since a give-up takes minutes at the
// client's real back-off.
func TestRequestCounts_AGiveUpReachesTheTextAndTheJSON(t *testing.T) {
	counter := &countingTransport{}
	counter.requests.Store(16)
	stats := pipeline.DeclineStats{
		Requests: 16, Declines: 13, Retries: 12,
		FirstTriesSent: 4, FirstTriesDeclined: 2, RetriesSent: 12, RetriesDeclined: 11,
	}
	var in labelreport.Input
	in.Run.PaceSeconds = 5
	requestCounts(counter, &stats)(&in.Run)
	report := labelreport.Build(in)

	var out bytes.Buffer
	labelreport.Print(&out, report)
	for _, line := range []string{
		"   HTTP requests sent:          16 (",
		"   Declined by MusicBrainz:     13\n",
		"   Retries begun after a decline: 12\n",
		"   Pace:                        at least 5 s between request starts\n",
		"   First tries sent:            4, declined 2\n",
		"   Retries sent:                12, declined 11\n",
	} {
		assert.Contains(t, out.String(), line)
	}

	raw, err := json.Marshal(report)
	require.NoError(t, err)
	var back struct {
		Run map[string]any `json:"run"`
	}
	require.NoError(t, json.Unmarshal(raw, &back))
	for key, want := range map[string]float64{
		"http_requests": 16, "declines": 13, "retries": 12, "pace_seconds": 5,
		"first_tries_sent": 4, "first_tries_declined": 2, "retries_sent": 12, "retries_declined": 11,
	} {
		assert.InDelta(t, want, back.Run[key], 0, key)
	}
}
