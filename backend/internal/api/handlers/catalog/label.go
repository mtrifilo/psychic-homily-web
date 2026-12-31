package catalog

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/handlers/shared"
	"psychic-homily-backend/internal/api/middleware"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	"psychic-homily-backend/internal/services/contracts"
	servicesshared "psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/services/shared/revisiondiff"
)

type LabelHandler struct {
	labelService    contracts.LabelServiceInterface
	auditLogService contracts.AuditLogServiceInterface
	revisionService contracts.RevisionServiceInterface
}

func NewLabelHandler(labelService contracts.LabelServiceInterface, auditLogService contracts.AuditLogServiceInterface, revisionService contracts.RevisionServiceInterface) *LabelHandler {
	return &LabelHandler{
		labelService:    labelService,
		auditLogService: auditLogService,
		revisionService: revisionService,
	}
}

// ============================================================================
// Search Labels
// ============================================================================

// SearchLabelsRequest represents the autocomplete search request
type SearchLabelsRequest struct {
	Query string `query:"q" maxLength:"200" doc:"Search query for label autocomplete" example:"sub pop"`
}

// SearchLabelsResponse represents the autocomplete search response
type SearchLabelsResponse struct {
	Body struct {
		Labels []*contracts.LabelListResponse `json:"labels" doc:"Matching labels"`
		Count  int                            `json:"count" doc:"Number of results"`
	}
}

// SearchLabelsHandler handles GET /labels/search?q=query
func (h *LabelHandler) SearchLabelsHandler(ctx context.Context, req *SearchLabelsRequest) (*SearchLabelsResponse, error) {
	labels, err := h.labelService.SearchLabels(req.Query)
	if err != nil {
		return nil, err
	}

	resp := &SearchLabelsResponse{}
	resp.Body.Labels = labels
	resp.Body.Count = len(labels)

	return resp, nil
}

// ============================================================================
// List Labels
// ============================================================================

// ListLabelsRequest represents the request for listing labels
//
// Omitting limit returns every matching label. Callers that need the whole set
// (the release filter, the admin list, the ph CLI) depend on that.
type ListLabelsRequest struct {
	Status   string `query:"status" required:"false" enum:"active,inactive,defunct" doc:"Filter by status (active, inactive, defunct)" example:"active"`
	City     string `query:"city" required:"false" doc:"Filter by city" example:"Phoenix"`
	State    string `query:"state" required:"false" doc:"Filter by state" example:"AZ"`
	Tags     string `query:"tags" required:"false" doc:"Comma-separated tag slugs. Multi-tag filter (PSY-309): AND by default; set tag_match=any for OR." example:"indie,punk"`
	TagMatch string `query:"tag_match" required:"false" doc:"Tag matching mode: 'all' (default, AND) or 'any' (OR)" example:"all" enum:"all,any"`
	Limit    int    `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Page size (max 100). Omit to get every label from offset on, the whole list when offset is also omitted." example:"50"`
	Offset   int    `query:"offset" required:"false" minimum:"0" doc:"Number of labels to skip" example:"0"`
	Sort     string `query:"sort" required:"false" default:"name" enum:"name,upcoming" doc:"Row order: 'name' (default) alphabetically, 'upcoming' by most upcoming shows, then by name."`
	// Opt-in because the callers that read every label print none of it.
	IncludeUpcoming bool `query:"include_upcoming" required:"false" doc:"Include upcoming_show_count and artists on every row"`
}

// ListLabelsResponse represents the response for listing labels
type ListLabelsResponse struct {
	Body struct {
		Labels []*contracts.LabelListResponse `json:"labels" doc:"List of labels, in the requested sort order"`
		Count  int                            `json:"count" doc:"Number of labels in this response"`
		Total  int64                          `json:"total" doc:"Number of labels matching the filters, across every page"`
	}
}

// ListLabelsHandler handles GET /labels
func (h *LabelHandler) ListLabelsHandler(ctx context.Context, req *ListLabelsRequest) (*ListLabelsResponse, error) {
	filters := make(map[string]interface{})

	if req.Status != "" {
		filters["status"] = req.Status
	}
	if req.City != "" {
		filters["city"] = req.City
	}
	if req.State != "" {
		filters["state"] = req.State
	}
	if tf := parseTagFilter(req.Tags, req.TagMatch); tf.HasTags() {
		filters["tag_filter"] = tf
	}

	labels, total, err := h.labelService.ListLabels(filters, contracts.LabelListPage{
		Sort:            contracts.LabelListSort(req.Sort),
		IncludeUpcoming: req.IncludeUpcoming,
		Limit:           req.Limit,
		Offset:          req.Offset,
	})
	if err != nil {
		// The error stays in the log: it can carry SQL text this anonymous route
		// must not publish.
		requestID := logger.GetRequestID(ctx)
		logger.FromContext(ctx).Error("labels_list_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to fetch labels (request_id: %s)", requestID),
		)
	}

	resp := &ListLabelsResponse{}
	resp.Body.Labels = labels
	resp.Body.Count = len(labels)
	resp.Body.Total = total

	return resp, nil
}

// ============================================================================
// Get Label
// ============================================================================

// GetLabelRequest represents the request for getting a single label
type GetLabelRequest struct {
	LabelID string `path:"label_id" doc:"Label ID or slug" example:"sub-pop"`
}

// GetLabelResponse represents the response for the get label endpoint
type GetLabelResponse struct {
	Body *contracts.LabelDetailResponse
}

// GetLabelHandler handles GET /labels/{label_id}
func (h *LabelHandler) GetLabelHandler(ctx context.Context, req *GetLabelRequest) (*GetLabelResponse, error) {
	var label *contracts.LabelDetailResponse
	var err error

	// Try to parse as numeric ID first
	if id, parseErr := strconv.ParseUint(req.LabelID, 10, 32); parseErr == nil {
		label, err = h.labelService.GetLabel(uint(id))
	} else {
		// Fall back to slug lookup
		label, err = h.labelService.GetLabelBySlug(req.LabelID)
	}

	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch label", err)
	}

	return &GetLabelResponse{Body: label}, nil
}

// ============================================================================
// Create Label
// ============================================================================

// CreateLabelRequest represents the request for creating a label
type CreateLabelRequest struct {
	Body struct {
		Name        string  `json:"name" doc:"Label name" example:"Sub Pop"`
		City        *string `json:"city,omitempty" required:"false" doc:"City" example:"Seattle"`
		State       *string `json:"state,omitempty" required:"false" doc:"State" example:"WA"`
		Country     *string `json:"country,omitempty" required:"false" doc:"Country" example:"US"`
		FoundedYear *int    `json:"founded_year,omitempty" required:"false" doc:"Year founded" example:"1988"`
		Status      string  `json:"status,omitempty" required:"false" doc:"Status (active, inactive, defunct)" example:"active"`
		Description *string `json:"description,omitempty" required:"false" doc:"Description"`
		Instagram   *string `json:"instagram,omitempty" required:"false" doc:"Instagram URL"`
		Facebook    *string `json:"facebook,omitempty" required:"false" doc:"Facebook URL"`
		Twitter     *string `json:"twitter,omitempty" required:"false" doc:"Twitter URL"`
		YouTube     *string `json:"youtube,omitempty" required:"false" doc:"YouTube URL"`
		Spotify     *string `json:"spotify,omitempty" required:"false" doc:"Spotify URL"`
		SoundCloud  *string `json:"soundcloud,omitempty" required:"false" doc:"SoundCloud URL"`
		Bandcamp    *string `json:"bandcamp,omitempty" required:"false" doc:"Bandcamp URL"`
		Website     *string `json:"website,omitempty" required:"false" doc:"Website URL"`
	}
}

// CreateLabelResponse represents the response for creating a label
type CreateLabelResponse struct {
	Body *contracts.LabelDetailResponse
}

// CreateLabelHandler handles POST /labels
func (h *LabelHandler) CreateLabelHandler(ctx context.Context, req *CreateLabelRequest) (*CreateLabelResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	if req.Body.Name == "" {
		return nil, huma.Error422UnprocessableEntity("Name is required")
	}

	// PSY-525: URL scheme validation (http/https only) for social URL fields.
	if err := shared.ValidateSocialURLs(req.Body.Instagram, req.Body.Facebook, req.Body.Twitter,
		req.Body.YouTube, req.Body.Spotify, req.Body.SoundCloud, req.Body.Bandcamp, req.Body.Website); err != nil {
		return nil, err
	}

	serviceReq := &contracts.CreateLabelRequest{
		Name:        req.Body.Name,
		City:        req.Body.City,
		State:       req.Body.State,
		Country:     req.Body.Country,
		FoundedYear: req.Body.FoundedYear,
		Status:      req.Body.Status,
		Description: req.Body.Description,
		Instagram:   req.Body.Instagram,
		Facebook:    req.Body.Facebook,
		Twitter:     req.Body.Twitter,
		YouTube:     req.Body.YouTube,
		Spotify:     req.Body.Spotify,
		SoundCloud:  req.Body.SoundCloud,
		Bandcamp:    req.Body.Bandcamp,
		Website:     req.Body.Website,
	}

	label, err := h.labelService.CreateLabel(serviceReq)
	if err != nil {
		logger.FromContext(ctx).Error("create_label_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to create label (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "create_label", "label", label.ID, nil)
		})
	}

	logger.FromContext(ctx).Info("label_created",
		"label_id", label.ID,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return &CreateLabelResponse{Body: label}, nil
}

// ============================================================================
// Update Label
// ============================================================================

// UpdateLabelRequest represents the request for updating a label
type UpdateLabelRequest struct {
	LabelID string `path:"label_id" doc:"Label ID or slug" example:"1"`
	Body    struct {
		Name        *string `json:"name,omitempty" required:"false" doc:"Label name"`
		City        *string `json:"city,omitempty" required:"false" doc:"City"`
		State       *string `json:"state,omitempty" required:"false" doc:"State"`
		Country     *string `json:"country,omitempty" required:"false" doc:"Country"`
		FoundedYear *int    `json:"founded_year,omitempty" required:"false" doc:"Year founded"`
		Status      *string `json:"status,omitempty" required:"false" doc:"Status (active, inactive, defunct)"`
		Description *string `json:"description,omitempty" required:"false" doc:"Description"`
		Instagram   *string `json:"instagram,omitempty" required:"false" doc:"Instagram URL"`
		Facebook    *string `json:"facebook,omitempty" required:"false" doc:"Facebook URL"`
		Twitter     *string `json:"twitter,omitempty" required:"false" doc:"Twitter URL"`
		YouTube     *string `json:"youtube,omitempty" required:"false" doc:"YouTube URL"`
		Spotify     *string `json:"spotify,omitempty" required:"false" doc:"Spotify URL"`
		SoundCloud  *string `json:"soundcloud,omitempty" required:"false" doc:"SoundCloud URL"`
		Bandcamp    *string `json:"bandcamp,omitempty" required:"false" doc:"Bandcamp URL"`
		Website     *string `json:"website,omitempty" required:"false" doc:"Website URL"`
		ImageURL    *string `json:"image_url,omitempty" required:"false" doc:"Label logo URL (max 2048 chars)"`
		Summary     *string `json:"summary,omitempty" required:"false" doc:"Revision summary describing the change"`

		BackCatalogueCheckedOn *string `json:"back_catalogue_checked_on,omitempty" required:"false" doc:"Day the label's back catalogue was found complete here, YYYY-MM-DD and not in the future; empty to clear. Only with it can the followed-label roundup call a record a new signing."`
	}
}

// UpdateLabelResponse represents the response for updating a label
type UpdateLabelResponse struct {
	Body *contracts.LabelDetailResponse
}

// UpdateLabelHandler handles PUT /labels/{label_id}
func (h *LabelHandler) UpdateLabelHandler(ctx context.Context, req *UpdateLabelRequest) (*UpdateLabelResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	// Resolve label ID
	labelID, err := h.resolveLabelID(req.LabelID)
	if err != nil {
		return nil, err
	}

	// Capture old values for revision diff (fire-and-forget safe)
	var oldLabel *contracts.LabelDetailResponse
	if h.revisionService != nil {
		oldLabel, _ = h.labelService.GetLabel(labelID)
	}

	if req.Body.ImageURL != nil && len(*req.Body.ImageURL) > 2048 {
		return nil, huma.Error422UnprocessableEntity("Image URL must be 2048 characters or fewer")
	}
	// PSY-525 scheme check + PSY-1675 SSRF host guard (resolves DNS; see urlguard)
	// for image_url; scheme + host anchor for the social URL fields.
	if err := shared.ValidateImageURL(ctx, req.Body.ImageURL); err != nil {
		return nil, err
	}
	if err := shared.ValidateSocialURLs(req.Body.Instagram, req.Body.Facebook, req.Body.Twitter,
		req.Body.YouTube, req.Body.Spotify, req.Body.SoundCloud, req.Body.Bandcamp, req.Body.Website); err != nil {
		return nil, err
	}
	if day := req.Body.BackCatalogueCheckedOn; day != nil && *day != "" {
		// Postgres has no year 0.
		if parsed, err := shared.ParseDate(*day); err != nil || parsed.Year() < 1 || parsed.After(time.Now()) {
			return nil, huma.Error422UnprocessableEntity("back_catalogue_checked_on must be a day as YYYY-MM-DD, not in the future, or empty")
		}
	}

	serviceReq := &contracts.UpdateLabelRequest{
		Name:        req.Body.Name,
		City:        req.Body.City,
		State:       req.Body.State,
		Country:     req.Body.Country,
		FoundedYear: req.Body.FoundedYear,
		Status:      req.Body.Status,
		Description: req.Body.Description,
		ImageURL:    req.Body.ImageURL,
		Instagram:   req.Body.Instagram,
		Facebook:    req.Body.Facebook,
		Twitter:     req.Body.Twitter,
		YouTube:     req.Body.YouTube,
		Spotify:     req.Body.Spotify,
		SoundCloud:  req.Body.SoundCloud,
		Bandcamp:    req.Body.Bandcamp,
		Website:     req.Body.Website,

		BackCatalogueCheckedOn: req.Body.BackCatalogueCheckedOn,
	}

	label, err := h.labelService.UpdateLabel(labelID, serviceReq)
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		logger.FromContext(ctx).Error("update_label_failed",
			"label_id", labelID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update label (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget) — PSY-618: edits go to entity_edit_audit_logs
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			// Only here: a revision is public, and the date is not. The contributions
			// timeline publishes no metadata of an edit.
			var metadata map[string]any
			if day := req.Body.BackCatalogueCheckedOn; day != nil {
				metadata = map[string]any{"back_catalogue_checked_on": *day}
			}
			h.auditLogService.LogEntityEdit(user.ID, "label", labelID, metadata)
		})
	}

	// Record revision (fire and forget)
	if h.revisionService != nil && oldLabel != nil {
		servicesshared.GoSafe(ctx, "record_revision", func() {
			changes := revisiondiff.Compare(oldLabel, label, revisiondiff.LabelFields)
			if len(changes) > 0 {
				summary := ""
				if req.Body.Summary != nil {
					summary = *req.Body.Summary
				}
				if err := h.revisionService.RecordRevision("label", labelID, user.ID, changes, summary); err != nil {
					logger.Default().Error("record_label_revision_failed",
						"label_id", labelID,
						"error", err.Error(),
					)
				}
			}
		})
	}

	logger.FromContext(ctx).Info("label_updated",
		"label_id", labelID,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return &UpdateLabelResponse{Body: label}, nil
}

// ============================================================================
// Delete Label
// ============================================================================

// DeleteLabelRequest represents the request for deleting a label
type DeleteLabelRequest struct {
	LabelID string `path:"label_id" doc:"Label ID" example:"1"`
}

// DeleteLabelHandler handles DELETE /labels/{label_id}
func (h *LabelHandler) DeleteLabelHandler(ctx context.Context, req *DeleteLabelRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	// Resolve label ID
	labelID, err := h.resolveLabelID(req.LabelID)
	if err != nil {
		return nil, err
	}

	err = h.labelService.DeleteLabel(labelID)
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		logger.FromContext(ctx).Error("delete_label_failed",
			"label_id", labelID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to delete label (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "delete_label", "label", labelID, nil)
		})
	}

	logger.FromContext(ctx).Info("label_deleted",
		"label_id", labelID,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	return nil, nil
}

// ============================================================================
// Label Roster (Artists)
// ============================================================================

// GetLabelRosterRequest represents the request for getting a label's artists
type GetLabelRosterRequest struct {
	LabelID string `path:"label_id" doc:"Label ID or slug" example:"sub-pop"`
	// Limit 0 (omitted) is the unpaged read: the whole roster, by name.
	Limit  int                       `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Page size (max 100). Omit for the whole roster in name order." example:"10"`
	Sort   contracts.LabelRosterSort `query:"sort" required:"false" default:"soonest" enum:"soonest,name" doc:"Order of a paged read: soonest puts artists with an upcoming show first (soonest first), then the rest by name; name is alphabetical. Without limit the roster is always in name order."`
	Offset int                       `query:"offset" required:"false" default:"0" minimum:"0" doc:"Rows to skip; only valid with limit. The paged order moves as shows are added and dates pass, so a client appending pages should drop ids it already holds." example:"0"`
}

// GetLabelRosterResponse represents the response for the label roster endpoint
type GetLabelRosterResponse struct {
	Body struct {
		Artists []*contracts.LabelArtistResponse `json:"artists" doc:"List of artists"`
		Count   int                              `json:"count" doc:"Number of artists in this response"`
		Total   int64                            `json:"total" doc:"Number of artists on the whole roster"`
		// Picked over the whole roster, so it does not depend on the page.
		PlayerArtist *contracts.LabelPlayerArtist `json:"player_artist,omitempty" doc:"The one roster artist whose stored Bandcamp page the label page plays: the soonest-playing artist with a playable Bandcamp URL, else the first such artist by name. Picked over the whole roster. Present only on a paged read's first page (limit set, offset 0), and absent when no pick was made: no playable URL was found, or the pick failed."`
	}
}

// GetLabelRosterHandler handles GET /labels/{label_id}/artists
func (h *LabelHandler) GetLabelRosterHandler(ctx context.Context, req *GetLabelRosterRequest) (*GetLabelRosterResponse, error) {
	if req.Limit == 0 && req.Offset != 0 {
		return nil, huma.Error400BadRequest("offset requires limit")
	}

	// Resolve label ID
	labelID, err := h.resolveLabelID(req.LabelID)
	if err != nil {
		return nil, err
	}

	var (
		artists []*contracts.LabelArtistResponse
		total   int64
	)
	if req.Limit == 0 {
		// The no-parameter read is the whole roster in name order, which its
		// existing callers depend on (see GetLabelRoster); every row is
		// returned, so total is the row count.
		artists, err = h.labelService.GetLabelRoster(labelID)
		total = int64(len(artists))
	} else {
		artists, total, err = h.labelService.GetLabelRosterPage(labelID, req.Sort, req.Limit, req.Offset)
	}
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch label roster", err)
	}

	resp := &GetLabelRosterResponse{}
	resp.Body.Artists = artists
	resp.Body.Count = len(artists)
	resp.Body.Total = total
	if req.Limit > 0 && req.Offset == 0 {
		resp.Body.PlayerArtist = h.labelPlayerArtist(ctx, labelID)
	}

	return resp, nil
}

// labelPlayerArtist is the roster's player pick. A failed pick costs the page
// its player, not its roster, so it logs and yields none rather than failing
// the response.
func (h *LabelHandler) labelPlayerArtist(ctx context.Context, labelID uint) *contracts.LabelPlayerArtist {
	player, err := h.labelService.GetLabelPlayerArtist(labelID)
	if err != nil {
		logger.FromContext(ctx).Warn("label_player_artist_failed",
			"label_id", labelID,
			"error", err.Error(),
		)
		return nil
	}
	return player
}

// ============================================================================
// Label Catalog (Releases)
// ============================================================================

// GetLabelCatalogRequest represents the request for getting a label's releases
//
// Omitting limit returns every release from offset on (the whole catalog when
// offset is also omitted). That path exists for callers that render the full
// list; new callers should pass limit.
type GetLabelCatalogRequest struct {
	LabelID string `path:"label_id" doc:"Label ID or slug" example:"sub-pop"`
	Limit   int    `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Page size (max 100). Omit to get every release from offset on, the whole catalog when offset is also omitted." example:"10"`
	Offset  int    `query:"offset" required:"false" minimum:"0" doc:"Number of releases to skip" example:"0"`
}

// GetLabelCatalogResponse represents the response for the label catalog endpoint
type GetLabelCatalogResponse struct {
	Body struct {
		Releases []*contracts.LabelReleaseResponse `json:"releases" doc:"Releases newest first: by release date, a year-only release as January 1 of its year, then title; releases with neither date nor year last"`
		Count    int                               `json:"count" doc:"Number of releases in this response"`
		Total    int64                             `json:"total" doc:"Number of releases on the label"`
	}
}

// GetLabelCatalogHandler handles GET /labels/{label_id}/releases
func (h *LabelHandler) GetLabelCatalogHandler(ctx context.Context, req *GetLabelCatalogRequest) (*GetLabelCatalogResponse, error) {
	// Resolve label ID
	labelID, err := h.resolveLabelID(req.LabelID)
	if err != nil {
		return nil, err
	}

	releases, total, err := h.labelService.GetLabelCatalog(labelID, contracts.LabelCatalogPage{
		Limit:  req.Limit,
		Offset: req.Offset,
	})
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		return nil, huma.Error500InternalServerError("Failed to fetch label catalog", err)
	}

	resp := &GetLabelCatalogResponse{}
	resp.Body.Releases = releases
	resp.Body.Count = len(releases)
	resp.Body.Total = total

	return resp, nil
}

// ============================================================================
// Add Artist to Label
// ============================================================================

// AddArtistToLabelRequest represents the request for linking an artist to a label
type AddArtistToLabelRequest struct {
	LabelID string `path:"label_id" doc:"Label ID or slug" example:"sub-pop"`
	Body    struct {
		ArtistID uint `json:"artist_id" doc:"Artist ID to link" example:"42"`
	}
}

// AddArtistToLabelResponse represents the response for linking an artist to a label
type AddArtistToLabelResponse struct {
	Body struct {
		Success bool `json:"success" doc:"Whether the link was created"`
	}
}

// AddArtistToLabelHandler handles POST /admin/labels/{label_id}/artists
func (h *LabelHandler) AddArtistToLabelHandler(ctx context.Context, req *AddArtistToLabelRequest) (*AddArtistToLabelResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Resolve label ID
	labelID, err := h.resolveLabelID(req.LabelID)
	if err != nil {
		return nil, err
	}

	if req.Body.ArtistID == 0 {
		return nil, huma.Error422UnprocessableEntity("artist_id is required")
	}

	err = h.labelService.AddArtistToLabel(labelID, req.Body.ArtistID, user.ID)
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		logger.FromContext(ctx).Error("add_artist_to_label_failed",
			"label_id", labelID,
			"artist_id", req.Body.ArtistID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to link artist to label (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "add_artist_to_label", "label", labelID, nil)
		})
	}

	logger.FromContext(ctx).Info("artist_added_to_label",
		"label_id", labelID,
		"artist_id", req.Body.ArtistID,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	resp := &AddArtistToLabelResponse{}
	resp.Body.Success = true
	return resp, nil
}

// ============================================================================
// Add Release to Label
// ============================================================================

// AddReleaseToLabelRequest represents the request for linking a release to a label
type AddReleaseToLabelRequest struct {
	LabelID string `path:"label_id" doc:"Label ID or slug" example:"sub-pop"`
	Body    struct {
		ReleaseID              uint    `json:"release_id" doc:"Release ID to link" example:"42"`
		CatalogNumber          *string `json:"catalog_number,omitempty" required:"false" doc:"Catalog number for this release on this label"`
		OverwriteCatalogNumber bool    `json:"overwrite_catalog_number,omitempty" required:"false" doc:"When true, overwrite an existing link's catalog_number with the supplied value (default: write-once, existing number is preserved)"`
	}
}

// AddReleaseToLabelResponse represents the response for linking a release to a label
type AddReleaseToLabelResponse struct {
	Body struct {
		Success bool `json:"success" doc:"Whether the link was created"`
	}
}

// AddReleaseToLabelHandler handles POST /admin/labels/{label_id}/releases
func (h *LabelHandler) AddReleaseToLabelHandler(ctx context.Context, req *AddReleaseToLabelRequest) (*AddReleaseToLabelResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Resolve label ID
	labelID, err := h.resolveLabelID(req.LabelID)
	if err != nil {
		return nil, err
	}

	if req.Body.ReleaseID == 0 {
		return nil, huma.Error422UnprocessableEntity("release_id is required")
	}

	err = h.labelService.AddReleaseToLabel(labelID, req.Body.ReleaseID, req.Body.CatalogNumber, req.Body.OverwriteCatalogNumber, user.ID)
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		logger.FromContext(ctx).Error("add_release_to_label_failed",
			"label_id", labelID,
			"release_id", req.Body.ReleaseID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to link release to label (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget). Record the overwrite intent + number so an
	// opt-in overwrite (which mutates an existing value) is distinguishable in
	// the trail from a first-time link or a no-op idempotent re-link.
	if h.auditLogService != nil {
		metadata := map[string]interface{}{
			"release_id":               req.Body.ReleaseID,
			"overwrite_catalog_number": req.Body.OverwriteCatalogNumber,
		}
		if req.Body.CatalogNumber != nil {
			metadata["catalog_number"] = *req.Body.CatalogNumber
		}
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "add_release_to_label", "label", labelID, metadata)
		})
	}

	logger.FromContext(ctx).Info("release_added_to_label",
		"label_id", labelID,
		"release_id", req.Body.ReleaseID,
		"admin_id", user.ID,
		"request_id", requestID,
	)

	resp := &AddReleaseToLabelResponse{}
	resp.Body.Success = true
	return resp, nil
}

// ============================================================================
// Helpers
// ============================================================================

// resolveLabelID tries to parse the ID as a number first, then falls back to slug lookup
func (h *LabelHandler) resolveLabelID(idOrSlug string) (uint, error) {
	return resolveLabelIDOrSlug(h.labelService, idOrSlug)
}

// resolveLabelIDOrSlug reads a numeric path segment as an id without checking
// it exists (the service read reports a missing label) and looks a slug up.
func resolveLabelIDOrSlug(labelService contracts.LabelServiceInterface, idOrSlug string) (uint, error) {
	if id, parseErr := strconv.ParseUint(idOrSlug, 10, 32); parseErr == nil {
		return uint(id), nil
	}

	// Fall back to slug lookup
	label, err := labelService.GetLabelBySlug(idOrSlug)
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return 0, huma.Error404NotFound("Label not found")
		}
		return 0, huma.Error500InternalServerError("Failed to fetch label", err)
	}

	return label.ID, nil
}
