package user

import (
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

// A row created the way every signup path creates it (a GORM struct Create
// naming only the user) reads both preferences as on.
func (suite *NameplatePreferencesIntegrationTestSuite) TestSignupRowDefaultsBothOn() {
	user := suite.createUser("nameplate-signup@example.com")
	suite.Require().NoError(suite.db.Create(&authm.UserPreferences{UserID: user.ID}).Error)

	row := suite.storedRow(user.ID)
	suite.True(row.NameplateMotion)
	suite.True(row.NameplatePauseButton)
}

// A user with no preferences row has nothing stored: the profile carries no
// preferences object, the same as for every other preference, and the client
// reads that absence as the shipped defaults.
func (suite *NameplatePreferencesIntegrationTestSuite) TestNoRowMeansNoPreferencesInTheProfile() {
	user := suite.createUser("nameplate-norow@example.com")

	profile, err := suite.userService.GetUserByID(user.ID)
	suite.Require().NoError(err)
	suite.Nil(profile.Preferences)
}

// The first write for a user with no row creates it; the preference that was
// not sent lands on its DDL default (on), and so does every sibling preference.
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
			user := suite.createUser("nameplate-first-" + string(rune('a'+i)) + "@example.com")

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

// False is stored as false and true after it as true, on each column alone.
// This is the GORM default-TRUE trap: a struct write would store true for both.
func (suite *NameplatePreferencesIntegrationTestSuite) TestOffThenOn_EachColumn() {
	user := suite.createUser("nameplate-offon@example.com")
	suite.Require().NoError(suite.db.Create(&authm.UserPreferences{UserID: user.ID}).Error)

	suite.set(user.ID, boolPtrLocal(false), nil)
	suite.False(suite.storedRow(user.ID).NameplateMotion)
	suite.set(user.ID, boolPtrLocal(true), nil)
	suite.True(suite.storedRow(user.ID).NameplateMotion)

	suite.set(user.ID, nil, boolPtrLocal(false))
	suite.False(suite.storedRow(user.ID).NameplatePauseButton)
	suite.set(user.ID, nil, boolPtrLocal(true))
	suite.True(suite.storedRow(user.ID).NameplatePauseButton)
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
		user := suite.createUser("nameplate-race-" + string(rune('a'+round)) + "@example.com")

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

// The values reach the frontend by the path it reads them: the profile
// payload's preferences.
func (suite *NameplatePreferencesIntegrationTestSuite) TestValues_RideInTheProfilePayload() {
	user := suite.createUser("nameplate-profile@example.com")

	suite.set(user.ID, boolPtrLocal(false), nil)

	profile, err := suite.userService.GetUserByID(user.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(profile.Preferences)
	suite.False(profile.Preferences.NameplateMotion)
	suite.True(profile.Preferences.NameplatePauseButton)
}

func (suite *NameplatePreferencesIntegrationTestSuite) TestNilDB() {
	svc := &UserService{}
	_, err := svc.SetNameplatePreferences(1, authm.NameplatePreferencesUpdate{Motion: boolPtrLocal(false)})
	suite.Error(err)
}

func TestNameplatePreferencesIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(NameplatePreferencesIntegrationTestSuite))
}
