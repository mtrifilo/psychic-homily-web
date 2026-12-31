package mbtool

import (
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/mbdump"
)

// OurArtist is one artist of ours as a report names it.
type OurArtist struct {
	ArtistID uint       `json:"artist_id"`
	Name     string     `json:"name"`
	Slug     string     `json:"slug"`
	NextShow *time.Time `json:"next_show"`
	// MBID is the stored MusicBrainz id in lower case, which can be an old one, and
	// is empty without one. A proposal holds only as long as the artist has it.
	MBID string `json:"musicbrainz_id"`
}

var ourArtistsSQL = `
WITH upcoming AS (` + UpcomingSQL("TRUE") + `)
SELECT a.id AS artist_id, a.name, coalesce(a.slug, '') AS slug, u.next_show, coalesce(a.musicbrainz_artist_id, '') AS mb_id
FROM artists a LEFT JOIN upcoming u ON u.id = a.id
ORDER BY u.next_show NULLS LAST, a.id`

// ReadOurArtists reads every artist: those with an upcoming show, the soonest
// first, then the others by id.
func ReadOurArtists(tx *gorm.DB) ([]*OurArtist, error) {
	var artists []*OurArtist
	if err := tx.Raw(ourArtistsSQL).Scan(&artists).Error; err != nil {
		return nil, err
	}
	for _, a := range artists {
		if a.NextShow != nil {
			at := a.NextShow.UTC()
			a.NextShow = &at
		}
		a.MBID = mbdump.IDKey(a.MBID)
	}
	return artists, nil
}
