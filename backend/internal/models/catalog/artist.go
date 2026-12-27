package catalog

import "time"

// StreamingDiscoveryStatus tracks where each artist sits in the admin
// worklist that walks artists missing music-platform links (spotify /
// bandcamp / youtube / soundcloud). Values are CHECK-constrained at the DB
// — keep this list in sync with the streaming_discovery_status column
// constraint.
type StreamingDiscoveryStatus string

const (
	StreamingDiscoveryStatusUnreviewed        StreamingDiscoveryStatus = "unreviewed"
	StreamingDiscoveryStatusCandidatesPending StreamingDiscoveryStatus = "candidates_pending"
	StreamingDiscoveryStatusLinked            StreamingDiscoveryStatus = "linked"
	StreamingDiscoveryStatusNoLinksFound      StreamingDiscoveryStatus = "no_links_found"
	StreamingDiscoveryStatusSkipped           StreamingDiscoveryStatus = "skipped"
)

// BandcampEmbedSource records HOW artists.bandcamp_embed_url was set, so a
// keep-fresh hook (PSY-1189) can safely refresh/clean up the auto-derived
// embeds without ever clobbering a human-curated value. The column is a plain
// VARCHAR(32) with NO CHECK constraint, so THIS const block — not the PSY-1188
// migration's comment (which predates profile_resolved and lists only the first
// two) — is the live source of truth for the legal values. The column is
// nullable; a NULL means legacy/unknown (set before the column existed).
const (
	// BandcampEmbedSourceReleaseDerived marks an embed auto-derived from one of
	// the artist's catalogued release Bandcamp links (the backfill stamps this).
	BandcampEmbedSourceReleaseDerived = "release_derived"
	// BandcampEmbedSourceManual marks an embed set by a human/admin/AI write
	// path (the direct admin endpoint, CreateArtist/UpdateArtist, the community
	// entity-request fulfiller).
	BandcampEmbedSourceManual = "manual"
	// BandcampEmbedSourceProfileResolved marks an embed that the profile→album
	// resolver (PSY-1190) derived by fetching a *.bandcamp.com profile root and
	// extracting its featured/latest /album|/track URL. Like release_derived it is
	// auto-derived (fill-when-empty; never overwrites a manual value).
	BandcampEmbedSourceProfileResolved = "profile_resolved"
)

// Artist is a band/performer. Create one BY NAME only via
// catalog.FindOrCreateArtistTx, or FindOrCreateBillArtistTx for an act on a show
// bill or festival lineup, which may be "TBA" — the single write funnel that owns name dedup and
// unique-slug generation (and the PSY-1247 enrichment-enqueue hook). Do not
// open-code find-or-create + Create(&Artist{}) elsewhere (PSY-1254).
type Artist struct {
	ID uint `gorm:"primaryKey"`
	// Name uniqueness is enforced case-INSENSITIVELY by the functional unique index
	// artists_lower_name_uniq (PSY-1256), not by this tag — no AutoMigrate runs, so
	// the tag is documentation only and does NOT create a (case-sensitive) index.
	// FOOTGUN: if AutoMigrate is ever introduced, this tag would create a conflicting
	// case-sensitive unique index on name — drop the tag (or match the functional
	// index) at that point.
	Name    string  `gorm:"uniqueIndex"`
	Slug    *string `gorm:"column:slug;uniqueIndex"`
	State   *string `gorm:"column:state"`
	City    *string `gorm:"column:city"`
	Country *string `gorm:"column:country;size:100"`
	// Metro is the US Census CBSA code (e.g. "35620") the artist's home
	// (city, state, country) rolls up to, for the Atlas scene rollup. DERIVED via
	// geo.ResolveMetro and reconciled by cmd/backfill-entity-metro; NULL for
	// non-US / not-in-CBSA / ambiguous-unpinned. An internal grouping key (the
	// scene endpoints surface metros), so it is not exposed in the API. (PSY-1255 step B)
	Metro *string `json:"-" gorm:"column:metro;size:10"`
	// CommunityID is the artist's Leiden similarity-community index (PSY-1262),
	// rebuilt atomically by the nightly compute over the artist-relationship
	// graph; NULL = not in any community (isolated in the similarity graph, or
	// the compute hasn't run). Internal grouping key — the scene graph projects
	// it as clusters; not exposed directly in the API.
	CommunityID      *int    `json:"-" gorm:"column:community_id"`
	BandcampEmbedURL *string `gorm:"column:bandcamp_embed_url"`
	// BandcampEmbedSource is the provenance of BandcampEmbedURL — one of the
	// BandcampEmbedSource* constants, or nil for legacy/unknown (PSY-1188).
	// Internal column: NOT mapped onto any API response.
	BandcampEmbedSource *string `json:"-" gorm:"column:bandcamp_embed_source;size:32"`
	Description         *string `json:"description,omitempty" gorm:"column:description;type:text"`
	ImageURL            *string `json:"image_url,omitempty" gorm:"column:image_url"`
	// Provider + deep linkback for the artist photo, for attribution (PSY-1175).
	// source ∈ spotify|discogs|cover_art_archive|user|commons|public_domain.
	ImageSource    *string `json:"image_source,omitempty" gorm:"column:image_source;size:32"`
	ImageSourceURL *string `json:"image_source_url,omitempty" gorm:"column:image_source_url"`
	// License + author for a Commons-sourced photo (PSY-1232). CC-BY / CC-BY-SA
	// require crediting the photographer + the specific license; nil for providers
	// whose attribution derives from ImageSource alone (Spotify, CAA, Discogs). A
	// public-domain Commons photo still uses ImageSource="commons" with
	// ImageLicense="Public domain" (not the public_domain source id).
	ImageLicense *string `json:"image_license,omitempty" gorm:"column:image_license;size:64"`
	ImageAuthor  *string `json:"image_author,omitempty" gorm:"column:image_author"`
	// ImageEnrichAttemptedAt records when the ongoing image-enrichment sweep
	// (PSY-1246) last tried to resolve a photo for this artist, so it can skip rows
	// attempted within the re-attempt window instead of re-querying the imageless
	// long tail every cycle. NULL = never attempted by the sweep. Internal: not
	// mapped onto any API response.
	ImageEnrichAttemptedAt *time.Time `json:"-" gorm:"column:image_enrich_attempted_at"`
	Social                 Social     `gorm:"embedded"`

	// Data provenance fields
	DataSource       *string    `json:"data_source,omitempty" gorm:"column:data_source;size:50"`
	SourceConfidence *float64   `json:"source_confidence,omitempty" gorm:"column:source_confidence;type:numeric(3,2)"`
	LastVerifiedAt   *time.Time `json:"last_verified_at,omitempty" gorm:"column:last_verified_at"`

	// MusicBrainzArtistID is the artist's MusicBrainz MBID (a 36-char UUID), resolved
	// once during enrichment and stored so downstream location / links / release
	// passes browse MusicBrainz BY ID instead of re-searching by name every run
	// (PSY-1249). Written fill-when-empty + exact-name-gated at the write sites
	// (enrichMusicBrainz, the artist-location backfill): a set value is never
	// overwritten, and only an exact-name match stamps it so a famous namesake can't
	// attach to the wrong artist. Internal lookup key — NOT mapped onto any API
	// response (like Metro / BandcampEmbedSource / ImageEnrichAttemptedAt).
	MusicBrainzArtistID *string `json:"-" gorm:"column:musicbrainz_artist_id;size:36"`

	// LocationEnrichAttemptedAt records when the ongoing artist-LOCATION sweep
	// (PSY-1250) last tried to resolve a city/state/country for this artist, so it can
	// skip rows attempted within the re-attempt window instead of re-querying the
	// locationless long tail (no MusicBrainz/Bandcamp match) every cycle. NULL = never
	// attempted by the sweep. Internal: not mapped onto any API response. Mirrors
	// ImageEnrichAttemptedAt; a separate column because the two sweeps converge
	// independently.
	LocationEnrichAttemptedAt *time.Time `json:"-" gorm:"column:location_enrich_attempted_at"`

	// DiscographySyncedAt records when the ongoing artist-DISCOGRAPHY sweep (PSY-1291) last
	// browsed this artist's MusicBrainz release-groups, so it can skip rows synced within the
	// re-attempt window instead of re-browsing the whole MBID catalog every cycle. NULL = never
	// synced by the sweep. Internal: not mapped onto any API response. Mirrors
	// LocationEnrichAttemptedAt; a separate column because the two sweeps converge independently.
	DiscographySyncedAt *time.Time `json:"-" gorm:"column:discography_synced_at"`

	// LinksEnrichAttemptedAt records when the ongoing artist-LINKS sweep (PSY-1279) last
	// browsed MusicBrainz url-rels for this artist, so it can skip rows attempted within the
	// re-attempt window instead of re-querying the link-partial tail every cycle. NULL = never
	// attempted by the sweep. Internal: not mapped onto any API response. Mirrors
	// LocationEnrichAttemptedAt; a separate column because the two sweeps converge independently.
	LinksEnrichAttemptedAt *time.Time `json:"-" gorm:"column:links_enrich_attempted_at"`

	// Streaming-discovery review state — see StreamingDiscoveryStatus const block.
	// Reason holds the admin's optional note on no_links_found / skipped outcomes.
	StreamingDiscoveryStatus StreamingDiscoveryStatus `json:"streaming_discovery_status" gorm:"column:streaming_discovery_status;size:32;not null;default:unreviewed"`
	StreamingDiscoveryReason *string                  `json:"streaming_discovery_reason,omitempty" gorm:"column:streaming_discovery_reason;type:text"`

	CreatedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time `gorm:"not null"`

	// Relationships
	Shows   []Show        `gorm:"many2many:show_artists;"`
	Aliases []ArtistAlias `gorm:"foreignKey:ArtistID"`
}

func (Artist) TableName() string {
	return "artists"
}

// ArtistAlias represents an alternate name that resolves to a canonical artist.
type ArtistAlias struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	ArtistID  uint      `gorm:"not null" json:"artist_id"`
	Alias     string    `gorm:"not null;size:255" json:"alias"`
	CreatedAt time.Time `gorm:"not null" json:"created_at"`
}

func (ArtistAlias) TableName() string {
	return "artist_aliases"
}
