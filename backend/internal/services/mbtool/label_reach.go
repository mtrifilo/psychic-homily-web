package mbtool

import (
	"bytes"
	"fmt"

	"gorm.io/gorm"

	engagementm "psychic-homily-backend/internal/models/engagement"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/shared"
)

// PrintLabelReach says who hears of a save through the weekly roundup of followed
// labels. labelOf has the label of each album label that goes in it, so one can be
// there twice.
func PrintLabelReach(out *bytes.Buffer, tx *gorm.DB, labelOf []uint) error {
	if shared.EnvServiceDisabled(notificationm.LabelReleaseAlertsDisableFlag) {
		fmt.Fprintf(out, "Weekly roundup of followed labels: nothing goes in it, since %s=1 is set for this run.\n", notificationm.LabelReleaseAlertsDisableFlag)
		return nil
	}
	var followers int
	if err := tx.Raw(`
SELECT count(DISTINCT b.user_id) FROM user_bookmarks b JOIN users u ON u.id = b.user_id AND u.is_active AND u.deleted_at IS NULL
WHERE b.entity_type = ? AND b.action = ? AND b.entity_id IN ?`, engagementm.BookmarkEntityLabel, engagementm.BookmarkActionFollow, labelOf).Scan(&followers).Error; err != nil {
		return fmt.Errorf("counting the followers of the labels: %w", err)
	}
	fmt.Fprintf(out, "Weekly roundup of followed labels: %d album labels go in it. At most %d followers get them: only those who turned that roundup on.\n", len(labelOf), followers)
	return nil
}
