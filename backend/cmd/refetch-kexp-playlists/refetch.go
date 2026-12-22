package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
)

// candidate is one episode the step re-fetches.
type candidate struct {
	EpisodeID         uint
	ShowID            uint
	ShowName          string
	ExternalID        string
	AirDate           string
	EndsAt            time.Time
	PlaylistFetchedAt time.Time
	PlayCount         int
}

// listCandidates returns the complete KEXP episodes whose last playlist fetch
// ran inside [since, until) and before the episode's settle tail ended, and
// whose tail has passed at now, oldest settle first.
func listCandidates(database *gorm.DB, since, until, now time.Time) ([]candidate, error) {
	tailSeconds := int64(catalogm.RadioPlaylistSettleTail / time.Second)
	var rows []candidate
	err := database.Raw(`
		SELECT e.id AS episode_id, e.show_id, sh.name AS show_name, e.external_id,
		       e.air_date::text AS air_date, e.ends_at, e.playlist_fetched_at, e.play_count
		FROM radio_episodes e
		JOIN radio_shows sh ON sh.id = e.show_id
		JOIN radio_stations st ON st.id = sh.station_id
		WHERE st.playlist_source = ?
		  AND e.playlist_state = ?
		  AND e.external_id IS NOT NULL AND e.external_id <> ''
		  AND e.ends_at IS NOT NULL
		  AND e.playlist_fetched_at >= ? AND e.playlist_fetched_at < ?
		  AND e.playlist_fetched_at < e.ends_at + make_interval(secs => ?)
		  AND e.ends_at + make_interval(secs => ?) <= ?
		ORDER BY e.playlist_fetched_at, e.id`,
		catalogm.PlaylistSourceKEXP, catalogm.RadioPlaylistStateComplete,
		since, until, tailSeconds, tailSeconds, now,
	).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("listing episodes: %w", err)
	}
	return rows, nil
}

// runStats are the counts a run prints at the end.
type runStats struct {
	Listed     int
	Refetched  int
	NoPlays    int
	PlaysAdded int
}

// run lists the episodes and, with opts.confirm, re-fetches each once through
// provider. now is the run's time: the default end of the window, the instant
// each episode's tail must have passed, and the playlist_fetched_at stamp. A
// dry run never touches provider and writes nothing.
func run(database *gorm.DB, provider catalog.RadioPlaylistProvider, opts options, now time.Time, w io.Writer) error {
	until := opts.until
	if until.IsZero() {
		until = now
	}
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }

	candidates, err := listCandidates(database, opts.since, until, now)
	if err != nil {
		return err
	}
	p("Window: playlists settled in [%s, %s); settle tail %s\n", opts.since.Format(time.RFC3339), until.Format(time.RFC3339), catalogm.RadioPlaylistSettleTail)
	p("Episodes listed: %d\n\n", len(candidates))
	for _, c := range candidates {
		p("  episode %d  broadcast %s  %s  %q  ended %s  settled %s (%s after the end)  plays %d\n",
			c.EpisodeID, c.ExternalID, c.AirDate, c.ShowName, c.EndsAt.UTC().Format(time.RFC3339),
			c.PlaylistFetchedAt.UTC().Format(time.RFC3339), c.PlaylistFetchedAt.Sub(c.EndsAt).Round(time.Second), c.PlayCount)
	}

	if !opts.confirm {
		p("\nDRY RUN: nothing was fetched and nothing was written. Re-run with --confirm to re-fetch each listed episode once.\n")
		return nil
	}
	if provider == nil {
		return errors.New("--confirm needs a provider")
	}

	p("\n=== Re-fetch ===\n")
	svc := catalog.NewRadioService(database)
	stats := runStats{Listed: len(candidates)}
	var stopErr error
	for _, c := range candidates {
		res, err := svc.ImportEpisodePlaylistWith(provider, c.ShowID, c.ExternalID)
		if err != nil {
			stopErr = fmt.Errorf("episode %d (broadcast %s): %w", c.EpisodeID, c.ExternalID, err)
			break
		}
		if res.PlaysImported == 0 {
			stats.NoPlays++
			p("  episode %d  broadcast %s  the provider returned no plays; nothing added, left listed for a later run\n", c.EpisodeID, c.ExternalID)
			continue
		}
		playCount, err := recordRefetch(database, c.EpisodeID, now)
		if err != nil {
			stopErr = fmt.Errorf("episode %d (broadcast %s): plays added (%d), but recording the re-fetch failed: %w",
				c.EpisodeID, c.ExternalID, res.PlaysCreated, err)
			stats.PlaysAdded += res.PlaysCreated
			break
		}
		stats.Refetched++
		stats.PlaysAdded += res.PlaysCreated
		p("  episode %d  broadcast %s  fetched %d plays, added %d  play_count %d -> %d\n",
			c.EpisodeID, c.ExternalID, res.PlaysImported, res.PlaysCreated, c.PlayCount, playCount)
	}

	p("\n=== Result ===\n")
	p("Episodes listed:                       %d\n", stats.Listed)
	p("Episodes re-fetched:                   %d\n", stats.Refetched)
	p("Episodes whose fetch returned no plays: %d\n", stats.NoPlays)
	p("Plays added:                           %d\n", stats.PlaysAdded)
	if stopErr != nil {
		p("\nSTOPPED: %v\nThe episodes above are done; running the same command again goes on with the rest.\n", stopErr)
		return stopErr
	}
	if stats.PlaysAdded > 0 {
		p("\nStill stale until their own jobs next run: derived tracks (radio tracks rebuild) and radio co-play between artists (affinity cycle).\n")
	}
	return nil
}

// recordRefetch raises the episode's play_count to at least its stored row
// count and stamps playlist_fetched_at with now, which is past the episode's
// tail, so the episode is not listed again. playlist_state stays 'complete'.
// It returns the play_count written.
func recordRefetch(database *gorm.DB, episodeID uint, now time.Time) (int, error) {
	var playCount int
	res := database.Raw(`
		UPDATE radio_episodes
		SET play_count = GREATEST(play_count, (SELECT COUNT(*) FROM radio_plays p WHERE p.episode_id = radio_episodes.id)),
		    playlist_fetched_at = ?,
		    updated_at = NOW()
		WHERE id = ?
		RETURNING play_count`, now, episodeID).Scan(&playCount)
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected == 0 {
		return 0, errors.New("the episode row is gone")
	}
	return playCount, nil
}
