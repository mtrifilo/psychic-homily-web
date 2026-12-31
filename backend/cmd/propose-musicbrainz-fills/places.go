package main

import (
	"fmt"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// The types of area that the location job reads.
const (
	cityArea        = "City"
	subdivisionArea = "Subdivision"
	countryArea     = "Country"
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
	near := make([][]mbdump.Area, len(places))
	var countries []string
	for i, area := range places {
		near[i] = mbtool.ToNearestCountry(area)
		if last := near[i][len(near[i])-1]; last.Type == countryArea {
			countries = appendNew(countries, last.Name)
		}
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
	out := fills.Place{Status: fills.Proposed}
	if out.Country, ok = geo.CanonicalCountryName(iso); !ok {
		return refuse(fills.Invalid, "our list of countries has no name for %s", countries[0])
	}

	inUS := iso == mbtool.UnitedStates
	if from := slices.IndexFunc(near, func(area []mbdump.Area) bool { return area[0].Type == cityArea }); from >= 0 {
		if near[from][len(near[from])-1].Type != countryArea {
			return refuse(fills.Invalid, "it does not say in which country %s lies", near[from][0].Name)
		}
		out.City = strings.TrimSpace(near[from][0].Name)
		if inUS {
			states := statesOf(near[from])
			if len(states) != 1 {
				return refuse(fills.Invalid, "the city lies in %d US states", len(states))
			}
			out.State = states[0]
		}
		if len(near) > 1 {
			other := near[1-from]
			out.BeganElsewhere = other[0].Type == cityArea && !geo.SamePlaceName(other[0].Name, out.City)
			if states := statesOf(other); inUS && len(states) > 0 && !slices.Contains(states, out.State) {
				out.BeganElsewhere = true
			}
		}
	} else {
		var states []string
		for _, area := range near {
			switch area[0].Type {
			case countryArea:
			case subdivisionArea:
				here := statesOf(area)
				if inUS && len(here) == 0 {
					return refuse(fills.Invalid, "%s is no US state by our list", area[0].Name)
				}
				for _, state := range here {
					states = appendNew(states, state)
				}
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
	if err := fills.CheckPlace(out); err != nil {
		return refuse(fills.Invalid, "%s", err)
	}
	return out
}

// statesOf lists the US states of a place in the US, each once. The name of one
// can also be that of a region elsewhere.
func statesOf(area []mbdump.Area) []string {
	var out []string
	for _, a := range area {
		if state, ok := utils.StateNameToAbbrev(a.Name); ok && a.Type == subdivisionArea {
			out = appendNew(out, state)
		}
	}
	return out
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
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
	contradicts := false
	for _, area := range places {
		area = mbtool.ToNearestCountry(area)
		country := area[len(area)-1]
		if country.Type != countryArea {
			continue
		}
		iso, ok := geo.CountryToISO(country.Name)
		if !ok || !mbtool.CountryDiffers(home, iso) {
			return false
		}
		contradicts = true
	}
	return contradicts
}
