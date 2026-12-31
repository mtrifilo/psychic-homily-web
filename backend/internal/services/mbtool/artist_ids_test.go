package mbtool

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/internal/services/mbdump"
)

func TestArtistIDs(t *testing.T) {
	sun, moon, luna := &OurArtist{ArtistID: 1, Name: "Sun", MBID: "sun"}, &OurArtist{ArtistID: 2, Name: "Moon", MBID: "old-moon"}, &OurArtist{ArtistID: 3, Name: "Luna", MBID: "moon"}
	gone, none, out := &OurArtist{ArtistID: 4, Name: "Gone", MBID: "gone"}, &OurArtist{ArtistID: 5, Name: "SUN"}, &OurArtist{ArtistID: 6, Name: "Out", MBID: "out"}
	current := map[string]string{"sun": "sun", "old-moon": "moon", "moon": "moon", "out": "out"}
	ids := NewArtistIDs([]*OurArtist{sun, moon, luna, gone, none, out}, current, map[uint][]string{6: {"wrong act"}, 9: {"joined"}})

	doubts := func(of map[IDDoubt]string) []IDDoubt {
		found := []IDDoubt{}
		for doubt := range of {
			found = append(found, doubt)
		}
		slices.Sort(found)
		return found
	}
	for a, want := range map[*OurArtist][]IDDoubt{sun: {}, moon: {SharedID}, luna: {SharedID}, gone: {UnknownID}, none: {NoID}, out: {Excluded}} {
		assert.Equal(t, want, doubts(ids.Doubts(a)), a.Name)
	}
	for a, want := range map[*OurArtist][]IDDoubt{sun: {}, moon: {SharedID}, gone: {}, none: {}, out: {Excluded}} {
		assert.Equal(t, want, doubts(ids.WrongAct(a)), a.Name)
	}
	assert.Equal(t, "the id of artist 2, Moon, is also on artist 3, Luna", ids.Doubts(moon)[SharedID], "an old id and the current one are one id")
	assert.Equal(t, []*OurArtist{moon, luna}, ids.Holders("moon"))
	assert.Equal(t, 1, ids.Unknown)
	assert.Equal(t, []uint{9}, ids.ExcludedGone)

	assert.Equal(t, []*OurArtist{none}, ids.Named(mbdump.CreditedArtist{Name: "Sun", CreditedAs: "The Sun"}), "one with a safe id is not told by the name")
	assert.Empty(t, ids.OtherWithName(sun, mbdump.CreditedArtist{Name: "Sun", CreditedAs: "Sun"}))
	sol := &OurArtist{ArtistID: 7, Name: "Sol", MBID: "sun"}
	assert.Equal(t, "artist 7, Sol, does not have the credited name, and artist 1, Sun and artist 5, SUN does", ids.OtherWithName(sol, mbdump.CreditedArtist{Name: "Sun", CreditedAs: "Sun"}))
}
