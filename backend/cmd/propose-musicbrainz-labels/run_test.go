package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
	"psychic-homily-backend/internal/testutil"
)

const (
	sunID  = "60000000-0000-4000-8000-000000000001"
	moonID = "60000000-0000-4000-8000-000000000002"

	sacredID    = "90000000-0000-4000-8000-000000000001"
	twinUKID    = "90000000-0000-4000-8000-000000000002"
	twinUSID    = "90000000-0000-4000-8000-000000000003"
	twinUSOldID = "90000000-0000-4000-8000-0000000000a3"
)

// albumID is the MusicBrainz id of the release group in a row of the fixture.
func albumID(row int) string { return fmt.Sprintf("70000000-0000-4000-8000-%012d", row) }

type RunSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	// readOnly is a second handle on the database, opened as the command does.
	readOnly *gorm.DB
}

func TestRunSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(RunSuite))
}

func (s *RunSuite) SetupTest() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	saved := db.DB
	s.Require().NoError(db.ConnectReadOnly(&config.Config{Database: config.DatabaseConfig{URL: s.db.Dialector.(*postgres.Dialector).DSN, MaxOpenConns: 2}}))
	s.readOnly, db.DB = db.DB, saved
}

func (s *RunSuite) TearDownTest() {
	sqlDB, err := s.readOnly.DB()
	s.Require().NoError(err)
	s.Require().NoError(sqlDB.Close())
	s.testDB.Cleanup()
}

func (s *RunSuite) artist(name, mbid string) uint {
	a := catalogm.Artist{Name: name, Slug: testutil.Ptr(name + "-slug")}
	if mbid != "" {
		a.MusicBrainzArtistID = &mbid
	}
	s.Require().NoError(s.db.Create(&a).Error)
	return a.ID
}

// release saves a release of the year, which is none for 0, with the labels, whose
// source is an editor.
func (s *RunSuite) release(title, releaseGroup string, year int, artist uint, labels ...uint) uint {
	r := catalogm.Release{Title: title, Slug: testutil.Ptr(title + "-slug")}
	if releaseGroup != "" {
		r.MusicBrainzReleaseGroupID = &releaseGroup
	}
	if year != 0 {
		r.ReleaseYear = &year
	}
	s.Require().NoError(s.db.Create(&r).Error)
	s.Require().NoError(s.db.Create(&catalogm.ArtistRelease{ArtistID: artist, ReleaseID: r.ID, Role: catalogm.ArtistReleaseRoleMain}).Error)
	for _, id := range labels {
		s.Require().NoError(s.db.Create(&catalogm.ReleaseLabel{ReleaseID: r.ID, LabelID: id}).Error)
		s.Require().NoError(s.db.Create(&catalogm.ReleaseLabelAssertion{ReleaseID: r.ID, LabelID: id, Source: catalogm.ConnectionFactSourceEditor}).Error)
	}
	return r.ID
}

func (s *RunSuite) label(name string) uint {
	l := catalogm.Label{Name: name, Slug: testutil.Ptr(name + "-slug"), City: testutil.Ptr("Brooklyn")}
	s.Require().NoError(s.db.Create(&l).Error)
	return l.ID
}

func (s *RunSuite) onRoster(label, artist uint, source string) {
	s.Require().NoError(s.db.Create(&catalogm.ArtistLabel{LabelID: label, ArtistID: artist, Source: source}).Error)
}

func (s *RunSuite) file(content string) string {
	path := filepath.Join(s.T().TempDir(), "file.json")
	s.Require().NoError(os.WriteFile(path, []byte(content), 0o600))
	return path
}

// state sums up every table that says what is on a label.
func (s *RunSuite) state() string {
	var sum string
	s.Require().NoError(s.db.Raw(`SELECT md5(string_agg(t, '|' ORDER BY t)) FROM (SELECT al::text AS t FROM artist_labels al UNION ALL SELECT rl::text FROM release_labels rl
		UNION ALL SELECT said::text FROM release_label_assertions said UNION ALL SELECT r::text FROM releases r UNION ALL SELECT l::text FROM labels l) all_rows`).Scan(&sum).Error)
	return sum
}

func (s *RunSuite) run(opts options) (albumlabels.Report, string) {
	opts.outPath, opts.newFromYear = filepath.Join(s.T().TempDir(), "report.json"), 2026
	before := s.state()
	var printed bytes.Buffer
	s.Require().NoError(run(context.Background(), s.readOnly, "test", opts, &printed))
	s.Equal(before, s.state(), "nothing changed, the rosters included")
	raw, err := os.ReadFile(opts.outPath)
	s.Require().NoError(err)
	var r albumlabels.Report
	s.Require().NoError(json.Unmarshal(raw, &r))
	return r, printed.String()
}

func titles(list []albumlabels.Missing) []string {
	out := []string{}
	for _, m := range list {
		out = append(out, m.Title+" on "+m.Label.Name)
	}
	return out
}

func (s *RunSuite) TestRun() {
	const sacredRow, ukRow, usRow, otherRow = 21, 22, 23, 24
	albums, credits := map[int]string{}, map[int]mbdumptest.AlbumCredit{}
	var releases []mbdumptest.Release
	album := func(row int, title string, artist int) {
		albums[row] = albumID(row)
		credits[row] = mbdumptest.AlbumCredit{Title: title, PrimaryType: mbdumptest.Album, Names: []mbdumptest.CreditName{{Artist: artist, As: "x"}}}
	}
	pressing := func(albumRow, artist, status int, date string, labels ...int) {
		id := 100 + len(releases)
		r := mbdumptest.Release{ID: id, MBID: fmt.Sprintf("80000000-0000-4000-8000-%012d", id), Album: albumRow, Status: status, Credits: []int{artist}, Dates: []string{date}}
		for _, l := range labels {
			r.Labels = append(r.Labels, mbdumptest.ReleaseLabel{Label: l, CatalogNumber: fmt.Sprintf("CAT %d", l)})
		}
		releases = append(releases, r)
	}
	album(1, "New", 1)
	pressing(1, 1, mbdumptest.Official, "2026-03-13", sacredRow, usRow)
	album(2, "Reissue", 1)
	pressing(2, 1, mbdumptest.Official, "1990", otherRow)
	pressing(2, 1, mbdumptest.Official, "2012-05-01", sacredRow)
	album(3, "Has", 1)
	pressing(3, 1, mbdumptest.Official, "2001", sacredRow, ukRow)
	album(4, "Wrong", 1)
	pressing(4, 1, mbdumptest.Official, "2002", otherRow)
	album(5, "Bootleg", 1)
	pressing(5, 1, mbdumptest.Bootleg, "2003", sacredRow)
	album(6, "Promo", 1)
	pressing(6, 1, mbdumptest.Promotion, "2004", sacredRow)
	album(7, "Moon's", 2)
	pressing(7, 2, mbdumptest.Official, "2005", sacredRow)
	album(8, "Star's", 3)
	pressing(8, 3, mbdumptest.Official, "2006", sacredRow)
	album(9, "Of another", 3)
	pressing(9, 3, mbdumptest.Official, "2007", sacredRow)
	album(10, "Blocked", 1)
	pressing(10, 1, mbdumptest.Official, "2008", sacredRow)
	album(11, "Excluded", 1)
	pressing(11, 1, mbdumptest.Official, "2009", sacredRow)
	album(12, "Undated here", 1)
	pressing(12, 1, mbdumptest.Official, "2010-02-03", otherRow)
	pressing(12, 1, mbdumptest.Official, "2010-02-03", sacredRow)
	album(13, "Not ours", 1)
	pressing(13, 1, mbdumptest.Official, "2011", sacredRow)
	album(14, "Unclear", 1)
	pressing(14, 1, mbdumptest.Official, "2013-05-01", sacredRow)
	pressing(14, 1, mbdumptest.Official, "2013", otherRow)
	album(15, "Held with it", 3)
	pressing(15, 3, mbdumptest.Official, "2014", sacredRow)
	album(16, "By MusicBrainz", 1)
	pressing(16, 1, mbdumptest.Official, "2015", sacredRow)
	album(17, "By nobody", 1)
	pressing(17, 1, mbdumptest.Official, "2016", sacredRow)
	dump := mbdumptest.Write(s.T(), mbdumptest.Dump{
		Artists: map[int]string{1: sunID, 2: moonID, 3: "60000000-0000-4000-8000-000000000003"},
		Names:   map[int]string{1: "Sun", 2: "Moon", 3: "Star"},
		Areas:   []mbdumptest.Area{{ID: 5, Name: "Brooklyn", Type: mbdumptest.City}},
		Albums:  albums, AlbumCredits: credits, Releases: releases, MergedAlbums: map[string]int{albumID(99): 2},
		Labels: []mbdumptest.Label{{ID: sacredRow, MBID: sacredID, Name: "Sacred", Area: 5, BeginYear: 2007}, {ID: ukRow, MBID: twinUKID, Name: "Twin", Comment: "UK"},
			{ID: usRow, MBID: twinUSID, Name: "Twin", Comment: "US"}, {ID: otherRow, MBID: "90000000-0000-4000-8000-000000000004", Name: "Other"}},
		MergedLabels: map[string]int{twinUSOldID: usRow},
	})

	sacred, twin := s.label("Sacred Records"), s.label("Twin")
	lonely := s.label("Lonely")
	sun, moon, star := s.artist("Sun", sunID), s.artist("Moon", moonID), s.artist("Star", "")
	s.onRoster(sacred, sun, catalogm.ConnectionFactSourceEditor)
	s.onRoster(twin, sun, catalogm.ConnectionFactSourceMusicBrainz)
	s.onRoster(twin, moon, catalogm.ConnectionFactSourceReleases)
	s.release("New", albumID(1), 2026, sun)
	s.release("Reissue", albumID(99), 1990, sun)
	s.release("Has", albumID(3), 2001, sun, sacred)
	wrong := s.release("Wrong", albumID(4), 2002, sun, sacred)
	s.release("Bootleg", albumID(5), 2003, sun)
	s.release("Promo", albumID(6), 0, sun)
	s.release("Moon's", albumID(7), 2005, moon)
	s.release("Star's", albumID(8), 2006, star)
	s.release("Of another", albumID(9), 2007, sun)
	s.release("Blocked", albumID(10), 2008, sun)
	excluded := s.release("Excluded", albumID(11), 2009, sun)
	s.release("Undated here", albumID(12), 0, sun)
	s.release("Unclear", albumID(14), 2013, sun)
	s.release("No id", "", 2012, sun, sacred, lonely)
	s.release("Held with it", albumID(15), 2014, star, sacred)
	byMusicBrainz, byNobody := s.release("By MusicBrainz", albumID(16), 2015, sun), s.release("By nobody", albumID(17), 2016, sun)
	for _, id := range []uint{byMusicBrainz, byNobody} {
		s.Require().NoError(s.db.Create(&catalogm.ReleaseLabel{ReleaseID: id, LabelID: sacred}).Error)
	}
	s.Require().NoError(s.db.Create(&catalogm.ReleaseLabelAssertion{ReleaseID: byMusicBrainz, LabelID: sacred, Source: catalogm.ConnectionFactSourceMusicBrainz}).Error)
	opts := options{dumpDir: dump, excludePaths: []string{s.file(fmt.Sprintf(`[{"artist_id": %d, "field": "*", "reason": "wrong", "name": "Moon"}]`, moon))},
		excludeReleasePaths: []string{s.file(fmt.Sprintf(`[{"release_id": %d, "reason": "another act's"}]`, excluded))},
		excludeAlbumPaths:   []string{s.file(fmt.Sprintf(`[{"artist_id": %d, "release_group_mbid": %q}]`, sun, albumID(10)))}}

	r, printed := s.run(opts)
	s.True(r.DryRun)
	s.Require().Len(r.Labels, 3)
	s.Equal(albumlabels.OnlyCandidate, r.Labels[0].Decision)
	s.Equal([]albumlabels.Candidate{{MBID: sacredID, Name: "Sacred", Area: "Brooklyn", BeginYear: 2007, RecordLabel: true, AlbumsAgree: 2, Roster: 1, AlbumsHere: 8, AlbumsOnlyHere: 8, Albums: 15}}, r.Labels[0].Candidates,
		"held albums and what MusicBrainz said are no evidence")
	s.Equal([]int{1, 3}, []int{r.Labels[0].Roster, r.Labels[0].Stored})
	s.Equal([]any{albumlabels.Undecided, 0}, []any{r.Labels[1].Decision, r.Labels[1].Roster}, "a roster that can be from MusicBrainz is no evidence")
	s.Equal(albumlabels.NoCandidate, r.Labels[2].Decision)
	s.Equal([]albumlabels.Mapping{{LabelID: sacred, Name: "Sacred Records", IDs: []string{sacredID}}}, r.ToConfirm)
	s.Empty(r.Mapping, "a choice of the rule is not the word of the file")
	s.Equal([]string{"New on Sacred Records", "Undated here on Sacred Records", "Promo on Sacred Records"}, titles(r.Proposed))
	s.Equal([]string{"Reissue on Sacred Records"}, titles(r.Reissues))
	s.Equal([]albumlabels.CreditedArtist{{ArtistID: sun, MBID: sunID}}, r.Proposed[0].CreditedHere)
	s.Equal([]string{"1990", "2012-05-01"}, []string{r.Reissues[0].Evidence.Earliest, r.Reissues[0].Evidence.OnLabelFrom}, "found by the old id of a merged album")
	s.Equal([]string{"Unclear on Sacred Records"}, titles(r.Unclear))
	held := map[string][]albumlabels.Reason{}
	for _, m := range r.Held {
		held[m.Title] = m.Reasons
	}
	s.Equal(map[string][]albumlabels.Reason{"Moon's": {albumlabels.ArtistExcluded, albumlabels.NoSafeArtist}, "Star's": {albumlabels.NoSafeArtist}, "Of another": {albumlabels.NotCredited},
		"Blocked": {albumlabels.AlbumExcluded}, "Excluded": {albumlabels.ReleaseExcluded}}, held)
	s.Require().Len(r.Unsupported, 1)
	s.Equal([]any{wrong, []string{"editor"}, []string{"Other"}}, []any{r.Unsupported[0].ReleaseID, r.Unsupported[0].Sources, r.Unsupported[0].Theirs})
	s.Equal(1, r.Counts.OtherStatus, "the bootleg")
	s.Equal(albumlabels.LabelCounts{LabelLookedAt: albumlabels.LabelLookedAt{Today: 6, Supported: 3, Unsupported: 1, Unchecked: 2}, Proposed: 3, New: 1, Oldest: testutil.Ptr(2004), Newest: testutil.Ptr(2026), Reissues: 1, Unclear: 1, UnclearSameYear: 1, Held: 5}, r.Labels[0].Counts)
	s.Equal(albumlabels.LabelCounts{LabelLookedAt: albumlabels.LabelLookedAt{Today: 1, Unchecked: 1}}, r.Labels[2].Counts)
	s.Len(r.Sample.Rows, 3)
	s.Equal(2004, *r.Proposed[2].Year, "the year of a promotional pressing")
	s.Contains(printed, "Nothing was written to the database.")
	s.Contains(printed, "Nothing is proposed for Twin, undecided: our albums on its candidates: 2")

	opts.mappingPath = s.file(fmt.Sprintf(`[{"label_id": %d, "name": "Twin", "musicbrainz_label_ids": [%q, %q]}]`, twin, twinUKID, twinUSOldID))
	r, _ = s.run(opts)
	s.Equal([]any{albumlabels.FromFile, []string{twinUKID, twinUSID}}, []any{r.Labels[1].Decision, r.Labels[1].Theirs})
	s.Equal([]string{"New on Sacred Records", "Undated here on Sacred Records", "Promo on Sacred Records", "New on Twin", "Has on Twin"}, titles(r.Proposed))
	s.Equal([]albumlabels.Mapping{{LabelID: twin, Name: "Twin", IDs: []string{twinUKID, twinUSID}}}, r.Mapping)
	s.Equal([]albumlabels.Mapping{{LabelID: sacred, Name: "Sacred Records", IDs: []string{sacredID}}}, r.ToConfirm)
	first, last := r.Proposed[0], r.Proposed[4]
	s.Equal([]albumlabels.OurLabel{{LabelID: twin, Name: "Twin"}}, first.AlsoOn)
	s.Equal([]albumlabels.OurLabel{{LabelID: sacred, Name: "Sacred Records"}}, last.AlsoOn, "one that the album has here")
	s.Equal([]any{[]string{sacredID}, "CAT 21", "2026-03-13"}, []any{first.Evidence.Labels, first.Evidence.CatalogNumber, first.Evidence.OnLabelFrom})
	s.Equal(2010, *r.Proposed[1].Year, "the year of the first pressing when we have none")
	s.Equal([]int{5, 4, 1, 2}, []int{r.Counts.Proposed, r.Counts.Albums, r.Counts.New, r.Counts.SeveralOurs})

	again, _ := s.run(opts)
	again.GeneratedAt = r.GeneratedAt
	s.Equal(r, again)
}

func (s *RunSuite) TestRunChoosesBetweenNamesakes() {
	const ukRow, usRow = 22, 23
	albums, credits := map[int]string{}, map[int]mbdumptest.AlbumCredit{}
	var releases []mbdumptest.Release
	for row := 1; row <= 7; row++ {
		labels := []mbdumptest.ReleaseLabel{{Label: ukRow}}
		switch row {
		case 5:
			labels = append(labels, mbdumptest.ReleaseLabel{Label: usRow})
		case 7:
			labels = []mbdumptest.ReleaseLabel{{Label: usRow}}
		}
		albums[row] = albumID(row)
		credits[row] = mbdumptest.AlbumCredit{Title: fmt.Sprintf("Album %d", row), PrimaryType: mbdumptest.Album, Names: []mbdumptest.CreditName{{Artist: 1, As: "x"}}}
		releases = append(releases, mbdumptest.Release{ID: 100 + row, MBID: fmt.Sprintf("80000000-0000-4000-8000-%012d", row), Album: row, Status: mbdumptest.Official,
			Credits: []int{1}, Dates: []string{"2001"}, Labels: labels})
	}
	dump := mbdumptest.Write(s.T(), mbdumptest.Dump{Artists: map[int]string{1: sunID}, Names: map[int]string{1: "Sun"}, Areas: []mbdumptest.Area{{ID: 5, Name: "Leeds", Type: mbdumptest.City}}, Albums: albums, AlbumCredits: credits, Releases: releases,
		Labels: []mbdumptest.Label{{ID: ukRow, MBID: twinUKID, Name: "Twin"}, {ID: usRow, MBID: twinUSID, Name: "Twin Records"}}})
	twin, sun := s.label("Twin"), s.artist("Sun", sunID)
	for row := 1; row <= 5; row++ {
		s.release(fmt.Sprintf("Album %d", row), albumID(row), 2001, sun, twin)
	}
	s.release("Album 6", albumID(6), 2001, sun)
	s.release("Another title", albumID(7), 2001, sun)

	r, _ := s.run(options{dumpDir: dump})
	s.Require().Len(r.Labels, 1)
	s.Equal([]any{albumlabels.ByEvidence, []string{twinUKID}}, []any{r.Labels[0].Decision, r.Labels[0].Theirs})
	s.Equal([]albumlabels.Candidate{{MBID: twinUKID, Name: "Twin", SameName: true, RecordLabel: true, AlbumsAgree: 5, AlbumsHere: 6, AlbumsOnlyHere: 6, Albums: 6},
		{MBID: twinUSID, Name: "Twin Records", RecordLabel: true, AlbumsAgree: 1, AlbumsHere: 2, AlbumsOnlyHere: 1, Albums: 2}}, r.Labels[0].Candidates)
	s.Equal([]string{"Album 6 on Twin"}, titles(r.Proposed))

	r, _ = s.run(options{dumpDir: dump, mappingPath: s.file(fmt.Sprintf(`[{"label_id": %d, "name": "Twin", "musicbrainz_label_ids": [%q]}]`, twin, twinUSID))})
	s.Equal([]string{"Another title on Twin"}, titles(r.Proposed))
	s.Equal([]int{1, 1}, []int{r.Counts.TitleDiffers, r.Labels[0].Counts.TitleDiffers})
	s.Equal([]int{4, 4}, []int{r.Counts.Unsupported, r.Counts.OnOtherCandidate})
	s.Equal([]string{twinUKID}, r.Unsupported[0].OtherCandidates)

	opts := options{dumpDir: dump, excludeAlbumPaths: []string{s.file(fmt.Sprintf(`[{"artist_id": %d, "release_group_mbid": %q}]`, sun, albumID(7)))}}
	s.onRoster(twin, sun, catalogm.ConnectionFactSourceEditor)
	r, _ = s.run(options{dumpDir: dump})
	s.Equal([]int{1, 1}, []int{r.Labels[0].Candidates[0].Roster, r.Labels[0].Candidates[1].Roster})
	opts.excludeAlbumPaths = append(opts.excludeAlbumPaths, s.file(fmt.Sprintf(`[{"artist_id": %d, "release_group_mbid": %q}]`, sun, albumID(5))))
	r, _ = s.run(opts)
	s.Equal([]int{1, 0}, []int{r.Labels[0].Candidates[0].Roster, r.Labels[0].Candidates[1].Roster}, "an album excluded for the artist does not put them on the label")
}

func (s *RunSuite) TestRunRefuses() {
	dump := mbdumptest.Write(s.T(), mbdumptest.Dump{})
	existing := s.file("{}")
	opts := options{dumpDir: dump, outPath: existing}
	s.ErrorContains(run(context.Background(), s.readOnly, "test", opts, &bytes.Buffer{}), "already exists")
	opts.outPath = existing + time.Now().Format("150405")
	s.ErrorContains(run(context.Background(), s.readOnly, "test", opts, &bytes.Buffer{}), "no label")
	s.label("Sacred")
	s.ErrorContains(run(context.Background(), s.readOnly, "test", opts, &bytes.Buffer{}), "no release")
}
