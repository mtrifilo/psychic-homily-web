package catalog

import (
	"fmt"
	"time"
)

// mbArtistRow is one artist the MusicBrainz artist-rels pass can look up.
type mbArtistRow struct {
	ID                  uint   `gorm:"column:id"`
	MusicBrainzArtistID string `gorm:"column:musicbrainz_artist_id"`
}

// listArtistsInLookupOrder returns every artist with a MusicBrainz id in the
// order the pass looks them up: first the artists with no last answer for
// their current id, by id; then the oldest last answer first; then by id.
//
// A last answer counts only for the id it was made with, so an artist whose
// id changed since its answer sorts with the never-answered ones. That keeps
// every other writer of musicbrainz_artist_id free of this table.
func (s *ArtistRelationshipService) listArtistsInLookupOrder() ([]mbArtistRow, error) {
	var rows []mbArtistRow
	err := s.db.Raw(`
		SELECT a.id, a.musicbrainz_artist_id
		FROM artists a
		LEFT JOIN musicbrainz_artist_rels_last_answers l
		  ON l.artist_id = a.id AND l.musicbrainz_artist_id = a.musicbrainz_artist_id
		WHERE a.musicbrainz_artist_id IS NOT NULL AND a.musicbrainz_artist_id <> ''
		ORDER BY l.answered_at ASC NULLS FIRST, a.id ASC`).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list artists with mbid: %w", err)
	}
	return rows, nil
}

// upsertLastAnswer stores answeredAt as the artist's last answer for mbid,
// replacing any earlier one. It writes nothing when the artist is gone or its
// MusicBrainz id is no longer mbid, since such an answer would never count.
// It is one single-row upsert on the primary key and takes no context, like
// the pass's other writes.
func (s *ArtistRelationshipService) upsertLastAnswer(artistID uint, mbid string, answeredAt time.Time) error {
	return s.db.Exec(`
		INSERT INTO musicbrainz_artist_rels_last_answers (artist_id, musicbrainz_artist_id, answered_at)
		SELECT id, musicbrainz_artist_id, ? FROM artists
		WHERE id = ? AND musicbrainz_artist_id = ?
		ON CONFLICT (artist_id) DO UPDATE
		SET musicbrainz_artist_id = EXCLUDED.musicbrainz_artist_id,
		    answered_at = EXCLUDED.answered_at`,
		answeredAt, artistID, mbid).Error
}
