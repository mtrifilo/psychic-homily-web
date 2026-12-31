package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-credits/credits"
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

	jointAlbumID = "70000000-0000-4000-8000-000000000001"
	guestAlbumID = "70000000-0000-4000-8000-000000000002"
	againAlbumID = "70000000-0000-4000-8000-000000000003"
	goneAlbumID  = "70000000-0000-4000-8000-0000000000ff"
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

func (s *RunSuite) TestRun() {
	dump := mbdumptest.Write(s.T(), mbdumptest.Dump{
		Artists: map[int]string{1: sunID, 2: moonID, 3: starID},
		Names:   map[int]string{1: "Sun", 2: "Moon", 3: "Star"},
		Merged:  map[string]int{moonOldID: 2},
		Albums:  map[int]string{1: jointAlbumID, 2: guestAlbumID, 3: againAlbumID},
		AlbumCredits: map[int]mbdumptest.AlbumCredit{
			1: {Title: "Joint", Names: []mbdumptest.CreditName{{Artist: 1, As: "Sun", JoinPhrase: " & "}, {Artist: 2, As: "Moon"}}},
			2: {Title: "Guest", Names: []mbdumptest.CreditName{{Artist: 2, As: "Moon", JoinPhrase: " feat. "}, {Artist: 3, As: "Star"}}},
			3: {Title: "Again", Names: []mbdumptest.CreditName{{Artist: 1, As: "Sun", JoinPhrase: " & "}, {Artist: 2, As: "Moon"}}},
		},
	})
	sun, moon, star := s.artist("Sun", "6000000A-0000-4000-8000-000000000001"), s.artist("Moon", moonOldID), s.artist("Star", starID)
	joint := s.release("Joint", jointAlbumID, sun)
	guest := s.release("Guest", guestAlbumID, moon)
	excludedAlbum := s.release("Again", againAlbumID, sun)
	gone := s.release("Gone", goneAlbumID, sun)
	s.release("Without an id", "", sun)
	for days, artist := range map[int]uint{20: star, -3: moon} {
		show := catalogm.Show{EventDate: time.Now().UTC().AddDate(0, 0, days), Status: catalogm.ShowStatusApproved}
		s.Require().NoError(s.db.Create(&show).Error)
		s.Require().NoError(s.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: artist}).Error)
	}
	exclude := filepath.Join(s.T().TempDir(), "exclude.json")
	s.Require().NoError(os.WriteFile(exclude, []byte(`[{"artist_id": 999999, "field": "*", "reason": "joined"}]`), 0o600))

	excludeReleases := filepath.Join(s.T().TempDir(), "releases.json")
	s.Require().NoError(os.WriteFile(excludeReleases, fmt.Appendf(nil, `[{"release_id": %d, "reason": "wrong match"}]`, excludedAlbum), 0o600))

	const state = `SELECT md5(string_agg(t::text, '|' ORDER BY t::text)) FROM (SELECT ar::text AS t FROM artist_releases ar UNION ALL SELECT r::text FROM releases r UNION ALL SELECT a::text FROM artists a) all_rows`
	var before, after string
	s.Require().NoError(s.db.Raw(state).Scan(&before).Error)
	opts := options{dumpDir: dump, outPath: filepath.Join(s.T().TempDir(), "report.json"), excludePaths: []string{exclude}, excludeReleasePaths: []string{excludeReleases}}
	var printed bytes.Buffer
	s.Require().NoError(run(context.Background(), s.readOnly, "test", opts, &printed))
	s.Require().NoError(s.db.Raw(state).Scan(&after).Error)
	s.Equal(before, after, "nothing changed")

	raw, err := os.ReadFile(opts.outPath)
	s.Require().NoError(err)
	var r credits.Report
	s.Require().NoError(json.Unmarshal(raw, &r))
	s.True(r.DryRun)
	s.Contains(r.Database, `ENVIRONMENT="test"`)
	s.Equal([]mbtool.GoneArtist{{ArtistID: 999999, Names: []string{}, AppliesTo: []uint{}}}, r.ExcludedGone)
	s.Require().Len(r.Proposed, 2)
	first, second := r.Proposed[0], r.Proposed[1]
	s.Equal([]any{star, guest, "featured", "feat.", 1}, []any{first.Artist.ArtistID, first.Album.ReleaseID, first.Role, first.Word, first.MusicBrainz.Position}, "an upcoming show comes first")
	s.NotNil(first.Artist.NextShow)
	s.Equal([]any{moon, joint, "main", "&", 1}, []any{second.Artist.ArtistID, second.Album.ReleaseID, second.Role, second.Word, second.MusicBrainz.Position})
	s.Nil(second.Artist.NextShow, "a past show does not count")
	s.Equal(credits.Album{ReleaseID: joint, Title: "Joint", Slug: "Joint-slug", Type: "lp", ReleaseGroupID: jointAlbumID}, second.Album)
	s.Equal([]credits.CreditedNow{{ArtistID: sun, Name: "Sun", MBID: sunID, Roles: []string{"main"}, InCredit: true}}, second.CreditedNow)
	s.Equal([]string{moonOldID, moonID}, []string{second.Artist.MBID, second.MusicBrainz.ArtistID}, "the stored id and the current one")
	s.Require().Len(r.Held, 1)
	s.Equal([]any{moon, excludedAlbum, []credits.Reason{credits.AlbumExcluded}}, []any{r.Held[0].Artist.ArtistID, r.Held[0].Album.ReleaseID, r.Held[0].Reasons})
	s.Equal(4, r.Counts.Albums, "an album without a release group id is not looked at")
	s.Require().Len(r.NotInDownload, 1)
	s.Equal(gone, r.NotInDownload[0].ReleaseID)
	s.Len(r.Sample.Credits, 2)
	s.Contains(printed.String(), "Moon (artist ")
	s.Contains(printed.String(), "Nothing was written to the database.")

	s.Require().NoError(os.WriteFile(exclude, []byte(`[{"artist_id": 999999, "field": "*", "name": "S.T.A.R.", "reason": "wrong act"}]`), 0o600))
	opts.outPath = filepath.Join(s.T().TempDir(), "again.json")
	s.Require().NoError(run(context.Background(), s.readOnly, "test", opts, &printed))
	raw, err = os.ReadFile(opts.outPath)
	s.Require().NoError(err)
	r = credits.Report{}
	s.Require().NoError(json.Unmarshal(raw, &r))
	s.Equal([]mbtool.GoneArtist{{ArtistID: 999999, Names: []string{"S.T.A.R."}, AppliesTo: []uint{star}}}, r.ExcludedGone)
	held := slices.IndexFunc(r.Held, func(c credits.Credit) bool { return c.Artist.ArtistID == star })
	s.Require().GreaterOrEqual(held, 0, "the exclusion of an artist who is gone counts for ours with the name")
	s.Equal([]credits.Reason{credits.Excluded}, r.Held[held].Reasons)

	s.ErrorContains(run(context.Background(), s.readOnly, "test", opts, &printed), "already exists")
}

func (s *RunSuite) TestTheCommandsSessionCannotWrite() {
	s.ErrorContains(s.readOnly.Exec(`UPDATE artist_releases SET role = role`).Error, "read-only transaction")
}
