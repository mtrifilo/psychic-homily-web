package contracts

// ──────────────────────────────────────────────
// Festival Intelligence types
// ──────────────────────────────────────────────

// FestivalSummary is a lightweight reference to a festival used in intelligence responses.
type FestivalSummary struct {
	ID          uint    `json:"id"`
	Name        string  `json:"name"`
	Slug        string  `json:"slug"`
	SeriesSlug  string  `json:"series_slug"`
	EditionYear int     `json:"edition_year"`
	City        *string `json:"city"`
	State       *string `json:"state"`
}

// ArtistSummary is a lightweight reference to an artist used in intelligence responses.
type ArtistSummary struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// SimilarFestival represents a festival with computed lineup overlap metrics.
type SimilarFestival struct {
	Festival          FestivalSummary `json:"festival"`
	SharedArtistCount int             `json:"shared_artist_count"`
	Jaccard           float64         `json:"jaccard"`
	WeightedScore     float64         `json:"weighted_score"`
	TopShared         []SharedArtist  `json:"top_shared"`
}

// SharedArtist represents an artist shared between two festivals with tier context.
type SharedArtist struct {
	ArtistID     uint   `json:"artist_id"`
	Name         string `json:"name"`
	Slug         string `json:"slug"`
	TierAtSource string `json:"tier_at_source"`
	TierAtTarget string `json:"tier_at_target"`
}

// FestivalOverlap is the detailed comparison between two specific festivals.
type FestivalOverlap struct {
	FestivalA     FestivalSummary `json:"festival_a"`
	FestivalB     FestivalSummary `json:"festival_b"`
	SharedArtists []SharedArtist  `json:"shared_artists"`
	Jaccard       float64         `json:"jaccard"`
	WeightedScore float64         `json:"weighted_score"`
	AOnlyCount    int             `json:"a_only_count"`
	BOnlyCount    int             `json:"b_only_count"`
}

// TrajectoryEntry is one stop in an artist's festival billing history.
type TrajectoryEntry struct {
	FestivalName string `json:"festival_name"`
	FestivalSlug string `json:"festival_slug"`
	Year         int    `json:"year"`
	Tier         string `json:"tier"`
	Cancelled    bool   `json:"cancelled" doc:"True when every day the artist was announced for was cancelled, by the act, the day or the edition"`
}

// ArtistTrajectory is the full festival billing history for a single artist.
type ArtistTrajectory struct {
	Artist           ArtistSummary     `json:"artist"`
	Appearances      []TrajectoryEntry `json:"appearances" doc:"Oldest first, cancelled ones included"`
	BestTier         string            `json:"best_tier"`
	TotalAppearances int               `json:"total_appearances" doc:"Appearances that were not cancelled"`
	CancelledCount   int               `json:"cancelled_count" doc:"Appearances that were cancelled; not in total_appearances"`
}

// SeriesComparison shows year-over-year analysis for a recurring festival series.
type SeriesComparison struct {
	SeriesSlug       string            `json:"series_slug"`
	Editions         []SeriesEdition   `json:"editions"`
	ComparedYear     *int              `json:"compared_year" doc:"The latest year whose edition was not cancelled: the newcomers, retention and growth are this year's. Null when fewer than two such years were asked for, and those figures then mean nothing."`
	ReturningArtists []ReturningArtist `json:"returning_artists"`
	Newcomers        []SeriesNewcomer  `json:"newcomers"`
	RetentionRate    float64           `json:"retention_rate"`
	LineupGrowth     float64           `json:"lineup_growth"`
}

// SeriesEdition describes one year/edition in a festival series.
type SeriesEdition struct {
	FestivalID  uint   `json:"festival_id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Year        int    `json:"year"`
	ArtistCount int    `json:"artist_count"`
	Cancelled   bool   `json:"cancelled" doc:"True when the edition did not take place; it is then left out of the newcomers, retention and growth"`
}

// ReturningArtist is an artist who appears in multiple editions with tier changes.
type ReturningArtist struct {
	Artist ArtistSummary     `json:"artist"`
	Years  []int             `json:"years"`
	Tiers  map[string]string `json:"tiers"` // year (as string) -> tier
}

// SeriesNewcomer is an artist appearing for the first time in the latest compared edition.
type SeriesNewcomer struct {
	Artist ArtistSummary `json:"artist"`
	Tier   string        `json:"tier"`
}

// FestivalIntelligenceServiceInterface defines the contract for festival intelligence operations.
type FestivalIntelligenceServiceInterface interface {
	GetSimilarFestivals(festivalID uint, limit int) ([]SimilarFestival, error)
	GetFestivalOverlap(festivalAID, festivalBID uint) (*FestivalOverlap, error)
	GetArtistFestivalTrajectory(artistID uint) (*ArtistTrajectory, error)
	GetSeriesComparison(seriesSlug string, years []int) (*SeriesComparison, error)
}
