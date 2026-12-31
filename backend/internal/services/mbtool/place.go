package mbtool

import (
	"strings"

	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/utils"
)

// UnitedStates is the country code CountryOf gives for a US place.
const UnitedStates = "US"

// Place is a place as our data writes it. Empty fields are not known.
type Place struct {
	City    string `gorm:"column:city"`
	State   string `gorm:"column:state"`
	Country string `gorm:"column:country"`
}

func (p Place) String() string {
	var parts []string
	for _, s := range []string{p.City, p.State, p.Country} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

// USTerritories have a country code of their own, which MusicBrainz files them
// under, though an address there names the US.
var USTerritories = map[string]bool{"PR": true, "VI": true, "GU": true, "AS": true, "MP": true}

// CountryOf reads the country of one of our places. The country field comes
// first, since a state such as WA can lie outside the US.
func CountryOf(p Place) string {
	state := strings.ToUpper(strings.TrimSpace(p.State))
	if iso, ok := geo.CountryToISO(p.State); ok && USTerritories[iso] {
		state = iso
	}
	country, ok := geo.CountryToISO(p.Country)
	switch {
	case (!ok || country == UnitedStates) && USTerritories[state]:
		return state
	case ok:
		return country
	}
	if _, ok := utils.StateNameToAbbrev(p.State); ok {
		return UnitedStates
	}
	return geo.ResolveCountryISO(p.State, p.Country)
}

// DescribePlaces writes MusicBrainz's places for a person to read. Counties and
// areas above the country say nothing that helps.
func DescribePlaces(places [][]mbdump.Area) string {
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
