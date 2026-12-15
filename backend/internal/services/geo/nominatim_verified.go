package geo

import (
	"context"
	"net/url"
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

	country := ResolveCountryISO(q.State, q.Country)
	params := structuredParams(q)
	if form == LookupFreeText {
		// The postcode and country stay out of the line; the country travels
		// as countrycodes instead.
		params = url.Values{}
		params.Set("q", joinNonEmpty(q.Street, q.City, q.State))
		if country != "" {
			params.Set("countrycodes", strings.ToLower(country))
		}
	}
	rows, err := c.searchRows(ctx, params)
	if err != nil {
		return AddressResult{}, false, err
	}
	for _, r := range rows {
		if !verifyAddressRow(r, q, number, country) {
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

// verifyAddressRow reports whether a fallback row is the queried address. All
// of these must hold:
//   - one of the row's house numbers is number;
//   - a word of the queried street name, other than a direction, is a word of
//     the row's road, so a same-numbered building on another street fails;
//   - a locality component, or a component of the display name, is the
//     queried city;
//   - for a US state, the row's ISO subdivision is that state;
//   - when the query's country resolves (country, ISO alpha-2), the row is in
//     that country.
//
// A component the row does not carry fails its check: a row that cannot show
// it is in the right place is not taken.
func verifyAddressRow(r placeRow, q AddressQuery, number, country string) bool {
	if !hasHouseNumber(r.Address["house_number"], number) {
		return false
	}
	if !streetNameAgrees(q.Street, r.Address["road"]) {
		return false
	}
	if !PlaceInCity(r.localities(), r.DisplayName, q.City) {
		return false
	}
	if IsUSStateCode(q.State) &&
		!strings.EqualFold(r.Address["ISO3166-2-lvl4"], "US-"+strings.TrimSpace(q.State)) {
		return false
	}
	if country != "" && !strings.EqualFold(r.Address["country_code"], country) {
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
