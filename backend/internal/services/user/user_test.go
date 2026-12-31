package user

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/markbates/goth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/testutil/signupconsent"
)

// =============================================================================
// UNIT TESTS (No Database Required)
// =============================================================================

// =============================================================================
// PURE LOGIC UNIT TESTS (No Database Required)
// =============================================================================

func TestHashPassword_Success(t *testing.T) {
	svc := &UserService{}
	hash, err := svc.HashPassword("mysecretpassword")
	assert.NoError(t, err)
	assert.NotEmpty(t, hash)
	assert.NotEqual(t, "mysecretpassword", hash)
	// bcrypt hashes start with $2a$ or $2b$
	assert.Contains(t, hash, "$2a$")
}

func TestVerifyPassword_Success(t *testing.T) {
	svc := &UserService{}
	hash, err := svc.HashPassword("correctpassword")
	assert.NoError(t, err)

	err = svc.VerifyPassword(hash, "correctpassword")
	assert.NoError(t, err)
}

func TestVerifyPassword_Wrong(t *testing.T) {
	svc := &UserService{}
	hash, err := svc.HashPassword("correctpassword")
	assert.NoError(t, err)

	err = svc.VerifyPassword(hash, "wrongpassword")
	assert.Error(t, err)
}

func TestIsAccountLocked_NotLocked(t *testing.T) {
	svc := &UserService{}
	user := &authm.User{LockedUntil: nil}
	assert.False(t, svc.IsAccountLocked(user))
}

func TestIsAccountLocked_Locked(t *testing.T) {
	svc := &UserService{}
	future := time.Now().Add(10 * time.Minute)
	user := &authm.User{LockedUntil: &future}
	assert.True(t, svc.IsAccountLocked(user))
}

func TestIsAccountLocked_Expired(t *testing.T) {
	svc := &UserService{}
	past := time.Now().Add(-10 * time.Minute)
	user := &authm.User{LockedUntil: &past}
	assert.False(t, svc.IsAccountLocked(user))
}

func TestGetLockTimeRemaining(t *testing.T) {
	svc := &UserService{}

	t.Run("nil LockedUntil", func(t *testing.T) {
		user := &authm.User{LockedUntil: nil}
		assert.Equal(t, time.Duration(0), svc.GetLockTimeRemaining(user))
	})

	t.Run("future lock", func(t *testing.T) {
		future := time.Now().Add(10 * time.Minute)
		user := &authm.User{LockedUntil: &future}
		remaining := svc.GetLockTimeRemaining(user)
		assert.True(t, remaining > 9*time.Minute)
		assert.True(t, remaining <= 10*time.Minute)
	})

	t.Run("expired lock", func(t *testing.T) {
		past := time.Now().Add(-10 * time.Minute)
		user := &authm.User{LockedUntil: &past}
		assert.Equal(t, time.Duration(0), svc.GetLockTimeRemaining(user))
	})
}

// =============================================================================
// ACCOUNT RECOVERY PURE LOGIC TESTS
// =============================================================================

func TestIsAccountRecoverable_Nil(t *testing.T) {
	svc := &UserService{}
	assert.False(t, svc.IsAccountRecoverable(nil))
}

func TestIsAccountRecoverable_Active(t *testing.T) {
	svc := &UserService{}
	user := &authm.User{IsActive: true}
	assert.False(t, svc.IsAccountRecoverable(user))
}

func TestIsAccountRecoverable_WithinGrace(t *testing.T) {
	svc := &UserService{}
	deletedAt := time.Now().Add(-5 * 24 * time.Hour) // 5 days ago
	user := &authm.User{IsActive: false, DeletedAt: &deletedAt}
	assert.True(t, svc.IsAccountRecoverable(user))
}

func TestIsAccountRecoverable_Expired(t *testing.T) {
	svc := &UserService{}
	deletedAt := time.Now().Add(-31 * 24 * time.Hour) // 31 days ago
	user := &authm.User{IsActive: false, DeletedAt: &deletedAt}
	assert.False(t, svc.IsAccountRecoverable(user))
}

func TestGetDaysUntilPermanentDeletion(t *testing.T) {
	svc := &UserService{}

	t.Run("nil user", func(t *testing.T) {
		assert.Equal(t, 0, svc.GetDaysUntilPermanentDeletion(nil))
	})

	t.Run("active user", func(t *testing.T) {
		user := &authm.User{IsActive: true}
		assert.Equal(t, 0, svc.GetDaysUntilPermanentDeletion(user))
	})

	t.Run("deleted 5 days ago", func(t *testing.T) {
		deletedAt := time.Now().Add(-5 * 24 * time.Hour)
		user := &authm.User{IsActive: false, DeletedAt: &deletedAt}
		days := svc.GetDaysUntilPermanentDeletion(user)
		// 30 - 5 = 25 days remaining (+ rounding up = 25 or 26)
		assert.True(t, days >= 24 && days <= 26, "expected ~25 days, got %d", days)
	})

	t.Run("deleted 31 days ago", func(t *testing.T) {
		deletedAt := time.Now().Add(-31 * 24 * time.Hour)
		user := &authm.User{IsActive: false, DeletedAt: &deletedAt}
		assert.Equal(t, 0, svc.GetDaysUntilPermanentDeletion(user))
	})

	t.Run("nil DeletedAt", func(t *testing.T) {
		user := &authm.User{IsActive: false, DeletedAt: nil}
		assert.Equal(t, 0, svc.GetDaysUntilPermanentDeletion(user))
	})
}

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

// UserServiceIntegrationTestSuite tests UserService with real PostgreSQL database
type UserServiceIntegrationTestSuite struct {
	suite.Suite
	testDB      *testutil.TestDatabase
	db          *gorm.DB
	userService *UserService
}

func (suite *UserServiceIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB

	// Create UserService
	suite.userService = NewUserService(suite.testDB.DB)
}

func (suite *UserServiceIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

// ---- Existing tests (GetUserByID, GetUserByEmail, UpdateUser, etc.) --------

// TestGetUserByID_Success tests successful user retrieval by ID
func (suite *UserServiceIntegrationTestSuite) TestGetUserByID_Success() {
	user := &authm.User{
		Email:         stringPtr("test@example.com"),
		FirstName:     stringPtr("Test"),
		LastName:      stringPtr("User"),
		AvatarURL:     stringPtr("https://example.com/avatar.jpg"),
		IsActive:      true,
		EmailVerified: true,
	}

	err := suite.db.Create(user).Error
	assert.NoError(suite.T(), err)
	assert.NotZero(suite.T(), user.ID)

	retrievedUser, err := suite.userService.GetUserByID(user.ID)

	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), retrievedUser)
	assert.Equal(suite.T(), user.ID, retrievedUser.ID)
	assert.Equal(suite.T(), *user.Email, *retrievedUser.Email)
	assert.Equal(suite.T(), *user.FirstName, *retrievedUser.FirstName)
	assert.Equal(suite.T(), *user.LastName, *retrievedUser.LastName)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByEmail_Success() {
	user := &authm.User{
		Email:         stringPtr("email@example.com"),
		FirstName:     stringPtr("Email"),
		LastName:      stringPtr("User"),
		AvatarURL:     stringPtr("https://example.com/avatar.jpg"),
		IsActive:      true,
		EmailVerified: true,
	}

	err := suite.db.Create(user).Error
	assert.NoError(suite.T(), err)
	assert.NotZero(suite.T(), user.ID)

	retrievedUser, err := suite.userService.GetUserByEmail(*user.Email)

	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), retrievedUser)
	assert.Equal(suite.T(), user.ID, retrievedUser.ID)
	assert.Equal(suite.T(), *user.Email, *retrievedUser.Email)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByEmail_NotFound() {
	retrievedUser, err := suite.userService.GetUserByEmail("nonexistent@example.com")

	assert.NoError(suite.T(), err)
	assert.Nil(suite.T(), retrievedUser)
}

func (suite *UserServiceIntegrationTestSuite) TestUpdateUser_Success() {
	user := &authm.User{
		Email:         stringPtr("update@example.com"),
		FirstName:     stringPtr("Original"),
		LastName:      stringPtr("Name"),
		AvatarURL:     stringPtr("https://example.com/avatar.jpg"),
		IsActive:      true,
		EmailVerified: true,
	}

	err := suite.db.Create(user).Error
	assert.NoError(suite.T(), err)
	assert.NotZero(suite.T(), user.ID)

	updates := map[string]any{
		"first_name": "Updated",
		"last_name":  "Name",
	}

	updatedUser, err := suite.userService.UpdateUser(user.ID, updates)

	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), updatedUser)
	assert.Equal(suite.T(), user.ID, updatedUser.ID)
	assert.Equal(suite.T(), "Updated", *updatedUser.FirstName)
	assert.Equal(suite.T(), "Name", *updatedUser.LastName)
}

func (suite *UserServiceIntegrationTestSuite) TestFindOrCreateUserWithConsent_NewUser() {
	gothUser := goth.User{
		UserID:    "new_user_123",
		Email:     "newuser@example.com",
		FirstName: "New",
		LastName:  "User",
		Name:      "New User",
		AvatarURL: "https://example.com/avatar.jpg",
		ExpiresAt: time.Now().Add(24 * time.Hour),
	}

	user, err := suite.userService.FindOrCreateUserWithConsent(gothUser, "google", signupconsent.CurrentOAuthSignupConsent())

	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), user)
	assert.NotZero(suite.T(), user.ID)
	assert.Equal(suite.T(), "newuser@example.com", *user.Email)
	assert.Equal(suite.T(), "New", *user.FirstName)
	assert.Equal(suite.T(), "User", *user.LastName)
	assert.True(suite.T(), user.IsActive)
	// This gothUser carries no RawData, so no provider vouched for the
	// address and the account it creates is unverified.
	assert.False(suite.T(), user.EmailVerified)

	var oauthCount int64
	err = suite.db.Model(&authm.OAuthAccount{}).Where("user_id = ? AND provider = ?", user.ID, "google").Count(&oauthCount).Error
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(1), oauthCount)

	var prefCount int64
	err = suite.db.Model(&authm.UserPreferences{}).Where("user_id = ?", user.ID).Count(&prefCount).Error
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(1), prefCount)
}

func (suite *UserServiceIntegrationTestSuite) TestFindOrCreateUserWithConsent_ExistingOAuthAccount() {
	user := &authm.User{
		Email:         stringPtr("existing@example.com"),
		FirstName:     stringPtr("Existing"),
		LastName:      stringPtr("User"),
		AvatarURL:     stringPtr("https://example.com/avatar.jpg"),
		IsActive:      true,
		EmailVerified: true,
	}

	err := suite.db.Create(user).Error
	assert.NoError(suite.T(), err)

	oauthAccount := &authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "github",
		ProviderUserID: "github_123",
		ProviderEmail:  stringPtr("existing@example.com"),
		ProviderName:   stringPtr("Existing User"),
	}

	err = suite.db.Create(oauthAccount).Error
	assert.NoError(suite.T(), err)

	gothUser := goth.User{
		UserID:    "github_123",
		Email:     "existing@example.com",
		FirstName: "Existing",
		LastName:  "User",
		Name:      "Existing User",
		AvatarURL: "https://example.com/avatar.jpg",
	}

	retrievedUser, err := suite.userService.FindOrCreateUserWithConsent(gothUser, "github", signupconsent.CurrentOAuthSignupConsent())

	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), retrievedUser)
	assert.Equal(suite.T(), user.ID, retrievedUser.ID)
	assert.Equal(suite.T(), *user.Email, *retrievedUser.Email)
}

// PSY-756: tier/edit notification preference setters. The opt-OUT defaults
// (column DEFAULT TRUE) make the "disable on a fresh prefs row" path the
// interesting one — GORM skips the false zero-value on Create, so the setter
// needs an explicit follow-up Update.

func (suite *UserServiceIntegrationTestSuite) TestSetNotifyOnTierNotifications_DisableCreatesRowAsFalse() {
	user := &authm.User{Email: stringPtr("tier-optout@example.com"), IsActive: true}
	suite.Require().NoError(suite.db.Create(user).Error)

	// No prefs row exists yet — disabling must create one with the flag false.
	suite.Require().NoError(suite.userService.SetNotifyOnTierNotifications(user.ID, false))

	var prefs authm.UserPreferences
	suite.Require().NoError(suite.db.Where("user_id = ?", user.ID).First(&prefs).Error)
	suite.False(prefs.NotifyOnTierNotifications, "fresh-row disable must persist as false despite the TRUE column default")
	// The other notification flags should be created at their TRUE defaults.
	suite.True(prefs.NotifyOnEditNotifications)
	suite.True(prefs.NotifyOnCommentSubscription)
}

// The comment and mention emails go to people without a preferences row too, so
// their unsubscribe links have to store a false on a row that is not there yet.
func (suite *UserServiceIntegrationTestSuite) TestCommentAndMentionOff_WithoutAPreferencesRow() {
	for name, tc := range map[string]struct {
		off  func(uint, bool) error
		want [2]bool // comment subscription, mention
	}{
		"comment": {suite.userService.SetNotifyOnCommentSubscription, [2]bool{false, true}},
		"mention": {suite.userService.SetNotifyOnMention, [2]bool{true, false}},
	} {
		user := &authm.User{Email: stringPtr(name + "-off-no-row@example.com"), IsActive: true}
		suite.Require().NoError(suite.db.Create(user).Error)

		suite.Require().NoError(tc.off(user.ID, false))

		var prefs authm.UserPreferences
		suite.Require().NoError(suite.db.Where("user_id = ?", user.ID).First(&prefs).Error)
		suite.Equal(tc.want, [2]bool{prefs.NotifyOnCommentSubscription, prefs.NotifyOnMention}, name)
	}
}

// The unsubscribe pages answer success for an account that no longer exists,
// and tell that case by this error.
func (suite *UserServiceIntegrationTestSuite) TestUnsubscribeSetters_NameAMissingAccount() {
	const gone = uint(4_000_000)
	for name, err := range map[string]error{
		"show reminders":        suite.userService.SetShowReminders(gone, false),
		"mention":               suite.userService.SetNotifyOnMention(gone, false),
		"comment":               suite.userService.SetNotifyOnCommentSubscription(gone, false),
		"collection digest":     suite.userService.SetNotifyOnCollectionDigest(gone, false),
		"scene digest":          suite.userService.SetNotifyOnSceneDigest(gone, false),
		"tier":                  suite.userService.SetNotifyOnTierNotifications(gone, false),
		"edit":                  suite.userService.SetNotifyOnEditNotifications(gone, false),
		"artist show alerts":    suite.userService.UnsubscribeArtistShowAlertEmails(gone),
		"artist release alerts": suite.userService.UnsubscribeArtistReleaseAlertEmails(gone),
	} {
		suite.True(shared.IsForeignKeyViolation(err), "%s: %v", name, err)
	}
}

func (suite *UserServiceIntegrationTestSuite) TestSetNotifyOnEditNotifications_ToggleExistingRow() {
	user := &authm.User{Email: stringPtr("edit-toggle@example.com"), IsActive: true}
	suite.Require().NoError(suite.db.Create(user).Error)

	// Enable on a fresh row (default is already TRUE, but exercise the path).
	suite.Require().NoError(suite.userService.SetNotifyOnEditNotifications(user.ID, true))
	var prefs authm.UserPreferences
	suite.Require().NoError(suite.db.Where("user_id = ?", user.ID).First(&prefs).Error)
	suite.True(prefs.NotifyOnEditNotifications)

	// Now disable on the existing row.
	suite.Require().NoError(suite.userService.SetNotifyOnEditNotifications(user.ID, false))
	suite.Require().NoError(suite.db.Where("user_id = ?", user.ID).First(&prefs).Error)
	suite.False(prefs.NotifyOnEditNotifications)
}

func TestUserService_SetNotifyOnTierNotifications_NilDB(t *testing.T) {
	svc := &UserService{}
	err := svc.SetNotifyOnTierNotifications(1, false)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "database not initialized")
}

func TestUserService_SetNotifyOnEditNotifications_NilDB(t *testing.T) {
	svc := &UserService{}
	err := svc.SetNotifyOnEditNotifications(1, false)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "database not initialized")
}

// Run the integration test suite
func TestUserServiceIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(UserServiceIntegrationTestSuite))
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByUsername_Success() {
	username := "testuser123"
	user := &authm.User{
		Email:    stringPtr("username@example.com"),
		Username: &username,
	}

	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	suite.Require().NotZero(user.ID)

	retrievedUser, err := suite.userService.GetUserByUsername(username)

	suite.Require().NoError(err)
	suite.Require().NotNil(retrievedUser)
	suite.Equal(user.ID, retrievedUser.ID)
	suite.Equal(*user.Email, *retrievedUser.Email)
	suite.Equal(*user.Username, *retrievedUser.Username)
	suite.NotZero(retrievedUser.CreatedAt)
	suite.NotZero(retrievedUser.UpdatedAt)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByUsername_NotFound() {
	retrievedUser, err := suite.userService.GetUserByUsername("nonexistent_username")

	suite.Require().NoError(err)
	suite.Require().Nil(retrievedUser)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByUsername_WithOAuthAccounts() {
	username := "oauthuser456"
	user := &authm.User{
		Email:    stringPtr("oauthuser@example.com"),
		Username: &username,
	}

	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	suite.Require().NotZero(user.ID)

	oauthAccount := &authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "google",
		ProviderUserID: "google_oauth_test_123",
		ProviderEmail:  stringPtr("oauthuser@example.com"),
		ProviderName:   stringPtr("OAuth Test User"),
	}

	err = suite.db.Create(oauthAccount).Error
	suite.Require().NoError(err)

	retrievedUser, err := suite.userService.GetUserByUsername(username)

	suite.Require().NoError(err)
	suite.Require().NotNil(retrievedUser)
	suite.Equal(user.ID, retrievedUser.ID)
	suite.Equal(*user.Email, *retrievedUser.Email)
	suite.Equal(*user.Username, *retrievedUser.Username)
	suite.Require().Len(retrievedUser.OAuthAccounts, 1)

	oauth := retrievedUser.OAuthAccounts[0]
	suite.Equal("google", oauth.Provider)
	suite.Equal("google_oauth_test_123", oauth.ProviderUserID)
	suite.Equal("oauthuser@example.com", *oauth.ProviderEmail)
	suite.Equal("OAuth Test User", *oauth.ProviderName)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByUsername_WithPreferences() {
	username := "prefuser789"
	user := &authm.User{
		Email:    stringPtr("prefuser@example.com"),
		Username: &username,
	}

	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	suite.Require().NotZero(user.ID)

	preferences := &authm.UserPreferences{
		UserID:                 user.ID,
		ShowReminders:          true,
		DefaultReplyPermission: "followers",
	}

	err = suite.db.Create(preferences).Error
	suite.Require().NoError(err)

	retrievedUser, err := suite.userService.GetUserByUsername(username)

	suite.Require().NoError(err)
	suite.Require().NotNil(retrievedUser)
	suite.Equal(user.ID, retrievedUser.ID)
	suite.Equal(*user.Email, *retrievedUser.Email)
	suite.Equal(*user.Username, *retrievedUser.Username)
	suite.Require().NotNil(retrievedUser.Preferences)

	prefs := retrievedUser.Preferences
	suite.Equal(user.ID, prefs.UserID)
	suite.True(prefs.ShowReminders)
	suite.Equal("followers", prefs.DefaultReplyPermission)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByUsername_WithOAuthAndPreferences() {
	username := "fulluser999"
	user := &authm.User{
		Email:    stringPtr("fulluser@example.com"),
		Username: &username,
	}

	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	suite.Require().NotZero(user.ID)

	oauthAccount := &authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "github",
		ProviderUserID: "github_full_test_456",
		ProviderEmail:  stringPtr("fulluser@example.com"),
		ProviderName:   stringPtr("Full Test User"),
	}

	err = suite.db.Create(oauthAccount).Error
	suite.Require().NoError(err)

	err = suite.db.Exec(`
		INSERT INTO user_preferences (user_id, show_reminders, default_reply_permission, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
	`, user.ID, true, "author_only").Error
	suite.Require().NoError(err)

	retrievedUser, err := suite.userService.GetUserByUsername(username)

	suite.Require().NoError(err)
	suite.Require().NotNil(retrievedUser)
	suite.Equal(user.ID, retrievedUser.ID)
	suite.Equal(*user.Email, *retrievedUser.Email)
	suite.Equal(*user.Username, *retrievedUser.Username)
	suite.Require().Len(retrievedUser.OAuthAccounts, 1)
	suite.Require().NotNil(retrievedUser.Preferences)

	oauth := retrievedUser.OAuthAccounts[0]
	suite.Equal("github", oauth.Provider)
	suite.Equal("github_full_test_456", oauth.ProviderUserID)

	prefs := retrievedUser.Preferences
	suite.Equal(user.ID, prefs.UserID)
	suite.True(prefs.ShowReminders)
	suite.Equal("author_only", prefs.DefaultReplyPermission)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByUsername_EmptyUsername() {
	retrievedUser, err := suite.userService.GetUserByUsername("")

	suite.Require().NoError(err)
	suite.Require().Nil(retrievedUser)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByUsername_SpecialCharacters() {
	username := "user-name_with.underscores+plus"
	user := &authm.User{
		Email:    stringPtr("special@example.com"),
		Username: &username,
	}

	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	suite.Require().NotZero(user.ID)

	retrievedUser, err := suite.userService.GetUserByUsername(username)

	suite.Require().NoError(err)
	suite.Require().NotNil(retrievedUser)
	suite.Equal(user.ID, retrievedUser.ID)
	suite.Equal(*user.Email, *retrievedUser.Email)
	suite.Equal(*user.Username, *retrievedUser.Username)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByUsername_VeryLongUsername() {
	username := "very_long_username_that_is_quite_lengthy_and_might_test_boundaries_123456789"
	user := &authm.User{
		Email:    stringPtr("longuser@example.com"),
		Username: &username,
	}

	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	suite.Require().NotZero(user.ID)

	retrievedUser, err := suite.userService.GetUserByUsername(username)

	suite.Require().NoError(err)
	suite.Require().NotNil(retrievedUser)
	suite.Equal(user.ID, retrievedUser.ID)
	suite.Equal(*user.Email, *retrievedUser.Email)
	suite.Equal(*user.Username, *retrievedUser.Username)
}

// =============================================================================
// NEW INTEGRATION TESTS: CreateUserWithPasswordWithLegal
// =============================================================================

func (suite *UserServiceIntegrationTestSuite) TestCreateUserWithPasswordWithLegal_Success() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"pwuser@example.com", "StrongPass123!", "Alice", "Smith", signupconsent.CurrentLegalAcceptance(),
	)

	suite.Require().NoError(err)
	suite.Require().NotNil(user)
	suite.NotZero(user.ID)
	suite.Equal("pwuser@example.com", *user.Email)
	suite.Equal("Alice", *user.FirstName)
	suite.Equal("Smith", *user.LastName)
	suite.True(user.IsActive)
	suite.False(user.EmailVerified) // password users need verification
	suite.NotNil(user.PasswordHash)
	suite.NotEqual("StrongPass123!", *user.PasswordHash) // hashed, not plaintext
	suite.NotNil(user.Preferences)
}

func (suite *UserServiceIntegrationTestSuite) TestCreateUserWithPasswordWithLegal_DuplicateEmail() {
	_, err := suite.userService.CreateUserWithPasswordWithLegal(
		"dupepw@example.com", "Pass123!", "First", "Last", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	// Try again with same email
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"dupepw@example.com", "Pass456!", "Other", "Name", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().Error(err)
	suite.Nil(user)

	// Verify it's the right error type
	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr))
	suite.Equal(apperrors.CodeUserExists, authErr.Code)
}

func (suite *UserServiceIntegrationTestSuite) TestCreateUserWithPasswordWithLegal_PreferencesCreated() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"prefcheck@example.com", "Pass123!", "Pref", "Check", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	var prefCount int64
	suite.db.Model(&authm.UserPreferences{}).Where("user_id = ?", user.ID).Count(&prefCount)
	suite.Equal(int64(1), prefCount)
}

func (suite *UserServiceIntegrationTestSuite) TestCreateUserWithPasswordWithLegal_PasswordHashed() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"hashcheck@example.com", "MyPassword99!", "Hash", "Check", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)
	suite.Require().NotNil(user.PasswordHash)

	// Verify bcrypt hash
	suite.Contains(*user.PasswordHash, "$2a$")

	// Verify the password can be verified
	err = suite.userService.VerifyPassword(*user.PasswordHash, "MyPassword99!")
	suite.NoError(err)
}

// =============================================================================
// NEW INTEGRATION TESTS: AuthenticateUserWithPassword
// =============================================================================

func (suite *UserServiceIntegrationTestSuite) TestAuthenticate_Success() {
	_, err := suite.userService.CreateUserWithPasswordWithLegal(
		"authsuccess@example.com", "CorrectPassword1!", "Auth", "Success", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	// Must set email_verified and is_active for auth to succeed
	suite.db.Model(&authm.User{}).Where("email = ?", "authsuccess@example.com").
		Update("email_verified", true)

	user, err := suite.userService.AuthenticateUserWithPassword(
		"authsuccess@example.com", "CorrectPassword1!",
	)

	suite.Require().NoError(err)
	suite.Require().NotNil(user)
	suite.Equal("authsuccess@example.com", *user.Email)
}

func (suite *UserServiceIntegrationTestSuite) TestAuthenticate_WrongPassword() {
	_, err := suite.userService.CreateUserWithPasswordWithLegal(
		"authwrong@example.com", "CorrectPassword1!", "Auth", "Wrong", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	user, err := suite.userService.AuthenticateUserWithPassword(
		"authwrong@example.com", "WrongPassword!",
	)

	suite.Require().Error(err)
	suite.Nil(user)
	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr))
	suite.Equal(apperrors.CodeInvalidCredentials, authErr.Code)

	// Verify failed attempts were incremented
	var dbUser authm.User
	suite.db.Where("email = ?", "authwrong@example.com").First(&dbUser)
	suite.Equal(1, dbUser.FailedLoginAttempts)
}

func (suite *UserServiceIntegrationTestSuite) TestAuthenticate_NonexistentEmail() {
	user, err := suite.userService.AuthenticateUserWithPassword(
		"doesnotexist@example.com", "SomePassword!",
	)

	suite.Require().Error(err)
	suite.Nil(user)
	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr))
	suite.Equal(apperrors.CodeInvalidCredentials, authErr.Code)
}

func (suite *UserServiceIntegrationTestSuite) TestAuthenticate_OAuthOnlyUser() {
	consent := signupconsent.CurrentOAuthSignupConsent()
	_, err := suite.userService.FindOrCreateUserWithConsent(goth.User{
		UserID:  "oauthonly_auth_google_123",
		Email:   "oauthonly-auth@example.com",
		RawData: map[string]any{"verified_email": true},
	}, "google", consent)
	suite.Require().NoError(err)

	user, err := suite.userService.AuthenticateUserWithPassword(
		"oauthonly-auth@example.com", "SomePassword!",
	)

	suite.Require().Error(err)
	suite.Nil(user)
	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr))
	suite.Equal(apperrors.CodeInvalidCredentials, authErr.Code)
}

// An empty hash is no password: sign-in refuses it the way it refuses a
// provider-only account, without counting a failed attempt against it.
func (suite *UserServiceIntegrationTestSuite) TestAuthenticate_EmptyHashIsNoPassword() {
	user := &authm.User{Email: stringPtr("emptyhash-auth@example.com"), PasswordHash: stringPtr(""), IsActive: true}
	suite.Require().NoError(suite.db.Create(user).Error)

	authed, err := suite.userService.AuthenticateUserWithPassword("emptyhash-auth@example.com", "SomePassword1!")

	suite.Nil(authed)
	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr), "got %v", err)
	suite.Equal(apperrors.CodeInvalidCredentials, authErr.Code)
	var dbUser authm.User
	suite.Require().NoError(suite.db.First(&dbUser, user.ID).Error)
	suite.Equal(0, dbUser.FailedLoginAttempts)
}

func (suite *UserServiceIntegrationTestSuite) TestAuthenticate_LockedAccount() {
	_, err := suite.userService.CreateUserWithPasswordWithLegal(
		"authlocked@example.com", "CorrectPassword1!", "Locked", "User", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	// Lock the account
	lockUntil := time.Now().Add(15 * time.Minute)
	suite.db.Model(&authm.User{}).Where("email = ?", "authlocked@example.com").
		Updates(map[string]interface{}{
			"locked_until":          lockUntil,
			"failed_login_attempts": 5,
		})

	user, err := suite.userService.AuthenticateUserWithPassword(
		"authlocked@example.com", "CorrectPassword1!",
	)

	suite.Require().Error(err)
	suite.Nil(user)
	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr))
	suite.Equal(apperrors.CodeAccountLocked, authErr.Code)
}

func (suite *UserServiceIntegrationTestSuite) TestAuthenticate_InactiveUser() {
	_, err := suite.userService.CreateUserWithPasswordWithLegal(
		"authinactive@example.com", "CorrectPassword1!", "Inactive", "User", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	// Soft-delete (is_active = false)
	suite.db.Model(&authm.User{}).Where("email = ?", "authinactive@example.com").
		Update("is_active", false)

	user, err := suite.userService.AuthenticateUserWithPassword(
		"authinactive@example.com", "CorrectPassword1!",
	)

	suite.Require().Error(err)
	suite.Nil(user)
	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr))
	suite.Equal(apperrors.CodeAccountInactive, authErr.Code)
}

// TestAuthenticateUserWithPassword_InactiveAccountReturnsTyped asserts the
// PSY-866 contract: a deactivated account (is_active = false) that passes the
// password check MUST surface a typed *apperrors.AuthError with
// CodeAccountInactive — NOT a bare fmt.Errorf. The typed error lets
// LoginHandler return HTTP 200 + ACCOUNT_INACTIVE instead of falling through
// the post-PSY-864 fail-closed outer fallback to a 5xx.
func (suite *UserServiceIntegrationTestSuite) TestAuthenticateUserWithPassword_InactiveAccountReturnsTyped() {
	_, err := suite.userService.CreateUserWithPasswordWithLegal(
		"inactive-typed@example.com", "CorrectPassword1!", "Inactive", "Typed", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	// Deactivate the account (is_active = false) AFTER creation so the
	// password verification still runs — exercising the !user.IsActive branch
	// that fires only once the credentials match.
	suite.db.Model(&authm.User{}).Where("email = ?", "inactive-typed@example.com").
		Update("is_active", false)

	user, err := suite.userService.AuthenticateUserWithPassword(
		"inactive-typed@example.com", "CorrectPassword1!",
	)

	suite.Require().Error(err)
	suite.Nil(user)

	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr),
		"expected *apperrors.AuthError, got %T", err)
	suite.Equal(apperrors.CodeAccountInactive, authErr.Code)
}

// TestAuthenticateUserWithPassword_IncrementErrorFailsClosed asserts the
// PSY-861 fail-closed contract: when the lockout-counter write fails on a
// wrong-password attempt, AuthenticateUserWithPassword MUST surface a
// CodeServiceUnavailable AuthError — NOT CodeInvalidCredentials. Falling
// through to ErrInvalidCredentials would mean the user got a free guess
// without the counter advancing, which under sustained DB stress would let
// an attacker brute-force without ever tripping lockout.
func (suite *UserServiceIntegrationTestSuite) TestAuthenticateUserWithPassword_IncrementErrorFailsClosed() {
	// Create a real user the auth flow can find + bcrypt-verify.
	_, err := suite.userService.CreateUserWithPasswordWithLegal(
		"failclosed@example.com", "CorrectPassword1!", "Fail", "Closed", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	// Build a separate UserService that shares the suite's DB (so
	// GetUserByEmail + VerifyPassword work) but routes IncrementFailedAttempts
	// through a hook that simulates a counter-write failure (transient DB
	// hiccup, deadlock, pool exhaustion, etc.). The hook fires only on the
	// password-mismatch branch we are exercising; the happy-path Increment
	// covered elsewhere in the suite remains untouched.
	failingSvc := &UserService{
		db: suite.db,
		incrementFailedAttemptsFn: func(uint) error {
			return errors.New("simulated db failure on increment")
		},
	}

	user, err := failingSvc.AuthenticateUserWithPassword(
		"failclosed@example.com", "WrongPassword!",
	)

	suite.Require().Error(err)
	suite.Nil(user)

	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr),
		"expected *apperrors.AuthError, got %T", err)
	suite.Equal(apperrors.CodeServiceUnavailable, authErr.Code,
		"fail-closed contract: must be SERVICE_UNAVAILABLE, NOT INVALID_CREDENTIALS")
	suite.NotEqual(apperrors.CodeInvalidCredentials, authErr.Code,
		"regression guard: falling back to INVALID_CREDENTIALS would hand an attacker a free guess")
}

// =============================================================================
// NEW INTEGRATION TESTS: Account Lockout
// =============================================================================

func (suite *UserServiceIntegrationTestSuite) TestResetFailedAttempts_Success() {
	lockUntil := time.Now().Add(15 * time.Minute)
	user := &authm.User{
		Email:               stringPtr("resetattempts@example.com"),
		IsActive:            true,
		FailedLoginAttempts: 3,
		LockedUntil:         &lockUntil,
	}
	suite.db.Create(user)

	err := suite.userService.ResetFailedAttempts(user.ID)
	suite.Require().NoError(err)

	var dbUser authm.User
	suite.db.First(&dbUser, user.ID)
	suite.Equal(0, dbUser.FailedLoginAttempts)
	suite.Nil(dbUser.LockedUntil)
}

// =============================================================================
// NEW INTEGRATION TESTS: Password & Email Management
// =============================================================================

func (suite *UserServiceIntegrationTestSuite) TestUpdatePassword_Success() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"updatepw@example.com", "OldPassword1!", "Update", "PW", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	err = suite.userService.UpdatePassword(user.ID, "OldPassword1!", "NewPassword2!")
	suite.Require().NoError(err)

	// Verify old password no longer works
	var dbUser authm.User
	suite.db.First(&dbUser, user.ID)
	suite.Error(suite.userService.VerifyPassword(*dbUser.PasswordHash, "OldPassword1!"))

	// Verify new password works
	suite.NoError(suite.userService.VerifyPassword(*dbUser.PasswordHash, "NewPassword2!"))
}

func (suite *UserServiceIntegrationTestSuite) TestUpdatePassword_WrongCurrent() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"updatepwwrong@example.com", "CorrectOld1!", "Wrong", "Current", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	err = suite.userService.UpdatePassword(user.ID, "WrongOld!", "NewPassword2!")
	suite.Require().Error(err)

	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr))
	suite.Equal(apperrors.CodeInvalidCredentials, authErr.Code)
}

// An empty hash is no password, so changing it answers NO_PASSWORD_SET, the
// same as an absent hash, rather than a wrong-current-password refusal.
func (suite *UserServiceIntegrationTestSuite) TestUpdatePassword_EmptyHashIsNoPasswordSet() {
	cases := map[string]*string{"absent": nil, "empty": stringPtr("")}
	for name, hash := range cases {
		user := &authm.User{Email: stringPtr("updatepw-nopw-" + name + "@example.com"), PasswordHash: hash, IsActive: true}
		suite.Require().NoError(suite.db.Create(user).Error)

		err := suite.userService.UpdatePassword(user.ID, "OldPassword1!", "NewPassword2!")

		var authErr *apperrors.AuthError
		suite.Require().True(errors.As(err, &authErr), "%s hash: got %v", name, err)
		suite.Equal(apperrors.CodeNoPasswordSet, authErr.Code, "%s hash", name)
	}
}

// A password cleared between the check and the write, as the mailbox proof
// of a pending provider link clears it, is not put back by a change that
// proved the old one.
func (suite *UserServiceIntegrationTestSuite) TestUpdatePassword_DoesNotRestoreAPasswordClearedMidRequest() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"updatepwcleared@example.com", "CorrectOld1!", "Cleared", "Mid", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	const hook = "test:clear_password_mid_update"
	suite.Require().NoError(suite.db.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			suite.Require().NoError(suite.db.Exec("UPDATE users SET password_hash = NULL WHERE id = ?", user.ID).Error)
		}
	}))
	defer func() { suite.Require().NoError(suite.db.Callback().Update().Remove(hook)) }()

	err = suite.userService.UpdatePassword(user.ID, "CorrectOld1!", "NewPassword2!")
	var authErr *apperrors.AuthError
	suite.Require().True(errors.As(err, &authErr), "got %v", err)
	suite.Equal(apperrors.CodeInvalidCredentials, authErr.Code)

	var dbUser authm.User
	suite.Require().NoError(suite.db.First(&dbUser, user.ID).Error)
	suite.Nil(dbUser.PasswordHash, "the cleared password stays cleared")
}

func (suite *UserServiceIntegrationTestSuite) TestSetEmailVerified_Success() {
	user := &authm.User{
		Email:         stringPtr("verifyemail@example.com"),
		IsActive:      true,
		EmailVerified: false,
	}
	suite.db.Create(user)

	changed, err := suite.userService.SetEmailVerified(user.ID, true)
	suite.Require().NoError(err)
	suite.True(changed)

	var dbUser authm.User
	suite.db.First(&dbUser, user.ID)
	suite.True(dbUser.EmailVerified)

	// Writing the value the account already has succeeds and changes nothing.
	changed, err = suite.userService.SetEmailVerified(user.ID, true)
	suite.Require().NoError(err)
	suite.False(changed)
}

func (suite *UserServiceIntegrationTestSuite) TestSetEmailVerified_UnknownAccount() {
	changed, err := suite.userService.SetEmailVerified(987654321, true)
	suite.Require().Error(err)
	suite.False(changed)
}

// =============================================================================
// NEW INTEGRATION TESTS: Account Deletion & Recovery
// =============================================================================

func (suite *UserServiceIntegrationTestSuite) TestSoftDeleteAccount_Success() {
	user := &authm.User{
		Email:    stringPtr("softdelete@example.com"),
		IsActive: true,
	}
	suite.db.Create(user)

	err := suite.userService.SoftDeleteAccount(user.ID, nil)
	suite.Require().NoError(err)

	var dbUser authm.User
	suite.db.First(&dbUser, user.ID)
	suite.False(dbUser.IsActive)
	suite.NotNil(dbUser.DeletedAt)
}

func (suite *UserServiceIntegrationTestSuite) TestSoftDeleteAccount_WithReason() {
	user := &authm.User{
		Email:    stringPtr("softdeletereason@example.com"),
		IsActive: true,
	}
	suite.db.Create(user)

	reason := "No longer using the service"
	err := suite.userService.SoftDeleteAccount(user.ID, &reason)
	suite.Require().NoError(err)

	var dbUser authm.User
	suite.db.First(&dbUser, user.ID)
	suite.False(dbUser.IsActive)
	suite.NotNil(dbUser.DeletedAt)
	suite.NotNil(dbUser.DeletionReason)
	suite.Equal("No longer using the service", *dbUser.DeletionReason)
}

// Closing the account sets sessions_valid_after to the closure's second, and
// restoring it keeps that value.
func (suite *UserServiceIntegrationTestSuite) TestSoftDeleteAccount_RevokesSessions() {
	user := suite.createLiveAccount("softdelete-revokes@example.com")

	before := time.Now().UTC().Truncate(time.Second)
	suite.Require().NoError(suite.userService.SoftDeleteAccount(user.ID, nil))

	closed := suite.reloadAccount(user.ID)
	suite.False(closed.IsActive)
	suite.Require().NotNil(closed.DeletedAt)
	suite.Require().NotNil(closed.SessionsValidAfter)
	suite.False(closed.SessionsValidAfter.Before(before), "the revocation is the closure's own second")
	suite.False(closed.SessionsValidAfter.After(closed.DeletedAt.Add(time.Second)))

	suite.Require().NoError(suite.userService.RestoreAccount(user.ID))
	restored := suite.reloadAccount(user.ID)
	suite.True(restored.IsActive)
	suite.Require().NotNil(restored.SessionsValidAfter)
	suite.True(restored.SessionsValidAfter.Equal(*closed.SessionsValidAfter), "restoring keeps the revocation")
}

// The closure and the revocation commit together: when the revocation's write
// fails, the account is left open, never closed with its sessions intact.
func (suite *UserServiceIntegrationTestSuite) TestSoftDeleteAccount_RevocationFailureLeavesTheAccountOpen() {
	user := suite.createLiveAccount("softdelete-atomic@example.com")
	suite.Require().NoError(suite.db.Exec(`
		CREATE FUNCTION refuse_session_revocation() RETURNS trigger AS $$
		BEGIN
			IF NEW.sessions_valid_after IS DISTINCT FROM OLD.sessions_valid_after THEN
				RAISE EXCEPTION 'session revocation refused';
			END IF;
			RETURN NEW;
		END $$ LANGUAGE plpgsql`).Error)
	suite.Require().NoError(suite.db.Exec(`
		CREATE TRIGGER refuse_session_revocation BEFORE UPDATE ON users
		FOR EACH ROW EXECUTE FUNCTION refuse_session_revocation()`).Error)
	suite.T().Cleanup(func() {
		suite.db.Exec(`DROP TRIGGER IF EXISTS refuse_session_revocation ON users`)
		suite.db.Exec(`DROP FUNCTION IF EXISTS refuse_session_revocation()`)
	})

	err := suite.userService.SoftDeleteAccount(user.ID, nil)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "session revocation refused")

	open := suite.reloadAccount(user.ID)
	suite.True(open.IsActive)
	suite.Nil(open.DeletedAt)
	suite.Nil(open.SessionsValidAfter)
}

func (suite *UserServiceIntegrationTestSuite) TestSoftDeleteAccount_NotFound() {
	err := suite.userService.SoftDeleteAccount(999999, nil)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "user not found")
}

func (suite *UserServiceIntegrationTestSuite) TestRestoreAccount_Success() {
	reason := "testing"
	user := &authm.User{
		Email:    stringPtr("restoreacct@example.com"),
		IsActive: true, // create as true first (GORM zero-value gotcha)
	}
	suite.Require().NoError(suite.db.Create(user).Error)
	suite.Require().NoError(suite.userService.SoftDeleteAccount(user.ID, &reason))

	err := suite.userService.RestoreAccount(user.ID)
	suite.Require().NoError(err)

	var dbUser authm.User
	suite.db.First(&dbUser, user.ID)
	suite.True(dbUser.IsActive)
	suite.Nil(dbUser.DeletedAt)
	suite.Nil(dbUser.DeletionReason)
}

func (suite *UserServiceIntegrationTestSuite) TestRestoreAccount_NotFound() {
	err := suite.userService.RestoreAccount(999998)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "user not found")
}

func (suite *UserServiceIntegrationTestSuite) TestGetExpiredDeletedAccounts() {
	// Create an expired deleted account (31 days ago)
	expiredTime := time.Now().Add(-31 * 24 * time.Hour)
	expiredUser := &authm.User{
		Email:    stringPtr("expired-del@example.com"),
		IsActive: true,
	}
	suite.db.Create(expiredUser)
	suite.db.Model(&authm.User{}).Where("id = ?", expiredUser.ID).
		Updates(map[string]interface{}{
			"is_active":  false,
			"deleted_at": expiredTime,
		})

	// Create a recent deleted account (5 days ago)
	recentTime := time.Now().Add(-5 * 24 * time.Hour)
	recentUser := &authm.User{
		Email:    stringPtr("recent-del@example.com"),
		IsActive: true,
	}
	suite.db.Create(recentUser)
	suite.db.Model(&authm.User{}).Where("id = ?", recentUser.ID).
		Updates(map[string]interface{}{
			"is_active":  false,
			"deleted_at": recentTime,
		})

	accounts, err := suite.userService.GetExpiredDeletedAccounts()
	suite.Require().NoError(err)

	// Should contain the expired one
	foundExpired := false
	foundRecent := false
	for _, u := range accounts {
		if u.ID == expiredUser.ID {
			foundExpired = true
		}
		if u.ID == recentUser.ID {
			foundRecent = true
		}
	}
	suite.True(foundExpired, "expired account should be returned")
	suite.False(foundRecent, "recent account should NOT be returned")
}

func (suite *UserServiceIntegrationTestSuite) TestGetDeletionSummary_Success() {
	// Create user
	user := &authm.User{
		Email:    stringPtr("delsummary@example.com"),
		IsActive: true,
	}
	suite.Require().NoError(suite.db.Create(user).Error)

	// Create shows submitted by this user (raw SQL to avoid GORM model column mismatches)
	var show1ID, show2ID uint
	suite.Require().NoError(suite.db.Raw(
		`INSERT INTO shows (title, event_date, submitted_by, created_at, updated_at) VALUES (?, NOW() + interval '1 day', ?, NOW(), NOW()) RETURNING id`,
		"Summary Show 1", user.ID).Scan(&show1ID).Error)
	suite.Require().NoError(suite.db.Raw(
		`INSERT INTO shows (title, event_date, submitted_by, created_at, updated_at) VALUES (?, NOW() + interval '2 days', ?, NOW(), NOW()) RETURNING id`,
		"Summary Show 2", user.ID).Scan(&show2ID).Error)

	// Create saved show (as bookmark)
	suite.Require().NoError(suite.db.Create(&engagementm.UserBookmark{
		UserID:     user.ID,
		EntityType: engagementm.BookmarkEntityShow,
		EntityID:   show1ID,
		Action:     engagementm.BookmarkActionSave,
		CreatedAt:  time.Now(),
	}).Error)

	releaseSlug := "deletion-summary-release"
	release := &catalogm.Release{
		Title: "Deletion Summary Release", Slug: &releaseSlug,
		ReleaseType: catalogm.ReleaseTypeLP,
	}
	suite.Require().NoError(suite.db.Create(release).Error)
	suite.Require().NoError(suite.db.Create(&engagementm.UserBookmark{
		UserID: user.ID, EntityType: engagementm.BookmarkEntityRelease,
		EntityID: release.ID, Action: engagementm.BookmarkActionReleaseSave,
		CreatedAt: time.Now(),
	}).Error)

	// Create a passkey (raw SQL to avoid GORM column name mismatch on aaguid)
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO webauthn_credentials (user_id, credential_id, public_key, display_name, created_at, updated_at)
		VALUES (?, E'\\x637265642D73756D6D6172792D31', E'\\x7075626B65792D73756D6D6172792D31', 'My Key', NOW(), NOW())`,
		user.ID).Error)

	summary, err := suite.userService.GetDeletionSummary(user.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(summary)
	suite.Equal(int64(2), summary.ShowsCount)
	suite.Equal(int64(1), summary.SavedShowsCount)
	suite.Equal(int64(1), summary.SavedReleasesCount)
	suite.Equal(int64(1), summary.PasskeysCount)
}

func (suite *UserServiceIntegrationTestSuite) TestPermanentlyDeleteUser() {
	// Create user with related data
	user := &authm.User{
		Email:    stringPtr("permdelete@example.com"),
		IsActive: true,
	}
	suite.Require().NoError(suite.db.Create(user).Error)

	// Create preferences
	suite.Require().NoError(suite.db.Create(&authm.UserPreferences{UserID: user.ID}).Error)

	// Create OAuth account
	suite.Require().NoError(suite.db.Create(&authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "google",
		ProviderUserID: "perm_del_google_123",
		ProviderEmail:  stringPtr("permdelete@example.com"),
	}).Error)

	// Create a show submitted by this user (raw SQL)
	var showID uint
	suite.Require().NoError(suite.db.Raw(
		`INSERT INTO shows (title, event_date, submitted_by, created_at, updated_at) VALUES (?, NOW() + interval '1 day', ?, NOW(), NOW()) RETURNING id`,
		"Perm Delete Show", user.ID).Scan(&showID).Error)

	// Create saved show (as bookmark)
	suite.Require().NoError(suite.db.Create(&engagementm.UserBookmark{
		UserID:     user.ID,
		EntityType: engagementm.BookmarkEntityShow,
		EntityID:   showID,
		Action:     engagementm.BookmarkActionSave,
		CreatedAt:  time.Now(),
	}).Error)

	// Create favorite venue (raw SQL for venue insert, then bookmark)
	var venueID uint
	suite.Require().NoError(suite.db.Raw(
		`INSERT INTO venues (name, city, state, created_at, updated_at) VALUES (?, ?, ?, NOW(), NOW()) RETURNING id`,
		"Del Venue", "Nashville", "TN").Scan(&venueID).Error)
	suite.Require().NoError(suite.db.Create(&engagementm.UserBookmark{
		UserID:     user.ID,
		EntityType: engagementm.BookmarkEntityVenue,
		EntityID:   venueID,
		Action:     engagementm.BookmarkActionFollow,
		CreatedAt:  time.Now(),
	}).Error)

	// Create passkey (raw SQL)
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO webauthn_credentials (user_id, credential_id, public_key, display_name, created_at, updated_at)
		VALUES (?, E'\\x637265642D7065726D64656C6574652D31', E'\\x7075626B65792D7065726D64656C6574652D31', 'Del Key', NOW(), NOW())`,
		user.ID).Error)

	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO user_active_days (user_id, day) VALUES (?, '2026-12-22'), (?, '2026-12-23')`,
		user.ID, user.ID).Error)

	suite.purge(suite.db, user.ID)

	var activeDays int64
	suite.Require().NoError(suite.db.Raw(`SELECT COUNT(*) FROM user_active_days WHERE user_id = ?`, user.ID).Scan(&activeDays).Error)
	suite.Zero(activeDays, "the account's active days go with it")

	// Verify user is gone
	var count int64
	suite.db.Model(&authm.User{}).Where("id = ?", user.ID).Count(&count)
	suite.Equal(int64(0), count)

	// Verify cascaded data is gone
	suite.db.Model(&authm.OAuthAccount{}).Where("user_id = ?", user.ID).Count(&count)
	suite.Equal(int64(0), count)

	suite.db.Model(&authm.UserPreferences{}).Where("user_id = ?", user.ID).Count(&count)
	suite.Equal(int64(0), count)

	suite.db.Model(&engagementm.UserBookmark{}).Where("user_id = ?", user.ID).Count(&count)
	suite.Equal(int64(0), count)

	var passkeyCount int64
	suite.db.Raw(`SELECT COUNT(*) FROM webauthn_credentials WHERE user_id = ?`, user.ID).Scan(&passkeyCount)
	suite.Equal(int64(0), passkeyCount)

	// Verify show still exists but submitted_by is nullified
	var submittedBy *uint
	suite.db.Raw(`SELECT submitted_by FROM shows WHERE id = ?`, showID).Scan(&submittedBy)
	suite.Nil(submittedBy)
}

// =============================================================================
// NEW INTEGRATION TESTS: Data Export
// =============================================================================

func (suite *UserServiceIntegrationTestSuite) TestExportUserData_Success() {
	// Create user with password
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"exportuser@example.com", "ExportPass1!", "Export", "User", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	// Add OAuth account
	suite.Require().NoError(suite.db.Create(&authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "google",
		ProviderUserID: "export_google_123",
		ProviderEmail:  stringPtr("exportuser@example.com"),
		ProviderName:   stringPtr("Export User"),
	}).Error)

	// Create a show submitted by this user (raw SQL)
	var showID uint
	suite.Require().NoError(suite.db.Raw(
		`INSERT INTO shows (title, event_date, submitted_by, created_at, updated_at) VALUES (?, NOW() + interval '1 day', ?, NOW(), NOW()) RETURNING id`,
		"Export Show", user.ID).Scan(&showID).Error)

	// Save the show (as bookmark)
	suite.Require().NoError(suite.db.Create(&engagementm.UserBookmark{
		UserID:     user.ID,
		EntityType: engagementm.BookmarkEntityShow,
		EntityID:   showID,
		Action:     engagementm.BookmarkActionSave,
		CreatedAt:  time.Now(),
	}).Error)

	// Save a release through the underlying compatibility action.
	releaseSlug := "export-release"
	releaseYear := 2026
	release := &catalogm.Release{
		Title: "Export Release", Slug: &releaseSlug,
		ReleaseType: catalogm.ReleaseTypeLP, ReleaseYear: &releaseYear,
	}
	suite.Require().NoError(suite.db.Create(release).Error)
	suite.Require().NoError(suite.db.Create(&engagementm.UserBookmark{
		UserID: user.ID, EntityType: engagementm.BookmarkEntityRelease,
		EntityID: release.ID, Action: engagementm.BookmarkActionReleaseSave,
		CreatedAt: time.Now(),
	}).Error)

	// Create a passkey (raw SQL to avoid GORM column name mismatch on aaguid)
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO webauthn_credentials (user_id, credential_id, public_key, display_name, created_at, updated_at)
		VALUES (?, E'\\x637265642D6578706F72742D31', E'\\x7075626B65792D6578706F72742D31', 'Export Key', NOW(), NOW())`,
		user.ID).Error)

	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO user_active_days (user_id, day) VALUES (?, '2026-12-23'), (?, '2026-12-01')`,
		user.ID, user.ID).Error)

	export, err := suite.userService.ExportUserData(user.ID)
	suite.Require().NoError(err)
	suite.Equal([]string{"2026-12-01", "2026-12-23"}, export.ActiveDays)
	suite.Require().NotNil(export)

	// Verify profile
	suite.Equal(user.ID, export.Profile.ID)
	suite.Equal("exportuser@example.com", *export.Profile.Email)
	suite.Equal("Export", *export.Profile.FirstName)

	// Verify export version
	suite.Equal("1.0", export.ExportVersion)

	// Verify OAuth (without tokens)
	suite.Require().Len(export.OAuthAccounts, 1)
	suite.Equal("google", export.OAuthAccounts[0].Provider)
	suite.Equal("exportuser@example.com", *export.OAuthAccounts[0].ProviderEmail)

	// Verify passkeys
	suite.Require().Len(export.Passkeys, 1)
	suite.Equal("Export Key", export.Passkeys[0].DisplayName)

	// Verify submitted shows
	suite.Require().Len(export.SubmittedShows, 1)
	suite.Equal("Export Show", export.SubmittedShows[0].Title)

	// Verify saved shows
	suite.Require().Len(export.SavedShows, 1)
	suite.Equal(showID, export.SavedShows[0].ShowID)

	// Verify saved releases are portable too.
	suite.Require().Len(export.SavedReleases, 1)
	suite.Equal(release.ID, export.SavedReleases[0].ReleaseID)
	suite.Equal("Export Release", export.SavedReleases[0].Title)
	suite.Equal("lp", export.SavedReleases[0].ReleaseType)
}

func (suite *UserServiceIntegrationTestSuite) TestExportUserDataJSON() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"exportjson@example.com", "ExportPass1!", "JSON", "Export", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	jsonBytes, err := suite.userService.ExportUserDataJSON(user.ID)
	suite.Require().NoError(err)
	suite.NotEmpty(jsonBytes)

	// Verify it's valid JSON
	var parsed map[string]interface{}
	err = json.Unmarshal(jsonBytes, &parsed)
	suite.Require().NoError(err)

	// Verify required fields exist
	suite.Contains(parsed, "export_version")
	suite.Equal("1.0", parsed["export_version"])
	suite.Contains(parsed, "profile")
	suite.Contains(parsed, "exported_at")

	// The account has a user_preferences row, and none of the dropped
	// preference keys appear anywhere in the export.
	var prefsRows int64
	suite.Require().NoError(suite.db.Model(&authm.UserPreferences{}).
		Where("user_id = ?", user.ID).Count(&prefsRows).Error)
	suite.Require().Equal(int64(1), prefsRows)
	for _, key := range []string{"notification_email", "notification_push", "theme", "timezone", "language"} {
		suite.NotContains(string(jsonBytes), `"`+key+`"`)
	}
}

// The export carries the stored date of birth as its calendar date and the
// age attestation instant, and names both as null for an account that has
// neither.
func (suite *UserServiceIntegrationTestSuite) TestExportUserDataJSON_DateOfBirth() {
	withDOB, err := suite.userService.CreateUserWithPasswordWithLegal(
		"export-dob@example.com", "ExportPass1!", "Dob", "Export", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)
	attestedAt := time.Date(2026, time.October, 24, 18, 30, 15, 0, time.UTC)
	suite.Require().NoError(suite.db.Exec(
		`UPDATE users SET date_of_birth = '1990-12-31', age_attested_at = ? WHERE id = ?`,
		attestedAt, withDOB.ID).Error)

	// An acceptance that records an age but no date, as an account created
	// before the sign-up paths asked for one does.
	attestedOnly := signupconsent.CurrentLegalAcceptance()
	attestedOnly.DateOfBirth = nil
	withoutDOB, err := suite.userService.CreateUserWithPasswordWithLegal(
		"export-no-dob@example.com", "ExportPass1!", "NoDob", "Export", attestedOnly,
	)
	suite.Require().NoError(err)

	profileOf := func(userID uint) map[string]any {
		jsonBytes, err := suite.userService.ExportUserDataJSON(userID)
		suite.Require().NoError(err)
		var parsed struct {
			Profile map[string]any `json:"profile"`
		}
		suite.Require().NoError(json.Unmarshal(jsonBytes, &parsed))
		return parsed.Profile
	}

	profile := profileOf(withDOB.ID)
	suite.Equal("1990-12-31", profile["date_of_birth"])
	attested, ok := profile["age_attested_at"].(string)
	suite.Require().True(ok, "age_attested_at = %#v, want an RFC 3339 string", profile["age_attested_at"])
	parsedAt, err := time.Parse(time.RFC3339, attested)
	suite.Require().NoError(err)
	suite.True(parsedAt.Equal(attestedAt), "age_attested_at = %s, want %s", parsedAt, attestedAt)

	profile = profileOf(withoutDOB.ID)
	for _, key := range []string{"date_of_birth", "age_attested_at"} {
		value, present := profile[key]
		suite.True(present, "%s is missing from the export", key)
		suite.Nil(value, "%s = %#v, want null", key, value)
	}
}

// =============================================================================
// NEW INTEGRATION TESTS: OAuth Management
// =============================================================================

func (suite *UserServiceIntegrationTestSuite) TestGetOAuthAccounts_Success() {
	user := &authm.User{
		Email:    stringPtr("getoauth@example.com"),
		IsActive: true,
	}
	suite.db.Create(user)

	suite.db.Create(&authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "google",
		ProviderUserID: "get_oauth_google_123",
		ProviderEmail:  stringPtr("getoauth@example.com"),
	})
	suite.db.Create(&authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "github",
		ProviderUserID: "get_oauth_github_456",
		ProviderEmail:  stringPtr("getoauth@example.com"),
	})

	accounts, err := suite.userService.GetOAuthAccounts(user.ID)
	suite.Require().NoError(err)
	suite.Require().Len(accounts, 2)
}

func (suite *UserServiceIntegrationTestSuite) TestCanUnlinkOAuthAccount_HasPassword() {
	// Create user with password + OAuth
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"canunlink-pw@example.com", "Pass123!", "Can", "Unlink", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	suite.db.Create(&authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "google",
		ProviderUserID: "canunlink_google_123",
		ProviderEmail:  stringPtr("canunlink-pw@example.com"),
	})

	canUnlink, reason, err := suite.userService.CanUnlinkOAuthAccount(user.ID, "google")
	suite.Require().NoError(err)
	suite.True(canUnlink)
	suite.Empty(reason)
}

func (suite *UserServiceIntegrationTestSuite) TestCanUnlinkOAuthAccount_OnlyAuth() {
	// No password; the one OAuth account is the only sign-in method.
	consent := signupconsent.CurrentOAuthSignupConsent()
	user, err := suite.userService.FindOrCreateUserWithConsent(goth.User{
		UserID:  "canunlink_only_google_123",
		Email:   "canunlink-only@example.com",
		RawData: map[string]any{"verified_email": true},
	}, "google", consent)
	suite.Require().NoError(err)

	canUnlink, reason, err := suite.userService.CanUnlinkOAuthAccount(user.ID, "google")
	suite.Require().NoError(err)
	suite.False(canUnlink)
	suite.Contains(reason, "only sign-in method")
}

func (suite *UserServiceIntegrationTestSuite) TestUnlinkOAuthAccount_Success() {
	// Create user with password + two OAuth accounts
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"unlinktest@example.com", "Pass123!", "Unlink", "Test", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	suite.db.Create(&authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "google",
		ProviderUserID: "unlink_google_123",
		ProviderEmail:  stringPtr("unlinktest@example.com"),
	})
	suite.db.Create(&authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "github",
		ProviderUserID: "unlink_github_456",
		ProviderEmail:  stringPtr("unlinktest@example.com"),
	})

	err = suite.userService.UnlinkOAuthAccount(user.ID, "google")
	suite.Require().NoError(err)

	// Verify only github remains
	accounts, err := suite.userService.GetOAuthAccounts(user.ID)
	suite.Require().NoError(err)
	suite.Require().Len(accounts, 1)
	suite.Equal("github", accounts[0].Provider)
}

// =============================================================================
// NEW INTEGRATION TESTS: GetUserByEmailIncludingDeleted
// =============================================================================

func (suite *UserServiceIntegrationTestSuite) TestGetUserByEmailIncludingDeleted_Active() {
	user := &authm.User{
		Email:    stringPtr("incldeleted-active@example.com"),
		IsActive: true,
	}
	suite.db.Create(user)

	found, err := suite.userService.GetUserByEmailIncludingDeleted("incldeleted-active@example.com")
	suite.Require().NoError(err)
	suite.Require().NotNil(found)
	suite.Equal(user.ID, found.ID)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByEmailIncludingDeleted_Deleted() {
	user := &authm.User{
		Email:    stringPtr("incldeleted-gone@example.com"),
		IsActive: true,
	}
	suite.Require().NoError(suite.db.Create(user).Error)
	suite.Require().NoError(suite.userService.SoftDeleteAccount(user.ID, nil))

	found, err := suite.userService.GetUserByEmailIncludingDeleted("incldeleted-gone@example.com")
	suite.Require().NoError(err)
	suite.Require().NotNil(found)
	suite.Equal(user.ID, found.ID)
	suite.False(found.IsActive)
}

func (suite *UserServiceIntegrationTestSuite) TestGetUserByEmailIncludingDeleted_NotFound() {
	found, err := suite.userService.GetUserByEmailIncludingDeleted("nope-incldeleted@example.com")
	suite.Require().NoError(err)
	suite.Nil(found)
}

// =============================================================================
// NEW INTEGRATION TESTS: ListUsers Admin
// =============================================================================

func (suite *UserServiceIntegrationTestSuite) TestListUsers_Success() {
	// Create 3 users with unique prefix for search isolation
	for i := 1; i <= 3; i++ {
		suite.db.Create(&authm.User{
			Email:    stringPtr(fmt.Sprintf("listuser%d@listtest.example.com", i)),
			IsActive: true,
		})
	}

	users, total, err := suite.userService.ListUsers(100, 0, contracts.AdminUserFilters{
		Search: "listtest.example.com",
	})
	suite.Require().NoError(err)
	suite.GreaterOrEqual(total, int64(3))
	suite.GreaterOrEqual(len(users), 3)
}

func (suite *UserServiceIntegrationTestSuite) TestListUsers_TiedRowsPageByID() {
	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var want []uint
	for i := 0; i < 5; i++ {
		u := authm.User{
			Email:     stringPtr(fmt.Sprintf("tied%d@tiedlist.example.com", i)),
			IsActive:  true,
			CreatedAt: createdAt,
		}
		suite.Require().NoError(suite.db.Create(&u).Error)
		want = append([]uint{u.ID}, want...)
	}

	var got []uint
	for offset := 0; offset < 6; offset += 2 {
		page, total, err := suite.userService.ListUsers(2, offset, contracts.AdminUserFilters{Search: "tiedlist.example.com"})
		suite.Require().NoError(err)
		suite.Equal(int64(5), total)
		for _, u := range page {
			got = append(got, u.ID)
		}
	}
	suite.Equal(want, got)
}

func (suite *UserServiceIntegrationTestSuite) TestListUsers_WithSearch() {
	suite.db.Create(&authm.User{
		Email:    stringPtr("searchmatch@uniquesearch.example.com"),
		IsActive: true,
	})
	suite.db.Create(&authm.User{
		Email:    stringPtr("nomatch@other.example.com"),
		IsActive: true,
	})

	users, total, err := suite.userService.ListUsers(100, 0, contracts.AdminUserFilters{
		Search: "uniquesearch",
	})
	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(users, 1)
	suite.Equal("searchmatch@uniquesearch.example.com", *users[0].Email)
}

func (suite *UserServiceIntegrationTestSuite) TestListUsers_WithAuthMethods() {
	// Create user with password + OAuth
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"listauth@authmethods.example.com", "Pass123!", "List", "Auth", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	suite.db.Create(&authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "google",
		ProviderUserID: "listauth_google_123",
		ProviderEmail:  stringPtr("listauth@authmethods.example.com"),
	})

	users, _, err := suite.userService.ListUsers(100, 0, contracts.AdminUserFilters{
		Search: "authmethods.example.com",
	})
	suite.Require().NoError(err)
	suite.Require().Len(users, 1)

	authMethods := users[0].AuthMethods
	suite.Contains(authMethods, "password")
	suite.Contains(authMethods, "google")
}

// =============================================================================
// HELPER FUNCTIONS
// =============================================================================

// Note: stringPtr helper function is defined in auth_test.go

// =============================================================================
// PSY-296: SetDefaultReplyPermission
// =============================================================================

func TestUserService_SetDefaultReplyPermission_NilDB(t *testing.T) {
	s := &UserService{db: nil}
	err := s.SetDefaultReplyPermission(1, "anyone")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "database not initialized")
}

func TestUserService_SetDefaultReplyPermission_InvalidValue(t *testing.T) {
	s := &UserService{db: &gorm.DB{}}
	err := s.SetDefaultReplyPermission(1, "banana")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid reply_permission")
	// PSY-792: the invalid value surfaces as a typed AuthError so the handler
	// discriminates on the code rather than the message string.
	var authErr *apperrors.AuthError
	if assert.ErrorAs(t, err, &authErr) {
		assert.Equal(t, apperrors.CodeInvalidReplyPermission, authErr.Code)
	}
}

func (suite *UserServiceIntegrationTestSuite) TestSetDefaultReplyPermission_CreatesRowWhenMissing() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"rp-prefs-create@example.com", "Pass123!", "RP", "Prefs", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	// No preferences row yet — call should upsert.
	err = suite.userService.SetDefaultReplyPermission(user.ID, "followers")
	suite.Require().NoError(err)

	var prefs authm.UserPreferences
	err = suite.db.Where("user_id = ?", user.ID).First(&prefs).Error
	suite.Require().NoError(err)
	suite.Equal("followers", prefs.DefaultReplyPermission)
}

func (suite *UserServiceIntegrationTestSuite) TestSetDefaultReplyPermission_UpdatesExisting() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"rp-prefs-update@example.com", "Pass123!", "RP", "Prefs", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	// CreateUserWithPasswordWithLegal auto-creates a preferences row. Set it once to
	// establish a baseline, then update.
	suite.Require().NoError(suite.userService.SetDefaultReplyPermission(user.ID, "followers"))
	suite.Require().NoError(suite.userService.SetDefaultReplyPermission(user.ID, "author_only"))

	var reload authm.UserPreferences
	suite.Require().NoError(suite.db.Where("user_id = ?", user.ID).First(&reload).Error)
	suite.Equal("author_only", reload.DefaultReplyPermission)
}

func (suite *UserServiceIntegrationTestSuite) TestSetChartDefaults_SaveAndClear() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"chart-defaults@example.com", "Pass123!", "Chart", "Defaults", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	scene := "38060"
	suite.Require().NoError(suite.userService.SetChartDefaults(user.ID, &authm.ChartDefaults{
		Window: "month",
		Scene:  &scene,
	}))

	var prefs authm.UserPreferences
	suite.Require().NoError(suite.db.Where("user_id = ?", user.ID).First(&prefs).Error)
	suite.Require().NotNil(prefs.ChartDefaults)

	var saved authm.ChartDefaults
	suite.Require().NoError(json.Unmarshal(*prefs.ChartDefaults, &saved))
	suite.Equal("month", saved.Window)
	suite.Require().NotNil(saved.Scene)
	suite.Equal("38060", *saved.Scene)

	suite.Require().NoError(suite.userService.SetChartDefaults(user.ID, nil))
	suite.Require().NoError(suite.db.Where("user_id = ?", user.ID).First(&prefs).Error)
	suite.Nil(prefs.ChartDefaults)
}

func (suite *UserServiceIntegrationTestSuite) TestSetChartDefaults_RejectsInvalidWindow() {
	user, err := suite.userService.CreateUserWithPasswordWithLegal(
		"chart-defaults-bad@example.com", "Pass123!", "Chart", "Bad", signupconsent.CurrentLegalAcceptance(),
	)
	suite.Require().NoError(err)

	err = suite.userService.SetChartDefaults(user.ID, &authm.ChartDefaults{Window: "year"})
	suite.Require().Error(err)
	suite.Contains(err.Error(), "invalid chart window")
}
