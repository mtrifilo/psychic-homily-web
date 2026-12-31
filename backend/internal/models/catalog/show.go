package catalog

import (
	"time"

	"psychic-homily-backend/internal/models/auth"
)

// ShowStatus represents the approval status of a show submission
type ShowStatus string

const (
	ShowStatusPending  ShowStatus = "pending"
	ShowStatusApproved ShowStatus = "approved"
	ShowStatusRejected ShowStatus = "rejected"
	ShowStatusPrivate  ShowStatus = "private"
)

// ShowSource represents where a show came from
type ShowSource string

const (
	ShowSourceUser      ShowSource = "user"      // Manually submitted by a user
	ShowSourceDiscovery ShowSource = "discovery" // Automatically imported from the discovery app
)

// DataSource constants for provenance tracking on the entity tables other than
// releases, whose data_source holds a connection fact source
// (ConnectionFactSource*).
const (
	DataSourceUser          = "user"
	DataSourceAIExtraction  = "ai_extraction"
	DataSourceMusicBrainz   = "musicbrainz"
	DataSourceBandcamp      = "bandcamp"
	DataSourceFestivalData  = "festival_data"
	DataSourceDiscovery     = "discovery"
	DataSourceCommunity     = "community"
	DataSourceAPIEnrichment = "api_enrichment"
)

type Show struct {
	ID        uint `gorm:"primaryKey"`
	Title     string
	Slug      *string   `gorm:"column:slug;uniqueIndex"`
	EventDate time.Time `gorm:"not null"`
	// DoorsAt and MusicAt are optional display times, not a second source of
	// truth for when the show is: EventDate remains the canonical instant that
	// sorting, dedup, slugs, and structured data all read. Nil means unknown,
	// which is the common case. Pointers keep the GORM zero-value trap out of
	// the picture.
	DoorsAt *time.Time `gorm:"column:doors_at"`
	MusicAt *time.Time `gorm:"column:music_at"`
	City    *string
	State   *string
	// Price is the show's price, and the ADVANCE price on the rows that also
	// record a DoorPrice. DoorPrice is the price at the door (PSY-1864).
	//
	// Nil means "not known" on either; zero means free. Both are pointers so
	// that distinction survives — a free show is a real fact the ticket line
	// prints as "Free", and a float64 zero-value could not tell it from
	// silence. Neither is inferred from the other: a show with an advance
	// price says nothing about what the door costs.
	//
	// EVERY WEB, EMAIL AND CALENDAR SURFACE renders the split (PSY-1962). Two
	// registers, one rule: the show detail page qualifies the pair as
	// `$35 ADV · DOOR $40`, and everything denser — /shows cards and compact
	// rows, the venue and artist show tables, the scene day and calendar lists,
	// the atlas venue panel, the discovery rails, the submissions console, the
	// admin pending queue, the ICS feed descriptions and the three alert
	// emails — spells it `$35/$40`, advance first. A lone price renders bare in
	// both, and equal numbers collapse to one.
	//
	// A NEW SURFACE MUST USE THE SHARED DERIVATION, not read Price alone.
	// Frontend: lib/utils/showPrice.ts (or the ShowPrice component, which also
	// carries the accessible reading of the pair). Backend:
	// internal/services/shared.ShowPriceText — the SERVICES shared package, not
	// api/handlers/shared. iOS: Show.statedPrices in
	// ios/PsychicHomily/Models/Show.swift. Reading the advance half by itself
	// is not a smaller
	// version of the truth, it is a wrong number about money: a reader who
	// budgets $35 for a $40 door was misinformed by the site, not merely
	// under-informed.
	//
	// THREE consumers answer a different question and are NOT list registers.
	// Each has to reduce the pair to ONE number, and each falls back to the door
	// price only when no advance price is recorded: the notification price-cap
	// filter (effectiveShowPriceCents), the schema.org Offer (offerShowPrice on
	// the frontend), and the data-quality "missing price" report, which asks
	// whether the site knows the cost AT ALL and so accepts either column.
	//
	// The discovery ingest reads a split out of the single price STRING a
	// scrape reports (parseEventPrices), so it carries one exactly as far as
	// that string does. Of the five scrapers only the raw-text one can hand a
	// split over at all: ticketweb's extractPrice keeps the first "$N" in the
	// page, and the JSON-LD and Wix ones build "$N" from a numeric offer. The
	// `ph` CLI and the iOS client carry the pair.
	Price          *float64
	DoorPrice      *float64 `gorm:"column:door_price"`
	AgeRequirement *string
	Description    *string
	CreatedAt      time.Time `gorm:"not null"`
	UpdatedAt      time.Time `gorm:"not null"`

	// Approval workflow fields
	Status            ShowStatus `gorm:"type:show_status;not null;default:'approved'"`
	SubmittedBy       *uint      `gorm:"column:submitted_by"`
	RejectionReason   *string    `gorm:"column:rejection_reason"`
	RejectionCategory *string    `gorm:"column:rejection_category"`

	// Source tracking fields (for discovered shows)
	Source        ShowSource `gorm:"type:show_source;not null;default:'user'"`
	SourceVenue   *string    `gorm:"column:source_venue"`    // e.g., 'valley-bar', 'crescent-ballroom'
	SourceEventID *string    `gorm:"column:source_event_id"` // External event ID for deduplication
	ScrapedAt     *time.Time `gorm:"column:scraped_at"`      // When the event was scraped

	// Data provenance fields (generalized across all entities)
	DataSource       *string    `json:"data_source,omitempty" gorm:"column:data_source;size:50"`
	SourceConfidence *float64   `json:"source_confidence,omitempty" gorm:"column:source_confidence;type:numeric(3,2)"`
	LastVerifiedAt   *time.Time `json:"last_verified_at,omitempty" gorm:"column:last_verified_at"`

	// Duplicate detection (for discovery imports flagged as potential duplicates)
	DuplicateOfShowID *uint `gorm:"column:duplicate_of_show_id"`

	// Ticket URL (optional)
	TicketURL *string `json:"ticket_url,omitempty" gorm:"type:varchar(500)"`

	// ApprovedTicketURL is the exact TicketURL an admin approved for display
	// without a paid referral. A database trigger clears it whenever TicketURL
	// changes. Read it through ShowsTicketLink.
	ApprovedTicketURL *string `json:"-" gorm:"column:approved_ticket_url;type:varchar(500)"`

	// Image URL (optional) — show flyer when distinct from associated
	// release/festival imagery. PSY-521.
	ImageURL *string `json:"image_url,omitempty" gorm:"column:image_url"`

	// NightKind is what kind of night this is, in the source's words ("dance
	// party"). NULL when the source does not say; never a blank string.
	NightKind *string `json:"night_kind,omitempty" gorm:"column:night_kind;type:varchar(255)"`

	// IsPartyNight marks a night known by its name rather than by who performs.
	// It is what somebody said about the show, never derived from NightKind or an
	// empty bill, and it decides nothing while the bill has an artist: read it
	// through shared.NotPartyNightSQL.
	IsPartyNight bool `json:"is_party_night" gorm:"column:is_party_night;not null;default:false"`

	// Status flags (admin-controlled)
	IsSoldOut   bool `gorm:"column:is_sold_out;not null;default:false"`
	IsCancelled bool `gorm:"column:is_cancelled;not null;default:false"`

	// Relationships
	Venues []Venue `gorm:"many2many:show_venues;"`
	// Artists are the acts that have an artist page. A bill can also hold
	// text-only names; those are ShowTextAct rows and are not loaded here.
	Artists []Artist `gorm:"many2many:show_artists;"`
	// Submitter relationship (optional, for eager loading)
	Submitter *auth.User `gorm:"foreignKey:SubmittedBy"`
}

// ShowsTicketLink reports whether an admin approved the ticket link this show
// carries now. The show's submitter can edit TicketURL, so the approval covers
// one link and lapses when the link changes.
func (s *Show) ShowsTicketLink() bool {
	return s.TicketURL != nil && *s.TicketURL != "" &&
		s.ApprovedTicketURL != nil && *s.ApprovedTicketURL == *s.TicketURL
}

// TableName specifies the table name for Show
func (Show) TableName() string {
	return "shows"
}

// ShowArtist represents the junction table with ordering information.
//
// EventDate + VenueID are denormalized from the parent show + show_venues
// rows, and are NOT what enforces the show dedup key. This row can hold one
// venue id, so for a show billed at two venues the stamping picks the lowest
// and the index over these columns covers that venue alone. The key is
// enforced by the show_dedup_keys table, which holds one row per (show,
// artist, venue) and is derived by trigger; these columns are the narrower
// statement of the same rule, kept until their retirement can be sequenced
// against a deploy. Both are nullable, and the partial index excludes NULL,
// so an unpopulated row inserts uncovered. ShowService.CreateShow and
// UpdateShow populate and cascade-update them.
type ShowArtist struct {
	ShowID    uint       `gorm:"primaryKey;column:show_id"`
	ArtistID  uint       `gorm:"primaryKey;column:artist_id"`
	Position  int        `gorm:"not null;default:0"`
	SetType   string     `gorm:"default:performer"`
	EventDate *time.Time `gorm:"column:event_date"`
	VenueID   *uint      `gorm:"column:venue_id"`
}

// TableName specifies the table name for ShowArtist
func (ShowArtist) TableName() string {
	return "show_artists"
}

// ShowTextAct is one performer on a show's bill that is stored as text, because
// no artist exists for it. Nothing links to it and no artist is created from it.
//
// Position is the act's 0-based place on the whole bill, artists included, while
// ShowArtist.Position counts artists only. The two are written independently, so
// a stored Position can point past the end of the bill; shared.PlaceShowTextActs
// resolves it for a reader. ShowTextActLast is the place of an act nobody placed.
type ShowTextAct struct {
	ID      uint    `gorm:"primaryKey"`
	ShowID  uint    `gorm:"column:show_id;not null"`
	ActName string  `gorm:"column:act_name;not null"`
	ActKind *string `gorm:"column:act_kind"`

	Position int `gorm:"column:position;not null"`
}

// ShowTextActLast is the stored Position of an act billed after everyone else. It
// is past the end of every bill, so the act stays last when artists are added. A
// show merge can store more than this, which means the same.
const ShowTextActLast = 1_000_000

// StatedPosition is the place a source or a person gave the act, nil when nobody
// did. An export carries it and not the resolved place, which an import would take
// for a stated one.
func (a ShowTextAct) StatedPosition() *int {
	if a.Position >= ShowTextActLast {
		return nil
	}
	return &a.Position
}

// TableName specifies the table name for ShowTextAct
func (ShowTextAct) TableName() string {
	return "show_text_acts"
}

// ShowVenue represents the junction table for shows and venues
type ShowVenue struct {
	ShowID  uint `gorm:"primaryKey;column:show_id"`
	VenueID uint `gorm:"primaryKey;column:venue_id"`
}

// TableName specifies the table name for ShowVenue
func (ShowVenue) TableName() string {
	return "show_venues"
}
