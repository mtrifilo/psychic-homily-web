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

	"psychic-homily-backend/cmd/propose-musicbrainz-credits/credits"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/notification"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

// artistMBID and albumMBID give well-formed ids with letters in them, so that
// letter case matters.
func artistMBID(n uint) string { return fmt.Sprintf("abcdef00-0000-4000-8000-%012d", n) }
func albumMBID(n uint) string  { return fmt.Sprintf("fedcba00-0000-4000-8000-%012d", n) }

const (
	environment = "test"
	mainRole    = string(catalogm.ArtistReleaseRoleMain)
	featured    = string(catalogm.ArtistReleaseRoleFeatured)
)

type ApplySuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	target string

	report credits.Report
}

func TestApplySuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(ApplySuite))
}

func (s *ApplySuite) SetupTest() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	var err error
	s.target, err = mbtool.Target(s.db, environment)
	s.Require().NoError(err)
	s.report = credits.Report{DryRun: true, GeneratedAt: time.Now(), Database: s.target, Held: []credits.Credit{}}
	s.report.Download.ExportedAt = time.Now()
}

func (s *ApplySuite) TearDownTest() { s.testDB.Cleanup() }

func (s *ApplySuite) exec(sql string, args ...any) {
	s.Require().NoError(s.db.Exec(sql, args...).Error)
}

// artist makes an artist whose stored MusicBrainz id is in capitals.
func (s *ApplySuite) artist(name string) uint {
	a := catalogm.Artist{Name: name, Slug: testutil.Ptr(name)}
	s.Require().NoError(s.db.Create(&a).Error)
	s.exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", strings.ToUpper(artistMBID(a.ID)), a.ID)
	return a.ID
}

// album makes an album through the service that the API uses.
func (s *ApplySuite) album(title string, artists ...contracts.CreateReleaseArtistEntry) uint {
	r, err := catalog.NewReleaseService(s.db).CreateRelease(&contracts.CreateReleaseRequest{Title: title, ReleaseType: "lp",
		ReleaseDate: testutil.Ptr(time.Now().UTC().AddDate(0, 0, -3).Format(time.DateOnly)), Artists: artists})
	s.Require().NoError(err)
	s.exec("UPDATE releases SET musicbrainz_release_group_id = ? WHERE id = ?", albumMBID(r.ID), r.ID)
	return r.ID
}

func by(artist uint, role string) contracts.CreateReleaseArtistEntry {
	return contracts.CreateReleaseArtistEntry{ArtistID: artist, Role: role}
}

// propose adds the credit to the report as the database is now. place is the
// artist's place in MusicBrainz's credit.
func (s *ApplySuite) propose(album, artist uint, role string, place int) *credits.Credit {
	now, err := loadStored(s.db, subjects{releaseIDs: []uint{album}, artistIDs: []uint{artist}})
	s.Require().NoError(err)
	c := credits.Credit{Role: role, Word: "&"}
	c.Album = credits.Album{ReleaseID: album, Title: now.releases[album].Title, Type: now.releases[album].Type, ReleaseGroupID: now.releases[album].MBID}
	c.Artist = credits.Artist{ArtistID: artist, Name: now.artists[artist].Name, MBID: now.artists[artist].MBID}
	c.MusicBrainz = credits.MusicBrainz{ReleaseGroupID: c.Album.ReleaseGroupID, ArtistID: c.Artist.MBID, Position: place, SecondaryTypes: []string{}}
	for _, has := range now.credits[album] {
		c.CreditedNow = append(c.CreditedNow, credits.CreditedNow{ArtistID: has.ArtistID, Name: has.Name, MBID: has.MBID, Roles: []string{has.Role}})
	}
	s.report.Proposed = append(s.report.Proposed, c)
	return &s.report.Proposed[len(s.report.Proposed)-1]
}

func (s *ApplySuite) saveOptions() options {
	credits.Count(&s.report)
	s.report.Sample = credits.DrawSample(s.report.Proposed, credits.SampleSize)
	raw, err := json.Marshal(s.report)
	s.Require().NoError(err)
	path := filepath.Join(s.T().TempDir(), "report.json")
	s.Require().NoError(os.WriteFile(path, raw, 0o600))
	return options{creditsPath: path}
}

func (s *ApplySuite) run(opts options) (string, error) {
	var out bytes.Buffer
	err := run(context.Background(), s.db, environment, opts, &out)
	return out.String(), err
}

var digestLine = regexp.MustCompile(`Plan digest: (\S+)`)

func (s *ApplySuite) dryRun(opts options) (out, digest string) {
	out, err := s.run(opts)
	s.Require().NoError(err)
	m := digestLine.FindStringSubmatch(out)
	s.Require().Len(m, 2, out)
	return out, m[1]
}

func (s *ApplySuite) confirmed(opts options, digest string) options {
	opts.Confirm, opts.ExpectPlan, opts.RecordPath = true, digest, filepath.Join(s.T().TempDir(), "record.jsonl")
	return opts
}

// save does a dry run and the confirmed run, and returns the record.
func (s *ApplySuite) save(opts options) string {
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().NoError(err)
	return opts.RecordPath
}

// creditsOf lists an album's credits as "artist role place", in the order of
// their places.
func (s *ApplySuite) creditsOf(album uint) []string {
	var rows []string
	s.Require().NoError(s.db.Raw(`SELECT artist_id || ' ' || role || ' ' || "position" FROM artist_releases WHERE release_id = ? ORDER BY "position", artist_id`, album).Scan(&rows).Error)
	return rows
}

func row(artist uint, role string, place int) string {
	return fmt.Sprintf("%d %s %d", artist, role, place)
}

// rest is every artist and album in full, and all that would reach a person.
func (s *ApplySuite) rest() string {
	var all string
	s.Require().NoError(s.db.Raw(`
SELECT (SELECT string_agg(to_jsonb(a)::text, E'\n' ORDER BY a.id) FROM artists a)
    || (SELECT string_agg(to_jsonb(r)::text, E'\n' ORDER BY r.id) FROM releases r)
    || (SELECT count(*) FROM artist_release_alert_batch)
    || (SELECT count(*) FROM notification_log)
    || (SELECT count(*) FROM audit_logs)`).Scan(&all).Error)
	return all
}

func (s *ApplySuite) TestSavesAfterTheCreditsTheAlbumHas() {
	sun, moon, star, comet := s.artist("Sun"), s.artist("Moon"), s.artist("Star"), s.artist("Comet")
	split := s.album("Split", by(sun, mainRole), by(comet, "producer"))
	s.exec(`UPDATE artist_releases SET "position" = 7 WHERE release_id = ? AND artist_id = ?`, split, comet)
	single := s.album("Single", by(sun, mainRole))
	other := s.album("Other", by(moon, mainRole))
	// In the report the later artist of the credit comes first.
	s.propose(split, star, featured, 2)
	s.propose(split, moon, mainRole, 0)
	s.propose(single, moon, mainRole, 1)
	before := s.rest()
	s.exec("DELETE FROM page_refresh_queue")

	opts := s.saveOptions()
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "save3-skip0-"), digest)
	s.Contains(out, "To add: 3 credits, of 2 artists on 2 albums\n")
	s.Contains(out, fmt.Sprintf(`release %d "Split": artist %d "Moon", main, place 8`, split, moon))
	s.Contains(out, fmt.Sprintf("in place of their names: 1\n  %d \"Split\": 4 credits, now 2\n", split))
	s.Contains(out, "DRY RUN: nothing was written.")
	s.Len(s.creditsOf(split), 2, "a dry run writes nothing")

	opts = s.confirmed(opts, digest)
	out, err := s.run(opts)
	s.Require().NoError(err)
	s.Contains(out, "LIVE: committed.")
	s.Equal([]string{row(sun, mainRole, 0), row(comet, "producer", 7), row(moon, mainRole, 8), row(star, featured, 9)}, s.creditsOf(split))
	s.Equal([]string{row(sun, mainRole, 0), row(moon, mainRole, 1)}, s.creditsOf(single))
	s.Equal([]string{row(moon, mainRole, 0)}, s.creditsOf(other))
	s.Equal(before, s.rest())

	var refreshed []string
	s.Require().NoError(s.db.Raw("SELECT DISTINCT entity_type || ' ' || entity_id FROM page_refresh_queue").Scan(&refreshed).Error)
	for _, page := range []string{fmt.Sprintf("release %d", split), fmt.Sprintf("release %d", single), fmt.Sprintf("artist %d", moon), fmt.Sprintf("artist %d", star)} {
		s.Contains(refreshed, page)
	}

	raw, err := os.ReadFile(opts.RecordPath)
	s.Require().NoError(err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	s.Require().Len(lines, 2)
	s.JSONEq(`{"applied": true}`, lines[1])
	var r mbtool.Record[change]
	s.Require().NoError(json.Unmarshal([]byte(lines[0]), &r))
	s.Equal(mbtool.Record[change]{Kind: mbtool.KindSave, Target: s.target, Plan: digest, Changes: []change{
		{split, "Split", moon, "Moon", mainRole, 8, []creditKey{{sun, mainRole}, {comet, "producer"}}},
		{split, "Split", star, "Star", featured, 9, []creditKey{{sun, mainRole}, {comet, "producer"}}},
		{single, "Single", moon, "Moon", mainRole, 1, []creditKey{{sun, mainRole}}}}}, r)

	_, again := s.dryRun(options{creditsPath: opts.creditsPath})
	s.True(strings.HasPrefix(again, "save0-skip3-"), again)
	_, err = s.run(s.confirmed(options{creditsPath: opts.creditsPath}, again))
	s.ErrorContains(err, "the plan changes nothing")
	s.Len(s.creditsOf(split), 4)
}

func (s *ApplySuite) TestSkipsWhatIsNotAsInTheReport() {
	sun := s.artist("Sun")
	// Each case has an album by Sun that lacks an artist of its own.
	albums, wants := []uint{}, []string{}
	add := func(name, want string, change func(album, artist uint)) {
		album, artist := s.album(name, by(sun, mainRole)), s.artist("Artist "+name)
		s.propose(album, artist, mainRole, 1)
		change(album, artist)
		albums, wants = append(albums, album), append(wants, fmt.Sprintf(`artist %d "Artist %s": %s`, artist, name, want))
	}
	setAlbum := func(column string, value any) func(uint, uint) {
		return func(album, _ uint) { s.exec("UPDATE releases SET "+column+" = ? WHERE id = ?", value, album) }
	}
	setArtist := func(column string, value any) func(uint, uint) {
		return func(_, artist uint) { s.exec("UPDATE artists SET "+column+" = ? WHERE id = ?", value, artist) }
	}
	add("Gone", "the album no longer exists", func(album, _ uint) { s.exec("DELETE FROM releases WHERE id = ?", album) })
	add("No Artist", "the artist no longer exists", func(_, artist uint) { s.exec("DELETE FROM artists WHERE id = ?", artist) })
	add("Renamed", `the album is now named "New"`, setAlbum("title", "New"))
	add("Album Id", fmt.Sprintf("the album now has the MusicBrainz id %q", albumMBID(9999)), setAlbum("musicbrainz_release_group_id", albumMBID(9999)))
	add("No Album Id", `the album now has the MusicBrainz id ""`, setAlbum("musicbrainz_release_group_id", nil))
	add("Type", `the album is now of the type "compilation"`, setAlbum("release_type", "compilation"))
	add("Artist Name", `the artist is now named "New"`, setArtist("name", "New"))
	add("Artist Id", `the artist now has the MusicBrainz id ""`, setArtist("musicbrainz_artist_id", nil))
	add("In Another Role", "the album credits the artist by now", func(album, artist uint) {
		s.exec(`INSERT INTO artist_releases (artist_id, release_id, role, "position") VALUES (?, ?, 'remixer', 1)`, artist, album)
	})
	stranger := s.artist("Stranger")
	add("Another Credit", "the album's credits are not those of the report: ", func(album, _ uint) {
		s.exec(`INSERT INTO artist_releases (artist_id, release_id, role, "position") VALUES (?, ?, 'main', 1)`, stranger, album)
	})
	add("No Credits", "the album's credits are not those of the report: none", func(album, _ uint) {
		s.exec("DELETE FROM artist_releases WHERE release_id = ?", album)
	})
	add("Role Of Another", "the album's credits are not those of the report: ", func(album, _ uint) {
		s.exec("UPDATE artist_releases SET role = 'producer' WHERE release_id = ?", album)
	})
	add("In A Roundup", "a roundup of new releases has the album for this artist", func(album, artist uint) {
		s.exec("INSERT INTO artist_release_alert_batch (artist_id, release_id, alert_week) VALUES (?, ?, date_trunc('week', now()))", artist, album)
	})
	setCredited := func(value string) func(uint, uint) {
		return func(album, _ uint) {
			own := s.artist("Credited " + value)
			s.exec("UPDATE artist_releases SET artist_id = ? WHERE release_id = ?", own, album)
			c := &s.report.Proposed[len(s.report.Proposed)-1]
			c.CreditedNow = []credits.CreditedNow{{ArtistID: own, Name: "Credited " + value, MBID: artistMBID(own), Roles: []string{mainRole}}}
			if value == "" {
				s.exec("UPDATE artists SET musicbrainz_artist_id = NULL WHERE id = ?", own)
			} else {
				s.exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", artistMBID(own), s.artist(value))
			}
		}
	}
	add("Credited Renamed", "the album's credits are not those of the report: ", func(album, _ uint) {
		setCredited("Same")(album, 0)
		s.exec("UPDATE artists SET name = 'Another', musicbrainz_artist_id = NULL WHERE name = 'Same'")
		s.exec("UPDATE artists SET name = 'Newer' WHERE name = 'Credited Same'")
	})
	add("Old Id", "artist ", func(_, _ uint) {
		current := s.artist("Has Current Id")
		s.report.Proposed[len(s.report.Proposed)-1].MusicBrainz.ArtistID = artistMBID(current)
	})
	add("Credited Without Id", "the album's credits are not those of the report: ", setCredited(""))
	add("Credited Shared Id", "artist ", setCredited("Double"))
	add("Shared Id", "artist ", func(_, artist uint) {
		s.exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", artistMBID(artist)+" ", stranger)
	})

	out, digest := s.dryRun(s.saveOptions())
	s.True(strings.HasPrefix(digest, fmt.Sprintf("save0-skip%d-", len(albums))), out)
	for _, want := range wants {
		s.Contains(out, want)
	}
	s.Contains(out, fmt.Sprintf(`artist %d, "Stranger", has the MusicBrainz id too`, stranger))
	s.Regexp(`"Artist Old Id": artist \d+, "Has Current Id", has the MusicBrainz id too`, out)
	s.Regexp(`artist \d+, "Double", has the MusicBrainz id of artist \d+, whom the album credits`, out)
}

// alertsOf runs the weekly roundup as if its week were over, and counts what the
// reader has got of any kind.
func (s *ApplySuite) alertsOf(reader uint) int64 {
	notification.NewNotificationFilterService(s.db, nil, "test-secret", "http://localhost:3000", "http://localhost:8080").
		FlushArtistReleaseDigests(context.Background(), 50, 0, 0)
	var n int64
	s.Require().NoError(s.db.Table("notification_log").Where("user_id = ?", reader).Count(&n).Error)
	return n
}

func (s *ApplySuite) TestNobodyGetsAReleaseAlert() {
	sun, moon := s.artist("Sun"), s.artist("Moon")
	reader := authm.User{Email: testutil.Ptr("reader@example.com")}
	s.Require().NoError(s.db.Create(&reader).Error)
	s.exec(`INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at, settings) VALUES (?, 'artist', ?, 'follow', now(), '{}')`, reader.ID, moon)
	// An album of this week, by nobody the reader follows until the save.
	album := s.album("New", by(sun, mainRole))
	s.propose(album, moon, mainRole, 1)

	opts := s.saveOptions()
	out, _ := s.dryRun(opts)
	s.Contains(out, "1 of these albums were added")
	s.Contains(out, "(1 artists)")
	s.save(opts)
	s.Equal([]string{row(sun, mainRole, 0), row(moon, mainRole, 1)}, s.creditsOf(album))
	s.Zero(s.alertsOf(reader.ID))
	var batched int64
	s.Require().NoError(s.db.Table("artist_release_alert_batch").Count(&batched).Error)
	s.Zero(batched)

	// The same reader does get one for an album created with the credit, so the
	// zero above is not one of a roundup that never sends.
	s.album("Newer", by(sun, mainRole), by(moon, mainRole))
	s.EqualValues(1, s.alertsOf(reader.ID))
}

func (s *ApplySuite) TestUndoRemovesOnlyWhatIsAsItWasSaved() {
	sun, moon := s.artist("Sun"), s.artist("Moon")
	albums := map[string]uint{}
	names := []string{"Kept", "Moved", "Role", "Removed", "Gone", "Only"}
	for _, name := range names {
		albums[name] = s.album(name, by(sun, mainRole))
		s.propose(albums[name], moon, mainRole, 1)
	}
	byHand := s.album("By Hand", by(sun, mainRole), by(moon, mainRole))
	record := s.save(s.saveOptions())

	s.exec(`UPDATE artist_releases SET "position" = 5 WHERE release_id = ? AND artist_id = ?`, albums["Moved"], moon)
	s.exec(`UPDATE artist_releases SET role = 'featured' WHERE release_id = ? AND artist_id = ?`, albums["Role"], moon)
	s.exec(`DELETE FROM artist_releases WHERE release_id = ? AND artist_id = ?`, albums["Removed"], moon)
	s.exec(`DELETE FROM releases WHERE id = ?`, albums["Gone"])
	s.exec(`DELETE FROM artist_releases WHERE release_id = ? AND artist_id = ?`, albums["Only"], sun)
	// Neither a new name nor a credit that somebody added since keeps ours there.
	s.exec("UPDATE artists SET name = 'Moon Renamed' WHERE id = ?", moon)
	star := s.artist("Star")
	s.exec(`INSERT INTO artist_releases (artist_id, release_id, role, "position") VALUES (?, ?, 'main', 2)`, star, albums["Kept"])
	// A link added since the save gives the artist the album as a player.
	_, err := catalog.NewReleaseService(s.db).AddExternalLink(albums["Kept"], "bandcamp", "https://sun.bandcamp.com/album/kept")
	s.Require().NoError(err)
	s.exec("UPDATE release_external_links SET url = url || ' '")
	before := s.rest()

	out, digest := s.dryRun(options{undoPath: record})
	s.Contains(out, fmt.Sprintf("to be corrected by hand: 1\n  %d \"Moon Renamed\": release %d\n", moon, albums["Kept"]))
	s.True(strings.HasPrefix(digest, "undo1-skip5-"), digest)
	for _, want := range []string{"To remove: 1 credits", "the credit was moved since, to place 5", "the album does not have this credit now", "the album no longer exists", "a credit that the album had before the save is gone"} {
		s.Contains(out, want)
	}
	s.NotContains(out, "NOTE")
	s.Len(s.creditsOf(albums["Kept"]), 3, "a dry run writes nothing")

	opts := s.confirmed(options{undoPath: record}, digest)
	_, err = s.run(opts)
	s.Require().NoError(err)
	s.Equal([]string{row(sun, mainRole, 0), row(star, mainRole, 2)}, s.creditsOf(albums["Kept"]))
	s.Equal([]string{row(sun, mainRole, 0), row(moon, mainRole, 5)}, s.creditsOf(albums["Moved"]))
	s.Equal([]string{row(sun, mainRole, 0), row(moon, featured, 1)}, s.creditsOf(albums["Role"]))
	s.Equal([]string{row(moon, mainRole, 1)}, s.creditsOf(albums["Only"]))
	s.Equal([]string{row(sun, mainRole, 0), row(moon, mainRole, 1)}, s.creditsOf(byHand))
	s.Equal(before, s.rest())

	_, err = s.run(options{undoPath: opts.RecordPath})
	s.ErrorContains(err, `it records "undo", not a save`)
}

// The saved credit of Sun is the only one left of an album's own artist.
func (s *ApplySuite) TestUndoKeepsWhatStandsForAJoinedEntry() {
	joint, sun, moon, star := s.artist("Sun & Moon"), s.artist("Sun"), s.artist("Moon"), s.artist("Star")
	album := s.album("Split", by(joint, mainRole), by(star, mainRole))
	s.propose(album, sun, mainRole, 0)
	s.propose(album, moon, mainRole, 1)
	record := s.save(s.saveOptions())
	_, err := catalog.NewArtistService(s.db).MergeArtists(sun, joint)
	s.Require().NoError(err)
	s.Equal([]string{row(star, mainRole, 1), row(sun, mainRole, 2), row(moon, mainRole, 3)}, s.creditsOf(album))

	out, digest := s.dryRun(options{undoPath: record})
	s.True(strings.HasPrefix(digest, "undo0-skip2-"), out)
	s.Contains(out, "a credit that the album had before the save is gone")
}

func (s *ApplySuite) TestUndoTakesTheLaterSaveFirst() {
	sun, moon, star := s.artist("Sun"), s.artist("Moon"), s.artist("Star")
	album := s.album("Split", by(sun, mainRole))
	s.propose(album, moon, mainRole, 1)
	first := s.save(s.saveOptions())
	s.report.Proposed = nil
	s.propose(album, star, mainRole, 2)
	second := s.save(s.saveOptions())
	undo := func(record string) string {
		out, digest := s.dryRun(options{undoPath: record})
		if strings.HasPrefix(digest, "undo1-") {
			_, err := s.run(s.confirmed(options{undoPath: record}, digest))
			s.Require().NoError(err)
		}
		return out
	}

	s.exec("DELETE FROM artist_releases WHERE release_id = ? AND artist_id = ?", album, moon)
	s.Contains(undo(second), fmt.Sprintf(`is gone, artist %d as "main"`, moon))
	s.exec(`INSERT INTO artist_releases (artist_id, release_id, role, "position") VALUES (?, ?, 'main', 1)`, moon, album)
	undo(second)
	s.Equal([]string{row(sun, mainRole, 0), row(moon, mainRole, 1)}, s.creditsOf(album))
	undo(first)
	s.Equal([]string{row(sun, mainRole, 0)}, s.creditsOf(album))
}

func (s *ApplySuite) TestCountsWhatFollowsLater() {
	sun, moon := s.artist("Sun"), s.artist("Moon")
	reader := authm.User{Email: testutil.Ptr("reader@example.com")}
	s.Require().NoError(s.db.Create(&reader).Error)
	labels := [2]uint{}
	for i, name := range []string{"New To Moon", "Moon Has It"} {
		label := catalogm.Label{Name: name, Slug: testutil.Ptr(name)}
		s.Require().NoError(s.db.Create(&label).Error)
		labels[i] = label.ID
		s.exec("INSERT INTO notification_filters (user_id, name, label_ids) VALUES (?, ?, ARRAY[?]::bigint[])", reader.ID, name, label.ID)
	}
	s.exec("INSERT INTO notification_filters (user_id, name, label_ids) VALUES (?, 'Both', ARRAY[?, ?]::bigint[])", reader.ID, labels[0], labels[1])
	s.exec("INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)", moon, labels[1])
	album, two := s.album("One Artist", by(sun, mainRole)), s.album("Two Artists", by(sun, mainRole), by(s.artist("Star"), mainRole))
	for _, id := range labels {
		s.exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", album, id)
	}
	s.exec(`
INSERT INTO radio_stations (id, name, slug, broadcast_type) VALUES (9001, 'Station', 'station', 'internet');
INSERT INTO radio_shows (id, station_id, name, slug) VALUES (9001, 9001, 'Show', 'show');
INSERT INTO radio_episodes (id, show_id, air_date) VALUES (9001, 9001, '2026-01-01')`)
	for i, play := range []struct {
		release uint
		artist  any
		source  string
	}{{album, nil, "matcher"}, {album, nil, "admin"}, {album, sun, "matcher"}, {two, nil, "matcher"}} {
		s.exec("INSERT INTO radio_plays (episode_id, position, artist_name, artist_id, release_id, release_link_source) VALUES (9001, ?, 'Sun', ?, ?, ?)", i, play.artist, play.release, play.source)
	}
	s.propose(album, moon, mainRole, 1)
	s.propose(two, moon, mainRole, 1)

	out, _ := s.dryRun(s.saveOptions())
	s.Contains(out, "match later shows of more artists: 1 (1 artists)\n")
	s.Contains(out, "take off these albums: 1\n")
}

func (s *ApplySuite) TestConfirmRefusesAPlanThatChanged() {
	sun, moon, star := s.artist("Sun"), s.artist("Moon"), s.artist("Star")
	first, second := s.album("First", by(sun, mainRole)), s.album("Second", by(sun, mainRole))
	s.propose(first, moon, mainRole, 1)
	s.propose(second, star, mainRole, 1)
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	s.exec("UPDATE artists SET name = 'New' WHERE id = ?", star)

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "the plan is now save1-skip1-")
	s.NoFileExists(opts.RecordPath)
	s.Len(s.creditsOf(first), 1)
}

// The count check is what stands between a wrong write and a commit.
func (s *ApplySuite) TestAnIncompleteWriteRollsBackAndItsRecordUndoesNothing() {
	sun, moon, star := s.artist("Sun"), s.artist("Moon"), s.artist("Star")
	album := s.album("Split", by(sun, mainRole))
	s.propose(album, moon, mainRole, 1)
	s.propose(album, star, mainRole, 2)
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	s.exec(fmt.Sprintf(`
CREATE FUNCTION pass_over() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
CREATE TRIGGER pass_over BEFORE INSERT ON artist_releases FOR EACH ROW WHEN (NEW.artist_id = %d) EXECUTE FUNCTION pass_over()`, star))

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "not applied: writing the credits: 1 changed, the plan has 2")
	s.Equal([]string{row(sun, mainRole, 0)}, s.creditsOf(album))

	out, digest := s.dryRun(options{undoPath: opts.RecordPath})
	s.Contains(out, "NOTE: the record does not say that this save was committed.")
	s.True(strings.HasPrefix(digest, "undo0-skip2-"), digest)
}

// Another writer may be adding a credit to a planned album, or renaming it.
func (s *ApplySuite) TestConfirmGivesUpWhileAnotherWriterIsOpen() {
	sun, moon := s.artist("Sun"), s.artist("Moon")
	album, other := s.album("Split", by(sun, mainRole)), s.album("Other", by(sun, mainRole), by(moon, mainRole))
	s.propose(album, moon, mainRole, 1)
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)

	for write, locking := range map[string]string{
		"UPDATE releases SET title = title WHERE id = ?":   "locking the albums and credits",
		"DELETE FROM artist_releases WHERE release_id = ?": "locking the albums and credits",
		"UPDATE artists SET name = name WHERE id <> ?":     "locking the artists",
	} {
		writer := s.db.Begin()
		s.Require().NoError(writer.Error)
		s.Require().NoError(writer.Exec(write, other).Error)
		_, err := s.run(s.confirmed(opts, digest))
		s.NoError(writer.Rollback().Error)
		s.Require().ErrorContains(err, "not applied: "+locking+": ERROR: canceling statement due to lock timeout", write)
		s.Len(s.creditsOf(album), 1)
	}
}

func (s *ApplySuite) TestRefusesAFileFromAnotherDatabase() {
	sun, moon := s.artist("Sun"), s.artist("Moon")
	album := s.album("Split", by(sun, mainRole))
	s.propose(album, moon, mainRole, 1)
	record := s.save(s.saveOptions())
	raw, err := os.ReadFile(record)
	s.Require().NoError(err)
	quoted, err := json.Marshal(s.target)
	s.Require().NoError(err)
	other := filepath.Join(s.T().TempDir(), "other.jsonl")
	s.Require().NoError(os.WriteFile(other, bytes.Replace(raw, quoted, []byte(`"elsewhere"`), 1), 0o600))
	_, err = s.run(options{undoPath: other})
	s.ErrorContains(err, `the save was made on "elsewhere", not on this database`)

	s.report.Database = "elsewhere"
	_, err = s.run(s.saveOptions())
	s.ErrorContains(err, `the report was made from "elsewhere", not from this database`)
}
