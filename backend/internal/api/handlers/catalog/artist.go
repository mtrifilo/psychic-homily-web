package catalog

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/handlers/shared"
	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/config"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	servicesshared "psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/services/shared/revisiondiff"
	"psychic-homily-backend/internal/utils"
)

type ArtistHandler struct {
	artistService   contracts.ArtistServiceInterface
	auditLogService contracts.AuditLogServiceInterface
	revisionService contracts.RevisionServiceInterface
	// internalSecret is the configured INTERNAL_API_SECRET, loaded once at
	// startup. The artist Bandcamp/Spotify mutation endpoints accept it as an
	// admin bypass for the discovery backfill bot.
	internalSecret string
}

func NewArtistHandler(artistService contracts.ArtistServiceInterface, auditLogService contracts.AuditLogServiceInterface, revisionService contracts.RevisionServiceInterface, cfg *config.Config) *ArtistHandler {
	var internalSecret string
	if cfg != nil {
		internalSecret = cfg.MusicDiscovery.InternalAPISecret
	}
	return &ArtistHandler{
		artistService:   artistService,
		auditLogService: auditLogService,
		revisionService: revisionService,
		internalSecret:  internalSecret,
	}
}

// matchesInternalSecret reports whether the request-supplied secret matches the
// configured internal API secret. The comparison is constant-time to avoid a
// timing oracle: these endpoints are mounted on rc.Protected (not rc.Admin)
// because a match grants an admin-equivalent bypass. An empty configured secret
// never matches, so the bypass is disabled when INTERNAL_API_SECRET is unset.
func (h *ArtistHandler) matchesInternalSecret(provided string) bool {
	if h.internalSecret == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(h.internalSecret)) == 1
}

// SearchArtistsRequest represents the autocomplete search request
type SearchArtistsRequest struct {
	Query string `query:"q" maxLength:"200" doc:"Search query for artist autocomplete" example:"radio"`
}

// SearchArtistsResponse represents the autocomplete search response
type SearchArtistsResponse struct {
	Body struct {
		Artists []*contracts.ArtistDetailResponse `json:"artists" doc:"Matching artists"`
		Count   int                               `json:"count" doc:"Number of results"`
	}
}

// SearchArtistsHandler handles GET /artists/search?q=query
func (h *ArtistHandler) SearchArtistsHandler(ctx context.Context, req *SearchArtistsRequest) (*SearchArtistsResponse, error) {
	artists, err := h.artistService.SearchArtists(req.Query)
	if err != nil {
		return nil, err
	}

	resp := &SearchArtistsResponse{}
	resp.Body.Artists = artists
	resp.Body.Count = len(artists)

	return resp, nil
}

// ListArtistListingRequest is deliberately empty.
//
// No filters, and none should be added without a consumer that needs them: this
// endpoint exists to be small, and every query parameter is another cache key
// whose payload nobody is watching. Filtering belongs on GET /artists.
type ListArtistListingRequest struct{}

// ListArtistListingResponse is the slug+name projection of the artist list.
type ListArtistListingResponse struct {
	Body struct {
		Artists []contracts.ArtistListingEntry `json:"artists" doc:"Artists reduced to slug and name"`
		Count   int                            `json:"count" doc:"Number of artists"`
	}
}

// ListArtistListingHandler handles GET /artists/listing.
//
// The narrow twin of ListArtistsHandler, for callers that build one link per
// artist and read nothing else — see contracts.ArtistListingEntry for the
// measured reason that distinction earns its own endpoint rather than a `fields`
// parameter on GET /artists (which would make that response's schema depend on
// its query string, and so untypeable by the generated frontend client).
func (h *ArtistHandler) ListArtistListingHandler(ctx context.Context, _ *ListArtistListingRequest) (*ListArtistListingResponse, error) {
	entries, err := h.artistService.GetArtistListing()
	if err != nil {
		logger.FromContext(ctx).Error("artist_listing_failed",
			"error", err.Error(),
			"request_id", logger.GetRequestID(ctx),
		)
		// The error is logged, not returned: it would be serialised into the
		// body for an unauthenticated caller, handing over raw driver text.
		return nil, huma.Error500InternalServerError("Failed to fetch artist listing")
	}

	resp := &ListArtistListingResponse{}
	resp.Body.Artists = entries
	resp.Body.Count = len(entries)

	return resp, nil
}

// defaultArtistListLimit is the page size GET /artists answers with when the
// caller names none. It must stay equal to the `default:"50"` tag below — the
// tag is what an HTTP caller gets, this is what a direct caller gets, and a
// browse page whose first screen depends on the two agreeing is why they are
// asserted together in artist_pagination_tags_test.go.
const defaultArtistListLimit = 50

// ListArtistsRequest represents the request for listing all artists
type ListArtistsRequest struct {
	State    string `query:"state" doc:"Filter by state" example:"AZ"`
	City     string `query:"city" doc:"Filter by city" example:"Phoenix"`
	Cities   string `query:"cities" doc:"Pipe-delimited multi-city filter (max 10): Phoenix,AZ|Mesa,AZ" example:"Phoenix,AZ|Mesa,AZ"`
	Limit    int    `query:"limit" default:"50" minimum:"1" maximum:"200" doc:"Maximum number of artists to return (max 200)"`
	Offset   int    `query:"offset" default:"0" minimum:"0" doc:"Offset for pagination"`
	Tags     string `query:"tags" maxLength:"512" doc:"Comma-separated tag slugs (max 10; extras are ignored). Multi-tag filter (PSY-309): AND by default (entity must have every tag); set tag_match=any for OR." example:"post-punk,phoenix"`
	TagMatch string `query:"tag_match" doc:"Tag matching mode: 'all' (default, AND) or 'any' (OR)" example:"all" enum:"all,any"`
	Missing  string `query:"missing" required:"false" maxLength:"16" enum:"listen" doc:"Restrict to a completeness gap. 'listen' selects the bands with none of spotify, bandcamp, youtube or soundcloud, and drops the default 'has an upcoming show' gate. GET /artists takes AT MOST ONE city with it, which must name its state, and reads that city as its SCENE, so it matches the scene's metro-aware, case-insensitive roster rather than the stored city string; where that place is a scene, the total equals the artists_missing_listen_link count GET /scenes/{slug}/gaps publishes for it, and that endpoint additionally 404s for a place with too few verified venues to be a scene, where this one still answers. A bare state= names no scene and keeps literal state matching. GET /artists/cities has no place parameter: it breaks the same population down by the stored city string, so its counts sum to the list total for no place at all, less the bands missing a city or a state, which belong to no row." example:"listen"`
}

// artistMissingListen is the only value the `missing` parameter takes. It must
// stay equal to the `enum:"listen"` tag above: the tag is what an HTTP caller is
// held to, this is what the handler reads, and the two are asserted together in
// artist_pagination_tags_test.go.
const artistMissingListen = "listen"

// applyArtistMissingFilter records the completeness gap a browse request asks
// for. It is the only place `missing` becomes a filter key, for the list and its
// city facet alike, so the two accept and refuse the same values.
// ListArtistsHandler additionally gates the place shape on `missing`; that
// guard is the list's alone, because the facet takes no place.
//
// It fails closed: huma's enum rejects an unrecognised value on the wire, and
// this refuses it for callers that build the request struct directly.
func applyArtistMissingFilter(missing string, filters map[string]interface{}) error {
	switch missing {
	case "":
		return nil
	case artistMissingListen:
		filters[catalog.FilterMissingListenLink] = true
		return nil
	default:
		return huma.Error422UnprocessableEntity("Unsupported missing filter")
	}
}

// ListArtistsResponse represents the response for listing artists.
//
// `total` is the whole matching set, not this page — the pager sizes itself
// from it. There is deliberately no `count` field for the page length: the
// caller already has `artists.length`, and two near-synonyms next to each other
// is how a consumer ends up captioning "6,200 artists" over 50 cards.
type ListArtistsResponse struct {
	Body struct {
		Artists []*contracts.ArtistWithShowCountResponse `json:"artists" doc:"List of artists with upcoming show counts"`
		Total   int64                                    `json:"total" doc:"Total number of artists matching the filters, across every page"`
		Limit   int                                      `json:"limit" doc:"Limit used in query"`
		Offset  int                                      `json:"offset" doc:"Offset used in query"`
	}
}

// namesOneScopeablePlaceAtMost reports whether the request names at most one
// place the gap filter can scope to.
//
// It reads the RAW parameters rather than the parsed filters, because what it
// has to catch is precisely what parsing discards: `cities` drops an entry with
// no state and truncates past its cap, both silently, so the parsed filters
// cannot tell "one place named" from "one of four survived".
//
// A request naming no city at all passes: that is the unscoped gap list.
func namesOneScopeablePlaceAtMost(req *ListArtistsRequest) bool {
	if req.Cities != "" {
		entries := strings.Split(req.Cities, "|")
		if len(entries) != 1 {
			return false
		}
		parts := strings.SplitN(entries[0], ",", 2)
		return len(parts) == 2 &&
			strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != ""
	}
	return req.City == "" || req.State != ""
}

// ListArtistsHandler handles GET /artists - returns one page of the browse list
func (h *ArtistHandler) ListArtistsHandler(ctx context.Context, req *ListArtistsRequest) (*ListArtistsResponse, error) {
	filters := make(map[string]interface{})

	if req.Cities != "" {
		// Parse pipe-delimited multi-city param: "Phoenix,AZ|Mesa,AZ"
		pairs := strings.Split(req.Cities, "|")
		var cityFilters []map[string]string
		for _, pair := range pairs {
			parts := strings.SplitN(pair, ",", 2)
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				cityFilters = append(cityFilters, map[string]string{
					"city":  strings.TrimSpace(parts[0]),
					"state": strings.TrimSpace(parts[1]),
				})
			}
		}
		// Cap at 10 cities
		if len(cityFilters) > 10 {
			cityFilters = cityFilters[:10]
		}
		if len(cityFilters) > 0 {
			filters["cities"] = cityFilters
		}
	} else {
		if req.State != "" {
			filters["state"] = req.State
		}
		if req.City != "" {
			filters["city"] = req.City
		}
	}
	// Both guards below fail closed. Answering a request that named a filter
	// with a list built under a different rule is a wrong answer rather than a
	// missing feature, and neither shape is visible to the reader once it
	// renders.
	if err := applyArtistMissingFilter(req.Missing, filters); err != nil {
		return nil, err
	}

	// The second: this filter scopes a place by its SCENE, so it answers for ONE
	// complete (city, state) place, or for none. Every other shape is refused
	// rather than silently narrowed: `cities` drops entries it cannot parse and
	// truncates past its cap, so a request naming three places could otherwise
	// be answered for one of them under a total the caller would compare against
	// the sum of three gap counts.
	if req.Missing != "" && !namesOneScopeablePlaceAtMost(req) {
		return nil, huma.Error422UnprocessableEntity(
			"The missing filter takes one city, naming its state: cities=City,ST, or city= with state=")
	}

	if tf := capBrowseTagSlugs(parseTagFilter(req.Tags, req.TagMatch)); tf.HasTags() {
		filters["tag_filter"] = tf
		// PSY-495 (Bandcamp model): when a tag filter is engaged, drop the
		// default "has upcoming shows" activity gate so tag pages are
		// evergreen discovery surfaces. A fan filtering by "punk" wants
		// every punk-tagged artist — active or not — so the facet-chip
		// count matches the list result count.
		filters["skip_active_filter"] = true
	}

	// The huma `default:"50"` covers the HTTP path; this covers the callers
	// that build the request struct directly (handler tests today, anything
	// non-HTTP later), for which an unset Limit would otherwise mean LIMIT 0.
	// Same substitution GET /venues and GET /artists/{id}/shows make.
	limit := req.Limit
	if limit == 0 {
		limit = defaultArtistListLimit
	}
	// Floored here as well as in the service so the echoed window describes the
	// query that actually RAN. huma's `minimum:"0"` blocks a negative offset on
	// the wire, but a direct caller — the same population the substitution above
	// exists for — would otherwise be told `offset: -5` under a field documented
	// as "offset used in query", and the browse pager captions its row range
	// from that field.
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}

	artists, total, err := h.artistService.GetArtistsWithShowCounts(filters, limit, offset)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to fetch artists", err)
	}

	resp := &ListArtistsResponse{}
	resp.Body.Artists = artists
	resp.Body.Total = total
	resp.Body.Limit = limit
	resp.Body.Offset = offset

	return resp, nil
}

// GetArtistCitiesRequest represents the request for getting artist cities.
//
// The narrowing half of ListArtistsRequest, spelled identically down to the
// length bound: the counts are drawn on the set GET /artists would list under the
// same parameters, and a parameter the two spell differently is a request one of
// them refuses and the other answers. TestArtistTagParamsMatch and
// TestArtistMissingParamsMatch hold them together.
//
// Only the narrowings. The PLACE half is deliberately absent because the
// response IS the per-place breakdown, and the PAGE half (limit, offset) because
// a breakdown is not paged.
type GetArtistCitiesRequest struct {
	Tags     string `query:"tags" maxLength:"512" doc:"Comma-separated tag slugs (max 10; extras are ignored). Multi-tag filter (PSY-309): AND by default (entity must have every tag); set tag_match=any for OR." example:"post-punk,phoenix"`
	TagMatch string `query:"tag_match" doc:"Tag matching mode: 'all' (default, AND) or 'any' (OR)" example:"all" enum:"all,any"`
	Missing  string `query:"missing" required:"false" maxLength:"16" enum:"listen" doc:"Restrict to a completeness gap. 'listen' selects the bands with none of spotify, bandcamp, youtube or soundcloud, and drops the default 'has an upcoming show' gate. GET /artists takes AT MOST ONE city with it, which must name its state, and reads that city as its SCENE, so it matches the scene's metro-aware, case-insensitive roster rather than the stored city string; where that place is a scene, the total equals the artists_missing_listen_link count GET /scenes/{slug}/gaps publishes for it, and that endpoint additionally 404s for a place with too few verified venues to be a scene, where this one still answers. A bare state= names no scene and keeps literal state matching. GET /artists/cities has no place parameter: it breaks the same population down by the stored city string, so its counts sum to the list total for no place at all, less the bands missing a city or a state, which belong to no row." example:"listen"`
}

// GetArtistCitiesResponse represents the response for the artist cities endpoint
type GetArtistCitiesResponse struct {
	Body struct {
		Cities []*contracts.ArtistCityResponse `json:"cities" doc:"List of cities with artist counts"`
	}
}

// GetArtistCitiesHandler handles GET /artists/cities
//
// The tag filter is capped and paired with skip_active_filter exactly as
// ListArtistsHandler does it: a tag filter engaged there drops the activity
// gate, so a facet that read the tags without the pairing would count the gated
// set under a filter that lists the evergreen one. The gap filter carries its
// own gate switch inside the service, so it needs no pairing here.
func (h *ArtistHandler) GetArtistCitiesHandler(ctx context.Context, req *GetArtistCitiesRequest) (*GetArtistCitiesResponse, error) {
	filters := map[string]interface{}{}
	if tf := capBrowseTagSlugs(parseTagFilter(req.Tags, req.TagMatch)); tf.HasTags() {
		filters["tag_filter"] = tf
		filters["skip_active_filter"] = true
	}

	if err := applyArtistMissingFilter(req.Missing, filters); err != nil {
		return nil, err
	}

	cities, err := h.artistService.GetArtistCities(filters)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to fetch artist cities", err)
	}

	resp := &GetArtistCitiesResponse{}
	resp.Body.Cities = cities

	return resp, nil
}

// GetArtistRequest represents the request for getting a single artist
type GetArtistRequest struct {
	ArtistID string `path:"artist_id" doc:"Artist ID or slug" example:"the-national"`
}

// GetArtistResponse represents the response for the get artist endpoint
type GetArtistResponse struct {
	Body *contracts.ArtistDetailResponse
}

// GetArtistHandler handles GET /artists/{artist_id} - returns a single artist by ID or slug
func (h *ArtistHandler) GetArtistHandler(ctx context.Context, req *GetArtistRequest) (*GetArtistResponse, error) {
	var artist *contracts.ArtistDetailResponse
	var err error

	// Try to parse as numeric ID first
	if id, parseErr := strconv.ParseUint(req.ArtistID, 10, 32); parseErr == nil {
		artist, err = h.artistService.GetArtist(uint(id))
	} else {
		// Fall back to slug lookup
		artist, err = h.artistService.GetArtistBySlug(req.ArtistID)
	}

	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch artist", err)
	}

	return &GetArtistResponse{Body: artist}, nil
}

// defaultArtistShowsTimeFilter is what an omitted time_filter means on BOTH the
// artist show list and its year histogram. One constant because the histogram
// drives the list's year picker: if the two defaulted differently, a caller that
// omitted the param would get a picker counting a set the list never shows.
const defaultArtistShowsTimeFilter = "upcoming"

// GetArtistShowsRequest represents the request for getting shows for an artist
type GetArtistShowsRequest struct {
	ArtistID   string `path:"artist_id" doc:"Artist ID or slug" example:"the-national"`
	Timezone   string `query:"timezone" doc:"Deprecated and ignored. The upcoming/past split is made in each show's own venue-local timezone, so a caller's zone no longer moves the boundary. Accepted for backward compatibility only." example:"America/Phoenix"`
	Limit      int    `query:"limit" default:"20" minimum:"1" maximum:"200" doc:"Maximum number of shows to return (max 200)"`
	Offset     int    `query:"offset" default:"0" minimum:"0" doc:"Offset for pagination"`
	TimeFilter string `query:"time_filter" doc:"Filter shows by time: upcoming, past, or all" example:"upcoming" enum:"upcoming,past,all"`
	// Bounded rather than open so a nonsense year is a 422 naming the field
	// rather than an empty page the caller has to diagnose. The ceiling matches
	// shared.VenueLocalYearCondition's own, above which it stops emitting the
	// sargable bounds because the Go timestamps stop round-tripping.
	Year int `query:"year" default:"0" minimum:"0" maximum:"9999" doc:"Filter to a single venue-local calendar year. 0 (default) returns every year. Use /artists/{artist_id}/shows/years to discover which years have shows."`
}

// GetArtistShowsResponse represents the response for the artist shows endpoint
type GetArtistShowsResponse struct {
	Body struct {
		Shows    []*contracts.ArtistShowResponse `json:"shows" doc:"Page of shows for this artist"`
		ArtistID uint                            `json:"artist_id" doc:"Artist ID (resolved from slug if provided)"`
		Total    int64                           `json:"total" doc:"Total shows matching the time filter and year, across all pages"`
		Limit    int                             `json:"limit" doc:"Limit used in query"`
		Offset   int                             `json:"offset" doc:"Offset used in query"`
		Year     int                             `json:"year" doc:"Year filter used in query (0 = all years)"`
	}
}

// GetArtistShowsHandler handles GET /artists/{artist_id}/shows - returns a page
// of shows for an artist.
func (h *ArtistHandler) GetArtistShowsHandler(ctx context.Context, req *GetArtistShowsRequest) (*GetArtistShowsResponse, error) {
	limit := req.Limit
	if limit == 0 {
		limit = 20
	}

	timeFilter := req.TimeFilter
	if timeFilter == "" {
		timeFilter = defaultArtistShowsTimeFilter
	}

	artistID, err := h.resolveArtistID(req.ArtistID)
	if err != nil {
		return nil, err
	}

	shows, total, err := h.artistService.GetShowsForArtist(artistID, req.Timezone, contracts.ArtistShowsQuery{
		TimeFilter: timeFilter,
		Limit:      limit,
		Offset:     req.Offset,
		Year:       req.Year,
	})
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch shows", err)
	}

	resp := &GetArtistShowsResponse{}
	resp.Body.Shows = shows
	resp.Body.ArtistID = artistID
	resp.Body.Total = total
	resp.Body.Limit = limit
	resp.Body.Offset = req.Offset
	resp.Body.Year = req.Year

	return resp, nil
}

// GetArtistShowYearsRequest represents the request parameters for an artist's
// show-year histogram.
type GetArtistShowYearsRequest struct {
	ArtistID   string `path:"artist_id" doc:"Artist ID or slug" example:"the-national"`
	TimeFilter string `query:"time_filter" doc:"Count shows by time: upcoming, past, or all" example:"past" enum:"upcoming,past,all"`
}

// GetArtistShowYearsResponse represents the response for the artist show-years endpoint
type GetArtistShowYearsResponse struct {
	Body struct {
		Years      []contracts.ArtistShowYearCount `json:"years" doc:"Venue-local calendar years that have at least one show, newest first"`
		ArtistID   uint                            `json:"artist_id" doc:"Artist ID (resolved from slug if provided)"`
		TimeFilter string                          `json:"time_filter" doc:"Time filter the counts were taken under"`
	}
}

// GetArtistShowYearsHandler handles GET /artists/{artist_id}/shows/years -
// returns the venue-local year histogram behind the show list's year picker.
//
// A sibling of the show list rather than a field on it: the picker has to offer
// every year, so the histogram must NOT narrow to the list's `year` param, and
// it does not change as the reader pages, so recomputing it per page would be
// waste. Both surfaces take the same time_filter, and must be requested with the
// same one or the picker will offer years the list cannot show.
func (h *ArtistHandler) GetArtistShowYearsHandler(ctx context.Context, req *GetArtistShowYearsRequest) (*GetArtistShowYearsResponse, error) {
	timeFilter := req.TimeFilter
	if timeFilter == "" {
		timeFilter = defaultArtistShowsTimeFilter
	}

	artistID, err := h.resolveArtistID(req.ArtistID)
	if err != nil {
		return nil, err
	}

	years, err := h.artistService.GetArtistShowYears(artistID, timeFilter)
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		return nil, huma.Error500InternalServerError("Failed to count shows by year", err)
	}

	resp := &GetArtistShowYearsResponse{}
	resp.Body.Years = years
	resp.Body.ArtistID = artistID
	resp.Body.TimeFilter = timeFilter

	return resp, nil
}

// GetArtistShowMonthsRequest represents the request parameters for an artist's
// show-month histogram.
type GetArtistShowMonthsRequest struct {
	ArtistID   string `path:"artist_id" doc:"Artist ID or slug" example:"the-national"`
	TimeFilter string `query:"time_filter" doc:"Count shows by time: upcoming, past, or all" example:"past" enum:"upcoming,past,all"`
}

// GetArtistShowMonthsResponse represents the response for the artist show-months endpoint
type GetArtistShowMonthsResponse struct {
	// CacheControl: showMonthHistogramCacheControl, the SAME constant the venue
	// month histogram sends — the two label one shared pager, so they may not
	// differ in how stale a page label is allowed to be.
	//
	// A per-client freshness window, not a capacity control; see the constant for
	// why, and for what actually bounds repeat hits on this aggregate. It matters
	// more here than on the venue twin: the artist archive has no server-side
	// seed, so every qualifying artist page view issues this read fresh.
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Months     []contracts.ArtistShowMonthCount `json:"months" doc:"Venue-local calendar months in which the artist played at least one show, newest first"`
		ArtistID   uint                             `json:"artist_id" doc:"Artist ID (resolved from slug if provided)"`
		TimeFilter string                           `json:"time_filter" doc:"Time filter the counts were taken under"`
	}
}

// GetArtistShowMonthsHandler handles GET /artists/{artist_id}/shows/months -
// returns the venue-local month histogram behind the archive's PAGE LABELS
// (PSY-1842).
//
// The finer twin of the years endpoint, with a different job. Years enumerate
// what the picker may offer; months answer "which months does page 4 cover?"
// before page 4 has been fetched. Counts alone are enough for that — a page's
// span is a function of the row ordinals it covers — which is what lets every
// page in the strip carry a label on first paint instead of only the pages the
// reader has already been to.
//
// It takes no `year`, deliberately, and unlike the list it cannot be narrowed to
// one: the archive's default view is every year, so a per-year histogram could
// not label the surface that needs labelling most. Callers scoped to a year
// filter the response.
//
// Must be requested with the SAME time_filter as the list it labels, for the same
// reason the years endpoint must be: the counts otherwise describe a different
// set of rows than the pager is paging.
func (h *ArtistHandler) GetArtistShowMonthsHandler(ctx context.Context, req *GetArtistShowMonthsRequest) (*GetArtistShowMonthsResponse, error) {
	timeFilter := req.TimeFilter
	if timeFilter == "" {
		timeFilter = defaultArtistShowsTimeFilter
	}

	artistID, err := h.resolveArtistID(req.ArtistID)
	if err != nil {
		return nil, err
	}

	months, err := h.artistService.GetArtistShowMonths(artistID, timeFilter)
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		return nil, huma.Error500InternalServerError("Failed to count shows by month", err)
	}

	resp := &GetArtistShowMonthsResponse{CacheControl: showMonthHistogramCacheControl}
	resp.Body.Months = months
	resp.Body.ArtistID = artistID
	resp.Body.TimeFilter = timeFilter

	return resp, nil
}

// resolveArtistID turns the shared {artist_id} path parameter, a numeric id or a
// slug, into an id, returning a ready-to-surface huma error.
//
// Used by exactly four reads: the show list, its year histogram, its month
// histogram, and the label list. It is NOT a family-wide invariant, and do not
// read it as one: GetArtistAliasesHandler still parses the parameter itself and
// answers a slug with 400 rather than resolving it, so /artists/{slug}/aliases
// fails where its path-siblings succeed. Widening that is an API decision, not a
// cleanup.
//
// The slug path goes through GetArtistSummaryBySlug, not GetArtistBySlug: the
// two differ only in the stats block, which is five scalar subqueries this
// caller discards. An artist page fetches the show list and both histograms by
// slug, so the difference is fifteen wasted aggregates per load.
func (h *ArtistHandler) resolveArtistID(idOrSlug string) (uint, error) {
	if id, parseErr := strconv.ParseUint(idOrSlug, 10, 32); parseErr == nil {
		return uint(id), nil
	}

	artist, err := h.artistService.GetArtistSummaryBySlug(idOrSlug)
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return 0, huma.Error404NotFound("Artist not found")
		}
		return 0, huma.Error500InternalServerError("Failed to fetch artist", err)
	}
	return artist.ID, nil
}

// ============================================================================
// Artist Labels
// ============================================================================

// GetArtistLabelsRequest represents the request for getting labels for an artist
type GetArtistLabelsRequest struct {
	ArtistID string `path:"artist_id" doc:"Artist ID or slug" example:"nirvana"`
}

// GetArtistLabelsResponse represents the response for the artist labels endpoint
type GetArtistLabelsResponse struct {
	Body struct {
		Labels []*contracts.ArtistLabelResponse `json:"labels" doc:"List of labels"`
		Count  int                              `json:"count" doc:"Number of labels"`
	}
}

// GetArtistLabelsHandler handles GET /artists/{artist_id}/labels
func (h *ArtistHandler) GetArtistLabelsHandler(ctx context.Context, req *GetArtistLabelsRequest) (*GetArtistLabelsResponse, error) {
	artistID, err := h.resolveArtistID(req.ArtistID)
	if err != nil {
		return nil, err
	}

	labels, err := h.artistService.GetLabelsForArtist(artistID)
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch labels", err)
	}

	resp := &GetArtistLabelsResponse{}
	resp.Body.Labels = labels
	resp.Body.Count = len(labels)

	return resp, nil
}

// ============================================================================
// Admin Artist Handlers
// ============================================================================

// AdminCreateArtistRequest represents the request for creating a new artist (admin only)
type AdminCreateArtistRequest struct {
	Body struct {
		Name        string  `json:"name" required:"true" doc:"Artist name" maxLength:"255"`
		City        *string `json:"city" required:"false" doc:"Artist city" maxLength:"100"`
		State       *string `json:"state" required:"false" doc:"Artist state" maxLength:"10"`
		Country     *string `json:"country" required:"false" doc:"Artist country" maxLength:"100"`
		Instagram   *string `json:"instagram" required:"false" doc:"Instagram URL" maxLength:"255"`
		Facebook    *string `json:"facebook" required:"false" doc:"Facebook URL" maxLength:"255"`
		Twitter     *string `json:"twitter" required:"false" doc:"Twitter URL" maxLength:"255"`
		YouTube     *string `json:"youtube" required:"false" doc:"YouTube URL" maxLength:"255"`
		Spotify     *string `json:"spotify" required:"false" doc:"Spotify URL" maxLength:"255"`
		SoundCloud  *string `json:"soundcloud" required:"false" doc:"SoundCloud URL" maxLength:"255"`
		Bandcamp    *string `json:"bandcamp" required:"false" doc:"Bandcamp URL" maxLength:"255"`
		Website     *string `json:"website" required:"false" doc:"Website URL" maxLength:"255"`
		Description *string `json:"description" required:"false" doc:"Markdown description (max 5000 chars)" maxLength:"5000"`
		BillAct     *bool   `json:"bill_act,omitempty" required:"false" doc:"True when the artist is an act on a show bill or festival lineup. Only then may the name be a placeholder such as TBA."`
	}
}

// AdminCreateArtistResponse represents the response for creating an artist
type AdminCreateArtistResponse struct {
	Body *contracts.ArtistDetailResponse
}

// AdminCreateArtistHandler handles POST /admin/artists
// Admin-only endpoint to create a new artist directly
func (h *ArtistHandler) AdminCreateArtistHandler(ctx context.Context, req *AdminCreateArtistRequest) (*AdminCreateArtistResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	// Validate name
	name := strings.TrimSpace(req.Body.Name)
	if name == "" {
		return nil, huma.Error422UnprocessableEntity("Artist name cannot be empty")
	}

	// Validate description length if provided
	if req.Body.Description != nil && len(*req.Body.Description) > 5000 {
		return nil, huma.Error422UnprocessableEntity("Description must be 5000 characters or fewer")
	}

	// PSY-525: URL scheme validation (http/https only) for social URL fields.
	if err := shared.ValidateSocialURLs(req.Body.Instagram, req.Body.Facebook, req.Body.Twitter,
		req.Body.YouTube, req.Body.Spotify, req.Body.SoundCloud, req.Body.Bandcamp, req.Body.Website); err != nil {
		return nil, err
	}

	// Build the create request
	createReq := &contracts.CreateArtistRequest{
		BillAct:     req.Body.BillAct != nil && *req.Body.BillAct,
		Name:        name,
		City:        req.Body.City,
		State:       req.Body.State,
		Country:     req.Body.Country,
		Instagram:   req.Body.Instagram,
		Facebook:    req.Body.Facebook,
		Twitter:     req.Body.Twitter,
		YouTube:     req.Body.YouTube,
		Spotify:     req.Body.Spotify,
		SoundCloud:  req.Body.SoundCloud,
		Bandcamp:    req.Body.Bandcamp,
		Website:     req.Body.Website,
		Description: req.Body.Description,
	}

	artist, err := h.artistService.CreateArtist(createReq)
	if err != nil {
		if mapped := shared.MapArtistError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("admin_create_artist_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to create artist (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		h.auditLogService.LogAction(user.ID, "create_artist", "artist", artist.ID, map[string]interface{}{
			"name": name,
		})
	}

	logger.FromContext(ctx).Info("admin_create_artist_success",
		"artist_id", artist.ID,
		"artist_name", name,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return &AdminCreateArtistResponse{Body: artist}, nil
}

// UpdateArtistBandcampRequest represents the request for updating bandcamp URL
type UpdateArtistBandcampRequest struct {
	ArtistID       string `path:"artist_id" validate:"required" doc:"Artist ID"`
	InternalSecret string `header:"X-Internal-Secret" doc:"Internal service secret for automated discovery"`
	Body           struct {
		BandcampEmbedURL *string `json:"bandcamp_embed_url" doc:"Bandcamp album or track URL for embedding. Set to null or empty string to clear."`
	}
}

// UpdateArtistBandcampResponse represents the response for updating bandcamp URL
type UpdateArtistBandcampResponse struct {
	Body *contracts.ArtistDetailResponse
}

// UpdateArtistBandcampHandler handles PATCH /admin/artists/{artist_id}/bandcamp
// Admin-only endpoint to update an artist's Bandcamp embed URL
// Also accepts internal service secret for automated discovery
func (h *ArtistHandler) UpdateArtistBandcampHandler(ctx context.Context, req *UpdateArtistBandcampRequest) (*UpdateArtistBandcampResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Check for internal service request (automated discovery)
	isInternalRequest := false
	if h.matchesInternalSecret(req.InternalSecret) {
		isInternalRequest = true
		logger.FromContext(ctx).Info("internal_service_request",
			"endpoint", "update_artist_bandcamp",
			"request_id", requestID,
		)
	}

	// Get user for admin check (will be nil for internal requests)
	user := middleware.GetUserFromContext(ctx)

	// Verify admin access (unless internal request)
	if !isInternalRequest {
		if user == nil || !user.IsAdmin {
			var userID uint
			if user != nil {
				userID = user.ID
			}
			logger.FromContext(ctx).Warn("admin_access_denied",
				"user_id", userID,
				"request_id", requestID,
			)
			return nil, huma.Error403Forbidden("Admin access required")
		}
	}

	// Parse artist ID
	artistID, err := strconv.ParseUint(req.ArtistID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid artist ID")
	}

	// Validate URL format if provided. The shared validator carries the refusal
	// message, so a curator sees the same sentence (and the same worked example)
	// here as through the suggest-edit and entity-request queues. Empty passes:
	// it is the clear-the-field gesture this endpoint documents.
	if req.Body.BandcampEmbedURL != nil {
		if err := utils.ValidateBandcampEmbedURL(*req.Body.BandcampEmbedURL, utils.BandcampEmbedURLLabel); err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
	}

	var adminID uint
	if user != nil {
		adminID = user.ID
	}
	logger.FromContext(ctx).Debug("admin_update_artist_bandcamp_attempt",
		"artist_id", artistID,
		"admin_id", adminID,
		"is_internal", isInternalRequest,
	)

	// Always write the embed column; an empty string clears it (the service
	// normalizes empty input to SQL NULL).
	embedValue := shared.Deref(req.Body.BandcampEmbedURL)
	serviceReq := &contracts.UpdateArtistRequest{
		BandcampEmbedURL: &embedValue,
	}

	// Mirror the embed URL into the social bandcamp profile URL.
	if embedValue != "" {
		// Extract profile URL: https://artist.bandcamp.com/album/name → https://artist.bandcamp.com
		if idx := strings.Index(embedValue, ".bandcamp.com"); idx != -1 {
			profileURL := embedValue[:idx+len(".bandcamp.com")]
			serviceReq.Bandcamp = &profileURL
		}
		// If the URL lacks a bandcamp.com host the social link is left
		// unchanged (Bandcamp stays nil — no write).
	} else {
		// Clear the social bandcamp link when clearing the embed URL.
		empty := ""
		serviceReq.Bandcamp = &empty
	}

	artist, err := h.artistService.UpdateArtist(uint(artistID), serviceReq)
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		logger.FromContext(ctx).Error("admin_update_artist_bandcamp_failed",
			"artist_id", artistID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update artist (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("admin_update_artist_bandcamp_success",
		"artist_id", artistID,
		"admin_id", adminID,
		"is_internal", isInternalRequest,
		"request_id", requestID,
	)

	return &UpdateArtistBandcampResponse{Body: artist}, nil
}

// parseHTTPURL parses rawURL and confirms it has an http/https scheme and a
// host, returning the parsed URL. Shared by the two validators below so the
// parse + scheme check lives in one place. http is accepted (not just https) to
// match the codebase's URL convention (utils.ValidateHTTPURL); the host anchor,
// not the scheme, is what rejects hostile values.
func parseHTTPURL(rawURL string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, false
	}
	if u.Hostname() == "" {
		return nil, false
	}
	return u, true
}

// ============================================================================
// Spotify URL Management
// ============================================================================

// UpdateArtistSpotifyRequest represents the request for updating Spotify URL
type UpdateArtistSpotifyRequest struct {
	ArtistID       string `path:"artist_id" validate:"required" doc:"Artist ID"`
	InternalSecret string `header:"X-Internal-Secret" doc:"Internal service secret for automated discovery"`
	Body           struct {
		SpotifyURL *string `json:"spotify_url" doc:"Spotify artist page URL. Set to null or empty string to clear."`
	}
}

// UpdateArtistSpotifyResponse represents the response for updating Spotify URL
type UpdateArtistSpotifyResponse struct {
	Body *contracts.ArtistDetailResponse
}

// UpdateArtistSpotifyHandler handles PATCH /admin/artists/{artist_id}/spotify
// Admin-only endpoint to update an artist's Spotify URL
// Also accepts internal service secret for automated discovery
func (h *ArtistHandler) UpdateArtistSpotifyHandler(ctx context.Context, req *UpdateArtistSpotifyRequest) (*UpdateArtistSpotifyResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Check for internal service request (automated discovery)
	isInternalRequest := false
	if h.matchesInternalSecret(req.InternalSecret) {
		isInternalRequest = true
		logger.FromContext(ctx).Info("internal_service_request",
			"endpoint", "update_artist_spotify",
			"request_id", requestID,
		)
	}

	// Get user for admin check (will be nil for internal requests)
	user := middleware.GetUserFromContext(ctx)

	// Verify admin access (unless internal request)
	if !isInternalRequest {
		if user == nil || !user.IsAdmin {
			var userID uint
			if user != nil {
				userID = user.ID
			}
			logger.FromContext(ctx).Warn("admin_access_denied",
				"user_id", userID,
				"request_id", requestID,
			)
			return nil, huma.Error403Forbidden("Admin access required")
		}
	}

	// Parse artist ID
	artistID, err := strconv.ParseUint(req.ArtistID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid artist ID")
	}

	// Validate URL format if provided and not empty
	if req.Body.SpotifyURL != nil && *req.Body.SpotifyURL != "" {
		if !isValidSpotifyURL(*req.Body.SpotifyURL) {
			return nil, huma.Error422UnprocessableEntity("Invalid Spotify URL format. URL must be in format: open.spotify.com/artist/{id}")
		}
	}

	var adminID uint
	if user != nil {
		adminID = user.ID
	}
	logger.FromContext(ctx).Debug("admin_update_artist_spotify_attempt",
		"artist_id", artistID,
		"admin_id", adminID,
		"is_internal", isInternalRequest,
	)

	// Always write the spotify column; an empty string clears it (the service
	// normalizes empty input to SQL NULL).
	spotifyValue := shared.Deref(req.Body.SpotifyURL)
	serviceReq := &contracts.UpdateArtistRequest{
		Spotify: &spotifyValue,
	}

	artist, err := h.artistService.UpdateArtist(uint(artistID), serviceReq)
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		logger.FromContext(ctx).Error("admin_update_artist_spotify_failed",
			"artist_id", artistID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update artist (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("admin_update_artist_spotify_success",
		"artist_id", artistID,
		"admin_id", adminID,
		"is_internal", isInternalRequest,
		"request_id", requestID,
	)

	return &UpdateArtistSpotifyResponse{Body: artist}, nil
}

// spotifyArtistPath matches an /artist/<id> segment ANYWHERE in the path, so a
// locale prefix (/intl-de/artist/...) or a trailing sub-tab (/artist/<id>/about)
// — both shapes Spotify's web player serves and admins paste verbatim — still
// validate. Id length is intentionally not pinned to 22 here: the security win
// is the open.spotify.com host anchor (below); the canonical 22-char form is a
// frontend normalization concern, and rejecting other lengths server-side would
// hard-422 real pasted URLs the BFF forwards unchanged.
var spotifyArtistPath = regexp.MustCompile(`/artist/[A-Za-z0-9]+(?:/|$)`)

// isValidSpotifyURL validates that the URL is a proper Spotify artist page URL.
// Parses and anchors on the open.spotify.com host, replacing the old substring
// check that accepted any URL merely containing "open.spotify.com/artist/" (e.g.
// on an attacker-controlled host like "https://evil.test/artist/<id>").
func isValidSpotifyURL(rawURL string) bool {
	u, ok := parseHTTPURL(rawURL)
	if !ok {
		return false
	}
	if strings.ToLower(u.Hostname()) != "open.spotify.com" {
		return false
	}
	return spotifyArtistPath.MatchString(u.Path)
}

// ============================================================================
// Delete Artist
// ============================================================================

// DeleteArtistRequest represents the request for deleting an artist
type DeleteArtistRequest struct {
	ArtistID string `path:"artist_id" validate:"required" doc:"Artist ID"`
}

// DeleteArtistHandler handles DELETE /artists/{artist_id}
// Returns 409 Conflict, to admins too, while the artist has shows, releases,
// labels, festival slots, radio plays or something a person recorded.
//
// This route is authenticated but NOT admin-gated, unlike the five sibling
// entity deletes, because the show form offers to clean up artists its own edit
// just orphaned. The caller's identity and admin flag are therefore passed to
// the service, which refuses a non-admin delete of an artist other people have
// engaged with (403). See checkArtistDelete in the catalog service.
func (h *ArtistHandler) DeleteArtistHandler(ctx context.Context, req *DeleteArtistRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	// Get authenticated user from context
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Parse artist ID
	artistID, err := strconv.ParseUint(req.ArtistID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid artist ID")
	}

	logger.FromContext(ctx).Debug("delete_artist_attempt",
		"artist_id", artistID,
		"user_id", user.ID,
		"request_id", requestID,
	)

	err = h.artistService.DeleteArtist(uint(artistID), contracts.EntityDeleteActor{
		UserID: user.ID,
		// The same field HumaAdminMiddleware gates the admin router on, taken from
		// the same context user, so "admin" means one thing across the API.
		IsAdmin: user.IsAdmin,
	})
	if err != nil {
		if mapped := shared.MapArtistError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("delete_artist_failed",
			"artist_id", artistID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to delete artist (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("artist_deleted",
		"artist_id", artistID,
		"user_id", user.ID,
		"request_id", requestID,
	)

	return nil, nil
}

// ============================================================================
// Admin Update Artist
// ============================================================================

// hasArtistUpdateFields reports whether the request carries at least one field
// to update. The admin endpoint rejects an empty PATCH with 422 rather than
// issuing a no-op write.
func hasArtistUpdateFields(req *contracts.UpdateArtistRequest) bool {
	return req.Name != nil ||
		req.State != nil ||
		req.City != nil ||
		req.Country != nil ||
		req.Description != nil ||
		req.BandcampEmbedURL != nil ||
		req.Instagram != nil ||
		req.Facebook != nil ||
		req.Twitter != nil ||
		req.YouTube != nil ||
		req.Spotify != nil ||
		req.SoundCloud != nil ||
		req.Bandcamp != nil ||
		req.Website != nil
}

// AdminUpdateArtistRequest represents the request for updating an artist (admin only)
type AdminUpdateArtistRequest struct {
	ArtistID string `path:"artist_id" validate:"required" doc:"Artist ID"`
	Body     struct {
		Name        *string `json:"name,omitempty" required:"false" doc:"Artist name"`
		City        *string `json:"city,omitempty" required:"false" doc:"City"`
		State       *string `json:"state,omitempty" required:"false" doc:"State" maxLength:"10"`
		Country     *string `json:"country,omitempty" required:"false" doc:"Country"`
		Instagram   *string `json:"instagram,omitempty" required:"false" doc:"Instagram URL" maxLength:"255"`
		Facebook    *string `json:"facebook,omitempty" required:"false" doc:"Facebook URL" maxLength:"255"`
		Twitter     *string `json:"twitter,omitempty" required:"false" doc:"Twitter/X URL" maxLength:"255"`
		Youtube     *string `json:"youtube,omitempty" required:"false" doc:"YouTube URL" maxLength:"255"`
		Spotify     *string `json:"spotify,omitempty" required:"false" doc:"Spotify URL" maxLength:"255"`
		Soundcloud  *string `json:"soundcloud,omitempty" required:"false" doc:"SoundCloud URL" maxLength:"255"`
		Bandcamp    *string `json:"bandcamp,omitempty" required:"false" doc:"Bandcamp URL" maxLength:"255"`
		Website     *string `json:"website,omitempty" required:"false" doc:"Website URL" maxLength:"255"`
		Description *string `json:"description,omitempty" required:"false" doc:"Markdown description (max 5000 chars)"`
		Summary     *string `json:"summary,omitempty" required:"false" doc:"Revision summary describing the change"`
	}
}

// AdminUpdateArtistResponse represents the response for updating an artist
type AdminUpdateArtistResponse struct {
	Body *contracts.ArtistDetailResponse
}

// AdminUpdateArtistHandler handles PATCH /admin/artists/{artist_id}
// Admin-only endpoint to update any artist fields
func (h *ArtistHandler) AdminUpdateArtistHandler(ctx context.Context, req *AdminUpdateArtistRequest) (*AdminUpdateArtistResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	// Parse artist ID
	artistID, err := strconv.ParseUint(req.ArtistID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid artist ID")
	}

	// Validate name if provided
	if req.Body.Name != nil && strings.TrimSpace(*req.Body.Name) == "" {
		return nil, huma.Error422UnprocessableEntity("Artist name cannot be empty")
	}

	// Validate description length if provided
	if req.Body.Description != nil && len(*req.Body.Description) > 5000 {
		return nil, huma.Error422UnprocessableEntity("Description must be 5000 characters or fewer")
	}

	// PSY-525: URL scheme validation (http/https only) for social URL fields.
	// (artist.go AdminUpdate uses lowercase Youtube/Soundcloud field names.)
	if err := shared.ValidateSocialURLs(req.Body.Instagram, req.Body.Facebook, req.Body.Twitter,
		req.Body.Youtube, req.Body.Spotify, req.Body.Soundcloud, req.Body.Bandcamp, req.Body.Website); err != nil {
		return nil, err
	}

	// Capture old values for revision diff (fire-and-forget safe)
	var oldArtist *contracts.ArtistDetailResponse
	if h.revisionService != nil {
		oldArtist, _ = h.artistService.GetArtist(uint(artistID))
	}

	// Trim the name at the boundary; the service applies the uniqueness guard
	// and slug regeneration, and normalizes the remaining nullable fields'
	// empty values to SQL NULL.
	var trimmedName *string
	if req.Body.Name != nil {
		trimmed := strings.TrimSpace(*req.Body.Name)
		trimmedName = &trimmed
	}
	serviceReq := &contracts.UpdateArtistRequest{
		Name:        trimmedName,
		City:        req.Body.City,
		State:       req.Body.State,
		Country:     req.Body.Country,
		Description: req.Body.Description,
		Instagram:   req.Body.Instagram,
		Facebook:    req.Body.Facebook,
		Twitter:     req.Body.Twitter,
		YouTube:     req.Body.Youtube,
		Spotify:     req.Body.Spotify,
		SoundCloud:  req.Body.Soundcloud,
		Bandcamp:    req.Body.Bandcamp,
		Website:     req.Body.Website,
	}

	if !hasArtistUpdateFields(serviceReq) {
		return nil, huma.Error422UnprocessableEntity("No fields to update")
	}

	artist, err := h.artistService.UpdateArtist(uint(artistID), serviceReq)
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		logger.FromContext(ctx).Error("admin_update_artist_failed",
			"artist_id", artistID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update artist (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget) — PSY-618: edits go to entity_edit_audit_logs
	if h.auditLogService != nil {
		h.auditLogService.LogEntityEdit(user.ID, "artist", uint(artistID), nil)
	}

	// Record revision (fire and forget)
	if h.revisionService != nil && oldArtist != nil {
		servicesshared.GoSafe(ctx, "record_revision", func() {
			changes := revisiondiff.Compare(oldArtist, artist, revisiondiff.ArtistFields)
			if len(changes) > 0 {
				summary := ""
				if req.Body.Summary != nil {
					summary = *req.Body.Summary
				}
				if err := h.revisionService.RecordRevision("artist", uint(artistID), user.ID, changes, summary); err != nil {
					logger.Default().Error("record_artist_revision_failed",
						"artist_id", artistID,
						"error", err.Error(),
					)
				}
			}
		})
	}

	logger.FromContext(ctx).Info("admin_update_artist_success",
		"artist_id", artistID,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return &AdminUpdateArtistResponse{Body: artist}, nil
}

// ============================================================================
// Artist Aliases
// ============================================================================

// GetArtistAliasesRequest represents the request for getting an artist's aliases
type GetArtistAliasesRequest struct {
	ArtistID string `path:"artist_id" doc:"Artist ID" example:"42"`
}

// GetArtistAliasesResponse represents the response for the artist aliases endpoint
type GetArtistAliasesResponse struct {
	Body struct {
		Aliases []*contracts.ArtistAliasResponse `json:"aliases" doc:"List of aliases"`
		Count   int                              `json:"count" doc:"Number of aliases"`
	}
}

// GetArtistAliasesHandler handles GET /artists/{artist_id}/aliases
func (h *ArtistHandler) GetArtistAliasesHandler(ctx context.Context, req *GetArtistAliasesRequest) (*GetArtistAliasesResponse, error) {
	artistID, err := strconv.ParseUint(req.ArtistID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid artist ID")
	}

	aliases, err := h.artistService.GetArtistAliases(uint(artistID))
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch aliases", err)
	}

	resp := &GetArtistAliasesResponse{}
	resp.Body.Aliases = aliases
	resp.Body.Count = len(aliases)

	return resp, nil
}

// AddArtistAliasRequest represents the request for adding an alias
type AddArtistAliasRequest struct {
	ArtistID string `path:"artist_id" doc:"Artist ID" example:"42"`
	Body     struct {
		Alias string `json:"alias" doc:"Alias name" example:"The Artist Formerly Known As"`
	}
}

// AddArtistAliasResponse represents the response for adding an alias
type AddArtistAliasResponse struct {
	Body *contracts.ArtistAliasResponse
}

// AddArtistAliasHandler handles POST /admin/artists/{artist_id}/aliases
func (h *ArtistHandler) AddArtistAliasHandler(ctx context.Context, req *AddArtistAliasRequest) (*AddArtistAliasResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	artistID, err := strconv.ParseUint(req.ArtistID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid artist ID")
	}

	if strings.TrimSpace(req.Body.Alias) == "" {
		return nil, huma.Error422UnprocessableEntity("Alias cannot be empty")
	}

	alias, err := h.artistService.AddArtistAlias(uint(artistID), req.Body.Alias)
	if err != nil {
		if mapped := shared.MapArtistError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("add_artist_alias_failed",
			"artist_id", artistID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to add alias (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		h.auditLogService.LogAction(user.ID, "add_artist_alias", "artist", uint(artistID), map[string]interface{}{
			"alias": req.Body.Alias,
		})
	}

	return &AddArtistAliasResponse{Body: alias}, nil
}

// DeleteArtistAliasRequest represents the request for deleting an alias
type DeleteArtistAliasRequest struct {
	ArtistID string `path:"artist_id" doc:"Artist ID" example:"42"`
	AliasID  string `path:"alias_id" doc:"Alias ID" example:"1"`
}

// DeleteArtistAliasHandler handles DELETE /admin/artists/{artist_id}/aliases/{alias_id}
func (h *ArtistHandler) DeleteArtistAliasHandler(ctx context.Context, req *DeleteArtistAliasRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	aliasID, err := strconv.ParseUint(req.AliasID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid alias ID")
	}

	err = h.artistService.RemoveArtistAlias(uint(aliasID))
	if err != nil {
		if mapped := shared.MapArtistError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("delete_artist_alias_failed",
			"alias_id", aliasID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to delete alias (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		artistID, _ := strconv.ParseUint(req.ArtistID, 10, 32)
		h.auditLogService.LogAction(user.ID, "delete_artist_alias", "artist", uint(artistID), map[string]interface{}{
			"alias_id": aliasID,
		})
	}

	return nil, nil
}

// ============================================================================
// Artist Merge
// ============================================================================

// MergeArtistsRequest represents the request for merging two artists
type MergeArtistsRequest struct {
	Body struct {
		CanonicalArtistID uint `json:"canonical_artist_id" doc:"ID of the artist to keep"`
		MergeFromArtistID uint `json:"merge_from_artist_id" doc:"ID of the artist to merge and delete"`
	}
}

// MergeArtistsResponse represents the response for merging two artists
type MergeArtistsResponse struct {
	Body *contracts.MergeArtistResult
}

// MergeArtistsHandler handles POST /admin/artists/merge
func (h *ArtistHandler) MergeArtistsHandler(ctx context.Context, req *MergeArtistsRequest) (*MergeArtistsResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	if req.Body.CanonicalArtistID == 0 || req.Body.MergeFromArtistID == 0 {
		return nil, huma.Error422UnprocessableEntity("Both canonical_artist_id and merge_from_artist_id are required")
	}

	result, err := h.artistService.MergeArtists(req.Body.CanonicalArtistID, req.Body.MergeFromArtistID)
	if err != nil {
		if mapped := shared.MapArtistError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("merge_artists_failed",
			"canonical_id", req.Body.CanonicalArtistID,
			"merge_from_id", req.Body.MergeFromArtistID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to merge artists (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		h.auditLogService.LogAction(user.ID, "merge_artists", "artist", req.Body.CanonicalArtistID, map[string]interface{}{
			"merged_artist_id":   req.Body.MergeFromArtistID,
			"merged_artist_name": result.MergedArtistName,
			"shows_moved":        result.ShowsMoved,
		})
	}

	logger.FromContext(ctx).Info("artists_merged",
		"canonical_id", req.Body.CanonicalArtistID,
		"merged_id", req.Body.MergeFromArtistID,
		"merged_name", result.MergedArtistName,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return &MergeArtistsResponse{Body: result}, nil
}
