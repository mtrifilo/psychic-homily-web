package auth

import (
	"fmt"
	"time"

	"github.com/markbates/goth"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
)

// nilDBUserService simulates a UserService with no database connection.
// All methods return "database not initialized" — matching the real
// UserService behaviour when constructed with a nil *gorm.DB.
type nilDBUserService struct{}

func (n *nilDBUserService) ListUsers(limit, offset int, filters contracts.AdminUserFilters) ([]*contracts.AdminUserResponse, int64, error) {
	return nil, 0, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) FindOrCreateUserWithConsent(gothUser goth.User, provider string, consent *contracts.OAuthSignupConsent) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) FindOrCreateUserFromOAuthIdentity(identity contracts.OAuthIdentity, consent *contracts.OAuthSignupConsent, displayName *string) (*authm.User, bool, error) {
	return nil, false, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) LinkOAuthAccountToUser(userID uint, sessionsValidAfter *time.Time, gothUser goth.User, provider string) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) AuthenticateUserWithPassword(email, password string) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) CreateUserWithPasswordWithLegal(email, password, firstName, lastName string, acceptance contracts.LegalAcceptance) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetUserByID(userID uint) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetUserByEmail(email string) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetUserByUsername(username string) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetUserByUsernameIncludingClosed(username string) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) UpdateUser(userID uint, updates map[string]any) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) HashPassword(password string) (string, error) {
	return "", fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) VerifyPassword(hashedPassword, password string) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) IsAccountLocked(user *authm.User) bool { return false }

func (n *nilDBUserService) GetLockTimeRemaining(user *authm.User) time.Duration { return 0 }

func (n *nilDBUserService) IncrementFailedAttempts(userID uint) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) ResetFailedAttempts(userID uint) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) UpdatePassword(userID uint, currentPassword, newPassword string) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetPassword(userID uint, newPassword string, sessionsValidAfter *time.Time) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetEmailVerified(userID uint, verified bool) (bool, error) {
	return false, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetDeletionSummary(userID uint) (*contracts.DeletionSummary, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SoftDeleteAccount(userID uint, reason *string) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SoftDeletePasswordlessAccount(userID uint, reason *string, sessionsValidAfter *time.Time) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) ExportUserData(userID uint) (*contracts.UserDataExport, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) ExportUserDataJSON(userID uint) ([]byte, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetOAuthAccounts(userID uint) ([]authm.OAuthAccount, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetUserByEmailIncludingDeleted(email string) (*authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) IsAccountRecoverable(user *authm.User) bool { return false }

func (n *nilDBUserService) GetDaysUntilPermanentDeletion(user *authm.User) int { return 0 }

func (n *nilDBUserService) RestoreAccount(userID uint) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetExpiredDeletedAccounts() ([]authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) PermanentlyDeleteUser(userID uint) (bool, error) {
	return false, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) CanUnlinkOAuthAccount(userID uint, provider string) (bool, string, error) {
	return false, "", fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) UnlinkOAuthAccount(userID uint, provider string) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetFavoriteCities(userID uint) ([]authm.FavoriteCity, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetFavoriteCities(userID uint, cities []authm.FavoriteCity) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetChartDefaults(userID uint, defaults *authm.ChartDefaults) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetHomeLayout(
	userID uint,
	layout *authm.HomeLayout,
) (*authm.HomeLayout, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) ClearHomeLayout(userID uint) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetNavShortcuts(
	userID uint,
	shortcuts *authm.NavShortcuts,
) (*authm.NavShortcuts, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) ClearNavShortcuts(userID uint) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) DismissFirstSaveHint(userID uint) (time.Time, error) {
	return time.Time{}, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetNameplatePreferences(
	userID uint,
	update authm.NameplatePreferencesUpdate,
) (authm.NameplatePreferences, error) {
	return authm.NameplatePreferences{}, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetShowReminders(userID uint, enabled bool) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetDefaultReplyPermission(userID uint, permission string) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetNotifyOnCommentSubscription(userID uint, enabled bool) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetNotifyOnMention(userID uint, enabled bool) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetNotifyOnSceneDigest(userID uint, enabled bool) error {
	return nil
}

func (n *nilDBUserService) SetNotifyOnCollectionDigest(userID uint, enabled bool) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetNotifyOnTierNotifications(userID uint, enabled bool) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetNotifyOnEditNotifications(userID uint, enabled bool) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) GetAlertPreferences(userID uint) (*authm.AlertPreferences, error) {
	return nil, fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetHomeMetro(userID uint, metro *string) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) SetAccountAlertDefaults(userID uint, update authm.AccountAlertDefaultsUpdate) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) UnsubscribeArtistShowAlertEmails(userID uint) error {
	return fmt.Errorf("database not initialized")
}

func (n *nilDBUserService) UnsubscribeArtistReleaseAlertEmails(userID uint) error {
	return fmt.Errorf("database not initialized")
}

// newNilDBUserService returns a UserServiceInterface that returns
// "database not initialized" for every DB-dependent method.
func newNilDBUserService() contracts.UserServiceInterface {
	return &nilDBUserService{}
}

// stringPtr returns a pointer to a string. Test helper.
func stringPtr(s string) *string {
	return &s
}

// stubUserService answers GetUserByID with a fixed active account and defers
// everything else to nilDBUserService. It exists so ValidateSession, which
// loads the principal, can be exercised without a database.
type stubUserService struct {
	nilDBUserService
	user *authm.User
}

func (s *stubUserService) GetUserByID(userID uint) (*authm.User, error) {
	if s.user == nil || s.user.ID != userID {
		return nil, fmt.Errorf("user not found")
	}
	return s.user, nil
}

func newStubUserService(user *authm.User) contracts.UserServiceInterface {
	return &stubUserService{user: user}
}
