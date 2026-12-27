package catalog

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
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

// mbLastAnswer is one definite MusicBrainz answer the pass got for an artist:
// the id it asked about and when the answer arrived. The pass records its
// answers only once it has saved its links, so a row in
// musicbrainz_artist_rels_last_answers means both.
type mbLastAnswer struct {
	ArtistID            uint
	MusicBrainzArtistID string
	AnsweredAt          time.Time
}

// lastAnswerTimes returns when each artist's last answer for its current id
// arrived.
func lastAnswerTimes(db *gorm.DB) (map[uint]time.Time, error) {
	var rows []mbLastAnswer
	if err := db.Raw(`
		SELECT l.artist_id, l.answered_at
		FROM musicbrainz_artist_rels_last_answers l
		JOIN artists a ON a.id = l.artist_id AND a.musicbrainz_artist_id = l.musicbrainz_artist_id`).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("read last musicbrainz answers: %w", err)
	}
	times := make(map[uint]time.Time, len(rows))
	for _, r := range rows {
		times[r.ArtistID] = r.AnsweredAt.UTC()
	}
	return times, nil
}

// lastAnswersPerStatement bounds one statement at 3 parameters a row, far
// under Postgres's 65535-parameter limit.
const lastAnswersPerStatement = 500

// recordLastAnswers stores each answer as its artist's last answer, replacing
// any earlier one, lastAnswersPerStatement rows per statement. A row is
// written only for an artist that still exists with the id the answer was
// for, since any other answer would never count. Each artist appears at most
// once in answers: ON CONFLICT DO UPDATE cannot touch one row twice in a
// statement. The writes take no context, like the pass's other writes. It
// returns how many answers were in statements that failed, and the first
// failure.
func (s *ArtistRelationshipService) recordLastAnswers(answers []mbLastAnswer) (notRecorded int, firstErr error) {
	for start := 0; start < len(answers); start += lastAnswersPerStatement {
		batch := answers[start:min(start+lastAnswersPerStatement, len(answers))]
		rows := make([]string, len(batch))
		args := make([]interface{}, 0, 3*len(batch))
		for i, a := range batch {
			rows[i] = "(CAST(? AS BIGINT), CAST(? AS TEXT), CAST(? AS TIMESTAMPTZ))"
			args = append(args, a.ArtistID, a.MusicBrainzArtistID, a.AnsweredAt)
		}
		err := s.db.Exec(`
			INSERT INTO musicbrainz_artist_rels_last_answers (artist_id, musicbrainz_artist_id, answered_at)
			SELECT a.id, a.musicbrainz_artist_id, v.answered_at
			FROM (VALUES `+strings.Join(rows, ", ")+`) AS v (artist_id, musicbrainz_artist_id, answered_at)
			JOIN artists a ON a.id = v.artist_id AND a.musicbrainz_artist_id = v.musicbrainz_artist_id
			ON CONFLICT (artist_id) DO UPDATE
			SET musicbrainz_artist_id = EXCLUDED.musicbrainz_artist_id,
			    answered_at = EXCLUDED.answered_at`, args...).Error
		if err != nil {
			notRecorded += len(batch)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return notRecorded, firstErr
}
