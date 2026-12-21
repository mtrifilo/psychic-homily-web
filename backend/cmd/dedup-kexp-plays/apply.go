package main

import (
	"fmt"
	"io"

	"github.com/lib/pq"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// applyStats counts what the apply step did. Only committed batches count.
type applyStats struct {
	BatchesCommitted int
	// PlaysChecked counts plays whose kept row passed its check, whether or
	// not any of their copies was still there to remove.
	PlaysChecked int
	RowsRemoved  int
	MovesApplied moveCounts

	// PlaysSkippedKeptChanged counts plays whose kept row is gone or no longer
	// the same play under the same episode on a KEXP station; none of their
	// rows is removed.
	PlaysSkippedKeptChanged int
	// PlaysSkippedMatchChanged counts plays whose match move no longer fits
	// the stored rows; none of their rows is removed.
	PlaysSkippedMatchChanged int
	// RowsSkippedGone counts planned removals whose row no longer exists.
	RowsSkippedGone int
	// RowsSkippedChanged counts planned removals whose row now holds another
	// play, sits under another episode, or is no longer a KEXP row.
	RowsSkippedChanged int
	// RowsSkippedWouldLoseMatch counts planned removals whose row carries a
	// link or MusicBrainz id the kept row does not.
	RowsSkippedWouldLoseMatch int
}

func (s *applyStats) add(o applyStats) {
	s.BatchesCommitted += o.BatchesCommitted
	s.PlaysChecked += o.PlaysChecked
	s.RowsRemoved += o.RowsRemoved
	s.MovesApplied.PlaysWithMove += o.MovesApplied.PlaysWithMove
	s.MovesApplied.Artist += o.MovesApplied.Artist
	s.MovesApplied.Release += o.MovesApplied.Release
	s.MovesApplied.Label += o.MovesApplied.Label
	s.MovesApplied.AdminSource += o.MovesApplied.AdminSource
	s.MovesApplied.KeptRowsWithMBFill += o.MovesApplied.KeptRowsWithMBFill
	s.MovesApplied.MBFills += o.MovesApplied.MBFills
	s.PlaysSkippedKeptChanged += o.PlaysSkippedKeptChanged
	s.PlaysSkippedMatchChanged += o.PlaysSkippedMatchChanged
	s.RowsSkippedGone += o.RowsSkippedGone
	s.RowsSkippedChanged += o.RowsSkippedChanged
	s.RowsSkippedWouldLoseMatch += o.RowsSkippedWouldLoseMatch
}

// storedRow is a planned row as it is stored now, locked for the transaction.
type storedRow struct {
	ID                     uint
	EpisodeID              uint
	ProviderPlayID         *string
	PlaylistSource         *string
	ArtistID               *uint
	ReleaseID              *uint
	LabelID                *uint
	MatchState             string
	ReleaseLinkSource      *string
	MusicbrainzRecordingID *string
	MusicbrainzArtistID    *string
	MusicbrainzReleaseID   *string
}

func (r storedRow) mb(column string) *string {
	switch column {
	case mbColumnRecording:
		return r.MusicbrainzRecordingID
	case mbColumnArtist:
		return r.MusicbrainzArtistID
	case mbColumnRelease:
		return r.MusicbrainzReleaseID
	}
	return nil
}

func (r *storedRow) setMB(column, value string) {
	v := value
	switch column {
	case mbColumnRecording:
		r.MusicbrainzRecordingID = &v
	case mbColumnArtist:
		r.MusicbrainzArtistID = &v
	case mbColumnRelease:
		r.MusicbrainzReleaseID = &v
	}
}

// isPlayOf reports whether the stored row is still the planned KEXP play
// under the planned episode.
func (r storedRow) isPlayOf(ref rowRef, playID string) bool {
	return r.EpisodeID == ref.EpisodeID &&
		r.ProviderPlayID != nil && *r.ProviderPlayID == playID && playID != "" &&
		r.PlaylistSource != nil && *r.PlaylistSource == catalogm.PlaylistSourceKEXP
}

// applyPlan removes the plan's rows in batches of batchSize plays, each batch
// in its own transaction. A failed batch rolls back and stops the run; the
// returned stats cover the batches committed before it.
func applyPlan(database *gorm.DB, plan *planFile, batchSize int, progress io.Writer) (applyStats, error) {
	var total applyStats
	for start := 0; start < len(plan.Plays); start += batchSize {
		end := min(start+batchSize, len(plan.Plays))
		var batch applyStats
		err := database.Transaction(func(tx *gorm.DB) error {
			batch = applyStats{}
			for _, p := range plan.Plays[start:end] {
				if err := applyPlay(tx, p, &batch); err != nil {
					return fmt.Errorf("play %q (kept row %d): %w", p.ProviderPlayID, p.Kept.RowID, err)
				}
			}
			return nil
		})
		if err != nil {
			return total, fmt.Errorf("batch of plays %d..%d rolled back: %w", start+1, end, err)
		}
		batch.BatchesCommitted = 1
		total.add(batch)
		_, _ = fmt.Fprintf(progress, "batch %d..%d of %d plays committed: %d rows removed so far\n", start+1, end, len(plan.Plays), total.RowsRemoved)
	}
	return total, nil
}

// applyPlay moves the planned match onto the kept row and removes the planned
// copies, after checking each row against what is stored now. The kept row is
// locked and verified before anything is removed, so a play never loses its
// last stored copy, and a copy is removed only when the kept row carries every
// link and MusicBrainz id the copy carries.
func applyPlay(tx *gorm.DB, p plannedPlay, stats *applyStats) error {
	ids := []int64{int64(p.Kept.RowID)}
	for _, r := range p.Removed {
		ids = append(ids, int64(r.RowID))
	}
	var rows []storedRow
	if err := tx.Raw(`
		SELECT p.id, p.episode_id, p.provider_play_id, st.playlist_source,
		       p.artist_id, p.release_id, p.label_id, p.match_state, p.release_link_source,
		       p.musicbrainz_recording_id, p.musicbrainz_artist_id, p.musicbrainz_release_id
		FROM radio_plays p
		JOIN radio_episodes e ON e.id = p.episode_id
		JOIN radio_shows sh ON sh.id = e.show_id
		JOIN radio_stations st ON st.id = sh.station_id
		WHERE p.id = ANY(?)
		ORDER BY p.id
		FOR UPDATE OF p`, pq.Array(ids)).Scan(&rows).Error; err != nil {
		return fmt.Errorf("locking rows: %w", err)
	}
	byID := make(map[uint]storedRow, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}

	kept, ok := byID[p.Kept.RowID]
	if !ok || !kept.isPlayOf(p.Kept, p.ProviderPlayID) {
		stats.PlaysSkippedKeptChanged++
		return nil
	}

	var candidates []storedRow
	for _, ref := range p.Removed {
		r, ok := byID[ref.RowID]
		switch {
		case !ok:
			stats.RowsSkippedGone++
		case !r.isPlayOf(ref, p.ProviderPlayID) || r.EpisodeID == kept.EpisodeID:
			stats.RowsSkippedChanged++
		default:
			candidates = append(candidates, r)
		}
	}

	updates, applied, ok := moveUpdates(p.MatchMove, &kept, candidates)
	if !ok {
		stats.PlaysSkippedMatchChanged++
		return nil
	}

	var removeIDs []int64
	for _, r := range candidates {
		if wouldLoseMatch(r, kept) {
			stats.RowsSkippedWouldLoseMatch++
			continue
		}
		removeIDs = append(removeIDs, int64(r.ID))
	}

	if len(updates) > 0 {
		res := tx.Model(&catalogm.RadioPlay{}).Where("id = ?", kept.ID).Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("moving match onto kept row: %w", res.Error)
		}
		if res.RowsAffected != 1 {
			return fmt.Errorf("moving match onto kept row: %d rows updated", res.RowsAffected)
		}
		stats.MovesApplied.PlaysWithMove++
		stats.MovesApplied.Artist += applied.Artist
		stats.MovesApplied.Release += applied.Release
		stats.MovesApplied.Label += applied.Label
		stats.MovesApplied.AdminSource += applied.AdminSource
		stats.MovesApplied.KeptRowsWithMBFill += applied.KeptRowsWithMBFill
		stats.MovesApplied.MBFills += applied.MBFills
	}

	if len(removeIDs) > 0 {
		res := tx.Exec(`DELETE FROM radio_plays WHERE id = ANY(?) AND provider_play_id = ? AND episode_id <> ?`,
			pq.Array(removeIDs), p.ProviderPlayID, kept.EpisodeID)
		if res.Error != nil {
			return fmt.Errorf("removing copies: %w", res.Error)
		}
		if int(res.RowsAffected) != len(removeIDs) {
			return fmt.Errorf("removing copies: %d rows removed, %d expected", res.RowsAffected, len(removeIDs))
		}
		stats.RowsRemoved += len(removeIDs)
	}
	stats.PlaysChecked++
	return nil
}

// moveUpdates turns the planned match move into the kept row's column updates
// and applies them to kept in memory.
//
// A group exists to keep the match of a copy about to be removed, so it moves
// only while its source row is still among the copies to remove and still
// carries the planned value; otherwise there is nothing to keep and the group
// is skipped (wouldLoseMatch then guards every copy that is removed). A group
// moves only into an empty target; a kept row already carrying the planned
// value needs nothing. ok is false when the kept row now carries a different
// non-empty artist, release or label than the plan moves: the play conflicts
// and is left alone.
func moveUpdates(m *matchMove, kept *storedRow, candidates []storedRow) (updates map[string]any, applied moveCounts, ok bool) {
	updates = map[string]any{}
	if m == nil {
		return updates, applied, true
	}
	carries := func(rowID uint, has func(storedRow) bool) bool {
		for _, r := range candidates {
			if r.ID == rowID {
				return has(r)
			}
		}
		return false
	}
	differs := func(target *uint, planned uint) bool { return target != nil && *target != planned }
	admin := catalogm.RadioPlayReleaseLinkSourceAdmin
	markAdmin := func() {
		updates["release_link_source"] = admin
		kept.ReleaseLinkSource = &admin
		applied.AdminSource++
	}

	if (m.Artist != nil && differs(kept.ArtistID, m.Artist.ArtistID)) ||
		(m.Release != nil && differs(kept.ReleaseID, m.Release.ReleaseID)) ||
		(m.AdminSource != nil && differs(kept.ReleaseID, m.AdminSource.ReleaseID)) ||
		(m.Label != nil && differs(kept.LabelID, m.Label.LabelID)) {
		return nil, applied, false
	}

	if a := m.Artist; a != nil && kept.ArtistID == nil &&
		carries(a.FromRowID, func(r storedRow) bool { return uintIs(r.ArtistID, a.ArtistID) && r.MatchState == a.MatchState }) {
		updates["artist_id"], updates["match_state"] = a.ArtistID, a.MatchState
		kept.ArtistID, kept.MatchState = &a.ArtistID, a.MatchState
		applied.Artist++
	}

	if r := m.Release; r != nil &&
		carries(r.FromRowID, func(s storedRow) bool {
			return uintIs(s.ReleaseID, r.ReleaseID) && stringPtrEqual(s.ReleaseLinkSource, r.LinkSource)
		}) {
		switch {
		case kept.ReleaseID == nil:
			updates["release_id"], updates["release_link_source"] = r.ReleaseID, r.LinkSource
			kept.ReleaseID, kept.ReleaseLinkSource = &r.ReleaseID, r.LinkSource
			applied.Release++
		case isAdminSource(r.LinkSource) && !isAdminSource(kept.ReleaseLinkSource):
			markAdmin()
		}
	}

	if a := m.AdminSource; a != nil && uintIs(kept.ReleaseID, a.ReleaseID) && !isAdminSource(kept.ReleaseLinkSource) &&
		carries(a.FromRowID, func(r storedRow) bool { return uintIs(r.ReleaseID, a.ReleaseID) && isAdminSource(r.ReleaseLinkSource) }) {
		markAdmin()
	}

	if l := m.Label; l != nil && kept.LabelID == nil &&
		carries(l.FromRowID, func(r storedRow) bool { return uintIs(r.LabelID, l.LabelID) }) {
		updates["label_id"] = l.LabelID
		kept.LabelID = &l.LabelID
		applied.Label++
	}

	for _, f := range m.MBFills {
		if !blank(kept.mb(f.Column)) || !carries(f.FromRowID, func(r storedRow) bool { return derefOrEmpty(r.mb(f.Column)) == f.Value }) {
			continue
		}
		switch f.Column {
		case mbColumnRecording, mbColumnArtist, mbColumnRelease:
			updates[f.Column] = f.Value
		default:
			return nil, applied, false
		}
		kept.setMB(f.Column, f.Value)
		applied.MBFills++
	}
	if applied.MBFills > 0 {
		applied.KeptRowsWithMBFill = 1
	}
	return updates, applied, true
}

// wouldLoseMatch reports whether removing r would drop a link, an admin mark
// or a MusicBrainz id the kept row does not carry. A non-empty MusicBrainz id
// on the kept row is never overwritten, so a copy that differs from it there
// is removable; a copy holding an id where the kept row has none is not.
func wouldLoseMatch(r, kept storedRow) bool {
	for _, pair := range [][2]*uint{{r.ArtistID, kept.ArtistID}, {r.ReleaseID, kept.ReleaseID}, {r.LabelID, kept.LabelID}} {
		if pair[0] != nil && (pair[1] == nil || *pair[0] != *pair[1]) {
			return true
		}
	}
	if r.ReleaseID != nil && isAdminSource(r.ReleaseLinkSource) && !isAdminSource(kept.ReleaseLinkSource) {
		return true
	}
	for _, col := range []string{mbColumnRecording, mbColumnArtist, mbColumnRelease} {
		if !blank(r.mb(col)) && blank(kept.mb(col)) {
			return true
		}
	}
	return false
}

func uintIs(p *uint, v uint) bool { return p != nil && *p == v }

func stringPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func derefOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
