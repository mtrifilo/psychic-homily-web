// Street-address geocoding via the public Nominatim/OpenStreetMap API.
//
// This is a NEW sibling of the offline GeoNames geocoder in geo.go, not a
// replacement: the offline geocoder resolves (city, state, country) to a city
// centroid + timezone + metro with no network, and scenes/timezone derivation
// depend on it. Nominatim resolves a full STREET address to street-level
// coordinates, which requires a network call — so it is rate-limited, retried,
// and always optional for callers (a venue write must never block on it).
//
// Usage-policy compliance (https://operations.osmfoundation.org/policies/nominatim/):
// at most one request per second, enforced process-wide by the shared client
// from DefaultNominatim; a custom identifying User-Agent with a contact
// channel (override via NOMINATIM_CONTACT); no API key. The limiter is
// per-process — do NOT run the backfill CLI against the public endpoint while
// the live server is taking venue-write traffic, or the aggregate exceeds the
// budget (run the backfill off-hours or point it at a self-hosted instance
// via NOMINATIM_BASE_URL).
package geo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Street-geocode precision labels stored in venues.geocode_precision.
const (
	// PrecisionRooftop: the hit is a concrete OSM feature at the address — a
	// building, an address node, an amenity/shop/venue POI.
	PrecisionRooftop = "rooftop"
	// PrecisionInterpolated: the point was interpolated along a road from
	// house-number ranges, or the match is road-level.
	PrecisionInterpolated = "interpolated"
	// PrecisionCity: only a locality-level match — no more precise than the
	// existing offline city-centroid columns.
	PrecisionCity = "city"
	// PrecisionNameSearch: the venue had no address; the point and the stored
	// address both come from an OSM place found by searching the venue's NAME
	// in its city (SearchPlaces), not from resolving an address the venue
	// already carried. The point is the matched feature's own position.
	PrecisionNameSearch = "name_search"
)

// AddressQuery is a structured street-address lookup. Street carries the house
// number + street name exactly as stored in venues.address; the remaining
// fields scope the search so a common street name resolves in the right place.
type AddressQuery struct {
	Street  string
	City    string
	State   string
	Zipcode string
	Country string

	// LinePostcode is a postcode found in the stored street line's own
	// "city, state zip" tail. It is never sent and is not part of Key: it only
	// lets GeocodeAddressVerified check a row the street alone cannot pin
	// (verifyAddressRow).
	LinePostcode string
}

// Key is the canonical "what was geocoded" string: the non-empty components
// joined in a fixed order. venues.geocoded_address stores it with a hit, and
// a miss memo built from it (with the lookup rules version) with a miss, so an
// unchanged address is skipped on backfill re-runs, and a stale geocode (any
// component changed since it was produced) is detectable by comparison.
func (q AddressQuery) Key() string {
	return joinNonEmpty(q.Street, q.City, q.State, q.Zipcode, q.Country)
}

// joinNonEmpty trims each part and joins the non-empty ones with ", ".
func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, ", ")
}

// AddressResult is a resolved street-address hit.
type AddressResult struct {
	Latitude  float64
	Longitude float64
	Precision string // one of the Precision* constants
}

// AddressGeocoder resolves a street address to coordinates. It is a narrow
// interface so callers can stub it in tests and a future provider swap touches
// one implementation. ok=false with a nil error is a MISS (the address simply
// doesn't resolve); a non-nil error is a transport/service failure that a later
// retry (e.g. the backfill CLI) may succeed on.
//
// GeocodeAddress takes the first row as the answer. GeocodeAddressVerified is
// the looser fallback for an address that missed: it takes a row only when the
// row is verifiably the queried address in the queried city and state.
type AddressGeocoder interface {
	GeocodeAddress(ctx context.Context, q AddressQuery) (AddressResult, bool, error)
	GeocodeAddressVerified(ctx context.Context, q AddressQuery, form LookupForm) (AddressResult, bool, error)
}

const (
	nominatimDefaultBaseURL = "https://nominatim.openstreetmap.org"

	// EnvNominatimBaseURL overrides the Nominatim endpoint — a self-hosted
	// instance, or a local stub in tests/manual verification.
	EnvNominatimBaseURL = "NOMINATIM_BASE_URL"

	// EnvNominatimContact overrides the contact channel embedded in the
	// User-Agent (email address or URL the OSM operators can actually reach —
	// set this to a monitored mailbox in production).
	EnvNominatimContact = "NOMINATIM_CONTACT"

	// nominatimDefaultContact is the fallback contact channel. The site URL is
	// itself a reachable channel per the policy; noreply@ is the app's existing
	// outbound sender identity. Prefer overriding via NOMINATIM_CONTACT.
	nominatimDefaultContact = "https://psychichomily.com; noreply@psychichomily.com"

	// nominatimMinInterval spaces requests to stay under the policy's absolute
	// maximum of 1 request/second, with margin for clock skew.
	nominatimMinInterval = 1100 * time.Millisecond

	nominatimMaxAttempts = 3
)

// NominatimClient implements AddressGeocoder against a Nominatim server.
// The zero value is not usable; construct via NewNominatimClient or share the
// process-wide DefaultNominatim.
type NominatimClient struct {
	httpClient  *http.Client
	baseURL     string
	userAgent   string
	minInterval time.Duration

	// sem (capacity 1) serializes requests — including the pre-request wait —
	// so the 1-request/second budget holds across all goroutines sharing the
	// client. A channel rather than a mutex so a waiter can give up when its
	// context expires instead of queueing uncancellably behind slow round
	// trips (the inline write path's timeout must stay honest).
	sem      chan struct{}
	lastCall time.Time // guarded by sem
}

// nominatimUserAgent builds the identifying User-Agent required by the OSM
// usage policy (stock library User-Agents are rejected), embedding the
// contact channel from NOMINATIM_CONTACT when set.
func nominatimUserAgent() string {
	return fmt.Sprintf("PsychicHomily/1.0 (%s)", ContactChannel())
}

// ContactChannel is the operator contact embedded in identifying User-Agents:
// NOMINATIM_CONTACT when set, else the site default. Other polite third-party
// fetchers reuse it so one setting names the operator everywhere.
func ContactChannel() string {
	if contact := strings.TrimSpace(os.Getenv(EnvNominatimContact)); contact != "" {
		return contact
	}
	return nominatimDefaultContact
}

// NewNominatimClient returns a client for the given base URL (the public
// endpoint when empty). Callers inside the server should prefer
// DefaultNominatim so the rate limit is enforced process-wide.
func NewNominatimClient(baseURL string) *NominatimClient {
	if baseURL == "" {
		baseURL = nominatimDefaultBaseURL
	}
	return &NominatimClient{
		httpClient:  &http.Client{Timeout: 10 * time.Second},
		baseURL:     strings.TrimRight(baseURL, "/"),
		userAgent:   nominatimUserAgent(),
		minInterval: nominatimMinInterval,
		sem:         make(chan struct{}, 1),
	}
}

var (
	nominatimOnce    sync.Once
	nominatimDefault *NominatimClient
)

// DefaultNominatim returns the process-wide shared client, honoring
// NOMINATIM_BASE_URL on first use. All in-process callers MUST share this
// instance: the usage policy's 1 req/s budget is per application, and the
// limiter lives on the client.
func DefaultNominatim() *NominatimClient {
	nominatimOnce.Do(func() {
		nominatimDefault = NewNominatimClient(os.Getenv(EnvNominatimBaseURL))
	})
	return nominatimDefault
}

// GeocodeAddress resolves the query via Nominatim's structured search.
// Rate-limited, and retried (with growing backoff) on 429/5xx/transport
// errors. An empty Street is a no-op miss — there is nothing street-level to
// resolve.
func (c *NominatimClient) GeocodeAddress(ctx context.Context, q AddressQuery) (AddressResult, bool, error) {
	street := strings.TrimSpace(q.Street)
	if street == "" {
		return AddressResult{}, false, nil
	}

	params := structuredParams(q)
	params.Set("format", "jsonv2")
	params.Set("limit", "1")
	params.Set("addressdetails", "0")
	endpoint := c.baseURL + "/search?" + params.Encode()

	var res AddressResult
	var ok bool
	err := c.withRetries(ctx, func() (searchOutcome, error) {
		r, hit, outcome, err := c.doSearch(ctx, endpoint)
		res, ok = r, hit
		return outcome, err
	})
	if err != nil {
		return AddressResult{}, false, err
	}
	return res, ok, nil
}

// structuredParams holds q's non-empty street, city, state, postcode and
// country as Nominatim's structured-search fields.
func structuredParams(q AddressQuery) url.Values {
	params := url.Values{}
	for name, val := range map[string]string{
		"street":     q.Street,
		"city":       q.City,
		"state":      q.State,
		"postalcode": q.Zipcode,
		"country":    q.Country,
	} {
		if v := strings.TrimSpace(val); v != "" {
			params.Set(name, v)
		}
	}
	return params
}

// withRetries runs attempt up to nominatimMaxAttempts times, retrying only the
// failures attempt marks retryable (429/5xx/transport), with growing backoff on
// top of the per-request spacing: 2s, then 4s, or the server's own Retry-After
// on a 429, whichever is longer (re-hitting inside the penalty window extends
// the throttle). It returns nil as soon as an attempt succeeds, ctx.Err() if
// the context ends during a backoff, and the last attempt's error otherwise.
func (c *NominatimClient) withRetries(ctx context.Context, attempt func() (searchOutcome, error)) error {
	var lastErr error
	var retryAfter time.Duration
	for n := 1; n <= nominatimMaxAttempts; n++ {
		if n > 1 {
			backoff := time.Duration(n-1) * 2 * time.Second
			if retryAfter > backoff {
				backoff = retryAfter
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
		}
		outcome, err := attempt()
		if err == nil {
			return nil
		}
		lastErr = err
		if !outcome.retryable {
			break
		}
		retryAfter = outcome.retryAfter
	}
	return lastErr
}

// sanitizeTransportErr strips the request URL from an error before it leaves
// the client: net/http wraps request/transport failures in *url.Error, whose
// Error() string embeds the FULL request URL — and the Nominatim query string
// carries the venue's street address, which must never reach logs or wrapped
// errors (callers log these errors, and an unverified submission may be a
// private home address; see the deliberate address-free failure log in
// applyStreetGeocoding). Only the operation and the underlying cause survive.
// The cause stays wrapped so errors.Is/As (context.DeadlineExceeded, net
// errors, ...) keep working; it names at most the Nominatim host, never the
// query.
func sanitizeTransportErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		// Recurse: a redirect/proxy chain can nest another *url.Error inside
		// the cause, which would re-embed a URL through the unwrapped error.
		return fmt.Errorf("%s: %w", ue.Op, sanitizeTransportErr(ue.Err))
	}
	return err
}

// searchOutcome carries retry metadata for a failed doSearch attempt.
type searchOutcome struct {
	retryable  bool
	retryAfter time.Duration // server-requested wait (429 Retry-After), 0 if none
}

// nominatimMaxRetryAfter caps how long a server-requested Retry-After is
// honored; anything longer is bounded by the caller's context anyway.
const nominatimMaxRetryAfter = 30 * time.Second

// parseRetryAfter reads a Retry-After header in delay-seconds form (the form
// Nominatim uses); HTTP-date or garbage yields 0.
func parseRetryAfter(h string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || secs <= 0 {
		return 0
	}
	d := time.Duration(secs) * time.Second
	if d > nominatimMaxRetryAfter {
		d = nominatimMaxRetryAfter
	}
	return d
}

// nominatimResult is the subset of a jsonv2 search row the precision mapping
// needs. lat/lon are strings in the Nominatim wire format.
type nominatimResult struct {
	Lat         string `json:"lat"`
	Lon         string `json:"lon"`
	OSMType     string `json:"osm_type"`
	Category    string `json:"category"` // jsonv2 name for v1's "class"
	Type        string `json:"type"`
	AddressType string `json:"addresstype"`
	PlaceRank   int    `json:"place_rank"` // Nominatim rank: <=25 settlement or coarser, 26-27 street, 28-30 house/POI
}

// doSearch performs one rate-limited structured-search request and parses its
// first row into an AddressResult. outcome reports whether a failure is worth
// another attempt (see doGet); a parse failure is not.
func (c *NominatimClient) doSearch(ctx context.Context, endpoint string) (res AddressResult, ok bool, outcome searchOutcome, err error) {
	body, outcome, err := c.doGet(ctx, endpoint)
	if err != nil {
		return AddressResult{}, false, outcome, err
	}
	var rows []nominatimResult
	if err := json.Unmarshal(body, &rows); err != nil {
		return AddressResult{}, false, searchOutcome{}, fmt.Errorf("nominatim: parse body: %w", err)
	}
	if len(rows) == 0 {
		return AddressResult{}, false, searchOutcome{}, nil // clean miss
	}

	r := rows[0]
	lat, lng, err := parseCoordinates(r.Lat, r.Lon)
	if err != nil {
		return AddressResult{}, false, searchOutcome{}, err
	}
	return AddressResult{Latitude: lat, Longitude: lng, Precision: precisionForResult(r)}, true, searchOutcome{}, nil
}

// parseCoordinates reads Nominatim's string-typed lat/lon and bound-checks
// them at the trust boundary: an out-of-range value would also violate the
// numeric(9,6) columns.
func parseCoordinates(rawLat, rawLon string) (lat, lng float64, err error) {
	lat, latErr := strconv.ParseFloat(rawLat, 64)
	lng, lngErr := strconv.ParseFloat(rawLon, 64)
	if latErr != nil || lngErr != nil {
		return 0, 0, fmt.Errorf("nominatim: unparseable coordinates %q,%q", rawLat, rawLon)
	}
	if lat < -90 || lat > 90 || lng < -180 || lng > 180 {
		return 0, 0, fmt.Errorf("nominatim: coordinates out of range %f,%f", lat, lng)
	}
	return lat, lng, nil
}

// doGet performs one rate-limited request and returns the 200 body. The
// semaphore is held across the pre-request wait AND the round trip so
// concurrent callers cannot exceed the request budget; acquisition itself is
// context-aware so a caller whose deadline expires while queued gives up
// instead of piling on. outcome reports whether the failure class is worth
// another attempt (429/5xx/transport) and any server-requested Retry-After.
func (c *NominatimClient) doGet(ctx context.Context, endpoint string) (body []byte, outcome searchOutcome, err error) {
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, searchOutcome{}, ctx.Err()
	}
	defer func() { <-c.sem }()

	if wait := c.minInterval - time.Since(c.lastCall); wait > 0 {
		select {
		case <-ctx.Done():
			return nil, searchOutcome{}, ctx.Err()
		case <-time.After(wait):
		}
	}
	c.lastCall = time.Now()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		// A parse failure is a *url.Error embedding the raw URL, so sanitize.
		return nil, searchOutcome{}, fmt.Errorf("nominatim: build request: %w", sanitizeTransportErr(err))
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, searchOutcome{}, ctx.Err()
		}
		return nil, searchOutcome{retryable: true}, fmt.Errorf("nominatim: request: %w", sanitizeTransportErr(err))
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusOK:
		// fall through to read
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return nil,
			searchOutcome{retryable: true, retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))},
			fmt.Errorf("nominatim: status %d", resp.StatusCode)
	default:
		return nil, searchOutcome{}, fmt.Errorf("nominatim: status %d", resp.StatusCode)
	}

	body, err = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, searchOutcome{retryable: true}, fmt.Errorf("nominatim: read body: %w", err)
	}
	return body, searchOutcome{}, nil
}

// nominatimCityLevelTypes are addresstype values that locate no better than a
// locality — the offline city-centroid columns already give that precision, so
// such a hit is labeled PrecisionCity.
var nominatimCityLevelTypes = map[string]bool{
	"city": true, "town": true, "village": true, "hamlet": true,
	"municipality": true, "suburb": true, "neighbourhood": true,
	"quarter": true, "borough": true, "city_district": true, "district": true,
	"county": true, "state": true, "state_district": true, "region": true,
	"province": true, "postcode": true, "country": true,
}

// precisionForResult maps a Nominatim hit to the stored precision label:
//   - a locality-level addresstype, or ANY result whose place_rank says
//     settlement-or-coarser (<=25) → city; the rank guard fails CLOSED for
//     coarse addresstypes the map doesn't enumerate (locality, farm,
//     administrative, ...) — a locality centroid must never be labeled a
//     street-level hit;
//   - a road-level match, or Nominatim's house-number interpolation (category
//     "place", type "house" on a synthetic WAY — a real address point is a
//     node) → interpolated;
//   - anything else is a concrete feature at the address (building, address
//     node, POI) → rooftop.
func precisionForResult(r nominatimResult) string {
	switch {
	case nominatimCityLevelTypes[r.AddressType]:
		return PrecisionCity
	case r.AddressType == "road" || r.Category == "highway":
		return PrecisionInterpolated
	case r.Category == "place" && r.Type == "house" && r.OSMType != "node":
		return PrecisionInterpolated
	case r.PlaceRank > 0 && r.PlaceRank <= 25:
		return PrecisionCity
	case r.PlaceRank > 0 && r.PlaceRank <= 27:
		return PrecisionInterpolated
	default:
		return PrecisionRooftop
	}
}
