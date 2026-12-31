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
// covers that whole week. A week that was delivered comes back only with a late
// member, and then only for the followers of that member's label.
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
	// After the members were read, so that every one of them is decided. One that
	// joins the week in between is decided again by the flush that delivers it.
	if err := s.decideLabelSignings(week); err != nil {
		return nil, err
	}
	readers, err := s.labelDigestReaders(labelIDs)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	return members, deliverToEach(ctx, labelReleaseBatch, week, readers,
		func(userID uint) uint { return userID },
		func(userID uint) error {
			// The claim is the delivery: a repeated or concurrent flush finds the
			// row there and changes nothing.
			_, err := s.claimCoalescedAlertRow(userID, notificationm.NotificationEntityLabelDigest,
				userID, week, notificationm.NotificationChannelInApp, now)
			return err
		})
}

// loadLabelDigestWeek reads every member of the week, and the labels with
// something to report that no flush has delivered. A label whose members are all
// dispatched is left out, or a week that comes back would reach readers who began
// to follow it after its delivery.
func (s *NotificationFilterService) loadLabelDigestWeek(week string) ([]weeklyBatchMember, []uint, error) {
	var rows []struct {
		LabelID     uint
		ReleaseID   uint
		ReleaseDate *string
		ReleaseYear *int
		AccruedAt   time.Time
		Dispatched  bool
		OnLabel     bool
	}
	err := s.db.Raw(`
		SELECT b.label_id, b.release_id,
		       to_char(r.release_date, 'YYYY-MM-DD') AS release_date, r.release_year,
		       b.created_at AS accrued_at, b.dispatched_at IS NOT NULL AS dispatched,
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
		if !row.Dispatched && row.OnLabel && announceableAsOf(row.AccruedAt, row.ReleaseDate, row.ReleaseYear) {
			labelIDs = append(labelIDs, row.LabelID)
		}
	}
	slices.Sort(labelIDs)
	return members, slices.Compact(labelIDs), nil
}

// decideLabelSignings marks which undelivered members of the week are new signings:
// the artist's first album or EP on the label, credited to nobody else, on a label
// whose back catalogue was checked by now. Everything else is a release. It is
// decided once: a delivered member keeps what it was told as.
//
// The artist's other records on the label are all but singles, remixes and demos,
// which are no albums or EPs. So a live album, a compilation or a type that we do not
// know rules a signing out, and so does a record that the artist made with others.
// Which one is first:
//
//   - A record that is no news (it was here before, is too old or has no day) comes
//     first unless its date is certainly later. One without a date always does.
//   - Of records that are news, one that was told as the signing comes first, and
//     then one from an earlier week, whatever their dates, since the artist was new on
//     the label then.
//   - Within a week it goes by date, a year counting from its January 1, and then by
//     id, so that exactly one of several is the signing.
//
// A delivered record that was told as a release does not come first by being
// delivered: a week can go out before an earlier one that is retried, and a record
// can join a week after its members were read. Either would leave no signing at all.
//
// Dates are compared as text, since a stored year can be one that no date has.
func (s *NotificationFilterService) decideLabelSignings(week string) error {
	err := s.db.Exec(`
		UPDATE label_release_alert_batch b
		SET signing = EXISTS (
			SELECT 1
			FROM labels l
			JOIN releases r ON r.id = b.release_id
			JOIN artist_releases mine ON mine.release_id = r.id AND mine.role = @main
			CROSS JOIN LATERAL (SELECT
				COALESCE(to_char(r.release_date, 'YYYY-MM-DD'), lpad(r.release_year::text, 4, '0') || '-01-01') AS earliest,
				COALESCE(to_char(r.release_date, 'YYYY-MM-DD'), lpad(r.release_year::text, 4, '0') || '-12-31') AS latest) d
			WHERE l.id = b.label_id
			  AND l.back_catalogue_checked_on IS NOT NULL
			  AND NOT b.credits_incomplete
			  AND r.release_type IN @firsts
			  AND NOT EXISTS (SELECT 1 FROM artist_releases a
			                  WHERE a.release_id = r.id AND a.artist_id <> mine.artist_id)
			  AND NOT EXISTS (
				SELECT 1
				FROM artist_releases theirs
				JOIN release_labels rl ON rl.release_id = theirs.release_id AND rl.label_id = b.label_id
				JOIN releases other ON other.id = theirs.release_id
				LEFT JOIN label_release_alert_batch news ON news.label_id = b.label_id AND news.release_id = other.id
				CROSS JOIN LATERAL (SELECT
					COALESCE(to_char(other.release_date, 'YYYY-MM-DD'), lpad(other.release_year::text, 4, '0') || '-01-01') AS earliest) o
				WHERE theirs.artist_id = mine.artist_id
				  AND theirs.role = @main
				  AND other.id <> r.id
				  AND other.release_type NOT IN @noAlbums
				  AND CASE
					WHEN news.release_id IS NULL THEN o.earliest IS NULL OR o.earliest <= d.latest
					WHEN news.dispatched_at IS NOT NULL AND news.signing THEN TRUE
					WHEN news.alert_week <> b.alert_week THEN news.alert_week < b.alert_week
					ELSE o.earliest IS NULL OR (o.earliest, other.id) < (d.earliest, r.id)
				  END)
		)
		WHERE b.alert_week = CAST(@week AS date) AND b.dispatched_at IS NULL
	`, map[string]any{
		"week":     week,
		"main":     catalogm.ArtistReleaseRoleMain,
		"firsts":   []catalogm.ReleaseType{catalogm.ReleaseTypeLP, catalogm.ReleaseTypeEP},
		"noAlbums": []catalogm.ReleaseType{catalogm.ReleaseTypeSingle, catalogm.ReleaseTypeRemix, catalogm.ReleaseTypeDemo},
	}).Error
	if err != nil {
		return fmt.Errorf("label digest signings of week %s: %w", week, err)
	}
	return nil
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
// AlertSigningCount, AlertLabels and (for one release) AlertReleaseURL on
// label_digest rows.
//
// The members are read live, by the rules of the flush: the release is still on
// the label and was announceable when it accrued. Of the reader's follows only
// those made before the row was sent count, so following a label today adds
// nothing to earlier weeks, while unfollowing one takes it out of them for good: a
// new follow has a new date.
//
// What is a signing was decided at delivery (decideLabelSignings). While the label
// has no back catalogue date its signings show as releases, and a new date brings
// back those that were decided, no others.
//
// The switch is not looked at: turning the roundup off stops new rows and leaves
// the delivered ones as they were.
func (s *NotificationFilterService) enrichLabelDigestNotifications(
	userID uint,
	entries []contracts.NotificationLogEntry,
) {
	type weekRow struct {
		entry                      *contracts.NotificationLogEntry
		labels, releases, signings map[uint]struct{}
		// How many entries of each kind the list still takes. Signings go before
		// releases, so that the list names those that the count says are there.
		signingRoom, releaseRoom int
	}
	// A reader has at most one row per week, by the unique index.
	rows := map[string]*weekRow{}
	weeks := []string{}
	for i := range entries {
		e := &entries[i]
		if e.EntityType == notificationm.NotificationEntityLabelDigest && e.AlertBucket != "" {
			rows[e.AlertBucket] = &weekRow{entry: e, labels: map[uint]struct{}{}, releases: map[uint]struct{}{}, signings: map[uint]struct{}{},
				signingRoom: labelDigestListLimit, releaseRoom: labelDigestListLimit}
			weeks = append(weeks, e.AlertBucket)
		}
	}
	if len(weeks) == 0 {
		return
	}

	type member struct {
		AlertWeek   string
		LabelID     uint
		LabelName   string
		LabelSlug   *string
		ReleaseID   uint
		Title       string
		ReleaseSlug *string
		ReleaseDate *string
		ReleaseYear *int
		Signing     bool
		AccruedAt   time.Time
		FollowedAt  time.Time
	}
	var members []member
	if err := s.db.Raw(`
		SELECT to_char(b.alert_week, 'YYYY-MM-DD') AS alert_week,
		       b.label_id, l.name AS label_name, l.slug AS label_slug,
		       b.release_id, r.title, r.slug AS release_slug,
		       to_char(r.release_date, 'YYYY-MM-DD') AS release_date, r.release_year,
		       b.signing AND l.back_catalogue_checked_on IS NOT NULL AS signing,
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

	members = slices.DeleteFunc(members, func(m member) bool {
		return m.FollowedAt.After(rows[m.AlertWeek].entry.SentAt) || !announceableAsOf(m.AccruedAt, m.ReleaseDate, m.ReleaseYear)
	})
	for _, m := range members {
		row := rows[m.AlertWeek]
		row.labels[m.LabelID], row.releases[m.ReleaseID] = struct{}{}, struct{}{}
		if m.Signing {
			row.signings[m.ReleaseID] = struct{}{}
			row.releaseRoom--
		}
	}

	var listedReleases []uint
	for _, m := range members {
		row := rows[m.AlertWeek]
		e, room := row.entry, &row.releaseRoom
		if m.Signing {
			room = &row.signingRoom
		}
		if *room <= 0 {
			continue
		}
		*room--
		listedReleases = append(listedReleases, m.ReleaseID)
		if n := len(e.AlertLabels); n == 0 || e.AlertLabels[n-1].ID != m.LabelID {
			e.AlertLabels = append(e.AlertLabels, contracts.AlertLabelItem{
				ID: m.LabelID, Name: m.LabelName, URL: entityPath("labels", m.LabelSlug, m.LabelID)})
		}
		label := &e.AlertLabels[len(e.AlertLabels)-1]
		label.Releases = append(label.Releases, contracts.AlertReleaseItem{
			ID: m.ReleaseID, Title: m.Title, Artists: []string{},
			ReleaseDate: m.ReleaseDate, ReleaseYear: m.ReleaseYear,
			URL: entityPath("releases", m.ReleaseSlug, m.ReleaseID), Signing: m.Signing,
		})
	}

	slices.Sort(listedReleases)
	artists, err := shared.BatchResolveReleaseArtists(s.db, slices.Compact(listedReleases))
	if err != nil {
		// The row still lists the titles.
		log.Printf("warning: failed to load release artists for inbox enrichment: %v", err)
	}
	for _, row := range rows {
		e := row.entry
		e.AlertLabelCount, e.AlertReleaseCount, e.AlertSigningCount = len(row.labels), len(row.releases), len(row.signings)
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
