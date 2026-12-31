package decide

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

// personType is the type of artist whose beginning is a birth.
const personType = "Person"

// countryCodes has the names of today's countries that MusicBrainz writes
// otherwise than our list. The artist location job got a code and no name.
var countryCodes = map[string]string{
	"Türkiye": "TR", "Côte d'Ivoire": "CI", "Cape Verde": "CV", "Congo": "CG", "Palestine": "PS", "Vatican City": "VA",
	"Federated States of Micronesia": "FM",
}

// pastCountries are the codes our list has for countries that are no more, with
// those of the countries that a place in one can be in today.
var pastCountries = map[string][]string{
	"CS": {"RS", "ME", "XK"},
	"AN": {"CW", "SX", "BQ", "AW", "NL"},
}

func countryCode(name string) (string, bool) {
	if iso, ok := countryCodes[name]; ok {
		return iso, true
	}
	iso, ok := geo.CountryToISO(name)
	return iso, ok && pastCountries[iso] == nil
}

// regionCountries are countries by our list that MusicBrainz has as a
// subdivision of another.
var regionCountries = map[string]bool{"Hong Kong": true, "Macao": true, "Mayotte": true}

// toOwnCountry ends a place at its nearest country by our list.
func toOwnCountry(place []mbdump.Area) []mbdump.Area {
	place = slices.Clone(mbtool.ToNearestCountry(place))
	for i := range place {
		if place[i].Type == subdivisionArea && regionCountries[place[i].Name] {
			place[i].Type = countryArea
			return place[:i+1]
		}
	}
	return place
}

// placeOf reads a MusicBrainz artist's places in the order of the artist location
// job: the city it began in, or else the city of its area; a US state; a country.
// It is stricter than that job, which sees the two areas without those around
// them and fills what it can from either:
//
//   - The state and the country are the city's own, never the other area's.
//   - Two countries give nothing, and nor does a city outside the area that the
//     artist began in.
//   - An area that is no city, US state or country, such as a district or a
//     region, gives nothing. The job would store the state or the country alone,
//     though more is known.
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
		near[i] = toOwnCountry(area)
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
	iso, ok := countryCode(countries[0])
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
			apart := !liesIn(near[from], other[0]) && !liesIn(other, near[from][0])
			// Two cities of one name lie in one another by name alone.
			if states := statesOf(other); inUS && len(states) > 0 && !slices.Contains(states, out.State) {
				apart = true
			}
			if apart && from == 1 {
				return refuse(fills.Several, "it began in %s, and its area is %s", other[0].Name, out.City)
			}
			out.BeganElsewhere = apart
		}
	} else {
		var states []string
		for _, area := range near {
			state, isState := utils.StateNameToAbbrev(area[0].Name)
			switch {
			case area[0].Type == countryArea:
			case area[0].Type == subdivisionArea && inUS && isState:
				states = appendNew(states, state)
			default:
				return refuse(fills.UnreadArea, "%s is of type %q", area[0].Name, area[0].Type)
			}
		}
		if len(states) > 1 {
			return refuse(fills.Several, "it names %s", strings.Join(states, " and "))
		}
		if len(states) == 1 {
			out.State = states[0]
		}
	}
	if err := fills.CheckPlace(out); err != nil {
		return refuse(fills.Invalid, "%s", err)
	}
	return out
}

// placeOfArtist marks a place that MusicBrainz has only as the birthplace of a
// person, who may never have played there. An area that is that place, or lies in
// that city, such as a district, says that the person is there too.
func placeOfArtist(their *mbdump.Artist) fills.Place {
	out := placeOf(their.Places)
	if out.Status != fills.Proposed || !their.BeganApart || their.Type != personType {
		return out
	}
	area := placeOf(their.Places[1:])
	out.Birthplace = area.City != out.City || area.State != out.State || area.Country != out.Country
	if len(their.Places) > 1 && liesIn(their.Places[1], mbdump.Area{Name: out.City, Type: cityArea}) &&
		// Two cities of one name lie in one another by name alone.
		(out.State == "" || slices.Contains(statesOf(their.Places[1]), out.State)) {
		out.Birthplace = false
	}
	return out
}

// liesIn reports whether a place is area or lies in it.
func liesIn(place []mbdump.Area, area mbdump.Area) bool {
	return slices.ContainsFunc(place, func(a mbdump.Area) bool { return a.Type == area.Type && a.Name == area.Name })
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
	switch theirs.Status {
	case fills.UnreadArea, fills.Several, fills.Invalid:
		// Only a place in the US has a state with us.
		if home.City == "" || home.Country == "" || home.State == "" && mbtool.CountryOf(home) == mbtool.UnitedStates {
			return fills.Place{Status: fills.PartlySet, Why: fmt.Sprintf("we have %s; of MusicBrainz's place %s", home, theirs.Why)}
		}
	}
	adds := theirs.Status == fills.Proposed &&
		(home.City == "" && theirs.City != "" || home.State == "" && theirs.State != "" || home.Country == "" && theirs.Country != "")
	if !adds {
		return fills.Place{Status: fills.Set}
	}
	return fills.Place{Status: fills.PartlySet, Why: fmt.Sprintf("we have %s, MusicBrainz has %s", home,
		mbtool.Place{City: theirs.City, State: theirs.State, Country: theirs.Country})}
}

type countryVerdict int

const (
	countryFits countryVerdict = iota
	countryDiffers
	// countryNotRead: we have a country and MusicBrainz too, and our list lacks one.
	countryNotRead
)

// provinceOrCountry are the codes of Canadian provinces that are also those of
// countries. As our state they do not say which of the two is meant.
var provinceOrCountry = map[string]bool{"NL": true, "PE": true, "SK": true, "YT": true, "NU": true}

// compareCountry compares our country with MusicBrainz's. It differs when every
// one of theirs does.
func compareCountry(home mbtool.Place, places [][]mbdump.Area) countryVerdict {
	ours := mbtool.CountryOf(home)
	verdict := countryFits
	for _, area := range places {
		// Hong Kong is in China too.
		around := mbtool.ToNearestCountry(area)
		if iso, ok := countryCode(around[len(around)-1].Name); ok && ours == iso {
			return countryFits
		}
		area = toOwnCountry(area)
		country := area[len(area)-1]
		if ours == "" && home.Country == "" || country.Type != countryArea {
			continue
		}
		iso, ok := countryCode(country.Name)
		if !ok || ours == "" || slices.Contains(pastCountries[ours], iso) {
			verdict = countryNotRead
			continue
		}
		_, countryGiven := geo.CountryToISO(home.Country)
		province := !countryGiven && provinceOrCountry[strings.ToUpper(strings.TrimSpace(home.State))]
		if !mbtool.CountryDiffers(home, iso) || province && iso == "CA" ||
			// MusicBrainz can have an artist of a territory under the US alone.
			mbtool.IsUSTerritory(ours) && iso == mbtool.UnitedStates && len(statesOf(area)) == 0 {
			return countryFits
		}
		if verdict == countryFits {
			verdict = countryDiffers
		}
	}
	return verdict
}
