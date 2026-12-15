package auth

import (
	"encoding/json"
	"time"
)

// FavoriteCity represents a city+state pair for user's favorite cities
type FavoriteCity struct {
	City  string `json:"city"`
	State string `json:"state"`
}

// ChartDefaults is the saved /charts landing preference (PSY-1423).
// Window must be month|quarter|all_time. Scene is a metro CBSA code, or nil/empty
// for "all scenes".
type ChartDefaults struct {
	Window string  `json:"window"`
	Scene  *string `json:"scene"`
}

// Nav-mode preference values (PSY-1115): the global navigation chrome a user
// prefers. NavModeTop is the default top-bar nav; NavModeSide is the left
// sidebar nav. Kept in sync with the users.nav_mode CHECK constraint and the
// frontend's nav-mode cookie/encoding.
const (
	NavModeTop  = "top"
	NavModeSide = "side"
)

// User represents a user account.
//
// The users_live_account_check constraint refuses IsActive true with DeletedAt
// set, so a soft-deleted row is always inactive and LiveAccountSQL, a filter on
// is_active alone, selects the rows CanSignIn accepts. Write the two fields
// together. Create omits a false IsActive (default:true), so a row created with
// DeletedAt set gets is_active true and is refused; set DeletedAt by an update
// that also sets is_active false.
type User struct {
	ID uint `json:"id" gorm:"primaryKey"`
	// Address uniqueness is enforced case-INSENSITIVELY by the functional unique
	// index users_lower_email_uniq, not by this tag. No AutoMigrate runs, so the
	// tag is documentation only and does NOT create a (case-sensitive) index.
	// Look an address up with EmailIdentityWhere, never with a raw email = ?.
	// FOOTGUN: if AutoMigrate is ever introduced, this tag would create a
	// conflicting case-sensitive unique index on email; drop the tag (or match
	// the functional index) at that point.
	Email               *string          `json:"email" gorm:"uniqueIndex"`
	Username            *string          `json:"username" gorm:"uniqueIndex"`
	PasswordHash        *string          `json:"-" gorm:"column:password_hash"`           // Hidden from JSON
	DisplayName         *string          `json:"display_name" gorm:"column:display_name"` // Preferred over first/last in attribution (PSY-1063)
	FirstName           *string          `json:"first_name" gorm:"column:first_name"`
	LastName            *string          `json:"last_name" gorm:"column:last_name"`
	AvatarURL           *string          `json:"avatar_url" gorm:"column:avatar_url"`
	Location            *string          `json:"location" gorm:"column:location"` // Free-text "City, state" (PSY-1416); not in attribution chain
	Bio                 *string          `json:"bio"`
	ProfileVisibility   string           `json:"profile_visibility" gorm:"column:profile_visibility;not null;default:'public'"`
	PrivacySettings     *json.RawMessage `json:"privacy_settings" gorm:"column:privacy_settings;type:jsonb;not null;default:'{\"contributions\":\"visible\",\"saved_shows\":\"hidden\",\"following\":\"visible\",\"collections\":\"visible\",\"last_active\":\"visible\",\"profile_sections\":\"visible\"}'"`
	NavMode             string           `json:"nav_mode" gorm:"column:nav_mode;not null;default:'top'"` // Global nav chrome preference: 'top' | 'side' (PSY-1115)
	UserTier            string           `json:"user_tier" gorm:"column:user_tier;not null;default:'new_user'"`
	IsActive            bool             `json:"is_active" gorm:"default:true"`
	IsAdmin             bool             `json:"is_admin" gorm:"default:false"`
	EmailVerified       bool             `json:"email_verified" gorm:"default:false"`
	TermsAcceptedAt     *time.Time       `json:"-" gorm:"column:terms_accepted_at"` // Legal acceptance evidence
	TermsVersion        *string          `json:"-" gorm:"column:terms_version"`
	PrivacyVersion      *string          `json:"-" gorm:"column:privacy_version"`
	AgeConfirmedAt      *time.Time       `json:"-" gorm:"column:age_confirmed_at"` // Age-confirmation evidence (mirrors TermsAcceptedAt)
	MinAgeAttested      *int             `json:"-" gorm:"column:min_age_attested"` // Age in years at sign-up: computed from DateOfBirth where one was given, else attested
	FailedLoginAttempts int              `json:"-" gorm:"default:0"`
	LockedUntil         *time.Time       `json:"-" gorm:"column:locked_until"`
	CreatedAt           time.Time        `json:"created_at"`
	UpdatedAt           time.Time        `json:"updated_at"`
	DeletedAt           *time.Time       `json:"deleted_at,omitempty" gorm:"column:deleted_at"`
	DeletionReason      *string          `json:"-" gorm:"column:deletion_reason"` // Hidden from JSON

	// DateOfBirth is never serialized: the sign-up step that collects it
	// promises it is never shown on a profile. AgeAttestedAt is when the age
	// was computed from it.
	DateOfBirth   *time.Time `json:"-" gorm:"column:date_of_birth;type:date"`
	AgeAttestedAt *time.Time `json:"-" gorm:"column:age_attested_at"`

	// SessionsValidAfter is the account's latest session revocation, a whole
	// second; only a session minted against this exact value is honored
	// (services/shared RevokeAllSessions). Nil revokes nothing. It is never
	// serialized.
	SessionsValidAfter *time.Time `json:"-" gorm:"column:sessions_valid_after"`

	// Relationships
	OAuthAccounts      []OAuthAccount       `json:"oauth_accounts,omitempty" gorm:"foreignKey:UserID"`
	Preferences        *UserPreferences     `json:"preferences,omitempty" gorm:"foreignKey:UserID"`
	PasskeyCredentials []WebAuthnCredential `json:"-" gorm:"foreignKey:UserID"` // Never serialized with the user; a response reporting passkeys builds its own shape
}

// TableName specifies the table name for User
func (User) TableName() string {
	return "users"
}

// OAuthAccount represents an OAuth provider connection
type OAuthAccount struct {
	ID                uint       `json:"id" gorm:"primaryKey"`
	UserID            uint       `json:"user_id" gorm:"not null"`
	Provider          string     `json:"provider" gorm:"not null"`
	ProviderUserID    string     `json:"provider_user_id" gorm:"not null"`
	ProviderEmail     *string    `json:"provider_email"`
	ProviderName      *string    `json:"provider_name"`
	ProviderAvatarURL *string    `json:"provider_avatar_url"`
	AccessToken       *string    `json:"-" gorm:"column:access_token"`  // Never set from a provider; every attach writes NULL
	RefreshToken      *string    `json:"-" gorm:"column:refresh_token"` // Never set from a provider; every attach writes NULL
	ExpiresAt         *time.Time `json:"expires_at"`                    // Never set from a provider; every attach writes NULL
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`

	// Relationships
	User User `json:"user,omitempty" gorm:"foreignKey:UserID"`
}

// TableName specifies the table name for OAuthAccount
func (OAuthAccount) TableName() string {
	return "oauth_accounts"
}

// UserPreferences represents user preferences
type UserPreferences struct {
	ID             uint             `json:"id" gorm:"primaryKey"`
	UserID         uint             `json:"user_id" gorm:"uniqueIndex;not null"`
	ShowReminders  bool             `json:"show_reminders" gorm:"default:false"`
	FavoriteCities *json.RawMessage `json:"favorite_cities" gorm:"type:jsonb;default:'[]'"`
	// PSY-1423: saved /charts window + scene. NULL = no saved defaults.
	ChartDefaults *json.RawMessage `json:"chart_defaults" gorm:"type:jsonb"`

	// HomeMetro is the ONE metro the user calls home (PSY-1892 decision 9),
	// stored as a US Census CBSA code in the same code space as venues.metro so
	// near-me alert scoping compares codes rather than city strings. NULL means
	// no home area, the state that makes engagement.EffectiveShowScope's near-me
	// fallback reachable.
	HomeMetro *string `json:"home_metro" gorm:"column:home_metro;size:10"`

	// AlertDefaults is the account-level alert matrix, per alert type x channel.
	// NULL, and any absent key inside it, mean "inherit the shipped defaults".
	// See ResolveAccountAlertDefaults in alert_defaults.go for why absent has to
	// stay representable.
	AlertDefaults *json.RawMessage `json:"alert_defaults" gorm:"column:alert_defaults;type:jsonb"`

	// HomeLayout is the signed-in home's section order and visibility.
	// NULL means the shipped default layout. Held raw, like its JSONB siblings,
	// so the profile payload carries whatever is stored without this struct
	// becoming a second definition of the document; the typed shape and its
	// rules live in home_layout.go.
	HomeLayout *json.RawMessage `json:"home_layout" gorm:"column:home_layout;type:jsonb"`

	// NavShortcuts is the person's chosen bottom bar tabs and top bar links.
	// NULL means both bars are at their shipped defaults. Held raw for the
	// same reason as HomeLayout; the typed shape and its rules live in
	// nav_shortcuts.go.
	NavShortcuts *json.RawMessage `json:"nav_shortcuts" gorm:"column:nav_shortcuts;type:jsonb"`

	// FirstSaveHintDismissedAt is set when the one-time hint that follows the
	// viewer's first saved show is first shown; closing the hint writes it
	// again. NULL means never shown, the only state in which the hint may
	// render. Once set it never changes: the write keeps the first time (see
	// UserService.DismissFirstSaveHint).
	FirstSaveHintDismissedAt *time.Time `json:"first_save_hint_dismissed_at" gorm:"column:first_save_hint_dismissed_at"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// Relationships
	User User `json:"-" gorm:"foreignKey:UserID"`

	// PSY-296: Default reply permission applied to new top-level comments.
	// Valid values: 'anyone' (default), 'followers', 'author_only'.
	DefaultReplyPermission string `json:"default_reply_permission" gorm:"column:default_reply_permission;not null;default:'anyone'"`

	// PSY-289: comment subscription + mention notification preferences.
	NotifyOnCommentSubscription bool `json:"notify_on_comment_subscription" gorm:"column:notify_on_comment_subscription;not null;default:true"`
	NotifyOnMention             bool `json:"notify_on_mention" gorm:"column:notify_on_mention;not null;default:true"`

	// PSY-350: collection digest email preference. Toggles whether the user
	// receives a once-per-week batched email summarizing items added to any
	// of their subscribed collections in the last 7 days.
	//
	// Defaults to FALSE (opt-IN) at the column level — divergent from the
	// PSY-289 opt-OUT defaults. See migration
	// 20260428003421_collection_digest_columns.up.sql for rationale.
	NotifyOnCollectionDigest bool `json:"notify_on_collection_digest" gorm:"column:notify_on_collection_digest;not null;default:false"`

	// PSY-1342: weekly scene digest email preference — a once-per-week batched
	// email of the next 7 days of shows + new bands for every scene the user
	// follows. Weekly is the SEND CADENCE; the show window inside it rolls.
	// Opt-IN (default FALSE) for the same bulk-sender reason as the collection
	// digest: following a scene implicitly subscribes to a recurring email, so
	// the column defaults OFF and users opt in via the settings toggle.
	NotifyOnSceneDigest bool `json:"notify_on_scene_digest" gorm:"column:notify_on_scene_digest;not null;default:false"`

	// Per-category opt-out for tier-change and edit-review emails. Each is a
	// single email per discrete action, so both default TRUE (opt-OUT) like
	// the comment/mention flags. Flipped off by the one-click unsubscribe link
	// in those emails and gated on by the senders' callers.
	NotifyOnTierNotifications bool `json:"notify_on_tier_notifications" gorm:"column:notify_on_tier_notifications;not null;default:true"`
	NotifyOnEditNotifications bool `json:"notify_on_edit_notifications" gorm:"column:notify_on_edit_notifications;not null;default:true"`

	// The signed-in home nameplate: whether it animates by itself, and whether
	// its pause button shows. Independent of each other, both default TRUE.
	// Write them through UserService.SetNameplatePreferences, which stores
	// false as false.
	//
	// The doc tags carry the read rule into the generated API types: a user
	// with no preferences row gets no preferences object in the profile (it is
	// omitempty), so the client must read an absent value as TRUE.
	NameplateMotion      bool `json:"nameplate_motion" gorm:"column:nameplate_motion;not null;default:true" doc:"The signed-in home nameplate animates by itself. Defaults to true; read an absent preferences object as true."`
	NameplatePauseButton bool `json:"nameplate_pause_button" gorm:"column:nameplate_pause_button;not null;default:true" doc:"The pause button shows beside the signed-in home nameplate. Defaults to true; read an absent preferences object as true."`
}

// TableName specifies the table name for UserPreferences
func (UserPreferences) TableName() string {
	return "user_preferences"
}
