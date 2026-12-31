package albums

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/schema"

	"psychic-homily-backend/internal/services/mbtool"
)

// ReadOurs scans into Release. For a field that gorm cannot store it logs an error
// and scans the rest.
func TestReleaseCanBeScanned(t *testing.T) {
	_, err := schema.Parse(&Release{}, &sync.Map{}, schema.NamingStrategy{})
	require.NoError(t, err)
}

func TestShelf(t *testing.T) {
	sun, twin, moon := &mbtool.OurArtist{ArtistID: 1, Name: "The Sun"}, &mbtool.OurArtist{ArtistID: 2, Name: "The Sün"}, &mbtool.OurArtist{ArtistID: 3, Name: "Moon"}
	release := func(id uint, title, current string, by ...*mbtool.OurArtist) *OurRelease {
		return &OurRelease{Release: Release{ReleaseID: id, Title: title, ReleaseGroupID: current}, Current: current, By: by}
	}
	shelf := NewShelf([]*OurRelease{
		release(1, "Kite", "", sun), release(2, "Kite: The Lost Tapes", "", twin), release(3, "Kite (Deluxe)", "other", sun, moon), release(4, "Kite", "own", sun),
		release(5, "Kite", "", moon), release(6, "Kite", ""), release(7, "Kites", ""), release(8, "Kites", "other", sun), release(9, "The Sun: Kite", "", sun),
	})
	ids := func(list []Release) []uint {
		out := []uint{}
		for _, r := range list {
			out = append(out, r.ReleaseID)
		}
		return out
	}
	possible, same := shelf.Find("Kite", "own", []*mbtool.OurArtist{sun}, nil)
	assert.ElementsMatch(t, []uint{1, 2, 6, 9}, ids(possible), "without an id: nearly the title by the artist or one named alike, and the title by nobody")
	assert.ElementsMatch(t, []uint{3}, ids(same))
	assert.Equal(t, []string{"The Sun", "Moon"}, same[0].Artists)

	possible, _ = shelf.Find("Kite", "own", nil, []string{"MOON"})
	assert.ElementsMatch(t, []uint{5, 6}, ids(possible), "by the name alone")
}
