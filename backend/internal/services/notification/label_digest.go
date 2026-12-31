package notification

import (
	"context"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/lib/pq"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// Weekly roundup of followed labels: one in-app row per reader per week for the
// new releases on every label they follow. Off until the reader turns it on, by
// one account switch that covers all their labels; a follow carries no setting
// for it.
//
// Accrual is per (label, release), in services/catalog
// (label_release_alert_enqueue.go), whether or not anybody follows the label.
// The switch and the follows are read when the week is delivered, so the row of
// someone who turned the roundup on, or followed a label, in the middle of a week
// covers that whole week, and a week that was delivered before does not come back
// for them.
//
// The week schedule, retries and retiring are weeklyBatch's.

// labelReleaseBatch is where labels put on new releases accrue.
var labelReleaseBatch = weeklyBatch{
	table:         "label_release_alert_batch",
	subjectColumn: "label_id",
	name:          "label-digest",
	audience:      "followers of its labels",
}

// LabelReleaseAlertsEnabled reports whether the label roundup is on. Accrual in
// services/catalog reads the same flag name from models/notification.
func LabelReleaseAlertsEnabled() bool {
	return !shared.EnvServiceDisabled(notificationm.LabelReleaseAlertsDisableFlag)
}

// ──────────────────────────────────────────────
// Flush
// ──────────────────────────────────────────────

// FlushLabelDigests resolves and delivers every week that has closed, returning
// how many weeks it retired.
func (s *NotificationFilterService) FlushLabelDigests(
	ctx context.Context,
	limit int,
	weekHold, maxAge time.Duration,
) int {
	return s.flushWeeklyBatch(ctx, labelReleaseBatch, limit, weekHold, maxAge, s.deliverLabelDigestWeek)
}

// deliverLabelDigestWeek writes the week's row for every reader who has the
// roundup on and follows a label with something to report. A reader without
// either gets no row.
func (s *NotificationFilterService) deliverLabelDigestWeek(
	ctx context.Context,
	week string,
) ([]weeklyBatchMember, error) {
	members, labelIDs, err := s.loadLabelDigestWeek(week)
	if err != nil {
		return nil, err
	}
	readers, err := s.labelDigestReaders(labelIDs)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	failed := 0
	for i, userID := range readers {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("label digest delivery for week %s canceled after %d of %d readers: %w",
				week, i, len(readers), ctx.Err())
		}
		// The claim is the delivery: a repeated or concurrent flush finds the row
		// there and changes nothing.
		if _, err := s.claimCoalescedAlertRow(userID, notificationm.NotificationEntityLabelDigest,
			userID, week, notificationm.NotificationChannelInApp, now); err != nil {
			log.Printf("label-digest notify: user %d, week %s: %v", userID, week, err)
			failed++
		}
	}
	if failed > 0 {
		return nil, fmt.Errorf("label digest delivery for week %s: %d of %d readers failed",
			week, failed, len(readers))
	}
	return members, nil
}

// loadLabelDigestWeek reads every member of the week, and the labels that have
// something to report in it.
func (s *NotificationFilterService) loadLabelDigestWeek(week string) ([]weeklyBatchMember, []uint, error) {
	var rows []struct {
		LabelID     uint
		ReleaseID   uint
		ReleaseDate *string
		ReleaseYear *int
		AccruedAt   time.Time
		OnLabel     bool
	}
	err := s.db.Raw(`
		SELECT b.label_id, b.release_id,
		       to_char(r.release_date, 'YYYY-MM-DD') AS release_date, r.release_year,
		       b.created_at AS accrued_at,
		       -- A batch row outlives a label that was taken off the release, and
		       -- must be read (and retired) all the same.
		       EXISTS (SELECT 1 FROM release_labels rl
		               WHERE rl.release_id = b.release_id AND rl.label_id = b.label_id) AS on_label
		FROM label_release_alert_batch b
		JOIN releases r ON r.id = b.release_id
		WHERE b.alert_week = ?::date
	`, week).Scan(&rows).Error
	if err != nil {
		return nil, nil, fmt.Errorf("label digest members for week %s: %w", week, err)
	}

	members := make([]weeklyBatchMember, 0, len(rows))
	var labelIDs []uint
	for _, row := range rows {
		members = append(members, weeklyBatchMember{SubjectID: row.LabelID, ReleaseID: row.ReleaseID})
		if row.OnLabel && announceableAsOf(row.AccruedAt, row.ReleaseDate, row.ReleaseYear) {
			labelIDs = append(labelIDs, row.LabelID)
		}
	}
	slices.Sort(labelIDs)
	return members, slices.Compact(labelIDs), nil
}

// announceableAsOf judges a release as of its accrual, so only an edit to its date
// can drop it; the calendar moving on between accrual, delivery and reading
// cannot. day is YYYY-MM-DD.
func announceableAsOf(accruedAt time.Time, day *string, year *int) bool {
	ok, _ := catalogm.ReleaseAnnounceable(&catalogm.Release{ReleaseDate: day, ReleaseYear: year}, accruedAt)
	return ok
}

// labelDigestReaders returns the users who follow any of the labels and have the
// roundup on.
func (s *NotificationFilterService) labelDigestReaders(labelIDs []uint) ([]uint, error) {
	if len(labelIDs) == 0 {
		return nil, nil
	}
	var followers []uint
	err := s.db.Raw(`
		SELECT DISTINCT b.user_id
		FROM user_bookmarks b
		-- A closed account keeps its bookmarks through its grace period.
		JOIN users u ON u.id = b.user_id AND u.is_active AND u.deleted_at IS NULL
		WHERE b.entity_type = ?
		  AND b.action = ?
		  AND b.entity_id = ANY(?)
		ORDER BY b.user_id
	`, string(engagementm.BookmarkEntityLabel), string(engagementm.BookmarkActionFollow),
		pq.Array(labelIDs)).Scan(&followers).Error
	if err != nil {
		return nil, fmt.Errorf("followers of %d labels: %w", len(labelIDs), err)
	}
	prefs, err := s.alertPrefsForUserIDs(followers)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(followers, func(userID uint) bool {
		return !authm.ResolveAccountAlertDefaults(prefs[userID].AlertDefaults).LabelRoundup.InApp
	}), nil
}

// ──────────────────────────────────────────────
// Inbox enrichment
// ──────────────────────────────────────────────

// labelDigestListLimit caps how many releases an inbox row lists, across its
// labels. The list rides in the notifications payload the bell polls every
// minute; the counts stay full.
const labelDigestListLimit = 100

// enrichLabelDigestNotifications fills AlertLabelCount, AlertReleaseCount,
// AlertLabels and (for one release) AlertReleaseURL on label_digest rows.
//
// The members are read live, by the rules of the flush: the release is still on
// the label and was announceable when it accrued. Of the reader's follows only
// those made before the row was sent count, so following a label today adds
// nothing to earlier weeks, while unfollowing one takes it out of them.
//
// The switch is not looked at: turning the roundup off stops new rows and leaves
// the delivered ones as they were.
func (s *NotificationFilterService) enrichLabelDigestNotifications(
	userID uint,
	entries []contracts.NotificationLogEntry,
) {
	// A reader has at most one row per week, by the unique index.
	rowByWeek := map[string]*contracts.NotificationLogEntry{}
	weeks := []string{}
	for i := range entries {
		e := &entries[i]
		if e.EntityType == notificationm.NotificationEntityLabelDigest && e.AlertBucket != "" {
			rowByWeek[e.AlertBucket] = e
			weeks = append(weeks, e.AlertBucket)
		}
	}
	if len(weeks) == 0 {
		return
	}

	var members []struct {
		AlertWeek   string
		LabelID     uint
		LabelName   string
		LabelSlug   *string
		ReleaseID   uint
		Title       string
		ReleaseSlug *string
		ReleaseDate *string
		ReleaseYear *int
		AccruedAt   time.Time
		FollowedAt  time.Time
	}
	if err := s.db.Raw(`
		SELECT to_char(b.alert_week, 'YYYY-MM-DD') AS alert_week,
		       b.label_id, l.name AS label_name, l.slug AS label_slug,
		       b.release_id, r.title, r.slug AS release_slug,
		       to_char(r.release_date, 'YYYY-MM-DD') AS release_date, r.release_year,
		       b.created_at AS accrued_at, ub.created_at AS followed_at
		FROM label_release_alert_batch b
		JOIN releases r ON r.id = b.release_id
		JOIN labels l ON l.id = b.label_id
		JOIN release_labels rl ON rl.release_id = b.release_id AND rl.label_id = b.label_id
		JOIN user_bookmarks ub
		  ON ub.user_id = ?
		 AND ub.entity_type = ?
		 AND ub.action = ?
		 AND ub.entity_id = b.label_id
		WHERE b.alert_week = ANY(?::date[])
		ORDER BY b.alert_week, l.name, b.label_id, r.release_date DESC NULLS LAST, r.title, b.release_id
	`,
		userID, string(engagementm.BookmarkEntityLabel), string(engagementm.BookmarkActionFollow),
		pq.Array(weeks),
	).Scan(&members).Error; err != nil {
		log.Printf("warning: failed to load label digest batches for inbox enrichment: %v", err)
		return
	}

	releasesOf := map[string]map[uint]struct{}{}
	labelsOf := map[string]map[uint]struct{}{}
	listed := map[string]int{}
	var listedReleases []uint
	for _, m := range members {
		e := rowByWeek[m.AlertWeek]
		if m.FollowedAt.After(e.SentAt) || !announceableAsOf(m.AccruedAt, m.ReleaseDate, m.ReleaseYear) {
			continue
		}
		if releasesOf[m.AlertWeek] == nil {
			releasesOf[m.AlertWeek], labelsOf[m.AlertWeek] = map[uint]struct{}{}, map[uint]struct{}{}
		}
		releasesOf[m.AlertWeek][m.ReleaseID] = struct{}{}
		labelsOf[m.AlertWeek][m.LabelID] = struct{}{}
		if listed[m.AlertWeek] == labelDigestListLimit {
			continue
		}
		listed[m.AlertWeek]++
		listedReleases = append(listedReleases, m.ReleaseID)
		if n := len(e.AlertLabels); n == 0 || e.AlertLabels[n-1].ID != m.LabelID {
			e.AlertLabels = append(e.AlertLabels, contracts.AlertLabelItem{
				ID: m.LabelID, Name: m.LabelName, URL: entityPath("labels", m.LabelSlug, m.LabelID)})
		}
		label := &e.AlertLabels[len(e.AlertLabels)-1]
		label.Releases = append(label.Releases, contracts.AlertReleaseItem{
			ID: m.ReleaseID, Title: m.Title, Artists: []string{},
			ReleaseDate: m.ReleaseDate, ReleaseYear: m.ReleaseYear,
			URL: entityPath("releases", m.ReleaseSlug, m.ReleaseID),
		})
	}

	slices.Sort(listedReleases)
	artists, err := shared.BatchResolveReleaseArtists(s.db, slices.Compact(listedReleases))
	if err != nil {
		// The row still lists the titles.
		log.Printf("warning: failed to load release artists for inbox enrichment: %v", err)
	}
	for week, e := range rowByWeek {
		e.AlertLabelCount, e.AlertReleaseCount = len(labelsOf[week]), len(releasesOf[week])
		for i := range e.AlertLabels {
			for j := range e.AlertLabels[i].Releases {
				release := &e.AlertLabels[i].Releases[j]
				for _, a := range artists[release.ID] {
					release.Artists = append(release.Artists, a.Name)
				}
			}
		}
		if e.AlertReleaseCount == 1 {
			e.AlertReleaseURL = e.AlertLabels[0].Releases[0].URL
		}
	}
}
