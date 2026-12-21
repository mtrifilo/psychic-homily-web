package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/catalog"
)

type stubFetcher struct {
	calls   []string
	answers map[string][]string
	fail    map[string]bool
}

func (s *stubFetcher) FetchPlaylist(ext string) ([]catalog.RadioPlayImport, error) {
	s.calls = append(s.calls, ext)
	if s.fail[ext] {
		return nil, errors.New("status 500")
	}
	var plays []catalog.RadioPlayImport
	for _, id := range s.answers[ext] {
		plays = append(plays, catalog.RadioPlayImport{ProviderPlayID: sptr(id)})
	}
	return plays, nil
}

// fetchNow is the clock of the fetch tests: two days after fetchStart, so a
// broadcast that started at fetchStart has settled.
var (
	fetchStart = time.Date(2026, 5, 22, 7, 0, 0, 0, time.UTC)
	fetchNow   = fetchStart.Add(48 * time.Hour)
)

func fixedClock(t time.Time) func() time.Time { return func() time.Time { return t } }

func TestFetchAnswers_CachesOnlySuccessAndResumes(t *testing.T) {
	cache, err := newAnswerCache(t.TempDir(), realKEXPSource, fixedClock(fetchNow))
	require.NoError(t, err)
	episodes := map[uint]episodeInfo{
		1: {ID: 1, ExternalID: "101", StartsAt: &fetchStart},
		2: {ID: 2, ExternalID: "102", StartsAt: &fetchStart},
		3: {ID: 3, ExternalID: "../etc", StartsAt: &fetchStart},
		4: {ID: 4, ExternalID: "101", StartsAt: &fetchStart},
	}
	ids := []uint{1, 2, 3, 4}
	first := &stubFetcher{answers: map[string][]string{"101": {"a", "b"}}, fail: map[string]bool{"102": true}}
	var out bytes.Buffer
	answers, stats, err := fetchAnswers(ids, episodes, first, cache, &out)
	require.NoError(t, err)
	assert.Equal(t, []string{"101", "102"}, first.calls, "one request per broadcast; an unsafe id is never fetched")
	assert.Equal(t, fetchStats{Fetched: 2, Failed: 1, NotFetchable: 1}, stats)
	assert.True(t, answers[1].PlayIDs["b"])
	assert.Equal(t, answers[1], answers[4], "episodes sharing a broadcast share its answer")
	assert.False(t, answers[2].Answered)
	assert.True(t, answers[3].NotFetchable)

	second := &stubFetcher{answers: map[string][]string{"102": {}}}
	answers, stats, err = fetchAnswers(ids, episodes, second, cache, &out)
	require.NoError(t, err)
	assert.Equal(t, []string{"102"}, second.calls, "a re-run reuses the cached answer and retries only the failed fetch")
	assert.Equal(t, fetchStats{Fetched: 1, FromCache: 1, NotFetchable: 1}, stats)
	assert.True(t, answers[2].Answered, "an empty answer is an answer")
	assert.Empty(t, answers[2].PlayIDs)

	third := &stubFetcher{answers: map[string][]string{"102": {"c"}}}
	answers, _, err = fetchAnswers(ids, episodes, third, cache, &out)
	require.NoError(t, err)
	assert.Equal(t, []string{"102"}, third.calls, "an empty answer is not cached, so a later run asks again")
	assert.True(t, answers[2].PlayIDs["c"])
}

func TestFetchAnswers_NeverCachesAnUnsettledBroadcast(t *testing.T) {
	dir := t.TempDir()
	recent := fetchNow.Add(-2 * time.Hour)
	episodes := map[uint]episodeInfo{
		1: {ID: 1, ExternalID: "101", StartsAt: &recent},
		2: {ID: 2, ExternalID: "102"},
	}
	cache, err := newAnswerCache(dir, realKEXPSource, fixedClock(fetchNow))
	require.NoError(t, err)
	fetcher := &stubFetcher{answers: map[string][]string{"101": {"a"}, "102": {"b"}}}
	var out bytes.Buffer
	answers, _, err := fetchAnswers([]uint{1, 2}, episodes, fetcher, cache, &out)
	require.NoError(t, err)
	assert.True(t, answers[1].PlayIDs["a"], "an unsettled answer is still used for its own run")
	assert.True(t, answers[2].PlayIDs["b"])
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "a broadcast still settling, or with no known start, is never cached")
}

func TestAnswerCache_ReusesOnlyASettledEntryFromTheSameSource(t *testing.T) {
	dir := t.TempDir()
	fromKEXP, err := newAnswerCache(dir, realKEXPSource, fixedClock(fetchNow))
	require.NoError(t, err)
	require.NoError(t, fromKEXP.store("101", &fetchStart, fetchNow, map[string]bool{"a": true}))

	ids, ok, err := fromKEXP.load("101", &fetchStart)
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, ids["a"])

	fake, err := newAnswerCache(dir, "http://127.0.0.1:9", fixedClock(fetchNow))
	require.NoError(t, err)
	_, ok, err = fake.load("101", &fetchStart)
	assert.False(t, ok, "an answer from the real API is not reused by a run against a fake one")
	assert.Error(t, err)

	later := fetchNow.Add(-time.Hour)
	_, ok, err = fromKEXP.load("101", &later)
	assert.False(t, ok, "an entry fetched before its broadcast settled is not reused")
	assert.Error(t, err)

	_, ok, err = fromKEXP.load("101", nil)
	assert.False(t, ok, "an episode with no known start never takes a cached answer")
	assert.Error(t, err)
}

func TestAnswerCache_IgnoresAMismatchedEntry(t *testing.T) {
	dir := t.TempDir()
	cache, err := newAnswerCache(dir, realKEXPSource, fixedClock(fetchNow))
	require.NoError(t, err)
	tests := map[string]string{
		"another broadcast": `{"external_id":"999","source":"https://api.kexp.org","fetched_at":"2026-05-25T00:00:00Z","play_ids":["a"]}`,
		"no source":         `{"external_id":"101","fetched_at":"2026-05-25T00:00:00Z","play_ids":["a"]}`,
		"no fetch time":     `{"external_id":"101","source":"https://api.kexp.org","play_ids":["a"]}`,
		"not JSON":          `{`,
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "101.json"), []byte(raw), 0o644))
			_, ok, err := cache.load("101", &fetchStart)
			assert.False(t, ok)
			assert.Error(t, err)
		})
	}
}

func TestCountingTransport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		case "/broken":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			_, _ = w.Write([]byte("{}"))
		}
	}))
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	counter := &countingTransport{base: http.DefaultTransport}
	client := &http.Client{Transport: counter}
	for _, u := range []string{server.URL + "/ok", server.URL + "/missing", server.URL + "/broken"} {
		resp, err := client.Get(u)
		require.NoError(t, err)
		_ = resp.Body.Close()
	}
	_, err := client.Get(closed.URL)
	require.Error(t, err)
	server.Close()

	assert.Equal(t, int64(4), counter.requests.Load())
	assert.Equal(t, int64(1), counter.notFound.Load())
	assert.Equal(t, int64(2), counter.failures.Load(), "a server error and a transport error")
}

func TestFetchAnswers_StopsWhenKEXPAsksToBackOff(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var requests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests = append(requests, r.URL.Path)
				http.Error(w, "slow down", status)
			}))
			defer server.Close()
			provider := catalog.NewKEXPProviderWithClient(server.Client(), server.URL)
			defer provider.Close()
			cache, err := newAnswerCache(t.TempDir(), server.URL, fixedClock(fetchNow))
			require.NoError(t, err)
			episodes := map[uint]episodeInfo{
				1: {ID: 1, ExternalID: "101", StartsAt: &fetchStart},
				2: {ID: 2, ExternalID: "102", StartsAt: &fetchStart},
			}
			var out bytes.Buffer
			_, _, err = fetchAnswers([]uint{1, 2}, episodes, provider, cache, &out)
			require.ErrorIs(t, err, errKEXPBackOff)
			assert.Len(t, requests, 1, "no request follows a %d", status)
		})
	}
	t.Run("another error status is a failed fetch, and the run goes on", func(t *testing.T) {
		assert.False(t, kexpAsksToBackOff(&catalog.RadioHTTPError{Provider: "KEXP API", StatusCode: http.StatusInternalServerError}))
		assert.False(t, kexpAsksToBackOff(errors.New("status 429")), "only the provider's typed error counts")
	})
}

func TestLoopbackOnly_RefusesOtherHosts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://kexp.invalid/v2/plays/", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()
	counter := &countingTransport{base: http.DefaultTransport}
	client := &http.Client{Transport: loopbackOnly{base: counter}}

	resp, err := client.Get(server.URL + "/ok")
	require.NoError(t, err)
	_ = resp.Body.Close()

	_, err = client.Get(server.URL + "/redirect")
	require.ErrorContains(t, err, "refusing a request", "a redirect off loopback is refused")
	_, err = client.Get("http://kexp.invalid/v2/plays/")
	require.ErrorContains(t, err, "refusing a request", "an absolute link off loopback is refused")
	assert.Equal(t, int64(2), counter.requests.Load(), "refused requests are never sent")
}
