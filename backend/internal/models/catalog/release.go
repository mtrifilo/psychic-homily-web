package catalog

import "time"

// ReleaseType represents the type/format of a release
type ReleaseType string

const (
	ReleaseTypeLP          ReleaseType = "lp"
	ReleaseTypeEP          ReleaseType = "ep"
	ReleaseTypeSingle      ReleaseType = "single"
	ReleaseTypeCompilation ReleaseType = "compilation"
	ReleaseTypeLive        ReleaseType = "live"
	ReleaseTypeRemix       ReleaseType = "remix"
	ReleaseTypeDemo        ReleaseType = "demo"
)

// ArtistReleaseRole represents the role an artist played on a release
type ArtistReleaseRole string

const (
	ArtistReleaseRoleMain     ArtistReleaseRole = "main"
	ArtistReleaseRoleFeatured ArtistReleaseRole = "featured"
	ArtistReleaseRoleProducer ArtistReleaseRole = "producer"
	ArtistReleaseRoleRemixer  ArtistReleaseRole = "remixer"
	ArtistReleaseRoleComposer ArtistReleaseRole = "composer"
	ArtistReleaseRoleDJ       ArtistReleaseRole = "dj"
)

// Release represents a music release (album, EP, single, etc.)
type Release struct {
	ID          uint        `gorm:"primaryKey"`
	Title       string      `gorm:"not null"`
	Slug        *string     `gorm:"column:slug;uniqueIndex"`
	ReleaseType ReleaseType `gorm:"column:release_type;not null;default:'lp'"`
	ReleaseYear *int        `gorm:"column:release_year"`
	ReleaseDate *string     `gorm:"column:release_date;type:date"` // DATE stored as string (YYYY-MM-DD)
	CoverArtURL *string     `gorm:"column:cover_art_url"`
	// Provider + deep linkback for the cover image, for attribution (PSY-1175).
	// source ∈ spotify|discogs|cover_art_archive|user|commons|public_domain.
	CoverArtSource    *string `gorm:"column:cover_art_source;size:32"`
	CoverArtSourceURL *string `gorm:"column:cover_art_source_url"`
	// ImageEnrichAttemptedAt: see Artist.ImageEnrichAttemptedAt (PSY-1246). NULL =
	// never attempted by the ongoing cover sweep. Internal: not mapped onto any
	// API response.
	ImageEnrichAttemptedAt *time.Time `json:"-" gorm:"column:image_enrich_attempted_at"`
	Description            *string    `gorm:"column:description"`

	// MusicBrainzReleaseGroupID is the release-GROUP MBID (a 36-char UUID) — the
	// release subsystem's first EXACT dedup key (PSY-1281), the album-abstraction
	// grain the discography importer (PSY-1282) browses and the Cover Art Archive is
	// keyed on. Written fill-when-empty + exact: a set value is never overwritten,
	// and only an RG-MBID match or an artist-anchored exact-title match stamps it. A
	// partial-unique index enforces at most one release per RG-MBID (NULLs free).
	// Internal lookup key, not mapped onto any API response.
	MusicBrainzReleaseGroupID *string `json:"-" gorm:"column:musicbrainz_release_group_id;size:36"`

	// LinksEnrichAttemptedAt is the release-links sweep's no-result memo
	// (PSY-1316): stamped before each MB url-rel attempt so the no-link /
	// single-platform tail isn't re-browsed every cycle. Mirrors
	// artists.links_enrich_attempted_at.
	LinksEnrichAttemptedAt *time.Time `json:"-" gorm:"column:links_enrich_attempted_at"`

	// Data provenance fields. DataSource holds a connection fact source
	// (ConnectionFactSource*); a foreign key to connection_fact_sources refuses
	// any other name, unlike data_source on the other entity tables.
	DataSource       *string    `json:"data_source,omitempty" gorm:"column:data_source;size:50"`
	SourceConfidence *float64   `json:"source_confidence,omitempty" gorm:"column:source_confidence;type:numeric(3,2)"`
	LastVerifiedAt   *time.Time `json:"last_verified_at,omitempty" gorm:"column:last_verified_at"`

	CreatedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time `gorm:"not null"`

	// Relationships
	Artists       []Artist              `gorm:"many2many:artist_releases;"`
	ExternalLinks []ReleaseExternalLink `gorm:"foreignKey:ReleaseID"`
}

// TableName specifies the table name for Release
func (Release) TableName() string {
	return "releases"
}

// ArtistRelease represents the junction table between artists and releases with role information
type ArtistRelease struct {
	ArtistID  uint              `gorm:"primaryKey;column:artist_id"`
	ReleaseID uint              `gorm:"primaryKey;column:release_id"`
	Role      ArtistReleaseRole `gorm:"primaryKey;column:role;not null;default:'main'"`
	Position  int               `gorm:"not null;default:0"`
}

// TableName specifies the table name for ArtistRelease
func (ArtistRelease) TableName() string {
	return "artist_releases"
}

// ReleaseExternalLink represents a link to an external platform for a release
type ReleaseExternalLink struct {
	ID        uint   `gorm:"primaryKey"`
	ReleaseID uint   `gorm:"not null"`
	Platform  string `gorm:"not null"`
	URL       string `gorm:"not null"`
	// Source is the link's provenance: NULL/nil = manual (admin dialog, create
	// funnel); "mb_backfill" = written by the MusicBrainz url-rel enrichment
	// (PSY-1316) — auditable and mass-revertible, and covered by a partial
	// unique index on (release_id, LOWER(platform)) that closes the
	// concurrent-backfill duplicate race.
	Source    *string   `gorm:"size:50"`
	CreatedAt time.Time `gorm:"not null"`
}

// TableName specifies the table name for ReleaseExternalLink
func (ReleaseExternalLink) TableName() string {
	return "release_external_links"
}
