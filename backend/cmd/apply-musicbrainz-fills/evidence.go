package main

import (
	"fmt"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/mbtool"
)

// evidence is what the report says MusicBrainz has for one artist, whether or
// not it is saved. A link or country stored since the report that differs from
// it shows that our MusicBrainz id may be wrong, and then every value may be.
type evidence struct {
	// accounts are the current ones, by platform, and ended are the others.
	accounts map[string][]mbtool.Account
	ended    []mbtool.Account
	// settled are the link columns whose value the report compared, without
	// finding a contradiction. It does not say what the value was.
	settled []string
	// place is the one the report proposes, if any. Without one, countries are
	// those of the places that MusicBrainz has, and count only once ourPlace, the
	// report's, is no longer what we have.
	place     mbtool.Place
	countries []string
	ourPlace  string
}

// evidenceOf leaves out what a person judged wrong, which says nothing against a
// value that differs from it.
func evidenceOf(e fills.Entry, excluded func(field string) bool) evidence {
	ev := evidence{accounts: map[string][]mbtool.Account{}, settled: slices.Concat(e.Agrees, e.NotCompared), ourPlace: e.OurPlace}
	for _, l := range e.Links {
		if l.Field == fills.Website || excluded(l.Field) {
			continue
		}
		for _, link := range append([]string{l.Value}, l.Found...) {
			account, ok := mbtool.AccountOf(link)
			switch {
			case !ok || account.Platform == "":
			case l.Status == fills.EndedOnly:
				ev.ended = append(ev.ended, account)
			default:
				ev.accounts[account.Platform] = append(ev.accounts[account.Platform], account)
			}
		}
	}
	switch {
	case excluded(placeField):
	case e.Place.Status == fills.Proposed:
		ev.place = mbtool.Place{City: e.Place.City, State: e.Place.State, Country: e.Place.Country}
	default:
		for _, place := range strings.Split(e.MusicBrainz.Place, "; ") {
			parts := strings.Split(place, ", ")
			if iso, ok := geo.CountryToISO(parts[len(parts)-1]); ok {
				ev.countries = append(ev.countries, iso)
			}
		}
	}
	return ev
}

// conflict says what of ours differs from MusicBrainz, or nothing.
func (ev evidence) conflict(artist *storedArtist) string {
	// Two of our columns can hold accounts on one platform, such as an older page
	// as the website, so a match in either is enough.
	pages, confirmed := map[string]mbtool.Account{}, map[string]bool{}
	for _, field := range fills.LinkFields {
		page, ok := fills.PageAccount(artist.urls[field])
		if !ok || page.Platform == "" {
			continue
		}
		pages[field] = page
		if slices.Contains(ev.settled, field) || slices.Contains(ev.accounts[page.Platform], page) || slices.Contains(ev.ended, page) {
			confirmed[page.Platform] = true
		}
	}
	for _, field := range fills.LinkFields {
		page, ok := pages[field]
		if theirs := ev.accounts[page.Platform]; ok && !confirmed[page.Platform] && len(theirs) > 0 {
			return fmt.Sprintf("%s is %q, MusicBrainz has the %s account %q", field, artist.urls[field], page.Platform, theirs[0].ID)
		}
	}

	home := artist.all.place()
	countries := ev.countries
	if theirs := mbtool.CountryOf(ev.place); theirs != "" {
		countries = []string{theirs}
	} else if home.String() == ev.ourPlace {
		return ""
	}
	if len(countries) == 0 || slices.ContainsFunc(countries, func(iso string) bool { return !mbtool.CountryDiffers(home, iso) }) {
		return ""
	}
	return fmt.Sprintf("the place is %q, MusicBrainz has the country %s", home.String(), strings.Join(countries, " and "))
}
