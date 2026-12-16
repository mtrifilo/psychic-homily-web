package geo

import (
	"math"
	"strings"
	"unicode"
)

// acceptAddressRows picks the row that is the queried address, or reports a
// miss. Every street lookup goes through it, whatever form of the street was
// sent. A miss is always preferred to a doubtful row: a wrong point served on a
// map is worse than none.
//
// The guards carry the weight, in this order:
//
//	(a) the row is in the venue's city: one of its locality components (city,
//	    town, borough, suburb, ...) names it. The county and state never count,
//	    so "San Diego" is not found in "San Diego County".
//	(b) when the street starts with a house number, the row carries that
//	    number on the same street (streetNameAgrees).
//	(c) when the venue has a postcode (its zipcode, else the one in its stored
//	    line) and the row has one, they agree.
//	(d) the rows that pass collapse to one place: two passing rows more than
//	    ambiguousRowDistance apart are two candidate places, and neither is
//	    taken.
//
// The state and country must also agree when the venue's fields name them.
// The street parsing (normalisation, directions, street types) decides what is
// sent and how (b) compares street names; it is not what keeps a wrong place
// out, (a) to (d) are. A new failure is answered with a guard here before it
// is answered with a parsing rule.
//
// A row that does not carry a component a guard needs fails that guard. A row
// that passes but whose coordinates do not parse is an error, not a miss, so
// the caller retries it rather than memoizing it.
func acceptAddressRows(rows []placeRow, q AddressQuery) (AddressResult, bool, error) {
	street := NormalizeStreetForLookup(q.Street, q.City)
	number := StreetHouseNumber(street)
	country := ResolveCountryISO(q.State, q.Country)
	postcode := venuePostcode(q)

	passes := func(r placeRow) bool {
		switch {
		case !PlaceInCity(r.localities(), "", q.City): // (a)
			return false
		case number != "" && !hasHouseNumber(r.Address["house_number"], number): // (b)
			return false
		case number != "" && !streetNameAgrees(street, r.Address["road"]): // (b)
			return false
		case !postcodesAgree(postcode, r.Address["postcode"]): // (c)
			return false
		case country == "":
			return true
		default:
			return rowInState(r, q.State, country) && strings.EqualFold(r.Address["country_code"], country)
		}
	}

	var hit AddressResult
	found := false
	for _, r := range rows {
		if !passes(r) {
			continue
		}
		lat, lng, err := parseCoordinates(r.Lat, r.Lon)
		if err != nil {
			return AddressResult{}, false, err
		}
		if !found {
			hit, found = AddressResult{Latitude: lat, Longitude: lng, Precision: precisionForResult(r.nominatimResult)}, true
			continue
		}
		if distanceMeters(hit.Latitude, hit.Longitude, lat, lng) > ambiguousRowDistance { // (d)
			return AddressResult{}, false, nil
		}
	}
	return hit, found, nil
}

// ambiguousRowDistance is how far apart two passing rows may stand and still
// be one address: a venue's building, its entrance node and an interpolated
// point on its block. Two addresses that share a number on different streets,
// or across a city ("1234 W 7th St" downtown and in San Pedro, both Los
// Angeles), stand blocks or kilometres apart.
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

// venuePostcode is the venue's five-digit postcode: its zipcode, else the
// LinePostcode the caller found in the stored line, else the one in q.Street's
// own tail; "" when none is known.
func venuePostcode(q AddressQuery) string {
	for _, p := range []string{q.Zipcode, q.LinePostcode, StreetLinePostcode(q.Street, q.City)} {
		if p = strings.TrimSpace(p); len(p) >= 5 {
			return p[:5]
		}
	}
	return ""
}

// postcodesAgree reports whether the row's postcode is the venue's, when both
// are known; a side that is not known does not refuse the row.
func postcodesAgree(venue, row string) bool {
	row = strings.TrimSpace(row)
	if venue == "" || len(row) < 5 {
		return true
	}
	return venue == row[:5]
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
// street (guard (b) of acceptAddressRows). Both are reduced to streetParts,
// so "N. Clark St" meets "North Clark Street". It holds when the name words
// are the same set, the street types are the same when both carry one, and the
// road states no direction the line does not ("717 S Central Ave" is not North
// Central Avenue). A line with no name words cannot be checked and fails.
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
// direction ("241 South 500 East"), optionally followed by a street type
// ("241 S 500 E St").
func isGridLine(street string) bool {
	words := strings.Fields(street)
	if len(words) == 5 && streetTypeNames[strings.ToLower(strings.Trim(words[4], ".,;"))] != "" {
		words = words[:4]
	}
	return len(words) == 4 && startsWithDigit(words[0]) && isDirection(words[1]) &&
		startsWithDigit(words[2]) && isDirection(words[3])
}

// streetNameWords returns the words of a number-first line that name its
// street: everything after the house number, except in a grid address, where
// the street is the grid number and what follows ("500 East" of "241 South
// 500 East") and the first direction only places the house on it.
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

// splitStreet reduces street words to streetParts. A direction counts as one
// only as the first word, or as the last word before or after the type ("N
// Clark St", "6th Street South", "500 E St"); a direction word anywhere else
// is part of the name ("W South Temple" names South Temple, not Temple). Only
// the last word other than that trailing direction is read as the type, so a
// type word earlier in the name stays a name word, spelled out ("Court St",
// "Ave A"); an "St" there is Saint, as OSM spells it ("St Marks Pl").
func splitStreet(words []string) streetParts {
	p := streetParts{names: map[string]bool{}, dirs: map[string]bool{}}
	var rest []string
	for _, w := range words {
		if w = strings.ToLower(strings.Trim(w, ".,;")); w != "" {
			rest = append(rest, w)
		}
	}
	takeDir := func(i int) bool {
		if i < 0 || i >= len(rest) || directionNames[rest[i]] == "" {
			return false
		}
		p.dirs[directionNames[rest[i]]] = true
		rest = append(rest[:i], rest[i+1:]...)
		return true
	}
	takeDir(0)
	trailing := takeDir(len(rest) - 1)
	if n := len(rest); n > 0 && streetTypeNames[rest[n-1]] != "" {
		p.kind = streetTypeNames[rest[n-1]]
		rest = rest[:n-1]
	}
	if !trailing {
		takeDir(len(rest) - 1)
	}
	for _, w := range rest {
		switch {
		case w == "st":
			w = "saint"
		case streetTypeNames[w] != "":
			w = streetTypeNames[w]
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
