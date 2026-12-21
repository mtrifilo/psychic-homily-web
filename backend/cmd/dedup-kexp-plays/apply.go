package main

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/lib/pq"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// applyStats counts what the apply step did. Only committed batches count.
type applyStats struct {
	BatchesCommitted int
	// PlaysChecked counts plays whose kept row passed its checks and whose
	// planned update still fits, whether or not any of their copies was still
	// there to remove.
	PlaysChecked int
	RowsRemoved  int
	MovesApplied moveCounts

	// PlaysSkippedKeptChanged counts plays whose kept row is gone or no longer
	// the same play under the same episode on the planned KEXP station; none
	// of their rows is removed.
	PlaysSkippedKeptChanged int
	// PlaysSkippedKeptLinkChanged counts plays whose kept row now carries a
	// different artist, release or label than the plan moves onto it; none of
	// their rows is removed.
	PlaysSkippedKeptLinkChanged int
	// RowsSkippedGone counts planned removals whose row no longer exists.
	RowsSkippedGone int
	// RowsSkippedChanged counts planned removals whose row now holds another
	// play, sits under another episode or station, or is no longer a KEXP row.
	RowsSkippedChanged int
	// RowsSkippedWouldLoseLink counts planned removals whose row carries a
	// link the kept row lacks or differs in, or an admin mark it lacks.
	RowsSkippedWouldLoseLink int
	// RowsSkippedWouldLoseValue counts planned removals whose row carries a
	// value in a fill column that is empty on the kept row.
	RowsSkippedWouldLoseValue int
}

func (s *applyStats) add(o applyStats) {
	s.BatchesCommitted += o.BatchesCommitted
	s.PlaysChecked += o.PlaysChecked
	s.RowsRemoved += o.RowsRemoved
	s.MovesApplied.add(o.MovesApplied)
	s.PlaysSkippedKeptChanged += o.PlaysSkippedKeptChanged
	s.PlaysSkippedKeptLinkChanged += o.PlaysSkippedKeptLinkChanged
	s.RowsSkippedGone += o.RowsSkippedGone
	s.RowsSkippedChanged += o.RowsSkippedChanged
	s.RowsSkippedWouldLoseLink += o.RowsSkippedWouldLoseLink
	s.RowsSkippedWouldLoseValue += o.RowsSkippedWouldLoseValue
}

// storedRow is a planned row as it is stored now, locked for the transaction.
type storedRow struct {
	ID                uint
	EpisodeID         uint
	StationID         uint
	ProviderPlayID    *string
	PlaylistSource    *string
	ArtistID          *uint
	ReleaseID         *uint
	LabelID           *uint
	MatchState        string
	ReleaseLinkSource *string
	Fill              fillValues `gorm:"embedded"`
}

// isPlayOf reports whether the stored row is still the planned KEXP play
// under the planned episode on the planned station.
func (r storedRow) isPlayOf(ref rowRef, stationID uint, playID string) bool {
	return r.EpisodeID == ref.EpisodeID && r.StationID == stationID && stationID != 0 &&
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

// applyPlay writes the planned update onto the kept row and removes the
// planned copies, after checking each row against what is stored now. The
// kept row is locked and verified before anything is removed, so a play never
// loses its last stored copy, and a copy is removed only when the kept row
// carries every link and admin mark the copy carries and a value in every fill
// column the copy has one in.
func applyPlay(tx *gorm.DB, p plannedPlay, stats *applyStats) error {
	ids := []int64{int64(p.Kept.RowID)}
	for _, r := range p.Removed {
		ids = append(ids, int64(r.RowID))
	}
	var rows []storedRow
	if err := tx.Raw(`
		SELECT p.id, p.episode_id, sh.station_id, p.provider_play_id, st.playlist_source,
		       p.artist_id, p.release_id, p.label_id, p.match_state, p.release_link_source,
		       `+fillColumnsSQL+`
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
	if !ok || !kept.isPlayOf(p.Kept, p.StationID, p.ProviderPlayID) {
		stats.PlaysSkippedKeptChanged++
		return nil
	}

	var candidates []storedRow
	for _, ref := range p.Removed {
		r, ok := byID[ref.RowID]
		switch {
		case !ok:
			stats.RowsSkippedGone++
		case !r.isPlayOf(ref, p.StationID, p.ProviderPlayID) || r.EpisodeID == kept.EpisodeID:
			stats.RowsSkippedChanged++
		default:
			candidates = append(candidates, r)
		}
	}

	updates, applied, fits, err := moveUpdates(p.KeptRowUpdate, &kept, candidates)
	if err != nil {
		return err
	}
	if !fits {
		stats.PlaysSkippedKeptLinkChanged++
		return nil
	}

	var removeIDs []int64
	for _, r := range candidates {
		switch {
		case wouldLoseLink(r, kept):
			stats.RowsSkippedWouldLoseLink++
		case wouldLoseValue(r, kept):
			stats.RowsSkippedWouldLoseValue++
		default:
			removeIDs = append(removeIDs, int64(r.ID))
		}
	}

	if len(updates) > 0 {
		res := tx.Model(&catalogm.RadioPlay{}).Where("id = ?", kept.ID).Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("updating kept row: %w", res.Error)
		}
		if res.RowsAffected != 1 {
			return fmt.Errorf("updating kept row: %d rows updated", res.RowsAffected)
		}
		applied.PlaysWithMove = 1
		stats.MovesApplied.add(applied)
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

// moveUpdates turns the planned kept-row update into column updates and
// applies them to kept in memory.
//
// A link group or a fill exists to keep what a copy about to be removed
// carries, so it is written only while some copy about to be removed still
// carries the planned value (the plan's from_row_id, or another copy if that
// one is gone); otherwise there is nothing to keep and it is skipped
// (wouldLoseLink and wouldLoseValue then guard every copy that is removed).
// Each is written only into an empty target; a kept row already carrying a
// value needs nothing. fits is false when the kept row now carries a
// different non-empty artist, release or label than the plan moves: the play
// conflicts and is left alone. err is set only for a fill validatePlan
// rejects, which a validated plan never holds.
func moveUpdates(m *keptRowUpdate, kept *storedRow, candidates []storedRow) (updates map[string]any, applied moveCounts, fits bool, err error) {
	updates = map[string]any{}
	if m == nil {
		return updates, applied, true, nil
	}
	carries := func(has func(storedRow) bool) bool {
		for _, r := range candidates {
			if has(r) {
				return true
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
		return nil, applied, false, nil
	}

	if a := m.Artist; a != nil && kept.ArtistID == nil &&
		carries(func(r storedRow) bool { return uintIs(r.ArtistID, a.ArtistID) && r.MatchState == a.MatchState }) {
		updates["artist_id"], updates["match_state"] = a.ArtistID, a.MatchState
		kept.ArtistID, kept.MatchState = &a.ArtistID, a.MatchState
		applied.Artist++
	}

	if r := m.Release; r != nil &&
		carries(func(s storedRow) bool {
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
		carries(func(r storedRow) bool { return uintIs(r.ReleaseID, a.ReleaseID) && isAdminSource(r.ReleaseLinkSource) }) {
		markAdmin()
	}

	if l := m.Label; l != nil && kept.LabelID == nil &&
		carries(func(r storedRow) bool { return uintIs(r.LabelID, l.LabelID) }) {
		updates["label_id"] = l.LabelID
		kept.LabelID = &l.LabelID
		applied.Label++
	}

	for _, f := range m.Fills {
		if !isFillColumn(f.Column) {
			return nil, applied, false, fmt.Errorf("the plan fills unknown column %q", f.Column)
		}
		if !blank(kept.Fill.get(f.Column)) || !carries(func(r storedRow) bool { return derefOrEmpty(r.Fill.get(f.Column)) == f.Value }) {
			continue
		}
		value, err := fillUpdateValue(f)
		if err != nil {
			return nil, applied, false, fmt.Errorf("the plan fills %q with %q: %w", f.Column, f.Value, err)
		}
		updates[f.Column] = value
		kept.Fill.set(f.Column, f.Value)
		if applied.Fills == nil {
			applied.Fills = map[string]int{}
		}
		applied.Fills[f.Column]++
		applied.KeptRowsWithFill = 1
		if slices.Contains(mbColumns, f.Column) {
			applied.KeptRowsWithMBIDFill = 1
		}
	}
	return updates, applied, true, nil
}

// fillUpdateValue is the value written for a fill: release_year is an integer
// column, every other fill column is text.
func fillUpdateValue(f fieldFill) (any, error) {
	if f.Column == rawColumnReleaseYear {
		return strconv.Atoi(strings.TrimSpace(f.Value))
	}
	return f.Value, nil
}

// wouldLoseLink reports whether removing r would drop a link the kept row
// lacks or carries differently, or an admin mark it lacks. The plan moves
// every such link and mark, so after the update no planned copy is kept for
// this reason unless the rows changed since the plan.
func wouldLoseLink(r, kept storedRow) bool {
	for _, pair := range [][2]*uint{{r.ArtistID, kept.ArtistID}, {r.ReleaseID, kept.ReleaseID}, {r.LabelID, kept.LabelID}} {
		if pair[0] != nil && (pair[1] == nil || *pair[0] != *pair[1]) {
			return true
		}
	}
	return r.ReleaseID != nil && isAdminSource(r.ReleaseLinkSource) && !isAdminSource(kept.ReleaseLinkSource)
}

// wouldLoseValue reports whether removing r would drop a fill value where the
// kept row has none. A non-empty value on the kept row is never overwritten,
// so a copy that differs from it there is removable. The plan fills every
// such empty column from the newest removed copy carrying a value, so after
// its fills no planned copy is kept for this reason unless the rows changed
// since the plan.
func wouldLoseValue(r, kept storedRow) bool {
	for _, col := range fillColumns {
		if !blank(r.Fill.get(col)) && blank(kept.Fill.get(col)) {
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
