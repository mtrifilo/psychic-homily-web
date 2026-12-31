package contracts

import "time"

// ──────────────────────────────────────────────
// Label types
// ──────────────────────────────────────────────

// CreateLabelRequest represents the data needed to create a new label
type CreateLabelRequest struct {
	Name        string  `json:"name" validate:"required"`
	City        *string `json:"city"`
	State       *string `json:"state"`
	Country     *string `json:"country"`
	FoundedYear *int    `json:"founded_year"`
	Status      string  `json:"status"`
	Description *string `json:"description"`
	Instagram   *string `json:"instagram"`
	Facebook    *string `json:"facebook"`
	Twitter     *string `json:"twitter"`
	YouTube     *string `json:"youtube"`
	Spotify     *string `json:"spotify"`
	SoundCloud  *string `json:"soundcloud"`
	Bandcamp    *string `json:"bandcamp"`
	Website     *string `json:"website"`
	ImageURL    *string `json:"image_url"`
}

// UpdateLabelRequest represents the data that can be updated on a label
type UpdateLabelRequest struct {
	Name        *string `json:"name"`
	City        *string `json:"city"`
	State       *string `json:"state"`
	Country     *string `json:"country"`
	FoundedYear *int    `json:"founded_year"`
	Status      *string `json:"status"`
	Description *string `json:"description"`
	ImageURL    *string `json:"image_url"`
	Instagram   *string `json:"instagram"`
	Facebook    *string `json:"facebook"`
	Twitter     *string `json:"twitter"`
	YouTube     *string `json:"youtube"`
	Spotify     *string `json:"spotify"`
	SoundCloud  *string `json:"soundcloud"`
	Bandcamp    *string `json:"bandcamp"`
	Website     *string `json:"website"`
	// BackCatalogueCheckedOn is a day as YYYY-MM-DD, or "" to take it back.
	BackCatalogueCheckedOn *string `json:"back_catalogue_checked_on"`
}

// LabelDetailResponse represents the label data returned to clients
type LabelDetailResponse struct {
	ID           uint           `json:"id"`
	Name         string         `json:"name"`
	Slug         string         `json:"slug"`
	City         *string        `json:"city"`
	State        *string        `json:"state"`
	Country      *string        `json:"country"`
	FoundedYear  *int           `json:"founded_year"`
	Status       string         `json:"status"`
	Description  *string        `json:"description"`
	ImageURL     *string        `json:"image_url"` // Optional label logo (PSY-521)
	Social       SocialResponse `json:"social"`
	ArtistCount  int            `json:"artist_count"`
	ReleaseCount int            `json:"release_count"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
	// BackCatalogueCheckedOn is filled by UpdateLabel alone, whose answer only an
	// admin gets. The public reads of a label leave it out.
	BackCatalogueCheckedOn *string `json:"back_catalogue_checked_on,omitempty" doc:"YYYY-MM-DD. Only in the answer to an admin's update of the label, and absent while it is not set."`
}

// LabelListResponse represents a label in list views.
//
// Carries the dedup-relevant identity fields so the `ph` CLI can compare them
// against proposed values and avoid spurious UPDATEs on re-ingest (PSY-1157).
// PSY-1179 widened this to the FULL social set + founded_year so label-social
// enrichment round-trips on re-ingest (previously only website/bandcamp were
// carried, so the other socials + founded_year read empty and forced a spurious
// update every run). The primary consumer of these flat list socials is the
// `ph` CLI dedup (searchLabels). The social fields live under the model's
// embedded Social struct; they're flattened here to match this response's
// existing flat convention (PSY-1157) rather than nesting a `social` object like
// LabelDetailResponse — an additive, non-breaking change for existing consumers.
type LabelListResponse struct {
	ID           uint    `json:"id"`
	Name         string  `json:"name"`
	Slug         string  `json:"slug"`
	City         *string `json:"city"`
	State        *string `json:"state"`
	Country      *string `json:"country"`
	FoundedYear  *int    `json:"founded_year"`
	Website      *string `json:"website"`
	Bandcamp     *string `json:"bandcamp"`
	Instagram    *string `json:"instagram"`
	Facebook     *string `json:"facebook"`
	Twitter      *string `json:"twitter"`
	YouTube      *string `json:"youtube"`
	Spotify      *string `json:"spotify"`
	SoundCloud   *string `json:"soundcloud"`
	Description  *string `json:"description"`
	Status       string  `json:"status"`
	ArtistCount  int     `json:"artist_count"`
	ReleaseCount int     `json:"release_count"`
	// UpcomingShowCount and Artists are set together, and only when
	// LabelListPage.IncludeUpcoming asked for them: absent means not asked, never
	// zero or none.
	UpcomingShowCount *int              `json:"upcoming_show_count,omitempty" doc:"Upcoming shows by the label's roster artists, each show once: total_shows of GET /labels/{label_id}/shows. Present only with include_upcoming."`
	Artists           []LabelListArtist `json:"artists,omitzero" nullable:"false" doc:"Up to three roster artists: the ones playing soonest, soonest first, or the first by name when upcoming_show_count is 0. Empty for an empty roster. Present only with include_upcoming."`
}

// LabelListArtist is a roster artist named on a label's list row.
type LabelListArtist struct {
	ID   uint   `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// LabelListSort is a row order of the labels list. Every order ends on the
// label id, so pages never overlap or skip a row.
type LabelListSort string

const (
	LabelListSortName     LabelListSort = "name"     // alphabetical; the default
	LabelListSortUpcoming LabelListSort = "upcoming" // most upcoming shows first, then by name
)

// LabelListPage selects and orders a page of the labels list.
type LabelListPage struct {
	// Sort is LabelListSortName when empty.
	Sort LabelListSort
	// IncludeUpcoming fills UpcomingShowCount and Artists on every row. Off by
	// default because it costs an aggregate over upcoming shows, which readers of
	// the whole list do not print.
	IncludeUpcoming bool
	// Limit of zero returns every row from Offset on.
	Limit  int
	Offset int
}

// LabelNearShowCount is how many upcoming shows a label has in a set of cities.
type LabelNearShowCount struct {
	LabelID   uint  `json:"label_id"`
	ShowCount int64 `json:"show_count" doc:"Upcoming shows in the asked cities: near.total of GET /labels/{label_id}/shows"`
}

// LabelNearShowCountsReader counts labels' upcoming shows in a visitor's cities.
type LabelNearShowCountsReader interface {
	// GetLabelNearShowCounts returns one entry, by label id, for each of labelIDs
	// with an upcoming show in cities. Labels without one are left out, and so
	// are unknown ids. No cities means no entries.
	GetLabelNearShowCounts(labelIDs []uint, cities []CityStateFilter) ([]LabelNearShowCount, error)
}

// LabelRosterSort is a row order of a label's paged roster. Every order ends on
// the artist id, so pages never split or repeat a row on unchanged data.
type LabelRosterSort string

const (
	LabelRosterSortSoonest LabelRosterSort = "soonest" // artists with an upcoming show first, soonest first, then by name; the default
	LabelRosterSortName    LabelRosterSort = "name"    // alphabetical
)

// LabelArtistResponse represents an artist on a label's roster (artist_labels).
//
// UpcomingShowCount and NextShow come from one row set, so
// UpcomingShowCount > 0 and NextShow != nil are the same fact. Upcoming is the
// artist page's rule (approved, on or after today in the venue's own zone)
// narrowed to shows that are not cancelled: the row names a night the reader
// can go to.
type LabelArtistResponse struct {
	ID                uint    `json:"id"`
	Slug              string  `json:"slug"`
	Name              string  `json:"name"`
	City              *string `json:"city"`
	State             *string `json:"state"`
	UpcomingShowCount int     `json:"upcoming_show_count"`
	// omitempty rather than an explicit null: huma refuses nullable on a struct
	// field at registration, and without omitempty it publishes this pointer as
	// a required, non-nullable $ref. The published contract for "no upcoming
	// show" is therefore an absent field.
	NextShow *LabelArtistNextShow `json:"next_show,omitempty"`
}

// LabelArtistNextShow is a roster artist's soonest upcoming show, anywhere.
type LabelArtistNextShow struct {
	ID uint `json:"id"`
	// Slug is the canonical /shows/{slug} target; "" when the show has none, and
	// clients fall back to the id.
	Slug string `json:"slug"`
	// EventDate is the calendar date at the VENUE (YYYY-MM-DD), rendered by the
	// same expression that decided the show was upcoming, so the printed date
	// cannot contradict the filter that selected it.
	EventDate string `json:"event_date"`
	// All four venue fields come from one venue row, the primary pick that also
	// supplied the zone the date was read in. Empty when the show has no venue.
	VenueName  string `json:"venue_name"`
	VenueSlug  string `json:"venue_slug"`
	VenueCity  string `json:"venue_city"`
	VenueState string `json:"venue_state"`
}

// LabelPlayerArtist is the one roster artist whose stored Bandcamp page the
// label page plays: the first roster artist in LabelRosterSortSoonest's order
// (soonest upcoming show first, then the rest by name) holding a URL the embed resolver
// will attempt.
type LabelPlayerArtist struct {
	ID   uint   `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
	// BandcampEmbedURL is the stored Bandcamp page URL, untrimmed. Naming it here
	// reads nothing from Bandcamp: the page's player resolves it after it mounts.
	BandcampEmbedURL string `json:"bandcamp_embed_url"`
	// Absent when the artist has no upcoming show, for the reason given on
	// LabelArtistResponse.NextShow.
	NextShow *LabelArtistNextShow `json:"next_show,omitempty"`
}

// LabelReleaseResponse represents a release on a label
type LabelReleaseResponse struct {
	ID          uint    `json:"id"`
	Title       string  `json:"title"`
	Slug        string  `json:"slug"`
	ReleaseType string  `json:"release_type"`
	ReleaseYear *int    `json:"release_year"`
	ReleaseDate *string `json:"release_date" doc:"Release date as YYYY-MM-DD, or null when only the year (or nothing) is known"`
	CoverArtURL *string `json:"cover_art_url"`
	// CatalogNumber is this label's number for the release (release_labels),
	// not any other label's.
	CatalogNumber *string `json:"catalog_number"`
	// Artists are the artists the release is "by": its main credits in credit
	// position order, or its first credited artist when it has no main
	// credit. Never nil; empty when the release credits no one.
	Artists []ReleaseListArtist `json:"artists"`
}

// LabelCatalogPage selects a page of a label's catalog. A Limit of zero
// returns the whole catalog from Offset on.
type LabelCatalogPage struct {
	Limit  int
	Offset int
}

// ──────────────────────────────────────────────
// Label Service Interface
// ──────────────────────────────────────────────

// LabelServiceInterface defines the contract for label operations.
type LabelServiceInterface interface {
	CreateLabel(req *CreateLabelRequest) (*LabelDetailResponse, error)
	GetLabel(labelID uint) (*LabelDetailResponse, error)
	GetLabelBySlug(slug string) (*LabelDetailResponse, error)
	// ListLabels returns one page of the matching labels and how many match in
	// all.
	ListLabels(filters map[string]interface{}, page LabelListPage) ([]*LabelListResponse, int64, error)
	SearchLabels(query string) ([]*LabelListResponse, error)
	UpdateLabel(labelID uint, req *UpdateLabelRequest) (*LabelDetailResponse, error)
	DeleteLabel(labelID uint) error
	GetLabelRoster(labelID uint) ([]*LabelArtistResponse, error)
	GetLabelRosterPage(labelID uint, sort LabelRosterSort, limit, offset int) ([]*LabelArtistResponse, int64, error)
	// GetLabelPlayerArtist returns the roster artist the label page plays, or
	// nil when it finds no playable Bandcamp URL.
	GetLabelPlayerArtist(labelID uint) (*LabelPlayerArtist, error)
	// GetLabelCatalog returns one page of the label's releases, newest first,
	// and the size of the whole catalog.
	GetLabelCatalog(labelID uint, page LabelCatalogPage) ([]*LabelReleaseResponse, int64, error)
	AddArtistToLabel(labelID, artistID, assertedByUserID uint) error
	AddReleaseToLabel(labelID, releaseID uint, catalogNumber *string, overwriteCatalogNumber bool, assertedByUserID uint) error
}
