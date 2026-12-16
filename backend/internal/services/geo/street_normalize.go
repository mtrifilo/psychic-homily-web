package geo

import (
	"regexp"
	"strings"
)

// Street-line normalisation. It does two jobs: the rewrite StreetLookupLadder
// sends after the stored form found nothing acceptable, and the street every
// row is compared against (acceptAddressRows guard (b)), whichever form was
// sent. A rule here therefore changes what is accepted on every lookup, not
// only on the rewrite; what keeps a wrong place out is the guards there, not
// these rules.
//
// Each rule answers a form observed missing against live Nominatim and
// resolving once rewritten: a "city, state zip" tail, "Unit 11", "Bldg 4",
// "Fl. 4", "241 S. 500 E" and "Eighth". Each is applied to its whole small
// class rather than the one spelling observed: the other unit designators
// ("Suite", "Ste", "Apt", "#", "Building", "Floor"), a single-letter
// designator value, and the one-word ordinals up to "Twentieth". The output
// goes to Nominatim and the comparison and nowhere else: it never reaches
// venues.address or the geocoded_address key, so a stored address is never
// altered by a lookup.
//
// To add a rule: confirm the stored form misses and the rewritten form hits,
// add both to the table tests together with a near-miss the rule must leave
// alone, and bump StreetLookupRulesVersion so venues already memoized as
// misses are retried.

// NormalizeStreetForLookup rewrites a stored street line into the form
// OpenStreetMap indexes, applying in order:
//
//   - a trailing ", <city>, <state> <zip>" is cut when its first part names
//     the venue's own city ("1026 Spring Garden St, Philadelphia, PA"),
//     together with any unit designator before the city ("100 Main St, Suite
//     200, Austin, TX"); a tail naming any other place is left alone;
//   - a trailing unit, suite, apartment, building or floor designator is
//     dropped ("Unit 11", "Bldg 4", "Fl. 4", "Suite 200", "#2");
//   - a grid address, a number, a direction, a number and a direction, has
//     both directions spelled out ("241 S. 500 E" to "241 South 500 East");
//   - a spelled-out ordinal becomes its numeral ("Eighth Ave" to "8th Ave").
//
// It returns the input trimmed when no rule applies.
func NormalizeStreetForLookup(street, city string) string {
	s := strings.TrimSpace(street)
	s = cutCityTail(s, city)
	s = stripUnitDesignator(s)
	s = spellOutGridDirections(s)
	return numberSpelledOrdinals(s)
}

// StreetHouseNumber returns the leading house number of a number-first street
// line ("1604" from "1604 8th Ave South"), or "" when the line does not start
// with a digit. Guard (b) of acceptAddressRows holds a row to it; a line
// without one skips that guard, still meets the city, postcode and one-place
// guards, and gets no rewrite (StreetLookupLadder).
func StreetHouseNumber(street string) string {
	fields := strings.Fields(street)
	if len(fields) < 2 || !startsWithDigit(fields[0]) {
		return ""
	}
	return strings.TrimRight(fields[0], ",")
}

// StreetLinePostcode returns the five-digit postcode at the end of a stored
// line's "city, state zip" tail ("84102" of "241 S. 500 E, Salt Lake City, UT
// 84102"), or "" when the line has no tail naming city or the tail ends in no
// postcode. NormalizeStreetForLookup cuts that tail; this keeps the one fact
// in it a row can be checked against.
func StreetLinePostcode(street, city string) string {
	s := strings.TrimSpace(street)
	if cutCityTail(s, city) == s {
		return ""
	}
	m := tailPostcode.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return m[1]
}

var tailPostcode = regexp.MustCompile(`,[^,]*\b(\d{5})(?:-\d{4})?\s*$`)

// cutCityTail drops everything from the first comma when the part after it
// names city. The street field is meant to hold the street alone, but stored
// lines often carry the whole postal address, which a structured search then
// fails to find inside the street.
//
// A unit designator standing between the street and the city ("100 Main St,
// Suite 200, Austin, TX") is part of what is cut: the first tail part naming
// the city may follow any number of designator parts.
func cutCityTail(s, city string) string {
	head, tail, found := strings.Cut(s, ",")
	if !found || strings.TrimSpace(city) == "" {
		return s
	}
	for _, part := range strings.Split(tail, ",") {
		part = strings.TrimSpace(part)
		if designatorPart.MatchString(part) {
			continue
		}
		if SamePlaceName(part, city) {
			return strings.TrimSpace(head)
		}
		return s
	}
	return s
}

// designatorWords are the unit, suite, apartment, building and floor words.
// The designator's value must contain a digit or be a single letter, so a
// street whose NAME ends in one of these words ("12 Unit Rd") is never cut.
const designatorWords = `(?:unit|suite|ste|apt|#|bldg|building|fl|floor)\.?\s*(?:\d[0-9a-z-]*|[a-z])`

var (
	// unitDesignator matches a designator at the end of a line.
	unitDesignator = regexp.MustCompile(`(?i),?\s+` + designatorWords + `$`)
	// designatorPart matches a comma-separated part that is a designator alone.
	designatorPart = regexp.MustCompile(`(?i)^` + designatorWords + `$`)
)

func stripUnitDesignator(s string) string {
	loc := unitDesignator.FindStringIndex(s)
	if loc == nil {
		return s
	}
	rest := strings.TrimSpace(s[:loc[0]])
	// Keep at least a number and a street name, or nothing is left to find.
	if len(strings.Fields(rest)) < 2 {
		return s
	}
	return rest
}

// gridAddress matches a whole line of the Salt Lake style grid form "241 S.
// 500 E": the house number, its direction from the baseline, the street's
// grid number, and that street's direction. OSM names such a street "500
// East", which the abbreviated "500 E" does not reach.
var gridAddress = regexp.MustCompile(`(?i)^(\d+[a-z]?)\s+([nsew])\.?\s+(\d+)\s+([nsew])\.?$`)

// directionNames maps a lowercase direction token, abbreviated or spelled out,
// to its spelled-out lowercase form. The normaliser spells grid directions out
// with it and streetNameAgrees compares directions through it.
var directionNames = map[string]string{
	"n": "north", "s": "south", "e": "east", "w": "west",
	"ne": "northeast", "nw": "northwest", "se": "southeast", "sw": "southwest",
	"north": "north", "south": "south", "east": "east", "west": "west",
	"northeast": "northeast", "northwest": "northwest", "southeast": "southeast", "southwest": "southwest",
}

func spellOutGridDirections(s string) string {
	m := gridAddress.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	return m[1] + " " + titleWord(directionNames[strings.ToLower(m[2])]) + " " + m[3] + " " + titleWord(directionNames[strings.ToLower(m[4])])
}

// titleWord upper-cases the first letter of an ASCII word.
func titleWord(w string) string {
	if w == "" {
		return w
	}
	return strings.ToUpper(w[:1]) + w[1:]
}

// spelledOrdinals maps the one-word spelled-out ordinals to the numerals OSM
// stores in US street names ("8th Avenue South"). Keys are lowercase.
var spelledOrdinals = map[string]string{
	"first": "1st", "second": "2nd", "third": "3rd", "fourth": "4th", "fifth": "5th",
	"sixth": "6th", "seventh": "7th", "eighth": "8th", "ninth": "9th", "tenth": "10th",
	"eleventh": "11th", "twelfth": "12th", "thirteenth": "13th", "fourteenth": "14th",
	"fifteenth": "15th", "sixteenth": "16th", "seventeenth": "17th", "eighteenth": "18th",
	"nineteenth": "19th", "twentieth": "20th",
}

// numberSpelledOrdinals rewrites whole-token spelled-out ordinals. The first
// token is left alone: in a number-first line it is the house number, and in
// any other line there is no house number to verify a hit against.
func numberSpelledOrdinals(s string) string {
	tokens := strings.Fields(s)
	changed := false
	for i := 1; i < len(tokens); i++ {
		if n, ok := spelledOrdinals[strings.ToLower(tokens[i])]; ok {
			tokens[i] = n
			changed = true
		}
	}
	if !changed {
		return s
	}
	return strings.Join(tokens, " ")
}
