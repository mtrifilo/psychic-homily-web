package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"psychic-homily-backend/internal/utils"
)

const (
	mbBaseURL   = "https://musicbrainz.org/ws/2"
	mbUserAgent = "PsychicHomily/1.0 (https://psychichomily.com)"
	// MusicBrainz rate limit: 1 request per second
	mbRateLimit = 1100 * time.Millisecond
	// mbMinScore is the minimum score the LEGACY SearchArtist path accepts.
	// IMPORTANT: the PSY-1191 discovery path (SearchArtistCandidates) is
	// deliberately SCORE-FREE — it applies an exact-name gate downstream instead,
	// because a score filter discards a correct match buried under a higher-scored
	// famous namesake. Do not extend mbMinScore to the candidate path.
	mbMinScore = 90
	// mbCandidateLimit caps the number of search candidates the discovery flow
	// fetches per artist. The exact-name gate (PSY-1191) keeps only candidates
	// whose name normalizes-equals the query, so a generous list improves recall
	// of the correct match buried under junk top-hits without inflating cost —
	// each kept candidate triggers exactly one rate-limited url-rels lookup.
	mbCandidateLimit = 15

	// Decline back-off. MusicBrainz declines a request with HTTP 503 or 429.
	// Before each attempt, views from WithDeclineRetry that are not suspended
	// (see mbGiveUpLimit) wait out the pause running then, once; other views
	// keep the shared pace and are refused during a Retry-After pause.
	//
	// mbDeclineBackoffBase is the pause after a first decline: about two pacing
	// slots. The pause doubles on each decline since the last success from any
	// view, up to mbDeclineBackoffMax, so each declined attempt costs a waiting
	// view one wait of at most backoffMax, or of at most mbRetryAfterMax when
	// MusicBrainz sends Retry-After, on top of the attempt itself (up to the
	// 30 s HTTP timeout) and its pacing slot. Against a MusicBrainz that
	// answers every attempt with Retry-After at the cap, one request can take
	// about 30 minutes, and three give-ups in a row about 90.
	mbDeclineBackoffBase = 2 * time.Second
	mbDeclineBackoffMax  = 30 * time.Second
	// mbRetryAfterMax caps a pause MusicBrainz asks for with Retry-After, which
	// binds every view, so the longest single wait is two minutes.
	mbRetryAfterMax = 2 * time.Minute
	// mbDeclineRetries is how many times a view from WithDeclineRetry sends a
	// declined request again before it gives up. At 40% independent declines
	// a request gives up with probability 0.4^12, about once in 60,000.
	mbDeclineRetries = 11
	// mbGiveUpLimit is how many requests in a row may give up on one view from
	// WithDeclineRetry before it stops waiting and retrying, until one of its
	// requests succeeds. Requests that fail for other reasons neither add to
	// nor reset the count. Three give-ups in a row is about 5e-15 at 40%
	// independent declines, so it marks MusicBrainz declining everything.
	mbGiveUpLimit = 3

	// mbDeclineSampleMaxLen bounds each header value and the body kept from a
	// declined response for logs.
	mbDeclineSampleMaxLen = 200
	// mbRetryAfterMaxLen bounds the Retry-After text kept for logs.
	mbRetryAfterMaxLen = 64
	// mbRateLimitHeadersMax bounds how many X-RateLimit headers are kept for logs.
	mbRateLimitHeadersMax = 16
	// mbDeclineDrainMax bounds how much of a declined body is read and discarded.
	mbDeclineDrainMax = 4 << 10
)

// MBArtistSearchResponse is the response from the MusicBrainz artist search endpoint.
type MBArtistSearchResponse struct {
	Artists []MBArtistResult `json:"artists"`
}

// MBArtistResult represents an artist from MusicBrainz search results.
type MBArtistResult struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	SortName       string  `json:"sort-name"`
	Score          int     `json:"score"`
	Disambiguation string  `json:"disambiguation"`
	Type           string  `json:"type"`
	Country        string  `json:"country"`
	Area           *MBArea `json:"area"`
	// BeginArea is the artist's origin/founding location (a City for bands).
	// MusicBrainz tags `area` as the broad area (often a Country) and
	// `begin-area` as the specific origin city — both are useful signals for
	// the region-confidence tier (PSY-1191).
	BeginArea *MBArea `json:"begin-area"`
}

// MBArea represents a geographic area from MusicBrainz. Type is one of
// "Country", "Subdivision" (US state), "City", etc.
type MBArea struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// MBArtistURLRelations is the response from the MusicBrainz artist lookup
// endpoint with `inc=url-rels`. Only the relations array is decoded.
type MBArtistURLRelations struct {
	Relations []MBURLRelation `json:"relations"`
}

// MBAreaRelations is the response from the MusicBrainz area lookup endpoint with
// `inc=area-rels`. Only the relations are decoded — enough to walk a City up to
// its parent Subdivision (US state), the hierarchy the artist search omits.
type MBAreaRelations struct {
	Relations []MBAreaRelation `json:"relations"`
}

// MBAreaRelation is one relationship on an area. MusicBrainz models a city's
// containing state as a `part of` relation whose linked Area is the parent
// Subdivision; the Direction label varies by how the edit was entered, so a
// caller identifies the parent by Area.Type ("Subdivision"), never Direction.
type MBAreaRelation struct {
	Type      string  `json:"type"`
	Direction string  `json:"direction"`
	Area      *MBArea `json:"area"`
}

// MBURLRelation is a single URL relationship on a MusicBrainz artist. The
// caller anchors on the parsed host of URL.Resource (NOT the Type string),
// because Spotify links arrive under several type labels ("free streaming",
// "streaming") and Bandcamp under "bandcamp" — host-anchoring is the robust,
// label-independent identity check.
type MBURLRelation struct {
	Type string `json:"type"`
	// Ended marks a relationship MusicBrainz considers no longer current (dead
	// link, delisted release). Enrichment writers skip ended relations.
	Ended bool `json:"ended"`
	URL   struct {
		Resource string `json:"resource"`
	} `json:"url"`
}

// MBLookupResult holds the result of a MusicBrainz artist lookup.
type MBLookupResult struct {
	MBID           string `json:"mbid"`
	Name           string `json:"name"`
	Score          int    `json:"score"`
	Disambiguation string `json:"disambiguation,omitempty"`
	Country        string `json:"country,omitempty"`
	Type           string `json:"type,omitempty"`
}

// IsValidMBID reports whether s is a canonical 36-char MusicBrainz UUID — the
// trust-boundary check before an MB-supplied id is stored. Delegates to the single
// shared implementation in utils (PSY-1281 consolidated the regex there so the
// pipeline and catalog copies can't drift); kept as a pipeline-level name because
// MB-result validation reads naturally at this layer.
func IsValidMBID(s string) bool {
	return utils.IsValidMBID(s)
}

// MusicBrainzClient provides rate-limited access to the MusicBrainz API.
//
// A client from NewMusicBrainzClient never waits on a decline back-off and never
// retries: it sends at the shared pace and returns a *DeclinedError when
// MusicBrainz declines, or, without sending, while a pause MusicBrainz asked for
// with Retry-After is running. That is the behaviour every caller that runs
// inside an HTTP request, or holds a claim with a reclaim deadline, needs.
// WithDeclineRetry and WithDeclineStats return views of the same client: every
// view shares one mbGate, so all of them together keep one pace and one
// back-off, and every view's declines and successes move it.
type MusicBrainzClient struct {
	*mbGate

	client   *http.Client
	baseURL  string // mbBaseURL unless set by NewMusicBrainzClientWithTransport or a test
	minScore int

	// retryDeclines makes this view wait out the back-off and send a declined
	// request again, up to declineRetries times, while fewer than giveUpLimit
	// of its requests in a row have given up.
	retryDeclines bool
	// giveUps counts requests in a row on this retrying view, and on the
	// WithDeclineStats views of it, that gave up on a decline; a successful
	// request on them resets it, and other failures leave it as it is. Nil on
	// a view that does not retry.
	giveUps *atomic.Int64
	// stats, when non-nil, receives what decline handling did during this
	// view's calls.
	stats *DeclineStats
}

// mbGate is the pacing and back-off state shared by every view of one client.
type mbGate struct {
	// mu serializes pacing and is held across the pacing wait, so concurrent
	// callers are granted slots at least rateLimit apart. It is never held
	// across a back-off wait.
	mu      sync.Mutex
	lastReq time.Time
	// rateLimit is the least time between the starts of two requests,
	// retries included. It is never below mbRateLimit outside tests and is
	// fixed before the gate paces anything.
	rateLimit time.Duration
	// clock is the time source of the pacing and the back-off.
	clock mbClock

	// backoffMu guards the back-off state below. It is never held while
	// sleeping. Lock order: mu before backoffMu.
	backoffMu sync.Mutex
	// notBefore ends the pause that retrying views wait out. It is never
	// earlier than retryAfterUntil.
	notBefore time.Time
	// retryAfterUntil ends a pause MusicBrainz asked for with Retry-After;
	// no view sends before it.
	retryAfterUntil time.Time
	// consecutiveDeclines counts declines since the last success from any view.
	consecutiveDeclines int

	backoffBase    time.Duration
	backoffMax     time.Duration
	retryAfterMax  time.Duration
	declineRetries int
	giveUpLimit    int
}

// mbClock is the time a gate paces and backs off by.
type mbClock interface {
	now() time.Time
	// sleep returns nil once d has passed, or ctx's error if ctx is done
	// first. A d of zero or less returns nil at once.
	sleep(ctx context.Context, d time.Duration) error
}

// realClock is the wall clock.
type realClock struct{}

func (realClock) now() time.Time { return time.Now() }

func (realClock) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// DeclineStats accumulates the requests a view from WithDeclineStats sent and
// what decline handling did during its calls. It is not safe for concurrent
// use: give each sequential caller its own.
type DeclineStats struct {
	// Requests counts requests this view handed to its HTTP transport,
	// retries included, whatever the answer. A request refused unsent during
	// a Retry-After pause is not one.
	Requests int
	// Declines counts attempts MusicBrainz declined.
	Declines int
	// Retries counts attempts made again after a declined attempt, or after
	// one refused unsent during a Retry-After pause.
	Retries int
	// FirstTriesSent and RetriesSent split Requests: a request sent as the
	// first attempt of a call's request (each page of a paged method is its
	// own request) is a first try; one sent as an attempt Retries counts is
	// a retry. FirstTriesSent + RetriesSent == Requests, and RetriesSent is
	// at most Retries: a retry refused unsent, or whose ctx ended while it
	// waited, is in Retries only.
	FirstTriesSent int
	RetriesSent    int
	// FirstTriesDeclined and RetriesDeclined split Declines the same way.
	FirstTriesDeclined int
	RetriesDeclined    int
	// BackoffWait is the time spent waiting for the client's back-off to end,
	// whichever caller's decline started it.
	BackoffWait time.Duration
	// RetryAfter is the last Retry-After value MusicBrainz sent with a
	// decline, truncated for logs; empty when none was sent.
	RetryAfter string
	// Sample is the first declined response seen; nil when none was.
	Sample *DeclineSample
}

// DeclineSample is what one declined response said, trimmed for logs.
type DeclineSample struct {
	// StatusCode is MusicBrainz's answer, 429 or 503.
	StatusCode int
	// RetryAfter is the Retry-After header, truncated; empty when absent.
	RetryAfter string
	// RateLimitHeaders lists every header whose name starts with X-RateLimit,
	// as "Name=value" pairs sorted by name and joined by "; "; empty when none.
	RateLimitHeaders string
	// Body is the start of the response body on one line.
	Body string
}

// DeclinedError reports that MusicBrainz declined a request (HTTP 429 or 503),
// or that the client did not send one because MusicBrainz asked for a pause
// with Retry-After that is still running.
type DeclinedError struct {
	// DeclineSample is the declined response; its StatusCode is 0 when the
	// request was not sent.
	DeclineSample
	// Until is when the pause this decline belongs to ends.
	Until time.Time
	// RetriesSuspended reports that the view would retry, but giveUpLimit of
	// its requests in a row had already given up, so it did not wait or retry.
	RetriesSuspended bool
}

func (e *DeclinedError) Error() string {
	switch {
	case e.StatusCode == 0:
		return fmt.Sprintf("rate limited (MusicBrainz asked for a pause until %s; request not sent)", e.Until.UTC().Format(time.RFC3339))
	case e.RetryAfter != "":
		return fmt.Sprintf("rate limited (HTTP %d, Retry-After %q)", e.StatusCode, e.RetryAfter)
	default:
		return fmt.Sprintf("rate limited (HTTP %d)", e.StatusCode)
	}
}

// MBStatusError reports a MusicBrainz answer other than 200 that is not a
// decline. Only MusicBrainzClient returns it.
type MBStatusError struct {
	StatusCode int
}

func (e *MBStatusError) Error() string {
	return fmt.Sprintf("unexpected status code: %d", e.StatusCode)
}

// NewMusicBrainzClient creates a new rate-limited MusicBrainz API client that
// never waits on a decline back-off (see MusicBrainzClient).
func NewMusicBrainzClient() *MusicBrainzClient {
	return &MusicBrainzClient{
		mbGate: &mbGate{
			rateLimit:      mbRateLimit,
			clock:          realClock{},
			backoffBase:    mbDeclineBackoffBase,
			backoffMax:     mbDeclineBackoffMax,
			retryAfterMax:  mbRetryAfterMax,
			declineRetries: mbDeclineRetries,
			giveUpLimit:    mbGiveUpLimit,
		},
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
		baseURL:  mbBaseURL,
		minScore: mbMinScore,
	}
}

// MusicBrainzAPIBaseURL is the MusicBrainz API a client sends to unless given
// another base URL.
const MusicBrainzAPIBaseURL = mbBaseURL

// MusicBrainzDefaultPace is the pace of a client from NewMusicBrainzClient or
// NewMusicBrainzClientWithTransport: the least time between the starts of two
// requests, retries included. No client paces faster.
const MusicBrainzDefaultPace = mbRateLimit

// NewMusicBrainzClientWithTransport returns a client with the pace, back-off,
// timeout and User-Agent of NewMusicBrainzClient that sends every request,
// redirects included, through transport to baseURL, or to MusicBrainz's API
// when baseURL is empty.
func NewMusicBrainzClientWithTransport(transport http.RoundTripper, baseURL string) *MusicBrainzClient {
	c := NewMusicBrainzClient()
	c.client.Transport = transport
	if baseURL != "" {
		c.baseURL = baseURL
	}
	return c
}

// NewMusicBrainzClientWithPace returns a client like
// NewMusicBrainzClientWithTransport whose requests, retries included, start
// at least pace apart across every view of it. A decline's back-off still
// delays an attempt when it ends later than the pace allows. A redirect is
// followed at once, inside its request, and is not paced. It refuses a
// pace shorter than MusicBrainzDefaultPace, so no client paces faster than
// one from NewMusicBrainzClient. The pace is fixed for the client's life.
func NewMusicBrainzClientWithPace(transport http.RoundTripper, baseURL string, pace time.Duration) (*MusicBrainzClient, error) {
	if pace < mbRateLimit {
		return nil, fmt.Errorf("a MusicBrainz pace of %s is faster than the client's pace of %s", pace, mbRateLimit)
	}
	c := NewMusicBrainzClientWithTransport(transport, baseURL)
	c.rateLimit = pace
	return c, nil
}

// Pace is the least time between the starts of two requests, retries
// included, across every view of c.
func (c *MusicBrainzClient) Pace() time.Duration {
	return c.rateLimit
}

// WithDeclineRetry returns a view of c for work no HTTP request waits on and
// that holds no claim with a reclaim deadline: sweeps, scheduled passes and
// commands. Before each attempt the view waits, honouring ctx, until the
// client's back-off ends, and it makes a declined request again up to
// declineRetries times before giving up with the *DeclinedError. Paged
// methods count each page as a request. After giveUpLimit of the view's
// requests in a row give up, the view behaves like a client from
// NewMusicBrainzClient, sending once at the shared pace, until one of its
// requests succeeds; its declines then carry
// RetriesSuspended. Each call returns a view with a fresh give-up count and
// no stats, so give each loop, or each pass, its own view; it shares pace and
// back-off with c. A view kept across a loop's cycles carries a suspension
// into the next cycle, where it sends once per request until one succeeds.
func (c *MusicBrainzClient) WithDeclineRetry() *MusicBrainzClient {
	v := *c
	v.retryDeclines = true
	v.giveUps = new(atomic.Int64)
	v.stats = nil
	return &v
}

// WithDeclineStats returns a view of c, keeping its retry behaviour, that adds
// what decline handling does during its calls to stats.
func (c *MusicBrainzClient) WithDeclineStats(stats *DeclineStats) *MusicBrainzClient {
	v := *c
	v.stats = stats
	return &v
}

// SearchArtist searches MusicBrainz for an artist by name.
// Returns the best match with score >= minScore, or nil if no match found.
func (c *MusicBrainzClient) SearchArtist(ctx context.Context, name string) (*MBLookupResult, error) {
	encodedName := url.QueryEscape(name)
	searchURL := fmt.Sprintf("%s/artist/?query=artist:%s&fmt=json&limit=5", c.baseURL, encodedName)

	body, err := c.get(ctx, searchURL)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz search failed: %w", err)
	}

	var result MBArtistSearchResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse musicbrainz response: %w", err)
	}

	if len(result.Artists) == 0 {
		return nil, nil
	}

	// Find best match with score >= minScore and case-insensitive name match
	var bestMatch *MBArtistResult
	for i, a := range result.Artists {
		if a.Score < c.minScore {
			continue
		}
		if !strings.EqualFold(a.Name, name) {
			continue
		}
		if bestMatch == nil || a.Score > bestMatch.Score {
			bestMatch = &result.Artists[i]
		}
	}

	if bestMatch == nil {
		return nil, nil
	}

	return &MBLookupResult{
		MBID:           bestMatch.ID,
		Name:           bestMatch.Name,
		Score:          bestMatch.Score,
		Disambiguation: bestMatch.Disambiguation,
		Country:        bestMatch.Country,
		Type:           bestMatch.Type,
	}, nil
}

// SearchArtistCandidates returns the raw MusicBrainz search results for a name,
// up to mbCandidateLimit, WITHOUT applying the score or name filters that
// SearchArtist uses. The discovery flow (PSY-1191) deliberately needs the full
// candidate list so it can apply its own exact-name gate — a top-match/score
// filter would discard the correct match when it is buried under a higher-scored
// famous namesake (e.g. the real "Dylan Day" under a junk top-hit). Identity is
// decided downstream by name normalization, never by MB score.
func (c *MusicBrainzClient) SearchArtistCandidates(ctx context.Context, name string) ([]MBArtistResult, error) {
	encodedName := url.QueryEscape(name)
	searchURL := fmt.Sprintf("%s/artist/?query=artist:%s&fmt=json&limit=%d", c.baseURL, encodedName, mbCandidateLimit)

	body, err := c.get(ctx, searchURL)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz search failed: %w", err)
	}

	var result MBArtistSearchResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse musicbrainz response: %w", err)
	}

	return result.Artists, nil
}

// LookupArtistURLRelations fetches an artist's URL relationships from
// MusicBrainz (`inc=url-rels`) and returns the relation list. The caller
// extracts platform links by host-anchoring on each relation's URL.Resource.
// mbid is a MusicBrainz UUID returned by a prior search; it is URL-path-escaped
// so a malformed value cannot alter the request target.
func (c *MusicBrainzClient) LookupArtistURLRelations(ctx context.Context, mbid string) ([]MBURLRelation, error) {
	lookupURL := fmt.Sprintf("%s/artist/%s?inc=url-rels&fmt=json", c.baseURL, url.PathEscape(mbid))

	body, err := c.get(ctx, lookupURL)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz url-rels lookup failed: %w", err)
	}

	var result MBArtistURLRelations
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse musicbrainz url-rels response: %w", err)
	}

	return result.Relations, nil
}

// MBArtistArtistRelations is the response from the MusicBrainz artist lookup
// with `inc=artist-rels`. ID is the artist's current id, which is not the id
// asked about when that one was merged into another.
type MBArtistArtistRelations struct {
	ID        string             `json:"id"`
	Relations []MBArtistRelation `json:"relations"`
}

// MBRelatedArtist is the nested peer artist on an artist-rels row.
type MBRelatedArtist struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// MBArtistRelation is one artist↔artist relationship. MusicBrainz repeats the
// same pair once per instrument/attribute on "member of band", and may keep
// both ended + current rows for "is person" — callers must dedupe.
type MBArtistRelation struct {
	Type       string           `json:"type"`
	TypeID     string           `json:"type-id"`
	Direction  string           `json:"direction"`
	Ended      bool             `json:"ended"`
	Attributes []string         `json:"attributes"`
	Artist     *MBRelatedArtist `json:"artist"`
}

// LookupArtistArtistRelations fetches an artist's artist-artist relationships
// from MusicBrainz (`inc=artist-rels`). Used by PSY-1382 to backfill member_of
// / side_project edges. mbid is path-escaped; shares this client's ~1 req/s throttle.
func (c *MusicBrainzClient) LookupArtistArtistRelations(ctx context.Context, mbid string) (*MBArtistArtistRelations, error) {
	lookupURL := fmt.Sprintf("%s/artist/%s?inc=artist-rels&fmt=json", c.baseURL, url.PathEscape(mbid))

	body, err := c.get(ctx, lookupURL)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz artist-rels lookup failed: %w", err)
	}

	var result MBArtistArtistRelations
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse musicbrainz artist-rels response: %w", err)
	}
	// MusicBrainz always sends the list, empty for an artist with none. A
	// response without it says nothing about the artist's relations.
	if result.Relations == nil {
		return nil, fmt.Errorf("musicbrainz artist-rels response has no relations list")
	}

	return &result, nil
}

// LookupAreaRelations fetches an area's relationships (inc=area-rels) so a caller
// can walk from a City to its parent Subdivision — the US state the artist search
// response leaves out when it tags a band by city alone (PSY-1255). Shares this
// client's process-wide ~1 req/s throttle; areaID is path-escaped so a malformed
// value cannot alter the request target.
func (c *MusicBrainzClient) LookupAreaRelations(ctx context.Context, areaID string) ([]MBAreaRelation, error) {
	lookupURL := fmt.Sprintf("%s/area/%s?inc=area-rels&fmt=json", c.baseURL, url.PathEscape(areaID))

	body, err := c.get(ctx, lookupURL)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz area-rels lookup failed: %w", err)
	}

	var result MBAreaRelations
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse musicbrainz area-rels response: %w", err)
	}

	return result.Relations, nil
}

// mbReleaseGroupSearchLimit is the default number of release-group candidates a
// cover-art search fetches. The caller applies a strict artist+title gate, so a
// modest list improves recall of the correct match without inflating cost.
const mbReleaseGroupSearchLimit = 10

// MBReleaseGroupSearchResponse is the response from the release-group search endpoint.
type MBReleaseGroupSearchResponse struct {
	ReleaseGroups []MBReleaseGroupResult `json:"release-groups"`
}

// MBReleaseGroupResult is a release-group (the album abstraction spanning all of
// an album's editions) from a MusicBrainz search. ID is the MBID the Cover Art
// Archive is keyed on (coverartarchive.org/release-group/{id}).
type MBReleaseGroupResult struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	PrimaryType string `json:"primary-type"` // "Album" | "EP" | "Single" | "Other" | "" (populated by the browse endpoint; the search path may leave it blank)
	// SecondaryTypes flags a special album that ALSO carries a primary type: a Live /
	// Compilation / Soundtrack / Remix / DJ-mix release-group is primary-type "Album"
	// (or "EP") PLUS the secondary type. The discography importer (PSY-1282) keeps only
	// the studio core, so it skips any release-group with a non-empty secondary list —
	// the primary-type filter alone is NOT sufficient to exclude them.
	SecondaryTypes   []string         `json:"secondary-types"`
	FirstReleaseDate string           `json:"first-release-date"` // "YYYY" | "YYYY-MM" | "YYYY-MM-DD" | ""
	ArtistCredit     []MBArtistCredit `json:"artist-credit"`
}

// MBArtistCredit is one credited artist on a release-group. Name is the credited
// name as it appears on the release (may be an alias / "feat." form); Artist.Name
// is the artist's canonical MusicBrainz name. The cover-art matcher checks both.
type MBArtistCredit struct {
	Name   string `json:"name"`
	Artist struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
}

// SearchReleaseGroups searches MusicBrainz for release-groups matching an artist +
// release title, returning up to `limit` raw candidates with NO score/name filter
// — the caller applies its own strict gate (mirroring the SearchArtistCandidates
// contract, PSY-1191). The release-group MBID it returns is what the Cover Art
// Archive is keyed on. It shares this client's process-wide ~1 req/s throttle
// (PSY-1208) so cover-art enrichment and discovery never collectively exceed
// MusicBrainz's per-IP limit.
//
// artist and title are embedded as quoted Lucene phrases with any interior double
// quotes stripped, so a value can't break out of the field query. An empty artist
// or title returns no results without an API call.
func (c *MusicBrainzClient) SearchReleaseGroups(ctx context.Context, artist, title string, limit int) ([]MBReleaseGroupResult, error) {
	if strings.TrimSpace(artist) == "" || strings.TrimSpace(title) == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = mbReleaseGroupSearchLimit
	}

	query := fmt.Sprintf(`artist:"%s" AND releasegroup:"%s"`, mbStripQuotes(artist), mbStripQuotes(title))
	searchURL := fmt.Sprintf("%s/release-group/?query=%s&fmt=json&limit=%d", c.baseURL, url.QueryEscape(query), limit)

	body, err := c.get(ctx, searchURL)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz release-group search failed: %w", err)
	}

	var result MBReleaseGroupSearchResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse musicbrainz release-group response: %w", err)
	}
	return result.ReleaseGroups, nil
}

// mbStripQuotes removes interior double quotes from a Lucene phrase value so a
// title/artist containing a quote can't break out of the quoted field query.
func mbStripQuotes(s string) string {
	return strings.ReplaceAll(s, `"`, " ")
}

// MBBrowseReleaseGroupsResponse is the MusicBrainz browse response: the count drives
// pagination (browse caps 100 per page) and release-groups carries the page.
type MBBrowseReleaseGroupsResponse struct {
	Count         int                    `json:"release-group-count"`
	ReleaseGroups []MBReleaseGroupResult `json:"release-groups"`
}

// browseReleaseGroupPageSize is MusicBrainz's max browse page.
const browseReleaseGroupPageSize = 100

// browseReleaseGroupMaxPages caps one browse at 2,000 release-groups — far above any
// real artist's discography — so a bad/stale count field can't loop forever.
const browseReleaseGroupMaxPages = 20

// BrowseArtistReleaseGroups returns an artist's release-groups via the browse-by-MBID
// endpoint (/release-group?artist={mbid}), paginated to completion and filtered to the
// requested PRIMARY types (e.g. {"album":true,"ep":true}; nil/empty = all). It is the
// discography importer's source (PSY-1282): browse-by-MBID is identity-verified — the
// release-groups are THIS artist's, not a homonym's — so, unlike the title-search
// path, no name gate is needed.
//
// The primary-type filter is applied CLIENT-side (the response carries primary-type)
// rather than via the server `type` param, so the method neither depends on
// MusicBrainz's multi-value type-filter syntax nor loses the per-result type it needs
// for mapping. Shares the process-wide ~1 req/s throttle (PSY-1208). mbid is
// query-escaped so a malformed value can't alter the request target; an invalid one
// simply yields no results.
func (c *MusicBrainzClient) BrowseArtistReleaseGroups(ctx context.Context, mbid string, primaryTypes map[string]bool) ([]MBReleaseGroupResult, error) {
	if strings.TrimSpace(mbid) == "" {
		return nil, nil
	}

	var out []MBReleaseGroupResult
	offset := 0
	for page := 0; page < browseReleaseGroupMaxPages; page++ {
		browseURL := fmt.Sprintf("%s/release-group?artist=%s&fmt=json&limit=%d&offset=%d",
			c.baseURL, url.QueryEscape(mbid), browseReleaseGroupPageSize, offset)
		body, err := c.get(ctx, browseURL)
		if err != nil {
			return nil, fmt.Errorf("musicbrainz release-group browse failed: %w", err)
		}

		var resp MBBrowseReleaseGroupsResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("failed to parse musicbrainz browse response: %w", err)
		}

		for _, rg := range resp.ReleaseGroups {
			if len(primaryTypes) == 0 || primaryTypes[strings.ToLower(rg.PrimaryType)] {
				out = append(out, rg)
			}
		}

		offset += len(resp.ReleaseGroups)
		// Done when the whole set is walked, or a page came back empty (defensive: a
		// stale/missing count must not wedge the loop).
		if len(resp.ReleaseGroups) == 0 || offset >= resp.Count {
			break
		}
	}
	return out, nil
}

// browseReleasePageSize is MusicBrainz's max browse page for releases.
const browseReleasePageSize = 100

// browseReleaseMaxPages caps one release browse at 1,000 releases per
// release-group — a release-group rarely has more than a few dozen releases
// (pressings/regions), so this is a defensive bound, not a working limit.
const browseReleaseMaxPages = 10

// MBBrowseReleasesResponse is the paginated response from the MusicBrainz
// release browse endpoint (`/release?release-group={mbid}&inc=url-rels`).
type MBBrowseReleasesResponse struct {
	Count    int               `json:"release-count"`
	Releases []MBReleaseResult `json:"releases"`
}

// MBReleaseResult is one release in a browse-by-release-group result. Only the
// fields the link enrichment needs are decoded; Relations carries the url-rels.
type MBReleaseResult struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Status    string          `json:"status"` // "Official", "Bootleg", …
	Date      string          `json:"date"`
	Relations []MBURLRelation `json:"relations"`
}

// BrowseReleaseURLRelations walks every release in a release-group (by RG-MBID)
// with url-rels included — one identity-verified call chain, no name search.
// MusicBrainz hangs streaming/purchase links on RELEASES, not release-groups
// (spiked 2026-07-01: RG-level url-rels were 0/50; release-level 35/50), so link
// enrichment must browse at this level. Rate-limited via the shared throttle;
// interruptible via ctx.
func (c *MusicBrainzClient) BrowseReleaseURLRelations(ctx context.Context, rgMBID string) ([]MBReleaseResult, error) {
	if strings.TrimSpace(rgMBID) == "" {
		return nil, nil
	}

	var out []MBReleaseResult
	offset := 0
	for page := 0; page < browseReleaseMaxPages; page++ {
		browseURL := fmt.Sprintf("%s/release?release-group=%s&inc=url-rels&fmt=json&limit=%d&offset=%d",
			c.baseURL, url.QueryEscape(rgMBID), browseReleasePageSize, offset)
		body, err := c.get(ctx, browseURL)
		if err != nil {
			return nil, fmt.Errorf("musicbrainz release browse failed: %w", err)
		}

		var resp MBBrowseReleasesResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("failed to parse musicbrainz release browse response: %w", err)
		}

		out = append(out, resp.Releases...)

		offset += len(resp.Releases)
		// Done when the whole set is walked, or a page came back empty (defensive:
		// a stale/missing count must not wedge the loop).
		if len(resp.Releases) == 0 || offset >= resp.Count {
			break
		}
	}
	return out, nil
}

// get performs one request: a GET through throttle. If this view waits on
// declines when the request starts (see waitsOnDecline), a declined request is
// sent again, up to declineRetries times. Every other error, and every decline
// on any other view, returns at once. On a retrying view, a request that ends
// in a decline adds one to the view's give-up count and a successful one
// resets it.
func (c *MusicBrainzClient) get(ctx context.Context, url string) ([]byte, error) {
	waiting := c.waitsOnDecline()
	for attempt := 0; ; attempt++ {
		body, err := c.attempt(ctx, url, waiting, attempt > 0)
		if err == nil {
			if c.retryDeclines {
				c.giveUps.Store(0)
			}
			return body, nil
		}
		var declined *DeclinedError
		if !errors.As(err, &declined) {
			return nil, err
		}
		if !waiting || attempt >= c.declineRetries {
			if c.retryDeclines {
				c.giveUps.Add(1)
				declined.RetriesSuspended = !waiting
			}
			return nil, err
		}
		c.stats.addRetry()
	}
}

// attempt sends one request once throttle allows it; retry reports that it is
// an attempt made again, as DeclineStats.Retries counts them.
func (c *MusicBrainzClient) attempt(ctx context.Context, url string, waiting, retry bool) ([]byte, error) {
	if err := c.throttle(ctx, waiting); err != nil {
		return nil, err
	}
	return c.doRequestCtx(ctx, url, retry)
}

// waitsOnDecline reports whether this view waits out the back-off and retries
// right now: it is a retrying view and fewer than giveUpLimit of its requests
// in a row have given up.
func (c *MusicBrainzClient) waitsOnDecline() bool {
	return c.retryDeclines && c.giveUps.Load() < int64(c.giveUpLimit)
}

// throttle blocks until this view may send one request, or returns why it may
// not. Slots are granted at least rateLimit apart across every view of the
// client. A waiting view first waits, honouring ctx, until the back-off
// running when it checks ends, which covers any Retry-After pause running
// then. It waits at most once per attempt, so declines from other views cannot
// keep it waiting: after that wait it is bound, like any other view, only by
// a Retry-After pause, which refuses the attempt with a *DeclinedError
// without sending. Any other view keeps the pace and is refused only during a
// Retry-After pause.
//
// mu is held across the pacing wait, so a caller can block acquiring it for
// about one rateLimit per caller queued ahead; only the wait after acquiring
// mu is ctx-cancellable. That bounded wait is the cost of one process-wide
// pace. A back-off wait holds no lock, so it never delays any other view.
func (c *MusicBrainzClient) throttle(ctx context.Context, waiting bool) error {
	honourBackoff := waiting
	for {
		if until, paused := c.pauseFor(honourBackoff); paused {
			if !honourBackoff {
				return &DeclinedError{Until: until}
			}
			if err := c.waitBackoff(ctx, until); err != nil {
				return err
			}
			honourBackoff = false
			continue
		}
		granted, err := c.claimSlot(ctx, honourBackoff)
		if err != nil || granted {
			return err
		}
	}
}

// claimSlot waits for the next pacing slot and claims it, unless a pause that
// binds the caller (see pauseFor) began during the wait; then it claims
// nothing and reports false.
func (c *MusicBrainzClient) claimSlot(ctx context.Context, honourBackoff bool) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if wait := c.rateLimit - c.clock.now().Sub(c.lastReq); wait > 0 {
		if err := c.clock.sleep(ctx, wait); err != nil {
			return false, err
		}
	}
	if _, paused := c.pauseFor(honourBackoff); paused {
		return false, nil
	}
	c.lastReq = c.clock.now()
	return true, nil
}

// waitBackoff sleeps until the back-off ends or ctx is done, and adds the time
// slept to this view's stats.
func (c *MusicBrainzClient) waitBackoff(ctx context.Context, until time.Time) error {
	start := c.clock.now()
	_ = c.clock.sleep(ctx, until.Sub(start))
	c.stats.addBackoffWait(c.clock.now().Sub(start))
	return ctx.Err()
}

// pauseFor returns when the pause binding a caller ends and whether it is
// still running: the back-off, which never ends before the Retry-After pause,
// when honourBackoff is set, and the Retry-After pause otherwise.
func (g *mbGate) pauseFor(honourBackoff bool) (time.Time, bool) {
	g.backoffMu.Lock()
	defer g.backoffMu.Unlock()
	until := g.retryAfterUntil
	if honourBackoff {
		until = g.notBefore
	}
	return until, g.clock.now().Before(until)
}

// recordDecline extends the back-off after a decline and returns when it ends.
// The pause is backoffBase doubled per decline since the last success, capped
// at backoffMax. A Retry-After pause, capped at retryAfterMax, binds every view
// and lengthens the back-off when longer. A pause already running past a new
// end is kept.
func (g *mbGate) recordDecline(retryAfter time.Duration) time.Time {
	g.backoffMu.Lock()
	defer g.backoffMu.Unlock()

	now := g.clock.now()
	g.consecutiveDeclines++
	pause := g.backoffBase
	for i := 1; i < g.consecutiveDeclines && pause < g.backoffMax; i++ {
		pause *= 2
	}
	pause = min(pause, g.backoffMax)
	if retryAfter > 0 {
		asked := min(retryAfter, g.retryAfterMax)
		if until := now.Add(asked); until.After(g.retryAfterUntil) {
			g.retryAfterUntil = until
		}
		pause = max(pause, asked)
	}
	if until := now.Add(pause); until.After(g.notBefore) {
		g.notBefore = until
	}
	return g.notBefore
}

// recordSuccess resets the pause growth, whichever view succeeded. A pause
// already running is kept.
func (g *mbGate) recordSuccess() {
	g.backoffMu.Lock()
	defer g.backoffMu.Unlock()
	g.consecutiveDeclines = 0
}

// retryAfterParseCap bounds a parsed Retry-After before any other cap applies,
// so a huge value cannot overflow time.Duration.
const retryAfterParseCap = 24 * time.Hour

// parseRetryAfter reads a Retry-After value, delay-seconds or an HTTP date,
// as a duration from now. An empty, unreadable or past value is 0.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(min(secs, int64(retryAfterParseCap/time.Second))) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return min(max(t.Sub(now), 0), retryAfterParseCap)
	}
	return 0
}

func (s *DeclineStats) addRequest(retry bool) {
	if s == nil {
		return
	}
	s.Requests++
	if retry {
		s.RetriesSent++
	} else {
		s.FirstTriesSent++
	}
}

func (s *DeclineStats) addRetry() {
	if s != nil {
		s.Retries++
	}
}

func (s *DeclineStats) addDecline(sample DeclineSample, retry bool) {
	if s == nil {
		return
	}
	s.Declines++
	if retry {
		s.RetriesDeclined++
	} else {
		s.FirstTriesDeclined++
	}
	if sample.RetryAfter != "" {
		s.RetryAfter = sample.RetryAfter
	}
	if s.Sample == nil {
		s.Sample = &sample
	}
}

// newDeclineSample reads what a declined response said, trimmed for logs:
// every value on one line and at most mbDeclineSampleMaxLen bytes (Retry-After
// at most mbRetryAfterMaxLen), keeping the first mbRateLimitHeadersMax
// X-RateLimit header names in sorted order. It reads at most
// mbDeclineSampleMaxLen bytes of the body.
func newDeclineSample(resp *http.Response) DeclineSample {
	sample := DeclineSample{
		StatusCode: resp.StatusCode,
		RetryAfter: logSafe(resp.Header.Get("Retry-After"), mbRetryAfterMaxLen),
	}

	var names []string
	for name := range resp.Header {
		if strings.HasPrefix(strings.ToLower(name), "x-ratelimit") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) > mbRateLimitHeadersMax {
		names = names[:mbRateLimitHeadersMax]
	}
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		value := logSafe(strings.Join(resp.Header.Values(name), ","), mbDeclineSampleMaxLen)
		pairs = append(pairs, logSafe(name, mbDeclineSampleMaxLen)+"="+value)
	}
	sample.RateLimitHeaders = strings.Join(pairs, "; ")

	body, _ := io.ReadAll(io.LimitReader(resp.Body, mbDeclineSampleMaxLen))
	sample.Body = logSafe(string(body), mbDeclineSampleMaxLen)
	return sample
}

// logSafe puts s on one line with valid UTF-8, then truncates it to at most
// maxLen bytes without splitting a character.
func logSafe(s string, maxLen int) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "?")), " ")
	if len(s) <= maxLen {
		return s
	}
	cut := maxLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func (s *DeclineStats) addBackoffWait(d time.Duration) {
	if s != nil {
		s.BackoffWait += d
	}
}

// doRequestCtx performs a context-bound HTTP GET with proper headers. A 429 or
// 503 extends the client's back-off and returns a *DeclinedError; any other
// answer but 200 returns a *MBStatusError; a 200 resets the pause growth.
// retry reports that the request is an attempt made again, for the stats.
func (c *MusicBrainzClient) doRequestCtx(ctx context.Context, url string, retry bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", mbUserAgent)
	req.Header.Set("Accept", "application/json")

	c.stats.addRequest(retry)
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // deferred Close; nothing actionable on failure

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		sample := newDeclineSample(resp)
		// Draining a short body lets the connection be reused for the retry.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, mbDeclineDrainMax))
		until := c.recordDecline(parseRetryAfter(resp.Header.Get("Retry-After"), c.clock.now()))
		c.stats.addDecline(sample, retry)
		return nil, &DeclinedError{DeclineSample: sample, Until: until}
	}

	if resp.StatusCode != http.StatusOK {
		return nil, &MBStatusError{StatusCode: resp.StatusCode}
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	c.recordSuccess()

	return body, nil
}
