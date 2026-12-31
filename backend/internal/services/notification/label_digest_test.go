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
	"psychic-homily-backend/internal/testutil"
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

// checkCatalogue sets the day on which the label's back catalogue was checked, or
// takes it back, as the admin endpoint does.
func (s *NotificationFilterSuite) checkCatalogue(labelID uint, day string) {
	_, err := catalog.NewLabelService(s.db).UpdateLabel(labelID, &contracts.UpdateLabelRequest{BackCatalogueCheckedOn: &day})
	s.Require().NoError(err)
}

func (s *NotificationFilterSuite) checkedLabel(name string) uint {
	id := s.label(name)
	s.checkCatalogue(id, "2026-12-31")
	return id
}

// signingsOf lists the titles of the reader's one row that are signings, as
// "label: title".
func (s *NotificationFilterSuite) signingsOf(userID uint) []string {
	entry, _ := s.labelDigest(userID)
	out := []string{}
	for _, l := range entry.AlertLabels {
		for _, r := range l.Releases {
			if r.Signing {
				out = append(out, l.Name+": "+r.Title)
			}
		}
	}
	return out
}

type labelRecord struct {
	date *string
	year *int
	kind catalogm.ReleaseType
	// also is another artist on it, with this role.
	also uint
	role catalogm.ArtistReleaseRole
}

// record makes a release by the artist.
func (s *NotificationFilterSuite) record(title string, artist uint, r labelRecord) uint {
	req := contracts.CreateReleaseRequest{Title: title, ReleaseType: string(r.kind), ReleaseDate: r.date, ReleaseYear: r.year,
		Artists: []contracts.CreateReleaseArtistEntry{{ArtistID: artist, Role: "main"}}}
	if r.also != 0 {
		req.Artists = append(req.Artists, contracts.CreateReleaseArtistEntry{ArtistID: r.also, Role: string(r.role)})
	}
	return s.createReleaseFrom(req)
}

// storedOnLabel puts a release on a label without news, as a label that was saved
// before the roundup existed.
func (s *NotificationFilterSuite) storedOnLabel(releaseID, labelID uint) {
	s.Require().NoError(s.db.Create(&catalogm.ReleaseLabel{ReleaseID: releaseID, LabelID: labelID}).Error)
}

func (s *NotificationFilterSuite) TestLabelSigning_WhatCountsAsOne() {
	other := s.createTestArtist("Other")
	recent, thisYear := releaseDayAgo(5), time.Now().UTC().Year()
	const main, featured, producer = catalogm.ArtistReleaseRoleMain, catalogm.ArtistReleaseRoleFeatured, catalogm.ArtistReleaseRoleProducer
	reader := s.labelReader()
	want := []string{}
	for i, c := range []struct {
		name    string
		signing bool
		record  labelRecord
		// before is what the label has of the artist already, without news.
		before *labelRecord
	}{
		{"first album", true, labelRecord{date: recent, kind: "lp"}, nil},
		{"first EP", true, labelRecord{date: recent, kind: "ep"}, nil},
		{"announced album", true, labelRecord{date: releaseDayAgo(-60), kind: "lp"}, nil},
		{"album by its year", true, labelRecord{year: &thisYear, kind: "lp"}, nil},
		{"no type given, which is stored as an album", true, labelRecord{date: recent}, nil},
		{"single", false, labelRecord{date: recent, kind: "single"}, nil},
		{"live album", false, labelRecord{date: recent, kind: "live"}, nil},
		{"unknown type", false, labelRecord{date: recent, kind: "mixtape"}, nil},
		{"with another artist", false, labelRecord{date: recent, also: other, role: main}, nil},
		{"with a guest", false, labelRecord{date: recent, also: other, role: featured}, nil},
		{"with a producer", false, labelRecord{date: recent, also: other, role: producer}, nil},
		{"after an old album", false, labelRecord{date: recent}, &labelRecord{date: releaseDayAgo(3000)}},
		{"after an album without a date", false, labelRecord{date: recent}, &labelRecord{}},
		{"after an old live album", false, labelRecord{date: recent}, &labelRecord{date: releaseDayAgo(3000), kind: "live"}},
		{"after an old record of unknown type", false, labelRecord{date: recent}, &labelRecord{date: releaseDayAgo(3000), kind: "mixtape"}},
		{"after an old record with another artist", false, labelRecord{date: recent}, &labelRecord{date: releaseDayAgo(3000), also: other, role: main}},
		{"after an album that may be from the same day", false, labelRecord{date: recent}, &labelRecord{date: recent}},
		{"by its year, after a day in that year", false, labelRecord{year: &thisYear}, &labelRecord{date: testutil.Ptr(fmt.Sprintf("%d-06-01", thisYear))}},
		{"after an old single", true, labelRecord{date: recent}, &labelRecord{date: releaseDayAgo(3000), kind: "single"}},
		{"after an old remix", true, labelRecord{date: recent}, &labelRecord{date: releaseDayAgo(3000), kind: "remix"}},
		{"after an old demo", true, labelRecord{date: recent}, &labelRecord{date: releaseDayAgo(3000), kind: "demo"}},
		{"after an old compilation", false, labelRecord{date: recent}, &labelRecord{date: releaseDayAgo(3000), kind: "compilation"}},
		{"before an album that is certainly later", true, labelRecord{date: recent}, &labelRecord{date: releaseDayAgo(2)}},
	} {
		label := s.checkedLabel(fmt.Sprintf("%02d", i))
		s.followLabels(reader, label)
		artist := s.createTestArtist("Artist of " + c.name)
		if c.before != nil {
			s.storedOnLabel(s.record("Before "+c.name, artist, *c.before), label)
		}
		s.putOnLabel(s.record(c.name, artist, c.record), label)
		if c.signing {
			want = append(want, fmt.Sprintf("%02d: %s", i, c.name))
		}
	}

	// Neither an old album on another label nor a guest part on an old one of this
	// label makes the artist known here.
	label, artist := s.checkedLabel("99"), s.createTestArtist("Guest")
	s.followLabels(reader, label)
	s.storedOnLabel(s.record("Elsewhere", artist, labelRecord{date: releaseDayAgo(3000)}), s.checkedLabel("elsewhere"))
	s.storedOnLabel(s.record("Guest Part", other, labelRecord{date: releaseDayAgo(3000), also: artist, role: featured}), label)
	s.putOnLabel(s.record("Own", artist, labelRecord{date: recent}), label)
	want = append(want, "99: Own")

	s.Equal(1, s.flushLabelDigestsNow())
	s.Equal(want, s.signingsOf(reader))
	entry, _ := s.labelDigest(reader)
	s.Equal([]int{24, 24, len(want)}, []int{entry.AlertLabelCount, entry.AlertReleaseCount, entry.AlertSigningCount}, "the releases count the signings too")
}

// The day decides at delivery: set in the middle of the week it counts for all of
// it, set afterwards it changes nothing, and taken back there are no signings.
func (s *NotificationFilterSuite) TestLabelSigning_OnlyOnACheckedLabel() {
	never, midWeek, late := s.label("never"), s.label("mid-week"), s.label("late")
	reader := s.labelReader(never, midWeek, late)
	for _, label := range []uint{never, midWeek, late} {
		s.labelNews(fmt.Sprintf("Debut %d", label), 3, label)
	}
	s.checkCatalogue(midWeek, "2026-12-31")
	s.flushLabelDigestsNow()
	want := []string{fmt.Sprintf("mid-week: Debut %d", midWeek)}
	s.Equal(want, s.signingsOf(reader))

	s.checkCatalogue(late, "2026-12-31")
	s.Zero(s.flushLabelDigestsNow())
	s.Equal(want, s.signingsOf(reader))

	s.checkCatalogue(midWeek, "")
	s.Empty(s.signingsOf(reader))
	entry, lines := s.labelDigest(reader)
	s.Len(lines, 3, "it is still reported, as a release")
	s.Zero(entry.AlertSigningCount)
	s.checkCatalogue(midWeek, "2026-12-31")
	s.Equal(want, s.signingsOf(reader), "a new date brings back what was told")
}

func (s *NotificationFilterSuite) TestLabelSigning_TwoInOneWeek() {
	dated, sameDay, year := s.checkedLabel("dated"), s.checkedLabel("same day"), s.checkedLabel("year")
	reader := s.labelReader(dated, sameDay, year)
	first, second := s.createTestArtist("First"), s.createTestArtist("Second")
	s.putOnLabel(s.record("Later", first, labelRecord{date: releaseDayAgo(-30)}), dated)
	s.putOnLabel(s.record("Earlier", first, labelRecord{date: releaseDayAgo(10), kind: "ep"}), dated)
	s.putOnLabel(s.record("Single", first, labelRecord{date: releaseDayAgo(20), kind: "single"}), dated)
	one, two := s.record("One", second, labelRecord{date: releaseDayAgo(10)}), s.record("Two", second, labelRecord{date: releaseDayAgo(10)})
	s.putOnLabel(two, sameDay)
	s.putOnLabel(one, sameDay)
	third, thisYear := s.createTestArtist("Third"), time.Now().UTC().Year()
	lastDay := fmt.Sprintf("%d-12-31", thisYear)
	s.putOnLabel(s.record("Dated", third, labelRecord{date: &lastDay}), year)
	s.putOnLabel(s.record("Year Alone", third, labelRecord{year: &thisYear}), year)
	s.flushLabelDigestsNow()
	s.Equal([]string{"dated: Earlier", "same day: One", "year: Year Alone"}, s.signingsOf(reader))
}

// Once an artist was told as a signing, no other record is, whatever its date, and
// the first one stays what it was.
func (s *NotificationFilterSuite) TestLabelSigning_OnceForAnArtistAndLabel() {
	label := s.checkedLabel("sacred")
	reader, artist := s.labelReader(label), s.createTestArtist("Sun")
	s.putOnLabel(s.record("Told", artist, labelRecord{date: releaseDayAgo(5)}), label)
	s.flushLabelDigestsNow()
	s.putOnLabel(s.record("Straggler", artist, labelRecord{date: releaseDayAgo(50)}), label)
	s.Equal(1, s.flushLabelDigestsNow())
	s.Equal([]string{"sacred: Told"}, s.signingsOf(reader))

	// The week after, and an old album that was found meanwhile.
	s.storedOnLabel(s.record("Old", artist, labelRecord{date: releaseDayAgo(3000)}), label)
	s.Require().NoError(s.db.Exec("UPDATE label_release_alert_batch SET alert_week = alert_week - 7").Error)
	s.Require().NoError(s.db.Exec("UPDATE notification_log SET alert_bucket = alert_bucket - 7 WHERE entity_type = 'label_digest'").Error)
	s.putOnLabel(s.record("Next Week", artist, labelRecord{date: releaseDayAgo(60)}), label)
	s.Equal(1, s.flushLabelDigestsNow())
	told := map[string]bool{}
	for _, e := range s.labelDigestEntries(reader) {
		for _, r := range e.AlertLabels[0].Releases {
			told[r.Title] = r.Signing
		}
	}
	s.Equal(map[string]bool{"Told": true, "Straggler": false, "Next Week": false}, told)
}

// Two weeks that wait together are told apart as if each had gone out in time.
func (s *NotificationFilterSuite) TestLabelSigning_ABacklogOfWeeks() {
	label := s.checkedLabel("sacred")
	reader, artist := s.labelReader(label), s.createTestArtist("Sun")
	s.putOnLabel(s.record("Week One", artist, labelRecord{date: releaseDayAgo(5)}), label)
	s.Require().NoError(s.db.Exec("UPDATE label_release_alert_batch SET alert_week = alert_week - 7").Error)
	s.putOnLabel(s.record("Week Two", artist, labelRecord{date: releaseDayAgo(50)}), label)
	s.Equal(2, s.flushLabelDigestsNow())
	entries := s.labelDigestEntries(reader)
	s.Require().Len(entries, 2)
	for _, e := range entries {
		r := e.AlertLabels[0].Releases[0]
		s.Equal(r.Title == "Week One", r.Signing, r.Title)
	}
}

// tellOnly decides the week of a record and stamps that record alone, as a flush
// does that did not read the others.
func (s *NotificationFilterSuite) tellOnly(releaseID uint) {
	var week string
	s.Require().NoError(s.db.Raw("SELECT to_char(alert_week, 'YYYY-MM-DD') FROM label_release_alert_batch WHERE release_id = ?", releaseID).Scan(&week).Error)
	s.Require().NoError(s.svc.decideLabelSignings(week))
	s.Require().NoError(s.db.Exec("UPDATE label_release_alert_batch SET dispatched_at = now() WHERE release_id = ?", releaseID).Error)
}

func (s *NotificationFilterSuite) storedSignings() []string {
	titles := []string{}
	s.Require().NoError(s.db.Raw(`
		SELECT r.title FROM label_release_alert_batch b JOIN releases r ON r.id = b.release_id
		WHERE b.signing ORDER BY r.title`).Scan(&titles).Error)
	return titles
}

// The second week goes out while the first is still retried.
func (s *NotificationFilterSuite) TestLabelSigning_ALaterWeekThatGoesOutFirst() {
	label, artist := s.checkedLabel("sacred"), s.createTestArtist("Sun")
	s.putOnLabel(s.record("Debut", artist, labelRecord{date: releaseDayAgo(5)}), label)
	s.Require().NoError(s.db.Exec("UPDATE label_release_alert_batch SET alert_week = alert_week - 7").Error)
	second := s.record("Second", artist, labelRecord{date: releaseDayAgo(50)})
	s.putOnLabel(second, label)
	s.tellOnly(second)
	s.Equal(1, s.flushLabelDigestsNow())
	s.Equal([]string{"Debut"}, s.storedSignings())
}

// An earlier record joins the week after the flush read its members.
func (s *NotificationFilterSuite) TestLabelSigning_ARecordThatJoinsDuringTheFlush() {
	label, artist := s.checkedLabel("sacred"), s.createTestArtist("Sun")
	read := s.record("Read", artist, labelRecord{date: releaseDayAgo(5)})
	s.putOnLabel(read, label)
	s.putOnLabel(s.record("Joined", artist, labelRecord{date: releaseDayAgo(50)}), label)
	s.tellOnly(read)
	s.Equal(1, s.flushLabelDigestsNow())
	s.Equal([]string{"Joined"}, s.storedSignings())
}

// A record on two labels can be a signing on one of them. It counts once.
func (s *NotificationFilterSuite) TestLabelSigning_IsAboutTheLabel() {
	known, fresh := s.checkedLabel("known"), s.checkedLabel("new")
	reader, artist := s.labelReader(known, fresh), s.createTestArtist("Sun")
	s.storedOnLabel(s.record("Old", artist, labelRecord{date: releaseDayAgo(3000)}), known)
	s.putOnLabel(s.record("Shared", artist, labelRecord{date: releaseDayAgo(5)}), known, fresh)
	s.flushLabelDigestsNow()
	s.Equal([]string{"new: Shared"}, s.signingsOf(reader))
	entry, lines := s.labelDigest(reader)
	s.Equal([]string{"known: Shared", "new: Shared"}, lines)
	s.Equal([]int{1, 1}, []int{entry.AlertReleaseCount, entry.AlertSigningCount})
}

// A year that no date can have must not hold up the week.
func (s *NotificationFilterSuite) TestLabelSigning_AnImpossibleYearIsAnOldOne() {
	label := s.checkedLabel("sacred")
	reader, artist := s.labelReader(label), s.createTestArtist("Sun")
	zero := 0
	s.storedOnLabel(s.record("Zero", artist, labelRecord{year: &zero}), label)
	s.putOnLabel(s.record("New", artist, labelRecord{date: releaseDayAgo(5)}), label)
	s.Equal(1, s.flushLabelDigestsNow())
	s.Empty(s.signingsOf(reader))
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

// A list that is cut still has the signings that the count names.
func (s *NotificationFilterSuite) TestLabelSigning_ACutListHasTheSignings() {
	many, last := s.label("a"), s.checkedLabel("b")
	reader := s.labelReader(many, last)
	s.Require().NoError(s.db.Exec(`
		WITH made AS (
			INSERT INTO releases (title, slug, release_type, release_date)
			SELECT 'R' || n, 'cut-' || n, 'lp', current_date FROM generate_series(1, ?) n RETURNING id
		), linked AS (
			INSERT INTO release_labels (release_id, label_id) SELECT id, ? FROM made
		)
		INSERT INTO label_release_alert_batch (label_id, release_id, alert_week) SELECT ?, id, ?::date FROM made`,
		labelDigestListLimit+5, many, many, currentAlertWeek()).Error)
	s.labelNews("Debut", 9, last)
	s.flushLabelDigestsNow()
	s.Equal([]string{"b: Debut"}, s.signingsOf(reader))
	entry, _ := s.labelDigest(reader)
	s.Require().Len(entry.AlertLabels, 2)
	s.Len(entry.AlertLabels[0].Releases, labelDigestListLimit-1)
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
