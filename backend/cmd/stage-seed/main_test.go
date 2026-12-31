package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/notification"
	"psychic-homily-backend/internal/stageguard"
	"psychic-homily-backend/internal/testutil"
)

// testNow is 12:00 in Tucson on 2026-12-12.
var testNow = time.Date(2026, 12, 12, 19, 0, 0, 0, time.UTC)

const testDay = "2026-12-12"

func strPtr(s string) *string { return &s }

func intPtr(n int) *int { return &n }

// ─── Without a database ──────────────────────────────────────────────────────

func TestParseJob(t *testing.T) {
	j, err := parseJob([]string{"venue-alert"}, &bytes.Buffer{})
	require.NoError(t, err)
	assert.True(t, j.dryRun, "a run without --confirm is a dry run")
	assert.Equal(t, instance("a"), j.in)

	j, err = parseJob([]string{"clean", "--all", "--confirm"}, &bytes.Buffer{})
	require.NoError(t, err)
	assert.True(t, j.all)
	assert.False(t, j.dryRun)

	for name, args := range map[string][]string{
		"no command":             {},
		"flag first":             {"--confirm"},
		"unknown scenario":       {"everything"},
		"confirm and dry run":    {"venue-alert", "--confirm", "--dry-run"},
		"all and instance":       {"clean", "--all", "--instance", "b"},
		"bad instance":           {"venue-alert", "--instance", "B-1"},
		"long instance":          {"venue-alert", "--instance", "abcdefghi"},
		"stray argument":         {"venue-alert", "extra"},
		"scenario flag on clean": {"clean", "--shows", "3"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseJob(args, &bytes.Buffer{})
			assert.Error(t, err)
		})
	}
}

func TestRun_RefusesProductionBeforeOpeningDatabase(t *testing.T) {
	const password = "test-db-password"
	backend := map[string]string{
		config.EnvEnvironment:                "stage",
		stageguard.RailwayEnvironmentNameVar: "stage",
		config.EnvFrontendURL:                stageguard.StageFrontendURL,
		config.EnvJWTSecretKey:               "test-signing-key-0123456789abcdef",
		config.EnvDatabaseURL:                "postgres://u:" + password + "@postgres.railway.internal:5432/railway",
	}
	database := map[string]string{
		stageguard.RailwayEnvironmentNameVar: "stage",
		stageguard.DatabasePublicURLVar:      "postgres://u:" + password + "@shuttle.proxy.rlwy.net:24983/railway",
		stageguard.RailwayPrivateDomainVar:   "postgres.railway.internal",
	}
	variables := func(service string) (map[string]string, error) {
		switch service {
		case stageguard.BackendService:
			return backend, nil
		case stageguard.DatabaseService:
			return database, nil
		}
		return nil, errors.New("unknown service")
	}
	opener := func(string) (*gorm.DB, error) {
		t.Fatal("the database must not be opened")
		return nil, nil
	}
	var stdout bytes.Buffer
	err := run([]string{"venue-alert", "--confirm"}, &stdout, &bytes.Buffer{}, variables, opener, func() time.Time { return testNow })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "production")
	assert.NotContains(t, err.Error(), password)
	assert.NotContains(t, stdout.String(), password)
}

func TestRun_RefusesBadArgumentsBeforeReadingRailway(t *testing.T) {
	variables := func(string) (map[string]string, error) {
		t.Fatal("Railway must not be read")
		return nil, nil
	}
	err := run([]string{"venue-alert", "--confirm", "--dry-run"}, &bytes.Buffer{}, &bytes.Buffer{}, variables, nil, time.Now)
	assert.Error(t, err)
}

func TestDayHelpers(t *testing.T) {
	loc, err := time.LoadLocation(venueTimezone)
	require.NoError(t, err)
	day, err := parseDay(testDay, testNow, loc)
	require.NoError(t, err)
	assert.Equal(t, today(testNow, loc), day)
	show := venueLocalDay(day, 14, loc)
	assert.Equal(t, "2026-12-27T03:00:00Z", show.UTC().Format(time.RFC3339), "20:00 in Tucson is 03:00 UTC the next day")
	_, err = parseDay("12/12/2026", testNow, loc)
	assert.Error(t, err)
}

// ─── Against a migrated database ─────────────────────────────────────────────

type fixture struct {
	db          *gorm.DB
	user, admin *authm.User
}

func setup(t *testing.T) fixture {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	testDB := testutil.SetupTestPostgres(t)
	t.Cleanup(testDB.Cleanup)
	f := fixture{db: testDB.DB}
	f.admin = createUser(t, f.db, "someone+psy-stage-admin@example.com", true)
	f.user = createUser(t, f.db, "someone+psy-stage-user@example.com", false)
	return f
}

func createUser(t *testing.T, db *gorm.DB, email string, admin bool) *authm.User {
	t.Helper()
	u := &authm.User{Email: strPtr(email), IsActive: true, EmailVerified: true}
	require.NoError(t, db.Create(u).Error)
	if admin {
		require.NoError(t, db.Model(u).Update("is_admin", true).Error)
		u.IsAdmin = true
	}
	return u
}

// seed runs one confirmed (or dry) job and returns its output.
func seed(t *testing.T, db *gorm.DB, args ...string) (string, error) {
	t.Helper()
	return seedAt(t, db, testNow, args...)
}

func seedAt(t *testing.T, db *gorm.DB, now time.Time, args ...string) (string, error) {
	t.Helper()
	j, err := parseJob(args, &bytes.Buffer{})
	require.NoError(t, err)
	var out bytes.Buffer
	err = execute(db, &out, j, now)
	return out.String(), err
}

func mustSeed(t *testing.T, db *gorm.DB, args ...string) string {
	t.Helper()
	out, err := seed(t, db, args...)
	require.NoError(t, err, out)
	return out
}

// snapshot renders every tool row and every test-account row the tool
// writes, timestamps included, so two snapshots are equal only when nothing
// was written in between.
func snapshot(t *testing.T, db *gorm.DB) string {
	t.Helper()
	queries := []string{
		`SELECT json_agg(v ORDER BY v.id)::text FROM venues v WHERE data_source = 'stage_seed'`,
		`SELECT json_agg(a ORDER BY a.id)::text FROM artists a WHERE data_source = 'stage_seed'`,
		`SELECT json_agg(s ORDER BY s.id)::text FROM shows s WHERE source_venue = 'psy-stage-seed'`,
		`SELECT json_agg(x ORDER BY x.show_id, x.venue_id)::text FROM show_venues x`,
		`SELECT json_agg(x ORDER BY x.show_id, x.artist_id)::text FROM show_artists x`,
		`SELECT json_agg(x ORDER BY x.id)::text FROM show_text_acts x`,
		`SELECT json_agg(x ORDER BY x.show_id, x.artist_id)::text FROM show_dedup_keys x`,
		`SELECT json_agg(x ORDER BY x.venue_id, x.alert_day, x.show_id)::text FROM venue_show_alert_batch x`,
		`SELECT json_agg(x ORDER BY x.id)::text FROM notification_log x`,
		`SELECT json_agg(x ORDER BY x.id)::text FROM user_bookmarks x`,
	}
	var b strings.Builder
	for _, q := range queries {
		var s *string
		require.NoError(t, db.Raw(q).Scan(&s).Error, q)
		if s != nil {
			b.WriteString(*s)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// tableCounts is every table's row count, for proving a clean returns the
// database to where it started. The triggerQueueTables are left out: the
// database's triggers add rows to them for the tool's writes and deletes, and
// the tool leaves those rows to the queue's owner.
func tableCounts(t *testing.T, db *gorm.DB) map[string]int64 {
	t.Helper()
	var tables []string
	require.NoError(t, db.Raw(`SELECT tablename FROM pg_tables WHERE schemaname = current_schema() ORDER BY tablename`).Scan(&tables).Error)
	counts := make(map[string]int64, len(tables))
	for _, table := range tables {
		if slices.Contains(triggerQueueTables, table) {
			continue
		}
		var n int64
		require.NoError(t, db.Raw(fmt.Sprintf(`SELECT count(*) FROM %q`, table)).Scan(&n).Error)
		counts[table] = n
	}
	return counts
}

func idsOf(t *testing.T, db *gorm.DB, query string, args ...any) []uint {
	t.Helper()
	var ids []uint
	require.NoError(t, db.Raw(query, args...).Scan(&ids).Error)
	return ids
}

func mainVenueID(t *testing.T, db *gorm.DB, in instance) uint {
	t.Helper()
	ids := idsOf(t, db, `SELECT id FROM venues WHERE name = ?`, in.venueName(mainVenue))
	require.Len(t, ids, 1)
	return ids[0]
}

func day(t *testing.T, raw string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, raw)
	require.NoError(t, err)
	return d
}

// The scenario writes what the product's flush leaves behind, and the
// product's own reads see it: the announced read and the inbox list the
// approved shows still at the venue, past one included, and the flush finds
// nothing to deliver.
func TestVenueAlert_ProductReadsSeeTheAlert(t *testing.T) {
	f := setup(t)
	out := mustSeed(t, f.db, "venue-alert", "--cancelled", "--moved", "--past", "--confirm")
	assert.Contains(t, out, "create venue")

	venue := mainVenueID(t, f.db, "a")
	upcoming := idsOf(t, f.db, `SELECT id FROM shows WHERE source_event_id LIKE 'a/venue-alert/0%' ORDER BY event_date`)
	require.Len(t, upcoming, defaultAlertShows)
	past := idsOf(t, f.db, `SELECT id FROM shows WHERE source_event_id = 'a/venue-alert/past'`)
	require.Len(t, past, 1)
	want := append(append([]uint{}, past...), upcoming...)

	announced, err := catalog.NewVenueService(f.db).GetVenueAnnouncedShowIDs(venue, day(t, testDay))
	require.NoError(t, err)
	assert.Equal(t, want, announced, "approved, not cancelled, still at the venue; ordered by date")

	inbox := notification.NewNotificationFilterService(f.db, nil, "test-secret", stageguard.StageFrontendURL, "")
	entries, err := inbox.GetUserNotifications(contracts.ShowViewer{UserID: f.user.ID}, 20, 0)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, venueAlertType, entries[0].EntityType)
	assert.Equal(t, venue, entries[0].EntityID)
	assert.Nil(t, entries[0].ReadAt)
	listed := make([]uint, 0, len(entries[0].AlertShows))
	for _, s := range entries[0].AlertShows {
		listed = append(listed, s.ID)
	}
	assert.Equal(t, want, listed)
	assert.Equal(t, len(want), entries[0].AlertShowCount)
	// The upcoming shows are stored untitled, as real listings are, so each
	// line reads as the act on its bill. The past show keeps its title.
	assert.Equal(t, "PSY Stage Test Show (venue-alert a) past", entries[0].AlertShows[0].Title)
	for _, s := range entries[0].AlertShows[1:] {
		assert.Regexp(t, `^PSY Stage Test Artist a-venue-alert-[1-3]$`, s.Title)
	}

	var undispatched int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM venue_show_alert_batch WHERE dispatched_at IS NULL`).Scan(&undispatched).Error)
	assert.Zero(t, undispatched)
	before := snapshot(t, f.db)
	assert.Zero(t, inbox.FlushVenueShowAlerts(context.Background(), 10, 0, 0, time.Hour), "nothing for the flush to deliver")
	assert.Equal(t, before, snapshot(t, f.db))

	// The rows are shaped like the product's: an unverified venue with its
	// zone and no address, a follow with no settings, one unread in-app row
	// with no filter or subject, artists fenced from every enrichment sweep.
	var v struct {
		Verified bool
		Timezone string
		Address  *string
	}
	require.NoError(t, f.db.Raw(`SELECT verified, timezone, address FROM venues WHERE id = ?`, venue).Scan(&v).Error)
	assert.False(t, v.Verified)
	assert.Equal(t, venueTimezone, v.Timezone)
	assert.Nil(t, v.Address)
	var follows int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM user_bookmarks WHERE user_id = ? AND entity_type = 'venue'
		AND entity_id = ? AND action = 'follow' AND settings IS NULL`, f.user.ID, venue).Scan(&follows).Error)
	assert.EqualValues(t, 1, follows)
	var alerts int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM notification_log WHERE user_id = ? AND entity_type = ? AND entity_id = ?
		AND channel = 'in_app' AND alert_bucket = ?::date AND filter_id IS NULL AND subject_entity_id IS NULL`,
		f.user.ID, venueAlertType, venue, testDay).Scan(&alerts).Error)
	assert.EqualValues(t, 1, alerts)
	var unfenced int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM artists WHERE data_source = 'stage_seed' AND (city IS NOT NULL
		OR image_enrich_attempted_at < NOW() OR location_enrich_attempted_at < NOW()
		OR links_enrich_attempted_at < NOW() OR discography_synced_at < NOW())`).Scan(&unfenced).Error)
	assert.Zero(t, unfenced)
	moved := idsOf(t, f.db, `SELECT sv.venue_id FROM show_venues sv JOIN shows s ON s.id = sv.show_id
		WHERE s.source_event_id = 'a/venue-alert/moved'`)
	require.Len(t, moved, 1)
	assert.NotEqual(t, venue, moved[0], "the moved show is at the annex")
}

// Running a scenario twice writes nothing the second time, and changing its
// options converges to the new state exactly, including moving every date.
func TestScenarios_AreIdempotentAndExact(t *testing.T) {
	f := setup(t)
	mustSeed(t, f.db, "venue-alert", "--cancelled", "--moved", "--past", "--confirm")
	mustSeed(t, f.db, "saved-shows", "--confirm")
	first := snapshot(t, f.db)

	out := mustSeed(t, f.db, "venue-alert", "--cancelled", "--moved", "--past", "--confirm")
	assert.Contains(t, out, "No changes")
	out = mustSeed(t, f.db, "saved-shows", "--confirm")
	assert.Contains(t, out, "No changes")
	assert.Equal(t, first, snapshot(t, f.db), "a second run writes nothing")

	// The alert is marked read by hand; the next run makes it unread again.
	require.NoError(t, f.db.Exec(`UPDATE notification_log SET read_at = NOW()`).Error)
	out = mustSeed(t, f.db, "venue-alert", "--cancelled", "--moved", "--past", "--confirm")
	assert.Contains(t, out, "unread")

	// A different day moves the alert and every date; fewer shows and no
	// flags prune the rest. Then the original options restore the original
	// shape.
	mustSeed(t, f.db, "venue-alert", "--day", "2026-12-09", "--shows", "4", "--confirm")
	venue := mainVenueID(t, f.db, "a")
	announced, err := catalog.NewVenueService(f.db).GetVenueAnnouncedShowIDs(venue, day(t, "2026-12-09"))
	require.NoError(t, err)
	assert.Len(t, announced, 4)
	old, err := catalog.NewVenueService(f.db).GetVenueAnnouncedShowIDs(venue, day(t, testDay))
	require.NoError(t, err)
	assert.Empty(t, old)
	var shows int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM shows WHERE source_event_id LIKE 'a/venue-alert/%'`).Scan(&shows).Error)
	assert.EqualValues(t, 4, shows)
	var alerts int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM notification_log WHERE entity_type = ?`, venueAlertType).Scan(&alerts).Error)
	assert.EqualValues(t, 1, alerts)

	mustSeed(t, f.db, "venue-alert", "--cancelled", "--moved", "--past", "--confirm")
	out = mustSeed(t, f.db, "venue-alert", "--cancelled", "--moved", "--past", "--confirm")
	assert.Contains(t, out, "No changes")
}

func TestVenueAlert_OverCap(t *testing.T) {
	f := setup(t)
	mustSeed(t, f.db, "venue-alert", "--over-cap", "--confirm")
	inbox := notification.NewNotificationFilterService(f.db, nil, "test-secret", stageguard.StageFrontendURL, "")
	entries, err := inbox.GetUserNotifications(contracts.ShowViewer{UserID: f.user.ID}, 20, 0)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, overCapShows, entries[0].AlertShowCount)
	assert.Len(t, entries[0].AlertShows, 100, "the row lists the first 100")
}

// clean removes exactly the instance's rows: every table's count returns to
// what it was, another instance and real rows are untouched, and the
// page refresh queue loses nothing.
func TestClean_RestoresEveryTableCount(t *testing.T) {
	f := setup(t)
	stranger := createUser(t, f.db, "stranger@example.org", false)
	require.NoError(t, f.db.Exec(`INSERT INTO venues (name, city, state, verified, created_at, updated_at)
		VALUES ('Real Room', 'Tucson', 'AZ', true, NOW(), NOW())`).Error)
	require.NoError(t, f.db.Exec(`INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at)
		SELECT ?, 'venue', id, 'follow', NOW() FROM venues WHERE name = 'Real Room'`, stranger.ID).Error)
	mustSeed(t, f.db, "saved-shows", "--confirm")
	other := snapshot(t, f.db)
	start := tableCounts(t, f.db)

	mustSeed(t, f.db, "venue-alert", "--instance", "b", "--cancelled", "--moved", "--past", "--confirm")
	mustSeed(t, f.db, "saved-shows", "--instance", "b", "--confirm")
	mustSeed(t, f.db, "party-nights", "--instance", "b", "--confirm")
	assert.NotEqual(t, start, tableCounts(t, f.db))

	dry := mustSeed(t, f.db, "clean", "--instance", "b")
	assert.Contains(t, dry, "would delete")
	assert.NotEqual(t, start, tableCounts(t, f.db), "a dry run deletes nothing")

	// A queued fact naming each test artist, the ones the clean deletes
	// included, is what a clean that wrongly swept the queue would remove.
	var queued []int64
	require.NoError(t, f.db.Raw(`INSERT INTO page_refresh_queue (entity_type, entity_id)
		SELECT 'artist', id FROM artists WHERE data_source = 'stage_seed' RETURNING id`).Scan(&queued).Error)
	require.NotEmpty(t, queued)

	mustSeed(t, f.db, "clean", "--instance", "b", "--confirm")
	assert.Equal(t, start, tableCounts(t, f.db))
	var kept int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM page_refresh_queue WHERE id IN ?`, queued).Scan(&kept).Error)
	assert.EqualValues(t, len(queued), kept, "clean never deletes from page_refresh_queue")
	assert.Equal(t, other, snapshot(t, f.db), "instance a and the real rows are untouched")

	mustSeed(t, f.db, "clean", "--all", "--confirm")
	var left int64
	require.NoError(t, f.db.Raw(`SELECT (SELECT count(*) FROM venues WHERE data_source = 'stage_seed')
		+ (SELECT count(*) FROM artists WHERE data_source = 'stage_seed')
		+ (SELECT count(*) FROM shows WHERE source_venue = 'psy-stage-seed')`).Scan(&left).Error)
	assert.Zero(t, left)
	var real int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM user_bookmarks WHERE user_id = ?`, stranger.ID).Scan(&real).Error)
	assert.EqualValues(t, 1, real)
}

// The test accounts' own rows naming a test show or artist, such as an agent
// saving a show or an alert the product wrote for it, go with the clean
// instead of being left pointing at deleted ids.
func TestClean_TakesTheTestAccountsRowsWithIt(t *testing.T) {
	f := setup(t)
	mustSeed(t, f.db, "venue-alert", "--confirm")
	require.NoError(t, f.db.Exec(`INSERT INTO notification_log (user_id, entity_type, entity_id, subject_entity_id, channel, sent_at)
		SELECT ?, 'artist_show_alert', s.id, sa.artist_id, 'in_app', NOW()
		FROM shows s JOIN show_artists sa ON sa.show_id = s.id WHERE s.source_event_id = 'a/venue-alert/001'`, f.user.ID).Error)
	require.NoError(t, f.db.Exec(`INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at)
		SELECT ?, 'artist', id, 'follow', NOW() FROM artists WHERE name = 'PSY Stage Test Artist a-venue-alert-1'`, f.admin.ID).Error)

	mustSeed(t, f.db, "clean", "--confirm")
	var left int64
	require.NoError(t, f.db.Raw(`SELECT (SELECT count(*) FROM notification_log) + (SELECT count(*) FROM user_bookmarks)`).Scan(&left).Error)
	assert.Zero(t, left)
}

// A row the tool did not create that points at a tool row stops the clean,
// which then deletes nothing.
func TestClean_RefusesWhenSomeoneElsePointsAtTestRows(t *testing.T) {
	cases := map[string]string{
		"a stranger follows the test venue": `INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at)
			SELECT %d, 'venue', id, 'follow', NOW() FROM venues WHERE name = 'PSY Stage Test Venue a'`,
		"a real show bills a test artist": `WITH s AS (INSERT INTO shows (title, event_date, status, created_at, updated_at, submitted_by)
				VALUES ('Real Show', NOW() + interval '30 days', 'approved', NOW(), NOW(), %d) RETURNING id)
			INSERT INTO show_artists (show_id, artist_id, position) SELECT s.id, a.id, 0 FROM s, artists a
			WHERE a.name = 'PSY Stage Test Artist a-venue-alert-1'`,
		"a stranger has a venue alert for the test venue": `INSERT INTO notification_log (user_id, entity_type, entity_id, channel, sent_at, alert_bucket)
			SELECT %d, 'venue_show_alert', id, 'in_app', NOW(), '2026-12-12' FROM venues WHERE name = 'PSY Stage Test Venue a'`,
		"a stranger's saved filter names the test venue": `INSERT INTO notification_filters (user_id, name, venue_ids)
			SELECT %d, 'mine', ARRAY[id] FROM venues WHERE name = 'PSY Stage Test Venue a'`,
		"a stranger's crate holds a test show": `WITH c AS (INSERT INTO collections (title, slug, creator_id) VALUES ('Crate', 'crate', %[1]d) RETURNING id)
			INSERT INTO collection_items (collection_id, entity_type, entity_id, added_by_user_id)
			SELECT c.id, 'show', s.id, %[1]d FROM c, shows s WHERE s.source_event_id = 'a/venue-alert/001'`,
	}
	for name, stmt := range cases {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			stranger := createUser(t, f.db, "stranger@example.org", false)
			mustSeed(t, f.db, "venue-alert", "--confirm")
			require.NoError(t, f.db.Exec(fmt.Sprintf(stmt, stranger.ID)).Error)
			before := tableCounts(t, f.db)
			out, err := seed(t, f.db, "clean", "--confirm")
			require.Error(t, err, out)
			assert.Contains(t, err.Error(), "did not create")
			assert.Equal(t, before, tableCounts(t, f.db))
		})
	}
}

// Without both test accounts, or with a row that carries the tool's name but
// not its markers, nothing is written.
func TestSeed_RefusesWithoutTheTestAccountsOrOnSomeoneElsesRow(t *testing.T) {
	t.Run("no admin test account", func(t *testing.T) {
		if testing.Short() {
			t.Skip("skipping integration test")
		}
		testDB := testutil.SetupTestPostgres(t)
		t.Cleanup(testDB.Cleanup)
		createUser(t, testDB.DB, "someone+psy-stage-user@example.com", false)
		createUser(t, testDB.DB, "someone+psy-stage-admin@example.com", false)
		_, err := seed(t, testDB.DB, "venue-alert", "--confirm")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "refusing")
	})
	t.Run("user tag at another mailbox", func(t *testing.T) {
		if testing.Short() {
			t.Skip("skipping integration test")
		}
		testDB := testutil.SetupTestPostgres(t)
		t.Cleanup(testDB.Cleanup)
		createUser(t, testDB.DB, "someone+psy-stage-admin@example.com", true)
		createUser(t, testDB.DB, "stranger+psy-stage-user@example.com", false)
		_, err := seed(t, testDB.DB, "venue-alert", "--confirm")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "refusing")
	})
	t.Run("a stranger's venue with the test name", func(t *testing.T) {
		f := setup(t)
		stranger := createUser(t, f.db, "stranger@example.org", false)
		require.NoError(t, f.db.Exec(`INSERT INTO venues (name, city, state, submitted_by, data_source, created_at, updated_at)
			VALUES ('PSY Stage Test Venue a', 'Tucson', 'AZ', ?, 'stage_seed', NOW(), NOW())`, stranger.ID).Error)
		before := tableCounts(t, f.db)
		_, err := seed(t, f.db, "venue-alert", "--confirm")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not created by this tool")
		assert.Equal(t, before, tableCounts(t, f.db))
		_, err = seed(t, f.db, "clean", "--all", "--confirm")
		require.NoError(t, err)
		assert.Equal(t, before, tableCounts(t, f.db), "clean leaves a row without every marker alone")
	})
	t.Run("a stranger's artist with the test name", func(t *testing.T) {
		f := setup(t)
		require.NoError(t, f.db.Exec(`INSERT INTO artists (name, created_at, updated_at)
			VALUES ('PSY Stage Test Artist a-venue-alert-1', NOW(), NOW())`).Error)
		before := tableCounts(t, f.db)
		_, err := seed(t, f.db, "venue-alert", "--confirm")
		require.Error(t, err)
		assert.Equal(t, before, tableCounts(t, f.db))
	})
}

// A dry run plans the whole scenario inside a read-only transaction and
// leaves the database as it was.
func TestDryRun_WritesNothing(t *testing.T) {
	f := setup(t)
	before := tableCounts(t, f.db)
	out := mustSeed(t, f.db, "venue-alert", "--cancelled", "--moved", "--past")
	assert.Contains(t, out, "would create venue")
	assert.Contains(t, out, "changes planned, none written")
	assert.Contains(t, out, "should list 12", "11 upcoming and the past show; not the cancelled or the moved one")
	assert.Equal(t, before, tableCounts(t, f.db))

	mustSeed(t, f.db, "venue-alert", "--confirm")
	seeded := snapshot(t, f.db)
	out = mustSeed(t, f.db, "venue-alert", "--day", "2026-12-10", "--shows", "3")
	assert.Contains(t, out, "would")
	assert.Equal(t, seeded, snapshot(t, f.db))
}

// Rows that record only a fact about a test row go with it: a former slug left
// by renaming a test show, and an address-lookup memo of the test venue.
func TestClean_TakesSelfReferencesWithIt(t *testing.T) {
	f := setup(t)
	mustSeed(t, f.db, "venue-alert", "--confirm")
	start := tableCounts(t, f.db)
	require.NoError(t, f.db.Exec(`UPDATE shows SET slug = 'renamed-test-show' WHERE source_event_id = 'a/venue-alert/001'`).Error)
	require.NoError(t, f.db.Exec(`INSERT INTO venue_address_lookups (venue_id, phase, lookup_key, outcome)
		SELECT id, 'name', 'k', 'miss' FROM venues WHERE name = 'PSY Stage Test Venue a'`).Error)
	var former int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM entity_former_slugs WHERE entity_type = 'show'`).Scan(&former).Error)
	require.EqualValues(t, 1, former, "the slug trigger recorded the old slug")

	mustSeed(t, f.db, "clean", "--confirm")
	end := tableCounts(t, f.db)
	for _, table := range []string{"entity_former_slugs", "venue_address_lookups", "shows", "venues", "artists"} {
		assert.Zero(t, end[table], table)
	}
	assert.Zero(t, start["entity_former_slugs"])
}

// A test show someone linked to a real venue is refused rather than
// unlinked, and nothing is written.
func TestSeed_RefusesWhenATestShowIsLinkedToSomeoneElsesVenue(t *testing.T) {
	f := setup(t)
	mustSeed(t, f.db, "venue-alert", "--confirm")
	require.NoError(t, f.db.Exec(`INSERT INTO venues (name, city, state, created_at, updated_at) VALUES ('Real Room', 'Tucson', 'AZ', NOW(), NOW())`).Error)
	require.NoError(t, f.db.Exec(`INSERT INTO show_venues (show_id, venue_id)
		SELECT s.id, v.id FROM shows s, venues v WHERE s.source_event_id = 'a/venue-alert/002' AND v.name = 'Real Room'`).Error)
	before := snapshot(t, f.db)
	_, err := seed(t, f.db, "venue-alert", "--confirm")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "did not create")
	assert.Equal(t, before, snapshot(t, f.db))
}

// Drift on the columns the tool owns is put back by the next run, and a test
// venue renamed by hand is found by its slug and renamed back.
func TestSeed_RestoresDrift(t *testing.T) {
	f := setup(t)
	mustSeed(t, f.db, "venue-alert", "--cancelled", "--confirm")
	want := snapshot(t, f.db)
	for _, stmt := range []string{
		`UPDATE venues SET verified = true, timezone = 'America/New_York', name = 'Renamed Room' WHERE slug = 'psy-stage-test-venue-a-tucson-az'`,
		`UPDATE artists SET image_enrich_attempted_at = NULL, streaming_discovery_status = 'unreviewed' WHERE data_source = 'stage_seed'`,
		`UPDATE shows SET is_cancelled = NOT is_cancelled, status = 'pending', title = 'edited' WHERE source_venue = 'psy-stage-seed'`,
		`UPDATE venue_show_alert_batch SET dispatched_at = NULL`,
	} {
		require.NoError(t, f.db.Exec(stmt).Error, stmt)
	}
	out := mustSeed(t, f.db, "venue-alert", "--cancelled", "--confirm")
	for _, line := range []string{"restore name, place", "restore the enrichment fences", "restore show", "dispatched"} {
		assert.Contains(t, out, line)
	}
	var drift int64
	require.NoError(t, f.db.Raw(`SELECT
		(SELECT count(*) FROM venues WHERE data_source = 'stage_seed' AND (verified OR timezone <> 'America/Phoenix' OR name NOT LIKE 'PSY Stage Test %'))
		+ (SELECT count(*) FROM artists WHERE data_source = 'stage_seed' AND (image_enrich_attempted_at IS NULL OR streaming_discovery_status <> 'skipped'))
		+ (SELECT count(*) FROM shows WHERE source_venue = 'psy-stage-seed' AND status <> 'approved')
		+ (SELECT count(*) FROM shows WHERE source_event_id LIKE 'a/venue-alert/0%' AND title <> '')
		+ (SELECT count(*) FROM shows WHERE source_event_id = 'a/venue-alert/cancelled' AND (NOT is_cancelled OR title NOT LIKE 'PSY Stage Test %'))
		+ (SELECT count(*) FROM venue_show_alert_batch WHERE dispatched_at IS NULL)`).Scan(&drift).Error)
	assert.Zero(t, drift)
	assert.NotEqual(t, want, snapshot(t, f.db), "updated_at moved, so the snapshots differ")
	assert.Contains(t, mustSeed(t, f.db, "venue-alert", "--cancelled", "--confirm"), "No changes")
}

// Every artist column an enrichment sweep uses to remember its last attempt is
// fenced. A new sweep's column must join the fence, or the sweep looks the
// test artists up at a third party by name.
func TestEnrichmentFence_CoversEverySweepColumn(t *testing.T) {
	f := setup(t)
	var cols []string
	require.NoError(t, f.db.Raw(`SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'artists'
		  AND (column_name LIKE '%\_attempted\_at' OR column_name LIKE '%\_synced\_at')
		ORDER BY column_name`).Scan(&cols).Error)
	assert.Equal(t, []string{"discography_synced_at", "image_enrich_attempted_at", "links_enrich_attempted_at", "location_enrich_attempted_at"}, cols)
}

// A dry run plans the same number of writes a confirmed run then makes, for a
// fresh seed and for a day move that rewrites every date.
func TestDryRun_PlansWhatTheConfirmedRunWrites(t *testing.T) {
	f := setup(t)
	for _, args := range [][]string{
		{"venue-alert", "--cancelled", "--moved", "--past"},
		{"venue-alert", "--day", "2026-12-08", "--shows", "5"},
		{"saved-shows"},
		{"party-nights"},
	} {
		dry := mustSeed(t, f.db, args...)
		real := mustSeed(t, f.db, append(args, "--confirm")...)
		assert.Equal(t, plannedCount(t, dry, "planned"), plannedCount(t, real, "written"), "%v", args)
	}
}

func plannedCount(t *testing.T, out, word string) int {
	t.Helper()
	var n int
	for _, line := range strings.Split(out, "\n") {
		if _, err := fmt.Sscanf(line, "%d changes "+word, &n); err == nil {
			return n
		}
	}
	t.Fatalf("no '%s' count in:\n%s", word, out)
	return 0
}

func TestScenarioFlags_RefuseOutOfRange(t *testing.T) {
	f := setup(t)
	before := tableCounts(t, f.db)
	for _, args := range [][]string{
		{"venue-alert", "--day", "2026-12-13", "--confirm"},
		{"venue-alert", "--day", "2026-11-28", "--confirm"},
		{"venue-alert", "--shows", "0", "--confirm"},
		{"venue-alert", "--shows", "151", "--confirm"},
		{"venue-alert", "--shows", "5", "--over-cap", "--confirm"},
		{"saved-shows", "--count", "21", "--confirm"},
		{"saved-shows", "--from", "2026-12-11", "--confirm"},
		{"saved-shows", "--from", "2027-02-11", "--confirm"},
	} {
		_, err := seed(t, f.db, args...)
		assert.Error(t, err, "%v", args)
	}
	assert.Equal(t, before, tableCounts(t, f.db))
}

func TestResultLine(t *testing.T) {
	f := setup(t)
	out := mustSeed(t, f.db, "venue-alert", "--confirm")
	assert.Regexp(t, `(?m)^result scenario=venue-alert instance=a dry_run=false venue_id=\d+ venue_slug=psy-stage-test-venue-a-tucson-az day=2026-12-12 listed=(\d+,){10}\d+$`, out)
	require.NoError(t, f.db.Exec(`UPDATE venues SET slug = 'edited-slug' WHERE name = 'PSY Stage Test Venue a'`).Error)
	out = mustSeed(t, f.db, "venue-alert", "--confirm")
	assert.Regexp(t, `(?m)^result scenario=venue-alert .* venue_slug=edited-slug `, out, "the stored slug, not the computed one")
	out = mustSeed(t, f.db, "saved-shows", "--confirm")
	assert.Regexp(t, `(?m)^result scenario=saved-shows instance=a dry_run=false venue_id=\d+ venue_slug=\S+ saved=(\d+,){4}\d+ other_saves=0$`, out)
}
