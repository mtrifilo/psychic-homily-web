package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

const (
	discoTitle   = "PSY Stage Test Show (party-nights a) disco"
	djNightTitle = "PSY Stage Test Show (party-nights a) dj-night"
	concertTitle = "PSY Stage Test Show (party-nights a) concert"
)

func showNames(shows []*contracts.VenueShowResponse) []string {
	names := make([]string, len(shows))
	for i, sh := range shows {
		names[i] = sh.Title
		if sh.Title == "" && len(sh.Artists) > 0 {
			names[i] = sh.Artists[0].Name
		}
	}
	return names
}

func derivedLinks(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Raw(`SELECT count(*) FROM artist_relationships`).Scan(&n).Error)
	return n
}

// The product's own reads see the four nights as they are meant: party nights
// on the venue's page and left out where the product leaves them out, the
// concert in both, names and kinds in bill order.
func TestPartyNights_ProductReadsSeeTheNights(t *testing.T) {
	f := setup(t)
	// The upcoming window is read against the database's clock.
	_, err := seedAt(t, f.db, time.Now(), "party-nights", "--confirm")
	require.NoError(t, err)

	venue := mainVenueID(t, f.db, "a")
	venues := catalog.NewVenueService(f.db)
	mixedName := "PSY Stage Test Artist a-party-nights-1"
	listed, total, err := venues.GetShowsForVenue(venue, venueTimezone, contracts.VenueShowsQuery{TimeFilter: "upcoming", Limit: 20})
	require.NoError(t, err)
	assert.EqualValues(t, 4, total)
	assert.Equal(t, []string{discoTitle, djNightTitle, concertTitle, mixedName}, showNames(listed))
	elsewhere, _, err := venues.GetShowsForVenue(venue, venueTimezone, contracts.VenueShowsQuery{TimeFilter: "upcoming", Limit: 20, ExcludePartyNights: true})
	require.NoError(t, err)
	assert.Equal(t, []string{concertTitle, mixedName}, showNames(elsewhere), "a titled concert with no artist is no party night")

	shows := catalog.NewShowService(f.db)
	read := func(key string) *contracts.ShowResponse {
		sh, err := shows.GetShowBySlug(instance("a").showSlug(partyNightsScenario, key))
		require.NoError(t, err)
		return sh
	}
	disco := read(discoKey)
	assert.True(t, disco.IsPartyNight)
	assert.Equal(t, strPtr("dance party"), disco.NightKind)
	assert.Empty(t, disco.Artists)
	assert.Empty(t, disco.TextActs)
	dj := read(djNightKey)
	assert.True(t, dj.IsPartyNight)
	assert.Nil(t, dj.NightKind)
	assert.Empty(t, dj.Artists)
	assert.Equal(t, []contracts.ShowTextActResponse{{Name: "PSY Stage Test Act a-party-nights-1", Kind: strPtr("DJ set"), StatedPosition: intPtr(0)}}, dj.TextActs)
	concert := read(concertKey)
	assert.False(t, concert.IsPartyNight)
	assert.Equal(t, concertTitle, concert.Title)
	assert.Empty(t, concert.Artists)
	assert.Empty(t, concert.TextActs)
	mixed := read(mixedKey)
	assert.False(t, mixed.IsPartyNight)
	assert.Empty(t, mixed.Title)
	require.Len(t, mixed.Artists, 2)
	assert.Equal(t, contracts.SetTypeHeadliner, mixed.Artists[0].SetType)
	assert.Equal(t, contracts.SetTypeDefault, mixed.Artists[1].SetType)
	assert.Equal(t, []contracts.ShowTextActResponse{{Name: "PSY Stage Test Act a-party-nights-2", Kind: strPtr("comedy"), Position: 1, StatedPosition: intPtr(1)}}, mixed.TextActs,
		"the text-only act plays between the two artists")
}

// A second run writes nothing, and drift on a text-only name, a kind, the party
// night mark or the bill is put back.
func TestPartyNights_ConvergesOnASecondRun(t *testing.T) {
	f := setup(t)
	mustSeed(t, f.db, "party-nights", "--confirm")
	first := snapshot(t, f.db)
	assert.Contains(t, mustSeed(t, f.db, "party-nights", "--confirm"), "No changes")
	assert.Equal(t, first, snapshot(t, f.db))

	for name, stmt := range map[string]string{
		"kind and place of a name": `UPDATE show_text_acts SET act_kind = NULL, position = 0`,
		"a name taken off":         `DELETE FROM show_text_acts`,
		"a name added":             `INSERT INTO show_text_acts (show_id, act_name, position) SELECT id, 'PSY Stage Test Act a-party-nights-9', 0 FROM shows WHERE source_event_id = 'a/party-nights/disco'`,
		"kind of night":            `UPDATE shows SET night_kind = 'karaoke' WHERE source_event_id LIKE 'a/party-nights/%'`,
		"party night mark":         `UPDATE shows SET is_party_night = NOT is_party_night WHERE source_event_id LIKE 'a/party-nights/%'`,
		"bill order":               `UPDATE show_artists SET position = 1 - position`,
		"an act off the bill":      `DELETE FROM show_artists WHERE position = 1`,
	} {
		t.Run(name, func(t *testing.T) {
			res := f.db.Exec(stmt)
			require.NoError(t, res.Error)
			require.NotZero(t, res.RowsAffected)
			dry := mustSeed(t, f.db, "party-nights")
			real := mustSeed(t, f.db, "party-nights", "--confirm")
			assert.Equal(t, plannedCount(t, dry, "planned"), plannedCount(t, real, "written"))
			assert.Contains(t, mustSeed(t, f.db, "party-nights", "--confirm"), "No changes")
			var bill, acts, party, kinds string
			require.NoError(t, f.db.Raw(`SELECT string_agg(a.name || ' ' || sa.position || ' ' || sa.set_type, ', ' ORDER BY sa.position)
				FROM show_artists sa JOIN artists a ON a.id = sa.artist_id`).Scan(&bill).Error)
			assert.Equal(t, "PSY Stage Test Artist a-party-nights-1 0 headliner, PSY Stage Test Artist a-party-nights-2 1 performer", bill)
			require.NoError(t, f.db.Raw(`SELECT string_agg(act_name || ' ' || act_kind || ' ' || position, ', ' ORDER BY act_name) FROM show_text_acts`).Scan(&acts).Error)
			assert.Equal(t, "PSY Stage Test Act a-party-nights-1 DJ set 0, PSY Stage Test Act a-party-nights-2 comedy 1", acts)
			require.NoError(t, f.db.Raw(`SELECT string_agg(source_event_id, ', ' ORDER BY id) FROM shows WHERE is_party_night`).Scan(&party).Error)
			assert.Equal(t, "a/party-nights/disco, a/party-nights/dj-night", party)
			require.NoError(t, f.db.Raw(`SELECT string_agg(source_event_id || ' ' || night_kind, ', ' ORDER BY id) FROM shows WHERE night_kind IS NOT NULL`).Scan(&kinds).Error)
			assert.Equal(t, "a/party-nights/disco dance party", kinds)
		})
	}
}

// On a later day every date moves, and the shows keep their ids.
func TestPartyNights_MovesWithTheDay(t *testing.T) {
	f := setup(t)
	mustSeed(t, f.db, "party-nights", "--confirm")
	ids := idsOf(t, f.db, `SELECT id FROM shows ORDER BY id`)
	_, err := seedAt(t, f.db, testNow.AddDate(0, 0, 1), "party-nights", "--confirm")
	require.NoError(t, err)
	assert.Equal(t, ids, idsOf(t, f.db, `SELECT id FROM shows ORDER BY id`))
	var stale int64
	require.NoError(t, f.db.Raw(`SELECT count(*) FROM show_artists sa JOIN shows s ON s.id = sa.show_id WHERE sa.event_date <> s.event_date`).Scan(&stale).Error)
	assert.Zero(t, stale)
	var last time.Time
	require.NoError(t, f.db.Raw(`SELECT max(event_date) FROM shows`).Scan(&last).Error)
	assert.Equal(t, "2026-12-17T03:00:00Z", last.UTC().Format(time.RFC3339), "three days after 2026-12-13, at 20:00 in Tucson")
}

// The nightly jobs link the two artists who share a bill and give the pair a
// community of its own. Both rows are facts about the tool's own show, so clean
// takes them, and a real pair's rows stay.
func TestClean_TakesTheRowsDerivedFromATestBill(t *testing.T) {
	f := setup(t)
	require.NoError(t, f.db.Exec(`WITH s AS (INSERT INTO shows (title, event_date, status, created_at, updated_at)
			VALUES ('Real Show', NOW(), 'approved', NOW(), NOW()) RETURNING id),
		a AS (INSERT INTO artists (name, created_at, updated_at) VALUES ('Real One', NOW(), NOW()), ('Real Two', NOW(), NOW()) RETURNING id, name)
		INSERT INTO show_artists (show_id, artist_id, position) SELECT s.id, a.id, CASE a.name WHEN 'Real One' THEN 0 ELSE 1 END FROM s, a`).Error)
	// The rows of the real pair and of each seeded instance.
	nightly := func(pairs int) {
		t.Helper()
		_, err := catalog.NewArtistRelationshipService(f.db).DeriveSharedBills(1)
		require.NoError(t, err)
		res, err := catalog.NewRadioService(f.db).ComputeArtistCommunities()
		require.NoError(t, err)
		require.Equal(t, pairs, res.Communities)
		require.EqualValues(t, pairs, derivedLinks(t, f.db))
	}
	mustSeed(t, f.db, "party-nights", "--instance", "b", "--confirm")
	nightly(2)
	kept := snapshot(t, f.db)
	start := tableCounts(t, f.db)

	mustSeed(t, f.db, "party-nights", "--confirm")
	nightly(3)
	assert.Contains(t, mustSeed(t, f.db, "party-nights", "--confirm"), "No changes")

	assert.Contains(t, mustSeed(t, f.db, "clean"), "would remove 1 links derived between test artists")
	out := mustSeed(t, f.db, "clean", "--confirm")
	_, after, found := strings.Cut(out, "After:")
	require.True(t, found, out)
	for table, inScope := range map[string]int{"show_text_acts": 2, "artist_relationships": 1, "artist_communities": 1} {
		assert.Regexp(t, fmt.Sprintf(`(?m)^\s+%s +\d+ +%d$`, table, inScope), strings.TrimSuffix(out, after), "counted before")
		assert.Regexp(t, fmt.Sprintf(`(?m)^\s+%s +\d+ +0$`, table), after, "gone after")
	}
	assert.Equal(t, start, tableCounts(t, f.db))
	assert.Equal(t, kept, snapshot(t, f.db), "instance b is untouched")

	mustSeed(t, f.db, "clean", "--all", "--confirm")
	var left int64
	require.NoError(t, f.db.Raw(`SELECT (SELECT count(*) FROM venues) + (SELECT count(*) FROM show_text_acts)
		+ (SELECT count(*) FROM shows WHERE source_venue = 'psy-stage-seed')
		+ (SELECT count(*) FROM artists WHERE data_source = 'stage_seed')`).Scan(&left).Error)
	assert.Zero(t, left)
	assert.EqualValues(t, 1, derivedLinks(t, f.db), "the real pair's link stays")
	var labels []string
	require.NoError(t, f.db.Raw(`SELECT a.name FROM artist_communities c JOIN artists a ON a.id = c.label_artist_id`).Scan(&labels).Error)
	assert.Equal(t, []string{"Real One"}, labels, "the real pair's community stays")
}

// A text-only name somebody else put on a test show, and a link between test
// artists that anyone but the derivation had a hand in, are not the tool's: a
// clean deletes nothing, and for the name a second run refuses too.
func TestPartyNights_RefusesOverSomeoneElsesRows(t *testing.T) {
	const testPair = `(SELECT min(id) AS a, max(id) AS b FROM artists WHERE data_source = 'stage_seed') p`
	for name, tc := range map[string]struct {
		stmt    string
		table   string // the refusal names it
		reseeds bool
	}{
		"a name added to a test show": {`INSERT INTO show_text_acts (show_id, act_name, position)
			SELECT id, 'Somebody''s DJ', 5 FROM shows WHERE source_event_id = 'a/party-nights/disco'`, "show_text_acts", false},
		"a name that only starts like the tool's": {`INSERT INTO show_text_acts (show_id, act_name, position)
			SELECT id, 'PSY Stage Test Act x', 5 FROM shows WHERE source_event_id = 'a/party-nights/disco'`, "show_text_acts", false},
		"a vote on the test artists' link": {fmt.Sprintf(`INSERT INTO artist_relationship_votes (source_artist_id, target_artist_id, relationship_type, user_id, direction)
			SELECT p.a, p.b, 'shared_bills', (SELECT id FROM users WHERE email = 'stranger@example.org'), 1 FROM %s`, testPair), "artist_relationship_votes", true},
		"another source asserts the link": {fmt.Sprintf(`INSERT INTO artist_relationship_assertions (source_artist_id, target_artist_id, relationship_type, source)
			SELECT p.a, p.b, 'shared_bills', 'editor' FROM %s`, testPair), "artist_relationship_assertions", true},
		"a link of another kind": {fmt.Sprintf(`INSERT INTO artist_relationships (source_artist_id, target_artist_id, relationship_type)
			SELECT p.a, p.b, 'similar' FROM %s`, testPair), "artist_relationships.", true},
		"a link to a real artist": {`WITH real AS (INSERT INTO artists (name, created_at, updated_at) VALUES ('Real One', NOW(), NOW()) RETURNING id)
			INSERT INTO artist_relationships (source_artist_id, target_artist_id, relationship_type, auto_derived)
			SELECT min(a.id), real.id, 'shared_bills', true FROM artists a, real WHERE a.data_source = 'stage_seed' GROUP BY real.id`, "artist_relationships.", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			createUser(t, f.db, "stranger@example.org", false)
			mustSeed(t, f.db, "party-nights", "--confirm")
			_, err := catalog.NewArtistRelationshipService(f.db).DeriveSharedBills(1)
			require.NoError(t, err)
			res := f.db.Exec(tc.stmt)
			require.NoError(t, res.Error)
			require.EqualValues(t, 1, res.RowsAffected)
			before := tableCounts(t, f.db)

			for _, args := range [][]string{{"clean"}, {"clean", "--confirm"}, {"clean", "--all", "--confirm"}} {
				out, err := seed(t, f.db, args...)
				require.Error(t, err, out)
				assert.Contains(t, err.Error(), "did not create")
				assert.Contains(t, err.Error(), "("+tc.table)
			}
			_, err = seed(t, f.db, "party-nights", "--confirm")
			if tc.reseeds {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "did not create")
			}
			assert.Equal(t, before, tableCounts(t, f.db))
		})
	}
}

func TestPartyNights_ResultLine(t *testing.T) {
	f := setup(t)
	const tail = ` venue_slug=psy-stage-test-venue-a-tucson-az disco_slug=psy-stage-test-a-party-nights-disco` +
		` dj_night_slug=psy-stage-test-a-party-nights-dj-night concert_slug=%s mixed_slug=psy-stage-test-a-party-nights-mixed$`
	const concert = "psy-stage-test-a-party-nights-concert"
	assert.Regexp(t, `(?m)^result scenario=party-nights instance=a dry_run=true venue_id=0`+fmt.Sprintf(tail, concert), mustSeed(t, f.db, "party-nights"))
	assert.Regexp(t, `(?m)^result scenario=party-nights instance=a dry_run=false venue_id=\d+`+fmt.Sprintf(tail, concert), mustSeed(t, f.db, "party-nights", "--confirm"))
	require.NoError(t, f.db.Model(&catalogm.Show{}).Where("slug = ?", concert).Update("slug", "edited-slug").Error)
	assert.Regexp(t, `(?m)^result scenario=party-nights .*`+fmt.Sprintf(tail, "edited-slug"), mustSeed(t, f.db, "party-nights", "--confirm"), "the stored slug, not the computed one")
}
