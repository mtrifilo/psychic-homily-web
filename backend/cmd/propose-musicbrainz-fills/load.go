package main

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/decide"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

var artistsSQL = `
WITH upcoming AS (` + mbtool.UpcomingSQL(mbtool.HasIDSQL) + `)
SELECT a.id, a.name, coalesce(a.slug, '') AS slug, u.next_show, coalesce(a.musicbrainz_artist_id, '') AS mbid,
       btrim(coalesce(a.city, '')) AS city, btrim(coalesce(a.state, '')) AS state, btrim(coalesce(a.country, '')) AS country,
       a.website, a.bandcamp, a.spotify, a.instagram, a.facebook, a.twitter, a.youtube, a.soundcloud
FROM artists a LEFT JOIN upcoming u ON u.id = a.id
ORDER BY u.next_show NULLS LAST, a.id`

// loadArtists reads every artist: those with an id and an upcoming show, the
// soonest first, then the rest by id.
func loadArtists(database *gorm.DB) ([]*decide.Artist, error) {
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
	artists := make([]*decide.Artist, len(rows))
	for i, r := range rows {
		if r.NextShow != nil {
			at := r.NextShow.UTC()
			r.NextShow = &at
		}
		artists[i] = &decide.Artist{ID: r.ID, Name: r.Name, Slug: r.Slug, NextShow: r.NextShow, MBID: mbdump.IDKey(r.MBID),
			Home: r.Home, Links: mbtool.LinkColumns(r.Social)}
	}
	return artists, nil
}
