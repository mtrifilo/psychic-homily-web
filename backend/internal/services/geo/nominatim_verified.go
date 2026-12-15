package geo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// LookupForm is how a verified fallback lookup phrases an AddressQuery.
type LookupForm int

const (
	// LookupStructured sends the street, city, state, postcode and country as
	// Nominatim's structured fields, as GeocodeAddress does.
	LookupStructured LookupForm = iota
	// LookupFreeText sends "street, city, state" as one free-form q line,
	// restricted to the query's country when that resolves. It reaches
	// addresses whose stored street does not split the way OSM names the road
	// ("226 Broadway N" on OSM's "Broadway").
	LookupFreeText
)

// verifiedLookupLimit bounds the rows one verified lookup reads. The first row
// that passes verifyAddressRow is taken, so a handful is enough to step past a
// road or an interpolation ranked above the address itself.
const verifiedLookupLimit = 5

// GeocodeAddressVerified is the fallback for an address GeocodeAddress missed.
// It accepts a row only when verifyAddressRow passes: the row carries the
// street's house number and a word of its street name, and lies in the query's
// city, its US state and its country. No passing row is a clean miss, never a
// nearer guess: a looser query trades misses for wrong hits, and this check is
// what holds that risk. A street without a leading house number cannot be
// verified, so it is a miss without a request.
func (c *NominatimClient) GeocodeAddressVerified(ctx context.Context, q AddressQuery, form LookupForm) (AddressResult, bool, error) {
	number := StreetHouseNumber(q.Street)
	if number == "" {
		return AddressResult{}, false, nil
	}

	params := url.Values{}
	if form == LookupFreeText {
		params.Set("q", freeTextLine(q))
		if cc := ResolveCountryISO(q.State, q.Country); cc != "" {
			params.Set("countrycodes", strings.ToLower(cc))
		}
	} else {
		params = structuredParams(q)
	}
	params.Set("format", "jsonv2")
	params.Set("limit", strconv.Itoa(verifiedLookupLimit))
	params.Set("addressdetails", "1")
	endpoint := c.baseURL + "/search?" + params.Encode()

	var body []byte
	err := c.withRetries(ctx, func() (searchOutcome, error) {
		b, outcome, err := c.doGet(ctx, endpoint)
		body = b
		return outcome, err
	})
	if err != nil {
		return AddressResult{}, false, err
	}

	var rows []placeRow
	if err := json.Unmarshal(body, &rows); err != nil {
		return AddressResult{}, false, fmt.Errorf("nominatim: parse body: %w", err)
	}
	for _, r := range rows {
		if !verifyAddressRow(r, q, number) {
			continue
		}
		lat, lng, err := parseCoordinates(r.Lat, r.Lon)
		if err != nil {
			continue
		}
		return AddressResult{Latitude: lat, Longitude: lng, Precision: precisionForResult(r.nominatimResult)}, true, nil
	}
	return AddressResult{}, false, nil
}

// freeTextLine is the free-form q line: the non-empty street, city and state,
// comma-joined. The postcode and country are left out of the line; the country
// travels as countrycodes instead.
func freeTextLine(q AddressQuery) string {
	parts := make([]string, 0, 3)
	for _, p := range []string{q.Street, q.City, q.State} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

// verifyAddressRow reports whether a fallback row is the queried address. All
// of these must hold:
//   - one of the row's house numbers is number;
//   - a word of the queried street name, other than a direction, is a word of
//     the row's road, so a same-numbered building on another street fails;
//   - a locality component, or a component of the display name, is the
//     queried city;
//   - for a US state, the row's ISO subdivision is that state;
//   - when the query's country resolves, the row is in that country.
//
// A component the row does not carry fails its check: a row that cannot show
// it is in the right place is not taken.
func verifyAddressRow(r placeRow, q AddressQuery, number string) bool {
	if !hasHouseNumber(r.Address["house_number"], number) {
		return false
	}
	if !streetNameAgrees(q.Street, r.Address["road"]) {
		return false
	}
	if !rowInCity(r, q.City) {
		return false
	}
	if IsUSStateCode(q.State) &&
		!strings.EqualFold(r.Address["ISO3166-2-lvl4"], "US-"+strings.TrimSpace(q.State)) {
		return false
	}
	if cc := ResolveCountryISO(q.State, q.Country); cc != "" && !strings.EqualFold(r.Address["country_code"], cc) {
		return false
	}
	return true
}

// hasHouseNumber reports whether number is one of the row's house numbers. OSM
// lists a building spanning several numbers as "1604;1606".
func hasHouseNumber(rowNumbers, number string) bool {
	for _, n := range strings.FieldsFunc(rowNumbers, func(r rune) bool { return r == ';' || r == ',' }) {
		if strings.EqualFold(strings.TrimSpace(n), number) {
			return true
		}
	}
	return false
}

// streetDirectionWords are skipped when comparing street names: OSM spells
// them out ("North Clark Street") where stored lines abbreviate them, and on
// their own they identify no street.
var streetDirectionWords = map[string]bool{
	"n": true, "s": true, "e": true, "w": true,
	"ne": true, "nw": true, "se": true, "sw": true,
	"north": true, "south": true, "east": true, "west": true,
	"northeast": true, "northwest": true, "southeast": true, "southwest": true,
}

// streetNameAgrees reports whether a word of street, after its house number
// and other than a direction, is also a word of road.
func streetNameAgrees(street, road string) bool {
	roadWords := map[string]bool{}
	for _, w := range strings.Fields(road) {
		roadWords[streetWord(w)] = true
	}
	words := strings.Fields(street)
	for _, w := range words[min(1, len(words)):] {
		w = streetWord(w)
		if w != "" && !streetDirectionWords[w] && roadWords[w] {
			return true
		}
	}
	return false
}

func streetWord(w string) string {
	return strings.ToLower(strings.Trim(w, ".,;"))
}

// rowInCity reports whether a locality component of the row, or a
// comma-separated component of its display name, is the same place name as
// city.
func rowInCity(r placeRow, city string) bool {
	if strings.TrimSpace(city) == "" {
		return false
	}
	for _, k := range placeLocalityKeys {
		if SamePlaceName(strings.TrimSpace(r.Address[k]), city) {
			return true
		}
	}
	for _, part := range strings.Split(r.DisplayName, ",") {
		if SamePlaceName(strings.TrimSpace(part), city) {
			return true
		}
	}
	return false
}
