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

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

// mbid gives a well-formed id with letters in it, so that letter case matters.
func mbid(n int) string { return fmt.Sprintf("abcdef00-0000-4000-8000-%012d", n) }

func ptr[T any](v T) *T { return &v }

const environment = "test"

type ApplySuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	target string
	dump   string

	report     fills.Report
	exclusions []exclusion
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

	artists := map[int]string{}
	for n := 1; n <= 20; n++ {
		artists[n] = mbid(n)
	}
	// The old id 108 was merged into 8.
	s.dump = mbdumptest.Write(s.T(), mbdumptest.Dump{
		Artists: artists, Merged: map[string]int{mbid(108): 8},
		Areas:   []mbdumptest.Area{{ID: 1, Name: "United States", Type: mbdumptest.Country}},
		Details: map[int]mbdumptest.Detail{11: {Area: 1}, 13: {Area: 1}},
		URLs: []mbdumptest.URL{
			{Artist: 10, URL: "https://www.instagram.com/contradicted/", Relation: "social network"},
			{Artist: 12, URL: "https://www.instagram.com/wronglink/", Relation: "social network"},
			{Artist: 19, URL: "https://corrected.bandcamp.com/", Relation: "bandcamp"},
		},
	})
	dump, err := mbdump.Open(s.dump)
	s.Require().NoError(err)
	s.report = fills.Report{DryRun: true, GeneratedAt: time.Now(), Database: s.target}
	s.report.Download.ExportedAt = dump.ExportedAt
	s.exclusions = []exclusion{}
}

func (s *ApplySuite) TearDownTest() { s.testDB.Cleanup() }

// artist stores an artist, last changed long ago.
func (s *ApplySuite) artist(name, id string, change func(*catalogm.Artist)) uint {
	a := catalogm.Artist{Name: name, Slug: ptr(name), CreatedAt: longAgo, UpdatedAt: longAgo}
	if id != "" {
		a.MusicBrainzArtistID = &id
	}
	if change != nil {
		change(&a)
	}
	s.Require().NoError(s.db.Create(&a).Error)
	return a.ID
}

var longAgo = time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)

func (s *ApplySuite) propose(e fills.Entry) { s.report.Artists = append(s.report.Artists, e) }

func (s *ApplySuite) saveOptions() options {
	s.report.Counts = fills.Count(s.report.Artists, s.report.LeftOut)
	s.report.Sample.Entries = nil
	for _, e := range s.report.Artists {
		if e.HasProposal() {
			s.report.Sample.Entries = append(s.report.Sample.Entries, fills.SampledEntry{Entry: e})
		}
	}
	return options{fillsPath: writeJSON(s.T(), s.report), excludePath: writeJSON(s.T(), s.exclusions), dumpDir: s.dump}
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

func (s *ApplySuite) get(artist uint) catalogm.Artist {
	var a catalogm.Artist
	s.Require().NoError(s.db.First(&a, artist).Error)
	return a
}

// all is every artist in full but for updated_at, by id.
func (s *ApplySuite) all() map[uint]string {
	var rows []struct {
		ID  uint
		Row string
	}
	s.Require().NoError(s.db.Raw(`SELECT id, (to_jsonb(a) - 'updated_at')::text AS row FROM artists a`).Scan(&rows).Error)
	all := map[uint]string{}
	for _, r := range rows {
		all[r.ID] = r.Row
	}
	return all
}

func (s *ApplySuite) TestSavesOnlyWhatIsReviewedAndStillTrue() {
	paris := fills.Place{Status: fills.Proposed, City: "Paris", Country: "France"}
	link := func(field, url string) fills.Link { return proposed(field, url) }
	insta := func(name string) fills.Link { return link("instagram", "https://instagram.com/"+name) }

	sun := s.artist("Sun", strings.ToUpper(mbid(1)), func(a *catalogm.Artist) { a.Social.Facebook = ptr("sun"); a.Social.Spotify = ptr(" ") })
	moon := s.artist("Moon", mbid(2), nil)
	filled := s.artist("Filled", mbid(3), func(a *catalogm.Artist) {
		a.Social.Website = ptr("https://hand.example")
		a.State = ptr("IL")
	})
	renamed := s.artist("New Name", mbid(4), nil)
	otherID := s.artist("Other Id", mbid(200), nil)
	twin, twinToo := s.artist("Twin", mbid(6), nil), s.artist("Twin Too", mbid(6), nil)
	oldTwin, oldHolder := s.artist("Old Twin", mbid(8), nil), s.artist("Old Holder", mbid(108), nil)
	taken := s.artist("Taken", mbid(9), nil)
	holder := s.artist("Holder", "", func(a *catalogm.Artist) { a.Social.Instagram = ptr("@TAKEN") })
	contradicted := s.artist("Contradicted", mbid(10), func(a *catalogm.Artist) { a.Social.Instagram = ptr("https://instagram.com/somebodyelse") })
	abroad := s.artist("Abroad", mbid(11), func(a *catalogm.Artist) { a.Country = ptr("Germany") })
	corrected := s.artist("Corrected", mbid(19), func(a *catalogm.Artist) { a.Social.Website = ptr("https://otherband.bandcamp.com") })
	removed := s.artist("Removed", mbid(20), nil)
	s.Require().NoError(s.db.Exec(`INSERT INTO revisions (entity_type, entity_id, field_changes) VALUES
		('artist', @id, '[{"field": "website", "old_value": "https://removed.example", "new_value": ""}, {"field": "state", "old_value": "IL", "new_value": null}]'),
		('artist', @id, '[{"field": "twitter", "old_value": "", "new_value": "https://twitter.com/removed"}]'),
		('venue', @id, '[{"field": "twitter", "old_value": "https://twitter.com/removed", "new_value": ""}]')`, map[string]any{"id": removed}).Error)
	excludedLink, excludedAll := s.artist("Excluded Link", mbid(12), func(a *catalogm.Artist) { a.Social.Instagram = ptr("https://instagram.com/rightone") }), s.artist("Excluded All", mbid(13), nil)
	born, apart, both := s.artist("Born", mbid(14), nil), s.artist("Apart", mbid(15), nil), s.artist("Both", mbid(16), nil)
	reportContradicted := s.artist("Report Contradicted", mbid(17), nil)

	s.propose(entryOf(sun, "Sun", mbid(1), chicago, insta("sun"), link("spotify", "https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA"),
		fills.Link{Field: "twitter", Status: fills.Several, Found: []string{"https://twitter.com/a", "https://twitter.com/b"}}))
	s.propose(entryOf(moon, "Moon", mbid(2), paris, link("website", "http://moon.example")))
	s.propose(entryOf(filled, "Filled", mbid(3), chicago, link("website", "https://filled.example"), link("bandcamp", "https://filled.bandcamp.com")))
	s.propose(entryOf(renamed, "Old Name", mbid(4), fills.Place{}, insta("renamed")))
	s.propose(entryOf(otherID, "Other Id", mbid(5), fills.Place{}, insta("otherid")))
	s.propose(entryOf(twin, "Twin", mbid(6), fills.Place{}, insta("twin")))
	s.propose(entryOf(oldTwin, "Old Twin", mbid(8), fills.Place{}, insta("oldtwin")))
	s.propose(entryOf(taken, "Taken", mbid(9), fills.Place{}, insta("taken"), link("youtube", "https://www.youtube.com/@taken")))
	s.propose(entryOf(contradicted, "Contradicted", mbid(10), fills.Place{}, insta("contradicted"), link("soundcloud", "https://soundcloud.com/contradicted")))
	s.propose(entryOf(abroad, "Abroad", mbid(11), chicago, insta("abroad")))
	// The report found our Bandcamp link at MusicBrainz too. Since then it was
	// corrected, in another column at that.
	correctedEntry := entryOf(corrected, "Corrected", mbid(19), fills.Place{}, insta("corrected"), link("website", "https://corrected.example"))
	correctedEntry.Agrees = []string{"bandcamp"}
	s.propose(correctedEntry)
	s.propose(entryOf(removed, "Removed", mbid(20), chicago, link("website", "https://removed.example"), link("twitter", "https://twitter.com/removed")))
	s.propose(entryOf(excludedLink, "Excluded Link", mbid(12), fills.Place{}, insta("wronglink"), link("twitter", "https://twitter.com/rightlink")))
	s.propose(entryOf(excludedAll, "Excluded All", mbid(13), chicago, insta("wrongband"), link("twitter", "https://twitter.com/wrongband")))
	marked := func(born, apart bool) fills.Place {
		p := chicago
		p.Birthplace, p.BeganElsewhere = born, apart
		return p
	}
	s.propose(entryOf(born, "Born", mbid(14), marked(true, false), insta("born")))
	s.propose(entryOf(apart, "Apart", mbid(15), marked(false, true)))
	s.propose(entryOf(both, "Both", mbid(16), marked(true, true)))
	e := entryOf(reportContradicted, "Report Contradicted", mbid(17), fills.Place{Status: fills.Contradicted}, fills.Link{Field: "instagram", Status: fills.Contradicted})
	e.Contradictions = append(e.Contradictions, fills.Contradiction{Kind: "bandcamp", Text: "another"})
	s.propose(e)
	s.propose(entryOf(999999, "Gone", mbid(18), fills.Place{}, insta("gone")))
	s.exclusions = []exclusion{{ArtistID: excludedLink, Name: "Excluded Link", Field: "instagram", Reason: "dead"},
		{ArtistID: excludedAll, Name: "Excluded All", Field: "*", Reason: "two bands"},
		{ArtistID: reportContradicted, Name: "Report Contradicted", Field: "*", Reason: "another act"},
		// A homepage judged dead says nothing about an account stored as the website.
		{ArtistID: corrected, Name: "Corrected", Field: "website", Reason: "dead"},
		{ArtistID: born, Name: "Born", Field: "place", Reason: "wrong"}}

	before := s.all()
	opts := s.saveOptions()
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "save10-skip15-"), digest)
	for _, want := range []string{
		"To save from it: 20 links and 5 places, of 15 artists\n",
		"Left out by --exclude (5 entries, digest ", "): 5 values of 3 artists\n       3  \"two bands\"\n       2  \"dead\"\n",
		"or an artist without a proposal: 2\n  artist " + fmt.Sprint(reportContradicted), fmt.Sprintf(`  artist %d "Born", place`, born),
		"cleared with its button comes back unless --exclude names it",
		"Places left out by rule: 3 (birthplace only: 2, began elsewhere: 2, of these both: 1)\n",
		"To save: 10 values of 7 artists\n", "Skipped now: 15 values\n",
		skipGone + ": 1\n", skipRenamed + ": 1\n", `"Old Name", instagram ("New Name")`,
		skipID + ": 1\n", skipSharedID + ": 2\n", fmt.Sprintf(`"Twin", instagram (artist %d, "Twin Too")`, twinToo),
		fmt.Sprintf(`"Old Twin", instagram (artist %d, "Old Holder")`, oldHolder),
		skipContradicted + ": 5\n", `"Contradicted", soundcloud (we have https://instagram.com/somebodyelse, MusicBrainz has https://www.instagram.com/contradicted/)`,
		`"Corrected", instagram (we have https://otherband.bandcamp.com, MusicBrainz has https://corrected.bandcamp.com/)`,
		skipRemoved + ": 2\n", `"Removed", website`, `"Removed", place`,
		`"Abroad", instagram (our place is Germany, MusicBrainz has United States)`,
		skipFilled + ": 2\n", `"Filled", website ("https://hand.example")`, `"Filled", place ("IL")`,
		skipInUse + ": 1\n", fmt.Sprintf(`"Taken", instagram ("https://instagram.com/taken": artist %d, "Holder")`, holder),
		"in the sitemap, sent to IndexNow where INDEXNOW_KEY is set: 7\n",
		"artists that get a place: 2, of them in a US metro, so on its scene page: 1\n", "in the last 7 days: 0.",
		"DRY RUN: nothing was written.",
	} {
		s.Contains(out, want)
	}
	s.Equal(before, s.all(), "a dry run writes nothing")
	listing := opts
	listing.list = true
	out, listed := s.dryRun(listing)
	s.Equal(digest, listed)
	s.Contains(out, fmt.Sprintf(`artist %d "Excluded All", place`, excludedAll))
	s.Contains(out, fmt.Sprintf(`artist %d "Sun", instagram: "" -> "https://instagram.com/sun"`, sun))

	otherList := s.confirmed(opts, digest)
	otherList.excludePath = writeJSON(s.T(), append([]exclusion{{ArtistID: reportContradicted, Name: "Report Contradicted", Field: "place", Reason: "x"}}, s.exclusions...))
	_, err := s.run(otherList)
	s.Require().ErrorContains(err, "the plan is now save10-skip15-", "the same changes, by another list")

	opts = s.confirmed(opts, digest)
	out, err = s.run(opts)
	s.Require().NoError(err)
	s.Contains(out, "LIVE: committed.")

	a := s.get(sun)
	s.Equal([]string{"https://instagram.com/sun", "https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA", "sun"},
		[]string{*a.Social.Instagram, *a.Social.Spotify, *a.Social.Facebook})
	s.Nil(a.Social.Twitter)
	s.Equal([]string{"Chicago", "IL", "United States", "16980"}, []string{*a.City, *a.State, *a.Country, *a.Metro})
	s.WithinDuration(time.Now(), a.UpdatedAt, time.Minute)
	s.Equal(longAgo, a.CreatedAt.UTC())
	a = s.get(moon)
	s.Equal([]string{"http://moon.example", "Paris", "France"}, []string{*a.Social.Website, *a.City, *a.Country})
	s.Nil(a.State, "an unknown part is NULL, as the API stores it")
	s.Nil(a.Metro)
	a = s.get(filled)
	s.Equal([]string{"https://hand.example", "https://filled.bandcamp.com", "IL"}, []string{*a.Social.Website, *a.Social.Bandcamp, *a.State})
	s.Nil(a.City)
	s.Nil(a.BandcampEmbedURL)
	s.Equal("https://www.youtube.com/@taken", *s.get(taken).Social.YouTube)
	s.Equal("https://twitter.com/rightlink", *s.get(excludedLink).Social.Twitter)
	s.Equal("https://instagram.com/rightone", *s.get(excludedLink).Social.Instagram)
	s.Equal("https://twitter.com/removed", *s.get(removed).Social.Twitter)
	s.Equal("https://instagram.com/born", *s.get(born).Social.Instagram)
	s.Nil(s.get(born).City)
	after := s.all()
	for _, id := range []uint{renamed, otherID, twin, twinToo, oldTwin, oldHolder, holder, contradicted, abroad, corrected, excludedAll, apart, both, reportContradicted} {
		s.Equal(before[id], after[id])
		s.Equal(longAgo, s.get(id).UpdatedAt.UTC(), "an artist that gets nothing is not touched")
	}

	for _, table := range []string{"audit_logs", "entity_edit_audit_logs", "notification_log", "page_refresh_queue"} {
		var n int64
		s.Require().NoError(s.db.Table(table).Count(&n).Error)
		s.Zero(n, table)
	}

	var revisions int64
	s.Require().NoError(s.db.Table("revisions").Count(&revisions).Error)
	s.EqualValues(3, revisions, "those from before")

	raw, err := os.ReadFile(opts.RecordPath)
	s.Require().NoError(err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	s.Require().Len(lines, 2)
	s.JSONEq(`{"applied": true}`, lines[1])
	var r mbtool.Record[change]
	s.Require().NoError(json.Unmarshal([]byte(lines[0]), &r))
	s.Len(r.Changes, 10, "one for each field")
	s.Contains(r.Changes, change{ArtistID: sun, Name: "Sun", Field: "spotify", Before: values{"spotify": ptr(" ")}, After: values{"spotify": ptr("https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA")}})

	again := options{fillsPath: opts.fillsPath, excludePath: opts.excludePath, dumpDir: opts.dumpDir}
	out, digest = s.dryRun(again)
	s.True(strings.HasPrefix(digest, "save0-skip25-"), digest)
	s.Contains(out, skipSaved+": 10\n")
	_, err = s.run(s.confirmed(again, digest))
	s.ErrorContains(err, "the plan changes nothing")
	s.Equal(after, s.all())

	_, digest = s.dryRun(options{undoPath: opts.RecordPath})
	_, err = s.run(s.confirmed(options{undoPath: opts.RecordPath}, digest))
	s.Require().NoError(err)
	s.Equal(before, s.all(), "every value is as it was stored")
}

func (s *ApplySuite) TestUndoLeavesWhatChangedSince() {
	ids := map[string]uint{}
	for i, name := range []string{"Kept", "Changed", "Cleared", "Merged Away", "Moved", "New Metro"} {
		ids[name] = s.artist(name, mbid(i+1), nil)
		s.propose(entryOf(ids[name], name, mbid(i+1), chicago, proposed("instagram", "https://instagram.com/"+strings.ReplaceAll(strings.ToLower(name), " ", ""))))
	}
	recordPath := s.save(s.saveOptions())

	exec := func(query string, args ...any) { s.Require().NoError(s.db.Exec(query, args...).Error) }
	exec("UPDATE artists SET instagram = 'https://instagram.com/new' WHERE id = ?", ids["Changed"])
	exec("UPDATE artists SET instagram = NULL WHERE id = ?", ids["Cleared"])
	exec("UPDATE artists SET city = 'Peoria', metro = '37900' WHERE id = ?", ids["Moved"])
	exec("UPDATE artists SET metro = '99999' WHERE id = ?", ids["New Metro"])
	exec("DELETE FROM artists WHERE id = ?", ids["Merged Away"])
	survivor := s.artist("Survivor", "", func(a *catalogm.Artist) { a.Social.Instagram = ptr("https://instagram.com/mergedaway") })

	opts := options{undoPath: recordPath}
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "undo7-skip5-"), digest)
	s.Contains(out, "To take back: 7 values of 5 artists\n")
	s.Contains(out, `"Changed", instagram ("https://instagram.com/new")`)
	s.Contains(out, skipEmpty+": 1\n")
	s.Contains(out, `"Moved", place ("Peoria, IL, United States")`)
	s.Contains(out, fmt.Sprintf(`"Merged Away", instagram (artist %d, "Survivor" has "https://instagram.com/mergedaway" now and keeps it)`, survivor))
	s.NotContains(out, "NOTE")
	s.NotContains(out, "--exclude", "an undo brings no link back")

	_, err := s.run(s.confirmed(opts, digest))
	s.Require().NoError(err)
	for _, name := range []string{"Kept", "Changed", "Cleared", "New Metro"} {
		a := s.get(ids[name])
		s.Equal([]*string{nil, nil, nil, nil}, []*string{a.City, a.State, a.Country, a.Metro}, name)
	}
	s.Nil(s.get(ids["Kept"]).Social.Instagram)
	s.Equal("https://instagram.com/new", *s.get(ids["Changed"]).Social.Instagram)
	moved := s.get(ids["Moved"])
	s.Equal([]string{"Peoria", "IL", "United States", "37900"}, []string{*moved.City, *moved.State, *moved.Country, *moved.Metro}, "a place is taken back whole or not at all")
	s.Nil(moved.Social.Instagram)
	s.NotNil(s.get(survivor).Social.Instagram)
}

func (s *ApplySuite) TestConfirmRefusesAPlanThatChanged() {
	sun, moon := s.artist("Sun", mbid(1), nil), s.artist("Moon", mbid(2), nil)
	s.propose(entryOf(sun, "Sun", mbid(1), fills.Place{}, proposed("instagram", "https://instagram.com/sun")))
	s.propose(entryOf(moon, "Moon", mbid(2), fills.Place{}, proposed("instagram", "https://instagram.com/moon")))
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	s.artist("Newcomer", "", func(a *catalogm.Artist) { a.Social.Instagram = ptr("moon") })

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "the plan is now save1-skip1-")
	s.NoFileExists(opts.RecordPath)
	s.Nil(s.get(sun).Social.Instagram)
}

// The write succeeds for one artist of two, so only the rollback takes it back.
func (s *ApplySuite) TestAnIncompleteWriteRollsBack() {
	sun, moon := s.artist("Sun", mbid(1), nil), s.artist("Moon", mbid(2), nil)
	s.propose(entryOf(sun, "Sun", mbid(1), chicago))
	s.propose(entryOf(moon, "Moon", mbid(2), chicago))
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	s.Require().NoError(s.db.Exec(fmt.Sprintf(`
CREATE FUNCTION pass_over() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
CREATE TRIGGER pass_over BEFORE UPDATE ON artists FOR EACH ROW WHEN (OLD.id = %d) EXECUTE FUNCTION pass_over()`, moon)).Error)

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "not applied: writing the values: 1 artists changed, the plan has 2")
	s.Nil(s.get(sun).City)
	out, _ := s.dryRun(options{undoPath: opts.RecordPath})
	s.Contains(out, "NOTE: the record does not say that this save was committed.")
	s.Contains(out, "To take back: 0 values of 0 artists\n")
}

// Every column is compared, so a value stored since the plan is never lost.
func (s *ApplySuite) TestWriteFailsWhenAnyColumnIsNotAsPlanned() {
	for _, field := range allFields {
		var changes []change
		c := change{ArtistID: s.artist("Artist "+field, "", nil), Field: field, Before: values{}, After: values{}}
		for _, column := range columnsOf(field) {
			c.Before[column], c.After[column] = nil, ptr("new")
		}
		changes = append(changes, c)
		for _, column := range columnsOf(field) {
			s.Require().NoError(s.db.Exec("UPDATE artists SET "+column+" = 'old' WHERE id = ?", c.ArtistID).Error)
			err := s.db.Transaction(func(tx *gorm.DB) error { return plan{Kind: mbtool.KindSave, Changes: changes}.Write(tx) })
			s.Require().ErrorContains(err, "0 artists changed, the plan has 1", column)
			s.Require().NoError(s.db.Exec("UPDATE artists SET "+column+" = NULL WHERE id = ?", c.ArtistID).Error)
		}
		s.Require().NoError(plan{Kind: mbtool.KindSave, Changes: changes}.Write(s.db))
	}
}

// A visitor's page load must not wait for the save.
func (s *ApplySuite) TestReadsGoOnWhileTheTableIsClosedToWriters() {
	sun := s.artist("Sun", mbid(1), nil)
	writer := s.db.Begin()
	s.Require().NoError(writer.Error)
	defer writer.Rollback()
	s.Require().NoError(mbtool.SetWriteTimeouts(writer))
	s.Require().NoError(mbtool.LockArtists(writer))
	s.Require().NoError(plan{Kind: mbtool.KindSave, Changes: []change{{ArtistID: sun, Field: "instagram", Before: values{"instagram": nil},
		After: values{"instagram": ptr("https://instagram.com/sun")}}}}.Write(writer))

	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		s.Require().NoError(tx.Exec(`SET LOCAL lock_timeout = '200ms'; SET LOCAL statement_timeout = '2s'`).Error)
		var a catalogm.Artist
		s.Require().NoError(tx.First(&a, sun).Error, "a read")
		s.Nil(a.Social.Instagram)
		show := catalogm.Show{EventDate: time.Now().UTC(), Status: catalogm.ShowStatusApproved}
		s.Require().NoError(tx.Create(&show).Error)
		return tx.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: sun}).Error
	}), "nor does a row elsewhere that points to the artist")
}

func (s *ApplySuite) TestRefusesASourceItCannotTrust() {
	sun := s.artist("Sun", mbid(1), func(a *catalogm.Artist) { a.CreatedAt = time.Now() })
	s.propose(entryOf(sun, "Sun", mbid(1), chicago))
	out, _ := s.dryRun(s.saveOptions())
	s.Contains(out, "in the last 7 days: 1.")
	recordPath := s.save(s.saveOptions())

	var printed bytes.Buffer
	s.ErrorContains(run(context.Background(), s.db, "production", s.saveOptions(), &printed), "not from this database")
	s.ErrorContains(run(context.Background(), s.db, "production", options{undoPath: recordPath}, &printed), "not on this database")

	opts := s.saveOptions()
	s.report.Sample.Entries[0].Verdict = "wrong"
	opts.fillsPath = writeJSON(s.T(), s.report)
	_, err := s.run(opts)
	s.ErrorContains(err, "its sample has a verdict filled in")

	s.report.Download.ExportedAt = s.report.Download.ExportedAt.Add(time.Hour)
	_, err = s.run(s.saveOptions())
	s.ErrorContains(err, "the report was made from the download exported")
}
