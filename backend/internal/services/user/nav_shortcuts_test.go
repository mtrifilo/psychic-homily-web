package user

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/testutil"
)

// Nav shortcuts persistence against a real database. Postgres, not a fake,
// because the behaviour under test is what the COLUMN holds: NULL (both bars
// at their defaults) has to stay distinguishable from a stored document, and
// inside a document an absent bar from an empty one.

type NavShortcutsIntegrationTestSuite struct {
	suite.Suite
	testDB      *testutil.TestDatabase
	db          *gorm.DB
	userService *UserService
}

func (suite *NavShortcutsIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB
	suite.userService = NewUserService(suite.testDB.DB)
}

func (suite *NavShortcutsIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

func (suite *NavShortcutsIntegrationTestSuite) createUser(email string) *authm.User {
	user := &authm.User{Email: stringPtr(email), IsActive: true}
	suite.Require().NoError(suite.db.Create(user).Error)
	return user
}

// rawNavShortcuts reads the column verbatim so a test can tell NULL from a
// stored document rather than only seeing what a getter reports. An empty
// string means NULL or no row at all, which are the same state to a reader.
func (suite *NavShortcutsIntegrationTestSuite) rawNavShortcuts(userID uint) string {
	type row struct{ NavShortcuts string }
	var got row
	err := suite.db.Model(&authm.UserPreferences{}).
		Select("COALESCE(nav_shortcuts::text, '') AS nav_shortcuts").
		Where("user_id = ?", userID).
		Take(&got).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ""
	}
	suite.Require().NoError(err)
	return got.NavShortcuts
}

// storedNavShortcuts parses the stored document. Parsed, not bytes: Postgres
// normalises whitespace and key order in a jsonb column, so a byte comparison
// would test the driver rather than the write.
func (suite *NavShortcutsIntegrationTestSuite) storedNavShortcuts(userID uint) authm.NavShortcuts {
	stored := suite.rawNavShortcuts(userID)
	suite.Require().NotEmpty(stored, "expected a stored document, column is NULL")

	var got authm.NavShortcuts
	suite.Require().NoError(json.Unmarshal([]byte(stored), &got))
	return got
}

func (suite *NavShortcutsIntegrationTestSuite) assertStored(userID uint, want *authm.NavShortcuts) {
	suite.Equal(*want, suite.storedNavShortcuts(userID))
}

func (suite *NavShortcutsIntegrationTestSuite) mustSet(userID uint, shortcuts *authm.NavShortcuts) {
	_, err := suite.userService.SetNavShortcuts(userID, shortcuts)
	suite.Require().NoError(err)
}

func chosenNavShortcuts() *authm.NavShortcuts {
	return &authm.NavShortcuts{
		Version:   authm.NavShortcutsVersion,
		BottomBar: []string{"shows", "atlas", "browse"},
		TopBar:    []string{"shows", "atlas", "graph"},
	}
}

// Rows are created lazily, so the first save has no row to update and must
// create one rather than silently affecting zero rows.
func (suite *NavShortcutsIntegrationTestSuite) TestSetNavShortcuts_CreatesTheRowOnFirstSave() {
	user := suite.createUser("nav-shortcuts-first@example.com")
	suite.Require().Empty(suite.rawNavShortcuts(user.ID), "precondition: nothing stored")

	shortcuts := chosenNavShortcuts()
	stored, err := suite.userService.SetNavShortcuts(user.ID, shortcuts)

	suite.Require().NoError(err)
	suite.Equal(shortcuts, stored, "the service returns what it stored")
	suite.assertStored(user.ID, shortcuts)
}

// Replace, not merge: a bar the second write leaves out goes back to its
// default rather than lingering from the first write. That is the only way to
// reset one bar while keeping the other.
func (suite *NavShortcutsIntegrationTestSuite) TestSetNavShortcuts_ReplacesTheWholeDocument() {
	user := suite.createUser("nav-shortcuts-replace@example.com")
	suite.mustSet(user.ID, chosenNavShortcuts())

	topOnly := &authm.NavShortcuts{
		Version: authm.NavShortcutsVersion,
		TopBar:  []string{"graph", "shows"},
	}
	suite.mustSet(user.ID, topOnly)

	stored := suite.storedNavShortcuts(user.ID)
	suite.Nil(stored.BottomBar, "a bar the write omits must not survive from the last write")
	suite.Equal([]string{"graph", "shows"}, stored.TopBar, "order is the payload and must survive")
}

// An empty top bar is a choice (no links), not the default. It has to reach
// the column as a list and come back as one.
func (suite *NavShortcutsIntegrationTestSuite) TestSetNavShortcuts_KeepsAnEmptyTopBarApartFromAnAbsentOne() {
	user := suite.createUser("nav-shortcuts-empty-top@example.com")

	suite.mustSet(user.ID, &authm.NavShortcuts{Version: authm.NavShortcutsVersion, TopBar: []string{}})

	stored := suite.storedNavShortcuts(user.ID)
	suite.NotNil(stored.TopBar, "an empty top bar must not read back as the default")
	suite.Empty(stored.TopBar)
	suite.Nil(stored.BottomBar)
}

// A rejected document must not reach the column.
func (suite *NavShortcutsIntegrationTestSuite) TestSetNavShortcuts_RejectionWritesNothing() {
	user := suite.createUser("nav-shortcuts-reject@example.com")
	suite.mustSet(user.ID, chosenNavShortcuts())

	bad := &authm.NavShortcuts{
		Version:   authm.NavShortcutsVersion,
		BottomBar: []string{"shows", "atlas"},
	}
	stored, err := suite.userService.SetNavShortcuts(user.ID, bad)

	suite.Require().Error(err)
	suite.ErrorIs(err, authm.ErrInvalidNavShortcuts)
	suite.Nil(stored)
	suite.assertStored(user.ID, chosenNavShortcuts())
}

// DELETE resets to NULL. A sibling preference is set first and re-checked
// after, because rawNavShortcuts reads the same empty string for "column is
// NULL" and "the row is gone": a reset reimplemented as a row DELETE would
// wipe every other preference on the row and still leave the NULL assertion
// green.
func (suite *NavShortcutsIntegrationTestSuite) TestClearNavShortcuts_ResetsToNull() {
	user := suite.createUser("nav-shortcuts-clear@example.com")
	metro := "38060"
	suite.Require().NoError(suite.userService.SetHomeMetro(user.ID, &metro))
	suite.mustSet(user.ID, chosenNavShortcuts())

	suite.Require().NoError(suite.userService.ClearNavShortcuts(user.ID))

	suite.Empty(suite.rawNavShortcuts(user.ID), "column should be NULL after a reset")

	var rows int64
	suite.Require().NoError(suite.db.Model(&authm.UserPreferences{}).
		Where("user_id = ?", user.ID).Count(&rows).Error)
	suite.EqualValues(1, rows, "the preferences row must survive a reset")

	prefs, err := suite.userService.GetAlertPreferences(user.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(prefs.HomeMetro, "a reset must not clear sibling preferences")
	suite.Equal(metro, *prefs.HomeMetro)
}

// A user who never chose anything is already at the defaults, so a reset must
// succeed without conjuring a preferences row.
func (suite *NavShortcutsIntegrationTestSuite) TestClearNavShortcuts_NoRowIsANoOp() {
	user := suite.createUser("nav-shortcuts-clear-norow@example.com")

	suite.Require().NoError(suite.userService.ClearNavShortcuts(user.ID))

	var rows int64
	suite.Require().NoError(suite.db.Model(&authm.UserPreferences{}).
		Where("user_id = ?", user.ID).Count(&rows).Error)
	suite.Zero(rows, "a reset must not create a preferences row")
}

// The shortcuts are one column on a shared row: saving them must not disturb
// a sibling preference, and a sibling write must not clear them. The home
// layout is the closest sibling (same shape of column, same write path), so it
// is checked in both directions.
func (suite *NavShortcutsIntegrationTestSuite) TestNavShortcuts_AreIndependentOfSiblingPreferences() {
	user := suite.createUser("nav-shortcuts-siblings@example.com")

	layout := &authm.HomeLayout{
		Version:  authm.HomeLayoutVersion,
		Sections: []authm.HomeLayoutSection{{ID: authm.HomeSectionRadioShows, Visible: true}},
	}
	_, err := suite.userService.SetHomeLayout(user.ID, layout)
	suite.Require().NoError(err)
	suite.mustSet(user.ID, chosenNavShortcuts())

	profile, err := suite.userService.GetUserByID(user.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(profile.Preferences)
	suite.Require().NotNil(profile.Preferences.HomeLayout, "saving shortcuts must not clear the home layout")

	suite.Require().NoError(suite.userService.ClearHomeLayout(user.ID))
	suite.Require().NoError(suite.userService.SetShowReminders(user.ID, true))
	suite.assertStored(user.ID, chosenNavShortcuts())
}

// The document has to survive the path a client reads it by: the authenticated
// profile payload, where it rides as a raw JSONB column. After a reset the same
// path must report nothing.
func (suite *NavShortcutsIntegrationTestSuite) TestNavShortcuts_RideInTheProfilePayload() {
	user := suite.createUser("nav-shortcuts-profile@example.com")
	shortcuts := chosenNavShortcuts()
	suite.mustSet(user.ID, shortcuts)

	profile, err := suite.userService.GetUserByID(user.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(profile.Preferences)
	suite.Require().NotNil(profile.Preferences.NavShortcuts)

	var got authm.NavShortcuts
	suite.Require().NoError(json.Unmarshal(*profile.Preferences.NavShortcuts, &got))
	suite.Equal(*shortcuts, got)

	suite.Require().NoError(suite.userService.ClearNavShortcuts(user.ID))

	profile, err = suite.userService.GetUserByID(user.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(profile.Preferences)
	suite.Nil(profile.Preferences.NavShortcuts, "a reset must read back as no document")
}

func TestNavShortcutsIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(NavShortcutsIntegrationTestSuite))
}
