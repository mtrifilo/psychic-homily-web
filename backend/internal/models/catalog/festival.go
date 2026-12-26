package catalog

import (
	"encoding/json"
	"time"
)

// FestivalStatus represents the current status of a festival
type FestivalStatus string

const (
	FestivalStatusAnnounced FestivalStatus = "announced"
	FestivalStatusConfirmed FestivalStatus = "confirmed"
	FestivalStatusCancelled FestivalStatus = "cancelled"
	FestivalStatusCompleted FestivalStatus = "completed"
)

// IsValid reports whether the status is one the application names. Whether an
// edition counts as cancelled is an exact match, so a near spelling must not be
// stored.
func (s FestivalStatus) IsValid() bool {
	switch s {
	case FestivalStatusAnnounced, FestivalStatusConfirmed, FestivalStatusCancelled, FestivalStatusCompleted:
		return true
	}
	return false
}

// BillingTier is what the source states about an act's place on a festival
// bill. Only a stated level is recorded: headliner when the official poster's
// top line, the separate top line on the festival's own lineup page, or the
// festival or press saying "headlined by" / "headlining" says so; dj and host
// when the source names the act as one. Every other act is not_stated, and
// its place comes from FestivalArtist.Position instead. Type size and first
// place in a news post state nothing.
type BillingTier string

const (
	BillingTierHeadliner BillingTier = "headliner"
	BillingTierNotStated BillingTier = "not_stated"
	BillingTierDJ        BillingTier = "dj"
	BillingTierHost      BillingTier = "host"
)

// BillingTiers lists every valid BillingTier, headliner first.
var BillingTiers = []BillingTier{
	BillingTierHeadliner,
	BillingTierNotStated,
	BillingTierDJ,
	BillingTierHost,
}

// IsValid reports whether t is one of BillingTiers.
func (t BillingTier) IsValid() bool {
	for _, valid := range BillingTiers {
		if t == valid {
			return true
		}
	}
	return false
}

// FestivalLineupOrder says what FestivalArtist.Position means for an edition.
type FestivalLineupOrder string

const (
	// FestivalLineupOrderSource: positions follow the order on the poster or
	// on the festival's own lineup page.
	FestivalLineupOrderSource FestivalLineupOrder = "source"
	// FestivalLineupOrderSetTime: positions follow the published set times,
	// earliest to latest within each day.
	FestivalLineupOrderSetTime FestivalLineupOrder = "set_time"
	// FestivalLineupOrderUnknown: no order is known, so the lineup reads A to Z.
	FestivalLineupOrderUnknown FestivalLineupOrder = "unknown"
)

// FestivalLineupOrders lists every valid FestivalLineupOrder.
var FestivalLineupOrders = []FestivalLineupOrder{
	FestivalLineupOrderSource,
	FestivalLineupOrderSetTime,
	FestivalLineupOrderUnknown,
}

// IsValid reports whether o is one of FestivalLineupOrders.
func (o FestivalLineupOrder) IsValid() bool {
	for _, valid := range FestivalLineupOrders {
		if o == valid {
			return true
		}
	}
	return false
}

// Festival represents a music festival (distinct from a show — multi-day, tiered billing, multi-venue)
type Festival struct {
	ID           uint    `gorm:"primaryKey"`
	Name         string  `gorm:"not null"`
	Slug         string  `gorm:"not null;uniqueIndex"`
	SeriesSlug   string  `gorm:"column:series_slug;not null"`
	EditionYear  int     `gorm:"column:edition_year;not null"`
	Description  *string `gorm:"column:description"`
	LocationName *string `gorm:"column:location_name"`
	City         *string `gorm:"column:city"`
	State        *string `gorm:"column:state"`
	Country      *string `gorm:"column:country"`
	// Metro is the derived US Census CBSA code the festival's (city, state,
	// country) resolves to (PSY-1278, mirroring artists/venues from PSY-1255
	// step B). Set on the write paths via geo.MetroPointer and reconciled by
	// cmd/backfill-entity-metro; NULL when the location doesn't resolve. Keys
	// the scene festival_count so member-city festivals count toward the metro.
	Metro     *string          `gorm:"column:metro"`
	StartDate string           `gorm:"column:start_date;type:date;not null"`
	EndDate   string           `gorm:"column:end_date;type:date;not null"`
	Website   *string          `gorm:"column:website"`
	TicketURL *string          `gorm:"column:ticket_url"`
	FlyerURL  *string          `gorm:"column:flyer_url"`
	Status    FestivalStatus   `gorm:"column:status;not null;default:'announced'"`
	Social    *json.RawMessage `gorm:"column:social;type:jsonb;default:'{}'"`

	LineupOrder FestivalLineupOrder `gorm:"column:lineup_order;not null;default:'unknown'"`

	// CancelledSourceURL is the page that says the edition was cancelled. Set
	// only with FestivalStatusCancelled; nil there when none was recorded.
	CancelledSourceURL *string `gorm:"column:cancelled_source_url"`

	// Data provenance fields
	DataSource       *string    `json:"data_source,omitempty" gorm:"column:data_source;size:50"`
	SourceConfidence *float64   `json:"source_confidence,omitempty" gorm:"column:source_confidence;type:numeric(3,2)"`
	LastVerifiedAt   *time.Time `json:"last_verified_at,omitempty" gorm:"column:last_verified_at"`

	CreatedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time `gorm:"not null"`

	// Relationships
	Artists []FestivalArtist `gorm:"foreignKey:FestivalID"`
	Venues  []FestivalVenue  `gorm:"foreignKey:FestivalID"`
}

// TableName specifies the table name for Festival
func (Festival) TableName() string {
	return "festivals"
}

// FestivalArtist is one lineup row: an act on one day of a festival. The act is
// either an artist (ArtistID set, ActName and ActKind nil) or text only (ArtistID
// nil, ActName set): a comedian, speaker or other non-music act, which never has
// an artist page. A read about artists must leave text-only rows out: scanning
// their NULL artist_id into a uint gives 0, which reads as one more artist.
//
// An act that played several days has one row per day, so counting an artist's festivals, or
// a festival's artists, must count distinct ids and never rows. DayDate is nil
// when the day is not known; an act has at most one such row per festival.
// Rows are addressed by ID, because (FestivalID, ArtistID) can match several.
//
// Position is the act's 0-based place in the order Festival.LineupOrder names;
// it means nothing when that is FestivalLineupOrderUnknown.
//
// CancelledSourceURL marks this act as cancelled and is the page that says so.
// A row is also cancelled when its day or its edition is, so a read that counts
// appearances takes its rows from the view festival_artists_not_cancelled and
// never tests this column alone.
type FestivalArtist struct {
	ID          uint        `gorm:"primaryKey"`
	FestivalID  uint        `gorm:"column:festival_id;not null"`
	ArtistID    *uint       `gorm:"column:artist_id"`
	ActName     *string     `gorm:"column:act_name"`
	ActKind     *string     `gorm:"column:act_kind"` // in the source's words; nil when it states none
	BillingTier BillingTier `gorm:"column:billing_tier;not null;default:'not_stated'"`
	Position    int         `gorm:"not null;default:0"`
	DayDate     *string     `gorm:"column:day_date;type:date"`
	Stage       *string     `gorm:"column:stage"`
	SetTime     *string     `gorm:"column:set_time;type:time"`
	VenueID     *uint       `gorm:"column:venue_id"`
	CreatedAt   time.Time   `gorm:"not null"`

	CancelledSourceURL *string `gorm:"column:cancelled_source_url"`

	// Relationships
	Festival Festival `gorm:"foreignKey:FestivalID"`
	Artist   *Artist  `gorm:"foreignKey:ArtistID"`
	Venue    *Venue   `gorm:"foreignKey:VenueID"`
}

// TableName specifies the table name for FestivalArtist
func (FestivalArtist) TableName() string {
	return "festival_artists"
}

// IsTextOnly reports whether the row names its act as text, with no artist.
func (fa FestivalArtist) IsTextOnly() bool {
	return fa.ArtistID == nil
}

// FestivalCancelledDay marks one day of a festival as cancelled. It is a fact
// about the festival, so it stands whether or not any lineup row has that day.
type FestivalCancelledDay struct {
	FestivalID uint      `gorm:"column:festival_id;primaryKey"`
	DayDate    string    `gorm:"column:day_date;type:date;primaryKey"`
	SourceURL  string    `gorm:"column:source_url;not null"`
	CreatedAt  time.Time `gorm:"not null"`
}

// TableName specifies the table name for FestivalCancelledDay
func (FestivalCancelledDay) TableName() string {
	return "festival_cancelled_days"
}

// FestivalVenue represents the junction table between festivals and venues
type FestivalVenue struct {
	ID         uint      `gorm:"primaryKey"`
	FestivalID uint      `gorm:"column:festival_id;not null"`
	VenueID    uint      `gorm:"column:venue_id;not null"`
	IsPrimary  bool      `gorm:"column:is_primary;not null;default:false"`
	CreatedAt  time.Time `gorm:"not null"`

	// Relationships
	Festival Festival `gorm:"foreignKey:FestivalID"`
	Venue    Venue    `gorm:"foreignKey:VenueID"`
}

// TableName specifies the table name for FestivalVenue
func (FestivalVenue) TableName() string {
	return "festival_venues"
}
