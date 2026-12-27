package contracts

import (
	catalogm "psychic-homily-backend/internal/models/catalog"
	"time"
)

// ──────────────────────────────────────────────
// Tag types
// ──────────────────────────────────────────────

// TagSocialResponse is a tag's outbound links. It is not SocialResponse: that
// shape has eight keys, and five of them would be permanently null here,
// describing a schema that does not exist. The key names match the other
// entities' so one read gate answers for all of them.
type TagSocialResponse struct {
	Website   *string `json:"website"`
	Instagram *string `json:"instagram"`
	Bandcamp  *string `json:"bandcamp"`
}

// TagResponse represents a tag returned to clients.
type TagResponse struct {
	ID                uint              `json:"id"`
	Name              string            `json:"name"`
	Slug              string            `json:"slug"`
	Description       *string           `json:"description,omitempty"`
	ParentID          *uint             `json:"parent_id,omitempty"`
	ParentName        string            `json:"parent_name,omitempty"`
	Category          string            `json:"category"`
	IsOfficial        bool              `json:"is_official"`
	UsageCount        int               `json:"usage_count"`
	ChildCount        int               `json:"child_count"`
	Aliases           []string          `json:"aliases,omitempty"`
	Social            TagSocialResponse `json:"social"`
	CreatedByUserID   *uint             `json:"created_by_user_id,omitempty"`
	CreatedByUsername *string           `json:"created_by_username,omitempty"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
}

// NewTagResponse projects a stored tag's OWN COLUMNS onto the wire shape.
//
// The relationship-derived fields (ParentName, CreatedByUsername, Aliases) stay
// with the callers: each read path preloads a different subset and answers
// differently when a preload is absent. What this owns is the column list, so
// a column added to Tag reaches every tag response from one place.
func NewTagResponse(tag *catalogm.Tag) TagResponse {
	return TagResponse{
		ID:          tag.ID,
		Name:        tag.Name,
		Slug:        tag.Slug,
		Description: tag.Description,
		ParentID:    tag.ParentID,
		Category:    tag.Category,
		IsOfficial:  tag.IsOfficial,
		UsageCount:  tag.UsageCount,
		ChildCount:  len(tag.Children),
		Social: TagSocialResponse{
			Website:   tag.Website,
			Instagram: tag.Instagram,
			Bandcamp:  tag.Bandcamp,
		},
		CreatedByUserID: tag.CreatedByUserID,
		CreatedAt:       tag.CreatedAt,
		UpdatedAt:       tag.UpdatedAt,
	}
}

// TagSummary is a minimal tag representation for use in parent/children/related arrays.
type TagSummary struct {
	ID         uint   `json:"id"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	Category   string `json:"category"`
	IsOfficial bool   `json:"is_official"`
	UsageCount int    `json:"usage_count"`
}

// TagUserRef is a minimal user reference for creator attribution and contributor lists.
// Username doubles as the public profile slug (users/{username}).
type TagUserRef struct {
	ID       uint   `json:"id"`
	Username string `json:"username,omitempty"`
}

// TagContributor represents a single top contributor for a tag with their application count.
type TagContributor struct {
	User  TagUserRef `json:"user"`
	Count int64      `json:"count"`
}

// TagDetailResponse is the enriched response for the tag detail page.
// It embeds TagResponse and adds description_html, parent, children, usage breakdown,
// top contributors, created_by, and related tags.
type TagDetailResponse struct {
	TagResponse
	// DescriptionHTML is the description rendered from markdown (goldmark + bluemonday).
	// Empty when there is no description.
	DescriptionHTML string `json:"description_html,omitempty"`
	// Parent is the full parent tag summary, or nil when the tag has no parent.
	Parent *TagSummary `json:"parent,omitempty"`
	// Children is the list of direct child tags (empty when the tag has no children).
	Children []TagSummary `json:"children"`
	// UsageBreakdown maps entity_type → count across all valid tag entity types.
	// Every valid entity type is present; zero-counts are included so the frontend
	// can decide whether to show or hide them.
	UsageBreakdown map[string]int64 `json:"usage_breakdown"`
	// TopContributors lists the top 5 users by count of tag applications.
	TopContributors []TagContributor `json:"top_contributors"`
	// CreatedBy is the creator's user reference, or nil when unknown.
	CreatedBy *TagUserRef `json:"created_by,omitempty"`
	// RelatedTags are the top 5 other tags that co-occur on the same tagged entities.
	RelatedTags []TagSummary `json:"related_tags"`
}

// TagListItem represents a tag in a list response.
//
// MatchedViaAlias is populated only by the tag search/autocomplete endpoint
// when the query matched a row in `tag_aliases` rather than `tags.name`. The
// field holds the specific alias that matched, so the UI can show the user
// which term was interpreted as the canonical tag ("matched `punk-rock`").
// Empty/omitted for all other list contexts.
type TagListItem struct {
	ID              uint      `json:"id"`
	Name            string    `json:"name"`
	Slug            string    `json:"slug"`
	Category        string    `json:"category"`
	IsOfficial      bool      `json:"is_official"`
	UsageCount      int       `json:"usage_count"`
	CreatedAt       time.Time `json:"created_at"`
	MatchedViaAlias string    `json:"matched_via_alias,omitempty"`
}

// TagSearchResult pairs a tag with any alias (on that tag) that matched the
// search query. MatchedAlias is empty when the name matched at least as closely
// as any alias: an alias that is the query is reported even when the name
// contains the query, and is not reported when the name is the query too.
type TagSearchResult struct {
	Tag          catalogm.Tag
	MatchedAlias string
}

// EntityTagResponse represents a tag applied to an entity with vote info.
//
// Attribution fields (PSY-479): AddedByUserID, AddedByUsername, and AddedAt
// are always populated from the entity_tags row. Both AddedByUserID and
// AddedAt use pointer types so the JSON encodes null (not the zero value)
// when an association predates user attribution or the FK has been broken
// by a soft-delete fixup. AddedByUsername is *string for the same reason —
// older seed rows can have a valid user_id whose user has username=null
// (e.g. accounts that never set one). The frontend hover card renders a
// "Source: system seed" line in those null cases instead of suppressing
// attribution entirely.
type EntityTagResponse struct {
	TagID           uint       `json:"tag_id"`
	Name            string     `json:"name"`
	Slug            string     `json:"slug"`
	Category        string     `json:"category"`
	IsOfficial      bool       `json:"is_official"`
	Upvotes         int        `json:"upvotes"`
	Downvotes       int        `json:"downvotes"`
	WilsonScore     float64    `json:"wilson_score"`
	UserVote        *int       `json:"user_vote,omitempty"`
	AddedByUserID   *uint      `json:"added_by_user_id"`
	AddedByUsername *string    `json:"added_by_username"`
	AddedAt         *time.Time `json:"added_at"`
}

// TaggedEntityItem represents a single entity tagged with a given tag.
//
// PSY-485: extended with optional per-entity-type fields so the tag detail
// page can render proper entity cards (image/city/upcoming count for
// artists, verified badge + city for venues, date range/edition for
// festivals, etc.) instead of bare links. Fields are populated only when
// applicable to the entity type and otherwise omitted from the response.
type TaggedEntityItem struct {
	EntityType string `json:"entity_type"`
	EntityID   uint   `json:"entity_id"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	// Common location (artist, venue, label, festival).
	City  string `json:"city,omitempty"`
	State string `json:"state,omitempty"`
	// Venue-specific.
	Verified *bool `json:"verified,omitempty"`
	// Artist/venue-specific.
	UpcomingShowCount *int `json:"upcoming_show_count,omitempty"`
	// Festival-specific.
	EditionYear *int   `json:"edition_year,omitempty"`
	StartDate   string `json:"start_date,omitempty"`
	EndDate     string `json:"end_date,omitempty"`
	// Status applies to festivals (announced/confirmed/cancelled/completed)
	// and labels (active/inactive/defunct).
	Status string `json:"status,omitempty"`
	// Counts populated for festivals (artists in lineup) and labels
	// (artists on roster, releases in catalog).
	ArtistCount  *int `json:"artist_count,omitempty"`
	ReleaseCount *int `json:"release_count,omitempty"`
	VenueCount   *int `json:"venue_count,omitempty"`
	// Release-specific.
	ReleaseType string `json:"release_type,omitempty"`
	ReleaseYear *int   `json:"release_year,omitempty"`
	CoverArtURL string `json:"cover_art_url,omitempty"`
	// Show-specific.
	EventDate     string `json:"event_date,omitempty"`
	VenueName     string `json:"venue_name,omitempty"`
	VenueSlug     string `json:"venue_slug,omitempty"`
	HeadlinerName string `json:"headliner_name,omitempty"`
	HeadlinerSlug string `json:"headliner_slug,omitempty"`
}

// TagIntersectionGroup is the per-entity-type slice of a cross-entity tag
// intersection (PSY-995): the total number of entities of EntityType that
// match the tag intersection, plus a small preview (page 1 of the per-type
// "show all" browse). Count is the full match count even when len(Preview)
// is clamped to the request's preview_limit.
type TagIntersectionGroup struct {
	EntityType string             `json:"entity_type"`
	Count      int64              `json:"count"`
	Preview    []TaggedEntityItem `json:"preview"`
}

// TagIntersectionResponse is the body of GET /tags/intersection (PSY-995).
//
// Tags echoes the resolved input tags (in request order) so the chip UI can
// render canonical names. TagMatch is "all" (AND) or "any" (OR). Groups
// contains one entry per valid tag entity type — including zero-count groups
// (complete keyset, mirroring GetTagDetail.UsageBreakdown) so the frontend
// decides which sections to show or hide. Groups are returned in the canonical
// TagEntityTypes order.
type TagIntersectionResponse struct {
	Tags     []TagSummary           `json:"tags"`
	TagMatch string                 `json:"tag_match"`
	Groups   []TagIntersectionGroup `json:"groups"`
}

// Intersection preview-limit policy (PSY-995) — the single source of truth
// shared by the handler (which clamps the request value) and the service
// (which floors a non-positive value for direct, non-HTTP callers). Keep the
// handler's `maximum:"12"` query-param schema tag in sync with
// MaxIntersectionPreviewLimit.
const (
	DefaultIntersectionPreviewLimit = 4
	MaxIntersectionPreviewLimit     = 12
)

// ClampIntersectionPreviewLimit applies the default (for non-positive input)
// and the upper bound.
func ClampIntersectionPreviewLimit(n int) int {
	if n <= 0 {
		return DefaultIntersectionPreviewLimit
	}
	if n > MaxIntersectionPreviewLimit {
		return MaxIntersectionPreviewLimit
	}
	return n
}

// UnknownTagSlugError is returned by IntersectEntitiesByTags when a requested
// tag slug does not resolve to an existing tag. The handler maps it to a 400
// (naming the offending slug) rather than a 500, so the caller can fix the URL.
type UnknownTagSlugError struct{ Slug string }

func (e *UnknownTagSlugError) Error() string { return "unknown tag slug: " + e.Slug }

// TagAliasResponse represents a tag alias returned to clients.
type TagAliasResponse struct {
	ID        uint      `json:"id"`
	Alias     string    `json:"alias"`
	CreatedAt time.Time `json:"created_at"`
}

// TagAliasListing represents a global alias listing row, pairing an alias
// with its canonical tag for the admin-wide alias management UI.
type TagAliasListing struct {
	ID            uint      `json:"id"`
	Alias         string    `json:"alias"`
	TagID         uint      `json:"tag_id"`
	TagName       string    `json:"tag_name"`
	TagSlug       string    `json:"tag_slug"`
	TagCategory   string    `json:"tag_category"`
	TagIsOfficial bool      `json:"tag_is_official"`
	CreatedAt     time.Time `json:"created_at"`
}

// BulkAliasImportItem is one row of a bulk alias import request.
// Admins submit `{alias, canonical}` pairs; canonical can be a tag
// slug or exact name (case-insensitive match).
type BulkAliasImportItem struct {
	Alias     string `json:"alias"`
	Canonical string `json:"canonical"`
}

// BulkAliasImportSkipped describes a single row that was rejected
// during a bulk import so the admin UI can surface per-row errors.
type BulkAliasImportSkipped struct {
	Row       int    `json:"row"`
	Alias     string `json:"alias"`
	Canonical string `json:"canonical"`
	Reason    string `json:"reason"`
}

// BulkAliasImportResult summarizes the outcome of a bulk alias import.
type BulkAliasImportResult struct {
	Imported int                      `json:"imported"`
	Skipped  []BulkAliasImportSkipped `json:"skipped"`
}

// MergeTagsPreview summarizes what a merge would do, without actually doing it.
// Populated by the preview endpoint so the admin dialog can confirm before
// committing. Counts reflect the state at preview time; concurrent writes
// could make the actual merge differ slightly.
//
// MovedUpvotes / MovedDownvotes (PSY-487) split the MovedVotes total by sign
// so the dialog can render the human-friendly format the moderator spec
// describes ("Merging will move 1 entity application, 2 upvotes, 0 downvotes,
// 0 aliases into 'shoegaze'."). MovedVotes is kept for backward compat and
// always equals MovedUpvotes + MovedDownvotes.
type MergeTagsPreview struct {
	MovedEntityTags    int64  `json:"moved_entity_tags"`
	MovedVotes         int64  `json:"moved_votes"`
	MovedUpvotes       int64  `json:"moved_upvotes"`
	MovedDownvotes     int64  `json:"moved_downvotes"`
	SkippedEntityTags  int64  `json:"skipped_entity_tags"`
	SkippedVotes       int64  `json:"skipped_votes"`
	SourceAliasesCount int64  `json:"source_aliases_count"`
	SourceName         string `json:"source_name"`
	TargetName         string `json:"target_name"`
	// DiscardedLinks is every outbound link the merge destroys: the columns both
	// tags hold with different values, which no merge rule can keep.
	DiscardedLinks []MergeTagsDiscardedLink `json:"discarded_links"`
}

// MergeTagsDiscardedLink is one outbound link a merge destroys: the target
// already answers for that column with a different value, and the source row is
// deleted carrying its own.
type MergeTagsDiscardedLink struct {
	Field       string `json:"field"`
	SourceValue string `json:"source_value"`
	TargetValue string `json:"target_value"`
}

// MergeTagsResult summarizes what happened during a merge.
type MergeTagsResult struct {
	MovedEntityTags   int64 `json:"moved_entity_tags"`
	MovedVotes        int64 `json:"moved_votes"`
	SkippedEntityTags int64 `json:"skipped_entity_tags"`
	SkippedVotes      int64 `json:"skipped_votes"`
	AliasCreated      bool  `json:"alias_created"`
	MovedAliases      int64 `json:"moved_aliases"`
}

// LowQualityTagQueueItem is one row in the admin low-quality-tag review queue.
// Reasons are human-readable identifiers describing which criteria triggered
// inclusion ("orphaned", "aging_unused", "downvoted", "short_name", "long_name").
type LowQualityTagQueueItem struct {
	TagListItem
	Upvotes   int64    `json:"upvotes"`
	Downvotes int64    `json:"downvotes"`
	Reasons   []string `json:"reasons"`
}

// LowQualityTagQueueResponse is the paginated response for the admin queue.
type LowQualityTagQueueResponse struct {
	Tags  []LowQualityTagQueueItem `json:"tags"`
	Total int64                    `json:"total"`
}

// BulkLowQualityTagActionResult summarizes what a bulk action did so the
// admin UI can surface accurate "snoozed N, M not found" feedback (PSY-487).
// Action mirrors the verb that was requested ("snooze" / "delete" /
// "mark_official"), so the same struct can drive both the toast and the
// audit log entry.
type BulkLowQualityTagActionResult struct {
	Action    string `json:"action"`
	Requested int64  `json:"requested"`
	Affected  int64  `json:"affected"`
	NotFound  int64  `json:"not_found"`
}

// TagServiceInterface defines the contract for tag operations.
type TagServiceInterface interface {
	// CRUD
	CreateTag(name string, description *string, parentID *uint, category string, isOfficial bool, userID *uint, links catalogm.TagLinks) (*catalogm.Tag, error)
	GetTag(tagID uint) (*catalogm.Tag, error)
	GetTagBySlug(slug string) (*catalogm.Tag, error)
	// ListTags returns tags with optional filters/sort. When entityType is
	// non-empty, each returned tag's UsageCount is overridden with the count
	// of entity_tags rows for that specific entity type (PSY-484). The
	// persisted tags.usage_count is never mutated. Two types count through the
	// lineup instead: "show" is the distinct approved UPCOMING shows billing a
	// tagged artist, "festival" the distinct festivals doing so. cities scopes the count to
	// a set of (city, state) pairs and is honoured only for entityType=="show"
	// (PSY-982); pass nil when no city filter is active.
	ListTags(category string, search string, parentID *uint, sort string, limit, offset int, entityType string, cities []CityStateFilter) ([]catalogm.Tag, int64, error)
	UpdateTag(tagID uint, name *string, description *string, parentID *uint, category *string, isOfficial *bool, links catalogm.TagLinks) (*catalogm.Tag, error)
	DeleteTag(tagID uint) error

	// Entity tagging

	// AddTagToEntity: userID is the user asking. Any user may tag any entity
	// type but a collection, which takes its creator, any user when it is public
	// and collaborative, or an admin when it is public. Tier-gated categories
	// ask for the trusted tier on top. Callers must check that the user may see
	// the entity.
	AddTagToEntity(tagID uint, tagName string, entityType string, entityID uint, userID uint, category string) (*catalogm.EntityTag, error)
	// RemoveTagFromEntity: userID is the user asking. Only the user who applied
	// the tag, the creator of the collection it is on, or an admin may remove it;
	// a tier-gated category asks for the trusted tier instead, collection
	// creators included. Callers must check that the user may see the entity.
	RemoveTagFromEntity(tagID uint, entityType string, entityID uint, userID uint) error
	ListEntityTags(entityType string, entityID uint, userID uint) ([]EntityTagResponse, error)

	// Voting
	VoteOnTag(tagID uint, entityType string, entityID uint, userID uint, isUpvote bool) error
	RemoveTagVote(tagID uint, entityType string, entityID uint, userID uint) error

	// Aliases
	CreateAlias(tagID uint, alias string) (*catalogm.TagAlias, error)
	DeleteAlias(aliasID uint) error
	ListAliases(tagID uint) ([]catalogm.TagAlias, error)
	ResolveAlias(alias string) (*catalogm.Tag, error)
	ListAllAliases(search string, limit, offset int) ([]TagAliasListing, int64, error)
	BulkImportAliases(items []BulkAliasImportItem) (*BulkAliasImportResult, error)

	// Merge
	MergeTags(sourceID, targetID uint, actorUserID uint) (*MergeTagsResult, error)
	PreviewMergeTags(sourceID, targetID uint) (*MergeTagsPreview, error)

	// Hierarchy (genre-only)
	GetTagAncestors(tagID uint) ([]*catalogm.Tag, error)
	GetTagChildren(tagID uint) ([]*catalogm.Tag, error)
	GetGenreHierarchy() ([]*catalogm.Tag, error)
	SetTagParent(tagID uint, parentID *uint, actorUserID uint) error

	// Tag entities
	GetTagEntities(tagID uint, entityType string, limit, offset int) ([]TaggedEntityItem, int64, error)

	// Cross-entity tag intersection (PSY-995): entities matching ≥2 tags,
	// grouped by entity type with per-type count + preview. Validates the slugs
	// itself — an unknown slug returns *UnknownTagSlugError (the handler maps it
	// to 400). matchAny=false ⇒ AND, true ⇒ OR.
	IntersectEntitiesByTags(tagSlugs []string, matchAny bool, previewLimit int) (*TagIntersectionResponse, error)

	// Tag detail enrichment
	GetTagDetail(tagID uint) (*TagDetailResponse, error)

	// Low-quality queue (PSY-310)
	GetLowQualityTagQueue(limit, offset int) (*LowQualityTagQueueResponse, error)
	SnoozeLowQualityTag(tagID uint, actorUserID uint) error

	// Bulk admin actions on the low-quality queue (PSY-487).
	// Action verbs: "snooze", "delete", "mark_official".
	BulkActionLowQualityTags(action string, tagIDs []uint) (*BulkLowQualityTagActionResult, error)

	// Utility
	SearchTags(query string, limit int, category string) ([]TagSearchResult, error)
	GetTrendingTags(limit int, category string) ([]catalogm.Tag, error)
	PruneDownvotedTags() (int64, error)
}
