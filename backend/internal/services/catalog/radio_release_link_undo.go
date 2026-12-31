package catalog

import (
	"fmt"

	"github.com/lib/pq"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// RadioReleaseLinkApplied is one change a live BackfillRadioReleaseLinks run
// made: the link the play had, and the release the run gave it.
type RadioReleaseLinkApplied struct {
	PlayID        uint
	FromReleaseID uint
	// FromSource is the release_link_source before the run, "" for NULL.
	FromSource string
	// ToReleaseID is nil when the run removed the link.
	ToReleaseID *uint
}

// ToSource is the release_link_source the run left on the play, "" for NULL.
func (a RadioReleaseLinkApplied) ToSource() string {
	if a.ToReleaseID == nil {
		return ""
	}
	return catalogm.RadioPlayReleaseLinkSourceBackfill
}

// RadioReleaseLinkUndoSkipReason says why an undo leaves a play as it is.
type RadioReleaseLinkUndoSkipReason string

const (
	RadioReleaseLinkUndoPlayGone RadioReleaseLinkUndoSkipReason = "play_gone"
	// RadioReleaseLinkUndoAlreadyDone: the play has its earlier release and
	// source, as after a finished undo or a run that never committed.
	RadioReleaseLinkUndoAlreadyDone RadioReleaseLinkUndoSkipReason = "already_done"
	// RadioReleaseLinkUndoPlayChanged: the play's release or source is no
	// longer what the run left, so a later writer decided the link.
	RadioReleaseLinkUndoPlayChanged RadioReleaseLinkUndoSkipReason = "play_changed"
	RadioReleaseLinkUndoReleaseGone RadioReleaseLinkUndoSkipReason = "release_gone"
)

// RadioReleaseLinkUndoSkipReasons lists every reason in report order.
var RadioReleaseLinkUndoSkipReasons = []RadioReleaseLinkUndoSkipReason{
	RadioReleaseLinkUndoPlayGone,
	RadioReleaseLinkUndoAlreadyDone,
	RadioReleaseLinkUndoPlayChanged,
	RadioReleaseLinkUndoReleaseGone,
}

// RadioReleaseLinkUndoSkip is a change the undo leaves alone. The current
// release and source are empty when the play is gone.
type RadioReleaseLinkUndoSkip struct {
	Change           RadioReleaseLinkApplied
	Reason           RadioReleaseLinkUndoSkipReason
	CurrentReleaseID *uint
	CurrentSource    string
}

// RadioReleaseLinkUndoReport is the result of one undo; every change is in
// exactly one of Restorable and Skipped, both in the order given.
type RadioReleaseLinkUndoReport struct {
	Restorable []RadioReleaseLinkApplied
	Skipped    []RadioReleaseLinkUndoSkip
	// Restored counts rows written; it stays zero on a dry run.
	Restored int64
}

// UndoRadioReleaseLinks gives each play its FromReleaseID and FromSource back,
// but only where the play still has the release and source the run left and
// the earlier release exists. changes holds each play at most once.
//
// It runs like BackfillRadioReleaseLinks: a dry run is READ ONLY, a live run
// judges and writes in one REPEATABLE READ transaction that rolls back as a
// whole (SQLSTATE 40001) when another session changes a play it restores, and
// a failed COMMIT returns ErrRadioReleaseLinkCommitUnknown.
func UndoRadioReleaseLinks(db *gorm.DB, changes []RadioReleaseLinkApplied, dryRun bool) (*RadioReleaseLinkUndoReport, error) {
	var report *RadioReleaseLinkUndoReport
	err := withReleaseLinkBackfillTx(db, dryRun, func(tx *gorm.DB) error {
		var err error
		report, err = evaluateReleaseLinkUndo(tx, changes)
		if err != nil || dryRun {
			return err
		}
		report.Restored, err = applyReleaseLinkUndo(tx, report.Restorable)
		return err
	})
	if err != nil {
		return nil, err
	}
	return report, nil
}

func evaluateReleaseLinkUndo(tx *gorm.DB, changes []RadioReleaseLinkApplied) (*RadioReleaseLinkUndoReport, error) {
	playIDs := make([]int64, len(changes))
	fromIDs := make([]int64, len(changes))
	for i, c := range changes {
		playIDs[i], fromIDs[i] = int64(c.PlayID), int64(c.FromReleaseID)
	}
	var plays []struct {
		ID        uint
		ReleaseID *uint
		Source    string
	}
	if err := tx.Raw(`
SELECT id, release_id, COALESCE(release_link_source, '') AS source
FROM radio_plays WHERE id = ANY(?)`, pq.Array(playIDs)).Scan(&plays).Error; err != nil {
		return nil, fmt.Errorf("loading the changed plays: %w", err)
	}
	var releaseIDs []uint
	if err := tx.Raw(`SELECT id FROM releases WHERE id = ANY(?)`, pq.Array(fromIDs)).Scan(&releaseIDs).Error; err != nil {
		return nil, fmt.Errorf("loading the earlier releases: %w", err)
	}
	playIndex := make(map[uint]int, len(plays))
	for i, p := range plays {
		playIndex[p.ID] = i
	}
	releaseExists := make(map[uint]bool, len(releaseIDs))
	for _, id := range releaseIDs {
		releaseExists[id] = true
	}

	report := &RadioReleaseLinkUndoReport{}
	for _, c := range changes {
		i, found := playIndex[c.PlayID]
		if !found {
			report.Skipped = append(report.Skipped, RadioReleaseLinkUndoSkip{Change: c, Reason: RadioReleaseLinkUndoPlayGone})
			continue
		}
		play := plays[i]
		skip := RadioReleaseLinkUndoSkip{Change: c, CurrentReleaseID: play.ReleaseID, CurrentSource: play.Source}
		switch {
		case sameRelease(play.ReleaseID, &c.FromReleaseID) && play.Source == c.FromSource:
			skip.Reason = RadioReleaseLinkUndoAlreadyDone
		case !sameRelease(play.ReleaseID, c.ToReleaseID) || play.Source != c.ToSource():
			skip.Reason = RadioReleaseLinkUndoPlayChanged
		case !releaseExists[c.FromReleaseID]:
			skip.Reason = RadioReleaseLinkUndoReleaseGone
		default:
			report.Restorable = append(report.Restorable, c)
			continue
		}
		report.Skipped = append(report.Skipped, skip)
	}
	return report, nil
}

func sameRelease(a, b *uint) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// applyReleaseLinkUndo restores the links in one statement, so its row locks
// last for a few round trips however many plays there are. The UPDATE checks
// again that each play has what the run left, and a count that differs from
// the evaluation is an error that rolls everything back.
func applyReleaseLinkUndo(tx *gorm.DB, changes []RadioReleaseLinkApplied) (int64, error) {
	if len(changes) == 0 {
		return 0, nil
	}
	playIDs := make([]int64, len(changes))
	fromIDs := make([]int64, len(changes))
	fromSources := make([]string, len(changes))
	// 0 and "" stand for NULL in the arrays.
	toIDs := make([]int64, len(changes))
	toSources := make([]string, len(changes))
	for i, c := range changes {
		playIDs[i], fromIDs[i], fromSources[i] = int64(c.PlayID), int64(c.FromReleaseID), c.FromSource
		if c.ToReleaseID != nil {
			toIDs[i] = int64(*c.ToReleaseID)
		}
		toSources[i] = c.ToSource()
	}
	res := tx.Exec(`
UPDATE radio_plays AS p SET release_id = v.from_release_id, release_link_source = NULLIF(v.from_source, '')
FROM unnest(?::bigint[], ?::bigint[], ?::text[], ?::bigint[], ?::text[])
  AS v(play_id, from_release_id, from_source, to_release_id, to_source)
WHERE p.id = v.play_id
  AND p.release_id IS NOT DISTINCT FROM NULLIF(v.to_release_id, 0)
  AND p.release_link_source IS NOT DISTINCT FROM NULLIF(v.to_source, '')`,
		pq.Array(playIDs), pq.Array(fromIDs), pq.Array(fromSources), pq.Array(toIDs), pq.Array(toSources))
	if res.Error != nil {
		return 0, fmt.Errorf("restoring release links: %w", res.Error)
	}
	if res.RowsAffected != int64(len(changes)) {
		return 0, fmt.Errorf("restoring release links: %d rows matched, expected %d", res.RowsAffected, len(changes))
	}
	return res.RowsAffected, nil
}
