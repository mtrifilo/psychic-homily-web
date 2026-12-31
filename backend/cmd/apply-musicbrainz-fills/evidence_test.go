package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbtool"
)

func TestConflict(t *testing.T) {
	bandcamp := proposed("bandcamp", "https://luna.bandcamp.com")
	born := chicago
	born.Birthplace = true
	entry := func(place fills.Place, links ...fills.Link) fills.Entry {
		return entryOf(1, "Luna", mbid(1), place, links...)
	}
	withArea := func(status fills.Status, ourPlace, area string) fills.Entry {
		e := entry(fills.Place{Status: status}, bandcamp)
		e.OurPlace, e.MusicBrainz.Place = ourPlace, area
		return e
	}
	settled := entry(fills.Place{}, bandcamp)
	settled.NotCompared = []string{"website"}

	for name, tc := range map[string]struct {
		entry    fills.Entry
		excluded string
		social   catalogm.Social
		place    mbtool.Place
		want     string
	}{
		"nothing stored":                         {entry: entry(chicago, bandcamp)},
		"another account in its own column":      {entry: entry(chicago, bandcamp), social: catalogm.Social{Bandcamp: ptr("https://other.bandcamp.com")}, want: "bandcamp is"},
		"another account as the website":         {entry: entry(chicago, bandcamp), social: catalogm.Social{Website: ptr("https://other.bandcamp.com")}, want: "website is"},
		"a match in one of two columns":          {entry: entry(chicago, bandcamp), social: catalogm.Social{Website: ptr("https://other.bandcamp.com"), Bandcamp: ptr("https://luna.bandcamp.com/")}},
		"the report compared that column":        {entry: settled, social: catalogm.Social{Website: ptr("https://other.bandcamp.com")}},
		"another account than one not proposed":  {entry: entry(chicago, fills.Link{Field: "twitter", Status: fills.Several, Found: []string{"https://twitter.com/a", "https://twitter.com/b"}}), social: catalogm.Social{Twitter: ptr("https://twitter.com/c")}, want: "twitter is"},
		"one of several":                         {entry: entry(chicago, fills.Link{Field: "twitter", Status: fills.Several, Found: []string{"https://twitter.com/a", "https://twitter.com/b"}}), social: catalogm.Social{Twitter: ptr("https://twitter.com/b")}},
		"another than an ended one":              {entry: entry(chicago, fills.Link{Field: "twitter", Status: fills.EndedOnly, Found: []string{"https://twitter.com/a"}}), social: catalogm.Social{Twitter: ptr("https://twitter.com/c")}},
		"another than one a person judged wrong": {entry: entry(chicago, bandcamp), excluded: "bandcamp", social: catalogm.Social{Bandcamp: ptr("https://other.bandcamp.com")}},
		"a homepage of its own":                  {entry: entry(chicago, proposed("website", "https://luna.example")), social: catalogm.Social{Website: ptr("https://other.example")}},

		"another country than the proposed place":    {entry: entry(chicago), place: mbtool.Place{Country: "Germany"}, want: "MusicBrainz has the country US"},
		"another country than a place left out":      {entry: entry(born, bandcamp), place: mbtool.Place{Country: "Germany"}, want: "MusicBrainz has the country US"},
		"the same country":                           {entry: entry(born, bandcamp), place: mbtool.Place{City: "Peoria", State: "IL"}},
		"another than a place a person judged wrong": {entry: entry(chicago, bandcamp), excluded: "place", place: mbtool.Place{Country: "Germany"}},
		"a new country, against an area":             {entry: withArea(fills.UnreadArea, "", "Mitte, Berlin, Germany"), place: mbtool.Place{Country: "France"}, want: "MusicBrainz has the country DE"},
		"a new country that is in one of two":        {entry: withArea(fills.Several, "", "Berlin, Germany; Paris, France"), place: mbtool.Place{Country: "France"}},
		"a place as the report had it":               {entry: withArea(fills.Set, "France", "Berlin, Germany"), place: mbtool.Place{Country: "France"}},
	} {
		t.Run(name, func(t *testing.T) {
			artist := &storedArtist{urls: map[string]string{}, all: values{"city": &tc.place.City, "state": &tc.place.State, "country": &tc.place.Country}}
			for _, c := range mbtool.LinkColumns(tc.social) {
				artist.urls[c.Field] = c.URL
			}
			got := evidenceOf(tc.entry, func(field string) bool { return field == tc.excluded }).conflict(artist)
			if tc.want == "" {
				assert.Empty(t, got)
				return
			}
			assert.Contains(t, got, tc.want)
		})
	}
}
