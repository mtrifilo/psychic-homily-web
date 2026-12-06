package user

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/testutil"
)

// Nameplate preferences against a real database: what matters is what the two
// columns hold, and above all that false is stored as false on columns whose
// default is TRUE.

type NameplatePreferencesIntegrationTestSuite struct {
	suite.Suite
	testDB      *testutil.TestDatabase
	db          *gorm.DB
	userService *UserService
}

func (suite *NameplatePreferencesIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB
	suite.userService = NewUserService(suite.testDB.DB)
}

func (suite *NameplatePreferencesIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

// createUser inserts a bare user with NO preferences row, the state of an
// account that has never written a preference outside the signup paths.
func (suite *NameplatePreferencesIntegrationTestSuite) createUser(email string) *authm.User {
	user := &authm.User{Email: stringPtr(email), IsActive: true}
	suite.Require().NoError(suite.db.Create(user).Error)
	return user
}

// storedRow reads the preferences row verbatim.
func (suite *NameplatePreferencesIntegrationTestSuite) storedRow(userID uint) authm.UserPreferences {
	var prefs authm.UserPreferences
	suite.Require().NoError(suite.db.Where("user_id = ?", userID).Take(&prefs).Error)
	return prefs
}

func (suite *NameplatePreferencesIntegrationTestSuite) set(userID uint, motion, pauseButton *bool) authm.NameplatePreferences {
	stored, err := suite.userService.SetNameplatePreferences(userID, authm.NameplatePreferencesUpdate{
		Motion:      motion,
		PauseButton: pauseButton,
	})
	suite.Require().NoError(err)
	return stored
}

// Both columns default to on at BOTH layers that can supply a default. Rows
// that predate the columns, and any INSERT that leaves them out, read the DDL
// default. Every GORM struct Create (the signup paths and the ensure-row step)
// sends the gorm tag's default instead, so the tag and the DDL must agree.
func (suite *NameplatePreferencesIntegrationTestSuite) TestDefaultsAreOnAtBothLayers() {
	ddlUser := suite.createUser("nameplate-default-ddl@example.com")
	suite.Require().NoError(suite.db.Exec(
		"INSERT INTO user_preferences (user_id) VALUES (?)", ddlUser.ID).Error)
	row := suite.storedRow(ddlUser.ID)
	suite.True(row.NameplateMotion, "DDL default for nameplate_motion")
	suite.True(row.NameplatePauseButton, "DDL default for nameplate_pause_button")

	tagUser := suite.createUser("nameplate-default-tag@example.com")
	suite.Require().NoError(suite.db.Create(&authm.UserPreferences{UserID: tagUser.ID}).Error)
	row = suite.storedRow(tagUser.ID)
	suite.True(row.NameplateMotion, "gorm tag default for nameplate_motion")
	suite.True(row.NameplatePauseButton, "gorm tag default for nameplate_pause_button")
}

// The first write for a user with no row creates it; the preference that was
// not sent lands on its default (on), and so does every sibling preference.
func (suite *NameplatePreferencesIntegrationTestSuite) TestFirstWrite_CreatesRowWithDefaults() {
	cases := []struct {
		name            string
		motion, pause   *bool
		wantMotion      bool
		wantPauseButton bool
	}{
		{"motion off alone", boolPtrLocal(false), nil, false, true},
		{"pause button off alone", nil, boolPtrLocal(false), true, false},
		{"both off", boolPtrLocal(false), boolPtrLocal(false), false, false},
	}
	for i, tc := range cases {
		suite.Run(tc.name, func() {
			user := suite.createUser(fmt.Sprintf("nameplate-first-%d@example.com", i))

			got := suite.set(user.ID, tc.motion, tc.pause)
			suite.Equal(tc.wantMotion, got.Motion, "returned motion")
			suite.Equal(tc.wantPauseButton, got.PauseButton, "returned pause button")

			row := suite.storedRow(user.ID)
			suite.Equal(tc.wantMotion, row.NameplateMotion, "stored motion")
			suite.Equal(tc.wantPauseButton, row.NameplatePauseButton, "stored pause button")
			suite.True(row.NotifyOnCommentSubscription, "opt-out default must survive the insert")
			suite.True(row.NotifyOnTierNotifications, "opt-out default must survive the insert")
			suite.False(row.NotifyOnCollectionDigest, "opt-in default must survive the insert")
			suite.False(row.ShowReminders, "opt-in default must survive the insert")
			suite.Equal("anyone", row.DefaultReplyPermission)
		})
	}
}

// On an existing row a write changes only what it names: not the other
// nameplate preference, and not any sibling preference.
func (suite *NameplatePreferencesIntegrationTestSuite) TestWrite_LeavesEverythingElseAlone() {
	user := suite.createUser("nameplate-alone@example.com")
	metro := "38060"
	suite.Require().NoError(suite.userService.SetHomeMetro(user.ID, &metro))
	suite.Require().NoError(suite.userService.SetShowReminders(user.ID, true))
	suite.Require().NoError(suite.userService.SetNotifyOnMention(user.ID, false))

	suite.set(user.ID, nil, boolPtrLocal(false))
	got := suite.set(user.ID, boolPtrLocal(false), nil)
	suite.False(got.Motion)
	suite.False(got.PauseButton, "writing motion must not reset the pause button")

	got = suite.set(user.ID, boolPtrLocal(true), nil)
	suite.True(got.Motion)
	suite.False(got.PauseButton, "writing motion must not reset the pause button")

	got = suite.set(user.ID, nil, boolPtrLocal(true))
	suite.True(got.Motion, "writing the pause button must not reset motion")
	suite.True(got.PauseButton)

	row := suite.storedRow(user.ID)
	suite.Require().NotNil(row.HomeMetro)
	suite.Equal(metro, *row.HomeMetro)
	suite.True(row.ShowReminders)
	suite.False(row.NotifyOnMention)
}

// An update naming neither preference is refused and writes nothing, not even
// a row for a user who had none.
func (suite *NameplatePreferencesIntegrationTestSuite) TestEmptyUpdate_IsAnErrorAndWritesNothing() {
	user := suite.createUser("nameplate-empty@example.com")

	_, err := suite.userService.SetNameplatePreferences(user.ID, authm.NameplatePreferencesUpdate{})
	suite.Error(err)

	var count int64
	suite.Require().NoError(suite.db.Model(&authm.UserPreferences{}).Where("user_id = ?", user.ID).Count(&count).Error)
	suite.Zero(count)
}

// Two first-ever writes of DIFFERENT preferences racing to create the row both
// land: neither resets the other to its default.
func (suite *NameplatePreferencesIntegrationTestSuite) TestConcurrentFirstWrites_BothLand() {
	for round := range 5 {
		user := suite.createUser(fmt.Sprintf("nameplate-race-%d@example.com", round))

		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, update := range []authm.NameplatePreferencesUpdate{
			{Motion: boolPtrLocal(false)},
			{PauseButton: boolPtrLocal(false)},
		} {
			wg.Add(1)
			go func(i int, update authm.NameplatePreferencesUpdate) {
				defer wg.Done()
				_, errs[i] = suite.userService.SetNameplatePreferences(user.ID, update)
			}(i, update)
		}
		wg.Wait()

		suite.Require().NoError(errs[0])
		suite.Require().NoError(errs[1])
		row := suite.storedRow(user.ID)
		suite.False(row.NameplateMotion, "round %d lost the motion write", round)
		suite.False(row.NameplatePauseButton, "round %d lost the pause button write", round)
	}
}

func (suite *NameplatePreferencesIntegrationTestSuite) TestNilDB() {
	svc := &UserService{}
	_, err := svc.SetNameplatePreferences(1, authm.NameplatePreferencesUpdate{Motion: boolPtrLocal(false)})
	suite.Error(err)
}

func TestNameplatePreferencesIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(NameplatePreferencesIntegrationTestSuite))
}
