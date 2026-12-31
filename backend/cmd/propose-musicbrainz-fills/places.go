package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/enrich"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/pipeline"
	"psychic-homily-backend/internal/utils"
)

// The types of area that the location job reads.
const (
	cityArea        = "City"
	subdivisionArea = "Subdivision"
	countryArea     = "Country"
)

// The caps of the API on a place, no wider than the columns.
const (
	maxCityLength    = 100
	maxStateLength   = 10
	maxCountryLength = 100
)

// placeOf reads a MusicBrainz artist's places as the artist location job does:
// the city it began in, or else the city of its area; a US state; a country. That
// job sees only the two areas themselves and can join a city with a state or a
// country of the other one. Here the areas around the city are known, so the
// state and the country are the city's own, and two countries give nothing.
func placeOf(places [][]mbdump.Area) fills.Place {
	refuse := func(status fills.Status, format string, args ...any) fills.Place {
		return fills.Place{Status: status, Why: fmt.Sprintf(format, args...)}
	}
	if len(places) == 0 {
		return fills.Place{Status: fills.None}
	}
	places = toOwnCountry(places)
	var countries []string
	for _, area := range places {
		countries = union(countries, namesOfType(area, countryArea))
	}
	if len(countries) == 0 {
		return refuse(fills.Invalid, "it names no country")
	}
	if len(countries) > 1 {
		return refuse(fills.Several, "it names %s", strings.Join(countries, " and "))
	}
	iso, ok := geo.CountryToISO(countries[0])
	if !ok {
		return refuse(fills.Invalid, "our list of countries does not have %s", countries[0])
	}

	// With one area only, it does not matter which of the two it is given as.
	first := func(area []mbdump.Area) *pipeline.MBArea {
		return &pipeline.MBArea{Name: area[0].Name, Type: area[0].Type}
	}
	result := pipeline.MBArtistResult{Country: iso, BeginArea: first(places[0])}
	if len(places) > 1 {
		result.Area = first(places[1])
	}
	loc, _ := enrich.LocationFromMBResult(result)
	out := fills.Place{Status: fills.Proposed, City: loc.City, Country: loc.Country}

	inUS := iso == mbtool.UnitedStates
	if out.City != "" {
		from := slices.IndexFunc(places, func(area []mbdump.Area) bool { return area[0].Type == cityArea })
		if inUS {
			states := statesOf(places[from])
			if len(states) != 1 {
				return refuse(fills.Invalid, "the city lies in %d US states", len(states))
			}
			out.State = states[0]
		}
		if len(places) > 1 {
			other := places[1-from]
			out.BeganElsewhere = other[0].Type == cityArea && !geo.SamePlaceName(other[0].Name, out.City)
			if states := statesOf(other); inUS && len(states) > 0 && !slices.Contains(states, out.State) {
				out.BeganElsewhere = true
			}
		}
	} else {
		var states []string
		for _, area := range places {
			switch area[0].Type {
			case countryArea:
			case subdivisionArea:
				here := statesOf(area)
				if inUS && len(here) == 0 {
					return refuse(fills.Invalid, "%s is no US state by our list", area[0].Name)
				}
				states = union(states, here)
			default:
				return refuse(fills.Invalid, "the location job does not read an area of type %q", area[0].Type)
			}
		}
		if inUS && len(states) > 1 {
			return refuse(fills.Several, "it names %s", strings.Join(states, " and "))
		}
		if inUS && len(states) == 1 {
			out.State = states[0]
		}
	}
	if utf8.RuneCountInString(out.City) > maxCityLength || len(out.State) > maxStateLength || utf8.RuneCountInString(out.Country) > maxCountryLength {
		return refuse(fills.Invalid, "a name is too long to store")
	}
	return out
}

// toOwnCountry ends each place at its nearest country. MusicBrainz has countries
// within others: the Netherlands lie in the Kingdom of the Netherlands.
func toOwnCountry(places [][]mbdump.Area) [][]mbdump.Area {
	out := make([][]mbdump.Area, len(places))
	for i, area := range places {
		out[i] = area
		if at := slices.IndexFunc(area, func(a mbdump.Area) bool { return a.Type == countryArea }); at >= 0 {
			out[i] = area[:at+1]
		}
	}
	return out
}

// namesOfType lists the areas of one type in a place, each once.
func namesOfType(area []mbdump.Area, kind string) []string {
	var out []string
	for _, a := range area {
		if a.Type == kind {
			out = union(out, []string{a.Name})
		}
	}
	return out
}

// statesOf lists the US states of a place in the US. The name of one can also
// be that of a region elsewhere.
func statesOf(area []mbdump.Area) []string {
	var out []string
	for _, name := range namesOfType(area, subdivisionArea) {
		if state, ok := utils.StateNameToAbbrev(name); ok {
			out = union(out, []string{state})
		}
	}
	return out
}

func union(a, b []string) []string {
	for _, s := range b {
		if !slices.Contains(a, s) {
			a = append(a, s)
		}
	}
	return a
}

// decidePlace compares our place with MusicBrainz's. A place of which we have a
// part is never completed: the part may be of another place.
func decidePlace(home mbtool.Place, theirs fills.Place) fills.Place {
	if home == (mbtool.Place{}) {
		return theirs
	}
	adds := theirs.Status == fills.Proposed &&
		(home.City == "" && theirs.City != "" || home.State == "" && theirs.State != "" || home.Country == "" && theirs.Country != "")
	if !adds {
		return fills.Place{Status: fills.Set}
	}
	return fills.Place{Status: fills.PartlySet, Why: fmt.Sprintf("we have %s, MusicBrainz has %s", home,
		mbtool.Place{City: theirs.City, State: theirs.State, Country: theirs.Country})}
}

// countryContradicts reports whether our country is known and MusicBrainz names
// only others.
func countryContradicts(home mbtool.Place, places [][]mbdump.Area) bool {
	ours := mbtool.CountryOf(home)
	var theirs []string
	for _, area := range toOwnCountry(places) {
		for _, name := range namesOfType(area, countryArea) {
			iso, ok := geo.CountryToISO(name)
			if !ok {
				return false
			}
			// An address in a US territory can name the US alone.
			if ours == mbtool.UnitedStates && mbtool.USTerritories[iso] && home.State == "" {
				return false
			}
			theirs = append(theirs, iso)
		}
	}
	return ours != "" && len(theirs) > 0 && !slices.Contains(theirs, ours)
}
