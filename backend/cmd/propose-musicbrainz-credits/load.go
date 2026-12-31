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

const (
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
	var artists []*ourArtist
	var albumRows []credits.Album
	var creditRows []struct {
		ReleaseID, ArtistID uint
		Role                string
	}
	if err := mbtool.ReadOnlySnapshot(database, func(tx *gorm.DB) error {
		var err error
		if artists, err = mbtool.ReadOurArtists(tx); err != nil {
			return err
		}
		for sql, into := range map[string]any{albumsSQL: &albumRows, creditsSQL: &creditRows} {
			if err := tx.Raw(sql).Scan(into).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, nil, fmt.Errorf("reading our artists and albums: %w", err)
	}

	artistByID := map[uint]*ourArtist{}
	for _, a := range artists {
		artistByID[a.ArtistID] = a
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
