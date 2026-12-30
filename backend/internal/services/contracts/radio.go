package contracts

import (
	"encoding/json"
	"time"
)

// ──────────────────────────────────────────────
// Radio Station types
// ──────────────────────────────────────────────

// CreateRadioStationRequest represents the data needed to create a new radio station
type CreateRadioStationRequest struct {
	Name             string           `json:"name" validate:"required"`
	Slug             string           `json:"slug"`
	Description      *string          `json:"description"`
	City             *string          `json:"city"`
	State            *string          `json:"state"`
	Country          *string          `json:"country"`
	Timezone         *string          `json:"timezone"`
	StreamURL        *string          `json:"stream_url"`
	StreamURLs       *json.RawMessage `json:"stream_urls,omitempty"`
	Website          *string          `json:"website"`
	DonationURL      *string          `json:"donation_url"`
	DonationEmbedURL *string          `json:"donation_embed_url"`
	LogoURL          *string          `json:"logo_url"`
	Social           *json.RawMessage `json:"social,omitempty"`
	BroadcastType    string           `json:"broadcast_type" validate:"required"`
	FrequencyMHz     *float64         `json:"frequency_mhz"`
	PlaylistSource   *string          `json:"playlist_source"`
	PlaylistConfig   *json.RawMessage `json:"playlist_config,omitempty"`
}

// UpdateRadioStationRequest represents the data that can be updated on a radio station
type UpdateRadioStationRequest struct {
	Name             *string          `json:"name"`
	Description      *string          `json:"description"`
	City             *string          `json:"city"`
	State            *string          `json:"state"`
	Country          *string          `json:"country"`
	Timezone         *string          `json:"timezone"`
	StreamURL        *string          `json:"stream_url"`
	StreamURLs       *json.RawMessage `json:"stream_urls,omitempty"`
	Website          *string          `json:"website"`
	DonationURL      *string          `json:"donation_url"`
	DonationEmbedURL *string          `json:"donation_embed_url"`
	LogoURL          *string          `json:"logo_url"`
	Social           *json.RawMessage `json:"social,omitempty"`
	BroadcastType    *string          `json:"broadcast_type"`
	FrequencyMHz     *float64         `json:"frequency_mhz"`
	PlaylistSource   *string          `json:"playlist_source"`
	PlaylistConfig   *json.RawMessage `json:"playlist_config,omitempty"`
	IsActive         *bool            `json:"is_active"`
}

// RadioNetworkInfo is the per-station view of its parent network, embedded
// in RadioStationDetailResponse and RadioStationListResponse. `is_flagship`
// is the bool on the *station* (radio_stations.is_flagship) — true means
// THIS station is the network's primary/default broadcast. Frontend uses
// it to render WFMU 91.1 as the default tab and the 3 stream-only siblings
// as secondary tabs.
type RadioNetworkInfo struct {
	Slug       string `json:"slug"`
	Name       string `json:"name"`
	IsFlagship bool   `json:"is_flagship"`
}

// RadioSiblingStationResponse is a sibling station within the same network,
// embedded in RadioStationDetailResponse.SiblingStations. Includes every
// station in the network OTHER than the one this response represents, so a
// tab bar can render the full set with the active tab highlighted.
type RadioSiblingStationResponse struct {
	ID            uint     `json:"id"`
	Slug          string   `json:"slug"`
	Name          string   `json:"name"`
	BroadcastType string   `json:"broadcast_type"`
	FrequencyMHz  *float64 `json:"frequency_mhz"`
	IsFlagship    bool     `json:"is_flagship"`
}

// RadioStationDetailResponse represents the full radio station data returned to clients
type RadioStationDetailResponse struct {
	ID                  uint                          `json:"id"`
	Name                string                        `json:"name"`
	Slug                string                        `json:"slug"`
	Description         *string                       `json:"description"`
	City                *string                       `json:"city"`
	State               *string                       `json:"state"`
	Country             *string                       `json:"country"`
	Timezone            *string                       `json:"timezone"`
	StreamURL           *string                       `json:"stream_url"`
	StreamURLs          *json.RawMessage              `json:"stream_urls"`
	Website             *string                       `json:"website"`
	DonationURL         *string                       `json:"donation_url"`
	DonationEmbedURL    *string                       `json:"donation_embed_url"`
	LogoURL             *string                       `json:"logo_url"`
	Social              *json.RawMessage              `json:"social"`
	BroadcastType       string                        `json:"broadcast_type"`
	FrequencyMHz        *float64                      `json:"frequency_mhz"`
	PlaylistSource      *string                       `json:"playlist_source"`
	PlaylistConfig      *json.RawMessage              `json:"playlist_config"`
	LastPlaylistFetchAt *time.Time                    `json:"last_playlist_fetch_at"`
	IsActive            bool                          `json:"is_active"`
	NetworkID           *uint                         `json:"network_id"`
	NetworkSlug         *string                       `json:"network_slug"`
	Network             *RadioNetworkInfo             `json:"network"`
	SiblingStations     []RadioSiblingStationResponse `json:"sibling_stations"`
	ShowCount           int                           `json:"show_count"`
	CreatedAt           time.Time                     `json:"created_at"`
	UpdatedAt           time.Time                     `json:"updated_at"`
}

// RadioStationListResponse represents a radio station in list views
type RadioStationListResponse struct {
	ID              uint                          `json:"id"`
	Name            string                        `json:"name"`
	Slug            string                        `json:"slug"`
	City            *string                       `json:"city"`
	State           *string                       `json:"state"`
	Country         *string                       `json:"country"`
	BroadcastType   string                        `json:"broadcast_type"`
	FrequencyMHz    *float64                      `json:"frequency_mhz"`
	LogoURL         *string                       `json:"logo_url"`
	IsActive        bool                          `json:"is_active"`
	NetworkID       *uint                         `json:"network_id"`
	NetworkSlug     *string                       `json:"network_slug"`
	Network         *RadioNetworkInfo             `json:"network"`
	SiblingStations []RadioSiblingStationResponse `json:"sibling_stations"`
	ShowCount       int                           `json:"show_count"`
}

// ──────────────────────────────────────────────
// Radio Show types
// ──────────────────────────────────────────────

// CreateRadioShowRequest represents the data needed to create a new radio show
type CreateRadioShowRequest struct {
	Name            string           `json:"name" validate:"required"`
	Slug            string           `json:"slug"`
	HostName        *string          `json:"host_name"`
	Description     *string          `json:"description"`
	ScheduleDisplay *string          `json:"schedule_display"`
	Schedule        *json.RawMessage `json:"schedule,omitempty"`
	GenreTags       *json.RawMessage `json:"genre_tags,omitempty"`
	ArchiveURL      *string          `json:"archive_url"`
	ImageURL        *string          `json:"image_url"`
	ExternalID      *string          `json:"external_id"`
}

// UpdateRadioShowRequest represents the data that can be updated on a radio show
type UpdateRadioShowRequest struct {
	Name            *string          `json:"name"`
	HostName        *string          `json:"host_name"`
	Description     *string          `json:"description"`
	ScheduleDisplay *string          `json:"schedule_display"`
	Schedule        *json.RawMessage `json:"schedule,omitempty"`
	GenreTags       *json.RawMessage `json:"genre_tags,omitempty"`
	ArchiveURL      *string          `json:"archive_url"`
	ImageURL        *string          `json:"image_url"`
	IsActive        *bool            `json:"is_active"`
	// ScheduleLocked, when set, pins schedule provenance (PSY-1186): true protects the
	// schedule from the weekly WFMU scrape; false resumes auto-scrape. When omitted, a
	// schedule edit (Schedule != nil) auto-locks (an explicit hand-curation).
	ScheduleLocked *bool `json:"schedule_locked"`
	// LifecycleState, when set, explicitly sets the show's operational state — the only
	// write path for it (PSY-1172). Valid values: active | dormant | retired. 'retired'
	// is the manual-only "ended forever" signal the nightly janitor never sets and never
	// clobbers; a manual active/dormant is advisory and may be re-reconciled on the
	// next janitor run — by schedule-grid membership on WFMU-family stations, by
	// episode recency elsewhere (PSY-1348; schedule_locked=true pins the setting on
	// grid stations). An invalid value is rejected (no DB write).
	LifecycleState *string `json:"lifecycle_state"`
}

// RadioShowDetailResponse represents the full radio show data returned to clients
type RadioShowDetailResponse struct {
	ID              uint             `json:"id"`
	StationID       uint             `json:"station_id"`
	StationName     string           `json:"station_name"`
	StationSlug     string           `json:"station_slug"`
	Name            string           `json:"name"`
	Slug            string           `json:"slug"`
	HostName        *string          `json:"host_name"`
	Description     *string          `json:"description"`
	ScheduleDisplay *string          `json:"schedule_display"`
	Schedule        *json.RawMessage `json:"schedule"`
	// ScheduleLocked: true means an admin curated this schedule by hand and the weekly
	// WFMU scrape leaves it alone (PSY-1186). Emitted so the admin show editor can show the
	// lock state and toggle it (the "Lock schedule" switch, PSY-1193); it also auto-locks on
	// a structured-schedule edit.
	ScheduleLocked bool             `json:"schedule_locked"`
	GenreTags      *json.RawMessage `json:"genre_tags"`
	ArchiveURL     *string          `json:"archive_url"`
	ImageURL       *string          `json:"image_url"`
	IsActive       bool             `json:"is_active"`
	// LifecycleState (active | dormant | retired) is the operational signal the
	// janitor maintains (PSY-1155/PSY-1348): 'active' = on the current schedule grid
	// (WFMU-family stations) or aired within the dormancy window (stations with no
	// schedule source); 'dormant' = inactive/historical (still browsable). The station shows
	// directory reads it for its active count / sort bucket / dimming
	// (PSY-1326, StationShowsDirectory); ListShows is intentionally NOT
	// filtered by it (historical archives stay served).
	LifecycleState string    `json:"lifecycle_state"`
	EpisodeCount   int64     `json:"episode_count"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// RadioShowListResponse represents a radio show in list views
type RadioShowListResponse struct {
	ID          uint    `json:"id"`
	StationID   uint    `json:"station_id"`
	StationName string  `json:"station_name"`
	Name        string  `json:"name"`
	Slug        string  `json:"slug"`
	HostName    *string `json:"host_name"`
	// ScheduleDisplay is the human-readable air slot ("Mon 9pm-12am"),
	// surfaced in list rows for the station-page shows directory (PSY-1050).
	ScheduleDisplay *string          `json:"schedule_display"`
	GenreTags       *json.RawMessage `json:"genre_tags"`
	ImageURL        *string          `json:"image_url"`
	IsActive        bool             `json:"is_active"`
	// LifecycleState (active | dormant | retired) — see RadioShowDetailResponse.
	// Surfaced in list rows so the station page can split active vs historical shows.
	LifecycleState string `json:"lifecycle_state"`
	EpisodeCount   int64  `json:"episode_count"`
	// ScheduleLocked (PSY-1186) — true when the schedule is hand-curated and the weekly
	// WFMU scrape leaves it alone. Surfaced in admin list rows so an admin can see at a
	// glance which shows are pinned vs scrape-managed (PSY-1193).
	ScheduleLocked bool `json:"schedule_locked"`
	// LatestAirDate is the air date (YYYY-MM-DD) of the show's most recent
	// episode, nil when the show has no episodes (PSY-1048).
	LatestAirDate *string `json:"latest_air_date"`
	// LatestStartsAt/LatestEndsAt are the frozen air window of that same
	// latest visible episode (PSY-1306) — nil when the show has no episodes
	// or the latest one is windowless. The frontend renders the directory's
	// LAST column viewer-local from these, agreeing with the playlists feed.
	LatestStartsAt *time.Time `json:"latest_starts_at"`
	LatestEndsAt   *time.Time `json:"latest_ends_at"`
}

// ──────────────────────────────────────────────
// Radio Episode types
// ──────────────────────────────────────────────

// RadioEpisodePreviewArtist is one artist in an episode row's short
// "played" preview — raw name plus knowledge-graph link when matched (PSY-1048).
type RadioEpisodePreviewArtist struct {
	ArtistName string  `json:"artist_name"`
	ArtistID   *uint   `json:"artist_id"`
	ArtistSlug *string `json:"artist_slug"`
}

// RadioEpisodeResponse represents a radio episode in list views
type RadioEpisodeResponse struct {
	ID              uint    `json:"id"`
	ShowID          uint    `json:"show_id"`
	Title           *string `json:"title"`
	AirDate         string  `json:"air_date"`
	AirTime         *string `json:"air_time"`
	DurationMinutes *int    `json:"duration_minutes"`
	ArchiveURL      *string `json:"archive_url"`
	// StartsAt/EndsAt are the frozen air window (PSY-1152); Status is the
	// lifecycle state (scheduled/live/aired/archived) computed on read from that
	// window — "live" only inside it. A null window is never "live" (e.g. WFMU
	// until PSY-1159 lands the schedule).
	StartsAt *time.Time `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at"`
	Status   string     `json:"status"`
	// IsUpcoming marks an episode whose air_date is still in the future in the
	// station's local timezone — a not-yet-aired broadcast (PSY-1205). Windowless
	// providers (WFMU) can't express this through Status (a null air window
	// settles to "aired"), so the per-show archive uses this flag to label
	// upcoming rows instead of rendering them as empty, aired-looking playlists.
	IsUpcoming bool      `json:"is_upcoming"`
	PlayCount  int       `json:"play_count"`
	CreatedAt  time.Time `json:"created_at"`
	// ArtistPreview holds the first few distinct artists from the episode's
	// playlist, in play order (PSY-1048).
	ArtistPreview []RadioEpisodePreviewArtist `json:"artist_preview"`
}

// RadioStationEpisodeRow is an episode row in the station-scoped and
// dial-wide latest-playlists feeds: episode fields plus show and station
// attribution (PSY-1048). Station-scoped feeds are strictly per-station
// (PSY-1074); the station_* fields exist for the dial-wide hub feed.
type RadioStationEpisodeRow struct {
	ID      uint    `json:"id"`
	Title   *string `json:"title"`
	AirDate string  `json:"air_date"`
	// StartsAt/EndsAt are the frozen air window (PSY-1238), nullable —
	// windowless rows (no-slot pop-ups, providers without times) carry nil.
	// The frontend renders these in the VIEWER's timezone (PSY-1298).
	StartsAt      *time.Time                  `json:"starts_at"`
	EndsAt        *time.Time                  `json:"ends_at"`
	PlayCount     int                         `json:"play_count"`
	ArchiveURL    *string                     `json:"archive_url"`
	ShowID        uint                        `json:"show_id"`
	ShowName      string                      `json:"show_name"`
	ShowSlug      string                      `json:"show_slug"`
	StationID     uint                        `json:"station_id"`
	StationName   string                      `json:"station_name"`
	StationSlug   string                      `json:"station_slug"`
	ArtistPreview []RadioEpisodePreviewArtist `json:"artist_preview"`
}

// RadioEpisodeDetailResponse represents the full radio episode data
type RadioEpisodeDetailResponse struct {
	ID          uint    `json:"id"`
	ShowID      uint    `json:"show_id"`
	ShowName    string  `json:"show_name"`
	ShowSlug    string  `json:"show_slug"`
	StationName string  `json:"station_name"`
	StationSlug string  `json:"station_slug"`
	Title       *string `json:"title"`
	AirDate     string  `json:"air_date"`
	AirTime     *string `json:"air_time"`
	// StartsAt/EndsAt are the frozen air window (PSY-1238), nil for windowless
	// episodes; StationTimezone is the station's IANA zone (nil when unset).
	// The detail page renders its "aired ..." line viewer-local from the
	// window, with a station-local aside via the timezone (PSY-1306).
	StartsAt        *time.Time `json:"starts_at"`
	EndsAt          *time.Time `json:"ends_at"`
	StationTimezone *string    `json:"station_timezone"`
	// IsUpcoming marks a not-yet-aired episode (air_date > station-local today),
	// PSY-1205 — the detail page labels it "upcoming" instead of "aired {date}".
	IsUpcoming      bool                `json:"is_upcoming"`
	DurationMinutes *int                `json:"duration_minutes"`
	Description     *string             `json:"description"`
	ArchiveURL      *string             `json:"archive_url"`
	MixcloudURL     *string             `json:"mixcloud_url"`
	GenreTags       *json.RawMessage    `json:"genre_tags"`
	MoodTags        *json.RawMessage    `json:"mood_tags"`
	PlayCount       int                 `json:"play_count"`
	Plays           []RadioPlayResponse `json:"plays"`
	CreatedAt       time.Time           `json:"created_at"`
}

// ──────────────────────────────────────────────
// Radio Play types
// ──────────────────────────────────────────────

// RadioPlayResponse represents a single track played in a radio episode
type RadioPlayResponse struct {
	ID                     uint       `json:"id"`
	EpisodeID              uint       `json:"episode_id"`
	Position               int        `json:"position"`
	ArtistName             string     `json:"artist_name"`
	TrackTitle             *string    `json:"track_title"`
	AlbumTitle             *string    `json:"album_title"`
	LabelName              *string    `json:"label_name"`
	ReleaseYear            *int       `json:"release_year"`
	IsNew                  bool       `json:"is_new"`
	RotationStatus         *string    `json:"rotation_status"`
	DJComment              *string    `json:"dj_comment"`
	IsLivePerformance      bool       `json:"is_live_performance"`
	IsRequest              bool       `json:"is_request"`
	ArtistID               *uint      `json:"artist_id"`
	ArtistSlug             *string    `json:"artist_slug"`
	ReleaseID              *uint      `json:"release_id"`
	ReleaseSlug            *string    `json:"release_slug"`
	LabelID                *uint      `json:"label_id"`
	LabelSlug              *string    `json:"label_slug"`
	MusicBrainzArtistID    *string    `json:"musicbrainz_artist_id"`
	MusicBrainzRecordingID *string    `json:"musicbrainz_recording_id"`
	MusicBrainzReleaseID   *string    `json:"musicbrainz_release_id"`
	AirTimestamp           *time.Time `json:"air_timestamp"`
}

// ──────────────────────────────────────────────
// Now-playing types (PSY-1022)
// ──────────────────────────────────────────────

// Now-playing source discriminators. "live" means the payload came from the
// station's provider live API (KEXP plays, NTS live, WFMU current-shows);
// "latest_archive" means the provider has no live source (or it failed) and
// the payload is the v1 heuristic — the most-active show's latest archived
// episode.
const (
	NowPlayingSourceLive          = "live"
	NowPlayingSourceLatestArchive = "latest_archive"
)

// RadioNowPlayingShowRef is the matched our-DB show behind a now-playing
// payload. Nil on the response when the live show name couldn't be matched
// to exactly one of the station's shows (PSY-1073: WFMU's catalog is
// duplicated across channel stations, so matching is scoped to the requested
// station and ambiguity yields nil rather than a wrong link).
type RadioNowPlayingShowRef struct {
	ID       uint    `json:"id"`
	Name     string  `json:"name"`
	Slug     string  `json:"slug"`
	HostName *string `json:"host_name"`
}

// RadioNowPlayingTrack is the current track of a now-playing payload. Field
// names mirror RadioPlayResponse (minus the persistence-only id/episode_id/
// position) so frontend track renderers work on both shapes.
type RadioNowPlayingTrack struct {
	ArtistName     string  `json:"artist_name"`
	TrackTitle     *string `json:"track_title"`
	AlbumTitle     *string `json:"album_title"`
	LabelName      *string `json:"label_name"`
	ReleaseYear    *int    `json:"release_year"`
	RotationStatus *string `json:"rotation_status"`
	DJComment      *string `json:"dj_comment"`
	ArtistID       *uint   `json:"artist_id"`
	ArtistSlug     *string `json:"artist_slug"`
	ReleaseID      *uint   `json:"release_id"`
	ReleaseSlug    *string `json:"release_slug"`
	LabelID        *uint   `json:"label_id"`
	LabelSlug      *string `json:"label_slug"`
}

// RadioNowPlayingResponse is the GET /radio-stations/{slug}/now-playing
// payload (PSY-1022).
//
// Invariant: Source == "live" implies OnAir == true — adapters that find no
// active broadcast yield the archive fallback instead of a half-live payload,
// so consumers can key the ON AIR treatment on either field consistently.
type RadioNowPlayingResponse struct {
	Source string `json:"source" enum:"live,latest_archive" doc:"Where this payload came from: the provider's live API, or the latest-archive fallback"`
	OnAir  bool   `json:"on_air" doc:"True only when a live source confirmed an active broadcast"`
	// Show is the matched our-DB show; nil when the live show name/external-id
	// couldn't be matched unambiguously. ShowName always carries the raw name
	// (live: as reported by the provider; archive: the DB show's name) so the
	// UI can render unmatched shows as plain text instead of a dead link.
	Show     *RadioNowPlayingShowRef `json:"show"`
	ShowName *string                 `json:"show_name"`
	// HostName is the live-reported host (e.g. WFMU's "... with Jody Peyote"),
	// set even when the show itself didn't match; nil for archive payloads
	// (use Show.HostName there).
	HostName     *string               `json:"host_name"`
	CurrentTrack *RadioNowPlayingTrack `json:"current_track"`
	// RecentArtists is up to 4 distinct previously-played artists (most recent
	// first), from the live source when it carries a play history (KEXP), else
	// from the fallback episode's playlist.
	RecentArtists []RadioEpisodePreviewArtist `json:"recent_artists"`
	// EpisodeAirDate (YYYY-MM-DD) is the air date of the episode this payload
	// deep-links to. Archive fallback: the archived episode the payload was
	// derived from. Live (PSY-1509): present iff the matched show has an
	// episode row whose frozen air window covers now — the currently-airing
	// episode; nil when the show is unmatched or no covering row exists (the
	// date is never fabricated).
	EpisodeAirDate *string `json:"episode_air_date"`
	// EpisodeStartsAt/EpisodeEndsAt are that episode's frozen air window
	// (PSY-1306) — nil whenever EpisodeAirDate is nil, and for windowless
	// archive episodes. The ON AIR box renders its playlist date viewer-local
	// from these.
	EpisodeStartsAt *time.Time `json:"episode_starts_at"`
	EpisodeEndsAt   *time.Time `json:"episode_ends_at"`
}

// ──────────────────────────────────────────────
// Aggregation / stats types
// ──────────────────────────────────────────────

// RadioTopArtistResponse represents a top-played artist for a show
type RadioTopArtistResponse struct {
	ArtistName   string  `json:"artist_name"`
	ArtistID     *uint   `json:"artist_id"`
	ArtistSlug   *string `json:"artist_slug"`
	PlayCount    int     `json:"play_count"`
	EpisodeCount int     `json:"episode_count"`
}

// RadioTopLabelResponse represents a top-featured label for a show
type RadioTopLabelResponse struct {
	LabelName string  `json:"label_name"`
	LabelID   *uint   `json:"label_id"`
	LabelSlug *string `json:"label_slug"`
	PlayCount int     `json:"play_count"`
}

// RadioAsHeardOnMaxEpisodes caps RadioAsHeardOnResponse.Episodes.
const RadioAsHeardOnMaxEpisodes = 10

// RadioAsHeardOnResponse represents a station/show where an entity was played.
// PlayCount and LastPlayed cover every play; Episodes lists only episodes a
// day URL can open (the same-day winner GetEpisodeByShowAndDate resolves to),
// so every entry's anchor names a row on the page its link opens. LatestPlayID
// and LatestPlayPosition always describe Episodes[0] and are zero when
// Episodes is empty.
type RadioAsHeardOnResponse struct {
	StationID          uint                    `json:"station_id"`
	StationName        string                  `json:"station_name"`
	StationSlug        string                  `json:"station_slug"`
	ShowID             uint                    `json:"show_id"`
	ShowName           string                  `json:"show_name"`
	ShowSlug           string                  `json:"show_slug"`
	PlayCount          int                     `json:"play_count"`
	LastPlayed         string                  `json:"last_played" doc:"Air date of the most recent play, YYYY-MM-DD" example:"2026-11-02"`
	LatestPlayID       uint                    `json:"latest_play_id" doc:"radio_plays id of episodes[0]'s play; 0 when episodes is empty"`
	LatestPlayPosition int                     `json:"latest_play_position" doc:"Playlist position of episodes[0]'s play; 0 when episodes is empty"`
	Episodes           []RadioAsHeardOnEpisode `json:"episodes" doc:"The most recent episodes that played the entity on this show, newest first, at most 10, each with its latest play of the entity"`
}

// RadioAsHeardOnEpisode is one episode that played the entity, addressed by its
// latest play of it: /radio/{station_slug}/{show_slug}/{air_date}#play-{play_id}.
type RadioAsHeardOnEpisode struct {
	AirDate    string  `json:"air_date" doc:"Episode air date, YYYY-MM-DD" example:"2026-11-02"`
	PlayID     uint    `json:"play_id"`
	Position   int     `json:"position"`
	TrackTitle *string `json:"track_title"`
}

// RadioNewReleaseRadarEntry represents a new release discovered across radio stations
type RadioNewReleaseRadarEntry struct {
	ArtistName   string  `json:"artist_name"`
	ArtistID     *uint   `json:"artist_id"`
	ArtistSlug   *string `json:"artist_slug"`
	AlbumTitle   *string `json:"album_title"`
	LabelName    *string `json:"label_name"`
	ReleaseID    *uint   `json:"release_id"`
	ReleaseSlug  *string `json:"release_slug"`
	LabelID      *uint   `json:"label_id"`
	LabelSlug    *string `json:"label_slug"`
	PlayCount    int     `json:"play_count"`
	StationCount int     `json:"station_count"`
}

// ──────────────────────────────────────────────
// Station graph (PSY-1081) — station-scoped radio co-occurrence subgraph
// ──────────────────────────────────────────────
//
// The radio analog of SceneGraphResponse (PSY-367) / VenueBillNetworkResponse
// (PSY-365): same four-block shape (`station` info, `clusters`, `nodes`,
// `links`) so the shared frontend ForceGraphView renders any of the three.
//
// Edges are derived AT QUERY TIME from radio_plays scoped to this station's
// episodes. The aggregate radio_artist_affinity table (PSY-169) collapses
// station attribution to a station_count integer — it does not record WHICH
// stations contributed a pair — so the aggregate radio_cooccurrence edges in
// artist_relationships cannot be filtered to a single station.

// RadioStationGraphResponse is the payload for GET /radio-stations/{slug}/graph.
type RadioStationGraphResponse struct {
	Station  RadioStationGraphInfo      `json:"station"`
	Clusters []RadioStationGraphCluster `json:"clusters"`
	Nodes    []RadioStationGraphNode    `json:"nodes"`
	Links    []RadioStationGraphLink    `json:"links"`
}

// RadioStationGraphInfo holds station metadata and aggregate counts for the
// graph. Mirrors SceneGraphInfo / VenueBillNetworkInfo.
type RadioStationGraphInfo struct {
	ID          uint   `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	ArtistCount int    `json:"artist_count"` // nodes in the response (top-N cap applied)
	EdgeCount   int    `json:"edge_count"`   // co-occurrence pairs above the min threshold
	// Window labels the active time window so the frontend can caption the
	// graph without reverse-engineering the filter. One of: "last_12m"
	// (default), "all_time".
	Window string `json:"window"`
}

// RadioStationGraphCluster groups artists by the radio show (on this station)
// they are most played on — the station analog of the scene graph's
// primary-venue cluster signal. Shows below the size threshold roll into a
// single "other" cluster, matching the scene-graph rules.
type RadioStationGraphCluster struct {
	ID         string `json:"id"`          // "rs_<show_id>" or "other"
	Label      string `json:"label"`       // radio show name or "Other"
	Size       int    `json:"size"`        // number of artists in this cluster
	ColorIndex int    `json:"color_index"` // 0-7 = Okabe-Ito index; -1 = "other" (grey)
}

// RadioStationGraphNode represents an artist in the station graph.
type RadioStationGraphNode struct {
	ID                uint   `json:"id"`
	Name              string `json:"name"`
	Slug              string `json:"slug"`
	City              string `json:"city,omitempty"`
	State             string `json:"state,omitempty"`
	UpcomingShowCount int    `json:"upcoming_show_count"`
	ClusterID         string `json:"cluster_id"` // matches RadioStationGraphCluster.ID
	IsIsolate         bool   `json:"is_isolate"` // true when the artist has no in-graph edges
	// PlayCount is the artist's play count on this station within the active
	// window — the station analog of VenueBillNetworkNode.AtVenueShowCount.
	PlayCount int `json:"play_count"`
}

// RadioStationGraphLink represents a within-station co-occurrence edge.
// Type is always "radio_cooccurrence" so the frontend edge grammar matches
// the aggregate relationship edges. Detail carries `co_occurrence_count`
// (episodes on THIS station where both artists appeared, within the window)
// and `last_co_occurrence` (YYYY-MM-DD).
type RadioStationGraphLink struct {
	SourceID       uint    `json:"source_id"`
	TargetID       uint    `json:"target_id"`
	Type           string  `json:"type"`
	Score          float64 `json:"score"`
	Detail         any     `json:"detail,omitempty"`
	IsCrossCluster bool    `json:"is_cross_cluster"` // derived: source.cluster_id != target.cluster_id
}

// RadioStatsResponse represents overall radio stats
type RadioStatsResponse struct {
	TotalStations int   `json:"total_stations"`
	TotalShows    int   `json:"total_shows"`
	TotalEpisodes int   `json:"total_episodes"`
	TotalPlays    int64 `json:"total_plays"`
	MatchedPlays  int64 `json:"matched_plays"`
	UniqueArtists int   `json:"unique_artists"`
}

// ──────────────────────────────────────────────
// Radio Guide types (PSY-1053)
// ──────────────────────────────────────────────

// RadioGuideStationRef identifies a guide row's station.
type RadioGuideStationRef struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// RadioGuideShowRef identifies a guide row's show.
type RadioGuideShowRef struct {
	ID       uint    `json:"id"`
	Slug     string  `json:"slug"`
	Name     string  `json:"name"`
	HostName *string `json:"host_name,omitempty"`
}

// RadioGuideRow is one scheduled airing on the /radio hub guide. StartsAt /
// EndsAt are instants (the frontend renders them viewer-local per PSY-1298);
// StationTimezone feeds the station-local aside (PSY-1306 idiom).
type RadioGuideRow struct {
	Station         RadioGuideStationRef `json:"station"`
	Show            RadioGuideShowRef    `json:"show"`
	StartsAt        time.Time            `json:"starts_at"`
	EndsAt          time.Time            `json:"ends_at"`
	StationTimezone string               `json:"station_timezone"`
}

// RadioGuideResponse is the dial-wide ON NOW / UP NEXT guide, computed from
// scraped weekly schedules — stations without schedule data contribute no
// rows (the guide's honesty contract; see GetRadioGuide).
type RadioGuideResponse struct {
	OnNow       []RadioGuideRow `json:"on_now"`
	UpNext      []RadioGuideRow `json:"up_next"`
	GeneratedAt time.Time       `json:"generated_at"`
}

// ──────────────────────────────────────────────
// Import pipeline types
// ──────────────────────────────────────────────

// RadioImportResult summarizes the result of a station or incremental import operation.
//
// EpisodeFetchErrors counts episodes whose playlist fetch failed (PSY-1119):
// the episode row exists (inserted by this import or already stored) but its
// plays could not be retrieved, so all of that episode's plays were lost. A
// non-zero count means the import "finished with episode errors":
// EpisodesImported still counts those episodes, and EpisodesCreated counts the
// ones this import inserted, but the import is NOT clean. MatchPersistErrors counts plays that
// computed a match the matcher could not persist to the DB (they remain
// unmatched on disk despite a positive match). Both are surfaced in Errors as
// well so they land in the job error_log; the counts give callers a queryable
// signal without parsing the log text.
type RadioImportResult struct {
	ShowsDiscovered  int `json:"shows_discovered"`
	EpisodesImported int `json:"episodes_imported"`
	// EpisodesRetracted counts placeholder rows the retraction reconcile
	// deleted this run (PSY-1286) — the only path that destroys episode rows
	// automatically, so the count belongs in the run result, not just logs.
	EpisodesRetracted int `json:"episodes_retracted,omitempty"`
	// EpisodesCreated counts the episode rows this import inserted; an episode
	// it found already stored counts in EpisodesImported only. PlaysCreated
	// counts the play rows its inserts added; PlaysImported counts the plays it
	// attempted, duplicates included.
	EpisodesCreated    int      `json:"episodes_created"`
	PlaysImported      int      `json:"plays_imported"`
	PlaysCreated       int      `json:"plays_created"`
	PlaysMatched       int      `json:"plays_matched"`
	EpisodeFetchErrors int      `json:"episode_fetch_errors,omitempty"`
	MatchPersistErrors int      `json:"match_persist_errors,omitempty"`
	Errors             []string `json:"errors,omitempty"`

	// CategorizedErrors is the structured, pre-typed companion to Errors (PSY-1141):
	// each entry carries the radio_sync_run_errors category decided AT THE SOURCE
	// (importEpisode/importPlays/the orchestrators), so the sync layer records the
	// real category instead of substring-guessing from Errors. Parallel to Errors
	// (same order, same length) on the import path. Empty on the discover path,
	// which keeps the free-text categorizeErrorString fallback.
	CategorizedErrors []RadioRunError `json:"categorized_errors,omitempty"`

	// ShowFetchesAttempted and ShowFetchesSucceeded count the show episode
	// listings an incremental fetch tried through its provider and the ones
	// that returned without error. They are read by the scheduled fetch
	// cycles' outcome and are not serialized.
	ShowFetchesAttempted int `json:"-"`
	ShowFetchesSucceeded int `json:"-"`
}

// RadioRunError is one structured, pre-categorized import error (PSY-1141),
// mirroring the radio_sync_run_errors columns. Category is a
// catalog.RadioSyncRunError* value chosen where the error's type is still known;
// EpisodeRef is the episode external id when the error is episode-scoped.
type RadioRunError struct {
	Category   string  `json:"category"`
	Detail     string  `json:"detail"`
	EpisodeRef *string `json:"episode_ref,omitempty"`
}

// RadioRosterShow is a provider-roster show that discovery saw but did NOT persist
// (PSY-1153 create-on-first-episode): a radio_shows row is created only once the
// show's first episode is successfully ingested, so discovery returns the roster
// metadata for the discover run's create-on-first step (createOnFirstForRoster) to
// materialize. Mirrors the catalog-layer RadioShowImport (kept here so the contracts
// layer doesn't import the service layer).
type RadioRosterShow struct {
	ExternalID  string  `json:"external_id"`
	Name        string  `json:"name"`
	HostName    *string `json:"host_name,omitempty"`
	Description *string `json:"description,omitempty"`
	ImageURL    *string `json:"image_url,omitempty"`
	ArchiveURL  *string `json:"archive_url,omitempty"`
}

// RadioDiscoverResult summarizes the result of discovering shows for a station.
// ShowsDiscovered + ShowNames count every show the provider returned. ShowsNew +
// NewShowNames count the roster shows that did NOT already have a row.
//
// PSY-1153: discovery no longer persists rows. NewRosterShows carries the not-yet-
// persisted new shows (external_id + metadata); the SAME discover run then creates a
// row (+ imports episodes) for each that aired in the window, via create-on-first
// (createOnFirstForRoster). ShowsNew is therefore a count of new-show *candidates*, not
// rows created; CreatedShowNames reports the ones actually materialized.
type RadioDiscoverResult struct {
	ShowsDiscovered int               `json:"shows_discovered"`
	ShowNames       []string          `json:"show_names"`
	ShowsNew        int               `json:"shows_new"`
	NewShowNames    []string          `json:"new_show_names"`
	NewRosterShows  []RadioRosterShow `json:"new_roster_shows"`
	// CreatedShowNames are the roster shows the discover run actually CREATED via
	// create-on-first-episode (had ≥1 episode in the window) — a subset of
	// NewShowNames. Drives the "new shows" notification on real creations (PSY-1153).
	CreatedShowNames []string `json:"created_show_names"`
	Errors           []string `json:"errors,omitempty"`

	// RosterFailed is true when the station's roster request failed. It is read
	// by the scheduled discover cycle's outcome and is not serialized.
	RosterFailed bool `json:"-"`
}

// EpisodeImportResult summarizes the result of importing a single episode's playlist.
//
// DropSummary, when non-empty, is a single-line per-episode aggregate of plays
// that were dropped or truncated at the import boundary (PSY-885). Format:
// "dropped N plays: X over-length titles truncated, Y missing artist_name".
// The summary is also bubbled up to RadioImportResult.Errors by the batch
// orchestrators so partial-import outcomes are visible in admin job logs
// without ballooning the field with per-play entries.
//
// FetchError (PSY-1119), when non-empty, means provider.FetchPlaylist failed
// for this episode: the episode row exists (EpisodeCreated says whether this
// import inserted it) but ALL of its plays were lost.
// This is distinct from a legitimately empty playlist — KEXP returns (nil, nil)
// for a 404 / no-start-time episode, which leaves FetchError empty and is NOT
// an error. MatchPersistErrors counts plays whose computed match could not be
// written back to the DB (they remain unmatched on disk despite matching).
type EpisodeImportResult struct {
	PlaysImported int `json:"plays_imported"`
	// PlaysCreated is the play rows this import's insert added; a play already
	// stored for the episode counts in PlaysImported only.
	PlaysCreated int `json:"plays_created"`
	// EpisodeCreated is true when this import inserted the episode row. It is
	// read by the import orchestrators and is not serialized.
	EpisodeCreated     bool   `json:"-"`
	PlaysMatched       int    `json:"plays_matched"`
	DropSummary        string `json:"drop_summary,omitempty"`
	FetchError         string `json:"fetch_error,omitempty"`
	MatchPersistErrors int    `json:"match_persist_errors,omitempty"`

	// Typed signals for structured categorization (PSY-1141), so the sync layer
	// does not have to re-parse DropSummary/FetchError. TruncatedPlays and
	// DroppedPlays split DropSummary into its two distinct categories (truncation
	// salvage vs validation drop); FetchErrorCategory is the typed category of a
	// FetchError, classified where the provider error is still live.
	TruncatedPlays     int    `json:"truncated_plays,omitempty"`
	DroppedPlays       int    `json:"dropped_plays,omitempty"`
	FetchErrorCategory string `json:"fetch_error_category,omitempty"`
}

// MatchResult summarizes the result of running the matching engine.
//
// PersistErrors (PSY-1119) counts plays that computed a positive match but
// whose update could not be written to the DB. Such plays are NOT counted in
// Matched — they remain unmatched on disk — so PersistErrors surfaces a failure
// that would otherwise only appear in logs. PersistErrors <= Unmatched.
type MatchResult struct {
	Total         int `json:"total"`
	Matched       int `json:"matched"`
	Unmatched     int `json:"unmatched"`
	PersistErrors int `json:"persist_errors,omitempty"`
	// Run is set when a bulk rematch was enqueued asynchronously (PSY-1364). Poll
	// GET /admin/radio/sync-runs/{id} for progress; single-name rematch leaves this nil.
	Run *RadioSyncRunResponse `json:"run,omitempty"`
}

// ReMatchRequest optionally scopes a radio rematch to a single artist or label
// name. An empty request rematches all unmatched plays.
type ReMatchRequest struct {
	ArtistName string `json:"artist_name,omitempty" doc:"Rematch only plays with this artist_name" example:"Boy Harsher"`
	LabelName  string `json:"label_name,omitempty" doc:"Rematch only plays with this label_name" example:"Sacred Bones"`
	Force      bool   `json:"force,omitempty" doc:"Re-try plays previously marked no_match or ambiguous"`
}

// GlobalRematchRequest scopes a bulk async rematch job (PSY-1364).
type GlobalRematchRequest struct {
	StationID *uint `json:"station_id,omitempty"`
	ShowID    *uint `json:"show_id,omitempty"`
	Force     bool  `json:"force,omitempty" doc:"Re-try plays previously marked no_match or ambiguous"`
}

// ──────────────────────────────────────────────
// Unmatched play management types
// ──────────────────────────────────────────────

// UnmatchedPlayGroup represents a group of unmatched plays by artist name.
type UnmatchedPlayGroup struct {
	ArtistName       string           `json:"artist_name"`
	PlayCount        int              `json:"play_count"`
	StationNames     []string         `json:"station_names"`
	SuggestedMatches []SuggestedMatch `json:"suggested_matches"`
}

// SuggestedMatch represents a suggested artist match for unmatched plays.
type SuggestedMatch struct {
	ArtistID   uint   `json:"artist_id"`
	ArtistName string `json:"artist_name"`
	ArtistSlug string `json:"artist_slug"`
}

// The audit_logs row recorded when an admin links one radio play: action
// AuditActionLinkRadioPlay, entity_type AuditEntityRadioPlay, entity_id the
// play id, and metadata keys AuditMetaArtistID, AuditMetaReleaseID and
// AuditMetaLabelID holding the ids the request set (null when unset).
const (
	AuditActionLinkRadioPlay = "link_radio_play"
	AuditEntityRadioPlay     = "radio_play"
	AuditMetaArtistID        = "artist_id"
	AuditMetaReleaseID       = "release_id"
	AuditMetaLabelID         = "label_id"
)

// LinkPlayRequest represents a request to link a play to entities.
type LinkPlayRequest struct {
	ArtistID  *uint `json:"artist_id"`
	ReleaseID *uint `json:"release_id"`
	LabelID   *uint `json:"label_id"`
}

// BulkLinkRequest represents a request to bulk-link all plays by artist_name to an artist.
type BulkLinkRequest struct {
	ArtistName string `json:"artist_name"`
	ArtistID   uint   `json:"artist_id"`
}

// BulkLinkResult summarizes the result of a bulk link operation.
type BulkLinkResult struct {
	Updated int `json:"updated"`
}

// ──────────────────────────────────────────────
// Import job types
// ──────────────────────────────────────────────

// RadioSyncRunResponse is the DTO for a radio_sync_runs row — the unified trace
// of any ingestion run (scheduled, manual, or auto-backfill) returned by the
// manual-trigger + poll endpoints (PSY-1135). It replaces RadioImportJobResponse:
// honest 1:1 with the radio_sync_runs columns, exposing the run_type, trigger,
// partial status, derived unmatched count, and the structured per-run error list
// the old import-job DTO could not represent.
type RadioSyncRunResponse struct {
	ID uint `json:"id"`
	// StationID is omitted on global rematch runs (no station filter).
	StationID   *uint  `json:"station_id,omitempty"`
	StationName string `json:"station_name,omitempty"`
	// ShowID/ShowName are set for show-scoped runs — backfills AND the PSY-1333
	// slot fetches (run_type='fetch' with a show scope); nil for station-scoped
	// discover/fetch runs.
	ShowID   *uint   `json:"show_id,omitempty"`
	ShowName *string `json:"show_name,omitempty"`

	RunType string `json:"run_type"` // discover | fetch | backfill | rematch
	Trigger string `json:"trigger"`  // scheduled | manual | auto_backfill
	Status  string `json:"status"`   // running | success | partial | failed | skipped | cancelled

	// WindowStart/WindowEnd are the requested historic range (backfill only),
	// formatted YYYY-MM-DD; nil on discover/fetch runs.
	WindowStart *string `json:"window_start,omitempty"`
	WindowEnd   *string `json:"window_end,omitempty"`

	// EpisodesCreated and PlaysCreated count the rows the run inserted, beside
	// the handled counts EpisodesImported and PlaysImported. A run written by
	// code that predates the created counts reads 0 in both, meaning not
	// counted. Episode rows the airing-feed ingest inserts belong to no run, so
	// no run's EpisodesCreated includes them.
	EpisodesFound    int `json:"episodes_found"`
	EpisodesImported int `json:"episodes_imported"`
	EpisodesCreated  int `json:"episodes_created"`
	PlaysImported    int `json:"plays_imported"`
	PlaysCreated     int `json:"plays_created"`
	PlaysMatched     int `json:"plays_matched"`
	PlaysUnmatched   int `json:"plays_unmatched"`

	CurrentEpisodeDate *string `json:"current_episode_date,omitempty"`
	BreakerSkipped     bool    `json:"breaker_skipped"`

	Errors []RadioSyncRunErrorResponse `json:"errors,omitempty"`

	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// RadioSyncRunErrorResponse is one categorized error recorded against a sync run
// (radio_sync_run_errors), surfaced in the poll payload (PSY-1135).
type RadioSyncRunErrorResponse struct {
	Category   string  `json:"category"`
	Detail     *string `json:"detail,omitempty"`
	EpisodeRef *string `json:"episode_ref,omitempty"`
}

// RadioStationHealthResponse is the DTO for a radio_station_health rollup (PSY-1132),
// surfaced to the admin health-card UI (PSY-1129/P5). Rate fields are nullable: nil =
// never computed (distinct from 0.0 = computed and genuinely zero). A station that has
// never run has no health row — the read path synthesizes a zero-value response (rates
// nil, consecutive_failures 0, breaker closed) so every station still renders a card.
//
// NOTE (PSY-1129): the three rate fields (RecentSuccessRate, PlayMatchRate,
// ZeroPlayEpisodeRate) are exposed but NOT yet populated by any writer —
// updateStationHealth writes only breaker/failure/last-run/last-success — so they read
// nil in prod until the rate-compute writer lands (tracked: PSY-1201). The read surface
// is forward-correct; the health-card FE (PSY-1200) should treat nil rates as "—".
type RadioStationHealthResponse struct {
	StationID           uint       `json:"station_id"`
	StationName         string     `json:"station_name"`
	StationSlug         string     `json:"station_slug"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	LastRunAt           *time.Time `json:"last_run_at,omitempty"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	BreakerState        string     `json:"breaker_state"`
	BreakerTrippedAt    *time.Time `json:"breaker_tripped_at,omitempty"`
	RecentSuccessRate   *float64   `json:"recent_success_rate,omitempty"`
	PlayMatchRate       *float64   `json:"play_match_rate,omitempty"`
	ZeroPlayEpisodeRate *float64   `json:"zero_play_episode_rate,omitempty"`
	UpdatedAt           *time.Time `json:"updated_at,omitempty"`
}

// SyncAffinityResult summarizes the result of syncing radio affinity data
// to artist relationships.
type SyncAffinityResult struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
	Deleted int `json:"deleted"`
	// Failed counts per-row writes that were logged and skipped; the sync
	// continues past individual failures rather than aborting the batch.
	Failed int `json:"failed"`
	// SourcesErr is the failure to record the radio source rows of the synced
	// links. The links are written either way; the caller reports it as a
	// failed step without stopping the cycle, and the next sync records them.
	SourcesErr error `json:"-"`
}

// ──────────────────────────────────────────────
// Radio Service Interface
// ──────────────────────────────────────────────

// RadioServiceInterface defines the contract for radio station, show, episode, and play operations.
type RadioServiceInterface interface {
	// Station CRUD
	CreateStation(req *CreateRadioStationRequest) (*RadioStationDetailResponse, error)
	GetStation(stationID uint) (*RadioStationDetailResponse, error)
	GetStationBySlug(slug string) (*RadioStationDetailResponse, error)
	ResolveStationIDBySlug(slug string) (uint, error)
	ListStations(filters map[string]interface{}) ([]*RadioStationListResponse, error)
	UpdateStation(stationID uint, req *UpdateRadioStationRequest) (*RadioStationDetailResponse, error)
	DeleteStation(stationID uint) error

	// Show CRUD
	CreateShow(stationID uint, req *CreateRadioShowRequest) (*RadioShowDetailResponse, error)
	GetShow(showID uint) (*RadioShowDetailResponse, error)
	GetShowBySlug(slug string) (*RadioShowDetailResponse, error)
	ListShows(stationID uint, sortBy string) ([]*RadioShowListResponse, error)
	UpdateShow(showID uint, req *UpdateRadioShowRequest) (*RadioShowDetailResponse, error)
	DeleteShow(showID uint) error

	// Episodes
	GetEpisodes(showID uint, limit, offset int) ([]*RadioEpisodeResponse, int64, error)
	GetEpisodeByShowAndDate(showID uint, airDate string) (*RadioEpisodeDetailResponse, error)
	GetEpisodeDetail(episodeID uint) (*RadioEpisodeDetailResponse, error)
	GetStationEpisodes(stationID uint, limit, offset int) ([]*RadioStationEpisodeRow, int64, error)
	GetRecentEpisodes(limit, offset int) ([]*RadioStationEpisodeRow, int64, error)

	// Now-playing (PSY-1022)
	GetStationNowPlaying(stationID uint) (*RadioNowPlayingResponse, error)

	// Aggregation queries
	GetTopArtistsForShow(showID uint, periodDays, limit int) ([]*RadioTopArtistResponse, error)
	GetTopLabelsForShow(showID uint, periodDays, limit int) ([]*RadioTopLabelResponse, error)
	GetTopArtistsForStation(stationID uint, periodDays, limit int) ([]*RadioTopArtistResponse, error)
	GetTopLabelsForStation(stationID uint, periodDays, limit int) ([]*RadioTopLabelResponse, error)
	GetAsHeardOnForArtist(artistID uint) ([]*RadioAsHeardOnResponse, error)
	GetAsHeardOnForRelease(releaseID uint) ([]*RadioAsHeardOnResponse, error)
	// The paged reads return the unpaged reads' rows in the same order, limit
	// at a time, with the number of rows in the whole list.
	GetAsHeardOnForArtistPage(artistID uint, limit, offset int) ([]*RadioAsHeardOnResponse, int64, error)
	GetAsHeardOnForReleasePage(releaseID uint, limit, offset int) ([]*RadioAsHeardOnResponse, int64, error)
	GetNewReleaseRadar(stationID uint, limit int) ([]*RadioNewReleaseRadarEntry, error)
	GetStationGraph(stationID uint, window string, limit int) (*RadioStationGraphResponse, error)

	// Stats
	GetRadioStats() (*RadioStatsResponse, error)

	// Guide (PSY-1053) — `now` injected so tests pin the clock.
	GetRadioGuide(now time.Time) (*RadioGuideResponse, error)

	// Import pipeline
	ImportStation(stationID uint, backfillDays int) (*RadioImportResult, error)
	FetchNewEpisodes(stationID uint) (*RadioImportResult, error)
	ImportEpisodePlaylist(showID uint, episodeExternalID string) (*EpisodeImportResult, error)
	DiscoverStationShows(stationID uint) (*RadioDiscoverResult, error)

	// Matching
	MatchPlays(episodeID uint) (*MatchResult, error)

	// Unmatched play management
	GetUnmatchedPlays(stationID uint, limit, offset int) ([]*UnmatchedPlayGroup, int64, error)
	LinkPlay(playID uint, req *LinkPlayRequest) error
	BulkLinkPlays(req *BulkLinkRequest) (*BulkLinkResult, error)

	// Affinity
	ComputeAffinity() error
	SyncAffinityToRelationships() (*SyncAffinityResult, error)

	// Re-matching
	ReMatchUnmatched() (*MatchResult, error)
	ReMatchUnmatchedWithFilter(req *ReMatchRequest) (*MatchResult, error)

	// Unified sync triggers + observability (PSY-1135). The manual triggers are
	// async: they open a radio_sync_runs row, return its poll handle, and execute
	// in the background. Discover/fetch are station-scoped; backfill is show-scoped.
	TriggerStationSync(stationID uint, mode string) (*RadioSyncRunResponse, error)
	TriggerShowBackfill(showID uint, since, until string) (*RadioSyncRunResponse, error)
	TriggerGlobalRematch(opts GlobalRematchRequest) (*RadioSyncRunResponse, error)
	GetSyncRun(runID uint) (*RadioSyncRunResponse, error)
	CancelSyncRun(runID uint) error
	// Observability feeds (PSY-1129/P5). ListSyncRuns returns recent runs newest-first
	// (stationID nil = global), optionally filtered by exact status and by scope
	// (PSY-1343: ""/"all" = everything, "sweep" hides show-scoped slot-fetch rows,
	// "scoped" shows only them), paginated; the int64 is the unfiltered-by-page total
	// for the matched set. Station-health reads back the radio_station_health rollup
	// for the health-card UI.
	ListSyncRuns(stationID *uint, status, scope string, limit, offset int) ([]*RadioSyncRunResponse, int64, error)
	GetStationHealth(stationID uint) (*RadioStationHealthResponse, error)
	ListStationHealth() ([]*RadioStationHealthResponse, error)
}
