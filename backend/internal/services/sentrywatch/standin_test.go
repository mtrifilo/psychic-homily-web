package sentrywatch

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"psychic-homily-backend/internal/services/notification"
)

// testToken is a made-up token. No test sends it anywhere but a local
// stand-in.
const testToken = "sntryu_madeup_test_token_0000"

// errorTextMarker is in the title, culprit, message, metadata and tags of
// every issue row the stand-in serves, so a notice or log line that quoted
// any of them is caught.
const errorTextMarker = "zyxerrortext"

// standInIssue is one issue row the stand-in serves.
type standInIssue struct {
	ID        string
	ShortID   string
	Project   string
	Level     string
	Status    string
	Substatus string
	FirstSeen time.Time
	Permalink string
}

// json renders the row as Sentry's issue list does, with the text fields the
// watch must never read filled with errorTextMarker.
func (i standInIssue) json() map[string]any {
	status := i.Status
	if status == "" {
		status = "unresolved"
	}
	return map[string]any{
		"id":        i.ID,
		"shortId":   i.ShortID,
		"title":     errorTextMarker + " TypeError: cannot read secret",
		"culprit":   errorTextMarker + " /api/bandcamp/album-id",
		"metadata":  map[string]any{"value": errorTextMarker + " message", "filename": errorTextMarker},
		"tags":      []map[string]any{{"key": "url", "value": errorTextMarker}},
		"level":     i.Level,
		"status":    status,
		"substatus": i.Substatus,
		"firstSeen": i.FirstSeen.UTC().Format(time.RFC3339Nano),
		"lastSeen":  i.FirstSeen.UTC().Format(time.RFC3339Nano),
		"count":     "150",
		"permalink": i.Permalink,
		"project":   map[string]any{"id": "2", "name": errorTextMarker, "slug": i.Project},
	}
}

// recordedRequest is one request the stand-in received.
type recordedRequest struct {
	Method string
	Path   string
	Query  url.Values
	Auth   string
}

// standIn is a local stand-in for Sentry's API: it serves the issue lists by
// the query they ask for and the events table, and records every request.
type standIn struct {
	server *httptest.Server

	mu        sync.Mutex
	counts    map[string]int
	fresh     []standInIssue
	regressed []standInIssue
	active    []standInIssue
	// fail, when set, answers every request.
	fail     func(w http.ResponseWriter)
	requests []recordedRequest
	// beforeActive, when set, runs before the active list is answered, the
	// last request of a read that makes it.
	beforeActive func()
}

func newStandIn(t *testing.T) *standIn {
	t.Helper()
	s := &standIn{counts: map[string]int{}}
	s.server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.server.Close)
	return s
}

func (s *standIn) set(f func(s *standIn)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

func (s *standIn) recorded() []recordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedRequest(nil), s.requests...)
}

func (s *standIn) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, recordedRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Auth: r.Header.Get("Authorization")})
	fail, before := s.fail, s.beforeActive
	s.mu.Unlock()

	if fail != nil {
		fail(w)
		return
	}
	if r.URL.Query().Get("query") == activeQuery && before != nil {
		before()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case eventsPath:
		rows := []map[string]any{}
		for shortID, n := range s.counts {
			rows = append(rows, map[string]any{"issue": shortID, "count()": n})
		}
		writeJSON(w, map[string]any{"data": rows, "meta": map[string]any{"fields": map[string]string{"count()": "integer"}}})
	case issuesPath:
		var list []standInIssue
		switch r.URL.Query().Get("query") {
		case freshQuery:
			list = s.fresh
		case regressedQuery:
			list = s.regressed
		case activeQuery:
			list = s.active
		default:
			http.Error(w, `{"detail":"unexpected query"}`, http.StatusBadRequest)
			return
		}
		rows := []map[string]any{}
		for _, i := range list {
			rows = append(rows, i.json())
		}
		writeJSON(w, rows)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		panic(err)
	}
}

// recordingSender records the notices the watch sends.
type recordingSender struct {
	mu          sync.Mutex
	problems    []notification.SentryProblem
	unreadables []string
}

func (r *recordingSender) NotifySentryProblem(p notification.SentryProblem) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.problems = append(r.problems, p)
}

func (r *recordingSender) NotifySentryUnreadable(status string, since time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unreadables = append(r.unreadables, fmt.Sprintf("%s since %s", status, since.UTC().Format(time.RFC3339)))
}

// take returns and forgets what was sent.
func (r *recordingSender) take() ([]notification.SentryProblem, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, u := r.problems, r.unreadables
	r.problems, r.unreadables = nil, nil
	return p, u
}

// fakeClock is a settable clock whose After fires at once and records the
// wait asked for.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	waited []time.Duration
}

func newFakeClock(now time.Time) *fakeClock { return &fakeClock{now: now} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waited = append(c.waited, d)
	c.now = c.now.Add(d)
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

func (c *fakeClock) waits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waited...)
}
