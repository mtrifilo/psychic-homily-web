package contracts

import (
	"time"

	"github.com/markbates/goth"

	authm "psychic-homily-backend/internal/models/auth"
)

// ──────────────────────────────────────────────
// User types
// ──────────────────────────────────────────────

// AdminUserFilters contains filter criteria for listing users
type AdminUserFilters struct {
	Search string // ILIKE match on email or username
}

// UserSubmissionStats contains show submission counts by status
type UserSubmissionStats struct {
	Approved int64 `json:"approved"`
	Pending  int64 `json:"pending"`
	Rejected int64 `json:"rejected"`
	Total    int64 `json:"total"`
}

// AdminUserResponse is the response type for the admin user list
type AdminUserResponse struct {
	ID              uint                `json:"id"`
	Email           *string             `json:"email"`
	Username        *string             `json:"username"`
	DisplayName     *string             `json:"display_name"`
	FirstName       *string             `json:"first_name"`
	LastName        *string             `json:"last_name"`
	AvatarURL       *string             `json:"avatar_url"`
	IsActive        bool                `json:"is_active"`
	IsAdmin         bool                `json:"is_admin"`
	EmailVerified   bool                `json:"email_verified"`
	AuthMethods     []string            `json:"auth_methods"`
	SubmissionStats UserSubmissionStats `json:"submission_stats"`
	CreatedAt       time.Time           `json:"created_at"`
	DeletedAt       *time.Time          `json:"deleted_at,omitempty"`
}

// DeletionSummary contains counts of data that will be affected by account deletion
type DeletionSummary struct {
	ShowsCount         int64 `json:"shows_count"`
	SavedShowsCount    int64 `json:"saved_shows_count"`
	SavedReleasesCount int64 `json:"saved_releases_count"`
	PasskeysCount      int64 `json:"passkeys_count"`
	// CommentsCount is how many of the account's comments a signed-out visitor
	// can read. Field notes are not in it.
	CommentsCount int64 `json:"comments_count"`
	// HasEdits is whether the account has a revision, or an edit it submitted
	// that is approved or still waiting for review. A rejected one changed
	// nothing on the site.
	HasEdits bool `json:"has_edits"`
}

// UserDataExport represents all user data in a portable format (GDPR compliance)
type UserDataExport struct {
	ExportedAt     time.Time             `json:"exported_at"`
	ExportVersion  string                `json:"export_version"`
	Profile        UserProfileExport     `json:"profile"`
	OAuthAccounts  []OAuthAccountExport  `json:"oauth_accounts,omitempty"`
	Passkeys       []PasskeyExport       `json:"passkeys,omitempty"`
	SavedShows     []SavedShowExport     `json:"saved_shows,omitempty"`
	SavedReleases  []SavedReleaseExport  `json:"saved_releases,omitempty"`
	SubmittedShows []SubmittedShowExport `json:"submitted_shows,omitempty"`
	// ActiveDays is every UTC calendar day the account was recorded as visiting,
	// "YYYY-MM-DD", oldest first.
	ActiveDays []string `json:"active_days,omitempty"`
}

// UserProfileExport contains user profile data for export
type UserProfileExport struct {
	ID            uint    `json:"id"`
	Email         *string `json:"email"`
	Username      *string `json:"username,omitempty"`
	FirstName     *string `json:"first_name,omitempty"`
	LastName      *string `json:"last_name,omitempty"`
	AvatarURL     *string `json:"avatar_url,omitempty"`
	Bio           *string `json:"bio,omitempty"`
	EmailVerified bool    `json:"email_verified"`
	// DateOfBirth is the calendar date given at sign-up, "YYYY-MM-DD", and
	// AgeAttestedAt is when the age computed from it was attested; both are
	// null for an account created without one.
	DateOfBirth   *string    `json:"date_of_birth"`
	AgeAttestedAt *time.Time `json:"age_attested_at"`
	CreatedAt     time.Time  `json:"account_created_at"`
	UpdatedAt     time.Time  `json:"last_updated_at"`
}

// OAuthAccountExport contains OAuth account data for export (no tokens)
type OAuthAccountExport struct {
	Provider      string    `json:"provider"`
	ProviderEmail *string   `json:"provider_email,omitempty"`
	ProviderName  *string   `json:"provider_name,omitempty"`
	LinkedAt      time.Time `json:"linked_at"`
}

// PasskeyExport contains passkey metadata for export (no keys)
type PasskeyExport struct {
	DisplayName    string     `json:"display_name"`
	CreatedAt      time.Time  `json:"created_at"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	BackupEligible bool       `json:"backup_eligible"`
	BackupState    bool       `json:"backup_state"`
}

// SavedShowExport contains saved show data for export
type SavedShowExport struct {
	ShowID    uint      `json:"show_id"`
	Title     string    `json:"title"`
	EventDate time.Time `json:"event_date"`
	Venue     *string   `json:"venue,omitempty"`
	City      *string   `json:"city,omitempty"`
	SavedAt   time.Time `json:"saved_at"`
}

// SavedReleaseExport contains saved release data for export.
type SavedReleaseExport struct {
	ReleaseID   uint      `json:"release_id"`
	Title       string    `json:"title"`
	ReleaseType string    `json:"release_type"`
	ReleaseYear *int      `json:"release_year,omitempty"`
	SavedAt     time.Time `json:"saved_at"`
}

// SubmittedShowExport contains submitted show data for export
type SubmittedShowExport struct {
	ShowID      uint      `json:"show_id"`
	Title       string    `json:"title"`
	EventDate   time.Time `json:"event_date"`
	Status      string    `json:"status"`
	SubmittedAt time.Time `json:"submitted_at"`
	Venue       *string   `json:"venue,omitempty"`
	City        *string   `json:"city,omitempty"`
	Artists     []string  `json:"artists,omitempty"`
}

// ──────────────────────────────────────────────
// Contributor Profile types
// ──────────────────────────────────────────────

// PrivacyLevel represents the visibility level for a profile field.
type PrivacyLevel string

const (
	PrivacyVisible   PrivacyLevel = "visible"
	PrivacyCountOnly PrivacyLevel = "count_only"
	PrivacyHidden    PrivacyLevel = "hidden"
)

// PrivacySettings represents the granular privacy configuration for a user profile.
type PrivacySettings struct {
	Contributions   PrivacyLevel `json:"contributions"`
	SavedShows      PrivacyLevel `json:"saved_shows"`
	Following       PrivacyLevel `json:"following"`
	Collections     PrivacyLevel `json:"collections"`
	LastActive      PrivacyLevel `json:"last_active"`
	ProfileSections PrivacyLevel `json:"profile_sections"`
}

// DefaultPrivacySettings returns the default privacy configuration.
//
// Following defaults to visible (2026-06-09 product decision): the
// content-first profile leads with what a user follows, so the default exposes
// it. SavedShows stays hidden — a saved show is a private watchlist entry, not
// an identity surface. Only the per-show save COUNT is public, and that is an
// aggregate that never names who saved.
func DefaultPrivacySettings() PrivacySettings {
	return PrivacySettings{
		Contributions:   PrivacyVisible,
		SavedShows:      PrivacyHidden,
		Following:       PrivacyVisible,
		Collections:     PrivacyVisible,
		LastActive:      PrivacyVisible,
		ProfileSections: PrivacyVisible,
	}
}

// ContributionStats represents aggregated contribution counts.
type ContributionStats struct {
	// Content creation
	ShowsSubmitted        int64 `json:"shows_submitted"`
	VenuesSubmitted       int64 `json:"venues_submitted"`
	VenueEditsSubmitted   int64 `json:"venue_edits_submitted"`
	ReleasesCreated       int64 `json:"releases_created"`
	LabelsCreated         int64 `json:"labels_created"`
	FestivalsCreated      int64 `json:"festivals_created"`
	ArtistsEdited         int64 `json:"artists_edited"`
	RevisionsMade         int64 `json:"revisions_made"`
	PendingEditsSubmitted int64 `json:"pending_edits_submitted"`

	// Community participation
	TagVotesCast            int64 `json:"tag_votes_cast"`
	RelationshipVotesCast   int64 `json:"relationship_votes_cast"`
	RequestVotesCast        int64 `json:"request_votes_cast"`
	CollectionItemsAdded    int64 `json:"collection_items_added"`
	CollectionSubscriptions int64 `json:"collection_subscriptions"`

	// Reports
	ReportsFiled int64 `json:"reports_filed"`
	// ReportsResolved is always 0: profiles leave out decisions on reports. The
	// field stays because the frontend reads it and hides a 0, not an absence.
	ReportsResolved int64 `json:"reports_resolved"`

	// Social
	FollowersCount int64 `json:"followers_count"`
	FollowingCount int64 `json:"following_count"`

	// Moderation
	ModerationActions int64 `json:"moderation_actions"`

	// Computed
	ApprovalRate       *float64 `json:"approval_rate,omitempty"`
	TotalContributions int64    `json:"total_contributions"`
}

// PublicProfileResponse is the response for the public profile endpoint.
type PublicProfileResponse struct {
	Username string `json:"username"`
	// Bio is the raw markdown source, preserved for edit-form round-tripping.
	Bio *string `json:"bio,omitempty"`
	// BioHTML is Bio rendered to sanitized HTML (goldmark + bluemonday), mirroring
	// profile-section content. Read this for display; keep Bio for editing.
	// Omitted when Bio is empty.
	BioHTML           string                    `json:"bio_html,omitempty"`
	AvatarURL         *string                   `json:"avatar_url,omitempty"`
	DisplayName       *string                   `json:"display_name,omitempty"`
	FirstName         *string                   `json:"first_name,omitempty"`
	Location          *string                   `json:"location,omitempty"` // Free-text "City, state" (PSY-1416)
	ProfileVisibility string                    `json:"profile_visibility"`
	UserTier          string                    `json:"user_tier"`
	PrivacySettings   *PrivacySettings          `json:"privacy_settings,omitempty"`
	JoinedAt          time.Time                 `json:"joined_at"`
	LastActive        *time.Time                `json:"last_active,omitempty"`
	Stats             *ContributionStats        `json:"stats,omitempty"`
	StatsCount        *int64                    `json:"stats_count,omitempty"`
	Sections          []*ProfileSectionResponse `json:"sections,omitempty"`
}

// ProfileSectionResponse represents a profile section in API responses.
type ProfileSectionResponse struct {
	ID    uint   `json:"id"`
	Title string `json:"title"`
	// Content is the raw markdown source, preserved for edit-form round-tripping.
	Content string `json:"content"`
	// ContentHTML is Content rendered to sanitized HTML (goldmark + bluemonday),
	// mirroring tag/collection descriptions (PSY-747). Read this for display;
	// keep Content for editing. Omitted when Content is empty.
	ContentHTML string    `json:"content_html,omitempty"`
	Position    int       `json:"position"`
	IsVisible   bool      `json:"is_visible"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ActivityDay represents a single day's contribution count for the activity heatmap.
type ActivityDay struct {
	Date  string `json:"date"` // "2026-03-31"
	Count int    `json:"count"`
}

// ActivityHeatmapResponse contains daily contribution counts for the activity heatmap.
type ActivityHeatmapResponse struct {
	Days []ActivityDay `json:"days"`
}

// PercentileRanking represents a user's ranking in a single contribution dimension.
type PercentileRanking struct {
	Dimension  string `json:"dimension"`
	Label      string `json:"label"`
	Percentile int    `json:"percentile"`
	Value      int64  `json:"value"`
}

// PercentileRankings contains all dimension rankings and a weighted overall score.
type PercentileRankings struct {
	Rankings     []PercentileRanking `json:"rankings"`
	OverallScore int                 `json:"overall_score"`
}

// ──────────────────────────────────────────────
// Leaderboard types
// ──────────────────────────────────────────────

// LeaderboardEntry represents a single ranked user in the leaderboard.
type LeaderboardEntry struct {
	Rank      int     `json:"rank"`
	UserID    uint    `json:"user_id"`
	Username  string  `json:"username"`
	AvatarURL *string `json:"avatar_url,omitempty"`
	UserTier  string  `json:"user_tier"`
	Count     int64   `json:"count"`
}

// ContributionEntry represents a single contribution in the history.
type ContributionEntry struct {
	ID         uint                   `json:"id"`
	Action     string                 `json:"action"`
	EntityType string                 `json:"entity_type"`
	EntityID   uint                   `json:"entity_id"`
	EntityName string                 `json:"entity_name,omitempty"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
	CreatedAt  time.Time              `json:"created_at"`
	Source     string                 `json:"source"`
}

// ──────────────────────────────────────────────
// User Service Interface
// ──────────────────────────────────────────────

// UserServiceInterface defines the contract for user operations.
type UserServiceInterface interface {
	ListUsers(limit, offset int, filters AdminUserFilters) ([]*AdminUserResponse, int64, error)
	// FindOrCreateUserWithConsent refuses with a typed AuthError carrying
	// CodeOAuthLinkRefused when the provider's address already belongs to an
	// account the identity is not attached to, with CodeAccountRecoverable
	// instead when that account is recoverable, its address is verified and
	// the provider vouches for the address, and with CodeTermsAcceptanceRequired or
	// CodeAgeConfirmationRequired when it would create an account without
	// consent. It refuses with CodeValidationFailed, before any query, an
	// email claim Postgres rejects as text. It creates the account with
	// email_verified set to what the provider asserted, so an unvouched
	// address produces an unverified account.
	//
	// With a nil consent, an identity that would need an account created is
	// refused with *OAuthSignupRequiredError, which unwraps to the
	// CodeTermsAcceptanceRequired AuthError. The CodeOAuthLinkRefused refusal
	// arrives as *OAuthLinkRequiredError, which unwraps to it, when the
	// provider verified the address and is the authority for it
	// (OAuthIdentity.EmailAuthoritative), and the account holding it may sign
	// in and either holds no identity from the provider or has an address it
	// never verified (authm.User.EmailVerified false).
	//
	// It does not report whether it created the account; a caller that
	// announces new accounts uses FindOrCreateUserFromOAuthIdentity.
	FindOrCreateUserWithConsent(gothUser goth.User, provider string, consent *OAuthSignupConsent) (*authm.User, error)
	// FindOrCreateUserFromOAuthIdentity is FindOrCreateUserWithConsent for an
	// identity already read from a provider, with the same refusals. An
	// account it creates records consent, its date of birth included. A nil
	// displayName names the account by the provider's first and last names;
	// a non-blank one is its display name; a blank one gives it no name.
	// The bool is true only when this call created the account, and false
	// when identity was already attached to it. An error after the insert
	// (reloading the account) returns false with the error, and the account
	// stays.
	FindOrCreateUserFromOAuthIdentity(identity OAuthIdentity, consent *OAuthSignupConsent, displayName *string) (*authm.User, bool, error)
	// LinkOAuthAccountToUser attaches a provider identity to an already
	// authenticated account, ignoring the provider's address.
	// sessionsValidAfter is the revocation stamp of the session that
	// authenticated it (the SessionsValidAfter its validation loaded). Refuses
	// with shared.LockSessionAccount's refusals when the account may not sign
	// in or that session has been revoked since, with a typed AuthError
	// carrying CodeEmailVerificationRequired when the account may not connect
	// a provider (authm.User.MayConnectProvider: it has an address it has not
	// verified), and with one carrying CodeOAuthIdentityInUse or
	// CodeOAuthProviderAlreadyLinked rather than retargeting an existing link.
	LinkOAuthAccountToUser(userID uint, sessionsValidAfter *time.Time, gothUser goth.User, provider string) (*authm.User, error)
	// AuthenticateUserWithPassword refuses a correct password for an account
	// that may not sign in with a typed AuthError carrying
	// CodeAccountRecoverable while the account is recoverable and
	// CodeAccountInactive otherwise.
	AuthenticateUserWithPassword(email, password string) (*authm.User, error)
	// CreateUserWithPasswordWithLegal refuses an acceptance that names no terms
	// version with a typed AuthError carrying CodeTermsAcceptanceRequired.
	CreateUserWithPasswordWithLegal(email, password, firstName, lastName string, acceptance LegalAcceptance) (*authm.User, error)
	GetUserByID(userID uint) (*authm.User, error)
	// GetUserByEmail also finds a deactivated or soft-deleted holder of the
	// address; the caller judges a closed account itself.
	GetUserByEmail(email string) (*authm.User, error)
	// GetUserByUsername finds only a live account (authm.User.CanSignIn); a
	// closed holder of the username is not found.
	GetUserByUsername(username string) (*authm.User, error)
	// GetUserByUsernameIncludingClosed also finds a deactivated or
	// soft-deleted holder of the username.
	GetUserByUsernameIncludingClosed(username string) (*authm.User, error)
	UpdateUser(userID uint, updates map[string]any) (*authm.User, error)
	HashPassword(password string) (string, error)
	VerifyPassword(hashedPassword, password string) error
	IsAccountLocked(user *authm.User) bool
	GetLockTimeRemaining(user *authm.User) time.Duration
	IncrementFailedAttempts(userID uint) error
	ResetFailedAttempts(userID uint) error
	UpdatePassword(userID uint, currentPassword, newPassword string) error
	// SetPassword gives an account that has no password (authm.User.HasPassword
	// false) its first one, hashed from newPassword, which the caller has
	// already validated. sessionsValidAfter is the revocation stamp of the
	// session asking, as for LinkOAuthAccountToUser. Refuses with
	// shared.CheckSessionAccount's refusals when the account may not sign in or
	// that session has been revoked, and with a typed AuthError carrying
	// CodePasswordAlreadySet when the account holds a password, including one
	// a concurrent call set first, and with CodeValidationFailed for a password
	// too long to hash (over 72 bytes). Revokes no session.
	SetPassword(userID uint, newPassword string, sessionsValidAfter *time.Time) error
	// SetEmailVerified writes the account's email_verified. changed is true
	// only for the call that changed the stored value, so of any number of
	// concurrent calls that verify one account exactly one gets true.
	SetEmailVerified(userID uint, verified bool) (changed bool, err error)
	GetDeletionSummary(userID uint) (*DeletionSummary, error)
	// SoftDeleteAccount closes the account and revokes its sessions. The caller
	// has confirmed the deletion with the account's password.
	SoftDeleteAccount(userID uint, reason *string) error
	// SoftDeletePasswordlessAccount is SoftDeleteAccount for an account that
	// has no password (authm.User.HasPassword false), confirmed by the
	// caller's session. sessionsValidAfter is that session's revocation stamp,
	// as for LinkOAuthAccountToUser. Closes nothing and refuses with
	// shared.CheckSessionAccount's refusals when the account may not sign in or
	// that session has been revoked, and with apperrors.ErrPasswordRequired
	// (CodeValidationFailed) when the account holds a password.
	SoftDeletePasswordlessAccount(userID uint, reason *string, sessionsValidAfter *time.Time) error
	ExportUserData(userID uint) (*UserDataExport, error)
	ExportUserDataJSON(userID uint) ([]byte, error)
	GetOAuthAccounts(userID uint) ([]authm.OAuthAccount, error)
	// GetUserByEmailIncludingDeleted answers exactly as GetUserByEmail does.
	GetUserByEmailIncludingDeleted(email string) (*authm.User, error)
	IsAccountRecoverable(user *authm.User) bool
	GetDaysUntilPermanentDeletion(user *authm.User) int
	RestoreAccount(userID uint) error
	GetExpiredDeletedAccounts() ([]authm.User, error)
	// PermanentlyDeleteUser reports false, with no error, when the account is
	// no longer one GetExpiredDeletedAccounts would list.
	PermanentlyDeleteUser(userID uint) (bool, error)
	CanUnlinkOAuthAccount(userID uint, provider string) (bool, string, error)
	UnlinkOAuthAccount(userID uint, provider string) error
	GetFavoriteCities(userID uint) ([]authm.FavoriteCity, error)
	SetFavoriteCities(userID uint, cities []authm.FavoriteCity) error
	// PSY-1423: persist /charts window + scene defaults (nil clears).
	SetChartDefaults(userID uint, defaults *authm.ChartDefaults) error
	// Signed-in home section order + visibility. SetHomeLayout REPLACES the
	// stored document and returns it; ClearHomeLayout resets to NULL, which is
	// the shipped default layout. A rejection from SetHomeLayout wraps
	// authm.ErrInvalidHomeLayout.
	SetHomeLayout(userID uint, layout *authm.HomeLayout) (*authm.HomeLayout, error)
	ClearHomeLayout(userID uint) error
	// The person's chosen bottom bar tabs and top bar links. SetNavShortcuts
	// REPLACES the stored document and returns it; ClearNavShortcuts resets to
	// NULL, which is both bars at their shipped defaults. A rejection from
	// SetNavShortcuts wraps authm.ErrInvalidNavShortcuts.
	SetNavShortcuts(userID uint, shortcuts *authm.NavShortcuts) (*authm.NavShortcuts, error)
	ClearNavShortcuts(userID uint) error
	// DismissFirstSaveHint stamps the one-time first-save hint as done (it is
	// called when the hint is first shown, and when it is closed) and returns
	// the stored time. A repeat call keeps the first time.
	DismissFirstSaveHint(userID uint) (time.Time, error)
	// SetNameplatePreferences writes the nameplate preferences the update names,
	// leaving the other as stored, and returns both as stored. An update that
	// names neither is an error, unlike SetAccountAlertDefaults' no-op: there is
	// no stored state to return without a read, and the handler refuses an
	// empty body before calling, so reaching here with one is a caller defect.
	SetNameplatePreferences(userID uint, update authm.NameplatePreferencesUpdate) (authm.NameplatePreferences, error)
	SetShowReminders(userID uint, enabled bool) error
	// PSY-296: default reply permission applied to new top-level comments.
	SetDefaultReplyPermission(userID uint, permission string) error
	// PSY-289: comment + mention notification preference toggles.
	SetNotifyOnCommentSubscription(userID uint, enabled bool) error
	SetNotifyOnMention(userID uint, enabled bool) error
	// PSY-350: collection digest preference toggle (weekly cadence; opt-IN).
	SetNotifyOnCollectionDigest(userID uint, enabled bool) error
	// PSY-1342: weekly scene-digest preference toggle (opt-IN).
	SetNotifyOnSceneDigest(userID uint, enabled bool) error
	// Per-category tier-change + edit-review email toggles (opt-OUT).
	SetNotifyOnTierNotifications(userID uint, enabled bool) error
	SetNotifyOnEditNotifications(userID uint, enabled bool) error
	// PSY-1907: home area + account-level alert matrix. GetAlertPreferences
	// returns the matrix RESOLVED (shipped defaults under the user's stored
	// overrides); SetAccountAlertDefaults is a partial merge, so an unset
	// channel keeps inheriting rather than being pinned.
	GetAlertPreferences(userID uint) (*authm.AlertPreferences, error)
	SetHomeMetro(userID uint, metro *string) error
	SetAccountAlertDefaults(userID uint, update authm.AccountAlertDefaultsUpdate) error
	// PSY-1896: what the RFC 8058 one-click link on an artist new-show alert
	// email calls. Clears the account email default AND every explicit
	// per-follow email override, because either one alone keeps the mail
	// flowing. Leaves the in-app channel alone.
	UnsubscribeArtistShowAlertEmails(userID uint) error
	// UnsubscribeArtistReleaseAlertEmails does the same for the weekly
	// new-release roundup. A separate method and scope because it writes a
	// different alert_defaults key; folding them together would make one
	// unsubscribe silence a stream the reader did not refuse.
	UnsubscribeArtistReleaseAlertEmails(userID uint) error
}

// ──────────────────────────────────────────────
// Contributor Profile Service Interface
// ──────────────────────────────────────────────

// ContributorProfileServiceInterface defines the contract for contributor profile operations.
type ContributorProfileServiceInterface interface {
	// The four reads that publish a user's catalogue work take the caller they
	// are answered for, and narrow every show-derived row and count to what that
	// caller may see (PSY-1939). ShowViewer{} is the anonymous tier; see
	// contracts/show_visibility.go.
	//
	// The viewer is not an optimisation. These numbers are public, and an
	// unfiltered one differenced against a filtered sibling is a count of a
	// user's edits and submissions on hidden shows.
	GetPublicProfile(username string, viewer ShowViewer) (*PublicProfileResponse, error)
	GetOwnProfile(viewer ShowViewer) (*PublicProfileResponse, error)
	GetContributionStats(userID uint, viewer ShowViewer) (*ContributionStats, error)
	GetContributionHistory(userID uint, limit, offset int, entityType string, viewer ShowViewer) ([]*ContributionEntry, int64, error)
	UpdatePrivacySettings(userID uint, settings PrivacySettings) (*PrivacySettings, error)
	GetUserSections(userID uint) ([]*ProfileSectionResponse, error)
	GetOwnSections(userID uint) ([]*ProfileSectionResponse, error)
	CreateSection(userID uint, title string, content string, position int) (*ProfileSectionResponse, error)
	UpdateSection(userID uint, sectionID uint, updates map[string]interface{}) (*ProfileSectionResponse, error)
	DeleteSection(userID uint, sectionID uint) error
	GetActivityHeatmap(userID uint, viewer ShowViewer) (*ActivityHeatmapResponse, error)
	// GetPercentileRankings takes no viewer: a percentile is a position in one
	// shared cohort, so it reads the public tier for everybody, the same tier
	// the leaderboard it ranks against reads.
	GetPercentileRankings(userID uint) (*PercentileRankings, error)
}

// ──────────────────────────────────────────────
// Leaderboard Service Interface
// ──────────────────────────────────────────────

// LeaderboardServiceInterface defines the contract for contributor leaderboard operations.
type LeaderboardServiceInterface interface {
	GetLeaderboard(dimension string, period string, limit int) ([]LeaderboardEntry, error)
	GetUserRank(userID uint, dimension string, period string) (*int, error)
}
