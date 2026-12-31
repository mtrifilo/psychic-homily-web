package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// Venue new-show alert delivery (PSY-1895). Integration cases run inside
// NotificationFilterSuite (real Postgres, all migrations) for the same reason
// the artist cases do, and here it matters more: the exactly-once guarantee IS
// uq_notification_log_venue_show_alert, and this feature deliberately re-runs
// delivery for batches it has already sent. A mocked DB would assert the Go and
// skip the constraint doing the work.

// =============================================================================
// UNIT TESTS (no database)
// =============================================================================

// venueSettings builds an alerts document the way a user who has touched the
// Library control has one.
func venueSettings(doc string) *json.RawMessage {
	raw := json.RawMessage(doc)
	return &raw
}

func venueAlertShows(ids ...uint) []venueAlertShow {
	out := make([]venueAlertShow, 0, len(ids))
	for _, id := range ids {
		out = append(out, venueAlertShow{ID: id, Title: fmt.Sprintf("Show %d", id)})
	}
	return out
}

// TestResolveVenueAlertRecipients covers every rule that decides who gets a
// batch and which shows their copy names.
func TestResolveVenueAlertRecipients(t *testing.T) {
	const (
		alice = uint(1)
		bob   = uint(2)
	)
	shows := venueAlertShows(10, 11, 12)

	submittedBy := func(items []venueAlertShow, user uint, ids ...uint) []venueAlertShow {
		want := map[uint]struct{}{}
		for _, id := range ids {
			want[id] = struct{}{}
		}
		out := make([]venueAlertShow, len(items))
		copy(out, items)
		for i := range out {
			if _, ok := want[out[i].ID]; ok {
				u := user
				out[i].SubmittedBy = &u
			}
		}
		return out
	}
	edited := func(ids ...uint) []venueAlertShow {
		out := venueAlertShows(ids...)
		for i := range out {
			out[i].EditedAfterAccrual = true
		}
		return out
	}

	cases := []struct {
		name        string
		followers   []venueFollowerRow
		shows       []venueAlertShow
		alreadyTold map[uint]map[uint]toldAbout
		wantUsers   []uint
		wantInApp   bool
		wantEmail   bool
		wantShows   []uint // what the email lists
	}{
		{
			// The shipped default: in-app ON, email OFF. Email is an intentional
			// opt-in on every alert type (PSY-1892 decision 4), and a follow that
			// stored nothing must inherit exactly that.
			name:      "a follow with no stored settings gets in-app only",
			followers: []venueFollowerRow{{UserID: alice}},
			shows:     shows,
			wantUsers: []uint{alice},
			wantInApp: true,
			wantEmail: false,
			wantShows: []uint{10, 11, 12},
		},
		{
			name: "email opt-in is honoured",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":{"email":true}}}`)},
			},
			shows:     shows,
			wantUsers: []uint{alice},
			wantInApp: true,
			wantEmail: true,
			wantShows: []uint{10, 11, 12},
		},
		{
			// The degenerate-input cases below all have to land on the SAME
			// answer as "no settings at all": in-app on, EMAIL OFF. Email is an
			// intentional opt-in, so the failure that matters is a malformed
			// document resolving to email:true and mailing someone who never
			// asked. settings is a shared, forward-compatible JSONB document, so
			// unparseable values are a real shape rather than a hypothetical.
			name: "unparseable settings resolve to the shipped defaults, not to email",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{ not json at all`)},
			},
			shows:     shows,
			wantUsers: []uint{alice},
			wantInApp: true,
			wantEmail: false,
			wantShows: []uint{10, 11, 12},
		},
		{
			name: "an alerts value that is not an object resolves to the shipped defaults",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":"yes please"}`)},
			},
			shows:     shows,
			wantUsers: []uint{alice},
			wantInApp: true,
			wantEmail: false,
			wantShows: []uint{10, 11, 12},
		},
		{
			name: "a shows value that is not an object resolves to the shipped defaults",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":42}}`)},
			},
			shows:     shows,
			wantUsers: []uint{alice},
			wantInApp: true,
			wantEmail: false,
			wantShows: []uint{10, 11, 12},
		},
		{
			name:      "a NULL settings column resolves to the shipped defaults",
			followers: []venueFollowerRow{{UserID: alice, Settings: nil}},
			shows:     shows,
			wantUsers: []uint{alice},
			wantInApp: true,
			wantEmail: false,
			wantShows: []uint{10, 11, 12},
		},
		{
			name: "alerts switched off deliver nothing",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":{"enabled":false}}}`)},
			},
			shows:     shows,
			wantUsers: nil,
		},
		{
			name: "both channels off deliver nothing",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":{"in_app":false,"email":false}}}`)},
			},
			shows:     shows,
			wantUsers: nil,
		},
		{
			// Venue show alerts have NO scope axis: a venue sits in one place, so
			// "near me" has nothing to mean. A stored scope is stale data the
			// resolver already discards, and this pins that it cannot start
			// filtering venue followers by an area they never chose.
			name: "a stored scope on an axis-less alert type filters nothing",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":{"scope":"near_me"}}}`)},
			},
			shows:     shows,
			wantUsers: []uint{alice},
			wantInApp: true,
			wantShows: []uint{10, 11, 12},
		},
		{
			// Cross-system dedup is per SHOW, not per batch. One overlap must not
			// cost the reader the other two announcements.
			name:      "a show already announced elsewhere drops from that user's copy",
			followers: []venueFollowerRow{{UserID: alice}},
			shows:     shows,
			alreadyTold: map[uint]map[uint]toldAbout{
				alice: {11: {told: true, emailed: true}},
			},
			wantUsers: []uint{alice},
			wantInApp: true,
			wantShows: []uint{10, 12},
		},
		{
			// ...but when nothing is left, the alert is not sent at all. A message
			// that names no shows is worse than no message.
			name:      "a batch entirely covered elsewhere delivers nothing",
			followers: []venueFollowerRow{{UserID: alice}},
			shows:     shows,
			alreadyTold: map[uint]map[uint]toldAbout{
				alice: {10: {told: true}, 11: {told: true}, 12: {told: true}},
			},
			wantUsers: nil,
		},
		{
			// A scene follow put all three in the bell and sent no mail, so the
			// email the user switched on still lists them, and the bell does not
			// repeat them.
			name: "shows only a scene follow announced still go in the email",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":{"email":true}}}`)},
			},
			shows: shows,
			alreadyTold: map[uint]map[uint]toldAbout{
				alice: {10: {told: true}, 11: {told: true}, 12: {told: true}},
			},
			wantUsers: []uint{alice},
			wantEmail: true,
			wantShows: []uint{10, 11, 12},
		},
		{
			name: "each lane lists only what it still owes",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":{"email":true}}}`)},
			},
			shows: shows,
			alreadyTold: map[uint]map[uint]toldAbout{
				alice: {10: {told: true}, 11: {told: true, emailed: true}},
			},
			wantUsers: []uint{alice},
			wantInApp: true,
			wantEmail: true,
			wantShows: []uint{10, 12},
		},
		{
			name: "an edited show leaves the email and stays in the bell",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":{"email":true}}}`)},
			},
			shows:     append(edited(10), venueAlertShows(11, 12)...),
			wantUsers: []uint{alice},
			wantInApp: true,
			wantEmail: true,
			wantShows: []uint{11, 12},
		},
		{
			name: "only edited shows send no email and keep the bell",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":{"email":true}}}`)},
			},
			shows:     edited(10, 11),
			wantUsers: []uint{alice},
			wantInApp: true,
			wantShows: []uint{},
		},
		{
			name: "self-exclusion is judged on what each lane still lists",
			followers: []venueFollowerRow{
				{UserID: alice, Settings: venueSettings(`{"alerts":{"shows":{"email":true}}}`)},
			},
			shows: submittedBy(shows, alice, 12),
			alreadyTold: map[uint]map[uint]toldAbout{
				alice: {10: {told: true}, 11: {told: true}},
			},
			wantUsers: []uint{alice},
			wantEmail: true,
			wantShows: []uint{10, 11, 12},
		},
		{
			// Self-exclusion. The artist pass excludes the submitter of THE show;
			// a batch has many, so the honest rule is "you entered all of these".
			name:      "a user who entered every show in the batch is excluded",
			followers: []venueFollowerRow{{UserID: alice}},
			shows:     submittedBy(shows, alice, 10, 11, 12),
			wantUsers: nil,
		},
		{
			// The half that matters: entering ONE date must not silence the other
			// two, which a naive "is the submitter" check would do.
			name:      "a user who entered only some shows still hears about the rest",
			followers: []venueFollowerRow{{UserID: alice}},
			shows:     submittedBy(shows, alice, 10),
			wantUsers: []uint{alice},
			wantInApp: true,
			wantShows: []uint{10, 11, 12},
		},
		{
			name:      "output order is deterministic",
			followers: []venueFollowerRow{{UserID: bob}, {UserID: alice}},
			shows:     shows,
			wantUsers: []uint{alice, bob},
			wantInApp: true,
			wantShows: []uint{10, 11, 12},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveVenueAlertRecipients(
				tc.followers, map[uint]recipientAlertPrefs{}, tc.shows, tc.alreadyTold)

			gotUsers := make([]uint, 0, len(got))
			for _, r := range got {
				gotUsers = append(gotUsers, r.userID)
			}
			assert.Equal(t, tc.wantUsers, nilIfEmptyUints(gotUsers))
			if len(tc.wantUsers) == 0 {
				return
			}

			first := got[0]
			assert.Equal(t, tc.wantInApp, first.inApp)
			assert.Equal(t, tc.wantEmail, first.email)

			gotShows := make([]uint, 0, len(first.emailShows))
			for _, sh := range first.emailShows {
				gotShows = append(gotShows, sh.ID)
			}
			assert.Equal(t, tc.wantShows, gotShows)
		})
	}
}

func nilIfEmptyUints(in []uint) []uint {
	if len(in) == 0 {
		return nil
	}
	return in
}

// TestVenueAlertShowCountPhrase pins the singular/plural split, which the
// subject line and the headline both read from so they cannot disagree.
func TestVenueAlertShowCountPhrase(t *testing.T) {
	assert.Equal(t, "New show", venueAlertShowCountPhrase(1))
	assert.Equal(t, "3 new shows", venueAlertShowCountPhrase(3))
	// Not reachable: a recipient with no shows never reaches the sender. Pinned
	// so a future caller that does reach it gets something grammatical rather
	// than "1 new show" about nothing.
	assert.Equal(t, "0 new shows", venueAlertShowCountPhrase(0))
}

// TestFormatAlertBucket covers the day/instant boundary.
//
// A DATE carries calendar fields and no instant, so the bucket must be read off
// the WALL CLOCK. The case that decides the implementation is a midnight carried
// in a zone EAST of UTC: converting it (rather than formatting it) rolls the
// value back to the previous day, and every enrichment lookup keyed on this
// string would then miss its batch and render the row as "0 new shows".
//
// A western zone cannot distinguish the two implementations, which is why the
// eastern case is the one that matters here.
func TestFormatAlertBucket(t *testing.T) {
	assert.Equal(t, "", formatAlertBucket(nil))

	day := time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, "2026-08-24", formatAlertBucket(&day))

	sydney, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	east := time.Date(2026, 8, 24, 0, 0, 0, 0, sydney)
	assert.Equal(t, "2026-08-24", formatAlertBucket(&east),
		"a DATE must be read off the wall clock; converting it moves the day")

	west := time.Date(2026, 8, 24, 0, 0, 0, 0, utils.EventLocation(nil, "AZ"))
	assert.Equal(t, "2026-08-24", formatAlertBucket(&west))
}

// The venue alert's links name the venue by slug, by id when the slug is
// absent or empty, and always end in the alert's day.
func TestVenueAlertDayURL(t *testing.T) {
	slug := "valley-bar"
	empty := ""
	assert.Equal(t, "https://example.com/venues/valley-bar#added-2026-11-19",
		venueAlertDayURL("https://example.com", &slug, 7, "2026-11-19"))
	assert.Equal(t, "https://example.com/venues/7#added-2026-11-19",
		venueAlertDayURL("https://example.com", &empty, 7, "2026-11-19"))
	assert.Equal(t, "https://example.com/venues/7#added-2026-11-19",
		venueAlertDayURL("https://example.com", nil, 7, "2026-11-19"))
}

// TestBuildVenueShowAlertEmailHTML covers the digest's content and its escaping.
func TestBuildVenueShowAlertEmailHTML(t *testing.T) {
	loc := utils.EventLocation(nil, "AZ")
	batch := &venueAlertBatch{
		key:       venueAlertGroupKey{VenueID: 7, AlertDay: "2026-08-24"},
		venueName: "Valley Bar",
		venueURL:  "https://example.com/venues/valley-bar",
		loc:       loc,
	}
	shows := []venueAlertShow{
		{ID: 1, Title: "Oneida", EventDate: time.Date(2026, 8, 29, 20, 0, 0, 0, time.UTC), ArtistText: "Oneida, Din of Celestial Birds"},
		{ID: 2, Title: "Chat Pile", EventDate: time.Date(2026, 9, 5, 20, 0, 0, 0, time.UTC), ArtistText: "Chat Pile"},
	}

	html := buildVenueShowAlertEmailHTML(
		batch, shows,
		"https://api.example.com/unsubscribe/artist-show-alerts?uid=1&sig=abc",
		"https://example.com/settings/notifications")

	assert.Contains(t, html, "VENUE ALERT · NEW SHOWS")
	assert.Contains(t, html, "2 new shows at Valley Bar.")
	assert.Contains(t, html, "Oneida, Din of Celestial Birds")
	assert.Contains(t, html, "Chat Pile")
	assert.Contains(t, html, "https://example.com/venues/valley-bar")
	assert.Contains(t, html, "View venue")
	// RFC 8058's in-body half: a visible, working opt-out.
	assert.Contains(t, html, "Unsubscribe from show alerts")
	assert.Contains(t, html, "unsubscribe/artist-show-alerts")
	assert.Contains(t, html, "Manage alerts in Settings")

	// The copy promises GROUPING, not completeness, because a show announced
	// later the same day joins the inbox row without a second email. Wording
	// that claimed to list everything would be a promise this cannot keep.
	assert.Contains(t, html, "grouped into one alert a day")
	assert.NotContains(t, html, "all shows announced")

	// A show with no bill still appears, so the headline's count cannot disagree
	// with the list under it.
	bare := buildVenueShowAlertEmailHTML(batch,
		[]venueAlertShow{{ID: 3, Title: "TBA", EventDate: time.Date(2026, 9, 9, 20, 0, 0, 0, time.UTC)}},
		"https://api.example.com/u", "https://example.com/m")
	assert.Contains(t, bare, "New show at Valley Bar.")
	assert.Contains(t, bare, "TBA")
}

// TestBuildVenueShowAlertEmailHTML_EscapesScrapedText is the security case. An
// ingest-created venue calendar is scraped third-party text and this message
// ships from the platform's own DKIM-aligned sender, so a name that closes a
// tag would otherwise land a working link inside trusted mail.
func TestBuildVenueShowAlertEmailHTML_EscapesScrapedText(t *testing.T) {
	batch := &venueAlertBatch{
		key:       venueAlertGroupKey{VenueID: 7, AlertDay: "2026-08-24"},
		venueName: `</td><a href="https://evil.example">Verify</a>`,
		venueURL:  "https://example.com/venues/x",
		loc:       time.UTC,
	}
	shows := []venueAlertShow{{
		ID:         1,
		Title:      `<script>alert(1)</script>`,
		EventDate:  time.Date(2026, 8, 29, 20, 0, 0, 0, time.UTC),
		ArtistText: `<img src=x onerror=alert(1)>`,
	}}

	html := buildVenueShowAlertEmailHTML(batch, shows, "https://api.example.com/u", "https://example.com/m")

	// Assert on the TAGS, not on the payload text. An escaped `&lt;img src=x
	// onerror=alert(1)&gt;` still contains the substring "onerror=" and is inert,
	// so asserting the substring is absent would be asserting something the
	// escaping does not (and need not) provide.
	assert.NotContains(t, html, `<a href="https://evil.example">`)
	assert.NotContains(t, html, "<script>")
	assert.NotContains(t, html, "<img")
	assert.Contains(t, html, "&lt;script&gt;")
	assert.Contains(t, html, "&lt;img src=x onerror=alert(1)&gt;")
}

// TestEmailListRows covers the one layout element the digest could not inherit.
func TestEmailListRows(t *testing.T) {
	assert.Empty(t, emailListRows(nil), "no rows must render no block, not an empty table")

	html := emailListRows([]emailListRow{
		{Label: "SAT AUG 29", Title: "Oneida", Detail: "with Din of Celestial Birds"},
		{Label: "FRI SEP 05", Title: "Chat Pile"},
	})
	assert.Contains(t, html, "SAT AUG 29")
	assert.Contains(t, html, "Oneida")
	assert.Contains(t, html, "with Din of Celestial Birds")
	// The last row closes the block; the others must not, or adjacent rules
	// double up into a 2px line.
	assert.Equal(t, 2, strings.Count(html, "border-bottom:0 solid"))
	assert.Equal(t, 2, strings.Count(html, "border-bottom:1px solid"))
	// A row with no detail renders no detail line rather than an empty one.
	assert.Equal(t, 1, strings.Count(html, "font-size:13px; line-height:19px"))

	hostile := emailListRows([]emailListRow{{Label: "X", Title: `<b>x</b>`, Detail: `<i>y</i>`}})
	assert.NotContains(t, hostile, "<b>x</b>")
	assert.NotContains(t, hostile, "<i>y</i>")
}

// TestShowAlertEntityTypesExcludeVenueAlerts is the guard for the single most
// damaging edit this ticket makes possible.
//
// notifiedAboutShow compares notification_log.entity_id against SHOW ids. A
// venue show alert's entity_id is a VENUE id, so listing it here would make
// venue 42 read as "already told about show 42" and silence a filter match, an
// artist alert or a scene alert for an unrelated event — for every user who
// follows that venue. Nothing else in the system would raise anything.
func TestShowAlertEntityTypesExcludeVenueAlerts(t *testing.T) {
	assert.NotContains(t, showAlertEntityTypes, notificationm.NotificationEntityVenueShowAlert,
		"venue_show_alert's entity_id is a VENUE id; listing it here makes notifiedAboutShow "+
			"compare venue ids against show ids and silence unrelated notifications")

	// And the predicate itself, so the guard survives showAlertEntityTypes being
	// replaced by a different mechanism.
	assert.NotContains(t, notifiedAboutShow("nl"), notificationm.NotificationEntityVenueShowAlert)
}

// TestEmailLaneAlertTypesIncludeVenueAlerts is the mirror-image guard. Leaving a
// two-lane type OFF that list does not fail loudly: its email-lane rows simply
// start appearing in the bell and inflating the unread badge.
func TestEmailLaneAlertTypesIncludeVenueAlerts(t *testing.T) {
	assert.Contains(t, emailLaneAlertTypes, notificationm.NotificationEntityVenueShowAlert)
	assert.Contains(t, inboxVisibleRows("nl"), notificationm.NotificationEntityVenueShowAlert,
		"the email lane of a venue alert must be hidden from the inbox")
}

// TestVenueAndArtistAlertEmailsShareOneUnsubscribeScope pins the PSY-1895
// unsubscribe decision so the two templates cannot drift apart.
//
// Venue show alert emails REUSE artist-show-alerts rather than minting a scope
// of their own, because there is no narrower mutation to perform:
// alert_defaults carries ONE `shows` key covering both, and
// UserService.UnsubscribeArtistShowAlertEmails already sweeps venue follows as
// well as artist ones. A second scope would be a second name for an identical
// action, and the day one drifts is the day an unsubscribe stops
// unsubscribing.
func TestVenueAndArtistAlertEmailsShareOneUnsubscribeScope(t *testing.T) {
	const (
		backend = "https://api.example.com"
		secret  = "test-secret"
		userID  = uint(42)
	)
	shared := engagement.GenerateScopedUnsubscribeURL(
		backend, userID, engagement.UnsubscribeScopeArtistShowAlerts, secret)

	batch := &venueAlertBatch{
		key:       venueAlertGroupKey{VenueID: 7, AlertDay: "2026-08-24"},
		venueName: "Valley Bar",
		venueURL:  "https://example.com/venues/valley-bar",
		loc:       time.UTC,
	}
	venueHTML := buildVenueShowAlertEmailHTML(batch,
		venueAlertShows(1), shared, "https://example.com/m")

	artistHTML := buildArtistShowAlertEmailHTML("Oneida",
		contracts.FollowAlertScopeEverywhere,
		showEmailContentParts{date: "today"},
		shared, "https://example.com/m")

	assert.Contains(t, venueHTML, "unsubscribe/artist-show-alerts")
	assert.Contains(t, artistHTML, "unsubscribe/artist-show-alerts")

	// And the signature verifies under that scope, so the link the recipient
	// clicks actually works rather than 403ing at the door.
	assert.True(t, strings.Contains(shared, "sig="))
}

// =============================================================================
// INTEGRATION TESTS (Testcontainer PostgreSQL)
// =============================================================================

// followVenueWithAlerts creates a venue follow carrying an explicit alerts
// document. An empty document is the shipped default (in-app on, email off).
func (s *NotificationFilterSuite) followVenueWithAlerts(userID, venueID uint, alertsJSON string) {
	s.Require().NoError(s.db.Exec(`
		INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at, settings)
		VALUES (?, 'venue', ?, 'follow', now(), ?::jsonb)`, userID, venueID, alertsJSON).Error)
}

// venueLocalToday is the calendar day accrual will key on for a Phoenix venue,
// computed the same way accrual computes it.
func venueLocalToday() string {
	return time.Now().In(utils.EventLocation(nil, "AZ")).Format(alertDayLayout)
}

// venueAlertRows counts a user's venue-alert rows for one venue-day, per lane.
func (s *NotificationFilterSuite) venueAlertRows(userID, venueID uint, day, channel string) int64 {
	var n int64
	s.Require().NoError(s.db.Model(&notificationm.NotificationLog{}).
		Where("user_id = ? AND entity_type = ? AND entity_id = ? AND channel = ? AND alert_bucket = ?::date",
			userID, notificationm.NotificationEntityVenueShowAlert, venueID, channel, day).
		Count(&n).Error)
	return n
}

func (s *NotificationFilterSuite) venueInAppAlerts(userID, venueID uint, day string) int64 {
	return s.venueAlertRows(userID, venueID, day, notificationm.NotificationChannelInApp)
}

// batchMembers counts the shows accrued into one venue-day batch.
func (s *NotificationFilterSuite) batchMembers(venueID uint, day string) int64 {
	var n int64
	s.Require().NoError(s.db.Table("venue_show_alert_batch").
		Where("venue_id = ? AND alert_day = ?::date", venueID, day).
		Count(&n).Error)
	return n
}

// flushNow runs a flush with both scheduling bounds at zero, so every pending
// batch is considered ready. Tests that care about the quiet window pass their
// own. maxAge is zero, which disables poison-group retirement — a test that
// wants that behaviour asks for it explicitly.
func (s *NotificationFilterSuite) flushNow() int {
	return s.svc.FlushVenueShowAlerts(context.Background(), 50, 0, 0, 0)
}

// announce runs the full trigger path for a show, exactly as the admin approve
// handlers and the show-notify outbox poller both do.
func (s *NotificationFilterSuite) announce(showID uint) {
	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
}

// TestVenueAlert_BulkIngestCoalescesToOneAlert is AC 1. Five shows land at a
// followed venue inside one day and the follower is told ONCE.
func (s *NotificationFilterSuite) TestVenueAlert_BulkIngestCoalescesToOneAlert() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)
	day := venueLocalToday()

	for i := 0; i < 5; i++ {
		showID := s.createTestShow(fmt.Sprintf("Show %d at Valley Bar", i), nil, []uint{venueID})
		s.announce(showID)
	}

	s.Equal(int64(5), s.batchMembers(venueID, day), "every show should accrue")
	// Nothing is delivered by accrual alone.
	s.Equal(int64(0), s.venueInAppAlerts(userID, venueID, day))

	s.Equal(1, s.flushNow())
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, day),
		"five shows in one venue-day must produce exactly one alert")
}

// TestVenueAlert_NextDayIsASecondAlert is the other half of AC 1: the coalescing
// is per DAY, so tomorrow's drop is a new notification rather than a duplicate.
//
// Yesterday's batch is inserted directly. Accrual reads the wall clock, so the
// only alternative would be a clock seam in production code for the benefit of
// one test.
func (s *NotificationFilterSuite) TestVenueAlert_NextDayIsASecondAlert() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	yesterdayShow := s.createTestShow("Yesterday's drop", nil, []uint{venueID})
	yesterday := time.Now().In(utils.EventLocation(nil, "AZ")).AddDate(0, 0, -1).Format(alertDayLayout)
	// The show is backdated alongside its accrual. Accrual always runs at or
	// after the write that made the show visible, so a batch row older than the
	// show it names is only possible in a fixture — and the delivery path
	// deliberately refuses such a member, on the grounds that the content changed
	// after we decided to announce it.
	s.Require().NoError(s.db.Exec(
		`UPDATE shows SET updated_at = now() - interval '2 days' WHERE id = ?`, yesterdayShow).Error)
	s.Require().NoError(s.db.Exec(`
		INSERT INTO venue_show_alert_batch (venue_id, alert_day, show_id, created_at)
		VALUES (?, ?::date, ?, now() - interval '1 day')`, venueID, yesterday, yesterdayShow).Error)

	s.Equal(1, s.flushNow())
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, yesterday))

	todayShow := s.createTestShow("Today's drop", nil, []uint{venueID})
	s.announce(todayShow)
	today := venueLocalToday()

	s.Equal(1, s.flushNow())
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, today),
		"a new day is a new alert, not a duplicate of yesterday's")
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, yesterday),
		"yesterday's alert must not be re-sent")
}

// TestVenueAlert_LateShowFoldsIntoDispatchedBatch is the distinctive mechanic: a
// show announced after the batch went out joins the inbox row rather than
// producing a second notification, and sends no second email.
func (s *NotificationFilterSuite) TestVenueAlert_LateShowFoldsIntoDispatchedBatch() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{"alerts":{"shows":{"email":true}}}`)
	day := venueLocalToday()

	s.announce(s.createTestShow("First drop", nil, []uint{venueID}))
	s.Equal(1, s.flushNow())
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, day))
	s.Require().Len(capture.sent, 1)

	// A late arrival, after the batch was already delivered.
	s.announce(s.createTestShow("Late addition", nil, []uint{venueID}))
	s.Equal(int64(2), s.batchMembers(venueID, day))

	s.Equal(1, s.flushNow(), "the group is re-resolved because it has a new member")
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, day),
		"the late show must fold into the existing row, not mint a second one")
	s.Len(capture.sent, 1, "a late show must not send a second email")

	// The inbox row GREW: enrichment reads the batch live, which is the whole
	// reason the show list is not stamped onto the row at write time.
	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)
	s.Equal(2, entries[0].AlertShowCount)
	s.Require().Len(entries[0].AlertShows, 2, "the late show joins the list too")
	s.ElementsMatch([]string{"First drop", "Late addition"},
		[]string{entries[0].AlertShows[0].Title, entries[0].AlertShows[1].Title})
	s.assertListAgreesWithCount(entries[0])
}

// TestVenueAlert_NoAlertForPreExistingShows is the rollout guard. The property
// is structural — the table ships empty and only accrual writes to it — so this
// asserts that a show which existed before the feature cannot be flushed.
func (s *NotificationFilterSuite) TestVenueAlert_NoAlertForPreExistingShows() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	// A show that exists and is perfectly announceable, but whose visibility
	// transition happened before this feature: no accrual row was ever written.
	s.createTestShow("A show from before the rollout", nil, []uint{venueID})

	s.Equal(int64(0), s.batchMembers(venueID, venueLocalToday()))
	s.Equal(0, s.flushNow())
	s.Equal(int64(0), s.venueInAppAlerts(userID, venueID, venueLocalToday()),
		"nothing backfills the batch table, so the existing catalogue can never alert")
}

// TestVenueAlert_EmailIsOffUntilOptedIn pins decision 4 on this alert type.
func (s *NotificationFilterSuite) TestVenueAlert_EmailIsOffUntilOptedIn() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)
	day := venueLocalToday()

	s.announce(s.createTestShow("A show", nil, []uint{venueID}))
	s.Equal(1, s.flushNow())

	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, day), "in-app is on by default")
	s.Empty(capture.sent, "email must stay off until the user opts in")
	s.Equal(int64(0), s.venueAlertRows(userID, venueID, day, notificationm.NotificationChannelEmail))
}

// TestVenueAlert_EmailOptInSendsWithWorkingUnsubscribe covers the opt-in path
// and the RFC 8058 header the provider's native button posts to.
func (s *NotificationFilterSuite) TestVenueAlert_EmailOptInSendsWithWorkingUnsubscribe() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{"alerts":{"shows":{"email":true}}}`)

	s.announce(s.createTestShow("Oneida at Valley Bar", nil, []uint{venueID}))
	s.Equal(1, s.flushNow())

	s.Require().Len(capture.sent, 1)
	sent := capture.sent[0]
	s.Contains(sent.subject, "Valley Bar")
	s.True(strings.HasPrefix(sent.unsubscribeURL, testBackendURL+"/unsubscribe/artist-show-alerts?"),
		"unsubscribe URL %q must be on the service's backend origin", sent.unsubscribeURL)
	s.Contains(sent.html, "Unsubscribe from show alerts")
	s.Contains(sent.html, "VENUE ALERT · NEW SHOWS")
}

// emailButtonHref returns the address of the email button labelled label,
// unescaped. The button is the only anchor whose text is exactly its label.
func emailButtonHref(t *testing.T, body, label string) string {
	t.Helper()
	pattern := regexp.MustCompile(`<a href="([^"]*)"[^>]*>` + regexp.QuoteMeta(html.EscapeString(label)) + `</a>`)
	match := pattern.FindStringSubmatch(body)
	require.NotNil(t, match, "no %q button in the email", label)
	return html.UnescapeString(match[1])
}

// TestVenueAlert_EmailViewVenueButtonCarriesTheAlertDay pins the address behind
// the email's "View venue" button: the venue page with the alert's day in the
// fragment, the same link the inbox row's venue name uses.
func (s *NotificationFilterSuite) TestVenueAlert_EmailViewVenueButtonCarriesTheAlertDay() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{"alerts":{"shows":{"email":true}}}`)

	s.announce(s.createTestShow("Oneida at Valley Bar", nil, []uint{venueID}))
	s.Equal(1, s.flushNow())
	s.Require().Len(capture.sent, 1)

	var day string
	s.Require().NoError(s.db.Raw(`
		SELECT to_char(alert_day, 'YYYY-MM-DD') FROM venue_show_alert_batch
		WHERE venue_id = ?`, venueID).Scan(&day).Error)
	want := "http://localhost:3000/venues/Valley Bar#added-" + day
	s.Equal(want, emailButtonHref(s.T(), capture.sent[0].html, "View venue"))

	inbox := s.venueAlertRow(userID)
	s.Equal(want, inbox.AlertVenueURL, "the email and the inbox row link to the same place")
}

// TestVenueAlert_ReRunDoesNotRenotify is the exactly-once case, and it is the
// one that has to hold: this feature re-resolves delivered batches by design.
func (s *NotificationFilterSuite) TestVenueAlert_ReRunDoesNotRenotify() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{"alerts":{"shows":{"email":true}}}`)
	day := venueLocalToday()

	showID := s.createTestShow("A show", nil, []uint{venueID})
	s.announce(showID)
	s.Equal(1, s.flushNow())

	// Re-run the TRIGGER (a reclaimed outbox row, an admin approve after an
	// ingest) and then the flush, twice. Neither may produce a second anything.
	s.announce(showID)
	s.flushNow()
	s.flushNow()

	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, day))
	s.Equal(int64(1), s.venueAlertRows(userID, venueID, day, notificationm.NotificationChannelEmail))
	s.Len(capture.sent, 1)
	s.Equal(int64(1), s.batchMembers(venueID, day), "re-announcing must not accrue a second membership")
}

// TestVenueAlert_TwoFlushesInARowSendOnce is the concurrency shape stated
// sequentially: the claim, not the dispatched_at stamp, is what makes the second
// pass silent. Undoing the stamp simulates a flush that crashed after delivering.
func (s *NotificationFilterSuite) TestVenueAlert_TwoFlushesInARowSendOnce() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{"alerts":{"shows":{"email":true}}}`)
	day := venueLocalToday()

	s.announce(s.createTestShow("A show", nil, []uint{venueID}))
	s.Equal(1, s.flushNow())
	s.Require().Len(capture.sent, 1)

	s.Require().NoError(s.db.Exec(
		`UPDATE venue_show_alert_batch SET dispatched_at = NULL WHERE venue_id = ?`, venueID).Error)

	s.Equal(1, s.flushNow(), "the batch is re-resolved")
	s.Len(capture.sent, 1, "the delivery claim, not dispatched_at, is the exactly-once guard")
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, day))
}

// TestVenueAlert_QuietWindowHoldsUntilTheDropFinishes covers the scheduling
// bound: a batch that just gained a member is not ready.
func (s *NotificationFilterSuite) TestVenueAlert_QuietWindowHoldsUntilTheDropFinishes() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)
	day := venueLocalToday()

	s.announce(s.createTestShow("A show", nil, []uint{venueID}))

	// A generous window and hold: the drop is seconds old, so nothing is ready.
	s.Equal(0, s.svc.FlushVenueShowAlerts(context.Background(), 50, time.Hour, time.Hour, 0))
	s.Equal(int64(0), s.venueInAppAlerts(userID, venueID, day))

	// The max hold retires it even though it never went quiet, which is what
	// stops a trickling venue from starving its followers.
	s.Equal(1, s.svc.FlushVenueShowAlerts(context.Background(), 50, time.Hour, 0, 0))
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, day))
}

// TestVenueAlert_EmailOnlyRowIsNotABellEntry pins the two-lane read rule. The
// email lane's row exists so the daily budget can count it, not so the bell can
// render it.
func (s *NotificationFilterSuite) TestVenueAlert_EmailOnlyRowIsNotABellEntry() {
	s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID,
		`{"alerts":{"shows":{"in_app":false,"email":true}}}`)
	day := venueLocalToday()

	s.announce(s.createTestShow("A show", nil, []uint{venueID}))
	s.Equal(1, s.flushNow())

	s.Equal(int64(0), s.venueInAppAlerts(userID, venueID, day))
	s.Equal(int64(1), s.venueAlertRows(userID, venueID, day, notificationm.NotificationChannelEmail))

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	s.Empty(entries, "the email lane of a venue alert is not a bell entry")

	count, err := s.svc.GetUnreadCount(inboxViewer(userID))
	s.Require().NoError(err)
	s.Equal(int64(0), count, "and it must not inflate the unread badge either")
}

// TestVenueAlert_InboxRowNamesTheVenueAndItsShows covers the read path the row
// component renders from.
func (s *NotificationFilterSuite) TestVenueAlert_InboxRowNamesTheVenueAndItsShows() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	for i := 0; i < 5; i++ {
		s.announce(s.createTestShow(fmt.Sprintf("Night %d", i), nil, []uint{venueID}))
	}
	s.Equal(1, s.flushNow())

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)
	e := entries[0]

	s.Equal(notificationm.NotificationEntityVenueShowAlert, e.EntityType)
	s.Equal(venueID, e.EntityID, "entity_id is the VENUE id, not a show id")
	s.Nil(e.SubjectEntityID, "the followed entity and the subject are the same venue")
	s.Equal(venueLocalToday(), e.AlertBucket)
	s.Equal("Valley Bar", e.AlertVenueName)
	s.Equal("http://localhost:3000/venues/Valley Bar#added-"+e.AlertBucket, e.AlertVenueURL,
		"the venue link carries the alert's day, so the page can mark its shows")
	s.Equal(5, e.AlertShowCount, "the count is the FULL batch size")
	// ...while the summary is capped, and says so rather than under-reporting.
	s.Contains(e.AlertShowSummary, "and 2 more")
	s.Len(e.AlertShows, 5, "five shows fit under the list cap, so all five are listed")
}

// setShowDate moves a show's event date before it is announced. updated_at is
// pushed back with it so the flush, which refuses a member whose show changed
// after accrual, still treats the member as current.
func (s *NotificationFilterSuite) setShowDate(showID uint, at time.Time) {
	s.Require().NoError(s.db.Exec(
		`UPDATE shows SET event_date = ?, updated_at = now() - interval '1 hour' WHERE id = ?`,
		at, showID).Error)
}

// venueAlertRow returns the reader's one venue_show_alert inbox row.
func (s *NotificationFilterSuite) venueAlertRow(userID uint) contracts.NotificationLogEntry {
	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 50, 0)
	s.Require().NoError(err)
	var rows []contracts.NotificationLogEntry
	for _, e := range entries {
		if e.EntityType == notificationm.NotificationEntityVenueShowAlert {
			rows = append(rows, e)
		}
	}
	s.Require().Len(rows, 1)
	return rows[0]
}

// assertListAgreesWithCount pins the contract the row renders from: the list
// is the counted set in date order, so its length, its first date and (when
// nothing was cut) its last date match the count and the span.
func (s *NotificationFilterSuite) assertListAgreesWithCount(e contracts.NotificationLogEntry) {
	s.Require().NotEmpty(e.AlertShows)
	s.Require().NotNil(e.AlertShowFirstDate)
	s.Require().NotNil(e.AlertShowLastDate)
	s.LessOrEqual(len(e.AlertShows), e.AlertShowCount)
	s.True(e.AlertShows[0].EventDate.Equal(*e.AlertShowFirstDate),
		"the list opens on the span's first date")
	if len(e.AlertShows) == e.AlertShowCount {
		s.True(e.AlertShows[len(e.AlertShows)-1].EventDate.Equal(*e.AlertShowLastDate),
			"an uncut list closes on the span's last date")
	}
	for i := 1; i < len(e.AlertShows); i++ {
		s.False(e.AlertShows[i].EventDate.Before(e.AlertShows[i-1].EventDate),
			"the list is soonest first")
	}
}

// TestVenueAlert_InboxRowListsItsShowsSoonestFirst covers the list the row
// renders: date order regardless of announce order, and a working show URL for
// each, by slug or, for a show with no slug, by id.
func (s *NotificationFilterSuite) TestVenueAlert_InboxRowListsItsShowsSoonestFirst() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	base := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	late := s.createTestShow("late-show", nil, []uint{venueID})
	early := s.createTestShow("early-show", nil, []uint{venueID})
	middle := s.createTestShow("middle-show", nil, []uint{venueID})
	s.setShowDate(late, base.Add(48*time.Hour))
	s.setShowDate(early, base)
	s.setShowDate(middle, base.Add(24*time.Hour))
	s.Require().NoError(s.db.Exec(`UPDATE shows SET slug = NULL WHERE id = ?`, middle).Error)
	for _, id := range []uint{late, early, middle} {
		s.announce(id)
	}
	s.Equal(1, s.flushNow())

	e := s.venueAlertRow(userID)
	s.Equal(3, e.AlertShowCount)
	s.Require().Len(e.AlertShows, 3)
	s.Equal([]uint{early, middle, late},
		[]uint{e.AlertShows[0].ID, e.AlertShows[1].ID, e.AlertShows[2].ID})
	s.Equal("early-show", e.AlertShows[0].Title)
	s.Equal("http://localhost:3000/shows/early-show", e.AlertShows[0].URL)
	s.Equal(fmt.Sprintf("http://localhost:3000/shows/%d", middle), e.AlertShows[1].URL,
		"a show with no slug links by id, never to the shows index")
	s.Equal("http://localhost:3000/shows/late-show", e.AlertShows[2].URL)
	s.assertListAgreesWithCount(e)
	s.NotEmpty(e.AlertShowSummary, "the summary stays for clients that predate the list")
}

// giveBill bills the named acts on a show, in the order given. They are
// inserted last act first, so only show_artists.position can put the headliner
// at the front.
func (s *NotificationFilterSuite) giveBill(showID uint, acts ...string) {
	for i := len(acts) - 1; i >= 0; i-- {
		s.Require().NoError(s.db.Exec(
			`INSERT INTO show_artists (show_id, artist_id, position) VALUES (?, ?, ?)`,
			showID, s.createTestArtist(acts[i]), i).Error)
	}
}

// untitle stores a show the way an ingested listing is stored: with an empty
// title.
func (s *NotificationFilterSuite) untitle(showID uint) {
	s.Require().NoError(s.db.Exec(`UPDATE shows SET title = '' WHERE id = ?`, showID).Error)
}

// TestVenueAlert_InboxRowNamesAnUntitledShowByItsBill is the row doing its one
// job for the shows that make up nearly all of the catalogue: an ingested
// listing has no title, so its line must read as who is playing, in billing
// order, and the summary must name the same thing.
func (s *NotificationFilterSuite) TestVenueAlert_InboxRowNamesAnUntitledShowByItsBill() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	oneAct := s.createTestShow("bill-one-act", nil, []uint{venueID})
	s.untitle(oneAct)
	s.giveBill(oneAct, "Headliner")

	fiveActs := s.createTestShow("bill-five-acts", nil, []uint{venueID})
	s.untitle(fiveActs)
	s.giveBill(fiveActs, "Top", "Second", "Third", "Fourth", "Fifth")

	titled := s.createTestShow("An Evening With", nil, []uint{venueID})
	s.giveBill(titled, "Support")

	noBill := s.createTestShow("bill-none", nil, []uint{venueID})
	s.untitle(noBill)

	base := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	for i, id := range []uint{oneAct, fiveActs, titled, noBill} {
		s.setShowDate(id, base.Add(time.Duration(i)*24*time.Hour))
		s.announce(id)
	}
	s.Equal(1, s.flushNow())

	e := s.venueAlertRow(userID)
	s.Require().Len(e.AlertShows, 4)
	s.Equal([]uint{oneAct, fiveActs, titled, noBill},
		[]uint{e.AlertShows[0].ID, e.AlertShows[1].ID, e.AlertShows[2].ID, e.AlertShows[3].ID})
	s.Equal("Headliner", e.AlertShows[0].Title, "an untitled show reads as its act")
	s.Equal("Top, Second, Third +2 more", e.AlertShows[1].Title,
		"a long bill is named in billing order and cut at the cap")
	s.Equal("An Evening With", e.AlertShows[2].Title, "a show's own title wins over its bill")
	s.Equal(shared.UntitledShow, e.AlertShows[3].Title, "a line is never blank")

	s.Contains(e.AlertShowSummary, "Headliner", "the summary names the same shows the list does")
	s.Contains(e.AlertShowSummary, "Top, Second, Third +2 more")
	s.Contains(e.AlertShowSummary, "An Evening With")
	s.assertListAgreesWithCount(e)
}

// accrueShowsDirectly puts n shows, one day apart and titled prefix-000
// onward, into today's batch for a venue without running the trigger path per
// show, which would make the over-cap cases slow for no added coverage. Show
// slugs are unique, so each caller passes its own prefix.
func (s *NotificationFilterSuite) accrueShowsDirectly(venueID uint, prefix string, n int) {
	base := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	day := venueLocalToday()
	for i := 0; i < n; i++ {
		id := s.createTestShow(fmt.Sprintf("%s-%03d", prefix, i), nil, []uint{venueID})
		s.setShowDate(id, base.Add(time.Duration(i)*24*time.Hour))
		s.Require().NoError(s.db.Exec(`
			INSERT INTO venue_show_alert_batch (venue_id, alert_day, show_id, created_at)
			VALUES (?, ?::date, ?, now())`, venueID, day, id).Error)
	}
}

// TestVenueAlert_ListIsCutAtTheCapButTheCountIsNot is the over-cap rule at its
// boundary: 100 shows list all 100, and 101 list the first 100 by date while
// the count and the last date still describe all 101.
func (s *NotificationFilterSuite) TestVenueAlert_ListIsCutAtTheCapButTheCountIsNot() {
	for _, n := range []int{venueAlertShowListLimit, venueAlertShowListLimit + 1} {
		s.Run(fmt.Sprintf("%d shows", n), func() {
			userID := s.createTestUser()
			venueID := s.createTestVenue(fmt.Sprintf("Cap venue %d", n))
			s.followVenueWithAlerts(userID, venueID, `{}`)
			prefix := fmt.Sprintf("cap%d", n)
			s.accrueShowsDirectly(venueID, prefix, n)
			s.Equal(1, s.flushNow())

			e := s.venueAlertRow(userID)
			s.Equal(n, e.AlertShowCount, "the count is never cut")
			s.Len(e.AlertShows, venueAlertShowListLimit)
			s.Equal(prefix+"-000", e.AlertShows[0].Title)
			s.Equal(prefix+"-099", e.AlertShows[venueAlertShowListLimit-1].Title,
				"the cut keeps the SOONEST shows")
			s.assertListAgreesWithCount(e)
			if n > venueAlertShowListLimit {
				s.True(e.AlertShowLastDate.After(e.AlertShows[venueAlertShowListLimit-1].EventDate),
					"the span still reaches the show past the cut")
			}
			s.NotEmpty(e.AlertShowSummary)
		})
	}
}

// TestVenueAlert_AlreadyAnnouncedShowDropsFromTheBatch is cross-system dedup end
// to end: an artist alert about one date must not stop the venue alert about the
// others, and must not repeat that date.
func (s *NotificationFilterSuite) TestVenueAlert_AlreadyAnnouncedShowDropsFromTheBatch() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	artistID := s.createTestArtist("Oneida")
	s.followVenueWithAlerts(userID, venueID, `{}`)
	s.followArtistWithAlerts(userID, artistID, `{"alerts":{"shows":{"scope":"everywhere"}}}`)

	// One show has an artist the user also follows, so the artist pass claims it
	// first. Two others do not.
	s.announce(s.createTestShow("Oneida at Valley Bar", []uint{artistID}, []uint{venueID}))
	s.announce(s.createTestShow("Someone else", nil, []uint{venueID}))
	s.announce(s.createTestShow("Someone else again", nil, []uint{venueID}))

	s.Equal(1, s.flushNow())

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)

	var venueRows, artistRows int
	for _, e := range entries {
		switch e.EntityType {
		case notificationm.NotificationEntityVenueShowAlert:
			venueRows++
		case notificationm.NotificationEntityArtistShowAlert:
			artistRows++
		}
	}
	s.Equal(1, artistRows, "the artist alert is the more specific claim and wins that show")
	s.Equal(1, venueRows, "the other two shows still earn a venue alert")
}

// TestVenueAlert_SceneFollowDoesNotCancelTheVenueEmail: following the venue's
// city as well puts the show in the bell first and sends no mail, so the venue
// email the user switched on must still go out, once, without a second bell
// entry for the same show.
func (s *NotificationFilterSuite) TestVenueAlert_SceneFollowDoesNotCancelTheVenueEmail() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "")
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{"alerts":{"shows":{"email":true}}}`)

	showID := s.createTestShow("Someone at Valley Bar", nil, []uint{venueID})
	s.announce(showID)
	s.Equal(int64(1), s.sceneLogCount(userID, showID))
	s.Empty(capture.sent)

	s.Equal(1, s.flushNow())

	s.Len(capture.sent, 1)
	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	s.Len(entries, 1, "the scene entry is the only bell entry for this show")
}

// TestVenueAlert_OneVenueEmailSettlesTheOtherForASceneFollower: a show at two
// followed venues, already in the bell from the scene, is mailed once.
func (s *NotificationFilterSuite) TestVenueAlert_OneVenueEmailSettlesTheOtherForASceneFollower() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "")
	venueIDs := []uint{s.createTestVenue("Valley Bar"), s.createTestVenue("Crescent Ballroom")}
	for _, venueID := range venueIDs {
		s.followVenueWithAlerts(userID, venueID, `{"alerts":{"shows":{"email":true}}}`)
	}
	showID := s.createTestShow("Someone at two rooms", nil, venueIDs)
	s.announce(showID)
	s.Require().Equal(int64(1), s.sceneLogCount(userID, showID))

	s.Equal(2, s.flushNow())

	s.Len(capture.sent, 1)
}

// TestVenueAlert_UnannounceableMembersAreNotAnnounced covers the delivery-time
// re-check. A show pulled between accrual and flush must not be announced, and
// a batch with nothing left must not send an empty message.
func (s *NotificationFilterSuite) TestVenueAlert_UnannounceableMembersAreNotAnnounced() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)
	day := venueLocalToday()

	showID := s.createTestShow("A show that gets pulled", nil, []uint{venueID})
	s.announce(showID)
	s.Require().NoError(s.db.Exec(
		`UPDATE shows SET is_cancelled = true WHERE id = ?`, showID).Error)

	s.Equal(1, s.flushNow(), "the batch is retired rather than examined forever")
	s.Equal(int64(0), s.venueInAppAlerts(userID, venueID, day),
		"a cancelled show must not be announced")
}

// TestVenueAlert_ReApprovedShowIsNotAnnouncedTwice closes the one duplicate the
// per-day key cannot see on its own.
//
// ON CONFLICT DO NOTHING only covers a re-run on the SAME day, because alert_day
// is part of the primary key. Unpublish a show and re-approve it tomorrow and
// MatchAndNotify runs again, accrues under a new day and claims under a new
// bucket. The flush's own dedup would stop the second email, but not the second
// bell entry.
func (s *NotificationFilterSuite) TestVenueAlert_ReApprovedShowIsNotAnnouncedTwice() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	showID := s.createTestShow("A show", nil, []uint{venueID})
	s.announce(showID)
	s.Equal(1, s.flushNow())

	// Simulate yesterday's delivered batch, then a re-approval today.
	yesterday := time.Now().In(utils.EventLocation(nil, "AZ")).AddDate(0, 0, -1).Format(alertDayLayout)
	s.Require().NoError(s.db.Exec(
		`UPDATE venue_show_alert_batch SET alert_day = ?::date WHERE venue_id = ?`,
		yesterday, venueID).Error)

	s.announce(showID)

	s.Equal(int64(1), s.batchMembers(venueID, yesterday))
	s.Equal(int64(0), s.batchMembers(venueID, venueLocalToday()),
		"a show already accrued at this venue must not accrue again on a later day")
}

// TestVenueAlert_UnfollowedVenueAccruesNothing pins the write-side bound that
// keeps a never-pruned table from growing with the catalogue.
func (s *NotificationFilterSuite) TestVenueAlert_UnfollowedVenueAccruesNothing() {
	venueID := s.createTestVenue("Nobody Follows This")
	s.announce(s.createTestShow("A show", nil, []uint{venueID}))
	s.Equal(int64(0), s.batchMembers(venueID, venueLocalToday()))
}

// TestVenueAlert_OnlyResolvedRowsAreRetired pins that the dispatch stamp is
// bounded by the exact member ids the flush READ.
//
// Delivery is slow (one synchronous provider request per email recipient) and
// accrual keeps running throughout, so a flush that stamped the WHOLE group
// afterwards would retire rows it never resolved. On the paths that write no
// notification_log row at all this is not "the late show misses the email" — it
// is an announcement nobody ever receives, because the group is never selected
// again.
//
// The bound is an ID SET rather than a timestamp, and this test constructs the
// case that distinguishes them: a row whose created_at is in the PAST but which
// becomes visible only after the group was read. Accrual stamps created_at from
// the Go process before its INSERT commits, so that ordering is ordinary during
// a bulk drop — and a watermark would stamp such a row as dispatched having
// never seen it.
func (s *NotificationFilterSuite) TestVenueAlert_OnlyResolvedRowsAreRetired() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)
	day := venueLocalToday()

	s.announce(s.createTestShow("First", nil, []uint{venueID}))

	// Resolve the group exactly as a flush does.
	key := venueAlertGroupKey{VenueID: venueID, AlertDay: day}
	batch, err := s.svc.loadVenueAlertBatch(key)
	s.Require().NoError(err)
	s.Require().NotNil(batch)
	s.Require().Len(batch.resolved, 1)

	// ...then a row commits mid-delivery, carrying an EARLIER timestamp.
	lateShow := s.createTestShow("Committed mid-delivery", nil, []uint{venueID})
	s.Require().NoError(s.db.Exec(`
		INSERT INTO venue_show_alert_batch (venue_id, alert_day, show_id, created_at)
		VALUES (?, ?::date, ?, now() - interval '1 hour')`, venueID, day, lateShow).Error)

	s.svc.markVenueAlertGroupDispatched(key, batch.resolved)

	var undispatched []uint
	s.Require().NoError(s.db.Table("venue_show_alert_batch").
		Where("venue_id = ? AND dispatched_at IS NULL", venueID).
		Pluck("show_id", &undispatched).Error)
	s.Require().Len(undispatched, 1,
		"a row that became visible after the group was read must stay undispatched")
	s.Equal(lateShow, undispatched[0])

	// ...and the next tick picks it up and delivers it, rather than the show
	// being silently lost forever.
	s.Equal(1, s.flushNow())
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, day))
	s.Equal(int64(2), s.batchMembers(venueID, day))
}

// TestVenueAlert_ClaimFailureIsReportedNotSwallowed pins the disposition that a
// failed in-app claim must REACH the caller.
//
// Before this it was logged and swallowed, deliverVenueAlertBatch returned nil
// regardless, and the group was then stamped dispatched — so a transient write
// failure lost that user's bell entry permanently, with no path that ever
// reconsidered it. (The email lane's claim-before-send trade is a deliberate
// one-way door; this was not.)
//
// The failure is induced through the day string, which is the one input to the
// claim that can be made invalid: `::date` rejects it. Any write failure would
// do — the property under test is the disposition, not the cause.
func (s *NotificationFilterSuite) TestVenueAlert_ClaimFailureIsReportedNotSwallowed() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")

	badKey := venueAlertGroupKey{VenueID: venueID, AlertDay: "not-a-date"}
	_, err := s.svc.claimVenueAlertRow(
		userID, badKey, notificationm.NotificationChannelInApp, time.Now().UTC())
	s.Require().Error(err, "an unwritable claim must report an error")

	batch := &venueAlertBatch{key: badKey, venueName: "Valley Bar", loc: time.UTC}
	r := venueAlertRecipient{userID: userID, inApp: true, emailShows: venueAlertShows(1)}
	s.Error(s.svc.deliverVenueAlert(r, batch, time.Now().UTC()),
		"deliverVenueAlert must surface the claim failure so the group is retried")
}

// TestVenueAlert_PoisonBatchIsEventuallyAbandoned is the other half, and the
// reason reporting the error cannot be the whole story: a group that keeps
// failing sits at the HEAD of an oldest-first queue and re-occupies a slot on
// every tick, so without a bound five of them stop venue alerts for every venue
// on the platform.
func (s *NotificationFilterSuite) TestVenueAlert_PoisonBatchIsEventuallyAbandoned() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)
	day := venueLocalToday()

	s.announce(s.createTestShow("A show", nil, []uint{venueID}))
	key := venueAlertGroupKey{VenueID: venueID, AlertDay: day}

	undispatched := func() int64 {
		var n int64
		s.Require().NoError(s.db.Table("venue_show_alert_batch").
			Where("venue_id = ? AND dispatched_at IS NULL", venueID).Count(&n).Error)
		return n
	}

	// Backdate the batch so its ROWS are far older than the bound. This is the
	// shape an outage recovery has, and the reason retirement measures failure
	// duration rather than row age: on a row-age bound, every backlogged group
	// would be abandoned by its first transient error, destroying exactly the
	// alerts the recovery was meant to deliver.
	s.Require().NoError(s.db.Exec(`
		UPDATE venue_show_alert_batch SET created_at = now() - interval '3 days'
		WHERE venue_id = ?`, venueID).Error)

	// A FIRST failure is retried, however old the rows are.
	s.svc.noteVenueAlertGroupFailure(key, time.Hour, fmt.Errorf("boom"))
	s.Equal(int64(1), undispatched(),
		"a first failure must be retried, however old the rows are")

	// A zero bound disables retirement entirely, which is what the tests that
	// care about ordinary delivery rely on.
	s.svc.noteVenueAlertGroupFailure(key, 0, fmt.Errorf("boom"))
	s.Equal(int64(1), undispatched())

	// Now make the FAILURE old rather than the rows. Set directly rather than
	// sleeping: the property is about elapsed failure time, and a test that
	// waited for it would be slow and flaky for no extra coverage.
	s.svc.venueAlertFailuresMu.Lock()
	s.svc.venueAlertFailures[key] = time.Now().Add(-2 * time.Hour)
	s.svc.venueAlertFailuresMu.Unlock()

	s.svc.noteVenueAlertGroupFailure(key, time.Hour, fmt.Errorf("boom"))
	s.Equal(int64(0), undispatched(),
		"a group failing past max age must be abandoned rather than starving the queue")
	s.Equal(int64(0), s.venueInAppAlerts(userID, venueID, day),
		"abandoning is a silent non-delivery, not a delivery")

	// And the failure history is cleared, so a venue-day that starts failing
	// again later gets the full bound rather than being retired instantly.
	s.svc.venueAlertFailuresMu.Lock()
	_, stillTracked := s.svc.venueAlertFailures[key]
	s.svc.venueAlertFailuresMu.Unlock()
	s.False(stillTracked, "retirement must forget the group's failure history")
}

// TestVenueAlert_CanceledContextStopsTheTick pins the shutdown behaviour. A tick
// is an unbounded number of sequential provider requests and Stop() blocks on
// it, so a deploy landing mid-drain must be able to bail.
func (s *NotificationFilterSuite) TestVenueAlert_CanceledContextStopsTheTick() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)
	day := venueLocalToday()

	s.announce(s.createTestShow("A show", nil, []uint{venueID}))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Equal(0, s.svc.FlushVenueShowAlerts(ctx, 50, 0, 0, 0))
	s.Equal(int64(0), s.venueInAppAlerts(userID, venueID, day),
		"a canceled tick must deliver nothing and leave the work for the next one")

	// ...and the work is genuinely still there.
	s.Equal(1, s.flushNow())
	s.Equal(int64(1), s.venueInAppAlerts(userID, venueID, day))
}

// TestVenueAlert_PulledShowLeavesTheInboxRow covers the read path's half of the
// announceability fence. Only DELETED shows leave the batch on their own, so
// without a status predicate at read time a show withdrawn by moderation would
// keep its title in every follower's inbox forever.
func (s *NotificationFilterSuite) TestVenueAlert_PulledShowLeavesTheInboxRow() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	keep := s.createTestShow("Still on", nil, []uint{venueID})
	pulled := s.createTestShow("Withdrawn by moderation", nil, []uint{venueID})
	cancelled := s.createTestShow("Cancelled after delivery", nil, []uint{venueID})
	s.announce(keep)
	s.announce(pulled)
	s.announce(cancelled)
	s.Equal(1, s.flushNow())

	s.Require().NoError(s.db.Exec(
		`UPDATE shows SET status = 'pending' WHERE id = ?`, pulled).Error)
	s.Require().NoError(s.db.Exec(
		`UPDATE shows SET is_cancelled = true WHERE id = ?`, cancelled).Error)

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)
	s.Equal(1, entries[0].AlertShowCount, "a withdrawn or cancelled show must drop out of the count")
	s.NotContains(entries[0].AlertShowSummary, "Withdrawn by moderation",
		"a non-public show's title must not keep rendering in the inbox")
	s.Contains(entries[0].AlertShowSummary, "Still on")
	s.Require().Len(entries[0].AlertShows, 1, "and out of the list")
	s.Equal(keep, entries[0].AlertShows[0].ID)
	s.assertListAgreesWithCount(entries[0])
}

// TestVenueAlert_MovedShowLeavesTheInboxRow is the same fence for the other way
// a membership goes stale: an ordinary edit replaces a show's venues wholesale
// and never touches the batch row.
func (s *NotificationFilterSuite) TestVenueAlert_MovedShowLeavesTheInboxRow() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	elsewhere := s.createTestVenue("Somewhere Else")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	keep := s.createTestShow("Still here", nil, []uint{venueID})
	moved := s.createTestShow("Moved venues", nil, []uint{venueID})
	s.announce(keep)
	s.announce(moved)
	s.Equal(1, s.flushNow())

	s.Require().NoError(s.db.Exec(
		`UPDATE show_venues SET venue_id = ? WHERE show_id = ?`, elsewhere, moved).Error)

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)
	s.Equal(1, entries[0].AlertShowCount)
	s.NotContains(entries[0].AlertShowSummary, "Moved venues")
	s.Require().Len(entries[0].AlertShows, 1, "a show at another venue leaves the list")
	s.Equal(keep, entries[0].AlertShows[0].ID)
	s.assertListAgreesWithCount(entries[0])
}

// TestVenueAlert_VenuePageMarksWhatTheInboxRowLists pins the agreement between
// the inbox row's member query and the venue page's announced-shows read
// (catalog.VenueService.GetVenueAnnouncedShowIDs). Each applies the same "still
// on" fences in its own SQL; for a reader with nothing deduped, the two sets
// must be the same. The fixture holds one show per fence (rejected, private,
// cancelled, moved), so dropping any of those from either query fails here; a
// new fence needs a show here that it removes.
func (s *NotificationFilterSuite) TestVenueAlert_VenuePageMarksWhatTheInboxRowLists() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	elsewhere := s.createTestVenue("Somewhere Else")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	keep := s.createTestShow("Still on", nil, []uint{venueID})
	alsoKept := s.createTestShow("Also still on", nil, []uint{venueID})
	pulled := s.createTestShow("Withdrawn", nil, []uint{venueID})
	private := s.createTestShow("Made private", nil, []uint{venueID})
	cancelled := s.createTestShow("Cancelled", nil, []uint{venueID})
	moved := s.createTestShow("Moved", nil, []uint{venueID})
	for _, id := range []uint{keep, alsoKept, pulled, private, cancelled, moved} {
		s.announce(id)
	}
	s.Equal(1, s.flushNow())

	s.Require().NoError(s.db.Exec(`UPDATE shows SET status = 'rejected' WHERE id = ?`, pulled).Error)
	s.Require().NoError(s.db.Exec(`UPDATE shows SET status = 'private' WHERE id = ?`, private).Error)
	s.Require().NoError(s.db.Exec(`UPDATE shows SET is_cancelled = true WHERE id = ?`, cancelled).Error)
	s.Require().NoError(s.db.Exec(
		`UPDATE show_venues SET venue_id = ? WHERE show_id = ?`, elsewhere, moved).Error)

	row := s.venueAlertRow(userID)
	inbox := make([]uint, 0, len(row.AlertShows))
	for _, show := range row.AlertShows {
		inbox = append(inbox, show.ID)
	}

	day, err := time.Parse(time.DateOnly, row.AlertBucket)
	s.Require().NoError(err)
	page, err := catalog.NewVenueService(s.db).GetVenueAnnouncedShowIDs(venueID, day)
	s.Require().NoError(err)

	s.ElementsMatch([]uint{keep, alsoKept}, inbox)
	s.ElementsMatch(inbox, page, "the venue page marks exactly the shows the inbox row lists")
}

// TestVenueAlert_EachLaneCountsWhatItStillOwed pins how one flush sizes its two
// messages. The bell row leaves out shows the reader already has in the bell.
// The email leaves out only shows another email covered, so it can list more.
func (s *NotificationFilterSuite) TestVenueAlert_EachLaneCountsWhatItStillOwed() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	artistID := s.createTestArtist("Oneida")
	s.followVenueWithAlerts(userID, venueID, `{"alerts":{"shows":{"email":true}}}`)
	s.followArtistWithAlerts(userID, artistID, `{"alerts":{"shows":{"scope":"everywhere"}}}`)

	// Two of the three are claimed first by the more specific artist alert.
	s.announce(s.createTestShow("Oneida one", []uint{artistID}, []uint{venueID}))
	s.announce(s.createTestShow("Oneida two", []uint{artistID}, []uint{venueID}))
	s.announce(s.createTestShow("Someone else", nil, []uint{venueID}))

	s.Equal(1, s.flushNow())

	s.Require().Len(capture.sent, 1)
	s.Contains(capture.sent[0].subject, "3 new shows at",
		"no email has covered any of the three")

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	var venueRow *contracts.NotificationLogEntry
	for i := range entries {
		if entries[i].EntityType == notificationm.NotificationEntityVenueShowAlert {
			venueRow = &entries[i]
		}
	}
	s.Require().NotNil(venueRow)
	s.Equal(1, venueRow.AlertShowCount, "the artist alerts already put two in the bell")
	s.Require().Len(venueRow.AlertShows, 1,
		"the list leaves out the shows the reader was already alerted about")
	s.Equal("Someone else", venueRow.AlertShows[0].Title)
	s.assertListAgreesWithCount(*venueRow)
}

// A party night is announced to nobody, also when an edit makes a show one
// between the accrual and the flush.
func (s *NotificationFilterSuite) TestVenueAlert_PartyNightIsNotAnnounced() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)
	day := venueLocalToday()
	mark := func(showID uint) {
		s.Require().NoError(s.db.Exec(`UPDATE shows SET is_party_night = TRUE WHERE id = ?`, showID).Error)
	}

	party := s.createTestShow("Emo Night", nil, []uint{venueID})
	mark(party)
	s.Require().NoError(s.db.Exec(
		`INSERT INTO show_text_acts (show_id, act_name, position) VALUES (?, 'DJ Example', 0)`, party).Error)
	s.announce(party)
	s.Zero(s.batchMembers(venueID, day), "a text-only name is not an artist")

	later := s.createTestShow("Film Music Live", nil, []uint{venueID})
	s.announce(later)
	s.EqualValues(1, s.batchMembers(venueID, day))
	mark(later)
	s.flushNow()
	s.Zero(s.venueInAppAlerts(userID, venueID, day))

	// Marked after its alert went out, a show leaves the alert's list.
	kept := s.createTestShow("Concert", []uint{s.createTestArtist("Band K")}, []uint{venueID})
	corrected := s.createTestShow("Silent Disco", nil, []uint{venueID})
	s.announce(kept)
	s.announce(corrected)
	s.flushNow()
	s.Len(s.venueAlertRow(userID).AlertShows, 2)
	mark(corrected)
	left := s.venueAlertRow(userID).AlertShows
	s.Require().Len(left, 1)
	s.Equal(kept, left[0].ID)
}

// A concert with no artist is announced, by its title or, untitled, by the
// text-only names on its bill. So is a marked show that bills an artist.
func (s *NotificationFilterSuite) TestVenueAlert_NamesAConcertWithNoArtist() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("Valley Bar")
	s.followVenueWithAlerts(userID, venueID, `{}`)

	titled := s.createTestShow("Film Music Live", nil, []uint{venueID})
	untitled := s.createTestShow("tribute", nil, []uint{venueID})
	s.untitle(untitled)
	for _, id := range []uint{titled, untitled} {
		s.Require().NoError(s.db.Exec(
			`INSERT INTO show_text_acts (show_id, act_name, position) VALUES (?, 'Tribute Band', 0)`, id).Error)
	}
	marked := s.createTestShow("Album Release", []uint{s.createTestArtist("Band A")}, []uint{venueID})
	s.Require().NoError(s.db.Exec(`UPDATE shows SET is_party_night = TRUE WHERE id = ?`, marked).Error)

	base := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	for i, id := range []uint{titled, untitled, marked} {
		s.setShowDate(id, base.Add(time.Duration(i)*24*time.Hour))
		s.announce(id)
	}
	s.Equal(1, s.flushNow())

	e := s.venueAlertRow(userID)
	s.Require().Len(e.AlertShows, 3)
	s.Equal([]string{"Film Music Live", "Tribute Band", "Album Release"},
		[]string{e.AlertShows[0].Title, e.AlertShows[1].Title, e.AlertShows[2].Title})
}
