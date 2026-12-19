package sentrywatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// requestTimeout bounds one GET, connection to last byte.
	requestTimeout = 15 * time.Second

	// maxBodyBytes bounds how much of one answer is read. A page of 100
	// issues with their stats is a few hundred kilobytes.
	maxBodyBytes = 4 << 20

	// pageSize is the most rows Sentry returns per page on both endpoints.
	pageSize = 100

	// maxRetryWait bounds the wait a 429 names, so a misread header cannot
	// silence the watch for longer than this.
	maxRetryWait = time.Hour

	userAgent = "psychic-homily-backend sentry-watch"
)

// The paths the watch reads. Both are GET only.
const (
	issuesPath = "/api/0/organizations/" + organizationSlug + "/issues/"
	eventsPath = "/api/0/organizations/" + organizationSlug + "/events/"
)

// The issue searches. The level and status filters are applied again to each
// decoded row, so a search term Sentry ignored widens a read and never a
// notice.
const (
	levelFilter = "level:[fatal,error,warning]"
	// freshQuery lists the candidates for a "new" notice.
	freshQuery = "is:unresolved " + levelFilter + " firstSeen:-24h"
	// regressedQuery lists the candidates for a "back" notice.
	regressedQuery = "is:unresolved is:regressed " + levelFilter
	// activeQuery lists the issues seen in the last hour, read only for a
	// spiking issue neither search above returned.
	activeQuery = "is:unresolved " + levelFilter + " lastSeen:-1h"
)

// productionEnvironment is the only Sentry environment the watch reads.
const productionEnvironment = "production"

// issue is one row of the organization issue list. It decodes only the
// fields the watch uses: there is no field for an issue's title, culprit,
// message, metadata, tags or any event value, so none of them is ever held.
type issue struct {
	ID        string `json:"id"`
	ShortID   string `json:"shortId"`
	Level     string `json:"level"`
	Status    string `json:"status"`
	Substatus string `json:"substatus"`
	FirstSeen string `json:"firstSeen"`
	Permalink string `json:"permalink"`
	Project   struct {
		Slug string `json:"slug"`
	} `json:"project"`
}

// issueCount is one row of the events table grouped by issue: the issue's
// short ID and how many of its events fell in the window.
type issueCount struct {
	Issue string  `json:"issue"`
	Count float64 `json:"count()"`
}

// eventsTable is the events endpoint's answer; its meta is not decoded.
type eventsTable struct {
	Data []issueCount `json:"data"`
}

// readError is a read that did not get a usable answer. Its text is the
// status or a fixed description, never a URL, a header or a body.
type readError struct {
	// status is the HTTP status of a non-2xx answer, 0 otherwise.
	status int
	reason string
	// answered is true when a 2xx answer arrived whose body could not be
	// used.
	answered bool
	// retryAfter is the wait a 429 named, clamped to maxRetryWait; zero when
	// it named none.
	retryAfter time.Duration
}

func (e *readError) Error() string {
	if e.status != 0 {
		return fmt.Sprintf("HTTP %d", e.status)
	}
	return e.reason
}

// The Status field's values when a read got no HTTP status to show.
const (
	noticeStatusNoAnswer   = "no answer"
	noticeStatusUnreadable = "unreadable answer"
)

// noticeStatus is the value of the "could not be read" notice's Status
// field: the HTTP status as digits, or one of the two fixed values above.
func (e *readError) noticeStatus() string {
	switch {
	case e.status != 0:
		return strconv.Itoa(e.status)
	case e.answered:
		return noticeStatusUnreadable
	default:
		return noticeStatusNoAnswer
	}
}

// client reads Sentry's API with one token, from one base URL.
type client struct {
	http  *http.Client
	base  string
	token string
	now   func() time.Time
}

// newClient returns a client that follows no redirect: a 3xx is answered as
// the response it is, so the token never leaves for a host an answer names.
func newClient(base, token string, now func() time.Time) *client {
	return &client{
		http: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		base:  base,
		token: token,
		now:   now,
	}
}

// session counts the requests one cycle makes.
type session struct {
	c        *client
	requests int
}

// counts returns each issue's event count in production over the trailing
// hour, by short ID, reading at most maxPages pages in descending count. An
// issue on no page read is absent.
func (s *session) counts(ctx context.Context, maxPages int) (map[string]int, error) {
	q := url.Values{}
	q.Set("dataset", "errors")
	q.Add("field", "issue")
	q.Add("field", "count()")
	q.Set("environment", productionEnvironment)
	q.Set("statsPeriod", "1h")
	q.Set("sort", "-count()")
	q.Set("per_page", strconv.Itoa(pageSize))

	counts := map[string]int{}
	for page := 0; page < maxPages; page++ {
		var table eventsTable
		next, err := s.get(ctx, eventsPath, q, &table)
		if err != nil {
			return nil, err
		}
		for _, row := range table.Data {
			if n, ok := eventCount(row.Count); ok && shortIDPattern.MatchString(row.Issue) {
				counts[row.Issue] = n
			}
		}
		if next == "" {
			break
		}
		q.Set("cursor", next)
	}
	return counts, nil
}

// eventCount converts a decoded count to an int, refusing a value that is
// not a whole, non-negative number in range.
func eventCount(f float64) (int, bool) {
	if math.IsNaN(f) || f < 0 || f > math.MaxInt32 || f != math.Trunc(f) {
		return 0, false
	}
	return int(f), true
}

// issues lists the production issues query selects, reading at most maxPages
// pages and stopping early once done reports true for the rows so far.
// complete is true when the last page read was the list's last.
func (s *session) issues(ctx context.Context, query, statsPeriod, sort string, maxPages int, done func([]issue) bool) (rows []issue, complete bool, err error) {
	q := url.Values{}
	q.Set("environment", productionEnvironment)
	q.Set("query", query)
	q.Set("statsPeriod", statsPeriod)
	q.Set("sort", sort)
	q.Set("limit", strconv.Itoa(pageSize))

	for page := 0; page < maxPages; page++ {
		var batch []issue
		next, err := s.get(ctx, issuesPath, q, &batch)
		if err != nil {
			return nil, false, err
		}
		rows = append(rows, batch...)
		if next == "" {
			return rows, true, nil
		}
		if done != nil && done(rows) {
			return rows, false, nil
		}
		q.Set("cursor", next)
	}
	return rows, false, nil
}

// get makes one GET of path with q and decodes the answer's JSON into out. It
// returns the cursor of the next page, "" when there is none. A failed read
// is a *readError, or ctx's error when ctx ended first.
func (s *session) get(ctx context.Context, path string, q url.Values, out any) (string, error) {
	s.requests++
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.c.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return "", &readError{reason: "could not build the request"}
	}
	req.Header.Set("Authorization", "Bearer "+s.c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := s.c.http.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		var netErr interface{ Timeout() bool }
		if errors.As(err, &netErr) && netErr.Timeout() {
			return "", &readError{reason: "no answer within " + requestTimeout.String()}
		}
		return "", &readError{reason: "no answer"}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyBytes))
		e := &readError{status: resp.StatusCode}
		if resp.StatusCode == http.StatusTooManyRequests {
			e.retryAfter = retryWait(resp.Header, s.c.now())
		}
		return "", e
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		return "", &readError{reason: "answer cut off", answered: true}
	}
	if len(body) > maxBodyBytes {
		return "", &readError{reason: "answer too large", answered: true}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return "", &readError{reason: "unreadable answer", answered: true}
	}
	return nextCursor(resp.Header.Get("Link")), nil
}

// retryWait reads the wait a 429 names: Retry-After in seconds, else the
// X-Sentry-Rate-Limit-Reset epoch second Sentry documents on every answer.
// It is clamped to [0, maxRetryWait].
func retryWait(h http.Header, now time.Time) time.Duration {
	if f, err := strconv.ParseFloat(strings.TrimSpace(h.Get("Retry-After")), 64); err == nil && validSeconds(f) {
		return clampWait(time.Duration(math.Min(f, maxRetryWait.Seconds()) * float64(time.Second)))
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(h.Get("X-Sentry-Rate-Limit-Reset")), 64); err == nil && validSeconds(f) {
		secs := math.Min(f-float64(now.Unix()), maxRetryWait.Seconds())
		return clampWait(time.Duration(secs * float64(time.Second)))
	}
	return 0
}

func validSeconds(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 }

func clampWait(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	if d > maxRetryWait {
		return maxRetryWait
	}
	return d
}

// cursorAttr is a Link entry's cursor attribute. The value is limited to the
// characters Sentry's cursors use, and is sent back only as a query value of
// a URL this client builds; the Link entry's own URL is never requested.
var cursorAttr = regexp.MustCompile(`cursor="([0-9A-Za-z:._-]{1,128})"`)

// nextCursor returns the cursor of the Link header's rel="next" entry when
// that entry says results="true", and "" otherwise.
func nextCursor(link string) string {
	for _, entry := range strings.Split(link, ",") {
		if !strings.Contains(entry, `rel="next"`) || !strings.Contains(entry, `results="true"`) {
			continue
		}
		if m := cursorAttr.FindStringSubmatch(entry); m != nil {
			return m[1]
		}
	}
	return ""
}
