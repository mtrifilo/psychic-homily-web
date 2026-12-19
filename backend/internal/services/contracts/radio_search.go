package contracts

// RadioSearchResponse is the site search's radio answer: stations and shows
// matching one query, each list ranked and limited on its own. Both lists are
// always arrays, never null.
type RadioSearchResponse struct {
	Stations []RadioSearchStation `json:"stations" doc:"Stations whose name contains the query, best match first"`
	Shows    []RadioSearchShow    `json:"shows" doc:"Shows whose name or host name contains the query, ranked by service state, then a visible aired episode, then match quality, then recency"`
}

// RadioSearchStation is one station search result. Network carries what the
// frontend needs to build the station's URL (a non-flagship sibling lives
// under its network's path); nil when the station has no network.
type RadioSearchStation struct {
	ID            uint              `json:"id"`
	Slug          string            `json:"slug"`
	Name          string            `json:"name"`
	City          *string           `json:"city"`
	State         *string           `json:"state"`
	LogoURL       *string           `json:"logo_url"`
	BroadcastType string            `json:"broadcast_type"`
	FrequencyMHz  *float64          `json:"frequency_mhz"`
	Network       *RadioNetworkInfo `json:"network"`
}

// RadioSearchShow is one show search result. EpisodeCount and LatestAirDate
// mean what they mean on RadioShowListResponse: the count includes upcoming
// placeholders, and LatestAirDate (YYYY-MM-DD) is nil when the show has no
// visible aired episode.
type RadioSearchShow struct {
	ID             uint    `json:"id"`
	Slug           string  `json:"slug"`
	Name           string  `json:"name"`
	HostName       *string `json:"host_name"`
	StationID      uint    `json:"station_id"`
	StationSlug    string  `json:"station_slug"`
	StationName    string  `json:"station_name"`
	LifecycleState string  `json:"lifecycle_state"`
	EpisodeCount   int64   `json:"episode_count"`
	LatestAirDate  *string `json:"latest_air_date"`
	ImageURL       *string `json:"image_url"`
}
