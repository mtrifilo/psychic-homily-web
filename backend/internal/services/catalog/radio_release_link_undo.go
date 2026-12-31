package catalog

import (
	"errors"
	"fmt"

	"github.com/lib/pq"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// RadioReleaseLinkApplied is one change a live BackfillRadioReleaseLinks run
// made: the link the play had, and the release the run gave it.
type RadioReleaseLinkApplied struct {
	PlayID uint
	// EpisodeID is the play's episode, which no writer changes.
	EpisodeID uint
	// ArtistID is the play's linked artist at the run.
	ArtistID      *uint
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
// exactly one of Restorable and Skipped, both in the order given. A live run
// restored every Restorable change.
type RadioReleaseLinkUndoReport struct {
	Restorable []RadioReleaseLinkApplied
	Skipped    []RadioReleaseLinkUndoSkip
	// ArtistChanged holds the Restorable changes whose play is linked to
	// another artist, or none, since the run: the earlier release may not fit
	// the new artist.
	ArtistChanged []RadioReleaseLinkApplied
}

// ErrRadioReleaseLinkOtherDatabase: a play the undo was given has another
// episode here, so the changes were made in another database.
var ErrRadioReleaseLinkOtherDatabase = errors.New("the changes were made in another database")

// UndoRadioReleaseLinks gives each play its FromReleaseID and FromSource back,
// but only where the play still has the release and source the run left and
// the earlier release exists. changes holds each play at most once. A play
// that has another episode than its change names refuses all of them with
// ErrRadioReleaseLinkOtherDatabase: play ids mean other plays there, and one
// without a release looks just like one whose link the run removed.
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
		return applyReleaseLinkUndo(tx, report.Restorable)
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
	// One row per change, in the order given.
	var current []struct {
		PlayExists    bool
		EpisodeID     uint
		ArtistID      *uint
		ReleaseID     *uint
		Source        string
		ReleaseExists bool
	}
	if err := tx.Raw(`
SELECT p.id IS NOT NULL AS play_exists, COALESCE(p.episode_id, 0) AS episode_id, p.artist_id, p.release_id, COALESCE(p.release_link_source, '') AS source,
       r.id IS NOT NULL AS release_exists
FROM unnest(?::bigint[], ?::bigint[]) WITH ORDINALITY AS v(play_id, from_release_id, n)
LEFT JOIN radio_plays p ON p.id = v.play_id
LEFT JOIN releases r ON r.id = v.from_release_id
ORDER BY v.n`, pq.Array(playIDs), pq.Array(fromIDs)).Scan(&current).Error; err != nil {
		return nil, fmt.Errorf("loading the changed plays: %w", err)
	}

	report := &RadioReleaseLinkUndoReport{}
	for i, c := range changes {
		now := current[i]
		if now.PlayExists && now.EpisodeID != c.EpisodeID {
			return nil, fmt.Errorf("%w: play %d has episode %d here and episode %d in the change list",
				ErrRadioReleaseLinkOtherDatabase, c.PlayID, now.EpisodeID, c.EpisodeID)
		}
		skip := RadioReleaseLinkUndoSkip{Change: c, CurrentReleaseID: now.ReleaseID, CurrentSource: now.Source}
		switch {
		case !now.PlayExists:
			skip.Reason = RadioReleaseLinkUndoPlayGone
		case uintPtrEq(now.ReleaseID, &c.FromReleaseID) && now.Source == c.FromSource:
			skip.Reason = RadioReleaseLinkUndoAlreadyDone
		case !uintPtrEq(now.ReleaseID, c.ToReleaseID) || now.Source != c.ToSource():
			skip.Reason = RadioReleaseLinkUndoPlayChanged
		case !now.ReleaseExists:
			skip.Reason = RadioReleaseLinkUndoReleaseGone
		default:
			report.Restorable = append(report.Restorable, c)
			if !uintPtrEq(now.ArtistID, c.ArtistID) {
				report.ArtistChanged = append(report.ArtistChanged, c)
			}
			continue
		}
		report.Skipped = append(report.Skipped, skip)
	}
	return report, nil
}

func uintPtrEq(a, b *uint) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// applyReleaseLinkUndo restores the links in one statement, so its row locks
// last for a few round trips however many plays there are. The UPDATE checks
// again that each play has what the run left, and a count that differs from
// the evaluation is an error that rolls everything back.
func applyReleaseLinkUndo(tx *gorm.DB, changes []RadioReleaseLinkApplied) error {
	if len(changes) == 0 {
		return nil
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
		return fmt.Errorf("restoring release links: %w", res.Error)
	}
	if res.RowsAffected != int64(len(changes)) {
		return fmt.Errorf("restoring release links: %d rows matched, expected %d", res.RowsAffected, len(changes))
	}
	return nil
}
