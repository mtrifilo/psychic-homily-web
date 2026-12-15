package geo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// PlaceQuery is a free-form Nominatim search for a NAMED place (a venue), as
// opposed to AddressQuery, which resolves a known street address. The text sent
// is "<name>, <city>, <state>"; CountryCode (ISO 3166-1 alpha-2) restricts the
// search to one country when set.
type PlaceQuery struct {
	Name        string
	City        string
	State       string
	CountryCode string
}

// Text is the free-form q parameter: the non-empty parts of name, city, and
// state, comma-joined.
func (q PlaceQuery) Text() string {
	return joinNonEmpty(q.Name, q.City, q.State)
}

// Key is the canonical "what was searched" string, used to memoize a miss so
// an unchanged venue is not searched again: the query text plus the country
// restriction.
func (q PlaceQuery) Key() string {
	text := q.Text()
	if cc := strings.ToUpper(strings.TrimSpace(q.CountryCode)); cc != "" {
		return text + " [" + cc + "]"
	}
	return text
}

// PlaceCandidate is one search row with the address components the caller
// needs to decide whether the row is the venue it searched for.
type PlaceCandidate struct {
	Category    string // OSM key: amenity, building, highway, ...
	Type        string // OSM value: bar, theatre, yes, ...
	Name        string
	DisplayName string
	Latitude    float64
	Longitude   float64
	HouseNumber string
	Road        string
	// Localities holds every locality-level component the row carries (city,
	// town, village, borough, suburb, ...), so a venue stored under a borough
	// name ("Brooklyn") still matches a row whose city is "New York".
	Localities  []string
	StateCode   string // ISO 3166-2 subdivision code, e.g. "US-IL"; empty when absent
	CountryCode string // lowercase ISO 3166-1 alpha-2, as Nominatim returns it
}

// PlaceSearcher finds candidate places for a free-form query. A nil error with
// no candidates is a clean miss; a non-nil error is a transport or service
// failure a later run may succeed on.
type PlaceSearcher interface {
	SearchPlaces(ctx context.Context, q PlaceQuery) ([]PlaceCandidate, error)
}

// searchRowLimit bounds the rows one detailed search returns. Callers take the
// first row that passes their acceptance rules, so a handful is enough to step
// past a same-named street, a road or an interpolation ranked above the place
// or address searched for. Raising it lets GeocodeAddressVerified accept more,
// so it needs a StreetLookupRulesVersion bump.
const searchRowLimit = 5

// placeRow is the jsonv2 row shape with addressdetails=1.
type placeRow struct {
	nominatimResult
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name"`
	Address     map[string]string `json:"address"`
}

// placeLocalityKeys are the addressdetails keys that name a locality, in the
// order Nominatim documents them from coarse to fine.
var placeLocalityKeys = []string{
	"city", "town", "village", "hamlet", "municipality",
	"borough", "city_district", "district", "suburb", "quarter", "neighbourhood",
}

// localities returns the row's locality components, coarse to fine.
func (r placeRow) localities() []string {
	var out []string
	for _, k := range placeLocalityKeys {
		if v := strings.TrimSpace(r.Address[k]); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// PlaceInCity reports whether one of a result's locality components, or a
// comma-separated component of its display name, is the same place name as
// city. Matching the display name too lets a venue stored under a borough or
// neighbourhood name match a row filed under the wider city, and the reverse;
// an empty displayName checks the localities alone.
func PlaceInCity(localities []string, displayName, city string) bool {
	parts := append(append([]string{}, localities...), strings.Split(displayName, ",")...)
	for _, part := range parts {
		if SamePlaceName(strings.TrimSpace(part), city) {
			return true
		}
	}
	return false
}

// searchRows runs one rate-limited detailed search (jsonv2, address details,
// up to searchRowLimit rows) with the given query parameters, under the
// client's shared limiter and retry policy.
func (c *NominatimClient) searchRows(ctx context.Context, params url.Values) ([]placeRow, error) {
	params.Set("format", "jsonv2")
	params.Set("limit", strconv.Itoa(searchRowLimit))
	params.Set("addressdetails", "1")
	endpoint := c.baseURL + "/search?" + params.Encode()

	var body []byte
	err := c.withRetries(ctx, func() (searchOutcome, error) {
		b, outcome, err := c.doGet(ctx, endpoint)
		body = b
		return outcome, err
	})
	if err != nil {
		return nil, err
	}
	var rows []placeRow
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("nominatim: parse body: %w", err)
	}
	return rows, nil
}

// SearchPlaces runs a rate-limited free-form search and returns up to
// searchRowLimit candidates in Nominatim's ranking order. It shares the
// client's limiter and retry policy with GeocodeAddress, so the 1 request per
// second budget holds across both kinds of lookup. Rows whose coordinates do
// not parse are dropped rather than failing the search.
func (c *NominatimClient) SearchPlaces(ctx context.Context, q PlaceQuery) ([]PlaceCandidate, error) {
	if strings.TrimSpace(q.Name) == "" {
		return nil, nil
	}

	params := url.Values{}
	params.Set("q", q.Text())
	if cc := strings.ToLower(strings.TrimSpace(q.CountryCode)); cc != "" {
		params.Set("countrycodes", cc)
	}
	rows, err := c.searchRows(ctx, params)
	if err != nil {
		return nil, err
	}
	candidates := make([]PlaceCandidate, 0, len(rows))
	for _, r := range rows {
		lat, lng, err := parseCoordinates(r.Lat, r.Lon)
		if err != nil {
			continue
		}
		cand := PlaceCandidate{
			Category:    r.Category,
			Type:        r.Type,
			Name:        r.Name,
			DisplayName: r.DisplayName,
			Latitude:    lat,
			Longitude:   lng,
			HouseNumber: strings.TrimSpace(r.Address["house_number"]),
			Road:        strings.TrimSpace(r.Address["road"]),
			StateCode:   r.Address["ISO3166-2-lvl4"],
			CountryCode: strings.ToLower(r.Address["country_code"]),
			Localities:  r.localities(),
		}
		candidates = append(candidates, cand)
	}
	return candidates, nil
}
