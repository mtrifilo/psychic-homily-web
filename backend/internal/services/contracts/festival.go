package contracts

import (
	"encoding/json"
	"time"
)

// ──────────────────────────────────────────────
// Festival types
// ──────────────────────────────────────────────

// CreateFestivalRequest represents the data needed to create a new festival
type CreateFestivalRequest struct {
	Name         string           `json:"name" validate:"required"`
	SeriesSlug   string           `json:"series_slug" validate:"required"`
	EditionYear  int              `json:"edition_year" validate:"required"`
	Description  *string          `json:"description"`
	LocationName *string          `json:"location_name"`
	City         *string          `json:"city"`
	State        *string          `json:"state"`
	Country      *string          `json:"country"`
	StartDate    string           `json:"start_date" validate:"required"`
	EndDate      string           `json:"end_date" validate:"required"`
	Website      *string          `json:"website"`
	TicketURL    *string          `json:"ticket_url"`
	FlyerURL     *string          `json:"flyer_url"`
	Status       string           `json:"status"`
	Social       *json.RawMessage `json:"social"`
	// LineupOrder is "source", "set_time" or "unknown"; empty means "unknown".
	LineupOrder string `json:"lineup_order"`
	// CancelledSourceURL is the page that says the edition was cancelled:
	// required with Status "cancelled", refused with any other.
	CancelledSourceURL *string `json:"cancelled_source_url"`
}

// UpdateFestivalRequest represents the data that can be updated on a festival.
// Setting Status to "cancelled" needs CancelledSourceURL; setting any other
// status drops the stored source.
type UpdateFestivalRequest struct {
	Name         *string          `json:"name"`
	SeriesSlug   *string          `json:"series_slug"`
	EditionYear  *int             `json:"edition_year"`
	Description  *string          `json:"description"`
	LocationName *string          `json:"location_name"`
	City         *string          `json:"city"`
	State        *string          `json:"state"`
	Country      *string          `json:"country"`
	StartDate    *string          `json:"start_date"`
	EndDate      *string          `json:"end_date"`
	Website      *string          `json:"website"`
	TicketURL    *string          `json:"ticket_url"`
	FlyerURL     *string          `json:"flyer_url"`
	Status       *string          `json:"status"`
	Social       *json.RawMessage `json:"social"`
	LineupOrder  *string          `json:"lineup_order"`

	CancelledSourceURL *string `json:"cancelled_source_url"`
}

// FestivalDetailResponse represents the festival data returned to clients
type FestivalDetailResponse struct {
	ID           uint             `json:"id"`
	Name         string           `json:"name"`
	Slug         string           `json:"slug"`
	SeriesSlug   string           `json:"series_slug"`
	EditionYear  int              `json:"edition_year"`
	Description  *string          `json:"description"`
	LocationName *string          `json:"location_name"`
	City         *string          `json:"city"`
	State        *string          `json:"state"`
	Country      *string          `json:"country"`
	StartDate    string           `json:"start_date"`
	EndDate      string           `json:"end_date"`
	Website      *string          `json:"website"`
	TicketURL    *string          `json:"ticket_url"`
	FlyerURL     *string          `json:"flyer_url"`
	Status       string           `json:"status"`
	Social       *json.RawMessage `json:"social"`
	// LineupOrder says what each lineup row's position means: "source" (the
	// order on the poster or lineup page), "set_time" (earliest to latest
	// within each day) or "unknown" (none known; A to Z).
	LineupOrder string `json:"lineup_order"`

	CancelledSourceURL *string                        `json:"cancelled_source_url" doc:"The page that says the edition was cancelled. Set only when status is cancelled; null there when none was recorded."`
	CancelledDays      []FestivalCancelledDayResponse `json:"cancelled_days" doc:"The days that were cancelled, first day first. A day is listed whether or not any act is dated to it."`

	ArtistCount          int       `json:"artist_count" doc:"Artists on the lineup, cancelled ones included"`
	CancelledArtistCount int       `json:"cancelled_artist_count" doc:"Artists whose every appearance was cancelled, by the act, its day or the edition. artist_count less this is the number not cancelled."`
	VenueCount           int       `json:"venue_count"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// FestivalCancelledDayResponse is one cancelled day of a festival.
type FestivalCancelledDayResponse struct {
	DayDate   string `json:"day_date" doc:"The cancelled day (YYYY-MM-DD)"`
	SourceURL string `json:"source_url" doc:"The page that says the day was cancelled"`
}

// FestivalListResponse represents a festival in list views
type FestivalListResponse struct {
	ID          uint    `json:"id"`
	Name        string  `json:"name"`
	Slug        string  `json:"slug"`
	SeriesSlug  string  `json:"series_slug"`
	EditionYear int     `json:"edition_year"`
	City        *string `json:"city"`
	State       *string `json:"state"`
	StartDate   string  `json:"start_date"`
	EndDate     string  `json:"end_date"`
	Status      string  `json:"status"`
	ArtistCount int     `json:"artist_count"`
	VenueCount  int     `json:"venue_count"`
}

// FestivalArtistResponse is one lineup row: an artist on one day of a festival.
// An artist who played several days has one row per day, so ArtistID can repeat;
// ID identifies the row and is what the update and remove endpoints take.
//
// TextOnly marks an act with no artist page: ArtistID is nil, ArtistSlug is
// empty, and ArtistName is the act's name, to be shown without a link.
type FestivalArtistResponse struct {
	ID          uint    `json:"id"`
	ArtistID    *uint   `json:"artist_id" doc:"The artist's ID; null for a text-only act"`
	ArtistSlug  string  `json:"artist_slug" doc:"The artist's slug; empty for a text-only act"`
	ArtistName  string  `json:"artist_name" doc:"The act's name, whether or not it has an artist page"`
	TextOnly    bool    `json:"text_only" doc:"True for a non-music act listed as text: it has no artist page and must not be linked"`
	ActKind     *string `json:"act_kind" doc:"What the source calls a text-only act, in its own words (for example 'comedy'); null when it states none, and for artists"`
	BillingTier string  `json:"billing_tier"`
	Position    int     `json:"position"`
	DayDate     *string `json:"day_date"`
	Stage       *string `json:"stage"`
	SetTime     *string `json:"set_time"`
	VenueID     *uint   `json:"venue_id"`

	Cancelled          bool    `json:"cancelled" doc:"True when the act, its day or the whole edition was cancelled"`
	CancelledSourceURL *string `json:"cancelled_source_url" doc:"The page that says this act was cancelled; null when only its day or the edition was, and when nothing was"`
}

// FestivalVenueResponse represents a venue at a festival
type FestivalVenueResponse struct {
	ID        uint   `json:"id"`
	VenueID   uint   `json:"venue_id"`
	VenueName string `json:"venue_name"`
	VenueSlug string `json:"venue_slug"`
	City      string `json:"city"`
	State     string `json:"state"`
	IsPrimary bool   `json:"is_primary"`
}

// ArtistFestivalListResponse represents a festival in an artist's festival
// history. A festival is listed once however many days the artist played:
// BillingTier is the highest level stated on any of those days, DayDate the
// first day, and Stage that day's stage.
//
// Cancelled is true when every one of those days was cancelled. When only some
// were, the other fields come from the days that were not.
type ArtistFestivalListResponse struct {
	FestivalListResponse
	BillingTier string  `json:"billing_tier"`
	DayDate     *string `json:"day_date"`
	Stage       *string `json:"stage"`
	Cancelled   bool    `json:"cancelled" doc:"True when every day the artist was announced for was cancelled, by the act, the day or the edition"`
}

// AddFestivalArtistRequest represents the data needed to add an act to one day
// of a festival (DayDate nil: the day is not known). The act is either ArtistID
// or, for a text-only act, ActName with an optional ActKind; both or neither is
// refused. A nil Position means not given: the act goes to 0 when the festival's
// lineup_order is "unknown", among the acts of its day by SetTime when it is
// "set_time" and SetTime is given, else after the current last position.
type AddFestivalArtistRequest struct {
	ArtistID    uint    `json:"artist_id"`
	ActName     string  `json:"act_name"`
	ActKind     string  `json:"act_kind"`
	BillingTier string  `json:"billing_tier"`
	Position    *int    `json:"position"`
	DayDate     *string `json:"day_date"`
	Stage       *string `json:"stage"`
	SetTime     *string `json:"set_time"`
	VenueID     *uint   `json:"venue_id"`
	// CancelledSourceURL marks the act cancelled; it is the page that says so.
	CancelledSourceURL *string `json:"cancelled_source_url"`
}

// UpdateLineupEntryRequest represents the data that can be updated on a
// lineup row. Nil fields are left as they are; an empty CancelledSourceURL
// removes the cancelled mark.
type UpdateLineupEntryRequest struct {
	BillingTier *string `json:"billing_tier"`
	Position    *int    `json:"position"`
	DayDate     *string `json:"day_date"`
	Stage       *string `json:"stage"`
	SetTime     *string `json:"set_time"`
	VenueID     *uint   `json:"venue_id"`

	CancelledSourceURL *string `json:"cancelled_source_url"`
}

// AddFestivalVenueRequest represents the data needed to add a venue to a festival
type AddFestivalVenueRequest struct {
	VenueID   uint `json:"venue_id" validate:"required"`
	IsPrimary bool `json:"is_primary"`
}

// ──────────────────────────────────────────────
// Festival graph (PSY-1080) — co-bill subgraph of a single festival's lineup
// ──────────────────────────────────────────────

// FestivalGraphResponse is the payload for GET /festivals/{festival_id}/graph.
// Mirrors SceneGraphResponse field-for-field (`scene` → `festival`) so the
// frontend ForceGraphView renders either payload unchanged.
type FestivalGraphResponse struct {
	Festival FestivalGraphInfo      `json:"festival"`
	Clusters []FestivalGraphCluster `json:"clusters"`
	Nodes    []FestivalGraphNode    `json:"nodes"`
	Links    []FestivalGraphLink    `json:"links"`
}

// FestivalGraphInfo holds festival metadata for the graph response. Fields
// mirror SceneGraphInfo (slug + counts) plus festival-specific identifiers.
type FestivalGraphInfo struct {
	ID          uint   `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Year        int    `json:"year"`
	ArtistCount int    `json:"artist_count"` // lineup artists in the response (includes isolates; capped)
	EdgeCount   int    `json:"edge_count"`   // total edges in the response (post type-filter)
}

// FestivalGraphCluster groups lineup artists by billing tier (the cluster
// signal at festival scope — see PSY-1080). Matches the SceneGraphCluster
// shape so the same ForceGraphView legend renders both.
type FestivalGraphCluster struct {
	ID         string `json:"id"`          // "tier_<billing_tier>" or "other"
	Label      string `json:"label"`       // human-readable tier name or "Other"
	Size       int    `json:"size"`        // number of lineup artists in this tier
	ColorIndex int    `json:"color_index"` // 0-7 = Okabe-Ito index; -1 = "other" (grey)
}

// FestivalGraphNode mirrors SceneGraphNode — an artist on the festival's bill.
type FestivalGraphNode struct {
	ID                uint   `json:"id"`
	Name              string `json:"name"`
	Slug              string `json:"slug"`
	City              string `json:"city,omitempty"`
	State             string `json:"state,omitempty"`
	UpcomingShowCount int    `json:"upcoming_show_count"`
	ClusterID         string `json:"cluster_id"` // matches FestivalGraphCluster.ID
	IsIsolate         bool   `json:"is_isolate"` // true when the artist has no in-lineup edges (post type-filter)
}

// FestivalGraphLink mirrors SceneGraphLink — a relationship between two
// lineup artists. `type` is preserved from the source signal (shared_bills,
// shared_label, similar, radio_cooccurrence, festival_cobill).
type FestivalGraphLink struct {
	SourceID       uint    `json:"source_id"`
	TargetID       uint    `json:"target_id"`
	Type           string  `json:"type"`
	Score          float64 `json:"score"`
	Detail         any     `json:"detail,omitempty"`
	IsCrossCluster bool    `json:"is_cross_cluster"` // derived: source.cluster_id != target.cluster_id
}

// ──────────────────────────────────────────────
// Festival Service Interface
// ──────────────────────────────────────────────

// FestivalServiceInterface defines the contract for festival operations.
type FestivalServiceInterface interface {
	CreateFestival(req *CreateFestivalRequest) (*FestivalDetailResponse, error)
	GetFestival(festivalID uint) (*FestivalDetailResponse, error)
	GetFestivalBySlug(slug string) (*FestivalDetailResponse, error)
	// ListFestivals returns the matching festivals, latest start date first, and
	// how many match in all. A limit of zero returns every row from offset on.
	ListFestivals(filters map[string]interface{}, limit, offset int) ([]*FestivalListResponse, int64, error)
	SearchFestivals(query string) ([]*FestivalListResponse, error)
	UpdateFestival(festivalID uint, req *UpdateFestivalRequest) (*FestivalDetailResponse, error)
	DeleteFestival(festivalID uint) error
	GetFestivalArtists(festivalID uint, dayDate *string) ([]*FestivalArtistResponse, error)
	AddFestivalArtist(festivalID uint, req *AddFestivalArtistRequest) (*FestivalArtistResponse, error)
	UpdateLineupEntry(festivalID, entryID uint, req *UpdateLineupEntryRequest) (*FestivalArtistResponse, error)
	RemoveLineupEntry(festivalID, entryID uint) error
	CancelFestivalDay(festivalID uint, dayDate, sourceURL string) (*FestivalCancelledDayResponse, error)
	RestoreFestivalDay(festivalID uint, dayDate string) error
	GetFestivalVenues(festivalID uint) ([]*FestivalVenueResponse, error)
	AddFestivalVenue(festivalID uint, req *AddFestivalVenueRequest) (*FestivalVenueResponse, error)
	RemoveFestivalVenue(festivalID, venueID uint) error
	GetFestivalsForArtist(artistID uint) ([]*ArtistFestivalListResponse, error)
	GetFestivalGraph(festivalID uint, types []string) (*FestivalGraphResponse, error)
}
