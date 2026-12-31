package main

import (
	"fmt"
	"slices"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-credits/credits"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// ourArtist is one artist of ours, by pointer: its place in a map is its identity.
type ourArtist = credits.Artist

// ourAlbum is one release of ours with the artists it credits.
type ourAlbum struct {
	credits.Album
	credited []ourCredit
}

type ourCredit struct {
	artist *ourArtist
	roles  []string
}

var (
	artistsSQL = `
WITH upcoming AS (` + mbtool.UpcomingSQL("TRUE") + `)
SELECT a.id AS artist_id, a.name, coalesce(a.slug, '') AS slug, u.next_show, coalesce(a.musicbrainz_artist_id, '') AS mb_id
FROM artists a LEFT JOIN upcoming u ON u.id = a.id
ORDER BY u.next_show NULLS LAST, a.id`

	albumsSQL = `
SELECT r.id AS release_id, r.title, coalesce(r.slug, '') AS slug, r.release_type AS type, r.musicbrainz_release_group_id AS release_group_id
FROM releases r
WHERE btrim(coalesce(r.musicbrainz_release_group_id, '')) <> ''
ORDER BY r.id`

	creditsSQL = `
SELECT ar.release_id, ar.artist_id, ar.role
FROM artist_releases ar JOIN releases r ON r.id = ar.release_id
WHERE btrim(coalesce(r.musicbrainz_release_group_id, '')) <> ''
ORDER BY ar.release_id, ar.position, ar.artist_id, ar.role`
)

// loadOurs reads every artist, in the order of the report, and every release
// with a release group id, by id, from one state of the database.
func loadOurs(database *gorm.DB) ([]*ourArtist, []*ourAlbum, error) {
	var artistRows []credits.Artist
	var albumRows []credits.Album
	var creditRows []struct {
		ReleaseID, ArtistID uint
		Role                string
	}
	if err := mbtool.ReadOnlySnapshot(database, func(tx *gorm.DB) error {
		for sql, into := range map[string]any{artistsSQL: &artistRows, albumsSQL: &albumRows, creditsSQL: &creditRows} {
			if err := tx.Raw(sql).Scan(into).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, nil, fmt.Errorf("reading our artists and albums: %w", err)
	}

	artists, artistByID := make([]*ourArtist, len(artistRows)), map[uint]*ourArtist{}
	for i := range artistRows {
		a := &artistRows[i]
		if a.NextShow != nil {
			at := a.NextShow.UTC()
			a.NextShow = &at
		}
		a.MBID = mbdump.IDKey(a.MBID)
		artists[i], artistByID[a.ArtistID] = a, a
	}
	albums, albumByID := make([]*ourAlbum, len(albumRows)), map[uint]*ourAlbum{}
	for i, r := range albumRows {
		r.ReleaseGroupID = mbdump.IDKey(r.ReleaseGroupID)
		albums[i] = &ourAlbum{Album: r}
		albumByID[r.ReleaseID] = albums[i]
	}
	for _, r := range creditRows {
		album, artist := albumByID[r.ReleaseID], artistByID[r.ArtistID]
		at := slices.IndexFunc(album.credited, func(c ourCredit) bool { return c.artist == artist })
		if at < 0 {
			at = len(album.credited)
			album.credited = append(album.credited, ourCredit{artist: artist})
		}
		album.credited[at].roles = append(album.credited[at].roles, r.Role)
	}
	return artists, albums, nil
}
