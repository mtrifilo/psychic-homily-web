package notification

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/stretchr/testify/assert"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/user"
)

func (s *NotificationFilterSuite) label(name string) uint {
	l := catalogm.Label{Name: name, Slug: &name}
	s.Require().NoError(s.db.Create(&l).Error)
	return l.ID
}

// followLabels stamps the follow by this process's clock, as the follow service
// does: sent_at comes from it too, and the database container's may differ.
func (s *NotificationFilterSuite) followLabels(userID uint, labelIDs ...uint) {
	for _, id := range labelIDs {
		s.Require().NoError(s.db.Exec(`
			INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at)
			VALUES (?, 'label', ?, 'follow', ?)`, userID, id, time.Now().UTC()).Error)
	}
}

func (s *NotificationFilterSuite) unfollowLabel(userID, labelID uint) {
	s.Require().NoError(s.db.Exec(
		"DELETE FROM user_bookmarks WHERE user_id = ? AND entity_type = 'label' AND entity_id = ?", userID, labelID).Error)
}

// turnLabelRoundup writes the switch the way the settings endpoint does.
func (s *NotificationFilterSuite) turnLabelRoundup(userID uint, on bool) {
	s.Require().NoError(user.NewUserService(s.db).SetAccountAlertDefaults(
		userID, authm.AccountAlertDefaultsUpdate{LabelRoundup: &on}))
}

// labelReader is a user who has the roundup on and follows the labels.
func (s *NotificationFilterSuite) labelReader(labelIDs ...uint) uint {
	userID := s.createTestUser()
	s.turnLabelRoundup(userID, true)
	s.followLabels(userID, labelIDs...)
	return userID
}

// putOnLabel adds the label to an existing release as an editor does.
func (s *NotificationFilterSuite) putOnLabel(releaseID uint, labelIDs ...uint) {
	for _, id := range labelIDs {
		s.Require().NoError(catalog.NewLabelService(s.db).AddReleaseToLabel(id, releaseID, nil, false, s.createTestUser()))
	}
}

// labelNews creates a release dated some days ago and puts it on the labels.
func (s *NotificationFilterSuite) labelNews(title string, daysAgo int, labelIDs ...uint) uint {
	id := s.createRelease(title, releaseDayAgo(daysAgo), nil, s.createTestArtist("Artist of "+title))
	s.putOnLabel(id, labelIDs...)
	return id
}

// flushLabelDigestsNow counts the current week as closed.
func (s *NotificationFilterSuite) flushLabelDigestsNow() int {
	return s.svc.FlushLabelDigests(context.Background(), 50, 0, 0)
}

func (s *NotificationFilterSuite) labelDigestEntries(userID uint) []contracts.NotificationLogEntry {
	return s.inboxRowsOf(userID, notificationm.NotificationEntityLabelDigest)
}

// labelDigest returns the reader's one row, read as "label: title, title".
func (s *NotificationFilterSuite) labelDigest(userID uint) (contracts.NotificationLogEntry, []string) {
	entries := s.labelDigestEntries(userID)
	s.Require().Len(entries, 1)
	lines := []string{}
	for _, l := range entries[0].AlertLabels {
		line := l.Name + ":"
		for _, r := range l.Releases {
			line += " " + r.Title
		}
		lines = append(lines, line)
	}
	return entries[0], lines
}

func (s *NotificationFilterSuite) TestLabelDigest_OneRowForAllLabels() {
	capture := s.withCapturedEmail()
	warp, sacred, quiet := s.label("warp"), s.label("sacred"), s.label("quiet")
	reader := s.labelReader(warp, sacred, quiet)
	older := s.labelNews("Older", 9, sacred)
	s.labelNews("Newer", 2, sacred)
	both := s.labelNews("Both", 4, sacred, warp)
	s.labelNews("Elsewhere", 1, s.label("not followed"))

	s.Equal(1, s.flushLabelDigestsNow())
	entry, lines := s.labelDigest(reader)
	s.Equal([]string{"sacred: Newer Both Older", "warp: Both"}, lines, "labels by name, their newest release first")
	s.Equal([]int{2, 3}, []int{entry.AlertLabelCount, entry.AlertReleaseCount}, "a release on two labels counts once")
	s.Empty(entry.AlertReleaseURL)
	s.Equal(currentAlertWeek(), entry.AlertBucket)
	s.Equal([]any{reader, notificationm.NotificationChannelInApp}, []any{entry.EntityID, entry.Channel})
	last := entry.AlertLabels[0].Releases[2]
	s.Equal(contracts.AlertReleaseItem{ID: older, Title: "Older", Artists: []string{"Artist of Older"},
		ReleaseDate: releaseDayAgo(9), ReleaseYear: last.ReleaseYear, URL: last.URL}, last)
	s.Contains(last.URL, "/releases/")
	s.Equal("/labels/sacred", entry.AlertLabels[0].URL)
	s.Equal(both, entry.AlertLabels[1].Releases[0].ID)

	var stored notificationm.NotificationLog
	s.Require().NoError(s.db.First(&stored, "entity_type = ?", notificationm.NotificationEntityLabelDigest).Error)
	s.Nil(stored.SubjectEntityID)
	s.Empty(capture.sent)
}

func (s *NotificationFilterSuite) TestLabelDigest_OneReleaseOpensIt() {
	label := s.label("sacred")
	reader := s.labelReader(label)
	s.labelNews("Only", 2, label)
	s.flushLabelDigestsNow()
	entry, _ := s.labelDigest(reader)
	s.Equal([]int{1, 1}, []int{entry.AlertLabelCount, entry.AlertReleaseCount})
	s.NotEmpty(entry.AlertReleaseURL)
	s.Equal(entry.AlertLabels[0].Releases[0].URL, entry.AlertReleaseURL)
}

func (s *NotificationFilterSuite) TestLabelDigest_OffUntilTurnedOn() {
	label := s.label("sacred")
	untouched, otherAlerts, turnedOff := s.createTestUser(), s.createTestUser(), s.labelReader(label)
	s.followLabels(untouched, label)
	s.followLabels(otherAlerts, label)
	on := true
	s.Require().NoError(user.NewUserService(s.db).SetAccountAlertDefaults(otherAlerts,
		authm.AccountAlertDefaultsUpdate{Releases: &authm.AlertChannelDefaultsUpdate{InApp: &on, Email: &on}}))
	s.turnLabelRoundup(turnedOff, false)
	noLabels, on2 := s.labelReader(), s.labelReader(label)

	s.labelNews("New", 2, label)
	s.Equal(1, s.flushLabelDigestsNow())
	for _, userID := range []uint{untouched, otherAlerts, turnedOff, noLabels} {
		s.Empty(s.labelDigestEntries(userID))
	}
	s.Len(s.labelDigestEntries(on2), 1, "the reader who has it on proves the week was delivered")
}

// Turning it on, or following a label, in the middle of a week covers the whole
// week. Unfollowing takes the label out, and the row with it if nothing is left.
func (s *NotificationFilterSuite) TestLabelDigest_ChangesInTheMiddleOfAWeek() {
	sacred, warp := s.label("sacred"), s.label("warp")
	left, leftBoth := s.labelReader(sacred, warp), s.labelReader(sacred)
	switchedLate, followedLate := s.createTestUser(), s.labelReader(warp)
	s.followLabels(switchedLate, sacred)

	s.labelNews("Early", 3, sacred)
	s.labelNews("On Warp", 3, warp)
	s.turnLabelRoundup(switchedLate, true)
	s.followLabels(followedLate, sacred)
	s.unfollowLabel(left, sacred)
	s.unfollowLabel(leftBoth, sacred)
	s.labelNews("Late", 1, sacred)
	s.flushLabelDigestsNow()

	for userID, want := range map[uint][]string{
		switchedLate: {"sacred: Late Early"},
		followedLate: {"sacred: Late Early", "warp: On Warp"},
		left:         {"warp: On Warp"},
	} {
		_, lines := s.labelDigest(userID)
		s.Equal(want, lines)
	}
	s.Empty(s.labelDigestEntries(leftBoth))
}

// A delivered row changes only by losing: a label followed later, or the switch
// turned off, leaves it as it was.
func (s *NotificationFilterSuite) TestLabelDigest_ADeliveredRowDoesNotGrow() {
	sacred, warp := s.label("sacred"), s.label("warp")
	reader, late := s.labelReader(sacred), s.createTestUser()
	s.labelNews("One", 3, sacred)
	s.labelNews("Two", 3, warp)
	s.flushLabelDigestsNow()

	s.followLabels(reader, warp)
	s.turnLabelRoundup(reader, false)
	s.followLabels(late, sacred)
	s.turnLabelRoundup(late, true)
	s.Zero(s.flushLabelDigestsNow())
	_, lines := s.labelDigest(reader)
	s.Equal([]string{"sacred: One"}, lines)
	s.Empty(s.labelDigestEntries(late), "a delivered week does not come back for a new reader")

	// Not even when a late member of another label selects the week again.
	other := s.label("other")
	otherReader := s.labelReader(other)
	s.labelNews("Straggler", 1, other)
	s.Equal(1, s.flushLabelDigestsNow())
	s.Empty(s.labelDigestEntries(late))
	s.Len(s.labelDigestEntries(otherReader), 1, "the late member itself is delivered")

	s.unfollowLabel(reader, sacred)
	entry, lines := s.labelDigest(reader)
	s.Empty(lines)
	s.Equal([]int{0, 0}, []int{entry.AlertLabelCount, entry.AlertReleaseCount}, "the row stays, without counts")
	s.NotEmpty(entry.AlertBucket)
	s.followLabels(reader, sacred)
	_, lines = s.labelDigest(reader)
	s.Empty(lines, "a new follow has a new date")
}

func (s *NotificationFilterSuite) TestLabelDigest_AnEmptyWeekMakesNoRow() {
	label := s.label("sacred")
	reader := s.labelReader(label)
	s.Zero(s.flushLabelDigestsNow())
	old := s.createRelease("Old", releaseDayAgo(400), nil, s.createTestArtist("A"))
	s.putOnLabel(old, label)
	s.Zero(s.flushLabelDigestsNow())
	s.Empty(s.labelDigestEntries(reader))
}

func (s *NotificationFilterSuite) TestLabelDigest_AnOpenWeekIsHeld() {
	label := s.label("sacred")
	reader := s.labelReader(label)
	s.labelNews("New", 2, label)
	s.Zero(s.svc.FlushLabelDigests(context.Background(), 50, defaultWeeklyDigestWeekHold, 0))
	s.Empty(s.labelDigestEntries(reader))
}

// What is gone, off the label or no longer new when the week is delivered is not
// reported, and does not keep the week waiting.
func (s *NotificationFilterSuite) TestLabelDigest_WhatChangedBeforeDelivery() {
	names := []string{"deleted release", "deleted label", "taken off", "date corrected"}
	labels, readers, releases := map[string]uint{}, map[string]uint{}, map[string]uint{}
	for _, name := range names {
		labels[name] = s.label(name)
		readers[name] = s.labelReader(labels[name])
		releases[name] = s.labelNews(name, 2, labels[name])
	}
	exec := func(sql string, args ...any) { s.Require().NoError(s.db.Exec(sql, args...).Error) }
	exec("DELETE FROM releases WHERE id = ?", releases["deleted release"])
	exec("DELETE FROM labels WHERE id = ?", labels["deleted label"])
	exec("DELETE FROM release_labels WHERE release_id = ?", releases["taken off"])
	exec("UPDATE releases SET release_date = '1999-01-01' WHERE id = ?", releases["date corrected"])

	s.Equal(1, s.flushLabelDigestsNow())
	for _, name := range names {
		s.Empty(s.labelDigestEntries(readers[name]), name)
	}
	s.Zero(s.flushLabelDigestsNow(), "every row was retired")
}

func (s *NotificationFilterSuite) TestLabelDigest_WhatChangedAfterDelivery() {
	stays, goes := s.label("stays"), s.label("goes")
	reader := s.labelReader(stays, goes)
	s.labelNews("Kept", 2, stays)
	deleted, takenOff := s.labelNews("Deleted", 2, stays), s.labelNews("Taken Off", 2, stays)
	s.labelNews("Of Gone Label", 2, goes)
	s.flushLabelDigestsNow()
	entry, _ := s.labelDigest(reader)
	s.Equal([]int{2, 4}, []int{entry.AlertLabelCount, entry.AlertReleaseCount})

	s.Require().NoError(s.db.Exec("DELETE FROM releases WHERE id = ?", deleted).Error)
	s.Require().NoError(s.db.Exec("DELETE FROM release_labels WHERE release_id = ?", takenOff).Error)
	s.Require().NoError(s.db.Exec("DELETE FROM labels WHERE id = ?", goes).Error)
	entry, lines := s.labelDigest(reader)
	s.Equal([]string{"stays: Kept"}, lines)
	s.Equal([]int{1, 1}, []int{entry.AlertLabelCount, entry.AlertReleaseCount})
	s.NotEmpty(entry.AlertReleaseURL)
}

// A release stays news as of the day its label was added, however late the week
// is delivered or read.
func (s *NotificationFilterSuite) TestLabelDigest_JudgedAsOfAccrual() {
	label := s.label("sacred")
	reader := s.labelReader(label)
	id := s.createRelease("Was New", releaseDayAgo(300), nil, s.createTestArtist("A"))
	s.putOnLabel(id, label)
	accrued := time.Now().UTC().AddDate(0, 0, -200)
	s.Require().NoError(s.db.Exec(
		"INSERT INTO label_release_alert_batch (label_id, release_id, alert_week, created_at) VALUES (?, ?, ?, ?)",
		label, id, catalog.AlertWeekStart(accrued).Format(time.DateOnly), accrued).Error)
	s.Equal(1, s.flushLabelDigestsNow())
	_, lines := s.labelDigest(reader)
	s.Equal([]string{"sacred: Was New"}, lines)
}

func (s *NotificationFilterSuite) TestLabelDigest_RepeatedAndConcurrentFlushesDeliverOnce() {
	label := s.label("sacred")
	var readers []uint
	for range 5 {
		readers = append(readers, s.labelReader(label))
	}
	s.labelNews("New", 2, label)
	var wg sync.WaitGroup
	for range 4 {
		other := NewNotificationFilterService(s.db, nil, "secret", "http://localhost:3000", "http://localhost:8080")
		wg.Go(func() { other.FlushLabelDigests(context.Background(), 50, 0, 0) })
	}
	wg.Wait()
	// A member that reaches the delivered week selects it again.
	s.labelNews("Straggler", 1, label)
	s.Equal(1, s.flushLabelDigestsNow())
	for _, userID := range readers {
		_, lines := s.labelDigest(userID)
		s.Equal([]string{"sacred: Straggler New"}, lines)
	}
}

// One reader's failure keeps the week, and the retry tells only who was missed.
func (s *NotificationFilterSuite) TestLabelDigest_AFailedWeekIsRetried() {
	label := s.label("sacred")
	unlucky, lucky := s.labelReader(label), s.labelReader(label)
	s.labelNews("New", 2, label)
	s.Require().NoError(s.db.Exec(fmt.Sprintf(
		"ALTER TABLE notification_log ADD CONSTRAINT test_refuses_one CHECK (user_id <> %d) NOT VALID", unlucky)).Error)
	drop := func() { s.db.Exec("ALTER TABLE notification_log DROP CONSTRAINT IF EXISTS test_refuses_one") }
	defer drop()

	s.Zero(s.flushLabelDigestsNow())
	s.Empty(s.labelDigestEntries(unlucky))
	first, _ := s.labelDigest(lucky)
	drop()
	s.Equal(1, s.flushLabelDigestsNow())
	s.Len(s.labelDigestEntries(unlucky), 1)
	again, _ := s.labelDigest(lucky)
	s.Equal(first.ID, again.ID)
}

func (s *NotificationFilterSuite) TestLabelDigest_ClosedAccountsGetNothing() {
	label := s.label("sacred")
	closed, inactive := s.labelReader(label), s.labelReader(label)
	s.Require().NoError(s.db.Exec("UPDATE users SET is_active = false, deleted_at = now() WHERE id = ?", closed).Error)
	s.Require().NoError(s.db.Exec("UPDATE users SET is_active = false WHERE id = ?", inactive).Error)
	s.labelNews("New", 2, label)
	s.Equal(1, s.flushLabelDigestsNow())
	var rows int64
	s.Require().NoError(s.db.Model(&notificationm.NotificationLog{}).
		Where("entity_type = ?", notificationm.NotificationEntityLabelDigest).Count(&rows).Error)
	s.Zero(rows)
}

func (s *NotificationFilterSuite) TestLabelDigest_TheListIsCappedAndTheCountsAreNot() {
	first, second := s.label("a"), s.label("b")
	reader := s.labelReader(first, second)
	s.Require().NoError(s.db.Exec(`
		WITH made AS (
			INSERT INTO releases (title, slug, release_type, release_date)
			SELECT 'R' || n, 'capped-' || n, 'lp', current_date FROM generate_series(1, ?) n RETURNING id
		), linked AS (
			INSERT INTO release_labels (release_id, label_id) SELECT id, ? FROM made
		)
		INSERT INTO label_release_alert_batch (label_id, release_id, alert_week) SELECT ?, id, ?::date FROM made`,
		labelDigestListLimit+5, first, first, currentAlertWeek()).Error)
	s.labelNews("On B", 1, second)
	s.flushLabelDigestsNow()
	entry, lines := s.labelDigest(reader)
	s.Equal([]int{2, labelDigestListLimit + 6}, []int{entry.AlertLabelCount, entry.AlertReleaseCount})
	s.Len(lines, 1)
	s.Len(entry.AlertLabels[0].Releases, labelDigestListLimit)
	s.NotNil(entry.AlertLabels[0].Releases[0].Artists, "a release without credits has an empty list, not null")
}

// The poller reads its switch on every tick, and only its own.
func (s *NotificationFilterSuite) TestLabelDigest_PollerHonoursItsKillSwitch() {
	s.T().Setenv("LABEL_DIGEST_WEEK_HOLD_HOURS", "1")
	poller := NewLabelDigestFlushPoller(s.svc)
	assert.Equal(s.T(), time.Hour, poller.weekHold)
	poller.weekHold = 0
	label := s.label("sacred")
	reader := s.labelReader(label)
	s.labelNews("New", 2, label)

	s.T().Setenv("DISABLE_LABEL_RELEASE_ALERTS", "1")
	poller.RunNow(context.Background())
	s.Empty(s.labelDigestEntries(reader))
	s.T().Setenv("DISABLE_LABEL_RELEASE_ALERTS", "")
	s.T().Setenv("DISABLE_ARTIST_RELEASE_ALERTS", "1")
	poller.RunNow(context.Background())
	s.Len(s.labelDigestEntries(reader), 1)
}
