package geo

import (
	"context"
	"net/url"
	"strings"
	"unicode"
)

// LookupForm is how a verified fallback lookup phrases an AddressQuery.
type LookupForm int

const (
	// LookupStructured sends the street, city, state, postcode and country as
	// Nominatim's structured fields, as GeocodeAddress does.
	LookupStructured LookupForm = iota
	// LookupFreeText sends "street, city, state" as one free-form q line,
	// restricted to the query's country. It reaches addresses whose stored
	// street does not split the way OSM names the road ("226 Broadway N" on
	// OSM's "Broadway").
	LookupFreeText
)

// GeocodeAddressVerified is the fallback for an address GeocodeAddress missed.
// It accepts a row only when verifyAddressRow passes. No passing row is a
// clean miss, never a nearer guess: a looser query trades misses for wrong
// hits, and that check is what holds the risk. A query that cannot be verified
// (no leading house number, or no country the venue's fields resolve to) is a
// miss without a request.
//
// Anything here that lets more rows through (the parameters sent, the rows
// read, verifyAddressRow) must come with a StreetLookupRulesVersion bump, or
// venues already memoized as misses never get it.
func (c *NominatimClient) GeocodeAddressVerified(ctx context.Context, q AddressQuery, form LookupForm) (AddressResult, bool, error) {
	number := StreetHouseNumber(q.Street)
	country := ResolveCountryISO(q.State, q.Country)
	if number == "" || country == "" {
		return AddressResult{}, false, nil
	}

	params := structuredParams(q)
	if form == LookupFreeText {
		// The postcode and country stay out of the line; the country travels
		// as countrycodes instead.
		params = url.Values{}
		params.Set("q", joinNonEmpty(q.Street, q.City, q.State))
		params.Set("countrycodes", strings.ToLower(country))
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

// verifyAddressRow reports whether a fallback row is the queried address.
// country is the query's ISO 3166-1 alpha-2 code. All of these must hold:
//   - one of the row's house numbers is number;
//   - the row's road is the queried street (streetNameAgrees);
//   - one of the row's locality components is the queried city; the display
//     name is not consulted, since it also carries the county and state, and
//     a city named like its state ("New York") would match anywhere in it;
//   - the row is in the queried state (rowInState);
//   - the row is in country.
//
// A component the row does not carry fails its check: a row that cannot show
// it is in the right place is not taken.
func verifyAddressRow(r placeRow, q AddressQuery, number, country string) bool {
	return hasHouseNumber(r.Address["house_number"], number) &&
		streetNameAgrees(q.Street, r.Address["road"]) &&
		PlaceInCity(r.localities(), "", q.City) &&
		rowInState(r, q.State, country) &&
		strings.EqualFold(r.Address["country_code"], country)
}

// rowInState reports whether the row is in the queried state. A state stored
// as a code ("UT", "ON") must be the row's ISO 3166-2 subdivision under
// country ("US-UT", "CA-ON"); a state stored as a name must name the row's
// state. A venue with no state is checked by city and country alone.
func rowInState(r placeRow, state, country string) bool {
	state = strings.TrimSpace(state)
	switch {
	case state == "":
		return true
	case len(state) <= 3:
		return strings.EqualFold(r.Address["ISO3166-2-lvl4"], country+"-"+state)
	default:
		return SamePlaceName(r.Address["state"], state)
	}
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

// streetTypeNames are the street-type words, abbreviated or spelled out. They
// say what kind of street it is, not which, so the name comparison leaves them
// out: "Arch Street" and "Spring Garden Street" share only "Street".
var streetTypeNames = map[string]bool{
	"st": true, "street": true, "ave": true, "av": true, "avenue": true,
	"rd": true, "road": true, "dr": true, "drive": true, "blvd": true, "boulevard": true,
	"pl": true, "place": true, "ct": true, "court": true, "ln": true, "lane": true,
	"way": true, "ter": true, "terrace": true, "pkwy": true, "parkway": true,
	"hwy": true, "highway": true, "cir": true, "circle": true, "sq": true, "square": true,
	"trl": true, "trail": true, "plz": true, "plaza": true, "aly": true, "alley": true,
}

// streetNameAgrees reports whether road is the street of the number-first line
// street. Both are reduced to their name words (neither a direction nor a
// street type) and their directions, through directionNames, so "N. Clark St"
// meets "North Clark Street". It holds when:
//   - the name words are the same set, so a same-numbered building on another
//     street fails; and
//   - every direction of the road is a direction of the street, so "717 S
//     Central Ave" does not take North Central Avenue, while "226 Broadway N"
//     still takes OSM's plain "Broadway".
//
// A line with no name words cannot be checked and fails.
func streetNameAgrees(street, road string) bool {
	streetNames, streetDirs := streetNameParts(streetNameWords(street))
	roadNames, roadDirs := streetNameParts(strings.Fields(road))
	if len(streetNames) == 0 || len(streetNames) != len(roadNames) {
		return false
	}
	for w := range streetNames {
		if !roadNames[w] {
			return false
		}
	}
	for d := range roadDirs {
		if !streetDirs[d] {
			return false
		}
	}
	return true
}

// streetNameWords returns the words of a number-first line that name its
// street: everything after the house number, except in a grid address, where
// the street is the last two words ("500 East" of "241 South 500 East") and
// the first direction places the house on it.
func streetNameWords(street string) []string {
	words := strings.Fields(street)
	if len(words) == 4 && startsWithDigit(words[0]) && isDirection(words[1]) &&
		startsWithDigit(words[2]) && isDirection(words[3]) {
		return words[2:]
	}
	if len(words) < 2 {
		return nil
	}
	return words[1:]
}

// streetNameParts splits street words into name words and directions, both
// lowercased and with directions spelled out; street types are dropped.
func streetNameParts(words []string) (names, dirs map[string]bool) {
	names, dirs = map[string]bool{}, map[string]bool{}
	for _, w := range words {
		w = strings.ToLower(strings.Trim(w, ".,;"))
		switch {
		case w == "" || streetTypeNames[w]:
		case directionNames[w] != "":
			dirs[directionNames[w]] = true
		default:
			names[w] = true
		}
	}
	return names, dirs
}

func isDirection(w string) bool {
	return directionNames[strings.ToLower(strings.Trim(w, ".,;"))] != ""
}

func startsWithDigit(w string) bool {
	return w != "" && unicode.IsDigit(rune(w[0]))
}
