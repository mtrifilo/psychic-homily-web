package catalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/handlers/shared"
	"psychic-homily-backend/internal/api/middleware"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/respond"
	"psychic-homily-backend/internal/services/contracts"
	servicesshared "psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/services/shared/revisiondiff"
	"psychic-homily-backend/internal/utils"
)

// ShowHandler handles show-related HTTP requests
type ShowHandler struct {
	showService       contracts.ShowServiceInterface
	showStateService  contracts.ShowStateServiceInterface
	showImportService contracts.ShowImportServiceInterface
	savedShowService  contracts.SavedShowServiceInterface
	discordService    contracts.DiscordServiceInterface
	extractionService contracts.ExtractionServiceInterface
	// revisionService records field-level edit history on the direct-save
	// path (PSY-563). May be nil in tests; production wiring lives in
	// routes/shows.go and admin/shows.go.
	revisionService contracts.RevisionServiceInterface
	// showVisibility gates the markdown export on the same rule GET /shows/{id}
	// enforces (PSY-1939). Required; see shared.ShowSubResourceVisible.
	showVisibility contracts.ShowVisibilityInterface
	// auditLogService records who changed a show's visibility. May be nil in
	// tests.
	auditLogService contracts.AuditLogServiceInterface
}

// NewShowHandler creates a new show handler
func NewShowHandler(
	showService contracts.ShowServiceInterface,
	showStateService contracts.ShowStateServiceInterface,
	showImportService contracts.ShowImportServiceInterface,
	savedShowService contracts.SavedShowServiceInterface,
	discordService contracts.DiscordServiceInterface,
	extractionService contracts.ExtractionServiceInterface,
	revisionService contracts.RevisionServiceInterface,
	showVisibility contracts.ShowVisibilityInterface,
	auditLogService contracts.AuditLogServiceInterface,
) *ShowHandler {
	return &ShowHandler{
		showService:       showService,
		showStateService:  showStateService,
		showImportService: showImportService,
		savedShowService:  savedShowService,
		discordService:    discordService,
		extractionService: extractionService,
		revisionService:   revisionService,
		showVisibility:    showVisibility,
		auditLogService:   auditLogService,
	}
}

// Artist represents an artist in a show request.
//
// set_type is the curated bill role and is authoritative when present:
// is_headliner is derived from it, so a client may send set_type alone. The enum
// is enforced by the generated OpenAPI schema on both the create and the update
// body, which is why neither Resolve nor the update handler re-checks it; the
// show service backstops in-process callers that bypass the schema.
//
// This struct is shared by POST /shows and PUT /shows/{show_id}, and both read
// an act that states NEITHER field the same way: omitting both fields is the
// caller saying nothing about that act's slot, and the show service reads bill
// position 0 as the headliner only while no act on that bill names one
// (catalog.suppressPositionInferenceWhenHeadlinerNamed). Neither handler
// defaults the flag, because a defaulted false is indistinguishable from a
// caller who chose it. The doc tags below publish that rule; keep them in step
// with the service.
type Artist struct {
	ID          *uint   `json:"id,omitempty"`
	Name        *string `json:"name,omitempty"`
	IsHeadliner *bool   `json:"is_headliner,omitempty" doc:"Legacy headliner flag. Ignored when set_type is present, which is authoritative. Omit it to say nothing about this act's slot; an act that states neither field is read as the headliner only when it is first on the bill, text_acts included, AND no other act names a headliner. Sending false states that this act is not the headliner and holds bill position out of it."`
	SetType     *string `json:"set_type,omitempty" enum:"headliner,direct_support,opener,special_guest,dj,performer" doc:"Curated bill role. Authoritative over is_headliner when present. Omit when the slot is not known; the show then stores 'performer', meaning 'on the bill, slot unknown', which must not be rendered as a role. One exception: an act that omits BOTH this and is_headliner is stored 'headliner' when it is first on a bill, text_acts included, where no act names a headliner. Once any act does name one (by either field), the acts that stated nothing store 'performer' rather than being inferred from list position."`

	InstagramHandle *string `json:"instagram_handle,omitempty"`
}

// Venue represents a venue in a show request
type Venue struct {
	ID      *uint   `json:"id,omitempty"`
	Name    *string `json:"name,omitempty"`
	City    *string `json:"city,omitempty"`
	State   *string `json:"state,omitempty" maxLength:"10"`
	Address *string `json:"address,omitempty"`
}

// ShowTextActInput is a performer in a show request that has no artist page. No
// artist is created for it and nothing links to it.
type ShowTextActInput struct {
	Name     string  `json:"name" minLength:"1" maxLength:"255" doc:"The performer's name in the source's words. Unique on the bill, whatever its case."`
	Kind     *string `json:"kind,omitempty" maxLength:"255" doc:"What the performer is in the source's words, for example DJ set. Omit when the source does not say."`
	Position *int    `json:"position,omitempty" minimum:"0" doc:"0-based place on the whole bill, artists included. Omit to bill the performer after everyone else. A place past the end of the bill, or one an earlier text act holds, reads as the nearest free one, and counts again when the bill grows."`
}

// CreateShowRequestBody represents the request body with preprocessing
type CreateShowRequestBody struct {
	Title     *string   `json:"title,omitempty" doc:"Show title (optional)"`
	EventDate time.Time `json:"event_date" validate:"required" doc:"Event date and time"`
	// DoorsAt / MusicAt are optional display times. They do not replace
	// EventDate, which stays the show's canonical instant.
	DoorsAt        *time.Time `json:"doors_at,omitempty" doc:"When doors open (RFC3339)"`
	MusicAt        *time.Time `json:"music_at,omitempty" doc:"When the first set starts (RFC3339)"`
	City           string     `json:"city" doc:"City where the show takes place"`
	State          string     `json:"state" doc:"State where the show takes place" maxLength:"10"`
	Price          *float64   `json:"price,omitempty" doc:"Ticket price (advance price when a door price is also given)"`
	DoorPrice      *float64   `json:"door_price,omitempty" doc:"Price at the door"`
	AgeRequirement *string    `json:"age_requirement,omitempty" doc:"Age requirement (e.g., '21+', 'All Ages')"`
	Description    *string    `json:"description,omitempty" doc:"Show description" required:"false"`
	TicketURL      *string    `json:"ticket_url,omitempty" doc:"Ticket purchase URL" required:"false"`
	// NOTE: `validate:"..."` tags are NOT enforced here — huma reads its own schema
	// tags (minItems/maxItems/...), not go-playground `validate`, and this repo wires
	// no validator. The real per-field validation is the Resolve method below, where
	// the PSY-1267 artist/venue count caps are enforced.
	Venues  []Venue  `json:"venues" validate:"required,min=1" doc:"List of venues for the show"`
	Artists []Artist `json:"artists,omitempty" required:"false" doc:"List of artists in the show. A show needs an artist or a title: without an artist, title is required."`
	// TextActs do not satisfy the artist-or-title rule: a name nobody can open
	// does not name the show.
	TextActs  []ShowTextActInput `json:"text_acts,omitempty" required:"false" doc:"Performers on the bill that have no artist page. A name that is also one of the artists is not kept."`
	NightKind *string            `json:"night_kind,omitempty" required:"false" maxLength:"255" doc:"The kind of night in the source's words, for example dance party. Omit when the source does not say. It does not mark a party night; is_party_night does."`
	// IsPartyNight is stated, not derived: a concert can have no artist page too.
	IsPartyNight bool  `json:"is_party_night,omitempty" required:"false" doc:"True for a party night: a night known by its name, not by who performs. It counts only while no artist is on the bill. Such a show is in the shows list and on its venue's page only, and alerts no follower. With an artist on the bill, the show is a concert whatever this says. Default false."`
	IsPrivate    *bool `json:"is_private,omitempty" doc:"If true, show is private and only visible to submitter"`
	// AllowFarFutureDate is the explicit override for the far-future
	// event_date bound. Admin-only: any other caller sending true is refused.
	AllowFarFutureDate *bool `json:"allow_far_future_date,omitempty" required:"false" doc:"Admin only. If true, accept an event_date more than 18 months ahead, which is otherwise refused."`
}

// Artist/venue count caps for a single show (PSY-1267). These bound
// outbound-enrichment amplification: each novel artist creates an entity that
// enqueues a MusicBrainz/Wikidata/Commons lookup, so an uncapped array lets one
// authenticated request fan out into thousands of third-party lookups. DoS safety
// bounds, not product limits — observed real maxima are 10 artists / 1 venue per
// show (prod, 2026-06-28), so these leave generous headroom.
const (
	maxShowArtists = 50
	maxShowVenues  = 10
)

// showPriceField pairs one of a show's two prices with how to name it in an
// error: its wire key for the error Location, its sentence-case label for the
// message.
type showPriceField struct {
	jsonName string
	label    string
	value    *float64
}

// showPriceFields is the ONE list of a show's prices (PSY-1864). Both write
// paths -- the create resolver and the update handler -- range over it, so the
// advance and door halves cannot end up with different ceilings or differently
// worded refusals. A third price would be one entry here, not two more branches
// in two files.
func showPriceFields(price, doorPrice *float64) [2]showPriceField {
	return [2]showPriceField{
		{jsonName: "price", label: "Price", value: price},
		{jsonName: "door_price", label: "Door price", value: doorPrice},
	}
}

// outOfShowPriceRange reports whether a supplied price falls outside the shared
// rail. A nil price is absent, not invalid.
func outOfShowPriceRange(price *float64) bool {
	return price != nil && (*price < contracts.MinShowPrice || *price > contracts.MaxShowPrice)
}

// showTextActErrors validates the text-only names of a create or an update.
// artistCount is how many artists the same request bills: the two share one cap,
// because they share one bill. The schema bounds each field; this covers what it
// cannot see, a blank name, one billed twice and the shared cap.
func showTextActErrors(acts []ShowTextActInput, artistCount int) []error {
	if len(acts) == 0 {
		return nil
	}
	if len(acts)+artistCount > maxShowArtists {
		return []error{billTooLongError(len(acts) + artistCount)}
	}
	var errs []error
	seen := make(map[string]bool, len(acts))
	for i, act := range acts {
		name := strings.ToLower(strings.TrimSpace(act.Name))
		message := ""
		switch {
		case name == "":
			message = "Name is required"
		case seen[name]:
			message = "This name is already on the bill"
		}
		if message != "" {
			errs = append(errs, &huma.ErrorDetail{
				Location: fmt.Sprintf("body.text_acts[%d].name", i),
				Message:  message,
				Value:    act.Name,
			})
		}
		seen[name] = true
	}
	return errs
}

func billTooLongError(billed int) error {
	return &huma.ErrorDetail{
		Location: "body.text_acts",
		Message:  fmt.Sprintf("A show may have at most %d artists and text-only names together", maxShowArtists),
		Value:    billed,
	}
}

func toServiceTextActs(acts []ShowTextActInput) []contracts.CreateShowTextAct {
	out := make([]contracts.CreateShowTextAct, len(acts))
	for i, act := range acts {
		out[i] = contracts.CreateShowTextAct{
			Name: act.Name, Kind: shared.Deref(act.Kind), Position: act.Position,
		}
	}
	return out
}

func showPriceRangeMessage(label string) string {
	return fmt.Sprintf("%s must be between %d and %d", label, contracts.MinShowPrice, contracts.MaxShowPrice)
}

// Resolve implements preprocessing and validation for the request body
func (r *CreateShowRequestBody) Resolve(ctx huma.Context) []error {
	var errors []error

	// PSY-1267: cap the array sizes before the per-element loops below (so an
	// oversized payload is rejected up front, not looped over).
	if len(r.Artists) > maxShowArtists {
		errors = append(errors, &huma.ErrorDetail{
			Location: "body.artists",
			Message:  fmt.Sprintf("A show may have at most %d artists", maxShowArtists),
			Value:    len(r.Artists),
		})
	}
	if len(r.Venues) > maxShowVenues {
		errors = append(errors, &huma.ErrorDetail{
			Location: "body.venues",
			Message:  fmt.Sprintf("A show may have at most %d venues", maxShowVenues),
			Value:    len(r.Venues),
		})
	}

	// Validate text field lengths
	if r.Title != nil && len(*r.Title) > 255 {
		errors = append(errors, &huma.ErrorDetail{
			Location: "body.title",
			Message:  "Title must be 255 characters or fewer",
			Value:    len(*r.Title),
		})
	}
	if r.Description != nil && len(*r.Description) > 5000 {
		errors = append(errors, &huma.ErrorDetail{
			Location: "body.description",
			Message:  "Description must be 5000 characters or fewer",
			Value:    len(*r.Description),
		})
	}
	if r.AgeRequirement != nil && len(*r.AgeRequirement) > 50 {
		errors = append(errors, &huma.ErrorDetail{
			Location: "body.age_requirement",
			Message:  "Age requirement must be 50 characters or fewer",
			Value:    len(*r.AgeRequirement),
		})
	}

	// PSY-747: ticket URL is length-capped AND scheme-validated (http/https
	// only) — previously it accepted javascript:/data: on a public show.
	if r.TicketURL != nil {
		if err := shared.URLSchemeError("ticket_url", *r.TicketURL); err != nil {
			errors = append(errors, &huma.ErrorDetail{
				Location: "body.ticket_url",
				Message:  err.Error(),
				Value:    *r.TicketURL,
			})
		}
	}

	// Validate both price ranges against the one shared rail, so the advance
	// and door halves cannot drift to different ceilings.
	for _, p := range showPriceFields(r.Price, r.DoorPrice) {
		if outOfShowPriceRange(p.value) {
			errors = append(errors, &huma.ErrorDetail{
				Location: "body." + p.jsonName,
				Message:  showPriceRangeMessage(p.label),
				Value:    *p.value,
			})
		}
	}

	// Validate venues
	for i := range r.Venues {
		venue := &r.Venues[i]
		if (venue.ID == nil || *venue.ID == 0) && (venue.Name == nil || *venue.Name == "") {
			errors = append(errors, &huma.ErrorDetail{
				Location: fmt.Sprintf("body.venues[%d]", i),
				Message:  "Either 'id' or 'name' must be provided",
				Value:    venue,
			})
		}
		if venue.Name != nil && len(*venue.Name) > 255 {
			errors = append(errors, &huma.ErrorDetail{
				Location: fmt.Sprintf("body.venues[%d].name", i),
				Message:  "Venue name must be 255 characters or fewer",
				Value:    len(*venue.Name),
			})
		}
	}

	// Validate artists. Nothing is defaulted here: a nil is_headliner is the
	// caller stating nothing about that act's slot, and the show service needs
	// that distinct from an explicit false.
	for i := range r.Artists {
		artist := &r.Artists[i]
		if (artist.ID == nil || *artist.ID == 0) && (artist.Name == nil || *artist.Name == "") {
			errors = append(errors, &huma.ErrorDetail{
				Location: fmt.Sprintf("body.artists[%d]", i),
				Message:  "Either 'id' or 'name' must be provided",
				Value:    artist,
			})
		}
		if artist.Name != nil && len(*artist.Name) > 255 {
			errors = append(errors, &huma.ErrorDetail{
				Location: fmt.Sprintf("body.artists[%d].name", i),
				Message:  "Artist name must be 255 characters or fewer",
				Value:    len(*artist.Name),
			})
		}
		// PSY-1118: instagram_handle must be a bare handle, not a URL — a
		// URL-shaped value bypassed the PSY-1113 social-host anchor and rendered
		// as an off-platform SocialLinks href. The service re-validates +
		// normalizes at the storage chokepoint (covering the update path, which
		// has no Resolve); this check gives the common create path a precise
		// field-located 422 instead of the generic show-create error.
		if artist.InstagramHandle != nil && *artist.InstagramHandle != "" {
			if _, err := utils.NormalizeInstagramHandle(*artist.InstagramHandle); err != nil {
				errors = append(errors, &huma.ErrorDetail{
					Location: fmt.Sprintf("body.artists[%d].instagram_handle", i),
					Message:  err.Error(),
					Value:    *artist.InstagramHandle,
				})
			}
		}
	}

	errors = append(errors, showTextActErrors(r.TextActs, len(r.Artists))...)

	if err := validateShowTimeOrder(r.DoorsAt, r.MusicAt); err != nil {
		errors = append(errors, err)
	}

	return errors
}

// validateShowTimeOrder rejects music starting before doors open. This is the
// only relationship between the two that is true by definition rather than by
// policy, so it is the only one enforced here: any tolerance window against
// event_date would be an invented threshold, and rejecting a real submission on
// a guess is worse than the display oddity it would prevent. Returns nil unless
// both times are present.
func validateShowTimeOrder(doorsAt, musicAt *time.Time) *huma.ErrorDetail {
	if doorsAt == nil || musicAt == nil || !musicAt.Before(*doorsAt) {
		return nil
	}
	return &huma.ErrorDetail{
		Location: "body.music_at",
		Message:  "music_at cannot be before doors_at",
		Value:    musicAt.Format(time.RFC3339),
	}
}

// effectiveTime resolves what a partial update leaves in a column: the incoming
// value when the request supplied one, otherwise the stored value it leaves
// untouched.
//
// A CLEARED field resolves to nil, which is the state the column really ends up
// in, so the doors/music order check judges the row as it will be written rather
// than as it was. Clearing doors_at on a show that keeps its music_at is
// therefore allowed: an unknown door time cannot be late for anything.
func effectiveTime(incoming contracts.Nullable[time.Time], stored *time.Time) *time.Time {
	if !incoming.Present() {
		return stored
	}
	return incoming.ValueOrNil()
}

// CreateShowRequest represents the HTTP request for creating a show
type CreateShowRequest struct {
	Body CreateShowRequestBody `json:"body"`
}

// CreateShowResponse represents the HTTP response for creating a show
type CreateShowResponse struct {
	Body contracts.ShowResponse `json:"body"`
}

// GetShowRequest represents the HTTP request for getting a show
type GetShowRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID or slug"`
}

// GetShowResponse represents the HTTP response for getting a show
type GetShowResponse struct {
	Body contracts.ShowResponse `json:"body"`
}

// defaultShowListLimit is the page size the catalog-wide show lists serve when
// a caller sends no limit.
//
// 50 rather than the 20 the per-entity archives default to: those are sized by
// the UI page that renders them, and neither of these has one. Shared by
// GET /shows, GET /shows/upcoming and GET /shows/calendar so a client moving
// between them gets one page size.
const defaultShowListLimit = 50

// maxShowListLimit caps a caller-supplied page size on the catalog-wide lists.
// Each row costs a hydrated bill, so the cap bounds the response an anonymous
// read can ask for.
//
// Applied through clampShowListLimit by GET /shows, GET /shows/upcoming and
// GET /shows/calendar. GetMySubmissionsHandler enforces the same numbers with
// its own literals; it is a per-user list rather than a catalog-wide one, which
// is why it is outside this constant's scope rather than an oversight.
const maxShowListLimit = 200

// GetShowsRequest represents the HTTP request for listing shows
type GetShowsRequest struct {
	City     string    `query:"city" doc:"Filter by city"`
	State    string    `query:"state" doc:"Filter by state"`
	Limit    int       `query:"limit" default:"50" minimum:"1" maximum:"200" doc:"Maximum number of shows to return (max 200)"`
	Offset   int       `query:"offset" default:"0" minimum:"0" doc:"Offset for pagination"`
	FromDate time.Time `query:"from_date" doc:"Filter shows from this date"`
	ToDate   time.Time `query:"to_date" doc:"Filter shows until this date"`
	Tags     string    `query:"tags" doc:"Comma-separated tag slugs. Multi-tag filter (PSY-309): AND by default; set tag_match=any for OR." example:"post-punk,phoenix"`
	TagMatch string    `query:"tag_match" doc:"Tag matching mode: 'all' (default, AND) or 'any' (OR)" example:"all" enum:"all,any"`
	// TicketURL is an exact match after trimming surrounding whitespace on
	// both sides. The ph CLI's dry run uses it to find another show already
	// selling through the same ticket link.
	TicketURL string `query:"ticket_url" maxLength:"2048" doc:"Only shows whose ticket URL is exactly this value (surrounding whitespace ignored)"`
}

// SearchShowsRequest represents the autocomplete search request for shows.
// PSY-520.
type SearchShowsRequest struct {
	Query string `query:"q" maxLength:"200" doc:"Search query. Matches show title or any bill artist name (case-insensitive)." example:"valley bar"`
}

// SearchShowsResponse represents the autocomplete search response for shows.
// Matches the shape of SearchArtistsResponse / SearchFestivalsResponse /
// SearchReleasesResponse so the frontend's entity-search hook handles all
// entity types uniformly. PSY-520.
type SearchShowsResponse struct {
	Body struct {
		Shows []*contracts.ShowSearchResult `json:"shows" doc:"Matching shows ordered by event_date DESC, max 20"`
		Count int                           `json:"count" doc:"Number of results"`
	}
}

// GetShowsResponse represents the HTTP response for listing shows.
//
// An object rather than the bare array this endpoint used to return. The array
// was only honest while the response was the whole table: once a caller gets a
// page, it needs to know how much it did not get. The four fields below are the
// artist and venue show lists' envelope minus the two that do not apply here:
// no entity id, because this list is not scoped to one, and no year, because
// /shows scopes with from_date and to_date instead. This is a BREAKING
// response-shape change, taken deliberately. Nothing in this repo reads it
// (the site's /shows route is served by /shows/upcoming), and a bounded array
// with no total would be strictly harder to page than either sibling.
//
// It breaks generated clients twice over, so both halves are worth stating:
// huma derives an operation's id and summary from the response body KIND, so
// leaving an array behind also renamed this operation from `list-shows` to
// `get-shows`. That converges with the already-paginated siblings rather than
// diverging, but an external generated client sees a renamed method, not only
// a reshaped payload.
type GetShowsResponse struct {
	Body struct {
		Shows  []*contracts.ShowResponse `json:"shows" doc:"Page of approved shows matching the filters"`
		Total  int64                     `json:"total" doc:"Total shows matching the filters, across all pages"`
		Limit  int                       `json:"limit" doc:"Limit used in query"`
		Offset int                       `json:"offset" doc:"Offset used in query"`
	}
}

// GetUpcomingShowsRequest represents the HTTP request for listing upcoming shows
type GetUpcomingShowsRequest struct {
	Timezone string `query:"timezone" default:"UTC" deprecated:"true" doc:"Deprecated and ignored. Whether a show is still upcoming is decided against its OWN venue's timezone, so a caller's zone no longer moves the boundary. Accepted for backward compatibility only."`
	Cursor   string `query:"cursor" doc:"Pagination cursor from previous response. Omit for first page."`
	Limit    int    `query:"limit" default:"50" minimum:"1" maximum:"200" doc:"Number of shows per page (max 200). Defaults to 50."`
	City     string `query:"city" doc:"Filter by city name (exact match). Legacy — prefer 'cities' param."`
	State    string `query:"state" doc:"Filter by state code (exact match, e.g., 'AZ'). Legacy — prefer 'cities' param."`
	Cities   string `query:"cities" doc:"Filter by multiple cities. Pipe-delimited pairs: 'Phoenix,AZ|Mesa,AZ|Tucson,AZ'. Max 10 cities."`
	Tags     string `query:"tags" doc:"Comma-separated tag slugs. Multi-tag filter (PSY-309): AND by default; set tag_match=any for OR." example:"post-punk,phoenix"`
	TagMatch string `query:"tag_match" doc:"Tag matching mode: 'all' (default, AND) or 'any' (OR)" example:"all" enum:"all,any"`
	// ExcludePartyNights is opt-in, so a client that does not know the parameter
	// keeps the whole list.
	ExcludePartyNights bool `query:"exclude_party_nights" doc:"If true, leave out party nights: shows marked is_party_night with no artist on the bill"`
}

// GetShowCitiesRequest represents the HTTP request for listing show cities.
//
// The window and tag halves of GetShowsCalendarRequest, spelled identically down
// to their bounds: the counts are drawn on the set GET /shows/calendar would
// list under the same parameters, so a parameter this facet cannot read is a
// count the list would contradict, and a bound one of them carries alone is a
// request one refuses and the other answers. TestShowCalendarWindowParamsMatch
// and TestShowTagParamsMatch hold them together.
//
// The PLACE half is deliberately absent — the response is the per-place
// breakdown.
type GetShowCitiesRequest struct {
	Timezone string `query:"timezone" default:"UTC" deprecated:"true" doc:"Deprecated and ignored. Counts cover the same venue-local upcoming partition /shows/upcoming lists, so a caller's zone no longer moves the boundary. Accepted for backward compatibility only."`
	Year     int    `query:"year" minimum:"0" maximum:"9999" doc:"Venue-local calendar year of the window. Omit (or 0) with month and day for the whole upcoming list."`
	Month    int    `query:"month" minimum:"0" maximum:"12" doc:"Venue-local calendar month, 1-12. Requires year."`
	Day      int    `query:"day" minimum:"0" maximum:"31" doc:"Venue-local calendar day of month, 1-31. Requires year and month."`
	Days     int    `query:"days" minimum:"0" maximum:"14" doc:"Length in venue-local days of a run beginning on the requested day, 1-14. Requires year, month and day; omit (or 0 or 1) for that day alone."`
	Tags     string `query:"tags" maxLength:"512" doc:"Comma-separated tag slugs. AND by default; set tag_match=any for OR." example:"post-punk,phoenix"`
	TagMatch string `query:"tag_match" doc:"Tag matching mode: 'all' (default, AND) or 'any' (OR)" example:"all" enum:"all,any"`
	// ExcludePartyNights is GetUpcomingShowsRequest's, so a surface that lists
	// with it can count with it.
	ExcludePartyNights bool `query:"exclude_party_nights" doc:"If true, leave out party nights: shows marked is_party_night with no artist on the bill"`
}

// GetShowCitiesResponse represents the HTTP response for listing show cities
type GetShowCitiesResponse struct {
	Body struct {
		Cities []contracts.ShowCityResponse `json:"cities"`
	}
}

// CursorPaginationMeta contains cursor-based pagination metadata
type CursorPaginationMeta struct {
	NextCursor *string `json:"next_cursor" doc:"Cursor for the next page (null if no more results)"`
	HasMore    bool    `json:"has_more" doc:"Whether there are more results"`
	Limit      int     `json:"limit" doc:"Number of items per page"`
}

// GetUpcomingShowsResponse represents the HTTP response for listing upcoming shows
type GetUpcomingShowsResponse struct {
	Body struct {
		Shows      []*contracts.ShowResponse `json:"shows"`
		Timezone   string                    `json:"timezone" doc:"Deprecated. Echoes the request's timezone parameter, which no longer affects which shows are returned. Kept so existing clients keep parsing the response."`
		Total      int64                     `json:"total" doc:"Total upcoming shows matching the current filters (not just this page)"`
		Pagination CursorPaginationMeta      `json:"pagination"`
	}
}

// UpdateShowRequest represents the HTTP request for updating a show
// All body fields are optional for partial updates
type UpdateShowRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID"`
	Body   struct {
		Title     *string    `json:"title,omitempty" doc:"Show title"`
		EventDate *time.Time `json:"event_date,omitempty" doc:"Event date and time"`
		// The four TRI-STATE fields: omitting one leaves the stored value alone
		// (so an edit that records a door price never disturbs the advance
		// price), and sending an explicit null CLEARS it to SQL NULL. Nothing
		// else on this body distinguishes the two. The nullable TEXT fields have
		// no equivalent gesture and are a known remaining gap, argued on
		// contracts.UpdateShowRequest rather than repeated here.
		//
		// Declared by value, not as pointers -- see shared.NullableInput, where a
		// pointer would put back exactly the ambiguity these remove.
		DoorsAt        shared.NullableInput[time.Time] `json:"doors_at,omitempty" required:"false" doc:"When doors open (RFC3339). Null clears it."`
		MusicAt        shared.NullableInput[time.Time] `json:"music_at,omitempty" required:"false" doc:"When the first set starts (RFC3339). Null clears it."`
		City           *string                         `json:"city,omitempty" doc:"City where the show takes place"`
		State          *string                         `json:"state,omitempty" doc:"State where the show takes place" maxLength:"10"`
		Price          shared.NullableInput[float64]   `json:"price,omitempty" required:"false" doc:"Ticket price (advance price when a door price is also set). Null clears it."`
		DoorPrice      shared.NullableInput[float64]   `json:"door_price,omitempty" required:"false" doc:"Price at the door. Null clears it."`
		AgeRequirement *string                         `json:"age_requirement,omitempty" doc:"Age requirement"`
		Description    *string                         `json:"description,omitempty" doc:"Show description" required:"false"`
		TicketURL      *string                         `json:"ticket_url,omitempty" doc:"Ticket purchase URL" required:"false"`
		ImageURL       *string                         `json:"image_url,omitempty" doc:"Show flyer image URL" required:"false"`
		Venues         []Venue                         `json:"venues,omitempty" doc:"List of venues for the show"`
		Artists        []Artist                        `json:"artists,omitempty" doc:"List of artists for the show, replacing the stored ones. Omitted, or empty on its own, it leaves them. An empty list sent together with text_acts takes every artist off the bill, which the show then needs a title for."`
		TextActs       *[]ShowTextActInput             `json:"text_acts,omitempty" required:"false" doc:"Performers without an artist page, replacing the stored ones. Omitted or null leaves them, so an edit that sends only artists keeps the text-only names. An empty list removes them. A name that is also one of the artists is not kept."`
		NightKind      *string                         `json:"night_kind,omitempty" required:"false" maxLength:"255" doc:"The kind of night in the source's words. Omitted or null leaves it; an empty string clears it."`
		IsPartyNight   *bool                           `json:"is_party_night,omitempty" required:"false" doc:"True for a party night: a night known by its name, not by who performs. It counts only while no artist is on the bill. Such a show is in the shows list and on its venue's page only, and alerts no follower. With an artist on the bill, the show is a concert whatever this says. Omitted or null leaves it."`
		// Summary describes the reason for the edit; persisted on the
		// revision row so the History accordion can display it. Mirrors
		// AdminUpdateArtistRequest.Body.Summary (PSY-563). Empty string =
		// no reason supplied (revision still recorded if fields changed).
		Summary *string `json:"summary,omitempty" doc:"Revision summary describing the change" required:"false"`
	}
}

// UpdateShowResponseBody represents the HTTP response body for updating a show
type UpdateShowResponseBody struct {
	contracts.ShowResponse
	OrphanedArtists []contracts.OrphanedArtist `json:"orphaned_artists,omitempty" doc:"Artists this update left without a show and that the caller may delete"`
}

// UpdateShowResponse represents the HTTP response for updating a show
type UpdateShowResponse struct {
	Body UpdateShowResponseBody `json:"body"`
}

// DeleteShowRequest represents the HTTP request for deleting a show
type DeleteShowRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID"`
}

// AIProcessShowRequest represents the HTTP request for AI show processing
type AIProcessShowRequest struct {
	Body contracts.ExtractShowRequest
}

// AIProcessShowResponse represents the HTTP response for AI show processing
type AIProcessShowResponse struct {
	Body contracts.ExtractShowResponse
}

// CreateShowHandler handles POST /shows
func (h *ShowHandler) CreateShowHandler(ctx context.Context, req *CreateShowRequest) (*CreateShowResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Get authenticated user from context
	user := middleware.GetUserFromContext(ctx)
	var submittedByUserID *uint
	var submitterIsAdmin bool
	if user != nil {
		submittedByUserID = &user.ID
		submitterIsAdmin = user.IsAdmin
	}

	// Block non-admin users with unverified emails from submitting shows
	if user != nil && !user.IsAdmin && !user.EmailVerified {
		logger.FromContext(ctx).Warn("show_create_blocked_unverified_email",
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error403Forbidden("Email verification required to submit shows. Please verify your email address in Settings.")
	}

	logger.FromContext(ctx).Debug("show_create_attempt",
		"venue_count", len(req.Body.Venues),
		"artist_count", len(req.Body.Artists),
		"event_date", req.Body.EventDate,
		"city", req.Body.City,
		"state", req.Body.State,
		"submitted_by", submittedByUserID,
		"is_admin", submitterIsAdmin,
	)

	// Validation is now handled by Huma's custom resolvers

	allowFarFutureDate := shared.Deref(req.Body.AllowFarFutureDate)
	if allowFarFutureDate && !submitterIsAdmin {
		return nil, huma.Error403Forbidden("allow_far_future_date is admin-only")
	}

	// Convert Venues to service format
	serviceVenues := make([]contracts.CreateShowVenue, len(req.Body.Venues))
	for i, venue := range req.Body.Venues {
		serviceVenues[i] = contracts.CreateShowVenue{
			ID:      venue.ID,
			Name:    shared.Deref(venue.Name),
			City:    shared.Deref(venue.City),
			State:   shared.Deref(venue.State),
			Address: shared.Deref(venue.Address),
		}
	}

	// Convert Artists to service format
	serviceArtists := make([]contracts.CreateShowArtist, len(req.Body.Artists))
	for i, artist := range req.Body.Artists {
		serviceArtists[i] = contracts.CreateShowArtist{
			ID:              artist.ID,
			Name:            shared.Deref(artist.Name),
			IsHeadliner:     artist.IsHeadliner,
			SetType:         artist.SetType,
			InstagramHandle: artist.InstagramHandle,
		}
	}

	title := shared.Deref(req.Body.Title)
	description := shared.Deref(req.Body.Description)
	ageRequirement := shared.Deref(req.Body.AgeRequirement)
	ticketURL := shared.Deref(req.Body.TicketURL)
	isPrivate := shared.Deref(req.Body.IsPrivate)

	// Convert request to service request with user context
	serviceReq := &contracts.CreateShowRequest{
		Title:              title,
		EventDate:          req.Body.EventDate,
		DoorsAt:            req.Body.DoorsAt,
		MusicAt:            req.Body.MusicAt,
		City:               req.Body.City,
		State:              req.Body.State,
		Price:              req.Body.Price,
		DoorPrice:          req.Body.DoorPrice,
		AgeRequirement:     ageRequirement,
		Description:        description,
		TicketURL:          ticketURL,
		Venues:             serviceVenues,
		Artists:            serviceArtists,
		TextActs:           toServiceTextActs(req.Body.TextActs),
		NightKind:          shared.Deref(req.Body.NightKind),
		IsPartyNight:       req.Body.IsPartyNight,
		SubmittedByUserID:  submittedByUserID,
		SubmitterIsAdmin:   submitterIsAdmin,
		IsPrivate:          isPrivate,
		AllowFarFutureDate: allowFarFutureDate,
	}

	// Create show using service
	show, err := h.showService.CreateShow(serviceReq)
	if nameErr, ok := apperrors.AsShowArtistOrTitleRequired(err); ok {
		return nil, shared.ShowArtistOrTitleHTTPError(nameErr)
	}
	if boundErr, ok := apperrors.AsShowEventDateBeyondBound(err); ok {
		logger.FromContext(ctx).Info("show_create_refused_date_bound",
			"event_date", req.Body.EventDate,
			"request_id", requestID,
		)
		return nil, shared.ShowEventDateBoundHTTPError(boundErr)
	}
	if dupErr, ok := apperrors.AsShowDuplicate(err); ok {
		logger.FromContext(ctx).Info("show_create_refused_duplicate",
			"error", err.Error(),
			"existing_show_id", dupErr.ShowID,
			"request_id", requestID,
		)
		if refusal := h.duplicateRefusalFor(ctx, dupErr); refusal != nil {
			return nil, refusal
		}
	}
	if err != nil {
		showErr := apperrors.ErrShowCreateFailed(err)
		logger.FromContext(ctx).Error("show_create_failed",
			"error", err.Error(),
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		shared.ReportShowCreateFailure(ctx, err)
		// One body for every cause. A more exact one for a caller's mistake would
		// show whether the hidden-duplicate check passed, since that check runs
		// first.
		message := fmt.Sprintf("%s [%s] (request_id: %s)", showErr.Message, showErr.Code, requestID)
		return nil, huma.Error422UnprocessableEntity(message, &huma.ErrorDetail{
			Message:  message,
			Location: "body",
			Value:    map[string]any{"code": showErr.Code},
		})
	}

	// Only a show a person submits through a session is announced on Discord
	// and saved to the submitter's list. A show created with an API token is
	// an import, not a submission: it is neither announced nor saved, so the
	// token account's list and the public save counts hold only shows people
	// chose to save.
	submittedBySession := user != nil && middleware.IsSessionCredentialFromContext(ctx)

	logger.FromContext(ctx).Info("show_created",
		"show_id", show.ID,
		"title", show.Title,
		"status", show.Status,
		"user_id", shared.Deref(submittedByUserID),
		"submitted_by_session", submittedBySession,
		"request_id", requestID,
	)

	if submittedBySession {
		h.announceAndAutoSaveSubmittedShow(ctx, show, user.ID)
	}

	return &CreateShowResponse{Body: *show}, nil
}

// duplicateRefusalFor returns the duplicate refusal for the caller, or nil when
// the caller may not be told of one: the existing show is hidden from them, or
// it was not found, so there is nothing to check. An admin sees every
// show, so an admin is always told.
//
// The rule is the one for every hidden show: it answers like a show that does
// not exist. Here that means the generic create failure, which a create also
// gets for other reasons.
func (h *ShowHandler) duplicateRefusalFor(ctx context.Context, dupErr *apperrors.ShowError) error {
	viewer := middleware.GetShowViewerFromContext(ctx)
	if viewer.IsAdmin ||
		dupErr.ShowID != 0 && shared.ShowSubResourceVisible(h.showVisibility, dupErr.ShowID, viewer) {
		return shared.ShowDuplicateHTTPError(dupErr, dupErr.ShowID)
	}
	return nil
}

// announceAndAutoSaveSubmittedShow posts the new show, and any unverified venue
// the submission created, to Discord, then saves the show to the submitter's
// list. A failed save is logged and does not fail the request: the show exists.
func (h *ShowHandler) announceAndAutoSaveSubmittedShow(ctx context.Context, show *contracts.ShowResponse, submitterID uint) {
	h.discordService.NotifyNewShow(show)

	for _, venue := range show.Venues {
		if shared.Deref(venue.IsNewVenue) && !venue.Verified {
			h.discordService.NotifyNewVenue(venue.ID, venue.Name, venue.City, venue.State, venue.Address)
		}
	}

	if err := h.savedShowService.SaveSubmittedShow(submitterID, show.ID); err != nil {
		logger.FromContext(ctx).Warn("show_auto_save_failed",
			"show_id", show.ID,
			"user_id", submitterID,
			"error", err.Error(),
			"request_id", logger.GetRequestID(ctx),
		)
		return
	}
	logger.FromContext(ctx).Debug("show_auto_saved",
		"show_id", show.ID,
		"user_id", submitterID,
	)
}

// refuseShowAsMissing is the ONE answer GET /shows/{id} gives for a show the
// caller may not see and for a show that is not there.
//
// Both refusals are built here rather than written out at the two return sites,
// so the two BODIES are one response: a caller who can tell them apart can walk
// the id space and learn which unpublished shows exist, and show ids are dense
// and sequential.
//
// The bodies, exactly. The gate runs after the show and its bill are loaded, so
// a gated id costs several more queries than an id that carries no row, and that
// difference is measurable over enough samples. Closing it means deciding the
// rule before the hydration, which this route cannot do on its slug path without
// a second lookup.
func refuseShowAsMissing() error {
	showErr := apperrors.ErrShowNotFound(0)
	return huma.Error404NotFound(fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code))
}

// GetShowHandler handles GET /shows/{show_id} - accepts either numeric ID or slug
func (h *ShowHandler) GetShowHandler(ctx context.Context, req *GetShowRequest) (*GetShowResponse, error) {
	requestID := logger.GetRequestID(ctx)

	var show *contracts.ShowResponse
	var err error

	// Try to parse as numeric ID first
	showID, parseErr := strconv.ParseUint(req.ShowID, 10, 32)
	if parseErr == nil {
		logger.FromContext(ctx).Debug("show_get_attempt_by_id",
			"show_id", showID,
		)
		show, err = h.showService.GetShow(uint(showID))
	} else {
		// Fall back to slug lookup
		logger.FromContext(ctx).Debug("show_get_attempt_by_slug",
			"slug", req.ShowID,
		)
		show, err = h.showService.GetShowBySlug(req.ShowID)
	}

	if err != nil {
		logger.FromContext(ctx).Warn("show_not_found",
			"show_id_or_slug", req.ShowID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, refuseShowAsMissing()
	}

	// Access control, from the one place the rule lives
	// (services/shared/show_visibility.go), reached through the same
	// handlers/shared door every other gated show route in this file uses.
	if !shared.ShowRowVisible(
		catalogm.ShowStatus(show.Status), show.SubmittedBy, middleware.GetShowViewerFromContext(ctx)) {
		logger.FromContext(ctx).Warn("show_access_denied",
			"show_id", show.ID,
			"status", show.Status,
			"request_id", requestID,
		)
		return nil, refuseShowAsMissing()
	}

	logger.FromContext(ctx).Debug("show_get_success",
		"show_id", show.ID,
		"slug", show.Slug,
	)

	return &GetShowResponse{Body: *show}, nil
}

// SearchShowsHandler handles GET /shows/search?q=query.
// Returns up to 20 approved shows whose title or any bill artist name matches
// the query (case-insensitive), ordered by event_date DESC. The results are the
// same for every caller.
//
// Empty / whitespace-only queries short-circuit to []. The service has the
// same guard for safety; this avoids the round-trip and follows the
// "validate at the boundary" rule from the global CLAUDE.md. PSY-520.
func (h *ShowHandler) SearchShowsHandler(ctx context.Context, req *SearchShowsRequest) (*SearchShowsResponse, error) {
	resp := &SearchShowsResponse{}
	resp.Body.Shows = []*contracts.ShowSearchResult{}

	// Empty / whitespace-only query returns [] without hitting the DB.
	if strings.TrimSpace(req.Query) == "" {
		return resp, nil
	}

	shows, err := h.showService.SearchShows(req.Query)
	if err != nil {
		return nil, err
	}

	resp.Body.Shows = shows
	resp.Body.Count = len(shows)
	return resp, nil
}

// GetShowsHandler handles GET /shows - returns a page of approved shows.
//
// The limit is not optional in effect: an omitted one takes
// defaultShowListLimit rather than meaning "all". That is the whole point of
// PSY-1748: before it,
// a bare GET /shows serialized the entire approved catalog, 10 MB and counting,
// to any anonymous caller.
func (h *ShowHandler) GetShowsHandler(ctx context.Context, req *GetShowsRequest) (*GetShowsResponse, error) {
	requestID := logger.GetRequestID(ctx)

	limit := clampShowListLimit(req.Limit)

	// Build filters
	filters := make(map[string]interface{})
	if req.City != "" {
		filters["city"] = req.City
	}
	if req.State != "" {
		filters["state"] = req.State
	}
	if !req.FromDate.IsZero() {
		filters["from_date"] = req.FromDate
	}
	if !req.ToDate.IsZero() {
		filters["to_date"] = req.ToDate
	}
	if tf := parseTagFilter(req.Tags, req.TagMatch); tf.HasTags() {
		filters["tag_filter"] = tf
	}
	if ticketURL := strings.TrimSpace(req.TicketURL); ticketURL != "" {
		filters["ticket_url"] = ticketURL
	}

	logger.FromContext(ctx).Debug("shows_list_attempt",
		"filter_count", len(filters),
		"limit", limit,
		"offset", req.Offset,
	)

	// Get shows using service
	shows, total, err := h.showService.GetShows(filters, contracts.ShowsQuery{
		Limit:  limit,
		Offset: req.Offset,
	})
	if err != nil {
		logger.FromContext(ctx).Error("shows_list_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to get shows [SERVICE_UNAVAILABLE] (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Debug("shows_list_success",
		"count", len(shows),
		"total", total,
	)

	resp := &GetShowsResponse{}
	resp.Body.Shows = shows
	resp.Body.Total = total
	resp.Body.Limit = limit
	resp.Body.Offset = req.Offset

	return resp, nil
}

// GetShowCitiesHandler handles GET /shows/cities
//
// The `timezone` query parameter is INERT (PSY-1678): the service counts the
// same venue-local upcoming partition /shows/upcoming lists, so no zone the
// caller sends can move the boundary. It is still accepted so clients built
// against the old contract keep working, and passed straight through to the
// service's own deprecated parameter, matching GetArtistShowsHandler.
// Removing it outright is a later cleanup.
func (h *ShowHandler) GetShowCitiesHandler(ctx context.Context, req *GetShowCitiesRequest) (*GetShowCitiesResponse, error) {
	requestID := logger.GetRequestID(ctx)

	logger.FromContext(ctx).Debug("show_cities_attempt")

	window, err := parseShowCalendarWindow(req.Year, req.Month, req.Day, req.Days)
	if err != nil {
		return nil, err
	}
	filters := excludePartyNightsFilter(parseUpcomingShowsFilter("", "", "", req.Tags, req.TagMatch), req.ExcludePartyNights)

	cities, err := h.showService.GetShowCities(req.Timezone, filters, window)
	if err != nil {
		logger.FromContext(ctx).Error("show_cities_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to get show cities [SERVICE_UNAVAILABLE] (request_id: %s)", requestID),
		)
	}
	if cities == nil {
		cities = []contracts.ShowCityResponse{}
	}

	logger.FromContext(ctx).Debug("show_cities_success",
		"count", len(cities),
	)

	return &GetShowCitiesResponse{
		Body: struct {
			Cities []contracts.ShowCityResponse `json:"cities"`
		}{
			Cities: cities,
		},
	}, nil
}

// excludePartyNightsFilter adds the exclude_party_nights parameter to a parsed
// filter set, which is nil when the request narrows by nothing else.
func excludePartyNightsFilter(filters *contracts.UpcomingShowsFilter, exclude bool) *contracts.UpcomingShowsFilter {
	if !exclude {
		return filters
	}
	if filters == nil {
		filters = &contracts.UpcomingShowsFilter{}
	}
	filters.ExcludePartyNights = true
	return filters
}

// GetUpcomingShowsHandler handles GET /shows/upcoming
//
// The `timezone` query parameter is INERT (PSY-1678). Whether a show is still
// upcoming is decided per show against its own venue's zone, so this endpoint
// returns the SAME page to every caller — which is the property that lets
// /shows be server-rendered once and hydrate without a discarding refetch.
//
// It is still accepted, and still echoed in the response body, so clients built
// against the old contract keep working; Huma's `default:"UTC"` means an omitted
// parameter behaves identically to a sent one. Removing the parameter outright
// is a later cleanup, not this change.
func (h *ShowHandler) GetUpcomingShowsHandler(ctx context.Context, req *GetUpcomingShowsRequest) (*GetUpcomingShowsResponse, error) {
	requestID := logger.GetRequestID(ctx)

	includeNonApproved := upcomingListIncludesNonApproved(ctx)
	limit := clampShowListLimit(req.Limit)
	filters := excludePartyNightsFilter(
		parseUpcomingShowsFilter(req.Cities, req.City, req.State, req.Tags, req.TagMatch), req.ExcludePartyNights)

	logger.FromContext(ctx).Debug("shows_upcoming_attempt",
		"limit", limit,
		"has_cursor", req.Cursor != "",
		"include_non_approved", includeNonApproved,
		"city", req.City,
		"state", req.State,
		"cities", req.Cities,
	)

	// Get upcoming shows using service (admins see all, others see only approved)
	shows, nextCursor, total, err := h.showService.GetUpcomingShows(req.Timezone, req.Cursor, limit, includeNonApproved, filters)
	if err != nil {
		logger.FromContext(ctx).Error("shows_upcoming_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to get upcoming shows [SERVICE_UNAVAILABLE] (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Debug("shows_upcoming_success",
		"count", len(shows),
		"total", total,
		"has_more", nextCursor != nil,
	)

	return &GetUpcomingShowsResponse{
		Body: struct {
			Shows      []*contracts.ShowResponse `json:"shows"`
			Timezone   string                    `json:"timezone" doc:"Deprecated. Echoes the request's timezone parameter, which no longer affects which shows are returned. Kept so existing clients keep parsing the response."`
			Total      int64                     `json:"total" doc:"Total upcoming shows matching the current filters (not just this page)"`
			Pagination CursorPaginationMeta      `json:"pagination"`
		}{
			Shows:    shows,
			Timezone: req.Timezone,
			Total:    total,
			Pagination: CursorPaginationMeta{
				NextCursor: nextCursor,
				HasMore:    nextCursor != nil,
				Limit:      limit,
			},
		},
	}, nil
}

// showForEdit loads the show a route is about to change. One the caller may not
// see is returned as missing; whether they may edit it is for the route to decide.
func (h *ShowHandler) showForEdit(ctx context.Context, showID uint) (*contracts.ShowResponse, error) {
	show, err := h.showService.GetShow(showID)
	if err != nil {
		return nil, err
	}
	viewer := middleware.GetShowViewerFromContext(ctx)
	if !shared.ShowRowVisible(catalogm.ShowStatus(show.Status), show.SubmittedBy, viewer) {
		// The caller's answer is that of a missing show, so only the log tells them apart.
		logger.FromContext(ctx).Warn("show_edit_not_visible",
			"show_id", showID,
			"status", show.Status,
			"user_id", viewer.UserID,
			"request_id", logger.GetRequestID(ctx),
		)
		return nil, apperrors.ErrShowNotFound(showID)
	}
	return show, nil
}

// UpdateShowHandler handles PUT /shows/{show_id}
func (h *ShowHandler) UpdateShowHandler(ctx context.Context, req *UpdateShowRequest) (*UpdateShowResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Get authenticated user from context
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}
	isAdmin := user.IsAdmin

	// PSY-1267: the same artist/venue count caps as create. The update body has no
	// Resolve (it validates at the service chokepoint), and an update can create new
	// artists too — so it amplifies outbound enrichment the same way. Reject an
	// oversized payload up front.
	if len(req.Body.Artists) > maxShowArtists {
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("A show may have at most %d artists", maxShowArtists))
	}
	if len(req.Body.Venues) > maxShowVenues {
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("A show may have at most %d venues", maxShowVenues))
	}
	if req.Body.TextActs != nil {
		if errs := showTextActErrors(*req.Body.TextActs, len(req.Body.Artists)); len(errs) > 0 {
			return nil, huma.Error422UnprocessableEntity("validation failed", errs...)
		}
	}

	// Early debug log to confirm handler is called
	logger.FromContext(ctx).Debug("show_update_handler_start",
		"show_id_path", req.ShowID,
		"has_venues", len(req.Body.Venues) > 0,
		"venue_count", len(req.Body.Venues),
		"has_artists", len(req.Body.Artists) > 0,
		"artist_count", len(req.Body.Artists),
		"is_admin", isAdmin,
		"request_id", requestID,
	)

	// Parse show ID
	showID, err := strconv.ParseUint(req.ShowID, 10, 32)
	if err != nil {
		showErr := apperrors.ErrShowInvalidID(req.ShowID)
		logger.FromContext(ctx).Warn("show_update_invalid_id",
			"show_id_str", req.ShowID,
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error400BadRequest(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	// Fetch show to check ownership
	existingShow, err := h.showForEdit(ctx, uint(showID))
	if err != nil {
		showErr := apperrors.ErrShowNotFound(uint(showID))
		logger.FromContext(ctx).Warn("show_update_not_found",
			"show_id", showID,
			"error", err.Error(),
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error404NotFound(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	// Check authorization: user must be admin OR the show submitter
	isOwner := existingShow.SubmittedBy != nil && *existingShow.SubmittedBy == user.ID
	if !isAdmin && !isOwner {
		showErr := apperrors.ErrShowUpdateUnauthorized(uint(showID))
		logger.FromContext(ctx).Warn("show_update_unauthorized",
			"show_id", showID,
			"user_id", user.ID,
			"submitted_by", existingShow.SubmittedBy,
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error403Forbidden(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	// Validate text field lengths
	if req.Body.Title != nil && len(*req.Body.Title) > 255 {
		return nil, huma.Error422UnprocessableEntity("Title must be 255 characters or fewer")
	}
	if req.Body.Description != nil && len(*req.Body.Description) > 5000 {
		return nil, huma.Error422UnprocessableEntity("Description must be 5000 characters or fewer")
	}
	if req.Body.AgeRequirement != nil && len(*req.Body.AgeRequirement) > 50 {
		return nil, huma.Error422UnprocessableEntity("Age requirement must be 50 characters or fewer")
	}
	// ValueOrNil, so the update path runs the same showPriceFields rail the
	// create path does. A CLEAR reads as nil here and is deliberately not
	// range-checked: there is no number to be out of range, and refusing it
	// would make an out-of-range legacy price uncorrectable by the one gesture
	// that removes it.
	for _, p := range showPriceFields(req.Body.Price.ValueOrNil(), req.Body.DoorPrice.ValueOrNil()) {
		if outOfShowPriceRange(p.value) {
			return nil, huma.Error422UnprocessableEntity(showPriceRangeMessage(p.label))
		}
	}
	// PSY-747: ticket URL is length-capped AND scheme-validated (http/https
	// only) — previously it accepted javascript:/data: on a public show.
	if err := shared.ValidateURLField(ctx, "ticket_url", req.Body.TicketURL); err != nil {
		return nil, err
	}
	if req.Body.ImageURL != nil && len(*req.Body.ImageURL) > 2048 {
		return nil, huma.Error422UnprocessableEntity("Image URL must be 2048 characters or fewer")
	}
	// PSY-525 scheme check + PSY-1675 SSRF host guard (resolves DNS; see urlguard).
	if err := shared.ValidateImageURL(ctx, req.Body.ImageURL); err != nil {
		return nil, err
	}
	// PSY-563: Summary length cap mirrors the artist analog (no schema cap;
	// keep parity with field UX). Empty summaries are allowed — the History
	// row simply renders without a reason line.
	if req.Body.Summary != nil && len(*req.Body.Summary) > 5000 {
		return nil, huma.Error422UnprocessableEntity("Summary must be 5000 characters or fewer")
	}
	// Only run the order check when this request actually touches a show time,
	// but judge it against the values the row will END UP with, so supplying
	// only music_at is still rejected when it lands before a stored doors_at.
	//
	// The guard is load-bearing, not an optimization: without it a row that is
	// already out of order (a rollback, an import, or two concurrent PUTs each
	// validating against its own pre-write snapshot) would fail EVERY later
	// edit, including title-only ones, naming a field the caller never sent.
	// No UI writes these times yet, so there would be no in-product way out.
	if req.Body.DoorsAt.Present() || req.Body.MusicAt.Present() {
		if err := validateShowTimeOrder(
			effectiveTime(req.Body.DoorsAt.Nullable, existingShow.DoorsAt),
			effectiveTime(req.Body.MusicAt.Nullable, existingShow.MusicAt),
		); err != nil {
			return nil, huma.Error422UnprocessableEntity("validation failed", err)
		}
	}

	// Build typed update request for basic show fields. The service writes only
	// the fields the request mentioned, converts EventDate to UTC, and
	// normalizes an empty ImageURL to SQL NULL. The four tri-state fields cross
	// as their embedded contract value, which is the INTENT (unchanged / clear /
	// set) with the wire spelling already stripped off.
	serviceUpdates := &contracts.UpdateShowRequest{
		Title:          req.Body.Title,
		EventDate:      req.Body.EventDate,
		DoorsAt:        req.Body.DoorsAt.Nullable,
		MusicAt:        req.Body.MusicAt.Nullable,
		City:           req.Body.City,
		State:          req.Body.State,
		Price:          req.Body.Price.Nullable,
		DoorPrice:      req.Body.DoorPrice.Nullable,
		AgeRequirement: req.Body.AgeRequirement,
		Description:    req.Body.Description,
		TicketURL:      req.Body.TicketURL,
		ImageURL:       req.Body.ImageURL,
		NightKind:      req.Body.NightKind,
		IsPartyNight:   req.Body.IsPartyNight,
	}
	if req.Body.TextActs != nil {
		textActs := toServiceTextActs(*req.Body.TextActs)
		serviceUpdates.TextActs = &textActs
	}

	// Convert venues to service format (nil if not provided)
	var serviceVenues []contracts.CreateShowVenue
	if len(req.Body.Venues) > 0 {
		serviceVenues = make([]contracts.CreateShowVenue, len(req.Body.Venues))
		for i, venue := range req.Body.Venues {
			serviceVenues[i] = contracts.CreateShowVenue{
				ID:      venue.ID,
				Name:    shared.Deref(venue.Name),
				City:    shared.Deref(venue.City),
				State:   shared.Deref(venue.State),
				Address: shared.Deref(venue.Address),
			}
		}
	}

	// Convert artists to service format (nil leaves the stored ones). An empty
	// list alone also leaves them: clients that predate text_acts send one
	// without meaning to clear the bill. Beside text_acts it is deliberate.
	var serviceArtists []contracts.CreateShowArtist
	if len(req.Body.Artists) > 0 || req.Body.Artists != nil && req.Body.TextActs != nil {
		serviceArtists = make([]contracts.CreateShowArtist, len(req.Body.Artists))
		for i, artist := range req.Body.Artists {
			serviceArtists[i] = contracts.CreateShowArtist{
				ID:              artist.ID,
				Name:            shared.Deref(artist.Name),
				IsHeadliner:     artist.IsHeadliner,
				SetType:         artist.SetType,
				InstagramHandle: artist.InstagramHandle,
			}
		}
	}

	// The artists and the text-only names share one cap, and a request can send
	// either without the other, so the bill is counted as it will be stored.
	if serviceArtists != nil || req.Body.TextActs != nil {
		billed := len(existingShow.Artists)
		if serviceArtists != nil {
			billed = len(serviceArtists)
		}
		if req.Body.TextActs != nil {
			billed += len(*req.Body.TextActs)
		} else {
			billed += len(existingShow.TextActs)
		}
		if billed > maxShowArtists {
			return nil, huma.Error422UnprocessableEntity("validation failed", billTooLongError(billed))
		}
	}

	logger.FromContext(ctx).Debug("show_update_attempt",
		"show_id", showID,
		"has_venues", serviceVenues != nil,
		"has_artists", serviceArtists != nil,
	)

	// Update show using service with relations support (pass admin status for venue verification)
	show, orphanedArtists, err := h.showService.UpdateShowWithRelations(uint(showID), serviceUpdates, serviceVenues, serviceArtists,
		contracts.EntityDeleteActor{UserID: user.ID, IsAdmin: isAdmin})
	if nameErr, ok := apperrors.AsShowArtistOrTitleRequired(err); ok {
		return nil, shared.ShowArtistOrTitleHTTPError(nameErr)
	}
	if dupErr, ok := apperrors.AsShowDuplicate(err); ok {
		logger.FromContext(ctx).Info("show_update_refused_duplicate",
			"show_id", showID,
			"existing_show_id", dupErr.ShowID,
			"request_id", requestID,
		)
		if refusal := h.duplicateRefusalFor(ctx, dupErr); refusal != nil {
			return nil, refusal
		}
	}
	if err != nil {
		showErr := apperrors.ErrShowUpdateFailed(uint(showID), err)
		logger.FromContext(ctx).Error("show_update_failed",
			"show_id", showID,
			"error", err.Error(),
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("%s [%s] (request_id: %s)", showErr.Message, showErr.Code, requestID),
		)
	}

	logger.FromContext(ctx).Info("show_updated",
		"show_id", showID,
		"title", show.Title,
		"venue_count", len(show.Venues),
		"artist_count", len(show.Artists),
		"orphaned_artists", len(orphanedArtists),
		"request_id", requestID,
	)

	// PSY-563: record a revision row for History rendering. Fire-and-forget;
	// failure is logged but never blocks the user-facing save (mirrors the
	// artist analog at artist.go:872-888). `existingShow` was already loaded
	// for the ownership check, so no extra round-trip.
	if h.revisionService != nil && existingShow != nil {
		oldShow := existingShow
		newShow := show
		summary := shared.Deref(req.Body.Summary)
		servicesshared.GoSafe(ctx, "record_revision", func() {
			changes := revisiondiff.Compare(oldShow, newShow, revisiondiff.ShowFields)
			if len(changes) > 0 {
				if err := h.revisionService.RecordRevision("show", uint(showID), user.ID, changes, summary); err != nil {
					logger.Default().Error("record_show_revision_failed",
						"show_id", showID,
						"error", err.Error(),
					)
				}
			}
		})
	}

	return &UpdateShowResponse{Body: UpdateShowResponseBody{
		ShowResponse:    *show,
		OrphanedArtists: orphanedArtists,
	}}, nil
}

// DeleteShowHandler handles DELETE /shows/{show_id}
func (h *ShowHandler) DeleteShowHandler(ctx context.Context, req *DeleteShowRequest) (*huma.Response, error) {
	requestID := logger.GetRequestID(ctx)

	// Get authenticated user from context
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Parse show ID
	showID, err := strconv.ParseUint(req.ShowID, 10, 32)
	if err != nil {
		showErr := apperrors.ErrShowInvalidID(req.ShowID)
		logger.FromContext(ctx).Warn("show_delete_invalid_id",
			"show_id_str", req.ShowID,
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error400BadRequest(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	logger.FromContext(ctx).Debug("show_delete_attempt",
		"show_id", showID,
		"user_id", user.ID,
		"is_admin", user.IsAdmin,
	)

	// Fetch show to check ownership
	show, err := h.showForEdit(ctx, uint(showID))
	if err != nil {
		showErr := apperrors.ErrShowNotFound(uint(showID))
		logger.FromContext(ctx).Warn("show_delete_not_found",
			"show_id", showID,
			"error", err.Error(),
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error404NotFound(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	// Check authorization: user must be admin OR the show submitter
	isOwner := show.SubmittedBy != nil && *show.SubmittedBy == user.ID
	if !user.IsAdmin && !isOwner {
		showErr := apperrors.ErrShowDeleteUnauthorized(uint(showID))
		logger.FromContext(ctx).Warn("show_delete_unauthorized",
			"show_id", showID,
			"user_id", user.ID,
			"submitted_by", show.SubmittedBy,
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error403Forbidden(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	// Delete show using service
	err = h.showService.DeleteShow(uint(showID))
	if err != nil {
		// The show was here for the authorization read above and is gone now, so
		// another delete won this race. Report it as 404, matching the read a few
		// lines up, rather than as the 422 "delete failed" that every other error
		// gets: nothing went wrong, the caller's goal is simply already achieved.
		// PSY-1868 made this reachable by giving DeleteShow an existence check.
		var notFound *apperrors.ShowError
		if errors.As(err, &notFound) && notFound.Code == apperrors.CodeShowNotFound {
			logger.FromContext(ctx).Info("show_delete_lost_race",
				"show_id", showID,
				"request_id", requestID,
			)
			return nil, huma.Error404NotFound(notFound.Message)
		}

		showErr := apperrors.ErrShowDeleteFailed(uint(showID), err)
		logger.FromContext(ctx).Error("show_delete_failed",
			"show_id", showID,
			"error", err.Error(),
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("%s [%s] (request_id: %s)", showErr.Message, showErr.Code, requestID),
		)
	}

	logger.FromContext(ctx).Info("show_deleted",
		"show_id", showID,
		"deleted_by_user_id", user.ID,
		"request_id", requestID,
	)

	// Return 204 No Content
	return &huma.Response{}, nil
}

// UnpublishShowRequest represents the HTTP request for unpublishing a show
type UnpublishShowRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID to unpublish"`
}

// UnpublishShowResponse represents the HTTP response for unpublishing a show
type UnpublishShowResponse struct {
	Body contracts.ShowResponse
}

// UnpublishShowHandler handles POST /shows/{show_id}/unpublish
// Changes an approved show's status to private.
// Only the submitter or an admin can unpublish a show.
func (h *ShowHandler) UnpublishShowHandler(ctx context.Context, req *UnpublishShowRequest) (*UnpublishShowResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Require authentication
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Parse show ID
	showID, err := strconv.ParseUint(req.ShowID, 10, 32)
	if err != nil {
		showErr := apperrors.ErrShowInvalidID(req.ShowID)
		logger.FromContext(ctx).Warn("show_unpublish_invalid_id",
			"show_id_str", req.ShowID,
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error400BadRequest(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	logger.FromContext(ctx).Debug("show_unpublish_attempt",
		"show_id", showID,
		"user_id", user.ID,
		"is_admin", user.IsAdmin,
	)

	// Unpublish show using service (service handles authorization check)
	show, err := h.showStateService.UnpublishShow(uint(showID), user.ID, user.IsAdmin)
	if err != nil {
		logger.FromContext(ctx).Warn("show_unpublish_failed",
			"show_id", showID,
			"user_id", user.ID,
			"error", err.Error(),
			"request_id", requestID,
		)
		var showErr *apperrors.ShowError
		if errors.As(err, &showErr) {
			switch showErr.Code {
			case apperrors.CodeShowNotFound:
				return nil, huma.Error404NotFound(
					fmt.Sprintf("Show not found (request_id: %s)", requestID),
				)
			case apperrors.CodeShowUnpublishUnauthorized:
				return nil, huma.Error403Forbidden(
					fmt.Sprintf("Not authorized to unpublish this show (request_id: %s)", requestID),
				)
			}
		}
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("Failed to unpublish show (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("show_unpublished",
		"show_id", showID,
		"user_id", user.ID,
		"request_id", requestID,
	)

	// Audit log (fire and forget). The service refuses any other starting status.
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "unpublish_show", "show", uint(showID), map[string]interface{}{
				"old_status": catalogm.ShowStatusApproved,
				"new_status": show.Status,
			})
		})
	}

	return &UnpublishShowResponse{Body: *show}, nil
}

// MakePrivateShowRequest represents the HTTP request for making a show private
type MakePrivateShowRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID to make private"`
}

// MakePrivateShowResponse represents the HTTP response for making a show private
type MakePrivateShowResponse struct {
	Body contracts.ShowResponse
}

// MakePrivateShowHandler handles POST /shows/{show_id}/make-private
// Changes a pending show's status to private.
// Only the submitter or an admin can make a show private.
func (h *ShowHandler) MakePrivateShowHandler(ctx context.Context, req *MakePrivateShowRequest) (*MakePrivateShowResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Require authentication
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Parse show ID
	showID, err := strconv.ParseUint(req.ShowID, 10, 32)
	if err != nil {
		showErr := apperrors.ErrShowInvalidID(req.ShowID)
		logger.FromContext(ctx).Warn("show_make_private_invalid_id",
			"show_id_str", req.ShowID,
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error400BadRequest(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	logger.FromContext(ctx).Debug("show_make_private_attempt",
		"show_id", showID,
		"user_id", user.ID,
		"is_admin", user.IsAdmin,
	)

	// Make show private using service (service handles authorization check)
	show, err := h.showStateService.MakePrivateShow(uint(showID), user.ID, user.IsAdmin)
	if err != nil {
		logger.FromContext(ctx).Warn("show_make_private_failed",
			"show_id", showID,
			"user_id", user.ID,
			"error", err.Error(),
			"request_id", requestID,
		)
		var showErr *apperrors.ShowError
		if errors.As(err, &showErr) {
			switch showErr.Code {
			case apperrors.CodeShowNotFound:
				return nil, huma.Error404NotFound(
					fmt.Sprintf("Show not found (request_id: %s)", requestID),
				)
			case apperrors.CodeShowMakePrivateUnauthorized:
				return nil, huma.Error403Forbidden(
					fmt.Sprintf("Not authorized to make this show private (request_id: %s)", requestID),
				)
			}
		}
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("Failed to make show private (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("show_made_private",
		"show_id", showID,
		"user_id", user.ID,
		"request_id", requestID,
	)

	// Audit log (fire and forget). The service refuses any other starting status.
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "make_show_private", "show", uint(showID), map[string]interface{}{
				"old_status": catalogm.ShowStatusPending,
				"new_status": show.Status,
			})
		})
	}

	return &MakePrivateShowResponse{Body: *show}, nil
}

// PublishShowRequest represents the HTTP request for publishing a show
type PublishShowRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID to publish"`
}

// PublishShowResponse represents the HTTP response for publishing a show
type PublishShowResponse struct {
	Body contracts.ShowResponse
}

// PublishShowHandler handles POST /shows/{show_id}/publish
// Changes a private show's status to approved.
// Shows are always approved regardless of venue verification status.
// Unverified venues will display city-only until verified by an admin.
// Only the submitter or an admin can publish a show.
func (h *ShowHandler) PublishShowHandler(ctx context.Context, req *PublishShowRequest) (*PublishShowResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Require authentication
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Parse show ID
	showID, err := strconv.ParseUint(req.ShowID, 10, 32)
	if err != nil {
		showErr := apperrors.ErrShowInvalidID(req.ShowID)
		logger.FromContext(ctx).Warn("show_publish_invalid_id",
			"show_id_str", req.ShowID,
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error400BadRequest(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	logger.FromContext(ctx).Debug("show_publish_attempt",
		"show_id", showID,
		"user_id", user.ID,
		"is_admin", user.IsAdmin,
	)

	// Publish show using service (service handles authorization check)
	show, err := h.showStateService.PublishShow(uint(showID), user.ID, user.IsAdmin)
	if err != nil {
		logger.FromContext(ctx).Warn("show_publish_failed",
			"show_id", showID,
			"user_id", user.ID,
			"error", err.Error(),
			"request_id", requestID,
		)
		var showErr *apperrors.ShowError
		if errors.As(err, &showErr) {
			switch showErr.Code {
			case apperrors.CodeShowNotFound:
				return nil, huma.Error404NotFound(
					fmt.Sprintf("Show not found (request_id: %s)", requestID),
				)
			case apperrors.CodeShowPublishUnauthorized:
				return nil, huma.Error403Forbidden(
					fmt.Sprintf("Not authorized to publish this show (request_id: %s)", requestID),
				)
			case apperrors.CodeShowDuplicate:
				if refusal := h.duplicateRefusalFor(ctx, showErr); refusal != nil {
					return nil, refusal
				}
			}
		}
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("Failed to publish show (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("show_published",
		"show_id", showID,
		"new_status", show.Status,
		"user_id", user.ID,
		"request_id", requestID,
	)

	// Audit log (fire and forget). The service refuses any other starting status.
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "publish_show", "show", uint(showID), map[string]interface{}{
				"old_status": catalogm.ShowStatusPrivate,
				"new_status": show.Status,
			})
		})
	}

	return &PublishShowResponse{Body: *show}, nil
}

// AIProcessShowHandler handles POST /shows/ai-process
// Accepts text, image (base64), or both, extracts show info via Claude AI,
// and matches extracted artists/venues against the database.
func (h *ShowHandler) AIProcessShowHandler(ctx context.Context, req *AIProcessShowRequest) (*AIProcessShowResponse, error) {
	requestID := logger.GetRequestID(ctx)

	logger.FromContext(ctx).Debug("ai_process_show_attempt",
		"type", req.Body.Type,
		"has_text", req.Body.Text != "",
		"has_image", req.Body.ImageData != "",
		"request_id", requestID,
	)

	result, err := h.extractionService.ExtractShow(&req.Body)
	if err != nil {
		logger.FromContext(ctx).Error("ai_process_show_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return &AIProcessShowResponse{
			Body: contracts.ExtractShowResponse{
				Success: false,
				Error:   "An unexpected error occurred. Please try again.",
			},
		}, nil
	}

	if result.Success {
		artistCount := 0
		if result.Data != nil {
			artistCount = len(result.Data.Artists)
		}
		logger.FromContext(ctx).Info("ai_process_show_success",
			"artist_count", artistCount,
			"has_venue", result.Data != nil && result.Data.Venue != nil,
			"request_id", requestID,
		)
	} else {
		logger.FromContext(ctx).Warn("ai_process_show_error",
			"error", result.Error,
			"request_id", requestID,
		)
	}

	return &AIProcessShowResponse{Body: *result}, nil
}

// ExportShowRequest represents the HTTP request for exporting a show
type ExportShowRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID to export"`
}

// ExportShowHandler handles GET /shows/{show_id}/export
// This endpoint is only available in development environment
func (h *ShowHandler) ExportShowHandler(ctx context.Context, req *ExportShowRequest) (*huma.StreamResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Check environment - only allow in development
	if os.Getenv("ENVIRONMENT") != "development" {
		logger.FromContext(ctx).Warn("show_export_blocked_non_dev",
			"environment", os.Getenv("ENVIRONMENT"),
			"request_id", requestID,
		)
		return nil, huma.Error404NotFound("Not found")
	}

	// Parse show ID
	showID, err := strconv.ParseUint(req.ShowID, 10, 32)
	if err != nil {
		showErr := apperrors.ErrShowInvalidID(req.ShowID)
		logger.FromContext(ctx).Warn("show_export_invalid_id",
			"show_id_str", req.ShowID,
			"error_code", showErr.Code,
			"request_id", requestID,
		)
		return nil, huma.Error400BadRequest(
			fmt.Sprintf("%s [%s]", showErr.Message, showErr.Code),
		)
	}

	logger.FromContext(ctx).Debug("show_export_attempt",
		"show_id", showID,
	)

	// The export streams a show's whole contents, so it answers the detail
	// route's visibility question first: a show whose status is not approved is
	// not exported, and a caller asking for one gets the SAME 404 an unknown
	// show id gets.
	//
	// PUBLIC tier for every caller, admins included. This route carries no auth
	// middleware and is not registered on an optional-auth group
	// (routes/shows.go), so there is no viewer to resolve and no admin or
	// submitter arm to take (PSY-1939).
	//
	// One indexed COUNT, not a load. Reading the status off a full GetShow would
	// run the venue and artist preloads, the bill-label attach and the submitter
	// attribution, then discard all of it and let ExportShowToMarkdown run the
	// same preloads again.
	if !shared.ShowSubResourceVisible(h.showVisibility, uint(showID), contracts.ShowViewer{}) {
		logger.FromContext(ctx).Warn("show_export_not_visible",
			"show_id", showID,
			"request_id", requestID,
		)
		return nil, huma.Error404NotFound("Show not found")
	}

	// Export show to markdown
	content, filename, err := h.showImportService.ExportShowToMarkdown(uint(showID))
	if err != nil {
		logger.FromContext(ctx).Error("show_export_failed",
			"show_id", showID,
			"error", err.Error(),
			"request_id", requestID,
		)
		var showErr *apperrors.ShowError
		if errors.As(err, &showErr) && showErr.Code == apperrors.CodeShowNotFound {
			return nil, huma.Error404NotFound("Show not found")
		}
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to export show (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("show_exported",
		"show_id", showID,
		"filename", filename,
		"request_id", requestID,
	)

	// Return streaming response with correct content type
	return &huma.StreamResponse{
		Body: func(ctx huma.Context) {
			ctx.SetHeader("Content-Type", "text/markdown; charset=utf-8")
			ctx.SetHeader("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
			respond.SafeWrite(ctx.Context(), ctx.BodyWriter(), content)
		},
	}, nil
}

// GetMySubmissionsRequest represents the HTTP request for getting user's submitted shows
type GetMySubmissionsRequest struct {
	Limit  int `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Maximum number of shows to return"`
	Offset int `query:"offset" default:"0" minimum:"0" doc:"Offset for pagination"`
}

// GetMySubmissionsResponse represents the HTTP response for user's submitted shows
type GetMySubmissionsResponse struct {
	Body struct {
		Shows []contracts.ShowResponse `json:"shows" doc:"List of user's submitted shows"`
		Total int                      `json:"total" doc:"Total count of submissions"`
	}
}

// ============================================================================
// Show Status Flag Handlers (Admin or Submitter)
// ============================================================================

// SetShowSoldOutRequest represents the HTTP request for setting sold out status
type SetShowSoldOutRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID"`
	Body   struct {
		Value bool `json:"value" doc:"true to mark as sold out, false to clear"`
	}
}

// SetShowSoldOutResponse represents the HTTP response for setting sold out status
type SetShowSoldOutResponse struct {
	Body contracts.ShowResponse `json:"body"`
}

// SetShowSoldOutHandler handles POST /shows/{show_id}/sold-out
// Allows admin or the show submitter to set the sold out flag
func (h *ShowHandler) SetShowSoldOutHandler(ctx context.Context, req *SetShowSoldOutRequest) (*SetShowSoldOutResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Require authentication
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Parse show ID
	showID, err := strconv.ParseUint(req.ShowID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid show ID")
	}

	// Get the show to check ownership
	show, err := h.showForEdit(ctx, uint(showID))
	if err != nil {
		var showErr *apperrors.ShowError
		if errors.As(err, &showErr) && showErr.Code == apperrors.CodeShowNotFound {
			return nil, huma.Error404NotFound("Show not found")
		}
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to get show (request_id: %s)", requestID),
		)
	}

	// Check authorization: must be admin or submitter
	isOwner := show.SubmittedBy != nil && *show.SubmittedBy == user.ID
	if !user.IsAdmin && !isOwner {
		logger.FromContext(ctx).Warn("set_show_sold_out_unauthorized",
			"show_id", showID,
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error403Forbidden("Only the show submitter or an admin can update this show")
	}

	logger.FromContext(ctx).Debug("set_show_sold_out_attempt",
		"show_id", showID,
		"value", req.Body.Value,
		"user_id", user.ID,
		"is_admin", user.IsAdmin,
	)

	// Set sold out status
	updatedShow, err := h.showStateService.SetShowSoldOut(uint(showID), req.Body.Value)
	if err != nil {
		logger.FromContext(ctx).Error("set_show_sold_out_failed",
			"show_id", showID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("Failed to update show (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("set_show_sold_out_success",
		"show_id", showID,
		"is_sold_out", req.Body.Value,
		"user_id", user.ID,
		"request_id", requestID,
	)

	return &SetShowSoldOutResponse{Body: *updatedShow}, nil
}

// SetShowCancelledRequest represents the HTTP request for setting cancelled status
type SetShowCancelledRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID"`
	Body   struct {
		Value bool `json:"value" doc:"true to mark as cancelled, false to clear"`
	}
}

// SetShowCancelledResponse represents the HTTP response for setting cancelled status
type SetShowCancelledResponse struct {
	Body contracts.ShowResponse `json:"body"`
}

// SetShowCancelledHandler handles POST /shows/{show_id}/cancelled
// Allows admin or the show submitter to set the cancelled flag
func (h *ShowHandler) SetShowCancelledHandler(ctx context.Context, req *SetShowCancelledRequest) (*SetShowCancelledResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Require authentication
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Parse show ID
	showID, err := strconv.ParseUint(req.ShowID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid show ID")
	}

	// Get the show to check ownership
	show, err := h.showForEdit(ctx, uint(showID))
	if err != nil {
		var showErr *apperrors.ShowError
		if errors.As(err, &showErr) && showErr.Code == apperrors.CodeShowNotFound {
			return nil, huma.Error404NotFound("Show not found")
		}
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to get show (request_id: %s)", requestID),
		)
	}

	// Check authorization: must be admin or submitter
	isOwner := show.SubmittedBy != nil && *show.SubmittedBy == user.ID
	if !user.IsAdmin && !isOwner {
		logger.FromContext(ctx).Warn("set_show_cancelled_unauthorized",
			"show_id", showID,
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error403Forbidden("Only the show submitter or an admin can update this show")
	}

	logger.FromContext(ctx).Debug("set_show_cancelled_attempt",
		"show_id", showID,
		"value", req.Body.Value,
		"user_id", user.ID,
		"is_admin", user.IsAdmin,
	)

	// Set cancelled status
	updatedShow, err := h.showStateService.SetShowCancelled(uint(showID), req.Body.Value)
	if err != nil {
		logger.FromContext(ctx).Error("set_show_cancelled_failed",
			"show_id", showID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("Failed to update show (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("set_show_cancelled_success",
		"show_id", showID,
		"is_cancelled", req.Body.Value,
		"user_id", user.ID,
		"request_id", requestID,
	)

	return &SetShowCancelledResponse{Body: *updatedShow}, nil
}

// GetMySubmissionsHandler handles GET /shows/my-submissions
// Returns all shows submitted by the authenticated user
func (h *ShowHandler) GetMySubmissionsHandler(ctx context.Context, req *GetMySubmissionsRequest) (*GetMySubmissionsResponse, error) {
	requestID := logger.GetRequestID(ctx)

	// Require authentication
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Validate pagination
	limit := req.Limit
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	offset := req.Offset
	if offset < 0 {
		offset = 0
	}

	logger.FromContext(ctx).Debug("get_my_submissions_attempt",
		"user_id", user.ID,
		"limit", limit,
		"offset", offset,
	)

	// Get user's submissions
	shows, total, err := h.showService.GetUserSubmissions(user.ID, limit, offset)
	if err != nil {
		logger.FromContext(ctx).Error("get_my_submissions_failed",
			"user_id", user.ID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to get submissions (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Debug("get_my_submissions_success",
		"user_id", user.ID,
		"count", len(shows),
		"total", total,
	)

	return &GetMySubmissionsResponse{
		Body: struct {
			Shows []contracts.ShowResponse `json:"shows" doc:"List of user's submitted shows"`
			Total int                      `json:"total" doc:"Total count of submissions"`
		}{
			Shows: shows,
			Total: total,
		},
	}, nil
}

// SetShowTicketLinkRequest represents the HTTP request for showing or hiding a
// show's ticket link
type SetShowTicketLinkRequest struct {
	ShowID string `path:"show_id" validate:"required" doc:"Show ID"`
	Body   struct {
		Value     bool   `json:"value" doc:"true to show the ticket link on the show page, false to hide it"`
		TicketURL string `json:"ticket_url,omitempty" required:"false" maxLength:"500" doc:"The link being approved, exactly as the show carries it. Needed when value is true."`
	}
}

// SetShowTicketLinkResponse represents the HTTP response for showing or hiding
// a show's ticket link
type SetShowTicketLinkResponse struct {
	Body contracts.ShowResponse `json:"body"`
}

// SetShowTicketLinkHandler handles POST /admin/shows/{show_id}/ticket-link.
// Admin only, unlike the status flags: a submitter who could set it could
// publish an outbound link of their own.
func (h *ShowHandler) SetShowTicketLinkHandler(ctx context.Context, req *SetShowTicketLinkRequest) (*SetShowTicketLinkResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}
	if !user.IsAdmin {
		return nil, huma.Error403Forbidden("Admin access required")
	}

	showID, err := strconv.ParseUint(req.ShowID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid show ID")
	}

	var show *contracts.ShowResponse
	if req.Body.Value {
		show, err = h.showStateService.ApproveTicketLink(uint(showID), req.Body.TicketURL)
	} else {
		show, err = h.showStateService.WithdrawTicketLink(uint(showID))
	}
	if err != nil {
		var showErr *apperrors.ShowError
		if errors.As(err, &showErr) {
			switch showErr.Code {
			case apperrors.CodeShowNotFound:
				return nil, huma.Error404NotFound("Show not found")
			case apperrors.CodeShowTicketLinkChanged:
				return nil, huma.Error409Conflict(showErr.Message)
			}
		}
		logger.FromContext(ctx).Error("set_show_ticket_link_failed",
			"show_id", showID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update show (request_id: %s)", requestID),
		)
	}

	logger.FromContext(ctx).Info("set_show_ticket_link_success",
		"show_id", showID,
		"show_ticket_link", req.Body.Value,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return &SetShowTicketLinkResponse{Body: *show}, nil
}
