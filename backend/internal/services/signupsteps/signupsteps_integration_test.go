package signupsteps

import (
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/testutil"
)

type RecorderIntegrationSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
}

func TestRecorderIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(RecorderIntegrationSuite))
}

func (s *RecorderIntegrationSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
}

func (s *RecorderIntegrationSuite) TearDownSuite() { s.testDB.Cleanup() }

func (s *RecorderIntegrationSuite) TearDownTest() {
	for _, table := range []string{"signup_step_counts", "user_bookmarks", "users"} {
		s.Require().NoError(s.db.Exec("DELETE FROM " + table).Error)
	}
}

func (s *RecorderIntegrationSuite) user(tag string, admin bool) *authm.User {
	email := "steps-" + tag + "@example.com"
	user := &authm.User{Email: &email, IsActive: true, IsAdmin: admin}
	s.Require().NoError(s.db.Create(user).Error)
	return user
}

// totals is every row as "day step source" to count.
func (s *RecorderIntegrationSuite) totals() map[string]int64 {
	var rows []struct {
		Day    string
		Step   string
		Source string
		Count  int64
	}
	s.Require().NoError(s.db.Raw("SELECT day::text AS day, step, source, count FROM signup_step_counts").Scan(&rows).Error)
	out := map[string]int64{}
	for _, r := range rows {
		out[fmt.Sprintf("%s %s %s", r.Day, r.Step, r.Source)] = r.Count
	}
	return out
}

func (s *RecorderIntegrationSuite) recorderAt(at time.Time) *Recorder {
	r := NewSynchronousRecorder(s.db)
	r.now = func() time.Time { return at }
	return r
}

var noon = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// One row per day, step and source, and the day is the UTC one.
func (s *RecorderIntegrationSuite) TestCount_AddsToOneRowPerUTCDayStepAndSource() {
	r := s.recorderAt(noon)
	r.Count(StepStarted, SourceShow)
	r.Count(StepStarted, SourceShow)
	r.Count(StepStarted, SourceVenue)
	r.CountCreated(SourceShow, false)
	r.CountCreated(SourceHome, true)
	// 18:00 on the 23rd in Phoenix is the 24th in UTC.
	s.recorderAt(time.Date(2026, 12, 23, 18, 0, 0, 0, time.FixedZone("MST", -7*3600))).Count(StepStarted, SourceShow)

	s.Equal(map[string]int64{
		"2026-12-23 started show":  2,
		"2026-12-23 started venue": 1,
		"2026-12-23 created show":  1,
		"2026-12-23 created home":  1,
		"2026-12-23 verified home": 1,
		"2026-12-24 started show":  1,
	}, s.totals())
}

// The table itself refuses a step or source outside the fixed lists, and the
// Go vocabulary fits it.
func (s *RecorderIntegrationSuite) TestVocabularyIsTheTables() {
	r := s.recorderAt(noon)
	steps := []Step{StepStarted, StepCreated, StepVerified, StepFirstMark}
	sources := []Source{SourceShow, SourceArtist, SourceVenue, SourceRelease, SourceScene, SourceHome, SourceOther, SourceUnknown}
	for _, step := range steps {
		for _, source := range sources {
			r.Count(step, source)
		}
	}
	r.Count("visited", SourceShow)
	r.Count(StepStarted, "/shows/some-band")
	s.Len(s.totals(), len(steps)*len(sources))
}

func (s *RecorderIntegrationSuite) TestCountFirstMark_OncePerAccountUnderConcurrentMarks() {
	r := s.recorderAt(noon)
	first, second := s.user("first", false), s.user("second", false)

	var wg sync.WaitGroup
	for range 12 {
		wg.Add(2)
		go func() { defer wg.Done(); r.CountFirstMark(first.ID) }()
		go func() { defer wg.Done(); r.CountFirstMark(second.ID) }()
	}
	wg.Wait()

	s.Equal(map[string]int64{"2026-12-23 first_mark unknown": 2}, s.totals())
}

// An admin's first mark is not counted, and is still the account's first: a
// later one counts no more once the account is not an admin.
func (s *RecorderIntegrationSuite) TestCountFirstMark_NeverCountsAnAdmin() {
	r := s.recorderAt(noon)
	admin := s.user("admin", true)
	r.CountFirstMark(admin.ID)
	s.Empty(s.totals())

	s.Require().NoError(s.db.Model(&authm.User{}).Where("id = ?", admin.ID).Update("is_admin", false).Error)
	r.CountFirstMark(admin.ID)
	s.Empty(s.totals())
}

func (s *RecorderIntegrationSuite) TestCountFirstMark_UnknownAccountCountsNothing() {
	s.recorderAt(noon).CountFirstMark(987654321)
	s.Empty(s.totals())
}

const migration = "../../../db/migrations/20261223233001_create_signup_step_counts"

func (s *RecorderIntegrationSuite) runMigration(suffix string) {
	script, err := os.ReadFile(migration + suffix)
	s.Require().NoError(err)
	sqlDB, err := s.db.DB()
	s.Require().NoError(err)
	_, err = sqlDB.Exec(string(script))
	s.Require().NoError(err)
}

// The migration reverses, a recorder over the reversed schema fails quietly,
// and applying it again marks the accounts that already hold a save or follow.
func (s *RecorderIntegrationSuite) TestMigration_ReversesAndMarksExistingAccounts() {
	r := s.recorderAt(noon)
	holds, fresh := s.user("holds", false), s.user("fresh", false)
	s.Require().NoError(s.db.Create(&engagementm.UserBookmark{
		UserID: holds.ID, EntityType: engagementm.BookmarkEntityArtist, EntityID: 1,
		Action: engagementm.BookmarkActionFollow, CreatedAt: noon,
	}).Error)

	s.runMigration(".down.sql")
	var left int64
	s.Require().NoError(s.db.Raw(`SELECT
		(SELECT COUNT(*) FROM information_schema.tables WHERE table_name = 'signup_step_counts') +
		(SELECT COUNT(*) FROM information_schema.columns WHERE table_name = 'users' AND column_name = 'first_mark_counted')`).
		Scan(&left).Error)
	s.Zero(left)
	s.NotPanics(func() { r.Count(StepStarted, SourceShow); r.CountFirstMark(holds.ID) })

	s.runMigration(".up.sql")
	r.CountFirstMark(holds.ID)
	s.Empty(s.totals())
	r.CountFirstMark(fresh.ID)
	s.Equal(map[string]int64{"2026-12-23 first_mark unknown": 1}, s.totals())
}
