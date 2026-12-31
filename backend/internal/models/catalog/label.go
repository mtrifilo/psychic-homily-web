package catalog

import "time"

// LabelStatus represents the operational status of a label
type LabelStatus string

const (
	LabelStatusActive   LabelStatus = "active"
	LabelStatusInactive LabelStatus = "inactive"
	LabelStatusDefunct  LabelStatus = "defunct"
)

// Label represents a record label
type Label struct {
	ID          uint        `gorm:"primaryKey"`
	Name        string      `gorm:"not null"`
	Slug        *string     `gorm:"column:slug;uniqueIndex"`
	City        *string     `gorm:"column:city"`
	State       *string     `gorm:"column:state"`
	Country     *string     `gorm:"column:country"`
	FoundedYear *int        `gorm:"column:founded_year"`
	Status      LabelStatus `gorm:"column:status;not null;default:'active'"`
	Description *string     `gorm:"column:description"`
	ImageURL    *string     `json:"image_url,omitempty" gorm:"column:image_url"`
	// Provider + deep linkback for the label image, for attribution (PSY-1175).
	// source ∈ spotify|discogs|cover_art_archive|user|commons|public_domain.
	ImageSource    *string `json:"image_source,omitempty" gorm:"column:image_source;size:32"`
	ImageSourceURL *string `json:"image_source_url,omitempty" gorm:"column:image_source_url"`
	Social         Social  `gorm:"embedded"`

	// Data provenance fields
	DataSource       *string    `json:"data_source,omitempty" gorm:"column:data_source;size:50"`
	SourceConfidence *float64   `json:"source_confidence,omitempty" gorm:"column:source_confidence;type:numeric(3,2)"`
	LastVerifiedAt   *time.Time `json:"last_verified_at,omitempty" gorm:"column:last_verified_at"`

	// BackCatalogueCheckedOn is the day we last found the label's back catalogue
	// complete here, or nil. Only with it can a record be a new signing in the
	// followed-label roundup. A DATE, never served to the public.
	BackCatalogueCheckedOn *string `json:"-" gorm:"column:back_catalogue_checked_on;type:date"`

	CreatedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time `gorm:"not null"`

	// Relationships
	Artists  []Artist  `gorm:"many2many:artist_labels;"`
	Releases []Release `gorm:"many2many:release_labels;"`
}

// TableName specifies the table name for Label
func (Label) TableName() string {
	return "labels"
}

// ArtistLabel represents the junction table between artists and labels.
//
// Every writer names a Source. The field has no default tag, so a struct left
// with an empty Source inserts "" and the foreign key refuses it; the column's
// DEFAULT 'unknown' applies only to SQL that leaves the column out. AssertedByUserID is set only when Source is editor (a CHECK
// enforces it) and is never serialized. CreatedAt nil means the row was
// recorded before sources were kept.
type ArtistLabel struct {
	ArtistID         uint       `gorm:"primaryKey;column:artist_id"`
	LabelID          uint       `gorm:"primaryKey;column:label_id"`
	Source           string     `json:"-" gorm:"column:source;size:20;not null"`
	AssertedByUserID *uint      `json:"-" gorm:"column:asserted_by_user_id"`
	CreatedAt        *time.Time `json:"-" gorm:"column:created_at"`
}

// TableName specifies the table name for ArtistLabel
func (ArtistLabel) TableName() string {
	return "artist_labels"
}

// ReleaseLabel represents the junction table between releases and labels
type ReleaseLabel struct {
	ReleaseID     uint    `gorm:"primaryKey;column:release_id"`
	LabelID       uint    `gorm:"primaryKey;column:label_id"`
	CatalogNumber *string `gorm:"column:catalog_number"`
}

// TableName specifies the table name for ReleaseLabel
func (ReleaseLabel) TableName() string {
	return "release_labels"
}
