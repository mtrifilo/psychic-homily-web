package contracts

import (
	"context"
	"errors"
	"time"

	adminm "psychic-homily-backend/internal/models/admin"
	authm "psychic-homily-backend/internal/models/auth"
	communitym "psychic-homily-backend/internal/models/community"
)

// ──────────────────────────────────────────────
// Audit Log types
// ──────────────────────────────────────────────

// AuditLogFilters represents optional filters for querying audit logs
type AuditLogFilters struct {
	EntityType string
	Action     string
	ActorID    *uint
}

// AuditLogResponse represents an audit log entry in API responses.
//
// ActorEmail is retained alongside ActorName/ActorUsername for backward
// compatibility with existing frontend consumers; new consumers should
// prefer the resolved name (and the optional /users/:slug link via
// ActorUsername) and treat ActorEmail as deprecated.
type AuditLogResponse struct {
	ID            uint                   `json:"id"`
	ActorID       *uint                  `json:"actor_id"`
	ActorEmail    string                 `json:"actor_email,omitempty"`
	ActorName     string                 `json:"actor_name,omitempty"`
	ActorUsername *string                `json:"actor_username,omitempty"`
	Action        string                 `json:"action"`
	EntityType    string                 `json:"entity_type"`
	EntityID      uint                   `json:"entity_id"`
	Metadata      map[string]interface{} `json:"metadata,omitempty"`
	CreatedAt     time.Time              `json:"created_at"`
}

// ──────────────────────────────────────────────
// Admin Stats types
// ──────────────────────────────────────────────

// AdminDashboardStats contains all dashboard statistics
type AdminDashboardStats struct {
	// Action items (things that need admin attention)
	PendingShows         int64 `json:"pending_shows"`
	PendingVenueEdits    int64 `json:"pending_venue_edits"`
	PendingReports       int64 `json:"pending_reports"`
	PendingArtistReports int64 `json:"pending_artist_reports"`
	UnverifiedVenues     int64 `json:"unverified_venues"`

	// Content totals
	TotalShows   int64 `json:"total_shows"`
	TotalVenues  int64 `json:"total_venues"`
	TotalArtists int64 `json:"total_artists"`

	// Users
	TotalUsers int64 `json:"total_users"`

	// Recent activity (last 7 days)
	ShowsSubmittedLast7Days  int64 `json:"shows_submitted_last_7_days"`
	UsersRegisteredLast7Days int64 `json:"users_registered_last_7_days"`

	// Period-over-period trends (current 7 days vs previous 7 days)
	TotalShowsTrend   int64 `json:"total_shows_trend"` // delta: current - previous
	TotalVenuesTrend  int64 `json:"total_venues_trend"`
	TotalArtistsTrend int64 `json:"total_artists_trend"`
	TotalUsersTrend   int64 `json:"total_users_trend"`
}

// ──────────────────────────────────────────────
// Activity Feed types
// ──────────────────────────────────────────────

// ActivityEvent represents a single event in the admin activity feed.
type ActivityEvent struct {
	ID          uint      `json:"id"`
	EventType   string    `json:"event_type"`
	Description string    `json:"description"`
	EntityType  string    `json:"entity_type,omitempty"`
	EntitySlug  string    `json:"entity_slug,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
	ActorName   string    `json:"actor_name,omitempty"`
}

// ActivityFeedResponse contains the list of recent activity events.
type ActivityFeedResponse struct {
	Events []ActivityEvent `json:"events"`
}

// ──────────────────────────────────────────────
// API Token types
// ──────────────────────────────────────────────

// APITokenResponse represents a token in API responses
type APITokenResponse struct {
	ID          uint       `json:"id"`
	Description *string    `json:"description"`
	Scope       string     `json:"scope"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	IsExpired   bool       `json:"is_expired"`
}

// APITokenCreateResponse includes the plaintext token (only returned on creation)
type APITokenCreateResponse struct {
	ID          uint      `json:"id"`
	Token       string    `json:"token"` // Plaintext token - only shown once!
	Description *string   `json:"description"`
	Scope       string    `json:"scope"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// ──────────────────────────────────────────────
// Data Sync types
// ──────────────────────────────────────────────

// ExportedArtist represents an artist for export/import
type ExportedArtist struct {
	Name             string  `json:"name"`
	City             *string `json:"city,omitempty"`
	State            *string `json:"state,omitempty"`
	BandcampEmbedURL *string `json:"bandcampEmbedUrl,omitempty"`
	Instagram        *string `json:"instagram,omitempty"`
	Facebook         *string `json:"facebook,omitempty"`
	Twitter          *string `json:"twitter,omitempty"`
	YouTube          *string `json:"youtube,omitempty"`
	Spotify          *string `json:"spotify,omitempty"`
	SoundCloud       *string `json:"soundcloud,omitempty"`
	Bandcamp         *string `json:"bandcamp,omitempty"`
	Website          *string `json:"website,omitempty"`
}

// ExportedVenue represents a venue for export/import
type ExportedVenue struct {
	Name       string  `json:"name"`
	Address    *string `json:"address,omitempty"`
	City       string  `json:"city"`
	State      string  `json:"state"`
	Zipcode    *string `json:"zipcode,omitempty"`
	Verified   bool    `json:"verified"`
	Instagram  *string `json:"instagram,omitempty"`
	Facebook   *string `json:"facebook,omitempty"`
	Twitter    *string `json:"twitter,omitempty"`
	YouTube    *string `json:"youtube,omitempty"`
	Spotify    *string `json:"spotify,omitempty"`
	SoundCloud *string `json:"soundcloud,omitempty"`
	Bandcamp   *string `json:"bandcamp,omitempty"`
	Website    *string `json:"website,omitempty"`
}

// ExportedShowArtist represents an artist in a show lineup
type ExportedShowArtist struct {
	Name     string `json:"name"`
	Position int    `json:"position"`
	SetType  string `json:"setType"`
}

// ExportedShowTextAct is a performer on the bill that has no artist. Position is
// its stated 0-based place on the whole bill, absent when nobody stated one.
type ExportedShowTextAct struct {
	Name     string  `json:"name"`
	Kind     *string `json:"kind,omitempty"`
	Position *int    `json:"position,omitempty"`
}

// ExportedShow represents a show for export/import
type ExportedShow struct {
	Title          string               `json:"title"`
	EventDate      string               `json:"eventDate"` // ISO format
	DoorsAt        *string              `json:"doorsAt,omitempty"`
	MusicAt        *string              `json:"musicAt,omitempty"`
	City           *string              `json:"city,omitempty"`
	State          *string              `json:"state,omitempty"`
	Price          *float64             `json:"price,omitempty"`
	DoorPrice      *float64             `json:"doorPrice,omitempty"`
	AgeRequirement *string              `json:"ageRequirement,omitempty"`
	Description    *string              `json:"description,omitempty"`
	Status         string               `json:"status"`
	IsSoldOut      bool                 `json:"isSoldOut"`
	IsCancelled    bool                 `json:"isCancelled"`
	Venues         []ExportedVenue      `json:"venues"`
	Artists        []ExportedShowArtist `json:"artists"`
	// TextActs, NightKind and IsPartyNight are absent when a show has none, so an
	// export of a show without them reads as it did before they existed.
	TextActs     []ExportedShowTextAct `json:"textActs,omitempty"`
	NightKind    *string               `json:"nightKind,omitempty"`
	IsPartyNight bool                  `json:"isPartyNight,omitempty"`
}

// ExportShowsParams contains filters for show export
type ExportShowsParams struct {
	Limit      int
	Offset     int
	Status     string // "approved", "pending", "all"
	FromDate   *time.Time
	City       string
	State      string
	IncludeAll bool // Include all related data
}

// ExportShowsResult contains exported shows with pagination info
type ExportShowsResult struct {
	Shows []ExportedShow `json:"shows"`
	Total int64          `json:"total"`
}

// ExportArtistsParams contains filters for artist export
type ExportArtistsParams struct {
	Limit  int
	Offset int
	Search string
}

// ExportArtistsResult contains exported artists with pagination info
type ExportArtistsResult struct {
	Artists []ExportedArtist `json:"artists"`
	Total   int64            `json:"total"`
}

// ExportVenuesParams contains filters for venue export
type ExportVenuesParams struct {
	Limit    int
	Offset   int
	Search   string
	Verified *bool
	City     string
	State    string
}

// ExportVenuesResult contains exported venues with pagination info
type ExportVenuesResult struct {
	Venues []ExportedVenue `json:"venues"`
	Total  int64           `json:"total"`
}

// DataImportRequest represents a data import request
type DataImportRequest struct {
	Shows   []ExportedShow   `json:"shows,omitempty"`
	Artists []ExportedArtist `json:"artists,omitempty"`
	Venues  []ExportedVenue  `json:"venues,omitempty"`
	DryRun  bool             `json:"dryRun"`
}

// DataImportResult contains statistics about the import operation
type DataImportResult struct {
	Shows struct {
		Total      int      `json:"total"`
		Imported   int      `json:"imported"`
		Duplicates int      `json:"duplicates"`
		Errors     int      `json:"errors"`
		Messages   []string `json:"messages"`
	} `json:"shows"`
	Artists struct {
		Total      int      `json:"total"`
		Imported   int      `json:"imported"`
		Duplicates int      `json:"duplicates"`
		Updated    int      `json:"updated"`
		Errors     int      `json:"errors"`
		Messages   []string `json:"messages"`
	} `json:"artists"`
	Venues struct {
		Total      int      `json:"total"`
		Imported   int      `json:"imported"`
		Duplicates int      `json:"duplicates"`
		Updated    int      `json:"updated"`
		Errors     int      `json:"errors"`
		Messages   []string `json:"messages"`
	} `json:"venues"`
}

// ──────────────────────────────────────────────
// Data Quality types
// ──────────────────────────────────────────────

// DataQualitySummary contains counts per data quality category.
type DataQualitySummary struct {
	Categories []DataQualityCategory `json:"categories"`
	TotalItems int                   `json:"total_items"`
}

// DataQualityCategory represents a single data quality check category.
type DataQualityCategory struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	EntityType  string `json:"entity_type"`
	Count       int    `json:"count"`
	Description string `json:"description"`
}

// DataQualityItem represents a single entity needing attention.
type DataQualityItem struct {
	EntityType string `json:"entity_type"`
	EntityID   uint   `json:"entity_id"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	Reason     string `json:"reason"`
	ShowCount  int    `json:"show_count"`
}

// ──────────────────────────────────────────────
// Analytics types
// ──────────────────────────────────────────────

// MonthlyCount represents a count for a specific month.
type MonthlyCount struct {
	Month string `json:"month"` // "2026-01", "2026-02", etc.
	Count int    `json:"count"`
}

// GrowthMetricsResponse contains time-series entity growth over N months.
type GrowthMetricsResponse struct {
	Shows    []MonthlyCount `json:"shows"`
	Artists  []MonthlyCount `json:"artists"`
	Venues   []MonthlyCount `json:"venues"`
	Releases []MonthlyCount `json:"releases"`
	Labels   []MonthlyCount `json:"labels"`
	Users    []MonthlyCount `json:"users"`
}

// EngagementMetric represents an engagement count for a specific month.
type EngagementMetric struct {
	Month string `json:"month"`
	Count int    `json:"count"`
}

// EngagementMetricsResponse contains monthly engagement metrics.
type EngagementMetricsResponse struct {
	Bookmarks       []EngagementMetric `json:"bookmarks"`
	TagsAdded       []EngagementMetric `json:"tags_added"`
	TagVotes        []EngagementMetric `json:"tag_votes"`
	CollectionItems []EngagementMetric `json:"collection_items"`
	Requests        []EngagementMetric `json:"requests"`
	RequestVotes    []EngagementMetric `json:"request_votes"`
	Revisions       []EngagementMetric `json:"revisions"`
	Follows         []EngagementMetric `json:"follows"`
	// Saves counts show saves specifically. It overlaps with Bookmarks (which
	// spans save + bookmark across all entity types) on purpose: Bookmarks is
	// the coarse engagement total, Saves isolates the show-radar signal that
	// replaced going/interested.
	Saves []EngagementMetric `json:"saves"`
}

// TopContributor represents a user ranked by contribution count.
type TopContributor struct {
	UserID      uint   `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name,omitempty"`
	Count       int    `json:"count"`
}

// WeeklyContributions represents contributions for a specific week.
type WeeklyContributions struct {
	Week  string `json:"week"` // "2026-W10"
	Count int    `json:"count"`
}

// CommunityHealthResponse contains community health metrics.
type CommunityHealthResponse struct {
	ActiveContributors30d  int                   `json:"active_contributors_30d"`
	ContributionsPerWeek   []WeeklyContributions `json:"contributions_per_week"`
	RequestFulfillmentRate float64               `json:"request_fulfillment_rate"`
	NewCollections30d      int                   `json:"new_collections_30d"`
	TopContributors        []TopContributor      `json:"top_contributors"`
}

// DataQualityTrendsResponse contains data quality trend metrics over time.
type DataQualityTrendsResponse struct {
	ShowsApproved          []MonthlyCount `json:"shows_approved"`
	ShowsRejected          []MonthlyCount `json:"shows_rejected"`
	PendingReviewCount     int            `json:"pending_review_count"`
	ArtistsWithoutReleases int            `json:"artists_without_releases"`
	InactiveVenues90d      int            `json:"inactive_venues_90d"`
}

// ──────────────────────────────────────────────
// Show Report Service Interface
// ──────────────────────────────────────────────

// ShowReportServiceInterface defines the contract for show report operations.
type ShowReportServiceInterface interface {
	CreateReport(userID, showID uint, reportType string, details *string) (*ShowReportResponse, error)
	GetUserReportForShow(userID, showID uint) (*ShowReportResponse, error)
	GetPendingReports(limit, offset int) ([]*ShowReportResponse, int64, error)
	DismissReport(reportID, adminID uint, notes *string) (*ShowReportResponse, error)
	ResolveReport(reportID, adminID uint, notes *string) (*ShowReportResponse, error)
	ResolveReportWithFlag(reportID, adminID uint, notes *string, setShowFlag bool) (*ShowReportResponse, error)
	GetReportByID(reportID uint) (*communitym.ShowReport, error)
}

// ──────────────────────────────────────────────
// Audit Log Service Interface
// ──────────────────────────────────────────────

// AuditLogServiceInterface defines the contract for audit log operations.
type AuditLogServiceInterface interface {
	LogAction(actorID uint, action string, entityType string, entityID uint, metadata map[string]interface{})
	// LogEntityEdit records a direct content-edit on a knowledge-graph entity
	// in entity_edit_audit_logs (PSY-618). This is the canonical writer for
	// every "user edited an entity" event; do NOT call LogAction with
	// "edit_<type>" for these — that table is moderation/creation events
	// only.
	LogEntityEdit(actorID uint, entityType string, entityID uint, metadata map[string]interface{})
	GetAuditLogs(limit, offset int, filters AuditLogFilters) ([]*AuditLogResponse, int64, error)
}

// ──────────────────────────────────────────────
// API Token Service Interface
// ──────────────────────────────────────────────

// APITokenServiceInterface defines the contract for API token operations.
type APITokenServiceInterface interface {
	CreateToken(userID uint, description *string, expirationDays int) (*APITokenCreateResponse, error)
	ValidateToken(plainToken string) (*authm.User, *adminm.APIToken, error)
	ListTokens(userID uint) ([]APITokenResponse, error)
	RevokeToken(userID uint, tokenID uint) error
	GetToken(userID uint, tokenID uint) (*APITokenResponse, error)
	CleanupExpiredTokens() (int64, error)
}

// ──────────────────────────────────────────────
// Data Sync Service Interface
// ──────────────────────────────────────────────

// DataSyncServiceInterface defines the contract for data export/import operations.
type DataSyncServiceInterface interface {
	ExportShows(params ExportShowsParams) (*ExportShowsResult, error)
	ExportArtists(params ExportArtistsParams) (*ExportArtistsResult, error)
	ExportVenues(params ExportVenuesParams) (*ExportVenuesResult, error)
	ImportData(req DataImportRequest) (*DataImportResult, error)
}

// ──────────────────────────────────────────────
// Admin Stats Service Interface
// ──────────────────────────────────────────────

// AdminStatsServiceInterface defines the contract for admin statistics operations.
type AdminStatsServiceInterface interface {
	GetDashboardStats() (*AdminDashboardStats, error)
	GetRecentActivity() (*ActivityFeedResponse, error)
}

// ──────────────────────────────────────────────
// Revision Service Interface
// ──────────────────────────────────────────────

// The caller a revision read is answered for is a RevisionViewer, declared in
// show_visibility.go as an alias of the ShowViewer every show gate shares.

// ErrRevisionEntityHidden reports that the entity a revision read names is one
// the viewer is not allowed to see at all, so its history must not be served.
//
// Distinct from "no such revision" only INSIDE the service. The handler maps it
// to the same 404 an absent entity gets, deliberately: a caller who could tell
// "hidden" from "absent" could enumerate unpublished shows.
var ErrRevisionEntityHidden = errors.New("revision entity not visible to viewer")

// RevisionServiceInterface defines the contract for revision history operations.
type RevisionServiceInterface interface {
	RecordRevision(entityType string, entityID uint, userID uint, changes []adminm.FieldChange, summary string) error
	RecordRevisionByDeletedAuthor(entityType string, entityID uint, changes []adminm.FieldChange, summary string) error
	// The three read methods take the caller the served copy is redacted and
	// gated for. RevisionViewer{} is the public view; see RevisionViewer.
	//
	// Two policies ride this parameter, and they are not the same shape.
	// FIELD-level masking hides an unverified venue's address inside a
	// revision that is still served (PSY-1717). ENTITY-level gating suppresses
	// a non-approved show's revisions outright, mirroring GET /shows/{id}
	// (PSY-1715): GetEntityHistory returns ErrRevisionEntityHidden, GetRevision
	// returns (nil, nil), and GetUserRevisions omits the rows from both the
	// page and its total.
	GetEntityHistory(entityType string, entityID uint, limit, offset int, viewer RevisionViewer) ([]adminm.Revision, int64, error)
	GetRevision(revisionID uint, viewer RevisionViewer) (*adminm.Revision, error)
	GetUserRevisions(userID uint, limit, offset int, viewer RevisionViewer) ([]adminm.Revision, int64, error)
	// Rollback restores every field of a revision that passes the apply-side
	// gates and reports the ones it refused. See RollbackResult. A nil error
	// means a non-nil result.
	Rollback(ctx context.Context, revisionID uint, adminUserID uint) (*RollbackResult, error)
}

// RollbackSkippedField names one field a rollback declined to restore, with the
// refusal message the gate produced for it.
type RollbackSkippedField struct {
	Field  string `json:"field" doc:"Field that was not restored"`
	Reason string `json:"reason" doc:"Why the stored previous value was refused"`
}

// RollbackResult reports what a rollback actually did.
//
// A rollback is per FIELD, not per revision: the values it writes come from
// revisions.field_changes, and a stored value can be one the apply-side gates
// refuse (the URL rules in particular, since an old_value written before the
// submit-time derivation was contributor input that nothing validated). Refusing
// the whole revision made one such field block the undo of every honest field
// recorded beside it, which let a contributor deny undo of their own edit.
//
// So both halves are always reported and neither is optional: a partial rollback
// that did not name what it skipped would leave an admin believing they had
// undone an edit they had only half undone. A rollback that can restore NOTHING
// is an error rather than a result, because there is no undo to report.
//
// Both slices are non-nil on every result this service returns. The generated
// client types still declare them nullable, because that is how a Go slice is
// published, so a client that has not read this still needs its own fallback.
type RollbackResult struct {
	AppliedFields []string               `json:"applied_fields" doc:"Fields restored to their previous values"`
	SkippedFields []RollbackSkippedField `json:"skipped_fields" doc:"Fields left unchanged, with the reason for each"`
}

// SkippedFieldNames lists just the refused field names, for the places that name
// the fields without room for a reason each: the structured log and the summary
// of the revision a partial rollback records.
func (r RollbackResult) SkippedFieldNames() []string {
	names := make([]string, 0, len(r.SkippedFields))
	for _, s := range r.SkippedFields {
		names = append(names, s.Field)
	}
	return names
}

// BandcampProfileFillerInterface is the narrow contract the pending-edit approval
// flow uses to resolve a newly-set artist Bandcamp PROFILE root → an embed
// (PSY-1190 fill-when-empty), without coupling the admin service to the full
// catalog ArtistService. Satisfied by *catalog.ArtistService.
type BandcampProfileFillerInterface interface {
	FillProfileResolvedEmbedFromBandcamp(artistID uint, profileURL string)
}

// ──────────────────────────────────────────────
// Data Quality Service Interface
// ──────────────────────────────────────────────

// DataQualityServiceInterface defines the contract for data quality dashboard operations.
type DataQualityServiceInterface interface {
	GetSummary() (*DataQualitySummary, error)
	GetCategoryItems(category string, limit, offset int) ([]*DataQualityItem, int64, error)
	// GetContributeSummary returns the standard data-quality categories plus
	// the viewer-aware "Loose Ends" contribution categories (PSY-1483):
	// followed-artist and charting-artist gap lists. viewerID is the
	// authenticated user id, or nil for anonymous callers (the followed list
	// is authed-only and omitted when nil).
	GetContributeSummary(viewerID *uint) (*DataQualitySummary, error)
	// GetContributeCategoryItems returns paginated items for a contribution
	// category, including the viewer-aware Loose Ends categories. viewerID is
	// the authenticated user id, or nil for anonymous callers.
	GetContributeCategoryItems(category string, viewerID *uint, limit, offset int) ([]*DataQualityItem, int64, error)
}

// ──────────────────────────────────────────────
// Analytics Service Interface
// ──────────────────────────────────────────────

// AnalyticsServiceInterface defines the contract for platform analytics dashboard operations.
type AnalyticsServiceInterface interface {
	GetGrowthMetrics(months int) (*GrowthMetricsResponse, error)
	GetEngagementMetrics(months int) (*EngagementMetricsResponse, error)
	GetCommunityHealth() (*CommunityHealthResponse, error)
	GetDataQualityTrends(months int) (*DataQualityTrendsResponse, error)
}
