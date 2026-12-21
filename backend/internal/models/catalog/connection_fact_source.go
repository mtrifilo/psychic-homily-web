package catalog

import (
	"slices"
	"time"
)

// Connection fact sources name where a connection fact came from: an artist
// link, a roster row (artist_labels) or an album label (release_labels), and
// releases.data_source. The connection_fact_sources table holds the same
// names, and every source column has a foreign key to it, so the database
// refuses any other value.
const (
	ConnectionFactSourceMusicBrainz = "musicbrainz"
	ConnectionFactSourceBandcamp    = "bandcamp"
	// ConnectionFactSourceEditor is a signed-in person, on the site or through
	// the CLI. It is the only source whose row records an asserter.
	ConnectionFactSourceEditor   = "editor"
	ConnectionFactSourceShows    = "shows"
	ConnectionFactSourceRadio    = "radio"
	ConnectionFactSourceReleases = "releases"
	// ConnectionFactSourceSeed is one of our own import commands.
	ConnectionFactSourceSeed    = "seed"
	ConnectionFactSourceUnknown = "unknown"
	// ConnectionFactSourceRosters names an artist link computed from label
	// rosters (artist_labels). A roster row itself never records it.
	ConnectionFactSourceRosters = "rosters"
)

var connectionFactSources = []string{
	ConnectionFactSourceMusicBrainz,
	ConnectionFactSourceBandcamp,
	ConnectionFactSourceEditor,
	ConnectionFactSourceShows,
	ConnectionFactSourceRadio,
	ConnectionFactSourceReleases,
	ConnectionFactSourceSeed,
	ConnectionFactSourceUnknown,
	ConnectionFactSourceRosters,
}

// ConnectionFactSources returns a copy of every connection fact source name.
func ConnectionFactSources() []string {
	return slices.Clone(connectionFactSources)
}

// ArtistRelationshipAssertion records that one source asserts one artist link.
// A link holds one row per source. AssertedByUserID is set only on an editor
// row (a CHECK enforces it) and is cleared when that account is purged; it is
// never serialized. CreatedAt is when the source first asserted the fact; nil
// means the row was recorded before sources were kept.
type ArtistRelationshipAssertion struct {
	SourceArtistID   uint       `json:"-" gorm:"column:source_artist_id;primaryKey"`
	TargetArtistID   uint       `json:"-" gorm:"column:target_artist_id;primaryKey"`
	RelationshipType string     `json:"-" gorm:"column:relationship_type;primaryKey;size:20"`
	Source           string     `json:"-" gorm:"column:source;primaryKey;size:20"`
	AssertedByUserID *uint      `json:"-" gorm:"column:asserted_by_user_id"`
	CreatedAt        *time.Time `json:"-" gorm:"column:created_at"`
}

// TableName specifies the table name for ArtistRelationshipAssertion.
func (ArtistRelationshipAssertion) TableName() string { return "artist_relationship_assertions" }

// ReleaseLabelAssertion records that one source asserts one album label. An
// album label holds one row per source; AssertedByUserID and CreatedAt follow
// the same rules as on ArtistRelationshipAssertion.
type ReleaseLabelAssertion struct {
	ReleaseID        uint       `json:"-" gorm:"column:release_id;primaryKey"`
	LabelID          uint       `json:"-" gorm:"column:label_id;primaryKey"`
	Source           string     `json:"-" gorm:"column:source;primaryKey;size:20"`
	AssertedByUserID *uint      `json:"-" gorm:"column:asserted_by_user_id"`
	CreatedAt        *time.Time `json:"-" gorm:"column:created_at"`
}

// TableName specifies the table name for ReleaseLabelAssertion.
func (ReleaseLabelAssertion) TableName() string { return "release_label_assertions" }
