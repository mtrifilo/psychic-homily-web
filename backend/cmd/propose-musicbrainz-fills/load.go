package main

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbtool"
)

// ourArtist is one artist of ours. MBID is empty for one without a MusicBrainz
// id, which is read only for the links it holds.
type ourArtist struct {
	ID         uint
	Name, Slug string
	NextShow   *time.Time
	MBID       string
	Home       mbtool.Place
	Links      []mbtool.LinkColumn
}

var artistsSQL = `
WITH upcoming AS (` + mbtool.UpcomingSQL(mbtool.HasIDSQL) + `)
SELECT a.id, a.name, coalesce(a.slug, '') AS slug, u.next_show, coalesce(a.musicbrainz_artist_id, '') AS mbid,
       btrim(coalesce(a.city, '')) AS city, btrim(coalesce(a.state, '')) AS state, btrim(coalesce(a.country, '')) AS country,
       a.website, a.bandcamp, a.spotify, a.instagram, a.facebook, a.twitter, a.youtube, a.soundcloud
FROM artists a LEFT JOIN upcoming u ON u.id = a.id
ORDER BY u.next_show NULLS LAST, a.id`

// loadArtists reads every artist: those with an id and an upcoming show, the
// soonest first, then the rest by id. It refuses a session that could write.
func loadArtists(database *gorm.DB) ([]*ourArtist, error) {
	var session string
	if err := database.Raw(`SHOW default_transaction_read_only`).Scan(&session).Error; err != nil {
		return nil, fmt.Errorf("checking the session is read-only: %w", err)
	}
	if session != "on" {
		return nil, fmt.Errorf("the database session is not read-only; nothing was read")
	}
	var rows []struct {
		ID         uint
		Name, Slug string
		NextShow   *time.Time
		MBID       string          `gorm:"column:mbid"`
		Home       mbtool.Place    `gorm:"embedded"`
		Social     catalogm.Social `gorm:"embedded"`
	}
	if err := mbtool.ReadOnlySnapshot(database, func(tx *gorm.DB) error {
		return tx.Raw(artistsSQL).Scan(&rows).Error
	}); err != nil {
		return nil, fmt.Errorf("reading the artists: %w", err)
	}
	artists := make([]*ourArtist, len(rows))
	for i, r := range rows {
		if r.NextShow != nil {
			at := r.NextShow.UTC()
			r.NextShow = &at
		}
		artists[i] = &ourArtist{ID: r.ID, Name: r.Name, Slug: r.Slug, NextShow: r.NextShow, MBID: mbtool.IDKey(r.MBID),
			Home: r.Home, Links: mbtool.LinkColumns(r.Social)}
	}
	return artists, nil
}
