package sentrywatch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var clientTestNow = time.Date(2026, 12, 19, 16, 21, 0, 123456789, time.UTC)

func testSession(base string) *session {
	return &session{c: newClient(base, testToken, func() time.Time { return clientTestNow })}
}

// A cycle's reads are GETs with the token in the Authorization header only,
// and these exact parameters.
func TestRead_RequestsAreTheDocumentedGETs(t *testing.T) {
	si := newStandIn(t)
	si.set(func(s *standIn) {
		s.counts = map[string]int{"GO-HTTP-8": 30}
		s.active = []standInIssue{{ID: "4100000008", ShortID: "GO-HTTP-8", Project: "go-http", Level: "error", FirstSeen: clientTestNow.Add(-72 * time.Hour)}}
	})

	s := testSession(si.server.URL)
	_, err := read(context.Background(), s)
	require.NoError(t, err)

	reqs := si.recorded()
	require.Len(t, reqs, 4)
	assert.Equal(t, 4, s.requests)
	for _, r := range reqs {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "Bearer "+testToken, r.Auth)
		for k, vs := range r.Query {
			for _, v := range vs {
				assert.NotContains(t, k+v, testToken, "the token is never in a URL")
			}
		}
	}
	assert.Equal(t, "/api/0/organizations/psychic-homily/events/", reqs[0].Path)
	assert.Equal(t, map[string][]string{
		"dataset": {"errors"}, "field": {"issue", "count()"}, "environment": {"production"},
		"statsPeriod": {"1h"}, "sort": {"-count()"}, "per_page": {"100"},
	}, map[string][]string(reqs[0].Query))

	issuesQuery := func(query, period, sort string) map[string][]string {
		return map[string][]string{"environment": {"production"}, "query": {query}, "statsPeriod": {period}, "sort": {sort}, "limit": {"100"}}
	}
	for i, want := range []map[string][]string{
		issuesQuery("is:unresolved level:[fatal,error,warning] firstSeen:-24h", "24h", "new"),
		issuesQuery("is:unresolved is:regressed level:[fatal,error,warning]", "14d", "new"),
		issuesQuery("is:unresolved level:[fatal,error,warning] lastSeen:-1h", "1h", "date"),
	} {
		assert.Equal(t, "/api/0/organizations/psychic-homily/issues/", reqs[i+1].Path)
		assert.Equal(t, want, map[string][]string(reqs[i+1].Query))
	}
}

// The active list is read only when a spiking issue is in neither the fresh
// nor the regressed list, so a quiet cycle makes three requests.
func TestRead_QuietCycleMakesThreeRequests(t *testing.T) {
	si := newStandIn(t)
	si.set(func(s *standIn) {
		s.counts = map[string]int{"GO-HTTP-8": 30, "GO-HTTP-9": 25}
		s.regressed = []standInIssue{{ID: "4100000008", ShortID: "GO-HTTP-8", Project: "go-http", Level: "error", Substatus: "regressed", FirstSeen: clientTestNow.Add(-72 * time.Hour)}}
	})
	s := testSession(si.server.URL)
	_, err := read(context.Background(), s)
	require.NoError(t, err)
	assert.Equal(t, 3, s.requests)
}

// A redirect is answered, not followed, so the token never reaches the host
// it names.
func TestGet_DoesNotFollowRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()

	_, err := testSession(redirector.URL).counts(context.Background(), countPages)
	var re *readError
	require.ErrorAs(t, err, &re)
	assert.Equal(t, http.StatusFound, re.status)
	assert.Equal(t, "HTTP 302", err.Error())
	assert.Zero(t, elsewhere.Load())
}

// Each failed read's log text and the Status field of its notice: the HTTP
// status as digits, "unreadable answer" for a 2xx whose body cannot be used,
// and "no answer" when no answer arrived.
func TestGet_FailedReads(t *testing.T) {
	cases := []struct {
		name   string
		answer func(w http.ResponseWriter)
		want   string
		status string
	}{
		{"401", func(w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) }, "HTTP 401", "401"},
		{"403", func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) }, "HTTP 403", "403"},
		{"429", func(w http.ResponseWriter) { w.WriteHeader(http.StatusTooManyRequests) }, "HTTP 429", "429"},
		{"500", func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }, "HTTP 500", "500"},
		{"malformed body", func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"data": [`)) }, "unreadable answer", "unreadable answer"},
		{"wrong shape", func(w http.ResponseWriter) { _, _ = w.Write([]byte(`["not", "a", "table"]`)) }, "unreadable answer", "unreadable answer"},
		{"too large", func(w http.ResponseWriter) { _, _ = w.Write([]byte(strings.Repeat(" ", maxBodyBytes+1))) }, "answer too large", "unreadable answer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { tc.answer(w) }))
			defer srv.Close()
			_, err := testSession(srv.URL).counts(context.Background(), countPages)
			var re *readError
			require.ErrorAs(t, err, &re)
			assert.Equal(t, tc.want, err.Error())
			assert.Equal(t, tc.status, unreadableStatus(err))
		})
	}
}

func TestNoticeStatus_NoAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	base := srv.URL
	srv.Close()
	_, err := testSession(base).counts(context.Background(), countPages)
	var re *readError
	require.ErrorAs(t, err, &re)
	assert.Equal(t, "no answer", err.Error())
	assert.Equal(t, "no answer", unreadableStatus(err))
}

func TestGet_TimeoutIsAFailedRead(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)

	s := testSession(srv.URL)
	s.c.http.Timeout = 20 * time.Millisecond
	_, err := s.counts(context.Background(), countPages)
	var re *readError
	require.ErrorAs(t, err, &re)
	assert.Equal(t, "no answer within 15s", err.Error())
	assert.Equal(t, "no answer", unreadableStatus(err))
}

// A cancelled context ends a request in flight and is returned as itself,
// not as a failed read.
func TestGet_CancelEndsTheRequest(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := testSession(srv.URL).counts(ctx, countPages)
		done <- err
	}()
	time.Sleep(5 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		assert.True(t, errors.Is(err, context.Canceled), "got %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("the request was not cancelled")
	}
}

func TestRetryWait(t *testing.T) {
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	epoch := func(d time.Duration) string { return strconv.FormatInt(clientTestNow.Add(d).Unix(), 10) }
	cases := []struct {
		name   string
		header http.Header
		want   time.Duration
	}{
		{"Retry-After seconds", h("Retry-After", "42"), 42 * time.Second},
		{"Retry-After fraction", h("Retry-After", "1.5"), 1500 * time.Millisecond},
		{"Retry-After beats the reset header", h("Retry-After", "7", "X-Sentry-Rate-Limit-Reset", epoch(time.Minute)), 7 * time.Second},
		{"reset epoch second", h("X-Sentry-Rate-Limit-Reset", epoch(90*time.Second)), 90 * time.Second},
		{"reset in the past", h("X-Sentry-Rate-Limit-Reset", epoch(-time.Minute)), 0},
		{"clamped", h("Retry-After", "99999"), maxRetryWait},
		{"negative ignored", h("Retry-After", "-5"), 0},
		{"garbage ignored", h("Retry-After", "soon"), 0},
		{"none", h(), 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := retryWait(tc.header, clientTestNow)
			assert.InDelta(t, tc.want.Seconds(), got.Seconds(), 1)
		})
	}
}

func TestGet_429CarriesItsRetryWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	_, err := testSession(srv.URL).counts(context.Background(), countPages)
	var re *readError
	require.ErrorAs(t, err, &re)
	assert.Equal(t, "HTTP 429", err.Error())
	assert.Equal(t, 120*time.Second, re.retryAfter)
}

func TestNextCursor(t *testing.T) {
	both := `<https://sentry.io/api/0/organizations/psychic-homily/issues/?query=level:[fatal,error]&cursor=0:0:1>; rel="previous"; results="false"; cursor="0:0:1", ` +
		`<https://sentry.io/api/0/organizations/psychic-homily/issues/?query=level:[fatal,error]&cursor=0:100:0>; rel="next"; results="true"; cursor="0:100:0"`
	assert.Equal(t, "0:100:0", nextCursor(both))
	assert.Equal(t, "", nextCursor(strings.Replace(both, `rel="next"; results="true"`, `rel="next"; results="false"`, 1)))
	assert.Equal(t, "", nextCursor(""))
	assert.Equal(t, "", nextCursor(`<https://x/>; rel="next"; results="true"; cursor="0:100:0&evil=1"`))
}

// Pages are followed by cursor on this client's own URL, never by the Link
// entry's URL, and no more than the cap.
func TestIssues_PagesByCursorUpToTheCap(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { elsewhere.Add(1) }))
	defer other.Close()

	var cursors []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cursors = append(cursors, r.URL.Query().Get("cursor"))
		next := "0:" + strconv.Itoa(len(cursors)*100) + ":0"
		w.Header().Set("Link", `<`+other.URL+`/?cursor=`+next+`>; rel="next"; results="true"; cursor="`+next+`"`)
		_, _ = w.Write([]byte(`[{"id":"1","shortId":"GO-HTTP-1"}]`))
	}))
	defer srv.Close()

	rows, complete, err := testSession(srv.URL).issues(context.Background(), freshQuery, "24h", "new", 3, nil)
	require.NoError(t, err)
	assert.Len(t, rows, 3)
	assert.False(t, complete)
	assert.Equal(t, []string{"", "0:100:0", "0:200:0"}, cursors)
	assert.Zero(t, elsewhere.Load())
}

func TestIssues_LastPageIsComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", `<https://x/>; rel="previous"; results="false"; cursor="0:0:1", <https://x/>; rel="next"; results="false"; cursor="0:100:0"`)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	_, complete, err := testSession(srv.URL).issues(context.Background(), regressedQuery, "14d", "new", 3, nil)
	require.NoError(t, err)
	assert.True(t, complete)
}

// The active read stops at the first page that, with the pages before it,
// lists every issue it looks for; a row listed twice counts once.
func TestIssues_ActiveReadStopsOnceAllAreListed(t *testing.T) {
	pages := [][]string{{"GO-HTTP-A", "GO-HTTP-A"}, {"GO-HTTP-B"}, {"GO-HTTP-C"}}
	var served int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := pages[served]
		served++
		next := "0:" + strconv.Itoa(served*100) + ":0"
		w.Header().Set("Link", `<https://x/>; rel="next"; results="true"; cursor="`+next+`"`)
		rows := make([]string, 0, len(page))
		for _, shortID := range page {
			rows = append(rows, `{"id":"1","shortId":"`+shortID+`"}`)
		}
		_, _ = w.Write([]byte("[" + strings.Join(rows, ",") + "]"))
	}))
	defer srv.Close()

	wanted := map[string]bool{"GO-HTTP-A": true, "GO-HTTP-B": true}
	rows, _, err := testSession(srv.URL).issues(context.Background(), activeQuery, "1h", "date", 3, allListed(wanted))
	require.NoError(t, err)
	assert.Equal(t, 2, served, "the duplicate on page 1 does not stop the read; page 2 completes it")
	assert.Len(t, rows, 3)
}

// A regressed list counts as whole, so marks may be cleared, only when it came
// in one answer; read over two pages it does not, even when the last page
// ends the list.
func TestRead_RegressedListIsWholeOnlyInOneAnswer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pages int
		whole bool
	}{{"one page", 1, true}, {"two pages", 2, false}} {
		t.Run(tc.name, func(t *testing.T) {
			var regressedServed int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == eventsPath {
					_, _ = w.Write([]byte(`{"data":[]}`))
					return
				}
				if r.URL.Query().Get("query") == regressedQuery {
					regressedServed++
					if regressedServed < tc.pages {
						w.Header().Set("Link", `<https://x/>; rel="next"; results="true"; cursor="0:100:0"`)
					}
				}
				_, _ = w.Write([]byte(`[]`))
			}))
			defer srv.Close()

			snap, err := read(context.Background(), testSession(srv.URL))
			require.NoError(t, err)
			assert.Equal(t, tc.pages, regressedServed)
			assert.Equal(t, tc.whole, snap.regressedWhole)
		})
	}
}

// The read's requests end well inside runTimeout, and a cycle's longest run,
// its wait for a 429's retry time included, inside its lease.
func TestCycleTimingBounds(t *testing.T) {
	assert.Less(t, time.Duration(maxRequestsPerCycle)*requestTimeout, runTimeout)
	assert.Greater(t, runLease, maxInCycleRetryWait+runTimeout+bookkeepingTimeout)
}

func TestEventCount(t *testing.T) {
	for _, tc := range []struct {
		in float64
		n  int
		ok bool
	}{{12, 12, true}, {0, 0, true}, {-1, 0, false}, {1.5, 0, false}, {1e12, 0, false}} {
		n, ok := eventCount(tc.in)
		assert.Equal(t, tc.ok, ok, tc.in)
		assert.Equal(t, tc.n, n, tc.in)
	}
}
