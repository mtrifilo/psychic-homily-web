package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

// mbid gives a well-formed id with letters in it, so that letter case matters.
func mbid(n int) string { return fmt.Sprintf("abcdef00-0000-4000-8000-%012d", n) }

const environment = "test"

var longAgo = time.Date(2025, 1, 2, 3, 4, 5, 678901000, time.UTC)

type RepairSuite struct {
	suite.Suite
	testDB  *testutil.TestDatabase
	db      *gorm.DB
	user    uint
	episode uint
}

func TestRepairSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(RepairSuite))
}

func (s *RepairSuite) SetupTest() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	s.user = s.id(`INSERT INTO users (email, username) VALUES ('reader@example.com', 'reader') RETURNING id`)
	station := s.id(`INSERT INTO radio_stations (name, slug) VALUES ('Test', 'repair-test') RETURNING id`)
	show := s.id(`INSERT INTO radio_shows (station_id, name, slug) VALUES (?, 'Test', 'repair-test') RETURNING id`, station)
	s.episode = s.id(`INSERT INTO radio_episodes (show_id, air_date) VALUES (?, '2025-01-02') RETURNING id`, show)
}

func (s *RepairSuite) TearDownTest() { s.testDB.Cleanup() }

func (s *RepairSuite) exec(statement string, args ...any) {
	s.Require().NoError(s.db.Exec(statement, args...).Error)
}

func (s *RepairSuite) id(statement string, args ...any) (id uint) {
	s.Require().NoError(s.db.Raw(statement, args...).Scan(&id).Error)
	return id
}

// artist stores an artist, last changed long ago.
func (s *RepairSuite) artist(name, id string, change func(*catalogm.Artist)) uint {
	source := "musicbrainz"
	a := catalogm.Artist{Name: name, Slug: testutil.Ptr(strings.ToLower(name)), DataSource: &source, CreatedAt: longAgo, UpdatedAt: longAgo}
	if id != "" {
		a.MusicBrainzArtistID = &id
	}
	if change != nil {
		change(&a)
	}
	s.Require().NoError(s.db.Create(&a).Error)
	return a.ID
}

var group = 5000

// release stores a release with an outside link, credited to the artists.
func (s *RepairSuite) release(title string, artists ...uint) uint {
	group++
	id := s.id(`INSERT INTO releases (title, slug, release_type, release_year, data_source, source_confidence, musicbrainz_release_group_id, created_at, updated_at)
		VALUES (@title, @slug, 'lp', 2001, 'unknown', 0.90, @group, @then, @then) RETURNING id`,
		map[string]any{"title": title, "slug": fmt.Sprintf("release-%d", group), "group": mbid(group), "then": longAgo})
	for i, artist := range artists {
		s.exec(`INSERT INTO artist_releases (artist_id, release_id, role, position) VALUES (?, ?, 'main', ?)`, artist, id, i+3)
	}
	s.exec(`INSERT INTO release_external_links (release_id, platform, url, source, created_at) VALUES (?, 'bandcamp', ?, 'mb_backfill', ?)`,
		id, albumOf(id), longAgo)
	return id
}

func albumOf(release uint) string {
	return fmt.Sprintf("https://label%d.bandcamp.com/album/one", release)
}

func (s *RepairSuite) play(artist, release uint, source string) uint {
	return s.id(`INSERT INTO radio_plays (episode_id, artist_name, track_title, artist_id, release_id, release_link_source, match_state)
		VALUES (?, 'Somebody', ?, ?, ?, ?, 'matched') RETURNING id`, s.episode, fmt.Sprint(release, source), artist, release, source)
}

func wrong(artist uint, name, id string, releases ...uint) entry {
	return entry{ArtistID: artist, Name: name, MBID: id, Releases: append([]uint{}, releases...), Links: map[string][]*string{},
		PlaceBefore: []*string{nil, nil, nil}, PlaceAfter: []*string{nil, nil, nil}}
}

func (s *RepairSuite) file(doc any) string {
	raw, err := json.Marshal(doc)
	s.Require().NoError(err)
	path := filepath.Join(s.T().TempDir(), "plan.json")
	s.Require().NoError(os.WriteFile(path, raw, 0o600))
	return path
}

func (s *RepairSuite) run(opts options) (string, error) {
	var out bytes.Buffer
	err := run(context.Background(), s.db, environment, opts, &out)
	return out.String(), err
}

var digestLine = regexp.MustCompile(`Plan digest: (\S+)`)

func (s *RepairSuite) dryRun(opts options) (out, digest string) {
	before := s.everything()
	out, err := s.run(opts)
	s.Require().NoError(err)
	s.Require().Equal(before, s.everything(), "a dry run writes nothing")
	m := digestLine.FindStringSubmatch(out)
	s.Require().Len(m, 2, out)
	return out, m[1]
}

func (s *RepairSuite) confirmed(opts options, digest string) options {
	opts.Confirm, opts.ExpectPlan, opts.RecordPath = true, digest, filepath.Join(s.T().TempDir(), "record.jsonl")
	return opts
}

// apply does a dry run and the confirmed run, and returns the record.
func (s *RepairSuite) apply(opts options) string {
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().NoError(err)
	return opts.RecordPath
}

// everything is each row of each table, but for the queue of pages to refresh and
// the time an artist changed.
func (s *RepairSuite) everything() map[string][]string {
	var tables []string
	s.Require().NoError(s.db.Raw(`SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'page_refresh_queue'`).Scan(&tables).Error)
	s.Require().Greater(len(tables), 50)
	all := map[string][]string{}
	for _, table := range tables {
		but := ""
		if table == "artists" {
			but = " - 'updated_at'"
		}
		var rows []string
		s.Require().NoError(s.db.Raw(fmt.Sprintf(`SELECT (to_jsonb(t)%s)::text AS row FROM %q t ORDER BY 1`, but, table)).Scan(&rows).Error)
		all[table] = rows
	}
	return all
}

func (s *RepairSuite) column(query string, args ...any) *string {
	var value *string
	s.Require().NoError(s.db.Raw(query, args...).Scan(&value).Error)
	return value
}

func (s *RepairSuite) of(artist uint, column string) *string {
	return s.column(`SELECT `+column+`::text FROM artists WHERE id = ?`, artist)
}

func (s *RepairSuite) count(table, where string, args ...any) (n int) {
	s.Require().NoError(s.db.Raw(`SELECT count(*) FROM `+table+` WHERE `+where, args...).Scan(&n).Error)
	return n
}

// full stores an artist with everything that a wrong match can leave behind.
func (s *RepairSuite) full() (entry, uint) {
	theirs := "https://othernimbus.bandcamp.com"
	nimbus := s.artist("Nimbus", strings.ToUpper(mbid(1)), func(a *catalogm.Artist) {
		a.Social.Spotify, a.Social.Bandcamp = testutil.Ptr("https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA"), &theirs
		a.Social.Website = testutil.Ptr("https://right.example")
		a.City, a.Country = testutil.Ptr("Hamburg"), testutil.Ptr("Germany")
	})
	first, second, own := s.release("First", nimbus), s.release("Second", nimbus), s.release("Own", nimbus)
	label := s.id(`INSERT INTO labels (name, slug) VALUES ('Label', 'label') RETURNING id`)
	s.exec(`INSERT INTO release_labels (release_id, label_id, catalog_number) VALUES (?, ?, 'CAT-1')`, first, label)
	s.exec(`INSERT INTO release_label_assertions (release_id, label_id, source, created_at) VALUES (?, ?, 'musicbrainz', ?) ON CONFLICT DO NOTHING`, first, label, longAgo)
	s.exec(`INSERT INTO artist_release_alert_batch (artist_id, release_id, alert_week, created_at) VALUES (?, ?, '2025-01-06', ?)`, nimbus, second, longAgo)
	s.exec(`INSERT INTO label_release_alert_batch (label_id, release_id, alert_week, created_at) VALUES (?, ?, '2025-01-06', ?)`, label, first, longAgo)
	s.exec(`INSERT INTO image_enrich_queue (entity_type, entity_id, created_at, updated_at) VALUES ('release', @r, @then, @then), ('artist', @r, @then, @then), ('release', @own, @then, @then)`,
		map[string]any{"r": first, "own": own, "then": longAgo})
	s.play(nimbus, first, "matcher")
	s.play(nimbus, first, "backfill")
	s.play(nimbus, own, "matcher")
	s.exec(`UPDATE artists SET bandcamp_embed_url = ?, bandcamp_embed_source = 'release_derived', discography_synced_at = ? WHERE id = ?`, albumOf(second), longAgo, nimbus)
	mate := s.artist("Mate", mbid(2), nil)
	s.exec(`INSERT INTO artist_relationships (source_artist_id, target_artist_id, relationship_type, score, auto_derived, detail, created_at, updated_at)
		VALUES (@a, @b, 'member_of', 0.7, true, '{"a": [1.50]}', @then, @then), (@a, @b, 'shared_bills', 0.3, true, NULL, @then, @then)`,
		map[string]any{"a": min(nimbus, mate), "b": max(nimbus, mate), "then": longAgo})
	s.exec(`INSERT INTO artist_relationship_assertions (source_artist_id, target_artist_id, relationship_type, source, created_at) VALUES (?, ?, 'member_of', 'musicbrainz', ?)`,
		min(nimbus, mate), max(nimbus, mate), longAgo)

	e := wrong(nimbus, "Nimbus", mbid(1), first, second)
	e.Links["spotify"] = []*string{testutil.Ptr("https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA"), nil}
	e.Links["bandcamp"] = []*string{&theirs, testutil.Ptr("https://nimbus.bandcamp.com")}
	e.Links["facebook"] = []*string{nil, testutil.Ptr("https://www.facebook.com/profile.php?id=61570000000000")}
	e.PlaceBefore = []*string{testutil.Ptr("Hamburg"), nil, testutil.Ptr("Germany")}
	e.PlaceAfter = []*string{testutil.Ptr("Chicago"), testutil.Ptr("IL"), testutil.Ptr("United States")}
	return e, own
}

func (s *RepairSuite) TestRepairsAndPutsEverythingBack() {
	e, own := s.full()
	s.exec(`UPDATE radio_plays SET musicbrainz_artist_id = ? WHERE release_id = ?`, strings.ToUpper(mbid(1)), own)
	start := s.everything()
	opts := options{repairsPath: s.file([]entry{e})}

	out, digest := s.dryRun(opts)
	s.Regexp(`^repair1-releases2-skip0-`, digest)
	for _, want := range []string{
		"releases to delete              2, linked to 2 radio plays",
		`bandcamp: "https://othernimbus.bandcamp.com" -> "https://nimbus.bandcamp.com"`,
		`place: "Hamburg, Germany" -> "Chicago, IL, United States" (metro "16980")`,
		fmt.Sprintf(`delete release %d "First", 2 plays`, e.Releases[0]),
		"players 1, marks 1, members 1\n", "it came from a release, and from none that the plan leaves to the artist", "computed link \"member_of\" of",
		"plays of 1 artists\n", `"Nimbus": 1 radio plays`,
		"releases that drop out of the weekly release email: 1, not mailed yet: 1\n",
		"releases that drop out of the weekly label roundup: 1, not sent yet: 1\n",
	} {
		s.Contains(out, want)
	}

	record := s.apply(opts)
	s.Nil(s.of(e.ArtistID, "musicbrainz_artist_id"))
	s.Nil(s.of(e.ArtistID, "spotify"))
	s.Equal("https://nimbus.bandcamp.com", *s.of(e.ArtistID, "bandcamp"))
	s.Equal("https://right.example", *s.of(e.ArtistID, "website"), "a link the plan does not name stays")
	s.Equal([]string{"Chicago", "IL", "United States", "16980"}, []string{*s.of(e.ArtistID, "city"), *s.of(e.ArtistID, "state"), *s.of(e.ArtistID, "country"), *s.of(e.ArtistID, "metro")})
	s.Equal(albumOf(e.Releases[1]), *s.of(e.ArtistID, "bandcamp_embed_url"), "the player stays without --clear-derived")
	s.Equal(1, s.count("releases", "true"))
	s.Equal(3, s.count("radio_plays", "artist_id = ? AND match_state = 'matched'", e.ArtistID), "every play stays with the artist")
	s.Equal(2, s.count("radio_plays", "release_id IS NULL AND release_link_source IS NULL"))
	s.Equal(1, s.count("radio_plays", "release_id = ? AND release_link_source = 'matcher'", own))
	s.Equal(1, s.count("image_enrich_queue", "entity_type = 'artist'"), "an artist with the number of a release keeps its place")
	s.Equal(1, s.count("image_enrich_queue", "entity_type = 'release'"))
	s.Equal(2, s.count("artist_relationships", "true"))

	second, digest := s.dryRun(opts)
	s.Contains(second, "To repair: 0 artists\n")
	_, err := s.run(s.confirmed(opts, digest))
	s.ErrorContains(err, "the plan changes nothing")

	// What the first run left can go in a later one.
	opts.clear = clearable
	out, _ = s.dryRun(opts)
	s.Contains(out, "players 0, marks 0, members 0\n")
	clearing := s.apply(opts)
	s.Equal(albumOf(own), *s.of(e.ArtistID, "bandcamp_embed_url"), "the next player by the catalog's rule")
	s.Nil(s.of(e.ArtistID, "discography_synced_at"))
	s.Equal(1, s.count("artist_relationships", "relationship_type = 'shared_bills'"))
	s.Equal(0, s.count("artist_relationship_assertions", "true"))

	s.apply(options{undoPath: clearing})
	s.apply(options{undoPath: record})
	s.Equal(start, s.everything())
	out, _ = s.dryRun(options{undoPath: record})
	s.Contains(out, "To put back: 0 artists\n")
}

// One run with everything, undone in one run.
func (s *RepairSuite) TestUndoesARunThatCleared() {
	e, _ := s.full()
	start := s.everything()
	s.apply(options{undoPath: s.apply(options{repairsPath: s.file([]entry{e}), clear: clearable})})
	s.Equal(start, s.everything())
}

// A run can have only releases to delete, or only links between artists.
func (s *RepairSuite) TestARunWithoutAnArtistColumn() {
	e, _ := s.full()
	hidden := e.Releases[1]
	s.exec(`UPDATE releases SET data_source = 'editor' WHERE id = ?`, hidden)
	opts := options{repairsPath: s.file([]entry{e})}
	s.apply(opts)
	s.exec(`UPDATE releases SET data_source = 'unknown' WHERE id = ?`, hidden)

	for _, clear := range [][]string{nil, {clearMembers}} {
		opts.clear = clear
		before := s.everything()
		record := s.apply(opts)
		s.NotEqual(before, s.everything())
		s.apply(options{undoPath: record})
		s.Equal(before, s.everything())
		s.apply(opts)
	}
}

func (s *RepairSuite) TestAnEmptyValueIsEmptyHoweverItIsStored() {
	id := s.artist("Blank", mbid(1), func(a *catalogm.Artist) {
		a.City, a.State, a.Country, a.Social.Website = testutil.Ptr("Hamburg"), testutil.Ptr(""), testutil.Ptr("Germany"), testutil.Ptr("")
	})
	start := s.everything()
	e := wrong(id, "Blank", mbid(1))
	e.PlaceBefore = []*string{testutil.Ptr("Hamburg"), nil, testutil.Ptr("Germany")}
	e.Links["website"] = []*string{nil, testutil.Ptr("https://right.example")}
	record := s.apply(options{repairsPath: s.file([]entry{e})})
	s.Nil(s.of(id, "city"))
	s.Equal("https://right.example", *s.of(id, "website"))
	s.apply(options{undoPath: record})
	s.Equal(start, s.everything())
}

// The player of a listed release that stays is the other act's too.
func (s *RepairSuite) TestTheNextPlayerIsNotTheOtherActs() {
	e, own := s.full()
	s.exec(`UPDATE releases SET data_source = 'editor' WHERE id = ?`, e.Releases[0])
	s.exec(`UPDATE releases SET release_year = 1990 WHERE id = ?`, own)
	s.apply(options{repairsPath: s.file([]entry{e}), clear: []string{clearPlayers}})
	s.Equal(albumOf(own), *s.of(e.ArtistID, "bandcamp_embed_url"))
}

func (s *RepairSuite) TestALaterRunFillsNothingThatWasEmptiedSince() {
	e, _ := s.full()
	city := s.artist("City", mbid(8), nil)
	c := wrong(city, "City", mbid(8))
	c.PlaceAfter = []*string{testutil.Ptr("Oslo"), nil, testutil.Ptr("Norway")}
	opts := options{repairsPath: s.file([]entry{e, c})}
	s.apply(opts)
	s.exec(`UPDATE artists SET facebook = NULL, city = NULL, country = NULL WHERE id IN ?`, []uint{e.ArtistID, city})
	opts.clear = clearable
	out, _ := s.dryRun(opts)
	s.Contains(out, skipEmptied+": 2\n")
	s.apply(opts)
	s.Nil(s.of(e.ArtistID, "facebook"))
	s.Nil(s.of(city, "city"))
}

// A column that nothing used can go without making the record useless.
func (s *RepairSuite) TestUndoAfterAColumnIsGone() {
	e, _ := s.full()
	s.exec(`ALTER TABLE releases ADD COLUMN unused text, ADD COLUMN used text`)
	s.exec(`UPDATE releases SET used = 'x' WHERE id = ?`, e.Releases[0])
	record := s.apply(options{repairsPath: s.file([]entry{e})})
	s.exec(`ALTER TABLE releases DROP COLUMN unused, DROP COLUMN used`)
	out, _ := s.dryRun(options{undoPath: record})
	s.Contains(out, skipNoColumn+": 1\n")
	s.apply(options{undoPath: record})
	s.Equal(0, s.count("releases", "id = ?", e.Releases[0]))
	s.Equal(1, s.count("releases", "id = ?", e.Releases[1]))
}

func (s *RepairSuite) TestUndoLeavesAnArtistThatWasMatchedAnew() {
	e, _ := s.full()
	record := s.apply(options{repairsPath: s.file([]entry{e})})
	s.exec(`UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?`, mbid(77), e.ArtistID)
	out, _ := s.dryRun(options{undoPath: record})
	s.Contains(out, "To put back: 0 artists\n")
	s.Contains(out, skipMatched+": 1\n")
}

func (s *RepairSuite) TestLeavesWhatIsNoLongerAsJudged() {
	link := "https://instagram.com/old"
	renamed, matched := s.artist("New", mbid(1), nil), s.artist("Matched", mbid(20), nil)
	drift := s.artist("Drift", mbid(3), func(a *catalogm.Artist) {
		a.Social.Instagram, a.City = testutil.Ptr("https://instagram.com/mine"), testutil.Ptr("Oslo")
	})
	taken := s.artist("Taken", mbid(4), func(a *catalogm.Artist) { a.Social.Instagram = &link })
	holder := s.artist("Holder", "", func(a *catalogm.Artist) { a.Social.Instagram = testutil.Ptr("@NEW") })
	bySomebody := s.artist("Emptied", "", func(a *catalogm.Artist) { a.Social.Instagram = &link })
	kept := s.release("Of the renamed", renamed)
	of := func(id uint, name string, n int, after *string, releases ...uint) entry {
		e := wrong(id, name, mbid(n), releases...)
		e.Links["instagram"] = []*string{&link, after}
		return e
	}
	driftEntry := of(drift, "Drift", 3, nil)
	driftEntry.PlaceBefore, driftEntry.PlaceAfter = []*string{testutil.Ptr("Paris"), nil, nil}, []*string{nil, nil, nil}

	out, _ := s.dryRun(options{repairsPath: s.file([]entry{of(renamed, "Old", 1, nil, kept), of(matched, "Matched", 2, nil), driftEntry,
		of(taken, "Taken", 4, testutil.Ptr("https://instagram.com/new")), of(bySomebody, "Emptied", 5, nil), of(999999, "Gone", 6, nil)})})
	for _, want := range []string{
		"To repair: 3 artists\n",
		skipGone + ": 1\n", skipRenamed + ": 1\n", `"Old", everything ("New")`, skipOtherID + ": 1\n",
		skipNotJudged + ": 2\n", `"Drift", instagram ("https://instagram.com/mine")`, `"Drift", place ("Oslo")`,
		skipInUse + ": 1\n", fmt.Sprintf(`"Taken", instagram ("https://instagram.com/new": artist %d)`, holder),
		skipDone + ": 1\n", `"Emptied", MusicBrainz id`,
	} {
		s.Contains(out, want)
	}
	s.NotContains(out, "delete release")
}

// The rows that a person leaves behind, one table at a time, so that a table that
// joins the inventory keeps a release from being deleted by itself.
func (s *RepairSuite) TestKeepsAReleaseThatAPersonUsed() {
	nimbus, other := s.artist("Nimbus", mbid(1), nil), s.artist("Other", "", nil)
	person := map[string]func(uint){
		"credited to somebody else": func(r uint) {
			s.exec(`INSERT INTO artist_releases (artist_id, release_id, role) VALUES (?, ?, 'featured')`, other, r)
		},
		traceMeaning["releases"]:                 func(r uint) { s.exec(`UPDATE releases SET data_source = 'editor' WHERE id = ?`, r) },
		traceMeaning["radio_plays"]:              func(r uint) { s.play(nimbus, r, "admin") },
		traceMeaning["release_label_assertions"]: func(r uint) { s.labelByHand(r) },
		traceMeaning["label by hand"]: func(r uint) {
			s.exec(`INSERT INTO audit_logs (action, entity_type, entity_id, metadata) VALUES ('add_release_to_label', 'label', 1, jsonb_build_object('release_id', CAST(? AS int)))`, r)
		},
	}
	inventory := 0
	for _, ref := range catalog.EntityRefColumns() {
		if ref.Table == imageQueue {
			continue
		}
		inventory++
		meaning := traceMeaning[ref.Table]
		s.Require().NotEmpty(meaning, ref.Table)
		person[meaning] = func(r uint) { s.bareRow(ref.Table, ref.IDColumn, r) }
	}
	s.Greater(inventory, 10)

	e := wrong(nimbus, "Nimbus", mbid(1))
	titles := map[string]uint{}
	for meaning, leave := range person {
		id := s.release(meaning, nimbus)
		leave(id)
		titles[meaning] = id
		e.Releases = append(e.Releases, id)
	}
	free := s.release("Free", nimbus)
	e.Releases = append(e.Releases, free)
	opts := options{repairsPath: s.file([]entry{e})}
	out, _ := s.dryRun(opts)
	for meaning, id := range titles {
		s.Regexp(fmt.Sprintf(`release %d \(%s`, id, regexp.QuoteMeta(fmt.Sprintf("%q", meaning))), out)
		if meaning != "credited to somebody else" {
			s.Contains(out, fmt.Sprintf("%q: %s (1)", meaning, meaning))
		}
	}
	s.apply(opts)
	s.Equal(len(person), s.count("releases", "true"))
	s.Equal(0, s.count("releases", "id = ?", free))
}

func (s *RepairSuite) labelByHand(release uint) {
	label := s.id(`INSERT INTO labels (name, slug) VALUES ('Hand', 'hand') RETURNING id`)
	s.exec(`INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)`, release, label)
	s.exec(`DELETE FROM release_label_assertions WHERE release_id = ?`, release)
	s.exec(`INSERT INTO release_label_assertions (release_id, label_id, source) VALUES (?, ?, 'editor')`, release, label)
}

// bareRow puts a row that names a release into any table, past its constraints.
func (s *RepairSuite) bareRow(table, idColumn string, release uint) {
	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		var needed []struct{ Name, Type string }
		if err := tx.Raw(`SELECT attname AS name, format_type(atttypid, atttypmod) AS type FROM pg_attribute WHERE attrelid = CAST(? AS regclass) AND attnum > 0
			AND NOT attisdropped AND attnotnull AND NOT atthasdef AND attname NOT IN ('id', 'entity_type', ?)`, table, idColumn).Scan(&needed).Error; err != nil {
			return err
		}
		names, values := []string{"entity_type", idColumn}, []string{"'release'", fmt.Sprint(release)}
		for _, column := range needed {
			value := fmt.Sprint(s.user)
			switch {
			case strings.Contains(column.Type, "json"):
				value = `'[]'`
			case strings.Contains(column.Type, "timestamp"):
				value = `now()`
			case strings.Contains(column.Type, "char"), column.Type == "text":
				value = `'x'`
			}
			names, values = append(names, `"`+column.Name+`"`), append(values, value)
		}
		var checks []string
		if err := tx.Raw(`SELECT conname FROM pg_constraint WHERE conrelid = CAST(? AS regclass) AND contype = 'c'`, table).Scan(&checks).Error; err != nil {
			return err
		}
		for _, check := range checks {
			if err := tx.Exec(fmt.Sprintf(`ALTER TABLE %s DROP CONSTRAINT %q`, table, check)).Error; err != nil {
				return err
			}
		}
		return tx.Exec(`SET LOCAL session_replication_role = replica;` + fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, table, strings.Join(names, ", "), strings.Join(values, ", "))).Error
	}), table)
}

func (s *RepairSuite) TestUndoLeavesWhatChangedSince() {
	e, own := s.full()
	record := s.apply(options{repairsPath: s.file([]entry{e}), clear: clearable})
	first, second := e.Releases[0], e.Releases[1]

	s.exec(`UPDATE artists SET city = 'Oslo' WHERE id = ?`, e.ArtistID)
	thief := s.artist("Thief", "", func(a *catalogm.Artist) {
		a.Social.Spotify = testutil.Ptr("https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA")
	})
	s.exec(`UPDATE releases SET musicbrainz_release_group_id = ? WHERE id = ?`, mbid(group-1), own)
	s.exec(`UPDATE radio_plays SET artist_id = ? WHERE track_title = ?`, thief, fmt.Sprint(first, "backfill"))

	out, _ := s.dryRun(options{undoPath: record})
	for _, want := range []string{
		skipChanged + ": 1\n", `"Nimbus", place ("Oslo, IL, United States" (metro "16980"))`,
		skipHeld + ": 1\n", fmt.Sprintf(`artist %d)`, thief),
		skipTaken + ": 1\n", fmt.Sprintf(`release %d ("Second": release %d)`, second, own),
		skipPlay + ": 1\n",
	} {
		s.Contains(out, want)
	}
	s.apply(options{undoPath: record})
	s.Equal(1, s.count("releases", "id = ?", first))
	s.Equal(0, s.count("releases", "id = ?", second))
	s.Equal(1, s.count("radio_plays", "release_id = ?", first))
	s.Equal(strings.ToUpper(mbid(1)), *s.of(e.ArtistID, "musicbrainz_artist_id"))
	s.Nil(s.of(e.ArtistID, "spotify"))
	s.Equal("Oslo", *s.of(e.ArtistID, "city"))

	s.exec(`DELETE FROM releases WHERE id = ?`, first)
	s.exec(`INSERT INTO entity_former_slugs (entity_type, former_slug, entity_id) VALUES ('release', ?, ?)`, fmt.Sprintf("release-%d", group-2), own)
	out, _ = s.dryRun(options{undoPath: record})
	s.Contains(out, fmt.Sprintf(`release %d ("First": release %d)`, first, own), "its address leads to another release")
	s.exec(`DELETE FROM entity_former_slugs`)
	s.exec(`DELETE FROM labels`)
	out, _ = s.dryRun(options{undoPath: record})
	s.Contains(out, skipNoNamed+": 1\n")
}

// Apart from the album player, which is behind a flag, and the admin log, a
// repair leaves what the API leaves.
func (s *RepairSuite) TestDeletesAsTheAPIDoes() {
	left := func(remove func(entry)) map[string][]string {
		s.TearDownTest()
		s.SetupTest()
		group = 7000
		e, _ := s.full()
		e.Links, e.PlaceAfter = map[string][]*string{}, e.PlaceBefore
		remove(e)
		s.exec(`UPDATE artists SET musicbrainz_artist_id = NULL`)
		// The API's deletion leaves the source of a link that is gone.
		s.exec(`UPDATE radio_plays SET release_link_source = NULL WHERE release_id IS NULL`)
		s.exec(`UPDATE users SET created_at = @then, updated_at = @then`, map[string]any{"then": longAgo})
		s.exec(`UPDATE labels SET created_at = @then, updated_at = @then`, map[string]any{"then": longAgo})
		s.exec(`UPDATE radio_plays SET created_at = ?`, longAgo)
		all := s.everything()
		for _, table := range []string{"radio_stations", "radio_shows", "radio_episodes"} {
			delete(all, table)
		}
		return all
	}
	byAPI := left(func(e entry) {
		for _, id := range e.Releases {
			s.Require().NoError(catalog.NewReleaseService(s.db).DeleteRelease(id))
		}
	})
	byRepair := left(func(e entry) {
		s.apply(options{repairsPath: s.file([]entry{e}), clear: []string{clearPlayers}})
	})
	for table := range byAPI {
		s.Equal(byAPI[table], byRepair[table], table)
	}
}

func (s *RepairSuite) TestConfirmRefusesAPlanThatChanged() {
	e, _ := s.full()
	opts := options{repairsPath: s.file([]entry{e})}
	_, digest := s.dryRun(opts)
	s.bareRow("user_bookmarks", "entity_id", e.Releases[0])
	before := s.everything()
	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.ErrorContains(err, "the plan is now repair1-releases1-skip1-")
	s.NoFileExists(opts.RecordPath)
	s.Equal(before, s.everything())
}

// A bookmark names a release without a foreign key, so it can come between the
// plan and the deletion.
func (s *RepairSuite) TestABookmarkDuringTheRunRollsItBack() {
	e, _ := s.full()
	in := input{entries: []entry{e}}
	now, err := loadStored(s.db, in.entries, nil)
	s.Require().NoError(err)
	p := planRepairs(in, nil, now)
	s.bareRow("user_bookmarks", "entity_id", e.Releases[0])
	before := s.everything()
	s.ErrorIs(s.db.Transaction(p.Write), mbtool.ErrChanged)
	s.Equal(before, s.everything())
}

func (s *RepairSuite) TestReadsGoOnAndANewReferenceWaits() {
	e, _ := s.full()
	writer := s.db.Begin()
	s.Require().NoError(writer.Error)
	defer writer.Rollback()
	s.Require().NoError(mbtool.LockArtists(writer))
	s.Require().NoError(lockStored(writer, []uint{e.ArtistID}, e.Releases))
	now, err := loadStored(writer, []entry{e}, clearable)
	s.Require().NoError(err)
	p := planRepairs(input{entries: []entry{e}}, clearable, now)

	quick := func(statement string, args ...any) error {
		return s.db.Transaction(func(tx *gorm.DB) error {
			s.Require().NoError(tx.Exec(`SET LOCAL lock_timeout = '200ms'`).Error)
			return tx.Exec(statement, args...).Error
		})
	}
	const link = `INSERT INTO radio_plays (episode_id, artist_name, artist_id, release_id) VALUES (?, 'x', ?, ?)`
	s.ErrorContains(quick(link, s.episode, e.ArtistID, e.Releases[0]), "lock timeout")
	s.Require().NoError(p.Write(writer))
	for _, table := range []string{"artists", "releases", "artist_releases", "radio_plays", "artist_relationships", "release_external_links"} {
		s.NoError(quick(`SELECT * FROM `+table), table)
	}
	s.NoError(quick(`INSERT INTO radio_plays (episode_id, artist_name, artist_id) VALUES (?, 'x', ?)`, s.episode, e.ArtistID), "nor does a play of the artist")
}

// The plan is made only once nobody can add to a listed release: a row that was on
// its way when the run began is seen, and not lost with the release.
func (s *RepairSuite) TestConfirmWaitsForARowOnItsWay() {
	e, _ := s.full()
	other := s.artist("Other", "", nil)
	opts := options{repairsPath: s.file([]entry{e})}
	_, digest := s.dryRun(opts)

	writer := s.db.Begin()
	s.Require().NoError(writer.Error)
	defer writer.Rollback()
	s.Require().NoError(writer.Exec(`INSERT INTO artist_releases (artist_id, release_id, role) VALUES (?, ?, 'featured')`, other, e.Releases[0]).Error)
	done := testutil.StartOnAnotherConnection(s.T(), s.db, func() error {
		_, err := s.run(s.confirmed(opts, digest))
		return err
	})
	s.Require().NoError(writer.Commit().Error)
	s.ErrorContains(testutil.AwaitConcurrentWrite(s.T(), done), "the plan is now repair1-releases1-skip1-")
	s.Equal(1, s.count("releases", "id = ?", e.Releases[0]))
}

// What a person should look at before --confirm.
func (s *RepairSuite) TestPointsOutWhatToLookAt() {
	e, _ := s.full()
	s.exec(`UPDATE release_external_links SET source = NULL WHERE release_id = ?`, e.Releases[1])
	s.exec(`DELETE FROM release_labels`)
	s.exec(`UPDATE artists SET created_at = now(), data_source = 'bandcamp' WHERE id = ?`, e.ArtistID)
	s.exec(`INSERT INTO artist_link_suggestions (artist_id, platform, url, source, mb_artist_id, confidence) VALUES
		(@id, 'spotify', 'https://open.spotify.com/artist/wrong', 'musicbrainz', @wrong, 'high'),
		(@id, 'spotify', 'https://open.spotify.com/artist/other', 'musicbrainz', @other, 'high')`,
		map[string]any{"id": e.ArtistID, "wrong": mbid(1), "other": mbid(9)})
	homeless := s.artist("Homeless", mbid(3), nil)
	out, _ := s.dryRun(options{repairsPath: s.file([]entry{e, wrong(homeless, "Homeless", mbid(3))})})
	for _, want := range []string{
		fmt.Sprintf("look at them before --confirm: [%d]\n", e.Releases[1]),
		"name as new bands: 1\n", "for the artists that end without a city: 1\n", "whose data source is not musicbrainz: 1\n",
		"link suggestions of 1 artists", `"Nimbus": "https://open.spotify.com/artist/wrong"`, "pending link suggestions 1\n",
	} {
		s.Contains(out, want)
	}
}

func (s *RepairSuite) TestStopsAtATableItDoesNotCopy() {
	e, _ := s.full()
	s.exec(`CREATE TABLE release_notes (label_id integer, release_id integer, FOREIGN KEY (release_id, label_id) REFERENCES release_labels (release_id, label_id) ON DELETE CASCADE)`)
	_, err := s.run(options{repairsPath: s.file([]entry{e})})
	s.ErrorContains(err, "the table release_notes refers to releases")
	s.exec(`DROP TABLE release_notes`)
	s.exec(`CREATE TABLE bond_notes (source bigint, target bigint, kind varchar, FOREIGN KEY (source, target, kind)
		REFERENCES artist_relationships (source_artist_id, target_artist_id, relationship_type) ON DELETE CASCADE)`)
	_, err = s.run(options{repairsPath: s.file([]entry{e})})
	s.ErrorContains(err, "the table bond_notes refers to artist_relationships")
}

// A player that a person chose, or that sits on a page the plan does not take
// away, is never cleared.
func (s *RepairSuite) TestClearsOnlyAPlayerThatIsProven() {
	page, theirs := "https://theirs.bandcamp.com", "https://theirs.bandcamp.com/album/x"
	player := func(name, url, source string, n int) entry {
		id := s.artist(name, mbid(n), func(a *catalogm.Artist) { a.Social.Bandcamp = &page })
		s.exec(`UPDATE artists SET bandcamp_embed_url = ?, bandcamp_embed_source = ? WHERE id = ?`, url, source, id)
		e := wrong(id, name, mbid(n))
		e.Links["bandcamp"] = []*string{&page, nil}
		return e
	}
	// Its release goes, but the player is on the page that the artist keeps.
	keeps := player("Keeps", theirs, "release_derived", 4)
	keeps.Links = map[string][]*string{}
	keeps.Releases = []uint{s.release("Own page", keeps.ArtistID)}
	s.exec(`UPDATE release_external_links SET url = ? WHERE release_id = ?`, theirs, keeps.Releases[0])
	// A release that the plan does not list is on the page that goes.
	unlisted := player("Unlisted", theirs, "release_derived", 5)
	s.exec(`UPDATE release_external_links SET url = ? WHERE release_id = ?`, theirs, s.release("Theirs too", unlisted.ArtistID))
	entries := []entry{unlisted, keeps, player("Resolved", theirs, "profile_resolved", 1), player("Elsewhere", "https://ours.bandcamp.com/album/x", "profile_resolved", 2),
		player("Manual", theirs, "manual", 3)}
	opts := options{repairsPath: s.file(entries), clear: []string{clearPlayers}}
	out, _ := s.dryRun(opts)
	s.Contains(out, fmt.Sprintf("look at them before --confirm: 1\n    artist %d \"Keeps\": release %d", keeps.ArtistID, keeps.Releases[0]))
	s.apply(opts)
	s.NotNil(s.of(keeps.ArtistID, "bandcamp_embed_url"))
	s.Nil(s.of(unlisted.ArtistID, "bandcamp_embed_url"))
	entries = entries[2:]
	s.Nil(s.of(entries[0].ArtistID, "bandcamp_embed_url"))
	s.Nil(s.of(entries[0].ArtistID, "bandcamp_embed_source"))
	s.NotNil(s.of(entries[1].ArtistID, "bandcamp_embed_url"))
	s.NotNil(s.of(entries[2].ArtistID, "bandcamp_embed_url"))
}

func (s *RepairSuite) TestUndoRefusesAForeignRecord() {
	e, _ := s.full()
	record := s.apply(options{repairsPath: s.file([]entry{e})})
	var out bytes.Buffer
	s.ErrorContains(run(context.Background(), s.db, "production", options{undoPath: record}, &out), "not on this database")

	raw, err := os.ReadFile(record)
	s.Require().NoError(err)
	for old, reason := range map[string]string{
		`"kind":"repair"`:          "not a repair",
		`"release_id"`:             "belongs to another release or artist, or has another title",
		`"artist_releases":`:       "it has rows of users",
		`"musicbrainz_artist_id":`: "this command does not write",
	} {
		changed := strings.ReplaceAll(string(raw), old, map[string]string{`"kind":"repair"`: `"kind":"save"`, `"release_id"`: `"other_id"`,
			`"artist_releases":`: `"users":`, `"musicbrainz_artist_id":`: `"slug":`}[old])
		path := filepath.Join(s.T().TempDir(), "record.jsonl")
		s.Require().NoError(os.WriteFile(path, []byte(changed), 0o600))
		_, err := s.run(options{undoPath: path})
		s.ErrorContains(err, reason, old)
	}
	withMembers := s.apply(options{repairsPath: s.file([]entry{e}), clear: []string{clearMembers}})
	saved, _, err := mbtool.ReadSaved(withMembers, checkSaved)
	s.Require().NoError(err)
	link := saved.Changes[0].Members[0].Rows[memberTables[0]]
	link[0] = json.RawMessage(strings.Replace(string(link[0]), "member_of", "shared_bills", 1))
	_, err = s.run(options{undoPath: s.file(saved)})
	s.ErrorContains(err, "its row of artist_relationships is about another link", "the dry run would print another one")

	forged := strings.Replace(string(raw), `"catalog_number"`, `"catalog_number) VALUES (1); --"`, 1)
	path := filepath.Join(s.T().TempDir(), "record.jsonl")
	s.Require().NoError(os.WriteFile(path, []byte(forged), 0o600))
	forgedOut, _ := s.dryRun(options{undoPath: path})
	s.Contains(forgedOut, skipNoColumn+": 1\n")
	s.NotContains(forgedOut, fmt.Sprintf("put back release %d ", e.Releases[0]))
}
