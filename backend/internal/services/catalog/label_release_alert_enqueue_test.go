package catalog

import (
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// labelBatch lists what accrued for followed labels, as "label release week".
func (suite *LabelServiceIntegrationTestSuite) labelBatch() []string {
	out := []string{}
	suite.Require().NoError(suite.db.Raw(`
		SELECT label_id || ' ' || release_id || ' ' || to_char(alert_week, 'YYYY-MM-DD')
		FROM label_release_alert_batch ORDER BY label_id, release_id`).Scan(&out).Error)
	return out
}

func labelBatchRow(labelID, releaseID uint) string {
	return fmt.Sprintf("%d %d %s", labelID, releaseID, AlertWeekStart(time.Now()).Format(time.DateOnly))
}

func (suite *LabelServiceIntegrationTestSuite) datedRelease(title string, date *string, year *int) uint {
	r := &catalogm.Release{Title: title, Slug: &title, ReleaseDate: date, ReleaseYear: year}
	suite.Require().NoError(suite.db.Create(r).Error)
	return r.ID
}

// Which releases are news is ReleaseAnnounceable's rule, applied to the date as
// the DATABASE gives it: a day must win over the year beside it, both ways.
func (suite *LabelServiceIntegrationTestSuite) TestLabelAccrual_OnlyANewReleaseIsNews() {
	label, editor := suite.createTestLabel("Sacred"), suite.createTestEditor()
	now := time.Now().UTC()
	day := func(offset int) *string { d := now.AddDate(0, 0, offset).Format(time.DateOnly); return &d }
	year := func(offset int) *int { y := now.Year() + offset; return &y }

	var want []string
	for _, c := range []struct {
		title string
		date  *string
		year  *int
		news  bool
	}{
		{"last week", day(-7), nil, true},
		{"last week, with an old year", day(-7), year(-5), true},
		{"announced", day(40), nil, true},
		{"this year", nil, year(0), true},
		{"too long ago", day(-200), nil, false},
		{"too long ago, with the current year", day(-200), year(0), false},
		{"too far ahead", day(500), nil, false},
		{"old", day(-9000), nil, false},
		{"old year", nil, year(-2), false},
		{"undated", nil, nil, false},
	} {
		id := suite.datedRelease(c.title, c.date, c.year)
		suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, id, nil, false, editor))
		if c.news {
			want = append(want, labelBatchRow(label.ID, id))
		}
	}
	suite.Equal(want, suite.labelBatch())
}

// A pair is news once: not when it is added again, corrected, or taken off and
// put back in a later week.
func (suite *LabelServiceIntegrationTestSuite) TestLabelAccrual_OncePerLabelAndRelease() {
	first, second, editor := suite.createTestLabel("First"), suite.createTestLabel("Second"), suite.createTestEditor()
	day := time.Now().UTC().Format(time.DateOnly)
	id := suite.datedRelease("New", &day, nil)
	number := "S1"
	add := func(label uint, overwrite bool) {
		suite.Require().NoError(suite.labelService.AddReleaseToLabel(label, id, &number, overwrite, editor))
	}
	add(first.ID, false)
	add(first.ID, false)
	add(first.ID, true)
	add(second.ID, true)
	suite.Equal([]string{labelBatchRow(first.ID, id), labelBatchRow(second.ID, id)}, suite.labelBatch())

	suite.Require().NoError(suite.db.Exec("UPDATE label_release_alert_batch SET alert_week = '2026-01-05', dispatched_at = now()").Error)
	before := suite.labelBatch()
	suite.Require().NoError(suite.db.Exec("DELETE FROM release_labels").Error)
	add(first.ID, false)
	suite.Equal(before, suite.labelBatch())
	var waiting int64
	suite.Require().NoError(suite.db.Table("label_release_alert_batch").Where("dispatched_at IS NULL").Count(&waiting).Error)
	suite.Zero(waiting)
}

// A label that was on the release before anything accrued (every label saved
// before the table existed, and those that apply-musicbrainz-labels saved without
// their being news) is not news when somebody adds it again.
func (suite *LabelServiceIntegrationTestSuite) TestLabelAccrual_ALinkThatIsThereAlreadyIsNoNews() {
	label, editor := suite.createTestLabel("Sacred"), suite.createTestEditor()
	day, number := time.Now().UTC().Format(time.DateOnly), "S1"
	id := suite.datedRelease("New", &day, nil)
	suite.Require().NoError(suite.db.Create(&catalogm.ReleaseLabel{ReleaseID: id, LabelID: label.ID}).Error)

	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, id, &number, true, editor))
	suite.Empty(suite.labelBatch())
	suite.Equal(number, *suite.storedCatalogNumber(id, label.ID))
}

func (suite *LabelServiceIntegrationTestSuite) TestLabelAccrual_ADateFilledInLaterAccruesNothing() {
	label, editor := suite.createTestLabel("Sacred"), suite.createTestEditor()
	id := suite.datedRelease("Undated", nil, nil)
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, id, nil, false, editor))
	day := time.Now().UTC().Format(time.DateOnly)
	_, err := NewReleaseService(suite.db).UpdateRelease(id, &contracts.UpdateReleaseRequest{ReleaseDate: &day})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, id, nil, false, editor))
	suite.Empty(suite.labelBatch())
}

func (suite *LabelServiceIntegrationTestSuite) TestLabelAccrual_TwoAtOnceAccrueOnce() {
	label, editor := suite.createTestLabel("Sacred"), suite.createTestEditor()
	day := time.Now().UTC().Format(time.DateOnly)
	id := suite.datedRelease("New", &day, nil)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { errs[i] = suite.labelService.AddReleaseToLabel(label.ID, id, nil, false, editor) })
	}
	wg.Wait()
	for _, err := range errs {
		suite.NoError(err)
	}
	suite.Equal([]string{labelBatchRow(label.ID, id)}, suite.labelBatch())
}

func (suite *LabelServiceIntegrationTestSuite) TestLabelAccrual_KillSwitchIsItsOwn() {
	label, editor := suite.createTestLabel("Sacred"), suite.createTestEditor()
	day := time.Now().UTC().Format(time.DateOnly)
	paused, running := suite.datedRelease("Paused", &day, nil), suite.datedRelease("Running", &day, nil)

	suite.T().Setenv("DISABLE_LABEL_RELEASE_ALERTS", "1")
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, paused, nil, false, editor))
	suite.T().Setenv("DISABLE_LABEL_RELEASE_ALERTS", "")
	suite.T().Setenv("DISABLE_ARTIST_RELEASE_ALERTS", "1")
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, running, nil, false, editor))

	suite.Equal([]string{labelBatchRow(label.ID, running)}, suite.labelBatch())
}

// The roundup never costs an editor their edit.
func (suite *LabelServiceIntegrationTestSuite) TestLabelAccrual_AFailureKeepsTheLink() {
	label, editor := suite.createTestLabel("Sacred"), suite.createTestEditor()
	day, number := time.Now().UTC().Format(time.DateOnly), "S1"
	id := suite.datedRelease("New", &day, nil)
	suite.Require().NoError(suite.db.Exec("ALTER TABLE label_release_alert_batch RENAME TO label_release_alert_batch_away").Error)
	defer func() {
		suite.Require().NoError(suite.db.Exec("ALTER TABLE label_release_alert_batch_away RENAME TO label_release_alert_batch").Error)
	}()

	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, id, &number, false, editor))
	suite.Equal(number, *suite.storedCatalogNumber(id, label.ID))
	var said int64
	suite.Require().NoError(suite.db.Model(&catalogm.ReleaseLabelAssertion{}).Where("release_id = ?", id).Count(&said).Error)
	suite.EqualValues(1, said)
}

func (s *ArtistDeleteRefsSuite) TestCreateMusicBrainzAlbumTellsTheLabelsFollowers() {
	sun := s.seedArtist("Sun")
	label := catalogm.Label{Name: "Sacred", Slug: ptrTo("sacred-mb-news")}
	s.Require().NoError(s.db.Create(&label).Error)
	s.T().Cleanup(func() { s.db.Delete(&label) })
	create := func(id uint, change func(*MusicBrainzAlbum)) error {
		_, err := s.createMusicBrainzAlbum(id, func(a *MusicBrainzAlbum) {
			a.LabelID = &label.ID
			change(a)
			a.AnnounceToLabel = a.AnnounceableToLabel(time.Now())
		}, sun.ID)
		return err
	}
	long := time.Now().UTC().AddDate(-1, 0, 0).Format(time.DateOnly)
	s.Require().NoError(create(900011, func(*MusicBrainzAlbum) {}))
	s.Require().NoError(create(900012, func(a *MusicBrainzAlbum) { a.LabelID = nil }))
	s.Require().NoError(create(900013, func(a *MusicBrainzAlbum) { a.ReleaseDate, a.Announce = nil, false }))
	s.Require().NoError(create(900014, func(a *MusicBrainzAlbum) { a.ReleaseDate = &long }))
	s.T().Setenv("DISABLE_LABEL_RELEASE_ALERTS", "1")
	s.Require().NoError(create(900015, func(*MusicBrainzAlbum) {}))

	var told []uint
	s.Require().NoError(s.db.Raw("SELECT release_id FROM label_release_alert_batch ORDER BY release_id").Scan(&told).Error)
	s.Equal([]uint{900011}, told, "not one without our label, by its year alone, old, or saved with the roundup off")

	date := time.Now().UTC().Format(time.DateOnly)
	for name, album := range map[string]MusicBrainzAlbum{
		"without a label": {ReleaseDate: &date},
		"without a day":   {LabelID: &label.ID},
	} {
		album.AnnounceToLabel, album.ReleaseID, album.ReleaseGroupID, album.Title = true, 900016, "70000000-0000-4000-8000-000000900016", "A"
		album.Artists = []contracts.CreateReleaseArtistEntry{{ArtistID: sun.ID, Role: "main"}}
		err := s.db.Transaction(func(tx *gorm.DB) error { return CreateMusicBrainzAlbumsTx(tx, []MusicBrainzAlbum{album}) })
		s.ErrorContains(err, "not announced", name)
	}
}
