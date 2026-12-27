package main

import (
	"strings"

	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/utils"
)

const unitedStates = "US"

// place is a place as our data writes it. Empty fields are not known.
type place struct {
	City    string `gorm:"column:city"`
	State   string `gorm:"column:state"`
	Country string `gorm:"column:country"`
}

func (p place) String() string {
	var parts []string
	for _, s := range []string{p.City, p.State, p.Country} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

type placeVerdict int

const (
	// placeUnknown also covers two places that agree on the country alone.
	placeUnknown placeVerdict = iota
	placeDiffers
	// otherCity: the same state or country, with a city known on both sides.
	otherCity
	sameState
	sameCity
)

// comparePlace says how one of our places relates to a MusicBrainz area, given
// with the areas that contain it. A city agrees only together with its US state
// or its country, because many cities share a name.
func comparePlace(ours place, area []mbdump.Area) placeVerdict {
	var theirCountry, theirState string
	// regions lie inside any city of theirs, outerRegions around one.
	var cities, regions, outerRegions, districts []string
	// An island or an area without a type can match by name, but it does not say
	// which city the artist is from.
	var cityKnown, onlyDistrict bool
	for _, a := range area {
		switch a.Type {
		case "Country":
			if iso, ok := geo.CountryToISO(a.Name); ok && theirCountry == "" {
				theirCountry = iso
			}
		case "Subdivision":
			if cityKnown {
				outerRegions = append(outerRegions, a.Name)
			} else {
				regions = append(regions, a.Name)
			}
			// MusicBrainz has the capital as a subdivision and no city.
			if a.Name == "Washington, D.C." {
				theirState = "DC"
				cities = append(cities, "Washington")
				cityKnown = true
			} else if state, ok := utils.StateNameToAbbrev(a.Name); ok && theirState == "" {
				theirState = state
			}
		case "County":
		default:
			cities = append(cities, a.Name)
			districts = append(districts, a.Districts...)
			switch a.Type {
			case "City", "Municipality":
				cityKnown = true
			case "District":
				onlyDistrict = true
			}
		}
	}
	onlyDistrict = onlyDistrict && !cityKnown
	ourCountry := countryOf(ours)
	if ourCountry == "" || theirCountry == "" {
		return placeUnknown
	}
	if ourCountry != theirCountry {
		if ourCountry == unitedStates && usTerritories[theirCountry] && strings.TrimSpace(ours.State) == "" {
			return placeUnknown
		}
		return placeDiffers
	}
	inCity := func(names []string) bool {
		for _, name := range names {
			if geo.SamePlaceName(withoutArticle(ours.City), withoutArticle(name)) {
				return true
			}
		}
		return false
	}
	bothCities := strings.TrimSpace(ours.City) != "" && (cityKnown || onlyDistrict)
	if ourCountry != unitedStates {
		switch {
		// A subdivision can be the city itself, as Berlin is, or a part of one, as
		// Croydon is.
		case inCity(cities), inCity(districts), inCity(regions):
			return sameCity
		// One around another city can have the name of its largest, as Sao Paulo.
		case inCity(outerRegions):
			return placeUnknown
		case bothCities:
			return otherCity
		}
		return placeUnknown
	}
	ourState, ok := utils.StateNameToAbbrev(ours.State)
	switch {
	case !ok || theirState == "":
		return placeUnknown
	case ourState != theirState:
		return placeDiffers
	case inCity(cities), inCity(districts):
		return sameCity
	case bothCities:
		return otherCity
	}
	return sameState
}

// withoutArticle lets "Bronx" match "The Bronx".
func withoutArticle(name string) string {
	name = strings.TrimSpace(name)
	if len(name) > 4 && strings.EqualFold(name[:4], "the ") {
		return name[4:]
	}
	return name
}

// usTerritories have a country code of their own, which MusicBrainz files them
// under, though an address there names the US.
var usTerritories = map[string]bool{"PR": true, "VI": true, "GU": true, "AS": true, "MP": true}

// countryOf reads the country of one of our places. The country field comes
// first, since a state such as WA can lie outside the US.
func countryOf(p place) string {
	state := strings.ToUpper(strings.TrimSpace(p.State))
	if iso, ok := geo.CountryToISO(p.State); ok && usTerritories[iso] {
		state = iso
	}
	country, ok := geo.CountryToISO(p.Country)
	switch {
	case (!ok || country == unitedStates) && usTerritories[state]:
		return state
	case ok:
		return country
	}
	if _, ok := utils.StateNameToAbbrev(p.State); ok {
		return unitedStates
	}
	return geo.ResolveCountryISO(p.State, p.Country)
}

// compareHome compares a place with every place MusicBrainz has for an artist.
// One that agrees outweighs one that differs, since people move; they differ
// only when every one of them does.
func compareHome(ours place, theirs [][]mbdump.Area) placeVerdict {
	best, unknown := placeUnknown, false
	for _, area := range theirs {
		v := comparePlace(ours, area)
		best = max(best, v)
		unknown = unknown || v == placeUnknown
	}
	if unknown && best < sameState {
		return placeUnknown
	}
	return best
}

// describePlaces writes MusicBrainz's places for a person to read. Counties and
// areas above the country say nothing that helps.
func describePlaces(places [][]mbdump.Area) string {
	var out []string
	for _, area := range places {
		var parts []string
		for i, a := range area {
			if i == 0 || (a.Type != "County" && a.Type != "") {
				parts = append(parts, a.Name)
			}
			if a.Type == "Country" {
				break
			}
		}
		out = append(out, strings.Join(parts, ", "))
	}
	return strings.Join(out, "; ")
}
