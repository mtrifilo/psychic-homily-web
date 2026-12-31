package catalog

import (
	"log/slog"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/shared"
)

// Accrual for the weekly roundup of followed labels.
//
// The event is a label being PUT ON a release, not the release being created:
// most releases get their label later. release_labels keeps no time, so whoever
// writes a row there decides whether it is news and says so here. Those writers
// are:
//
//   - LabelService.AddReleaseToLabel, a person or the ph CLI adding a label:
//     accrues when the row is new and the release is announceable;
//   - CreateMusicBrainzAlbumsTx, new albums from a copy of MusicBrainz: accrues
//     those its caller marks, which must have their day;
//   - cmd/apply-musicbrainz-labels, labels for releases we have: accrues those that
//     are news by LabelIsNews, the rule for new albums too, and its undo retracts
//     them;
//   - cmd/apply-musicbrainz-repairs, which puts deleted rows back, batch rows
//     included, and accrues nothing new;
//   - cmd/remove-album-labels, whose undo puts removed labels back: never accrues;
//   - the seed commands, which accrue nothing.
//
// Merging artists moves no label, and there is no merge of releases or labels.
//
// The release is judged once, when the label is put on it. One without a date
// then accrues nothing, also when its date is filled in later, as with the
// followed artists' roundup.
//
// There is no trigger on release_labels for this, because a trigger could not
// tell those apart.

// labelReleaseAlertsEnabled reports whether the label roundup is on. Accrual and
// the flush poller read the same flag name from models/notification.
func labelReleaseAlertsEnabled() bool {
	return !shared.EnvServiceDisabled(notificationm.LabelReleaseAlertsDisableFlag)
}

// enqueueLabelReleaseAlert puts a release that just got a label in that label's
// roundup for the current week, when the release is announceable.
//
// Best-effort: it runs in a SAVEPOINT, so a failure is logged and leaves the
// caller's transaction, and the label link in it, intact.
func enqueueLabelReleaseAlert(tx *gorm.DB, labelID uint, release *catalogm.Release) {
	if !labelReleaseAlertsEnabled() {
		return
	}
	now := time.Now()
	if ok, reason := catalogm.ReleaseAnnounceable(release, now); !ok {
		slog.Default().Debug("label roundup accrual skipped",
			"release_id", release.ID, "label_id", labelID, "reason", reason)
		return
	}
	err := tx.Transaction(func(itx *gorm.DB) error {
		return AccrueLabelReleases(itx, []catalogm.ReleaseLabel{{ReleaseID: release.ID, LabelID: labelID}}, now)
	})
	if err != nil {
		slog.Default().Warn("label roundup accrual failed (label link unaffected)",
			"release_id", release.ID, "label_id", labelID, "error", err)
	}
}

// LabelIsNews reports whether a label that a bulk writer puts on a release of this
// date is news at now for the label's followers, which it never is with the label
// roundup switched off.
func LabelIsNews(releaseDate *string, now time.Time) bool {
	return labelReleaseAlertsEnabled() && dayIsNews(releaseDate, now)
}

// dayIsNews is ReleaseAnnounceable for a release that must have its day: by a year
// alone, it would be new for all of that year.
func dayIsNews(releaseDate *string, now time.Time) bool {
	if releaseDate == nil {
		return false
	}
	is, _ := catalogm.ReleaseAnnounceable(&catalogm.Release{ReleaseDate: releaseDate}, now)
	return is
}

// AccrueLabelReleases puts announceable releases in their labels' roundups of
// now's week, with one statement for all of them. A pair that accrued before, in
// any week, stays as it was.
func AccrueLabelReleases(tx *gorm.DB, links []catalogm.ReleaseLabel, now time.Time) error {
	labelIDs, releaseIDs := labelLinkIDs(links)
	return tx.Exec(`
		INSERT INTO label_release_alert_batch (label_id, release_id, alert_week, created_at)
		SELECT l.label_id, l.release_id, ?::date, ?
		FROM unnest(?::bigint[], ?::bigint[]) AS l(label_id, release_id)
		ON CONFLICT DO NOTHING
	`,
		AlertWeekStart(now).Format(time.DateOnly), now,
		pq.Array(labelIDs), pq.Array(releaseIDs),
	).Error
}

// RetractLabelReleases takes labels that were taken off their releases again out of
// the roundups that were not sent. A pair that was sent stays: it keeps the label
// from being news a second time when it comes back, and a sent roundup leaves out a
// release that is off the label.
func RetractLabelReleases(tx *gorm.DB, links []catalogm.ReleaseLabel) error {
	labelIDs, releaseIDs := labelLinkIDs(links)
	return tx.Exec(`
		DELETE FROM label_release_alert_batch b
		USING unnest(?::bigint[], ?::bigint[]) AS l(label_id, release_id)
		WHERE b.label_id = l.label_id AND b.release_id = l.release_id AND b.dispatched_at IS NULL
	`, pq.Array(labelIDs), pq.Array(releaseIDs)).Error
}

func labelLinkIDs(links []catalogm.ReleaseLabel) (labelIDs, releaseIDs []uint) {
	labelIDs, releaseIDs = make([]uint, len(links)), make([]uint, len(links))
	for i, l := range links {
		labelIDs[i], releaseIDs[i] = l.LabelID, l.ReleaseID
	}
	return labelIDs, releaseIDs
}
