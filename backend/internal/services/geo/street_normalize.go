package geo

import (
	"regexp"
	"strings"
	"unicode"
)

// Street-line normalisation for the FALLBACK lookups (GeocodeAddressVerified),
// which run only after the address as stored has missed.
//
// Every rule here answers a form observed missing against live Nominatim and
// resolving once rewritten; none is speculative. The output is sent to
// Nominatim and nothing else: it never reaches venues.address or the
// geocoded_address key, so a stored address is never altered by a lookup.
//
// The rules can afford to be looser than ExpandStreetAbbreviations because
// they run after a miss, never in place of the stored form, and a fallback hit
// must pass verifyAddressRow before it is accepted. To add a rule: confirm the
// stored form misses and the rewritten form hits, add both to the table tests
// together with a near-miss the rule must leave alone, and bump
// StreetLookupRulesVersion so venues already memoized as misses are retried.

// NormalizeStreetForLookup rewrites a stored street line into the form
// OpenStreetMap indexes, applying in order:
//
//   - a trailing ", <city>, <state> <zip>" is cut when its first part names
//     the venue's own city ("1026 Spring Garden St, Philadelphia, PA"); a
//     tail naming any other place is left alone;
//   - a trailing unit, building or floor designator is dropped ("Unit 11",
//     "Bldg 4", "Fl. 4");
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
// with a digit. A fallback hit is verified against it, so a line without one
// cannot be verified and is never looked up loosely.
func StreetHouseNumber(street string) string {
	fields := strings.Fields(street)
	if len(fields) < 2 || !unicode.IsDigit(rune(fields[0][0])) {
		return ""
	}
	return strings.TrimRight(fields[0], ",")
}

// cutCityTail drops everything from the first comma when the part after it
// names city. The street field is meant to hold the street alone, but stored
// lines often carry the whole postal address, which a structured search then
// fails to find inside the street.
func cutCityTail(s, city string) string {
	head, tail, found := strings.Cut(s, ",")
	if !found || strings.TrimSpace(city) == "" {
		return s
	}
	firstTailPart, _, _ := strings.Cut(tail, ",")
	if !SamePlaceName(strings.TrimSpace(firstTailPart), city) {
		return s
	}
	return strings.TrimSpace(head)
}

// unitDesignator matches a trailing unit, building or floor designator. The
// designator's value must contain a digit or be a single letter, so a street
// whose NAME ends in one of these words ("12 Unit Rd") is never cut.
var unitDesignator = regexp.MustCompile(`(?i)\s+(?:unit|bldg|building|fl|floor)\.?\s*(?:\d[0-9a-z-]*|[a-z])$`)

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

var directionWords = map[string]string{"n": "North", "s": "South", "e": "East", "w": "West"}

func spellOutGridDirections(s string) string {
	m := gridAddress.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	return m[1] + " " + directionWords[strings.ToLower(m[2])] + " " + m[3] + " " + directionWords[strings.ToLower(m[4])]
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
