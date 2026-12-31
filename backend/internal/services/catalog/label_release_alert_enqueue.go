package catalog

import (
	"fmt"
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
//   - cmd/apply-musicbrainz-labels, labels for releases we have had for long:
//     never accrues, and says so to whoever runs it;
//   - cmd/apply-musicbrainz-repairs, which puts deleted rows back, batch rows
//     included, and accrues nothing new;
//   - the seed commands, which accrue nothing.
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
func enqueueLabelReleaseAlert(tx *gorm.DB, link catalogm.ReleaseLabel) {
	if !labelReleaseAlertsEnabled() {
		return
	}
	now := time.Now()
	err := tx.Transaction(func(itx *gorm.DB) error {
		// release_date is read as YYYY-MM-DD text. Scanned into Release's string
		// field a DATE arrives as a timestamp, which ReleaseAnnounceable cannot
		// parse and would answer by the year alone.
		var release catalogm.Release
		if err := itx.Table("releases").
			Select("id, to_char(release_date, 'YYYY-MM-DD') AS release_date, release_year").
			Where("id = ?", link.ReleaseID).
			Take(&release).Error; err != nil {
			return fmt.Errorf("reading the release's date: %w", err)
		}
		if ok, reason := catalogm.ReleaseAnnounceable(&release, now); !ok {
			slog.Default().Debug("label roundup accrual skipped",
				"release_id", link.ReleaseID, "label_id", link.LabelID, "reason", reason)
			return nil
		}
		return accrueLabelReleases(itx, []catalogm.ReleaseLabel{link}, now)
	})
	if err != nil {
		slog.Default().Warn("label roundup accrual failed (label link unaffected)",
			"release_id", link.ReleaseID, "label_id", link.LabelID, "error", err)
	}
}

// accrueLabelReleases puts announceable releases in their labels' roundups of
// now's week, with one statement for all of them. A pair that accrued before, in
// any week, stays as it was.
func accrueLabelReleases(tx *gorm.DB, links []catalogm.ReleaseLabel, now time.Time) error {
	labelIDs, releaseIDs := make([]uint, len(links)), make([]uint, len(links))
	for i, l := range links {
		labelIDs[i], releaseIDs[i] = l.LabelID, l.ReleaseID
	}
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
