package catalog

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/handlers/shared"
	"psychic-homily-backend/internal/api/middleware"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	"psychic-homily-backend/internal/services/contracts"
	servicesshared "psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/services/shared/revisiondiff"
)

type FestivalHandler struct {
	festivalService contracts.FestivalServiceInterface
	artistService   contracts.ArtistServiceInterface
	auditLogService contracts.AuditLogServiceInterface
	revisionService contracts.RevisionServiceInterface
}

func NewFestivalHandler(festivalService contracts.FestivalServiceInterface, artistService contracts.ArtistServiceInterface, auditLogService contracts.AuditLogServiceInterface, revisionService contracts.RevisionServiceInterface) *FestivalHandler {
	return &FestivalHandler{
		festivalService: festivalService,
		artistService:   artistService,
		auditLogService: auditLogService,
		revisionService: revisionService,
	}
}

// ============================================================================
// Search Festivals
// ============================================================================

// SearchFestivalsRequest represents the autocomplete search request
type SearchFestivalsRequest struct {
	Query string `query:"q" maxLength:"200" doc:"Search query for festival autocomplete" example:"m3f"`
}

// SearchFestivalsResponse represents the autocomplete search response
type SearchFestivalsResponse struct {
	Body struct {
		Festivals []*contracts.FestivalListResponse `json:"festivals" doc:"Matching festivals"`
		Count     int                               `json:"count" doc:"Number of results"`
	}
}

// SearchFestivalsHandler handles GET /festivals/search?q=query
func (h *FestivalHandler) SearchFestivalsHandler(ctx context.Context, req *SearchFestivalsRequest) (*SearchFestivalsResponse, error) {
	festivals, err := h.festivalService.SearchFestivals(req.Query)
	if err != nil {
		return nil, err
	}

	resp := &SearchFestivalsResponse{}
	resp.Body.Festivals = festivals
	resp.Body.Count = len(festivals)

	return resp, nil
}

// ============================================================================
// List Festivals
// ============================================================================

// ListFestivalsRequest represents the request for listing festivals
//
// Omitting limit returns every matching festival. Callers that need the whole
// set (a festival page's year strip, the admin list, the ph CLI) depend on that.
type ListFestivalsRequest struct {
	City       string `query:"city" required:"false" doc:"Filter by city" example:"Phoenix"`
	State      string `query:"state" required:"false" doc:"Filter by state" example:"AZ"`
	Year       int    `query:"year" required:"false" doc:"Filter by edition year" example:"2026"`
	Status     string `query:"status" required:"false" enum:"announced,confirmed,cancelled,completed" doc:"Filter by status (announced, confirmed, cancelled, completed)" example:"confirmed"`
	SeriesSlug string `query:"series_slug" required:"false" doc:"Filter by festival series slug" example:"m3f"`
	Tags       string `query:"tags" required:"false" doc:"Comma-separated tag slugs. Multi-tag filter (PSY-309): AND by default; set tag_match=any for OR." example:"electronic,festival"`
	TagMatch   string `query:"tag_match" required:"false" doc:"Tag matching mode: 'all' (default, AND) or 'any' (OR)" example:"all" enum:"all,any"`
	Limit      int    `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Page size (max 100). Omit to get every festival from offset on, the whole list when offset is also omitted." example:"50"`
	Offset     int    `query:"offset" required:"false" minimum:"0" doc:"Number of festivals to skip" example:"0"`
}

// ListFestivalsResponse represents the response for listing festivals
type ListFestivalsResponse struct {
	Body struct {
		Festivals []*contracts.FestivalListResponse `json:"festivals" doc:"List of festivals, latest start date first"`
		Count     int                               `json:"count" doc:"Number of festivals in this response"`
		Total     int64                             `json:"total" doc:"Number of festivals matching the filters, across every page"`
	}
}

// ListFestivalsHandler handles GET /festivals
func (h *FestivalHandler) ListFestivalsHandler(ctx context.Context, req *ListFestivalsRequest) (*ListFestivalsResponse, error) {
	filters := make(map[string]interface{})

	if req.City != "" {
		filters["city"] = req.City
	}
	if req.State != "" {
		filters["state"] = req.State
	}
	if req.Year > 0 {
		filters["year"] = req.Year
	}
	if req.Status != "" {
		filters["status"] = req.Status
	}
	if req.SeriesSlug != "" {
		filters["series_slug"] = req.SeriesSlug
	}
	if tf := parseTagFilter(req.Tags, req.TagMatch); tf.HasTags() {
		filters["tag_filter"] = tf
	}

	festivals, total, err := h.festivalService.ListFestivals(filters, req.Limit, req.Offset)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to fetch festivals", err)
	}

	resp := &ListFestivalsResponse{}
	resp.Body.Festivals = festivals
	resp.Body.Count = len(festivals)
	resp.Body.Total = total

	return resp, nil
}

// ============================================================================
// Get Festival
// ============================================================================

// GetFestivalRequest represents the request for getting a single festival
type GetFestivalRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID or slug" example:"m3f-2026"`
}

// GetFestivalResponse represents the response for the get festival endpoint
type GetFestivalResponse struct {
	Body *contracts.FestivalDetailResponse
}

// GetFestivalHandler handles GET /festivals/{festival_id}
func (h *FestivalHandler) GetFestivalHandler(ctx context.Context, req *GetFestivalRequest) (*GetFestivalResponse, error) {
	var festival *contracts.FestivalDetailResponse
	var err error

	// Try to parse as numeric ID first
	if id, parseErr := strconv.ParseUint(req.FestivalID, 10, 32); parseErr == nil {
		festival, err = h.festivalService.GetFestival(uint(id))
	} else {
		// Fall back to slug lookup
		festival, err = h.festivalService.GetFestivalBySlug(req.FestivalID)
	}

	if err != nil {
		var festivalErr *apperrors.FestivalError
		if errors.As(err, &festivalErr) && festivalErr.Code == apperrors.CodeFestivalNotFound {
			return nil, huma.Error404NotFound("Festival not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch festival", err)
	}

	return &GetFestivalResponse{Body: festival}, nil
}

// ============================================================================
// Create Festival
// ============================================================================

// CreateFestivalRequest represents the request for creating a festival
type CreateFestivalRequest struct {
	Body struct {
		Name         string  `json:"name" doc:"Festival name" example:"M3F Festival"`
		SeriesSlug   string  `json:"series_slug" doc:"Festival series slug (for recurring festivals)" example:"m3f"`
		EditionYear  int     `json:"edition_year" doc:"Festival edition year" example:"2026"`
		Description  *string `json:"description,omitempty" required:"false" doc:"Description"`
		LocationName *string `json:"location_name,omitempty" required:"false" doc:"Location name" example:"Margaret T. Hance Park"`
		City         *string `json:"city,omitempty" required:"false" doc:"City" example:"Phoenix"`
		State        *string `json:"state,omitempty" required:"false" doc:"State" example:"AZ"`
		Country      *string `json:"country,omitempty" required:"false" doc:"Country" example:"US"`
		StartDate    string  `json:"start_date" doc:"Start date (YYYY-MM-DD)" example:"2026-03-06"`
		EndDate      string  `json:"end_date" doc:"End date (YYYY-MM-DD)" example:"2026-03-08"`
		Website      *string `json:"website,omitempty" required:"false" doc:"Website URL"`
		TicketURL    *string `json:"ticket_url,omitempty" required:"false" doc:"Ticket URL"`
		FlyerURL     *string `json:"flyer_url,omitempty" required:"false" doc:"Flyer URL"`
		Status       string  `json:"status,omitempty" required:"false" doc:"Status (announced, confirmed, cancelled, completed)" example:"announced"`
		LineupOrder  string  `json:"lineup_order,omitempty" required:"false" enum:"source,set_time,unknown" doc:"What lineup positions mean: 'source' (the order on the poster or the festival's lineup page), 'set_time' (the published set times, earliest to latest within each day) or 'unknown' (no order known; the lineup reads A to Z). Defaults to 'unknown'." example:"source"`

		CancelledSourceURL *string `json:"cancelled_source_url,omitempty" required:"false" maxLength:"2048" doc:"The page that says the edition was cancelled (http or https). Required with status 'cancelled', refused with any other."`
	}
}

// CreateFestivalResponse represents the response for creating a festival
type CreateFestivalResponse struct {
	Body *contracts.FestivalDetailResponse
}

// CreateFestivalHandler handles POST /festivals
func (h *FestivalHandler) CreateFestivalHandler(ctx context.Context, req *CreateFestivalRequest) (*CreateFestivalResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	if req.Body.Name == "" {
		return nil, huma.Error422UnprocessableEntity("Name is required")
	}
	if req.Body.SeriesSlug == "" {
		return nil, huma.Error422UnprocessableEntity("Series slug is required")
	}
	if req.Body.EditionYear == 0 {
		return nil, huma.Error422UnprocessableEntity("Edition year is required")
	}
	if req.Body.StartDate == "" {
		return nil, huma.Error422UnprocessableEntity("Start date is required")
	}
	if req.Body.EndDate == "" {
		return nil, huma.Error422UnprocessableEntity("End date is required")
	}

	// PSY-525: URL scheme validation (http/https only) for the festival's
	// website. Festivals only have one social URL field; flyer_url and
	// ticket_url are intentionally out of scope per PSY-525 and remain
	// validated only for length elsewhere.
	if err := shared.ValidateSocialURLs(nil, nil, nil, nil, nil, nil, nil, req.Body.Website); err != nil {
		return nil, err
	}

	serviceReq := &contracts.CreateFestivalRequest{
		Name:         req.Body.Name,
		SeriesSlug:   req.Body.SeriesSlug,
		EditionYear:  req.Body.EditionYear,
		Description:  req.Body.Description,
		LocationName: req.Body.LocationName,
		City:         req.Body.City,
		State:        req.Body.State,
		Country:      req.Body.Country,
		StartDate:    req.Body.StartDate,
		EndDate:      req.Body.EndDate,
		Website:      req.Body.Website,
		TicketURL:    req.Body.TicketURL,
		FlyerURL:     req.Body.FlyerURL,
		Status:       req.Body.Status,
		LineupOrder:  req.Body.LineupOrder,

		CancelledSourceURL: req.Body.CancelledSourceURL,
	}

	festival, err := h.festivalService.CreateFestival(serviceReq)
	if err != nil {
		// A duplicate (series_slug, edition_year) surfaces as a typed
		// FESTIVAL_EXISTS error → 409; anything else is a 500 (mirrors the
		// artist create handler).
		if mapped := shared.MapFestivalError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("create_festival_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to create festival (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "create_festival", "festival", festival.ID, nil)
		})
	}

	logger.FromContext(ctx).Info("festival_created",
		"festival_id", festival.ID,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return &CreateFestivalResponse{Body: festival}, nil
}

// ============================================================================
// Update Festival
// ============================================================================

// UpdateFestivalRequest represents the request for updating a festival
type UpdateFestivalRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID" example:"1"`
	Body       struct {
		Name         *string `json:"name,omitempty" required:"false" doc:"Festival name"`
		SeriesSlug   *string `json:"series_slug,omitempty" required:"false" doc:"Series slug"`
		EditionYear  *int    `json:"edition_year,omitempty" required:"false" doc:"Edition year"`
		Description  *string `json:"description,omitempty" required:"false" doc:"Description"`
		LocationName *string `json:"location_name,omitempty" required:"false" doc:"Location name"`
		City         *string `json:"city,omitempty" required:"false" doc:"City"`
		State        *string `json:"state,omitempty" required:"false" doc:"State"`
		Country      *string `json:"country,omitempty" required:"false" doc:"Country"`
		StartDate    *string `json:"start_date,omitempty" required:"false" doc:"Start date (YYYY-MM-DD)"`
		EndDate      *string `json:"end_date,omitempty" required:"false" doc:"End date (YYYY-MM-DD)"`
		Website      *string `json:"website,omitempty" required:"false" doc:"Website URL"`
		TicketURL    *string `json:"ticket_url,omitempty" required:"false" doc:"Ticket URL"`
		FlyerURL     *string `json:"flyer_url,omitempty" required:"false" doc:"Flyer URL"`
		Status       *string `json:"status,omitempty" required:"false" doc:"Status"`
		LineupOrder  *string `json:"lineup_order,omitempty" required:"false" enum:"source,set_time,unknown" doc:"What lineup positions mean: 'source' (the order on the poster or the festival's lineup page), 'set_time' (the published set times, earliest to latest within each day) or 'unknown' (no order known; the lineup reads A to Z)"`
		Summary      *string `json:"summary,omitempty" required:"false" doc:"Revision summary describing the change"`

		CancelledSourceURL *string `json:"cancelled_source_url,omitempty" required:"false" maxLength:"2048" doc:"The page that says the edition was cancelled (http or https). Required when status changes to 'cancelled', refused with any other status. Changing the status away from 'cancelled' removes the stored source."`
	}
}

// UpdateFestivalResponse represents the response for updating a festival
type UpdateFestivalResponse struct {
	Body *contracts.FestivalDetailResponse
}

// UpdateFestivalHandler handles PUT /festivals/{festival_id}
func (h *FestivalHandler) UpdateFestivalHandler(ctx context.Context, req *UpdateFestivalRequest) (*UpdateFestivalResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	festivalID, err := h.resolveFestivalID(req.FestivalID)
	if err != nil {
		return nil, err
	}

	// PSY-525: URL scheme validation (http/https only) for the festival's
	// website. flyer_url and ticket_url remain length-only per PSY-525 scope.
	if err := shared.ValidateSocialURLs(nil, nil, nil, nil, nil, nil, nil, req.Body.Website); err != nil {
		return nil, err
	}

	// Capture old values for revision diff (fire-and-forget safe)
	var oldFestival *contracts.FestivalDetailResponse
	if h.revisionService != nil {
		oldFestival, _ = h.festivalService.GetFestival(festivalID)
	}

	serviceReq := &contracts.UpdateFestivalRequest{
		Name:         req.Body.Name,
		SeriesSlug:   req.Body.SeriesSlug,
		EditionYear:  req.Body.EditionYear,
		Description:  req.Body.Description,
		LocationName: req.Body.LocationName,
		City:         req.Body.City,
		State:        req.Body.State,
		Country:      req.Body.Country,
		StartDate:    req.Body.StartDate,
		EndDate:      req.Body.EndDate,
		Website:      req.Body.Website,
		TicketURL:    req.Body.TicketURL,
		FlyerURL:     req.Body.FlyerURL,
		Status:       req.Body.Status,
		LineupOrder:  req.Body.LineupOrder,

		CancelledSourceURL: req.Body.CancelledSourceURL,
	}

	festival, err := h.festivalService.UpdateFestival(festivalID, serviceReq)
	if err != nil {
		var festivalErr *apperrors.FestivalError
		if errors.As(err, &festivalErr) && festivalErr.Code == apperrors.CodeFestivalNotFound {
			return nil, huma.Error404NotFound("Festival not found")
		}
		if mapped := shared.MapFestivalError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("update_festival_failed",
			"festival_id", festivalID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update festival (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget) — PSY-618: edits go to entity_edit_audit_logs
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogEntityEdit(user.ID, "festival", festivalID, nil)
		})
	}

	// Record revision (fire and forget)
	if h.revisionService != nil && oldFestival != nil {
		servicesshared.GoSafe(ctx, "record_revision", func() {
			changes := revisiondiff.Compare(oldFestival, festival, revisiondiff.FestivalFields)
			if len(changes) > 0 {
				summary := ""
				if req.Body.Summary != nil {
					summary = *req.Body.Summary
				}
				if err := h.revisionService.RecordRevision("festival", festivalID, user.ID, changes, summary); err != nil {
					logger.Default().Error("record_festival_revision_failed",
						"festival_id", festivalID,
						"error", err.Error(),
					)
				}
			}
		})
	}

	logger.FromContext(ctx).Info("festival_updated",
		"festival_id", festivalID,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return &UpdateFestivalResponse{Body: festival}, nil
}

// ============================================================================
// Delete Festival
// ============================================================================

// DeleteFestivalRequest represents the request for deleting a festival
type DeleteFestivalRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID" example:"1"`
}

// DeleteFestivalHandler handles DELETE /festivals/{festival_id}
func (h *FestivalHandler) DeleteFestivalHandler(ctx context.Context, req *DeleteFestivalRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	festivalID, err := h.resolveFestivalID(req.FestivalID)
	if err != nil {
		return nil, err
	}

	err = h.festivalService.DeleteFestival(festivalID)
	if err != nil {
		var festivalErr *apperrors.FestivalError
		if errors.As(err, &festivalErr) && festivalErr.Code == apperrors.CodeFestivalNotFound {
			return nil, huma.Error404NotFound("Festival not found")
		}
		logger.FromContext(ctx).Error("delete_festival_failed",
			"festival_id", festivalID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to delete festival (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "delete_festival", "festival", festivalID, nil)
		})
	}

	logger.FromContext(ctx).Info("festival_deleted",
		"festival_id", festivalID,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return nil, nil
}

// ============================================================================
// Festival Lineup (Artists)
// ============================================================================

// GetFestivalArtistsRequest represents the request for getting a festival's artists
type GetFestivalArtistsRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID or slug" example:"m3f-2026"`
	DayDate    string `query:"day_date" required:"false" doc:"Filter by day (YYYY-MM-DD)" example:"2026-03-07"`
}

// GetFestivalArtistsResponse represents the response for the festival lineup endpoint
type GetFestivalArtistsResponse struct {
	Body struct {
		Artists []*contracts.FestivalArtistResponse `json:"artists" doc:"Lineup entries in lineup order: one per act per day played, so an artist can repeat. An entry with text_only true is a non-music act with no artist page. Cancelled entries are listed too, with cancelled true."`
		Count   int                                 `json:"count" doc:"Number of lineup entries"`
	}
}

// GetFestivalArtistsHandler handles GET /festivals/{festival_id}/artists
func (h *FestivalHandler) GetFestivalArtistsHandler(ctx context.Context, req *GetFestivalArtistsRequest) (*GetFestivalArtistsResponse, error) {
	festivalID, err := h.resolveFestivalID(req.FestivalID)
	if err != nil {
		return nil, err
	}

	var dayDate *string
	if req.DayDate != "" {
		dayDate = &req.DayDate
	}

	artists, err := h.festivalService.GetFestivalArtists(festivalID, dayDate)
	if err != nil {
		var festivalErr *apperrors.FestivalError
		if errors.As(err, &festivalErr) && festivalErr.Code == apperrors.CodeFestivalNotFound {
			return nil, huma.Error404NotFound("Festival not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch festival lineup", err)
	}

	resp := &GetFestivalArtistsResponse{}
	resp.Body.Artists = artists
	resp.Body.Count = len(artists)

	return resp, nil
}

// AddFestivalArtistRequest represents the request for adding an artist to a festival
type AddFestivalArtistHandlerRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID" example:"1"`
	Body       struct {
		ArtistID    uint    `json:"artist_id,omitempty" required:"false" doc:"Artist ID. Give exactly one of artist_id and act_name."`
		ActName     string  `json:"act_name,omitempty" required:"false" maxLength:"255" doc:"Name of a text-only act, for a non-music act on the lineup (a comedian, a speaker): listed as text, with no artist page and no link. Creates no artist and matches none. The same name on the same day, whatever its case, is a 409." example:"Jane Doe"`
		ActKind     string  `json:"act_kind,omitempty" required:"false" maxLength:"255" doc:"What the source calls the text-only act, in the source's words. Omit when it states none. Only with act_name." example:"comedy"`
		BillingTier string  `json:"billing_tier,omitempty" required:"false" enum:"headliner,not_stated,dj,host" doc:"The level the source states. 'headliner' only for the official poster's top line, the separate top line on the festival's own lineup page, or a source saying 'headlined by'; 'dj' / 'host' when the source names the act as one; otherwise 'not_stated' (the default)." example:"not_stated"`
		Position    *int    `json:"position,omitempty" required:"false" doc:"Place in the order the festival's lineup_order names (0-based). Omitted: 0 when lineup_order is 'unknown'. When it is 'set_time' and the entry has a set_time, its place among the acts of its day, and later entries move down if there is no free position there. Otherwise after the current last act." example:"0"`
		DayDate     *string `json:"day_date,omitempty" required:"false" doc:"The day this entry is for (YYYY-MM-DD). Omitted: not known. An artist who played several days gets one entry per day; a second entry for the same day is a 409. A dated entry beside one with no day is a 422: set the day on that entry first." example:"2026-03-07"`
		Stage       *string `json:"stage,omitempty" required:"false" doc:"Stage name" example:"Main Stage"`
		SetTime     *string `json:"set_time,omitempty" required:"false" doc:"Set time (HH:MM:SS)" example:"21:00:00"`
		VenueID     *uint   `json:"venue_id,omitempty" required:"false" doc:"Venue ID (for multi-venue festivals)"`

		CancelledSourceURL *string `json:"cancelled_source_url,omitempty" required:"false" maxLength:"2048" doc:"The page that says this act was cancelled (http or https). Only with a cited source, never inferred. The act stays on the lineup, marked. When the whole day was cancelled, mark the day instead."`
	}
}

// AddFestivalArtistResponse represents the response for adding an artist to a festival
type AddFestivalArtistHandlerResponse struct {
	Body *contracts.FestivalArtistResponse
}

// AddFestivalArtistHandler handles POST /festivals/{festival_id}/artists
func (h *FestivalHandler) AddFestivalArtistHandler(ctx context.Context, req *AddFestivalArtistHandlerRequest) (*AddFestivalArtistHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	festivalID, err := strconv.ParseUint(req.FestivalID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid festival ID")
	}

	serviceReq := &contracts.AddFestivalArtistRequest{
		ArtistID:    req.Body.ArtistID,
		ActName:     req.Body.ActName,
		ActKind:     req.Body.ActKind,
		BillingTier: req.Body.BillingTier,
		Position:    req.Body.Position,
		DayDate:     req.Body.DayDate,
		Stage:       req.Body.Stage,
		SetTime:     req.Body.SetTime,
		VenueID:     req.Body.VenueID,

		CancelledSourceURL: req.Body.CancelledSourceURL,
	}

	artist, err := h.festivalService.AddFestivalArtist(uint(festivalID), serviceReq)
	if err != nil {
		if mapped := shared.MapFestivalError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("add_festival_artist_failed",
			"festival_id", festivalID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to add artist to festival (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "add_festival_artist", "festival", uint(festivalID), nil)
		})
	}

	return &AddFestivalArtistHandlerResponse{Body: artist}, nil
}

// UpdateLineupEntryRequest represents the request for updating one lineup row
type UpdateLineupEntryRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID" example:"1"`
	EntryID    string `path:"entry_id" doc:"Lineup entry ID: the id field of GET /festivals/{festival_id}/artists, not the artist ID" example:"1"`
	Body       struct {
		BillingTier *string `json:"billing_tier,omitempty" required:"false" enum:"headliner,not_stated,dj,host" doc:"The level the source states (see POST /festivals/{festival_id}/artists)"`
		Position    *int    `json:"position,omitempty" required:"false" doc:"Place in the order the festival's lineup_order names (0-based)"`
		DayDate     *string `json:"day_date,omitempty" required:"false" doc:"Day date (YYYY-MM-DD). 409 when the act already has an entry for that day, 422 when it is not a date."`
		Stage       *string `json:"stage,omitempty" required:"false" doc:"Stage name"`
		SetTime     *string `json:"set_time,omitempty" required:"false" doc:"Set time (HH:MM:SS)"`
		VenueID     *uint   `json:"venue_id,omitempty" required:"false" doc:"Venue ID"`

		CancelledSourceURL *string `json:"cancelled_source_url,omitempty" required:"false" maxLength:"2048" doc:"The page that says this act was cancelled (http or https). Only with a cited source, never inferred. Omitted or null: the mark is left as it is. Empty: the mark is removed."`
	}
}

// UpdateLineupEntryResponse represents the response for updating one lineup row
type UpdateLineupEntryResponse struct {
	Body *contracts.FestivalArtistResponse
}

// UpdateLineupEntryHandler handles PUT /festivals/{festival_id}/lineup/{entry_id}
func (h *FestivalHandler) UpdateLineupEntryHandler(ctx context.Context, req *UpdateLineupEntryRequest) (*UpdateLineupEntryResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	festivalID, err := strconv.ParseUint(req.FestivalID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid festival ID")
	}

	entryID, err := strconv.ParseUint(req.EntryID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid lineup entry ID")
	}

	serviceReq := &contracts.UpdateLineupEntryRequest{
		BillingTier: req.Body.BillingTier,
		Position:    req.Body.Position,
		DayDate:     req.Body.DayDate,
		Stage:       req.Body.Stage,
		SetTime:     req.Body.SetTime,
		VenueID:     req.Body.VenueID,

		CancelledSourceURL: req.Body.CancelledSourceURL,
	}

	artist, err := h.festivalService.UpdateLineupEntry(uint(festivalID), uint(entryID), serviceReq)
	if err != nil {
		if mapped := shared.MapFestivalError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("update_lineup_entry_failed",
			"festival_id", festivalID,
			"entry_id", entryID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update lineup entry (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "update_festival_artist", "festival", uint(festivalID), nil)
		})
	}

	return &UpdateLineupEntryResponse{Body: artist}, nil
}

// RemoveLineupEntryRequest represents the request for removing one lineup row
type RemoveLineupEntryRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID" example:"1"`
	EntryID    string `path:"entry_id" doc:"Lineup entry ID: the id field of GET /festivals/{festival_id}/artists, not the artist ID" example:"1"`
}

// RemoveLineupEntryHandler handles DELETE /festivals/{festival_id}/lineup/{entry_id}
func (h *FestivalHandler) RemoveLineupEntryHandler(ctx context.Context, req *RemoveLineupEntryRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	festivalID, err := strconv.ParseUint(req.FestivalID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid festival ID")
	}

	entryID, err := strconv.ParseUint(req.EntryID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid lineup entry ID")
	}

	err = h.festivalService.RemoveLineupEntry(uint(festivalID), uint(entryID))
	if err != nil {
		if mapped := shared.MapFestivalError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("remove_lineup_entry_failed",
			"festival_id", festivalID,
			"entry_id", entryID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to remove lineup entry (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "remove_festival_artist", "festival", uint(festivalID), nil)
		})
	}

	return nil, nil
}

// ============================================================================
// Cancelled Days
// ============================================================================

// CancelFestivalDayRequest represents the request for marking a festival day cancelled
type CancelFestivalDayRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID or slug" example:"1"`
	DayDate    string `path:"day_date" doc:"The cancelled day (YYYY-MM-DD), within the festival's dates" example:"2026-03-07"`
	Body       struct {
		SourceURL string `json:"source_url" maxLength:"2048" doc:"The page that says the day was cancelled (http or https)" example:"https://example.com/news/friday-cancelled"`
	}
}

// CancelFestivalDayResponse represents the response for marking a festival day cancelled
type CancelFestivalDayResponse struct {
	Body *contracts.FestivalCancelledDayResponse
}

// CancelFestivalDayHandler handles PUT /festivals/{festival_id}/cancelled-days/{day_date}
func (h *FestivalHandler) CancelFestivalDayHandler(ctx context.Context, req *CancelFestivalDayRequest) (*CancelFestivalDayResponse, error) {
	festivalID, err := h.resolveFestivalID(req.FestivalID)
	if err != nil {
		return nil, err
	}

	day, err := h.festivalService.CancelFestivalDay(festivalID, req.DayDate, req.Body.SourceURL)
	if err != nil {
		return nil, festivalDayError(ctx, "cancel_festival_day_failed", festivalID, req.DayDate, err)
	}

	if h.auditLogService != nil {
		user := middleware.GetUserFromContext(ctx)
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "cancel_festival_day", "festival", festivalID, map[string]interface{}{
				"day_date":   day.DayDate,
				"source_url": day.SourceURL,
			})
		})
	}

	return &CancelFestivalDayResponse{Body: day}, nil
}

// RestoreFestivalDayRequest represents the request for removing a day's cancelled mark
type RestoreFestivalDayRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID or slug" example:"1"`
	DayDate    string `path:"day_date" doc:"The day marked cancelled (YYYY-MM-DD)" example:"2026-03-07"`
}

// RestoreFestivalDayHandler handles DELETE /festivals/{festival_id}/cancelled-days/{day_date}
func (h *FestivalHandler) RestoreFestivalDayHandler(ctx context.Context, req *RestoreFestivalDayRequest) (*struct{}, error) {
	festivalID, err := h.resolveFestivalID(req.FestivalID)
	if err != nil {
		return nil, err
	}

	if err := h.festivalService.RestoreFestivalDay(festivalID, req.DayDate); err != nil {
		return nil, festivalDayError(ctx, "restore_festival_day_failed", festivalID, req.DayDate, err)
	}

	if h.auditLogService != nil {
		user := middleware.GetUserFromContext(ctx)
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "restore_festival_day", "festival", festivalID, map[string]interface{}{
				"day_date": req.DayDate,
			})
		})
	}

	return nil, nil
}

// festivalDayError maps a cancelled-day failure to its HTTP error, logging the
// ones that are not the caller's.
func festivalDayError(ctx context.Context, event string, festivalID uint, dayDate string, err error) error {
	if mapped := shared.MapFestivalError(err); mapped != nil {
		return mapped
	}
	requestID := logger.GetRequestID(ctx)
	logger.FromContext(ctx).Error(event,
		"festival_id", festivalID,
		"day_date", dayDate,
		"error", err.Error(),
		"request_id", requestID,
	)
	return huma.Error500InternalServerError(
		fmt.Sprintf("Failed to change the festival day (request_id: %s)", requestID),
	)
}

// ============================================================================
// Festival Venues
// ============================================================================

// GetFestivalVenuesRequest represents the request for getting a festival's venues
type GetFestivalVenuesRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID or slug" example:"m3f-2026"`
}

// GetFestivalVenuesResponse represents the response for the festival venues endpoint
type GetFestivalVenuesResponse struct {
	Body struct {
		Venues []*contracts.FestivalVenueResponse `json:"venues" doc:"List of venues"`
		Count  int                                `json:"count" doc:"Number of venues"`
	}
}

// GetFestivalVenuesHandler handles GET /festivals/{festival_id}/venues
func (h *FestivalHandler) GetFestivalVenuesHandler(ctx context.Context, req *GetFestivalVenuesRequest) (*GetFestivalVenuesResponse, error) {
	festivalID, err := h.resolveFestivalID(req.FestivalID)
	if err != nil {
		return nil, err
	}

	venues, err := h.festivalService.GetFestivalVenues(festivalID)
	if err != nil {
		var festivalErr *apperrors.FestivalError
		if errors.As(err, &festivalErr) && festivalErr.Code == apperrors.CodeFestivalNotFound {
			return nil, huma.Error404NotFound("Festival not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch festival venues", err)
	}

	resp := &GetFestivalVenuesResponse{}
	resp.Body.Venues = venues
	resp.Body.Count = len(venues)

	return resp, nil
}

// AddFestivalVenueHandlerRequest represents the request for adding a venue to a festival
type AddFestivalVenueHandlerRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID" example:"1"`
	Body       struct {
		VenueID   uint `json:"venue_id" doc:"Venue ID"`
		IsPrimary bool `json:"is_primary,omitempty" required:"false" doc:"Whether this is the primary venue"`
	}
}

// AddFestivalVenueHandlerResponse represents the response for adding a venue to a festival
type AddFestivalVenueHandlerResponse struct {
	Body *contracts.FestivalVenueResponse
}

// AddFestivalVenueHandler handles POST /festivals/{festival_id}/venues
func (h *FestivalHandler) AddFestivalVenueHandler(ctx context.Context, req *AddFestivalVenueHandlerRequest) (*AddFestivalVenueHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	festivalID, err := strconv.ParseUint(req.FestivalID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid festival ID")
	}

	if req.Body.VenueID == 0 {
		return nil, huma.Error422UnprocessableEntity("Venue ID is required")
	}

	serviceReq := &contracts.AddFestivalVenueRequest{
		VenueID:   req.Body.VenueID,
		IsPrimary: req.Body.IsPrimary,
	}

	venue, err := h.festivalService.AddFestivalVenue(uint(festivalID), serviceReq)
	if err != nil {
		if mapped := shared.MapFestivalError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("add_festival_venue_failed",
			"festival_id", festivalID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to add venue to festival (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "add_festival_venue", "festival", uint(festivalID), nil)
		})
	}

	return &AddFestivalVenueHandlerResponse{Body: venue}, nil
}

// RemoveFestivalVenueRequest represents the request for removing a venue from a festival
type RemoveFestivalVenueRequest struct {
	FestivalID string `path:"festival_id" doc:"Festival ID" example:"1"`
	VenueID    string `path:"venue_id" doc:"Venue ID" example:"1"`
}

// RemoveFestivalVenueHandler handles DELETE /festivals/{festival_id}/venues/{venue_id}
func (h *FestivalHandler) RemoveFestivalVenueHandler(ctx context.Context, req *RemoveFestivalVenueRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	festivalID, err := strconv.ParseUint(req.FestivalID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid festival ID")
	}

	venueID, err := strconv.ParseUint(req.VenueID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid venue ID")
	}

	err = h.festivalService.RemoveFestivalVenue(uint(festivalID), uint(venueID))
	if err != nil {
		if mapped := shared.MapFestivalError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("remove_festival_venue_failed",
			"festival_id", festivalID,
			"venue_id", venueID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to remove venue from festival (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "remove_festival_venue", "festival", uint(festivalID), nil)
		})
	}

	return nil, nil
}

// ============================================================================
// Artist Festivals (cross-entity query)
// ============================================================================

// GetArtistFestivalsRequest represents the request for getting an artist's festivals
type GetArtistFestivalsRequest struct {
	ArtistID string `path:"artist_id" doc:"Artist ID or slug" example:"the-national"`
}

// GetArtistFestivalsResponse represents the response for the artist festivals endpoint
type GetArtistFestivalsResponse struct {
	Body struct {
		Festivals []*contracts.ArtistFestivalListResponse `json:"festivals" doc:"List of festivals, with those where the artist's every appearance was cancelled marked"`
		Count     int                                     `json:"count" doc:"Number of festivals listed, cancelled ones included"`
	}
}

// GetArtistFestivalsHandler handles GET /artists/{artist_id}/festivals
func (h *FestivalHandler) GetArtistFestivalsHandler(ctx context.Context, req *GetArtistFestivalsRequest) (*GetArtistFestivalsResponse, error) {
	// Resolve artist ID from numeric ID or slug
	var artistID uint
	if id, parseErr := strconv.ParseUint(req.ArtistID, 10, 32); parseErr == nil {
		artistID = uint(id)
	} else {
		// Look up by slug to get the ID
		artist, err := h.artistService.GetArtistBySlug(req.ArtistID)
		if err != nil {
			var artistErr *apperrors.ArtistError
			if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
				return nil, huma.Error404NotFound("Artist not found")
			}
			return nil, huma.Error500InternalServerError("Failed to fetch artist", err)
		}
		artistID = artist.ID
	}

	festivals, err := h.festivalService.GetFestivalsForArtist(artistID)
	if err != nil {
		var artistErr *apperrors.ArtistError
		if errors.As(err, &artistErr) && artistErr.Code == apperrors.CodeArtistNotFound {
			return nil, huma.Error404NotFound("Artist not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch festivals", err)
	}

	resp := &GetArtistFestivalsResponse{}
	resp.Body.Festivals = festivals
	resp.Body.Count = len(festivals)

	return resp, nil
}

// ============================================================================
// Helpers
// ============================================================================

// resolveFestivalID tries to parse the ID as a number first, then falls back to slug lookup
func (h *FestivalHandler) resolveFestivalID(idOrSlug string) (uint, error) {
	if id, parseErr := strconv.ParseUint(idOrSlug, 10, 32); parseErr == nil {
		return uint(id), nil
	}

	// Fall back to slug lookup
	festival, err := h.festivalService.GetFestivalBySlug(idOrSlug)
	if err != nil {
		var festivalErr *apperrors.FestivalError
		if errors.As(err, &festivalErr) && festivalErr.Code == apperrors.CodeFestivalNotFound {
			return 0, huma.Error404NotFound("Festival not found")
		}
		return 0, huma.Error500InternalServerError("Failed to fetch festival", err)
	}

	return festival.ID, nil
}
