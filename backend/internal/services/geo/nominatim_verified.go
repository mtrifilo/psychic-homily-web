package geo

import (
	"context"
	"math"
	"strings"
	"unicode"
)

// GeocodeAddressVerified is the structured search with every row checked: it
// reads up to searchRowLimit rows and accepts one only when verifyAddressRow
// passes. No passing row is a clean miss, never a nearer guess: a wrong point
// served on a map is worse than none. A query that cannot be verified
// (CanVerifyAddress) is a miss without a request.
//
// Anything here that lets more rows through (the parameters sent, the rows
// read, verifyAddressRow) must come with a StreetLookupRulesVersion bump, or
// venues already memoized as misses never get it.
func (c *NominatimClient) GeocodeAddressVerified(ctx context.Context, q AddressQuery) (AddressResult, bool, error) {
	if !CanVerifyAddress(q) {
		return AddressResult{}, false, nil
	}
	country := ResolveCountryISO(q.State, q.Country)
	// The row is checked against the street as OSM would name it, whichever
	// form was sent: a stored line's tail, unit and spelled-out ordinal are not
	// part of the street ("868 Fourth Avenue" is checked as "868 4th Avenue").
	street := NormalizeStreetForLookup(q.Street, q.City)
	number := StreetHouseNumber(street)
	if q.LinePostcode == "" {
		q.LinePostcode = StreetLinePostcode(q.Street, q.City)
	}

	rows, err := c.searchRows(ctx, structuredParams(q))
	if err != nil {
		return AddressResult{}, false, err
	}
	check := q
	check.Street = street
	var hit AddressResult
	found := false
	for _, r := range rows {
		if !verifyAddressRow(r, check, number, country) {
			continue
		}
		lat, lng, err := parseCoordinates(r.Lat, r.Lon)
		if err != nil {
			continue
		}
		if !found {
			hit, found = AddressResult{Latitude: lat, Longitude: lng, Precision: precisionForResult(r.nominatimResult)}, true
			continue
		}
		// Two rows that both pass yet stand apart are two places the stored
		// line could mean ("Broadway" and "Broadway E" in one city); which one
		// is the venue cannot be told, so neither is taken.
		if distanceMeters(hit.Latitude, hit.Longitude, lat, lng) > ambiguousRowDistance {
			return AddressResult{}, false, nil
		}
	}
	return hit, found, nil
}

// ambiguousRowDistance is how far apart two passing rows may stand and still
// be one address: a venue's building, its entrance node and an interpolated
// point on its block. Two addresses that share a number on different streets,
// or on both sides of a grid baseline, stand blocks apart.
const ambiguousRowDistance = 300.0

// distanceMeters is the equirectangular distance between two points, accurate
// to well under a percent at the few-hundred-metre scale it is used at.
func distanceMeters(lat1, lng1, lat2, lng2 float64) float64 {
	const earthRadius = 6371000.0
	toRad := math.Pi / 180
	x := (lng2 - lng1) * toRad * math.Cos((lat1+lat2)/2*toRad)
	y := (lat2 - lat1) * toRad
	return earthRadius * math.Hypot(x, y)
}

// verifyAddressRow reports whether a fallback row is the queried address.
// country is the query's ISO 3166-1 alpha-2 code. All of these must hold:
//   - one of the row's house numbers is number;
//   - the row's road is the queried street (streetNameAgrees);
//   - one of the row's locality components is the queried city; the display
//     name is not consulted, since it also carries the county and state, and
//     a city named like its state ("New York") would match anywhere in it;
//   - the row is in the queried state (rowInState);
//   - the row is in country;
//   - when the stored line names a direction the row's road does not carry,
//     the row's postcode is the venue's (Zipcode, else LinePostcode).
//
// The last rule is what places a house on the right side of its street. OSM
// often files a house under the road alone: "226 Broadway N" under
// "Broadway", a grid house "241 South 500 East" under "500 East", "123 W South
// Temple" under "West Temple". The direction the row lacks is the one that
// told this house from its mirror across the baseline, so the row cannot show
// which side it is on; the postcode can. With no postcode the row is not
// taken.
//
// A component the row does not carry fails its check: a row that cannot show
// it is in the right place is not taken.
func verifyAddressRow(r placeRow, q AddressQuery, number, country string) bool {
	road := r.Address["road"]
	return hasHouseNumber(r.Address["house_number"], number) &&
		streetNameAgrees(q.Street, road) &&
		PlaceInCity(r.localities(), "", q.City) &&
		rowInState(r, q.State, country) &&
		strings.EqualFold(r.Address["country_code"], country) &&
		(!sideUnpinned(q.Street, road) || postcodeAgrees(r, q))
}

// sideUnpinned reports whether the number-first line street names a
// direction, anywhere after its house number, that road does not carry.
func sideUnpinned(street, road string) bool {
	words := strings.Fields(street)
	if len(words) < 2 {
		return false
	}
	lineDirs := splitStreet(words[1:]).dirs
	roadDirs := splitStreet(strings.Fields(road)).dirs
	for d := range lineDirs {
		if !roadDirs[d] {
			return true
		}
	}
	return false
}

// postcodeAgrees reports whether the row's five-digit postcode is the venue's.
func postcodeAgrees(r placeRow, q AddressQuery) bool {
	want := strings.TrimSpace(q.Zipcode)
	if want == "" {
		want = q.LinePostcode
	}
	got := strings.TrimSpace(r.Address["postcode"])
	return len(want) >= 5 && len(got) >= 5 && want[:5] == got[:5]
}

// rowInState reports whether the row is in the queried state. A state stored
// as a code ("UT", "ON") must be the row's ISO 3166-2 subdivision under
// country ("US-UT", "CA-ON"); a state stored as a name must name the row's
// state. A venue with no state, or whose state field holds its country code
// (as some international venues do), is checked by city and country alone.
func rowInState(r placeRow, state, country string) bool {
	state = strings.TrimSpace(state)
	switch {
	case state == "" || strings.EqualFold(state, country):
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

// streetTypeNames maps a street-type word, abbreviated or spelled out, to its
// spelled-out form. A type says what kind of street it is, not which, so it is
// compared apart from the name words ("Arch Street" and "Spring Garden Street"
// share only "Street"), yet it still tells "7th St" from "7th Ave".
var streetTypeNames = map[string]string{
	"st": "street", "street": "street", "ave": "avenue", "av": "avenue", "avenue": "avenue",
	"rd": "road", "road": "road", "dr": "drive", "drive": "drive",
	"blvd": "boulevard", "boulevard": "boulevard", "pl": "place", "place": "place",
	"ct": "court", "court": "court", "ln": "lane", "lane": "lane", "way": "way",
	"ter": "terrace", "terrace": "terrace", "pkwy": "parkway", "parkway": "parkway",
	"hwy": "highway", "highway": "highway", "cir": "circle", "circle": "circle",
	"sq": "square", "square": "square", "trl": "trail", "trail": "trail",
	"plz": "plaza", "plaza": "plaza", "aly": "alley", "alley": "alley",
}

// streetNameAgrees reports whether road is the street of the number-first line
// street. Both are reduced to streetParts, so "N. Clark St" meets "North
// Clark Street". It holds when:
//   - the name words are the same set, so a same-numbered building on another
//     street fails;
//   - the street types are the same when both carry one, so "7th St" does not
//     take 7th Avenue, while a line or road without a type still compares;
//   - every direction of the road is a direction of the street, so "717 S
//     Central Ave" does not take North Central Avenue. A direction of the
//     street the road lacks ("226 Broadway N" on OSM's plain "Broadway") is
//     left to the postcode (verifyAddressRow).
//
// A line with no name words cannot be checked and fails.
func streetNameAgrees(street, road string) bool {
	s := splitStreet(streetNameWords(street))
	r := splitStreet(strings.Fields(road))
	if len(s.names) == 0 || len(s.names) != len(r.names) {
		return false
	}
	for w := range s.names {
		if !r.names[w] {
			return false
		}
	}
	if s.kind != "" && r.kind != "" && s.kind != r.kind {
		return false
	}
	for d := range r.dirs {
		if !s.dirs[d] {
			return false
		}
	}
	return true
}

// isGridLine reports whether a number-first line is a grid address: a house
// number, its direction from the baseline, a grid number and that street's
// direction ("241 South 500 East").
func isGridLine(street string) bool {
	words := strings.Fields(street)
	return len(words) == 4 && startsWithDigit(words[0]) && isDirection(words[1]) &&
		startsWithDigit(words[2]) && isDirection(words[3])
}

// streetNameWords returns the words of a number-first line that name its
// street: everything after the house number, except in a grid address, where
// the street is the last two words ("500 East" of "241 South 500 East") and
// the first direction places the house on it (checked by sideUnpinned).
func streetNameWords(street string) []string {
	words := strings.Fields(street)
	if isGridLine(street) {
		return words[2:]
	}
	if len(words) < 2 {
		return nil
	}
	return words[1:]
}

// streetParts is a street reduced for comparison: its name words, its type
// (spelled out, or "" when it has none) and its directions (spelled out), all
// lowercased.
type streetParts struct {
	names map[string]bool
	kind  string
	dirs  map[string]bool
}

// splitStreet reduces street words to streetParts. Only the last word other
// than a direction is read as the type, so a type word earlier in the name
// stays a name word ("Court" of "Court St"); an "St" there is Saint, as OSM
// spells it ("St Marks Pl" is Saint Marks Place).
func splitStreet(words []string) streetParts {
	p := streetParts{names: map[string]bool{}, dirs: map[string]bool{}}
	var rest []string
	for _, w := range words {
		w = strings.ToLower(strings.Trim(w, ".,;"))
		switch {
		case w == "":
		case directionNames[w] != "":
			p.dirs[directionNames[w]] = true
		default:
			rest = append(rest, w)
		}
	}
	if n := len(rest); n > 0 && streetTypeNames[rest[n-1]] != "" {
		p.kind = streetTypeNames[rest[n-1]]
		rest = rest[:n-1]
	}
	for _, w := range rest {
		if w == "st" {
			w = "saint"
		}
		p.names[w] = true
	}
	return p
}

func isDirection(w string) bool {
	return directionNames[strings.ToLower(strings.Trim(w, ".,;"))] != ""
}

func startsWithDigit(w string) bool {
	return w != "" && unicode.IsDigit(rune(w[0]))
}
