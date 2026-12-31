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

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/testutil"
)

const (
	sunID     = "6000000a-0000-4000-8000-000000000001"
	moonID    = "60000000-0000-4000-8000-000000000002"
	moonOldID = "60000000-0000-4000-8000-0000000000a2"
	starID    = "60000000-0000-4000-8000-000000000003"

	newAlbumID        = "70000000-0000-4000-8000-000000000001"
	oldAlbumID        = "70000000-0000-4000-8000-000000000002"
	haveAlbumID       = "70000000-0000-4000-8000-000000000003"
	haveOldAlbumID    = "70000000-0000-4000-8000-0000000000a3"
	matchAlbumID      = "70000000-0000-4000-8000-000000000004"
	starAlbumID       = "70000000-0000-4000-8000-000000000005"
	blockedAlbumID    = "70000000-0000-4000-8000-000000000006"
	blockedOldAlbumID = "70000000-0000-4000-8000-0000000000a6"

	labelID = "90000000-0000-4000-8000-000000000001"
)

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

func (s *RunSuite) release(title, releaseGroup string, artists ...uint) uint {
	r := catalogm.Release{Title: title, Slug: testutil.Ptr(title + "-slug")}
	if releaseGroup != "" {
		r.MusicBrainzReleaseGroupID = &releaseGroup
	}
	s.Require().NoError(s.db.Create(&r).Error)
	for i, id := range artists {
		s.Require().NoError(s.db.Create(&catalogm.ArtistRelease{ArtistID: id, ReleaseID: r.ID, Role: catalogm.ArtistReleaseRoleMain, Position: i}).Error)
	}
	return r.ID
}

func (s *RunSuite) label(name string) uint {
	l := catalogm.Label{Name: name, Slug: testutil.Ptr(name + "-slug")}
	s.Require().NoError(s.db.Create(&l).Error)
	return l.ID
}

func (s *RunSuite) TestRun() {
	by := func(title string, kind int, artists ...int) mbdumptest.AlbumCredit {
		credit := mbdumptest.AlbumCredit{Title: title, PrimaryType: kind}
		for i, a := range artists {
			name := mbdumptest.CreditName{Artist: a, As: map[int]string{1: "Sun", 2: "Moon", 3: "Star"}[a]}
			if i < len(artists)-1 {
				name.JoinPhrase = " & "
			}
			credit.Names = append(credit.Names, name)
		}
		return credit
	}
	pressing := func(id, album int, date string, labels ...mbdumptest.ReleaseLabel) mbdumptest.Release {
		return mbdumptest.Release{ID: id, MBID: fmt.Sprintf("80000000-0000-4000-8000-%012d", id), Album: album, Status: mbdumptest.Official, Credits: []int{1}, Dates: []string{date}, Labels: labels}
	}
	dump := mbdumptest.Write(s.T(), mbdumptest.Dump{
		Artists:      map[int]string{1: sunID, 2: moonID, 3: starID},
		Names:        map[int]string{1: "Sun", 2: "Moon", 3: "Star"},
		Merged:       map[string]int{moonOldID: 2},
		Albums:       map[int]string{1: newAlbumID, 2: oldAlbumID, 3: haveAlbumID, 4: matchAlbumID, 5: starAlbumID, 6: blockedAlbumID},
		MergedAlbums: map[string]int{haveOldAlbumID: 3, blockedOldAlbumID: 6},
		AlbumCredits: map[int]mbdumptest.AlbumCredit{1: by("New", mbdumptest.Album, 1, 2), 2: by("Old", mbdumptest.EP, 1), 3: by("Have", mbdumptest.Album, 1),
			4: by("Match", mbdumptest.Album, 1), 5: by("Debut", mbdumptest.Album, 3), 6: by("Blocked", mbdumptest.Album, 1)},
		Labels: []mbdumptest.Label{{ID: 21, MBID: labelID, Name: "Sacred"}},
		Releases: []mbdumptest.Release{pressing(31, 1, "2026-05-08", mbdumptest.ReleaseLabel{Label: 21}), pressing(32, 2, "1999-10"), pressing(33, 3, "2020"),
			pressing(34, 4, "2020"), pressing(35, 5, "2026-06", mbdumptest.ReleaseLabel{Label: 21}), pressing(36, 6, "2021")},
	})
	sun, moon := s.artist("Sun", "6000000A-0000-4000-8000-000000000001"), s.artist("Moon", moonOldID)
	s.release("Have", haveOldAlbumID, sun)
	match := s.release("Match EP", "", sun)
	sacred := s.label("SACRED")
	show := catalogm.Show{EventDate: time.Now().UTC().AddDate(0, 0, 20), Status: catalogm.ShowStatusApproved}
	s.Require().NoError(s.db.Create(&show).Error)
	s.Require().NoError(s.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: moon}).Error)
	exclude := filepath.Join(s.T().TempDir(), "exclude.json")
	s.Require().NoError(os.WriteFile(exclude, []byte(`[{"artist_id": 999999, "field": "*", "reason": "joined"}]`), 0o600))
	excludeReleases := filepath.Join(s.T().TempDir(), "releases.json")
	s.Require().NoError(os.WriteFile(excludeReleases, []byte(`[{"release_id": 888888, "reason": "gone"}]`), 0o600))

	excludeAlbums := filepath.Join(s.T().TempDir(), "albums.json")
	s.Require().NoError(os.WriteFile(excludeAlbums, fmt.Appendf(nil, `[{"artist_id": %d, "name": "Sun", "release_group_mbid": %q}, {"artist_id": %d, "release_group_mbid": %q}]`, sun, blockedOldAlbumID, moon, oldAlbumID), 0o600))

	const state = `SELECT md5(string_agg(t::text, '|' ORDER BY t::text)) FROM (SELECT ar::text AS t FROM artist_releases ar UNION ALL SELECT r::text FROM releases r UNION ALL SELECT a::text FROM artists a UNION ALL SELECT l::text FROM labels l) all_rows`
	var before, after string
	s.Require().NoError(s.db.Raw(state).Scan(&before).Error)
	opts := options{dumpDir: dump, outPath: filepath.Join(s.T().TempDir(), "report.json"), newFromYear: 2026, excludePaths: []string{exclude}, excludeReleasePaths: []string{excludeReleases}, excludeAlbumPaths: []string{excludeAlbums}}
	var printed bytes.Buffer
	s.Require().NoError(run(context.Background(), s.readOnly, "test", opts, &printed))
	s.Require().NoError(s.db.Raw(state).Scan(&after).Error)
	s.Equal(before, after, "nothing changed")

	raw, err := os.ReadFile(opts.outPath)
	s.Require().NoError(err)
	var r albums.Report
	s.Require().NoError(json.Unmarshal(raw, &r))
	s.True(r.DryRun)
	s.Contains(r.Database, `ENVIRONMENT="test"`)
	s.Equal([]mbtool.GoneArtist{{ArtistID: 999999, Names: []string{}, AppliesTo: []uint{}}}, r.ExcludedGone)
	s.Empty(r.ExcludedAlbumsGone)
	s.Equal([]uint{888888}, r.ExcludedReleasesGone)
	s.Equal([]string{"New: " + fmt.Sprint(sun) + " main, " + fmt.Sprint(moon) + " main", "Old: " + fmt.Sprint(sun) + " main"}, lines(r.Proposed))
	first, second := r.Proposed[0], r.Proposed[1]
	s.Equal([]any{newAlbumID, "lp", albums.New, "2026-05-08", "full"}, []any{first.ReleaseGroupID, first.Type, first.Era, first.Date.Value, first.Date.Precision})
	s.NotNil(first.Artists[1].NextShow)
	s.Equal([]string{moonOldID, moonID}, []string{first.Artists[1].MBID, first.Artists[1].TheirID}, "the stored id and the current one")
	s.Equal(&albums.OurLabel{LabelID: sacred, Name: "SACRED"}, first.Label.Proposed)
	s.Equal([]any{oldAlbumID, "ep", albums.Older, "1999-10", "month"}, []any{second.ReleaseGroupID, second.Type, second.Era, second.Date.Value, second.Date.Precision})
	s.Equal(1, r.Counts.Had, "by the old id of a merged album")
	s.Require().Len(r.Held, 2)
	s.Equal([]albums.Reason{albums.PossibleMatch}, r.Held[0].Reasons)
	s.Equal([]string{blockedAlbumID, string(albums.ArtistBlocked)}, []string{r.Held[1].ReleaseGroupID, string(r.Held[1].Reasons[0])})
	s.Equal([]int{1, 0}, []int{r.Counts.Held[albums.ArtistBlocked], r.Counts.ExcludedAlbumsUnknown}, "by the old id of a merged album, and for one artist only")
	s.Equal([]albums.Release{{ReleaseID: match, Title: "Match EP", Slug: "Match EP-slug", Type: "lp", Artists: []string{"Sun"}}}, r.Held[0].PossibleMatches)
	s.Require().Len(r.ByStrangers, 1)
	s.Equal(starAlbumID, r.ByStrangers[0].ReleaseGroupID)
	s.Len(r.Sample.Albums, 2)
	s.Contains(printed.String(), "Sun & Moon: New (lp, 2026-05-08), label: SACRED")
	s.Contains(printed.String(), "Nothing was written to the database.")

	s.ErrorContains(run(context.Background(), s.readOnly, "test", opts, &printed), "already exists")
}

func (s *RunSuite) TestTheCommandsSessionCannotWrite() {
	s.ErrorContains(s.readOnly.Exec(`UPDATE artist_releases SET role = role`).Error, "read-only transaction")
}
