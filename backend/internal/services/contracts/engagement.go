package contracts

import (
	"context"
	"errors"
	"time"

	authm "psychic-homily-backend/internal/models/auth"
	engagementm "psychic-homily-backend/internal/models/engagement"
)

// ──────────────────────────────────────────────
// Saved Show types
// ──────────────────────────────────────────────

// SavedShowResponse represents a saved show with metadata
type SavedShowResponse struct {
	ShowResponse
	SavedAt time.Time `json:"saved_at"`
}

// SavedReleaseResponse represents a release saved by a user. Releases retain
// the historical `bookmark` storage action internally, but every public API
// and UI surface calls the relationship Save/Saved.
type SavedReleaseResponse struct {
	ReleaseListResponse
	SavedAt time.Time `json:"saved_at"`
}

// ──────────────────────────────────────────────
// Show Report types
// ──────────────────────────────────────────────

// ShowReportResponse represents a show report response with show info
type ShowReportResponse struct {
	ID         uint      `json:"id"`
	ShowID     uint      `json:"show_id"`
	ReportType string    `json:"report_type"`
	Details    *string   `json:"details"`
	Status     string    `json:"status"`
	AdminNotes *string   `json:"admin_notes,omitempty"`
	ReviewedBy *uint     `json:"reviewed_by,omitempty"`
	ReviewedAt *string   `json:"reviewed_at,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`

	// Show info (for admin view)
	Show *ShowReportShowInfo `json:"show,omitempty"`
}

// ShowReportShowInfo contains show information for report responses
type ShowReportShowInfo struct {
	ID        uint      `json:"id"`
	Title     string    `json:"title"`
	Slug      string    `json:"slug"`
	EventDate time.Time `json:"event_date"`
	City      *string   `json:"city"`
	State     *string   `json:"state"`
}

// ──────────────────────────────────────────────
// Calendar types
// ──────────────────────────────────────────────

// CalendarTokenCreateResponse is returned when a token is created.
// One personal feed token unlocks both the saved-shows iCal URL and the
// followed-artist activity Atom URL (PSY-1430 / PSY-1505).
type CalendarTokenCreateResponse struct {
	Token          string    `json:"token"`
	FeedURL        string    `json:"feed_url"`
	FollowsFeedURL string    `json:"follows_feed_url"`
	CreatedAt      time.Time `json:"created_at"`
}

// CalendarTokenStatusResponse is returned for token status checks. The raw
// token is never part of it. FeedURL and FollowsFeedURL are set exactly when
// URLRecoverable is true.
type CalendarTokenStatusResponse struct {
	HasToken        bool                                 `json:"has_token"`
	CreatedAt       *time.Time                           `json:"created_at,omitempty"`
	FeedURL         string                               `json:"feed_url,omitempty" doc:"Saved-shows iCal subscribe URL, present when url_recoverable is true"`
	FollowsFeedURL  string                               `json:"follows_feed_url,omitempty" doc:"Followed-artist Atom subscribe URL, present when url_recoverable is true"`
	URLRecoverable  bool                                 `json:"url_recoverable" doc:"Whether this response carries the feed URLs. False while has_token is true means the URLs cannot be shown to this caller: the token was minted before its URL was stored (regenerating replaces it with one that is), or the caller is not a signed-in session."`
	Reads           []CalendarFeedReadResponse           `json:"reads,omitempty" doc:"Calendar clients observed fetching the current saved-shows feed link in the last 30 days, most recently read first. A client whose last read is older, or that the account forgot (DELETE /calendar/token/reads), is not listed until it reads the link again. Absent when none is listed, when has_token is false, or when the caller is not a signed-in session."`
	LinkResetAt     *time.Time                           `json:"link_reset_at,omitempty" doc:"When a security action (signing out everywhere, or a password reset) deleted a feed link that a calendar app had read in the 30 days before. Present only while has_token is false and the caller is a signed-in session; minting a link or turning the feed off clears it."`
	LinkResetReason *engagementm.CalendarLinkResetReason `json:"link_reset_reason,omitempty" enum:"sign_out_everywhere,password_reset" doc:"Which security action deleted the feed link. Present exactly when link_reset_at is."`
}

// CalendarFeedStatusResponse is the feed status with no feed address in it:
// what a surface that only says whether a calendar is connected reads. It has
// no field that can hold a URL or a token, so no caller can receive one from
// it.
type CalendarFeedStatusResponse struct {
	HasToken        bool                                 `json:"has_token"`
	CreatedAt       *time.Time                           `json:"created_at,omitempty"`
	Reads           []CalendarFeedReadResponse           `json:"reads,omitempty" doc:"Calendar clients observed fetching the current saved-shows feed link in the last 30 days, most recently read first. A client whose last read is older, or that the account forgot (DELETE /calendar/token/reads), is not listed until it reads the link again. Absent when none is listed, when has_token is false, or when the caller is not a signed-in session."`
	LinkResetAt     *time.Time                           `json:"link_reset_at,omitempty" doc:"When a security action (signing out everywhere, or a password reset) deleted a feed link that a calendar app had read in the 30 days before. Present only while has_token is false and the caller is a signed-in session; minting a link or turning the feed off clears it."`
	LinkResetReason *engagementm.CalendarLinkResetReason `json:"link_reset_reason,omitempty" enum:"sign_out_everywhere,password_reset" doc:"Which security action deleted the feed link. Present exactly when link_reset_at is."`
}

// CalendarFeedReadResponse is one calendar client family's observed reads of
// the current feed link.
type CalendarFeedReadResponse struct {
	Client      engagementm.CalendarFeedClient `json:"client" enum:"google,apple_ios,apple_mac,other" doc:"The calendar client family, classified from the request's User-Agent."`
	FirstReadAt time.Time                      `json:"first_read_at"`
	LastReadAt  time.Time                      `json:"last_read_at" doc:"Most recent observed read. Reads are recorded at most once per ten minutes per client, so this can trail the latest fetch by up to that long."`
}

// WithoutFeedURLs is s as a caller that may not receive the feed URLs sees
// it: whether a token exists and when it was minted, and nothing else. The
// observed reads and the link-reset marker are withheld with the URLs: they
// are for the account's own session only. It copies the two kept fields
// rather than clearing the others, so a field added to the status later is
// withheld until it is deliberately copied here.
func (s CalendarTokenStatusResponse) WithoutFeedURLs() CalendarTokenStatusResponse {
	return CalendarTokenStatusResponse{HasToken: s.HasToken, CreatedAt: s.CreatedAt}
}

// FeedStatus is s without its feed addresses. It copies the fields it keeps
// rather than dropping the others, so a field added to the status later is
// absent here until it is deliberately added to CalendarFeedStatusResponse
// and copied. It withholds nothing else: a caller that may not see the reads
// or the link-reset marker takes WithoutFeedURLs first.
func (s CalendarTokenStatusResponse) FeedStatus() CalendarFeedStatusResponse {
	return CalendarFeedStatusResponse{
		HasToken:        s.HasToken,
		CreatedAt:       s.CreatedAt,
		Reads:           s.Reads,
		LinkResetAt:     s.LinkResetAt,
		LinkResetReason: s.LinkResetReason,
	}
}

// ──────────────────────────────────────────────
// Follow types
// ──────────────────────────────────────────────

// FollowingEntityResponse represents an entity a user is following.
type FollowingEntityResponse struct {
	EntityType string    `json:"entity_type"`
	EntityID   uint      `json:"entity_id"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	FollowedAt time.Time `json:"followed_at"`

	// Radio-show-only enriched fields (PSY-1356), nil for every other entity
	// type — additive so the base shape is unchanged. StationSlug is required
	// to build the two-segment radio href /radio/{station_slug}/{show_slug}
	// (the base Slug carries the show slug). LastEpisodeDate is the show's most
	// recent radio_episodes.air_date.
	StationName     *string `json:"station_name,omitempty"`
	StationSlug     *string `json:"station_slug,omitempty"`
	HostName        *string `json:"host_name,omitempty"`
	LastEpisodeDate *string `json:"last_episode_date,omitempty"`
}

// FollowingTypeGroup is one entity type's share of what a user follows: how
// many still exist, and one page of them, most recently followed first.
type FollowingTypeGroup struct {
	EntityType string                     `json:"entity_type"`
	Total      int64                      `json:"total" doc:"Follows of this type whose entity still exists"`
	Following  []*FollowingEntityResponse `json:"following"`
}

// LibraryFollowingCounts contains the follow totals surfaced by Library tabs.
// Radio shows are intentionally excluded because they are managed in Radio.
type LibraryFollowingCounts struct {
	Artists   int64 `json:"artists"`
	Venues    int64 `json:"venues"`
	Scenes    int64 `json:"scenes"`
	Labels    int64 `json:"labels"`
	Festivals int64 `json:"festivals"`
	Tags      int64 `json:"tags"`
}

// LibraryFollowingEntityResponse is the non-radio entity shape returned by
// Library pages. Keeping it separate prevents radio-only enrichment fields
// from leaking into generated clients for this endpoint.
type LibraryFollowingEntityResponse struct {
	EntityType string    `json:"entity_type"`
	EntityID   uint      `json:"entity_id"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	FollowedAt time.Time `json:"followed_at"`

	// Alerts is the follow's resolved alert subscription (PSY-1893), so the
	// Library per-row alerts control renders without a request per row. Nil for
	// entity types that carry no alert subscription (scene, label, festival,
	// tag).
	Alerts *FollowAlertSettings `json:"alerts,omitempty"`
}

// ──────────────────────────────────────────────
// Follow alert subscription types (PSY-1893)
// ──────────────────────────────────────────────

// Alert types a follow can subscribe to. A venue emits new shows; an artist
// emits new shows and new releases.
const (
	FollowAlertTypeShows    = "shows"
	FollowAlertTypeReleases = "releases"
)

// Scopes for artist show alerts (PSY-1892 decision 2). Venue show alerts have
// no scope axis (a venue sits in one place) and releases are never scoped (a
// record has no location).
const (
	// FollowAlertScopeNearMe limits artist show alerts to the user's home area.
	FollowAlertScopeNearMe = "near_me"
	// FollowAlertScopeEverywhere alerts on every show the artist announces.
	FollowAlertScopeEverywhere = "everywhere"
)

// FollowAlertPreference is the RESOLVED delivery preference for one alert type
// on one follow: each field is the effective value after the follow's stored
// overrides are applied over the account defaults. Scope is empty for alert
// types that have no scope axis.
type FollowAlertPreference struct {
	// Enabled is the master switch for this alert type on this follow. False
	// silences it on every channel regardless of InApp/Email.
	Enabled bool   `json:"enabled"`
	InApp   bool   `json:"in_app"`
	Email   bool   `json:"email"`
	Scope   string `json:"scope,omitempty"`
}

// FollowAlertSettings is the resolved alert subscription carried by one follow.
// Releases is nil for entity types that never emit releases (venues).
type FollowAlertSettings struct {
	EntityType string                 `json:"entity_type"`
	EntityID   uint                   `json:"entity_id"`
	Shows      FollowAlertPreference  `json:"shows"`
	Releases   *FollowAlertPreference `json:"releases,omitempty"`
}

// FollowAlertPreferenceUpdate is a partial update to one alert type's
// preference. A nil field leaves that axis untouched, which is what keeps an
// axis the user never configured inheriting the account default.
type FollowAlertPreferenceUpdate struct {
	Enabled *bool
	InApp   *bool
	Email   *bool
	Scope   *string
}

// FollowAlertUpdate is a partial update to a follow's alert subscription.
type FollowAlertUpdate struct {
	Shows    *FollowAlertPreferenceUpdate
	Releases *FollowAlertPreferenceUpdate
}

// LibraryFollowingCursor is the stable keyset boundary for an alphabetical
// Library page. SortName is the database-normalized name used by ORDER BY.
type LibraryFollowingCursor struct {
	SortName string
	Name     string
	EntityID uint
}

// FollowerResponse represents a follower of an entity.
type FollowerResponse struct {
	UserID      uint   `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name,omitempty"`
}

// ──────────────────────────────────────────────
// Saved Show Service Interface
// ──────────────────────────────────────────────

// SavedShowServiceInterface defines the contract for saved show operations.
type SavedShowServiceInterface interface {
	SaveShow(userID, showID uint) error
	// SaveSubmittedShow saves a show for the person who submitted it. They did
	// not ask for the save, so it is not their first mark.
	SaveSubmittedShow(userID, showID uint) error
	UnsaveShow(userID, showID uint) error
	// GetUserSavedShows lists a user's saved shows. timeFilter "" preserves the
	// original ordering (most recently saved first); "upcoming"/"past" partition
	// by the show's venue-local event date and order by event date (ASC/DESC).
	GetUserSavedShows(userID uint, limit, offset int, timeFilter string) ([]*SavedShowResponse, int64, error)
	IsShowSaved(userID, showID uint) (bool, error)
	GetSavedShowIDs(userID uint, showIDs []uint) (map[uint]bool, error)
	GetSaveCount(showID uint) (int, error)
	GetBatchSaveCounts(showIDs []uint) (map[uint]int, error)
}

// SavedReleaseServiceInterface defines the release-save surface. It mirrors
// saved shows while keeping release bookmarks behind a release-specific
// boundary, so callers never need to know the legacy storage action.
type SavedReleaseServiceInterface interface {
	SaveRelease(userID, releaseID uint) error
	UnsaveRelease(userID, releaseID uint) error
	GetUserSavedReleases(userID uint, limit, offset int) ([]*SavedReleaseResponse, int64, error)
	IsReleaseSaved(userID, releaseID uint) (bool, error)
	GetSavedReleaseIDs(userID uint, releaseIDs []uint) (map[uint]bool, error)
	GetSaveCount(releaseID uint) (int, error)
	GetBatchSaveCounts(releaseIDs []uint) (map[uint]int, error)
}

// ──────────────────────────────────────────────
// Bookmark Service Interface
// ──────────────────────────────────────────────

// BookmarkServiceInterface defines the contract for generic bookmark operations.
type BookmarkServiceInterface interface {
	CreateBookmark(userID uint, entityType engagementm.BookmarkEntityType, entityID uint, action engagementm.BookmarkAction) error
	DeleteBookmark(userID uint, entityType engagementm.BookmarkEntityType, entityID uint, action engagementm.BookmarkAction) error
	IsBookmarked(userID uint, entityType engagementm.BookmarkEntityType, entityID uint, action engagementm.BookmarkAction) (bool, error)
	GetBookmarkedEntityIDs(userID uint, entityType engagementm.BookmarkEntityType, action engagementm.BookmarkAction, entityIDs []uint) (map[uint]bool, error)
	GetUserBookmarks(userID uint, entityType engagementm.BookmarkEntityType, action engagementm.BookmarkAction, limit, offset int) ([]engagementm.UserBookmark, int64, error)
	GetUserBookmarksByEntityType(userID uint, entityType engagementm.BookmarkEntityType, action engagementm.BookmarkAction) ([]engagementm.UserBookmark, error)
	CountUserBookmarks(userID uint, entityType engagementm.BookmarkEntityType, action engagementm.BookmarkAction) (int64, error)
}

// ──────────────────────────────────────────────
// Follow Service Interface
// ──────────────────────────────────────────────

// FollowServiceInterface defines the contract for entity follow operations.
type FollowServiceInterface interface {
	Follow(userID uint, entityType string, entityID uint) error
	Unfollow(userID uint, entityType string, entityID uint) error
	IsFollowing(userID uint, entityType string, entityID uint) (bool, error)
	GetFollowerCount(entityType string, entityID uint) (int64, error)
	// Scene-follow notify mode (PSY-1341): "all" (default) or
	// "followed_bands_only", stored on the follow row's settings JSONB.
	SetSceneNotifyMode(userID uint, sceneID uint, mode string) error
	SceneNotifyMode(userID uint, sceneID uint) (string, error)
	// Follow-driven alert subscription (PSY-1893): following an artist or a
	// venue subscribes the user to that entity's alerts, and unfollowing
	// unsubscribes. Overrides live on the follow row's settings JSONB under
	// "alerts"; absent keys inherit the account defaults. Both methods report
	// CodeFollowNotFound when the user does not follow the entity.
	GetFollowAlertSettings(userID uint, entityType string, entityID uint) (*FollowAlertSettings, error)
	SetFollowAlertSettings(userID uint, entityType string, entityID uint, update FollowAlertUpdate) (*FollowAlertSettings, error)
	GetBatchFollowerCounts(entityType string, entityIDs []uint) (map[uint]int64, error)
	GetBatchUserFollowing(userID uint, entityType string, entityIDs []uint) (map[uint]bool, error)
	GetUserFollowing(userID uint, entityType string, limit, offset int) ([]*FollowingEntityResponse, int64, error)
	CountUserFollowing(userID uint) (int64, error)
	// GetFollowingByType returns one page of follows per entity type with each
	// type's true total. An empty entityType means every type a profile lists.
	// Types with nothing followed are left out.
	GetFollowingByType(userID uint, entityType string, limit, offset int) ([]*FollowingTypeGroup, error)
	GetLibraryFollowingCounts(userID uint) (*LibraryFollowingCounts, error)
	GetLibraryFollowing(userID uint, entityType string, limit int, cursor *LibraryFollowingCursor) ([]*LibraryFollowingEntityResponse, *LibraryFollowingCursor, error)
	GetFollowers(entityType string, entityID uint, limit, offset int) ([]*FollowerResponse, int64, error)
}

// ──────────────────────────────────────────────
// Calendar Service Interface
// ──────────────────────────────────────────────

// VenueCalendarFeed is a rendered public iCalendar feed for one venue, plus the
// metadata the HTTP layer needs to serve it: the venue's display name and slug
// (filename), and a content ETag so an aggressively-polling calendar client can
// be answered with a 304 instead of the whole payload.
type VenueCalendarFeed struct {
	VenueName string
	VenueSlug string
	ICS       []byte
	ETag      string
}

// VenueCalendarServiceInterface defines the contract for the PUBLIC, unauthenticated
// per-venue iCalendar feed. It is deliberately separate from
// CalendarServiceInterface: that one is entirely user/token-scoped (a personal
// feed authenticated by an unguessable URL token), while this one takes no
// identity at all and must never grow one. Keeping them apart means a change to
// personal-feed auth cannot silently alter what an anonymous caller can read.
type VenueCalendarServiceInterface interface {
	// GenerateVenueFeed renders upcoming shows at the venue identified by
	// idOrSlug. Returns an error wrapping apperrors.CodeVenueNotFound when the
	// venue does not exist, so the handler can 404 rather than 500.
	GenerateVenueFeed(idOrSlug string, frontendURL string) (*VenueCalendarFeed, error)
}

// SceneCalendarFeed is a rendered public iCalendar feed for one scene, plus the
// only two things the HTTP layer needs to serve it: the scene's slug, for the
// download filename, and a content ETag for the 304 path.
//
// The slug is the CANONICAL scene's, not whatever alias the caller asked for: a
// metro member slug (mesa-az) resolves to its principal city, and a feed that
// echoed the requested alias back would name one calendar's file two ways. The
// scene's display name is deliberately not a field — it is inside the rendered
// calendar, where the only consumer that wants it is already looking.
type SceneCalendarFeed struct {
	SceneSlug string
	ICS       []byte
	ETag      string
}

// SceneCalendarServiceInterface defines the contract for the PUBLIC,
// unauthenticated per-scene iCalendar feed.
//
// Same posture as VenueCalendarServiceInterface and for the same reason: it
// takes no identity at all and must never grow one, so a change to personal-feed
// auth cannot silently alter what an anonymous caller can read. A scene is a
// computed aggregation of public listings, so there is nothing here to scope to
// a user in the first place.
type SceneCalendarServiceInterface interface {
	// GenerateSceneFeed renders the scene's upcoming shows. Returns an error
	// wrapping apperrors.CodeSceneNotFound when the slug names no scene, so the
	// handler can 404 rather than 500.
	GenerateSceneFeed(slug string, frontendURL string) (*SceneCalendarFeed, error)
}

// ShowCalendarEvent is a rendered single-VEVENT iCalendar document for one
// show, plus the metadata the HTTP layer needs to serve it as a download.
type ShowCalendarEvent struct {
	ShowSlug string
	ICS      []byte
	ETag     string
}

// ShowCalendarServiceInterface defines the contract for the PUBLIC,
// unauthenticated per-show iCalendar download — the one-shot "Add to calendar"
// export, as opposed to VenueCalendarServiceInterface's live-updating feed.
// Like that interface, it takes no identity and must never grow one: anything
// a non-approved-show viewer could learn through this endpoint would bypass
// the show handler's access control.
type ShowCalendarServiceInterface interface {
	// GenerateShowEvent renders the show identified by idOrSlug. Returns an
	// error wrapping apperrors.CodeShowNotFound when the show does not exist
	// OR is not approved — an anonymous caller must not be able to tell those
	// apart.
	GenerateShowEvent(idOrSlug string, frontendURL string) (*ShowCalendarEvent, error)
}

// CalendarServiceInterface defines the contract for personal feed-token
// operations (saved-shows iCal + followed-artist Atom activity).
type CalendarServiceInterface interface {
	// CreateToken mints userID's feed token, replacing any it holds, for a
	// request whose session carries the revocation stamp sessionsValidAfter
	// (the SessionsValidAfter its validation loaded). Refuses with
	// shared.LockSessionAccount's refusals, and mints nothing, when the
	// account may not sign in or that session has been revoked since, and
	// with *apperrors.CalendarLinkRateLimitedError, changing nothing, when
	// the account has already made as many links as the clock hour allows.
	CreateToken(userID uint, sessionsValidAfter *time.Time, apiBaseURL string) (*CalendarTokenCreateResponse, error)
	// GetTokenStatus reports whether userID holds a feed token and, when its
	// plaintext is stored, the subscribe URLs built on apiBaseURL. The URLs
	// are a bearer credential: a caller answering someone who may not receive
	// them returns CalendarTokenStatusResponse.WithoutFeedURLs. Its reads are
	// the client families whose last read is at most 30 days old.
	GetTokenStatus(userID uint, apiBaseURL string) (*CalendarTokenStatusResponse, error)
	// ForgetFeedRead deletes the recorded reads of userID's feed link by
	// client, so the status stops listing that client until it reads the link
	// again. It succeeds, and changes nothing, when there is no such read or
	// no token.
	ForgetFeedRead(userID uint, client engagementm.CalendarFeedClient) error
	// DeleteToken turns userID's feed off: it deletes their token and clears
	// any link-reset marker in one transaction. It reports an error, and
	// changes nothing, only when there is neither a token nor a marker.
	DeleteToken(userID uint) error
	// ValidateCalendarToken returns the user a live feed token belongs to. A
	// token no live token matches is refused with ErrCalendarTokenUnknown.
	ValidateCalendarToken(plainToken string) (*authm.User, error)
	// RecordFeedRead notes that the holder of plainToken fetched the
	// saved-shows feed with userAgent. It stores the client family only, and
	// writes nothing for a browser, for a token that no longer exists, or when
	// the same family's read of the same token was recorded less than ten
	// minutes earlier.
	RecordFeedRead(ctx context.Context, plainToken, userAgent string) error
	GenerateICSFeed(userID uint, frontendURL string) ([]byte, error)
	// RenderSavedShowsCalendar renders the same saved-shows calendar as
	// GenerateICSFeed with no cache in front of it, so a save made a moment
	// before the call is in the result.
	RenderSavedShowsCalendar(userID uint, frontendURL string) ([]byte, error)
	// GenerateFollowsActivityFeed builds an Atom 1.0 feed of recent shows +
	// releases involving artists the user follows (PSY-1505).
	GenerateFollowsActivityFeed(userID uint, frontendURL string) ([]byte, error)
	// RetiredSavedShowsNotice renders the calendar a retired feed address
	// answers with in place of the saved-shows feed: valid, carrying the
	// feed's name, and holding one all-day note on the current day that says
	// why the link stopped, for 30 days after it was retired, then nothing.
	// It returns nil, and no error, when plainToken is not a link retired
	// within the last year. It never reads or writes calendar_tokens.
	RetiredSavedShowsNotice(plainToken string) (*RetiredFeedNotice, error)
	// RetiredFollowsNotice renders the Atom feed a retired feed address
	// answers with in place of the follows feed: one entry, dated when the
	// link was retired, that says why it stopped. It returns nil, and no
	// error, when plainToken is not a link retired within the last year.
	RetiredFollowsNotice(plainToken string) (*RetiredFeedNotice, error)
}

// ErrCalendarTokenUnknown is CalendarServiceInterface.ValidateCalendarToken's
// refusal of a token no live feed token matches. Its text is the error the
// feed handlers log for such a token.
var ErrCalendarTokenUnknown = errors.New("invalid calendar token")

// RetiredFeedNotice is the payload a retired feed address answers with, and
// a validator of it for the 304 path. It holds nothing that names the account
// the link belonged to.
type RetiredFeedNotice struct {
	Body []byte
	ETag string
}
