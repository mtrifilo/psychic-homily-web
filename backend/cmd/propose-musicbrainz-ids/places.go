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
	sameState
	sameCity
)

// comparePlace says how one of our places relates to a MusicBrainz area, given
// with the areas that contain it. A city agrees only together with its US state
// or its country, because many cities share a name.
func comparePlace(ours place, area []mbdump.Area) placeVerdict {
	var theirCountry, theirState string
	var cities, regions []string
	for _, a := range area {
		switch a.Type {
		case "Country":
			if iso, ok := geo.CountryToISO(a.Name); ok && theirCountry == "" {
				theirCountry = iso
			}
		case "Subdivision":
			regions = append(regions, a.Name)
			// MusicBrainz has the capital as a subdivision and no city.
			if a.Name == "Washington, D.C." {
				theirState = "DC"
				cities = append(cities, "Washington")
			} else if state, ok := utils.StateNameToAbbrev(a.Name); ok && theirState == "" {
				theirState = state
			}
		case "County":
		default:
			cities = append(cities, a.Name)
		}
	}
	ourCountry := countryOf(ours)
	if ourCountry == "" || theirCountry == "" {
		return placeUnknown
	}
	if ourCountry != theirCountry {
		return placeDiffers
	}
	inCity := func(names []string) bool {
		for _, name := range names {
			if geo.SamePlaceName(ours.City, name) {
				return true
			}
		}
		return false
	}
	if ourCountry != unitedStates {
		// Outside the US a subdivision can be the city itself, as Berlin is.
		if inCity(cities) || inCity(regions) {
			return sameCity
		}
		return placeUnknown
	}
	ourState, ok := utils.StateNameToAbbrev(ours.State)
	switch {
	case !ok || theirState == "":
		return placeUnknown
	case ourState != theirState:
		return placeDiffers
	case inCity(cities):
		return sameCity
	}
	return sameState
}

// usTerritories have a country code of their own, which MusicBrainz files them
// under, though an address there names the US.
var usTerritories = map[string]bool{"PR": true, "VI": true, "GU": true, "AS": true, "MP": true}

// countryOf reads the country of one of our places. The country field comes
// first, since a state such as WA can lie outside the US.
func countryOf(p place) string {
	state := strings.ToUpper(strings.TrimSpace(p.State))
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
	best, differ := placeUnknown, 0
	for _, area := range theirs {
		switch v := comparePlace(ours, area); v {
		case placeDiffers:
			differ++
		default:
			best = max(best, v)
		}
	}
	if differ > 0 && differ == len(theirs) {
		return placeDiffers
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
