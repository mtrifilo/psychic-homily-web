package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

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
	mb, counter := newMusicBrainzAPI(options{}, &declines)
	assert.Equal(t, realMusicBrainzSource, mb.source)
	assert.Equal(t, pipeline.MusicBrainzAPIBaseURL, mb.source)
	assert.NotNil(t, mb.pages.artist)
	assert.NotNil(t, mb.pages.releaseGroup)
	assert.Zero(t, counter.requests.Load())

	fake, counter := newMusicBrainzAPI(options{mbBaseURL: "http://127.0.0.1:9"}, &declines)
	assert.Equal(t, "http://127.0.0.1:9", fake.source)
	assert.IsType(t, &http.Transport{}, counter.base)
	assert.Zero(t, counter.requests.Load())
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
