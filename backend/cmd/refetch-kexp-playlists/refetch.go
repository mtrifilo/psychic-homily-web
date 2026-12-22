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
	StationID         uint
	ShowName          string
	ExternalID        string
	AirDate           string
	EndsAt            time.Time
	PlaylistFetchedAt time.Time
	PlayCount         int
}

// settledInsideTailSQL selects the complete KEXP episodes whose last playlist
// fetch ran inside [since, until) and before the episode's settle tail ended.
// Its arguments are the station source, the state, since, until and the tail in
// seconds.
const settledInsideTailSQL = `
		FROM radio_episodes e
		JOIN radio_shows sh ON sh.id = e.show_id
		JOIN radio_stations st ON st.id = sh.station_id
		WHERE st.playlist_source = ?
		  AND e.playlist_state = ?
		  AND e.external_id IS NOT NULL AND e.external_id <> ''
		  AND e.ends_at IS NOT NULL
		  AND e.playlist_fetched_at >= ? AND e.playlist_fetched_at < ?
		  AND e.playlist_fetched_at < e.ends_at + make_interval(secs => ?)`

func settledInsideTailArgs(since, until time.Time) []any {
	return []any{catalogm.PlaylistSourceKEXP, catalogm.RadioPlaylistStateComplete, since, until,
		int64(catalogm.RadioPlaylistSettleTail / time.Second)}
}

// listCandidates returns the episodes settledInsideTailSQL selects whose tail
// has passed at now, oldest settle first.
func listCandidates(database *gorm.DB, since, until, now time.Time) ([]candidate, error) {
	var rows []candidate
	args := append(settledInsideTailArgs(since, until), int64(catalogm.RadioPlaylistSettleTail/time.Second), now)
	err := database.Raw(`
		SELECT e.id AS episode_id, e.show_id, st.id AS station_id, sh.name AS show_name, e.external_id,
		       e.air_date::text AS air_date, e.ends_at, e.playlist_fetched_at, e.play_count`+
		settledInsideTailSQL+`
		  AND e.ends_at + make_interval(secs => ?) <= ?
		ORDER BY e.playlist_fetched_at, e.id`, args...).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("listing episodes: %w", err)
	}
	return rows, nil
}

// tailStillRunning counts the episodes settledInsideTailSQL selects whose tail
// has not passed at now, which a run at now cannot list yet, and returns the
// instant the last of those tails ends.
func tailStillRunning(database *gorm.DB, since, until, now time.Time) (int, *time.Time, error) {
	var out struct {
		Count   int
		LastEnd *time.Time
	}
	args := append(settledInsideTailArgs(since, until), int64(catalogm.RadioPlaylistSettleTail/time.Second), now)
	err := database.Raw(`
		SELECT COUNT(*) AS count, MAX(e.ends_at) AS last_end`+
		settledInsideTailSQL+`
		  AND e.ends_at + make_interval(secs => ?) > ?`, args...).Scan(&out).Error
	if err != nil {
		return 0, nil, fmt.Errorf("counting episodes whose tail is still running: %w", err)
	}
	if out.LastEnd != nil {
		end := out.LastEnd.Add(catalogm.RadioPlaylistSettleTail)
		out.LastEnd = &end
	}
	return out.Count, out.LastEnd, nil
}

// runStats are the counts a run prints at the end.
type runStats struct {
	Listed             int
	Refetched          int
	NoPlays            int
	PlaysAdded         int
	HeldElsewhere      int
	MatchPersistErrors int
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
	running, lastTailEnd, err := tailStillRunning(database, opts.since, until, now)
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
	if running > 0 {
		p("\nNOT LISTED YET: %d episode(s) in the window settled inside a tail that has not ended. Run again at or after %s to include them.\n",
			running, lastTailEnd.UTC().Format(time.RFC3339))
	}

	if !opts.confirm {
		p("\nDRY RUN: nothing was fetched and nothing was written. To re-fetch each listed episode once, re-run with --confirm --expect %d.\n", len(candidates))
		return nil
	}
	if len(candidates) != opts.expect {
		return fmt.Errorf("--expect %d, but this run lists %d episodes; dry-run again and confirm the list it prints", opts.expect, len(candidates))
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
		stats.MatchPersistErrors += res.MatchPersistErrors
		if res.PlaysImported == 0 {
			stats.NoPlays++
			p("  episode %d  broadcast %s  the answer held no storable plays (dropped %d); nothing added, left listed for a later run\n",
				c.EpisodeID, c.ExternalID, res.DroppedPlays)
			continue
		}
		heldElsewhere, err := playsHeldElsewhere(database, c)
		if err != nil {
			stopErr = fmt.Errorf("episode %d (broadcast %s): plays added (%d), but checking them against other episodes failed: %w",
				c.EpisodeID, c.ExternalID, res.PlaysCreated, err)
			stats.PlaysAdded += res.PlaysCreated
			break
		}
		playCount, err := recordRefetch(database, c.EpisodeID, now)
		if err != nil {
			stopErr = fmt.Errorf("episode %d (broadcast %s): plays added (%d), but recording the re-fetch failed: %w",
				c.EpisodeID, c.ExternalID, res.PlaysCreated, err)
			stats.PlaysAdded += res.PlaysCreated
			stats.HeldElsewhere += heldElsewhere
			break
		}
		stats.Refetched++
		stats.PlaysAdded += res.PlaysCreated
		stats.HeldElsewhere += heldElsewhere
		p("  episode %d  broadcast %s  fetched %d plays, added %d  play_count %d -> %d  also stored under another episode %d  dropped %d  truncated %d  match errors %d\n",
			c.EpisodeID, c.ExternalID, res.PlaysImported, res.PlaysCreated, c.PlayCount, playCount, heldElsewhere,
			res.DroppedPlays, res.TruncatedPlays, res.MatchPersistErrors)
	}

	p("\n=== Result ===\n")
	p("Episodes listed:                        %d\n", stats.Listed)
	p("Episodes re-fetched:                    %d\n", stats.Refetched)
	p("Episodes whose answer held no plays:    %d\n", stats.NoPlays)
	p("Plays added:                            %d\n", stats.PlaysAdded)
	p("Plays also stored under another episode on the station: %d\n", stats.HeldElsewhere)
	p("Match persist errors:                   %d\n", stats.MatchPersistErrors)
	if stats.HeldElsewhere > 0 {
		p("\nSome re-fetched episodes hold plays that another episode on the same station also holds (possibly a copy cmd/dedup-kexp-plays removed and the re-fetch put back). " +
			"Run its plan step to review them; it leaves a play alone while any holder started less than 24 hours earlier, so plan again once they are older.\n")
	}
	if stopErr != nil {
		p("\nSTOPPED: %v\nThe episodes re-fetched above are done and a later run no longer lists them (one whose answer held no plays stays listed). Dry-run again and confirm with the count it prints to go on with the rest.\n", stopErr)
		return stopErr
	}
	if stats.PlaysAdded > 0 {
		p("\nStill stale until their own jobs next run: derived tracks (radio tracks rebuild) and radio co-play between artists (affinity cycle).\n")
	}
	return nil
}

// playsHeldElsewhere counts c's stored plays whose provider play id is also
// stored under another episode on c's station. It counts every stored play,
// not only those the re-fetch added, so a run that stops after the import
// still reports them on the next run's episodes or in a dedup plan.
func playsHeldElsewhere(database *gorm.DB, c candidate) (int, error) {
	var n int
	err := database.Raw(`
		SELECT COUNT(*)
		FROM radio_plays p
		WHERE p.episode_id = ? AND btrim(COALESCE(p.provider_play_id, '')) <> ''
		  AND EXISTS (
		    SELECT 1 FROM radio_plays o
		    JOIN radio_episodes oe ON oe.id = o.episode_id
		    JOIN radio_shows os ON os.id = oe.show_id
		    WHERE o.provider_play_id = p.provider_play_id AND o.episode_id <> p.episode_id AND os.station_id = ?)`,
		c.EpisodeID, c.StationID).Scan(&n).Error
	return n, err
}

// recordRefetch raises the episode's play_count to at least its stored row
// count and stamps playlist_fetched_at with fetchedAt, the run's time, which is
// past the episode's tail, so the episode is not listed again. playlist_state stays
// 'complete'. It returns the play_count written.
func recordRefetch(database *gorm.DB, episodeID uint, fetchedAt time.Time) (int, error) {
	var playCount int
	res := database.Raw(`
		UPDATE radio_episodes
		SET play_count = GREATEST(play_count, (SELECT COUNT(*) FROM radio_plays p WHERE p.episode_id = radio_episodes.id)),
		    playlist_fetched_at = ?,
		    updated_at = NOW()
		WHERE id = ?
		RETURNING play_count`, fetchedAt, episodeID).Scan(&playCount)
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected == 0 {
		return 0, errors.New("the episode row is gone")
	}
	return playCount, nil
}
