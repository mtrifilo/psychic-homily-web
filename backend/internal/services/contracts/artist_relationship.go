package contracts

import (
	"context"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// ──────────────────────────────────────────────
// Artist Relationship types
// ──────────────────────────────────────────────

// RelatedArtistResponse represents a related artist with relationship info.
type RelatedArtistResponse struct {
	ArtistID         uint    `json:"artist_id"`
	Name             string  `json:"name"`
	Slug             string  `json:"slug"`
	RelationshipType string  `json:"relationship_type"`
	Score            float32 `json:"score"`
	Upvotes          int     `json:"upvotes"`
	Downvotes        int     `json:"downvotes"`
	WilsonScore      float64 `json:"wilson_score"`
	AutoDerived      bool    `json:"auto_derived"`
	UserVote         *int    `json:"user_vote,omitempty"`
}

// ArtistGraph represents the relationship graph for an artist.
type ArtistGraph struct {
	Center    ArtistGraphNode   `json:"center"`
	Nodes     []ArtistGraphNode `json:"nodes"`
	Links     []ArtistGraphLink `json:"links"`
	UserVotes map[string]string `json:"user_votes,omitempty"` // "sourceID-targetID-type" -> "up"/"down"
}

// ArtistGraphNode represents a node in the artist relationship graph.
type ArtistGraphNode struct {
	ID                uint   `json:"id"`
	Name              string `json:"name"`
	Slug              string `json:"slug"`
	City              string `json:"city,omitempty"`
	State             string `json:"state,omitempty"`
	ImageURL          string `json:"image_url,omitempty"`
	UpcomingShowCount int    `json:"upcoming_show_count"`
	// HasPlayableAudio reports whether selecting this node opens a playable
	// embed — drives the shared violet playable-marker ring on the ego graph
	// canvas. Mirrors SceneGraphNode's flag.
	HasPlayableAudio bool `json:"has_playable_audio"`
}

// ArtistGraphLink represents an edge in the artist relationship graph.
type ArtistGraphLink struct {
	SourceID  uint    `json:"source_id"`
	TargetID  uint    `json:"target_id"`
	Type      string  `json:"type"`
	Score     float64 `json:"score"`
	VotesUp   int     `json:"votes_up"`
	VotesDown int     `json:"votes_down"`
	Detail    any     `json:"detail,omitempty"`
}

// ArtistBillComposition aggregates an artist's bill-slot history and top co-bill artists.
// Sourced from show_artists.set_type + position; headline-vs-support is derived,
// never queried as a column. On a bill where anyone states a real slot, only
// set_type = 'headliner' is a headline slot; on a bill where nobody has stated
// one, position 0 stands in. See catalog/headline_slot.go for the rule.
type ArtistBillComposition struct {
	Artist           ArtistGraphNode `json:"artist"` // center
	Stats            BillStats       `json:"stats"`
	OpensWith        []BillCoArtist  `json:"opens_with"`         // artists who open for this one (top 10)
	ClosesWith       []BillCoArtist  `json:"closes_with"`        // artists who headline above this one (top 10)
	Graph            ArtistGraph     `json:"graph"`              // mini-graph: scoped to shared_bills edges
	BelowThreshold   bool            `json:"below_threshold"`    // true if Stats.TotalShows < 3
	TimeFilterMonths int             `json:"time_filter_months"` // 0 = all-time
}

// BillStats summarizes how often an artist plays which slot.
type BillStats struct {
	TotalShows     int `json:"total_shows"`
	HeadlinerCount int `json:"headliner_count"`
	OpenerCount    int `json:"opener_count"`
}

// BillCoArtist is one row in the opens-with / closes-with tables.
type BillCoArtist struct {
	Artist      ArtistGraphNode `json:"artist"`
	SharedCount int             `json:"shared_count"`
	LastShared  string          `json:"last_shared"` // ISO date "2026-03-01"
}

// ──────────────────────────────────────────────
// Edge provenance (PSY-1335)
// ──────────────────────────────────────────────

// RelationshipProvenanceEntity is one resolvable entity behind a connection
// claim — a shared show, label, festival, or station — with the slug the
// frontend needs to link into the knowledge graph.
type RelationshipProvenanceEntity struct {
	Kind string `json:"kind"` // show | label | festival | station
	ID   uint   `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
	// Date is the display date: ISO event date for shows, edition year for
	// festivals. Empty for undated kinds (labels, stations).
	Date string `json:"date,omitempty"`
}

// RelationshipProvenanceConnection is one typed connection between the pair
// with the entities that substantiate it. Entity-less types (similar,
// member_of, side_project — score/votes already suffice) carry an empty list.
type RelationshipProvenanceConnection struct {
	Type   string  `json:"type"`
	Score  float64 `json:"score"`
	Detail any     `json:"detail,omitempty"`
	// Entities is capped at RelationshipProvenanceEntityCap; EntityTotal is
	// the uncapped count so the client can disclose "and N more".
	Entities    []RelationshipProvenanceEntity `json:"entities,omitempty"`
	EntityTotal int                            `json:"entity_total,omitempty"`
}

// RelationshipProvenance is the response body for the edge-inspect endpoint.
type RelationshipProvenance struct {
	Connections []RelationshipProvenanceConnection `json:"connections"`
}

// RelationshipProvenanceEntityCap bounds the per-connection entity list.
// Shows between prolific co-billers (and episode-heavy radio pairs, which is
// why radio provenance is station-level only) can be large; the panel is a
// glance surface, not a browse surface.
const RelationshipProvenanceEntityCap = 10

// ArtistRelationshipServiceInterface defines the contract for artist relationship operations.
type ArtistRelationshipServiceInterface interface {
	// CRUD. CreateRelationship returns an apperrors.ArtistError with
	// CodeArtistRelationshipExists, and writes nothing, when the link already
	// has a person-side row.
	CreateRelationship(sourceID, targetID uint, relType string, assertedByUserID uint) (*catalogm.ArtistRelationship, error)
	GetRelationship(artistA, artistB uint, relType string) (*catalogm.ArtistRelationship, error)
	GetRelatedArtists(artistID uint, relType string, limit int) ([]RelatedArtistResponse, error)
	DeleteRelationship(artistA, artistB uint, relType string) error

	// Graph
	GetArtistGraph(artistID uint, types []string, userID uint) (*ArtistGraph, error)
	GetArtistBillComposition(artistID uint, months int) (*ArtistBillComposition, error)
	// CountRelationshipsByType returns this artist's relationship counts
	// keyed by relationship_type (PSY-1345 graph card). Types with zero
	// rows are absent from the map.
	CountRelationshipsByType(artistID uint) (map[string]int, error)
	GetRelationshipProvenance(artistA, artistB uint) (*RelationshipProvenance, error)

	// Voting. Vote and RemoveVote write nothing and return an
	// apperrors.ArtistError when the relationship row is missing
	// (CodeArtistRelationshipNotFound) or auto_derived
	// (CodeArtistRelationshipComputed); RemoveVote also when the user has no
	// vote on it (CodeArtistRelationshipVoteNotFound).
	Vote(artistA, artistB uint, relType string, userID uint, isUpvote bool) error
	RemoveVote(artistA, artistB uint, relType string, userID uint) error
	GetUserVote(artistA, artistB uint, relType string, userID uint) (*catalogm.ArtistRelationshipVote, error)

	// Auto-derivation
	DeriveSharedBills(minShows int) (int64, error)
	DeriveSharedLabels(minLabels int) (int64, error)
	// DeriveMusicBrainzArtistRels looks up every artist with a MusicBrainz id,
	// saves the member_of / side_project links MusicBrainz lists and removes
	// this job's fact from the ones it no longer does.
	DeriveMusicBrainzArtistRels(ctx context.Context) (MusicBrainzArtistRelsResult, error)
}

// MusicBrainzArtistRelsResult is what one MusicBrainz artist-rels pass did.
type MusicBrainzArtistRelsResult struct {
	MemberOfUpserted    int64 `json:"member_of_upserted"`
	SideProjectUpserted int64 `json:"side_project_upserted"`
	// LinksRemoved counts links the pass deleted because MusicBrainz no longer
	// lists them, and LinksKeptByOtherSource links that lost only this job's
	// fact because a person or another source also asserts them.
	LinksRemoved           int64 `json:"links_removed"`
	LinksKeptByOtherSource int64 `json:"links_kept_by_other_source"`
	// LinkRemovalsWithheld counts the links the pass left in place because
	// implausibly many artists would have lost some; 0 when it removed freely.
	LinkRemovalsWithheld int `json:"link_removals_withheld"`
	// LinkRemovalFailed reports that the removal step failed and removed
	// nothing.
	LinkRemovalFailed bool `json:"link_removal_failed"`
	// ArtistsEligible counts every artist with a MusicBrainz id,
	// ArtistsScanned the ones within the pass's limit, and ArtistsAsked the
	// scanned ones less LookupsNotAttempted.
	ArtistsEligible int `json:"artists_eligible"`
	ArtistsScanned  int `json:"artists_scanned"`
	ArtistsAsked    int `json:"artists_asked"`
	// ExtraLookups counts the asked artists that were asked out of lookup
	// order, to confirm that one of their links is gone.
	ExtraLookups int `json:"extra_lookups"`
	// LookupsFailed counts lookups that ended in an error other than being
	// refused unsent: every attempt declined, "not found", or any other error.
	LookupsFailed int `json:"lookups_failed"`
	PeersSkipped  int `json:"peers_skipped"`
	// RequestsSent counts requests the pass's lookups handed to the HTTP
	// client, retries included, whatever the answer; one that then failed to
	// connect counts. A lookup refused unsent adds none.
	RequestsSent int `json:"requests_sent"`
	// LookupsDeclinedRecovered counts lookups MusicBrainz declined at least
	// once that then succeeded.
	LookupsDeclinedRecovered int `json:"lookups_declined_recovered"`
	// LookupRetries counts attempts made again after a declined or refused
	// attempt, across all lookups.
	LookupRetries int `json:"lookup_retries"`
	// LookupsGaveUp counts lookups that failed because MusicBrainz declined
	// every request they sent; each is also in LookupsFailed.
	LookupsGaveUp int `json:"lookups_gave_up"`
	// LookupsNotFound counts lookups MusicBrainz answered with "not found";
	// each is also in LookupsFailed.
	LookupsNotFound int `json:"lookups_not_found"`
	// LookupsNotAttempted counts artists the pass did not look up: each lookup
	// the client refused without sending a request, and every artist left
	// once the pass stopped early.
	LookupsNotAttempted int `json:"lookups_not_attempted"`
	// BackoffWait is the time the pass's lookups waited for the client's
	// back-off.
	BackoffWait time.Duration `json:"backoff_wait"`
	// BackoffWaitLimitReached reports that BackoffWait reached the pass's
	// limit before its last lookup, so its later lookups did not wait or retry.
	BackoffWaitLimitReached bool `json:"backoff_wait_limit_reached"`
	// LookupsAfterWaitLimit counts lookups sent without waiting or retrying
	// because the pass had reached its back-off wait limit. A lookup refused
	// unsent is in LookupsNotAttempted instead.
	LookupsAfterWaitLimit int `json:"lookups_after_wait_limit"`
}

// Production thresholds for the auto-derivation steps, shared by the admin
// trigger endpoint and the scheduled derivation cycle so they can never
// diverge.
//
// PSY-1323: minShows dropped from 2 to 1 — one-off co-bills are the bulk of
// the live co-appearance signal (only 45 shared_bills edges survived
// minShows=2 on stage despite dense show data); the score formula already
// gives a single shared show a low weight (count/10), so noise is bounded by
// weight rather than by exclusion.
const (
	DefaultSharedBillsMinShows   = 1
	DefaultSharedLabelsMinLabels = 1
)

// ============================================================================
// Artist graph card (PSY-1345)
// ============================================================================

// ArtistGraphCard is the node-select summary card for graph surfaces (the
// homepage scene-graph section today; the unshipped /graph Observatory is
// the intended second consumer): who this artist
// is, their next show, labels, radio presence, and how connected they are.
// Purpose-built so a node click costs one small request instead of the full
// artist-detail payload plus three sibling endpoints.
type ArtistGraphCard struct {
	ID    uint    `json:"id"`
	Name  string  `json:"name"`
	Slug  string  `json:"slug"`
	City  *string `json:"city"`
	State *string `json:"state"`
	// Playable audio (PSY-1302) so the node-select card can play a sample
	// without leaving the graph — the same MusicEmbed the Atlas scene preview
	// uses (PSY-1224). Both nil ⟹ the card renders no player. BandcampEmbedURL
	// is the embed-specific column (PSY-1187/1189), distinct from the Bandcamp
	// social profile; Spotify is the artist link, used as the fallback embed.
	BandcampEmbedURL *string `json:"bandcamp_embed_url"`
	Spotify          *string `json:"spotify"`
	// NextShow is nil when the artist has no upcoming approved show.
	NextShow *ArtistGraphCardShow `json:"next_show"`
	// Labels is empty (never nil on the wire) when the artist has none;
	// capped at 5 chips (the artist page carries the full list).
	Labels []ArtistGraphCardLabel `json:"labels"`
	// Radio is nil when the artist has no matched radio plays.
	Radio       *ArtistGraphCardRadio      `json:"radio"`
	Connections ArtistGraphCardConnections `json:"connections"`
}

// ArtistGraphCardShow is the card's next-show line.
type ArtistGraphCardShow struct {
	ID        uint      `json:"id"`
	EventDate time.Time `json:"event_date"`
	VenueName string    `json:"venue_name"`
	VenueCity string    `json:"venue_city"`
	// VenueState may be empty for venues without one (international).
	VenueState string `json:"venue_state"`
	// VenueTimezone is the venue's IANA zone (PSY-985) so clients render the
	// show date in venue-local time, not the viewer's. Nil when unresolved.
	VenueTimezone *string `json:"venue_timezone"`
}

// ArtistGraphCardLabel is one label chip on the card.
type ArtistGraphCardLabel struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// ArtistGraphCardRadio is the "as heard on" line: distinct station names
// ordered by each station's TOTAL play count (summed across its radio
// shows), descending, plus the artist's total matched play count.
type ArtistGraphCardRadio struct {
	Stations  []string `json:"stations"`
	PlayCount int      `json:"play_count"`
}

// ArtistGraphCardConnections carries per-type relationship counts. Members
// folds member_of + side_project (one "people" number for the card);
// SharedLabels is carried separately from Labels above (a count of
// labelmate EDGES, not the artist's own label list).
//
// These are the artist's GLOBAL stored-relationship totals — deliberately
// not the edge counts of whatever capped/filtered graph the card floats
// over (scene graphs draw in-metro edges only; ego graphs cap at 30), so
// the numbers routinely exceed the visible lines. That mismatch is the
// point: the card says how connected the artist is site-wide.
type ArtistGraphCardConnections struct {
	Bills        int `json:"bills"`
	Similar      int `json:"similar"`
	Members      int `json:"members"`
	Radio        int `json:"radio"`
	SharedLabels int `json:"shared_labels"`
}
