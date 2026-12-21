package main

import (
	"database/sql"
	"fmt"
	"sort"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// snapshot is the stored state the plan is computed from: every copy of every
// KEXP play stored under more than one episode, and the episodes holding them.
type snapshot struct {
	// Plays holds each doubled play's copies, ordered by station then play id.
	Plays    [][]playCopy
	Episodes map[uint]episodeInfo
}

// doubledKEXPPlaysSQL selects every row of a play stored more than once on one
// KEXP station. Rows with no provider_play_id (or a blank one) are never in
// scope, and neither is any other station's row.
const doubledKEXPPlaysSQL = `
WITH kexp_rows AS (
	SELECT p.id, p.episode_id, sh.station_id, p.provider_play_id, p.air_timestamp,
	       p.artist_id, p.release_id, p.label_id, p.match_state, p.release_link_source,
	       p.musicbrainz_recording_id, p.musicbrainz_artist_id, p.musicbrainz_release_id
	FROM radio_plays p
	JOIN radio_episodes e ON e.id = p.episode_id
	JOIN radio_shows sh ON sh.id = e.show_id
	JOIN radio_stations st ON st.id = sh.station_id
	WHERE st.playlist_source = ?
	  AND p.provider_play_id IS NOT NULL
	  AND btrim(p.provider_play_id) <> ''
),
doubled AS (
	SELECT station_id, provider_play_id
	FROM kexp_rows
	GROUP BY station_id, provider_play_id
	HAVING COUNT(*) > 1
)
SELECT r.*
FROM kexp_rows r
JOIN doubled d ON d.station_id = r.station_id AND d.provider_play_id = r.provider_play_id
ORDER BY r.station_id, r.provider_play_id, r.id`

type copyRow struct {
	ID                     uint
	EpisodeID              uint
	StationID              uint
	ProviderPlayID         string
	AirTimestamp           *time.Time
	ArtistID               *uint
	ReleaseID              *uint
	LabelID                *uint
	MatchState             string
	ReleaseLinkSource      *string
	MusicbrainzRecordingID *string
	MusicbrainzArtistID    *string
	MusicbrainzReleaseID   *string
}

type episodeRow struct {
	ID            uint
	ExternalID    *string
	StartsAt      *time.Time
	PlaylistState string
	ShowName      string
	AirDate       string
	RowsBefore    int
}

// loadSnapshot reads the doubled plays and their episodes in one read-only
// transaction, so the server refuses any write and both reads see one
// snapshot.
func loadSnapshot(database *gorm.DB) (*snapshot, error) {
	var copies []copyRow
	var episodes []episodeRow
	err := database.Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(doubledKEXPPlaysSQL, catalogm.PlaylistSourceKEXP).Scan(&copies).Error; err != nil {
			return fmt.Errorf("reading doubled KEXP plays: %w", err)
		}
		ids := episodeIDs(copies)
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Raw(`
			SELECT e.id, e.external_id, e.starts_at, e.playlist_state, sh.name AS show_name,
			       to_char(e.air_date, 'YYYY-MM-DD') AS air_date,
			       (SELECT COUNT(*) FROM radio_plays p WHERE p.episode_id = e.id) AS rows_before
			FROM radio_episodes e
			JOIN radio_shows sh ON sh.id = e.show_id
			WHERE e.id = ANY(?)
			ORDER BY e.id`, pq.Array(ids)).Scan(&episodes).Error; err != nil {
			return fmt.Errorf("reading episodes: %w", err)
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}

	snap := &snapshot{Episodes: make(map[uint]episodeInfo, len(episodes))}
	for _, e := range episodes {
		ext := ""
		if e.ExternalID != nil {
			ext = *e.ExternalID
		}
		snap.Episodes[e.ID] = episodeInfo{
			ID: e.ID, ExternalID: ext, StartsAt: e.StartsAt, PlaylistState: e.PlaylistState,
			ShowName: e.ShowName, AirDate: e.AirDate, RowsBefore: e.RowsBefore,
		}
	}

	var current []playCopy
	for _, r := range copies {
		c := playCopy{
			RowID: r.ID, EpisodeID: r.EpisodeID, StationID: r.StationID, PlayID: r.ProviderPlayID,
			AiredAt: r.AirTimestamp, ArtistID: r.ArtistID, ReleaseID: r.ReleaseID, LabelID: r.LabelID,
			MatchState: r.MatchState, ReleaseLinkSource: r.ReleaseLinkSource,
			MBRecordingID: r.MusicbrainzRecordingID, MBArtistID: r.MusicbrainzArtistID, MBReleaseID: r.MusicbrainzReleaseID,
		}
		if len(current) > 0 && (current[0].StationID != c.StationID || current[0].PlayID != c.PlayID) {
			snap.Plays = append(snap.Plays, current)
			current = nil
		}
		current = append(current, c)
	}
	if len(current) > 0 {
		snap.Plays = append(snap.Plays, current)
	}
	return snap, nil
}

func episodeIDs(copies []copyRow) []int64 {
	seen := map[uint]bool{}
	var ids []int64
	for _, c := range copies {
		if !seen[c.EpisodeID] {
			seen[c.EpisodeID] = true
			ids = append(ids, int64(c.EpisodeID))
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
