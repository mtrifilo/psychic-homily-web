package community

import (
	"context"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/handlers/shared"
	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/logger"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
	servicesshared "psychic-homily-backend/internal/services/shared"
)

// EntityReportHandler handles entity report API endpoints.
type EntityReportHandler struct {
	entityReportService contracts.EntityReportServiceInterface
	auditLogService     contracts.AuditLogServiceInterface
}

// NewEntityReportHandler creates a new entity report handler.
func NewEntityReportHandler(
	entityReportService contracts.EntityReportServiceInterface,
	auditLogService contracts.AuditLogServiceInterface,
) *EntityReportHandler {
	return &EntityReportHandler{
		entityReportService: entityReportService,
		auditLogService:     auditLogService,
	}
}

// ============================================================================
// User: Report an entity — POST /{entity_type}/{entity_id}/report
// ============================================================================

// ReportEntityRequest is the Huma request for POST /{entity_type}/{entity_id}/report
type ReportEntityRequest struct {
	EntityID string `path:"entity_id" doc:"Entity ID"`
	Body     struct {
		ReportType string  `json:"report_type" doc:"Type of report"`
		Details    *string `json:"details" required:"false" doc:"Optional details about the issue"`
	}
}

// ReportEntityResponse is the Huma response for POST /{entity_type}/{entity_id}/report
type ReportEntityResponse struct {
	Body *contracts.EntityReportResponse
}

// ReportArtistHandler handles POST /artists/{entity_id}/report
func (h *EntityReportHandler) ReportArtistHandler(ctx context.Context, req *ReportEntityRequest) (*ReportEntityResponse, error) {
	return h.reportEntity(ctx, "artist", req)
}

// ReportVenueHandler handles POST /venues/{entity_id}/report
func (h *EntityReportHandler) ReportVenueHandler(ctx context.Context, req *ReportEntityRequest) (*ReportEntityResponse, error) {
	return h.reportEntity(ctx, "venue", req)
}

// ReportFestivalHandler handles POST /festivals/{entity_id}/report
func (h *EntityReportHandler) ReportFestivalHandler(ctx context.Context, req *ReportEntityRequest) (*ReportEntityResponse, error) {
	return h.reportEntity(ctx, "festival", req)
}

// ReportShowHandler handles POST /shows/{entity_id}/report
func (h *EntityReportHandler) ReportShowHandler(ctx context.Context, req *ReportEntityRequest) (*ReportEntityResponse, error) {
	return h.reportEntity(ctx, "show", req)
}

// ReportCommentHandler handles POST /comments/{entity_id}/report
func (h *EntityReportHandler) ReportCommentHandler(ctx context.Context, req *ReportEntityRequest) (*ReportEntityResponse, error) {
	return h.reportEntity(ctx, "comment", req)
}

// ReportCollectionHandler handles POST /collections/{entity_id}/report.
// PSY-357. EntityID is the collection's numeric ID (not slug) so the same
// generic reporter pipeline used for the other entity types stays uniform.
func (h *EntityReportHandler) ReportCollectionHandler(ctx context.Context, req *ReportEntityRequest) (*ReportEntityResponse, error) {
	return h.reportEntity(ctx, "collection", req)
}

// ReportReleaseHandler handles POST /releases/{entity_id}/report.
// PSY-661. EntityID is the release's numeric ID; the moderation queue
// resolves it back to a slug-based public link via resolveEntityNameAndSlug.
func (h *EntityReportHandler) ReportReleaseHandler(ctx context.Context, req *ReportEntityRequest) (*ReportEntityResponse, error) {
	return h.reportEntity(ctx, "release", req)
}

// ReportLabelHandler handles POST /labels/{entity_id}/report.
// PSY-666. EntityID is the label's numeric ID; the moderation queue
// resolves it back to a slug-based public link via resolveEntityNameAndSlug.
func (h *EntityReportHandler) ReportLabelHandler(ctx context.Context, req *ReportEntityRequest) (*ReportEntityResponse, error) {
	return h.reportEntity(ctx, "label", req)
}

// reportEntity is the shared implementation for all report endpoints.
func (h *EntityReportHandler) reportEntity(ctx context.Context, entityType string, req *ReportEntityRequest) (*ReportEntityResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	entityID, err := strconv.ParseUint(req.EntityID, 10, 64)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid entity ID")
	}

	reportType := strings.TrimSpace(req.Body.ReportType)
	if reportType == "" {
		return nil, huma.Error422UnprocessableEntity("Report type is required")
	}

	if !communitym.IsValidReportType(entityType, reportType) {
		return nil, huma.Error422UnprocessableEntity("Invalid report type '" + reportType + "' for " + entityType)
	}

	report, err := h.entityReportService.CreateEntityReport(&contracts.CreateEntityReportRequest{
		EntityType: entityType,
		EntityID:   uint(entityID),
		UserID:     user.ID,
		ReportType: reportType,
		Details:    req.Body.Details,
	})
	if err != nil {
		if mapped := shared.MapEntityReportError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("entity_report_create_failed",
			"user_id", user.ID,
			"entity_type", entityType,
			"entity_id", entityID,
			"error", err.Error(),
		)
		return nil, huma.Error500InternalServerError("Failed to create report")
	}

	// Fire-and-forget audit log
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "report_"+entityType, entityType, uint(entityID), map[string]interface{}{
				"report_id":   report.ID,
				"report_type": reportType,
			})
		})
	}

	return &ReportEntityResponse{Body: report}, nil
}

// ============================================================================
// User: Read back own report — GET /{entity_type}/{entity_id}/my-report
// ============================================================================

// GetMyEntityReportRequest is the Huma request for GET /{entity_type}/{entity_id}/my-report
type GetMyEntityReportRequest struct {
	EntityID string `path:"entity_id" doc:"Entity ID"`
}

// GetMyEntityReportResponse is the Huma response for GET /{entity_type}/{entity_id}/my-report.
// Report is nil when the caller has no pending report for the entity.
type GetMyEntityReportResponse struct {
	Body struct {
		Report *contracts.EntityReportResponse `json:"report"`
	}
}

// GetMyArtistReportHandler handles GET /artists/{entity_id}/my-report
func (h *EntityReportHandler) GetMyArtistReportHandler(ctx context.Context, req *GetMyEntityReportRequest) (*GetMyEntityReportResponse, error) {
	return h.getMyEntityReport(ctx, "artist", req)
}

// getMyEntityReport is the shared implementation for all my-report endpoints.
func (h *EntityReportHandler) getMyEntityReport(ctx context.Context, entityType string, req *GetMyEntityReportRequest) (*GetMyEntityReportResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	entityID, err := strconv.ParseUint(req.EntityID, 10, 64)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid entity ID")
	}

	report, err := h.entityReportService.GetUserPendingReport(user.ID, entityType, uint(entityID))
	if err != nil {
		logger.FromContext(ctx).Error("entity_report_get_mine_failed",
			"user_id", user.ID,
			"entity_type", entityType,
			"entity_id", entityID,
			"error", err.Error(),
		)
		return nil, huma.Error500InternalServerError("Failed to get report")
	}

	resp := &GetMyEntityReportResponse{}
	resp.Body.Report = report
	return resp, nil
}

// ============================================================================
// Admin: List Entity Reports — GET /admin/entity-reports
// ============================================================================

// AdminListEntityReportsRequest is the Huma request for GET /admin/entity-reports
type AdminListEntityReportsRequest struct {
	Status     string `query:"status" required:"false" enum:"pending,resolved,dismissed" doc:"Filter by status (pending, resolved, dismissed)"`
	EntityType string `query:"entity_type" required:"false" enum:"artist,venue,festival,show,comment,collection,release,label" doc:"Filter by entity type (artist, venue, festival, show, comment, collection, release, label)"`
	Limit      int    `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Max results (default 20, max 100)"`
	Offset     int    `query:"offset" required:"false" minimum:"0" doc:"Offset for pagination"`
}

// AdminListEntityReportsResponse is the Huma response for GET /admin/entity-reports
type AdminListEntityReportsResponse struct {
	Body struct {
		Reports []contracts.EntityReportResponse `json:"reports"`
		Total   int64                            `json:"total"`
	}
}

// AdminListEntityReportsHandler handles GET /admin/entity-reports
func (h *EntityReportHandler) AdminListEntityReportsHandler(ctx context.Context, req *AdminListEntityReportsRequest) (*AdminListEntityReportsResponse, error) {
	reports, total, err := h.entityReportService.ListEntityReports(&contracts.EntityReportFilters{
		Status:     req.Status,
		EntityType: req.EntityType,
		Limit:      req.Limit,
		Offset:     req.Offset,
	})
	if err != nil {
		logger.FromContext(ctx).Error("entity_report_list_failed", "error", err.Error())
		return nil, huma.Error500InternalServerError("Failed to list entity reports")
	}

	resp := &AdminListEntityReportsResponse{}
	resp.Body.Reports = reports
	resp.Body.Total = total
	return resp, nil
}

// ============================================================================
// Admin: Get Single Entity Report — GET /admin/entity-reports/{report_id}
// ============================================================================

// AdminGetEntityReportRequest is the Huma request for GET /admin/entity-reports/{report_id}
type AdminGetEntityReportRequest struct {
	ReportID string `path:"report_id" doc:"Report ID"`
}

// AdminGetEntityReportResponse is the Huma response for GET /admin/entity-reports/{report_id}
type AdminGetEntityReportResponse struct {
	Body *contracts.EntityReportResponse
}

// AdminGetEntityReportHandler handles GET /admin/entity-reports/{report_id}
func (h *EntityReportHandler) AdminGetEntityReportHandler(ctx context.Context, req *AdminGetEntityReportRequest) (*AdminGetEntityReportResponse, error) {
	reportID, err := strconv.ParseUint(req.ReportID, 10, 64)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid report ID")
	}

	report, err := h.entityReportService.GetEntityReport(uint(reportID))
	if err != nil {
		logger.FromContext(ctx).Error("entity_report_get_failed", "report_id", reportID, "error", err.Error())
		return nil, huma.Error500InternalServerError("Failed to get entity report")
	}
	if report == nil {
		return nil, huma.Error404NotFound("Entity report not found")
	}

	return &AdminGetEntityReportResponse{Body: report}, nil
}

// ============================================================================
// Admin: Resolve Entity Report — POST /admin/entity-reports/{report_id}/resolve
// ============================================================================

// AdminResolveEntityReportRequest is the Huma request for POST /admin/entity-reports/{report_id}/resolve
type AdminResolveEntityReportRequest struct {
	ReportID string `path:"report_id" doc:"Report ID to resolve"`
	Body     struct {
		Notes string `json:"notes" required:"false" doc:"Optional admin notes about the resolution"`
	}
}

// AdminResolveEntityReportResponse is the Huma response for POST /admin/entity-reports/{report_id}/resolve
type AdminResolveEntityReportResponse struct {
	Body *contracts.EntityReportResponse
}

// AdminResolveEntityReportHandler handles POST /admin/entity-reports/{report_id}/resolve
func (h *EntityReportHandler) AdminResolveEntityReportHandler(ctx context.Context, req *AdminResolveEntityReportRequest) (*AdminResolveEntityReportResponse, error) {
	user := middleware.GetUserFromContext(ctx)

	reportID, err := strconv.ParseUint(req.ReportID, 10, 64)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid report ID")
	}

	notes := strings.TrimSpace(req.Body.Notes)

	resolved, err := h.entityReportService.ResolveEntityReport(uint(reportID), user.ID, notes)
	if err != nil {
		if mapped := shared.MapEntityReportError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("entity_report_resolve_failed",
			"report_id", reportID,
			"admin_id", user.ID,
			"error", err.Error(),
		)
		return nil, huma.Error500InternalServerError("Failed to resolve report")
	}

	logger.FromContext(ctx).Info("entity_report_resolved",
		"report_id", reportID,
		"admin_id", user.ID,
		"entity_type", resolved.EntityType,
		"entity_id", resolved.EntityID,
	)

	// Fire-and-forget audit log
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "resolve_entity_report", resolved.EntityType, resolved.EntityID, map[string]interface{}{
				"report_id":   resolved.ID,
				"report_type": resolved.ReportType,
				"notes":       notes,
			})
		})
	}

	return &AdminResolveEntityReportResponse{Body: resolved}, nil
}

// ============================================================================
// Admin: Dismiss Entity Report — POST /admin/entity-reports/{report_id}/dismiss
// ============================================================================

// AdminDismissEntityReportRequest is the Huma request for POST /admin/entity-reports/{report_id}/dismiss
type AdminDismissEntityReportRequest struct {
	ReportID string `path:"report_id" doc:"Report ID to dismiss"`
	Body     struct {
		Notes string `json:"notes" required:"false" doc:"Optional admin notes about the dismissal"`
	}
}

// AdminDismissEntityReportResponse is the Huma response for POST /admin/entity-reports/{report_id}/dismiss
type AdminDismissEntityReportResponse struct {
	Body *contracts.EntityReportResponse
}

// AdminDismissEntityReportHandler handles POST /admin/entity-reports/{report_id}/dismiss
func (h *EntityReportHandler) AdminDismissEntityReportHandler(ctx context.Context, req *AdminDismissEntityReportRequest) (*AdminDismissEntityReportResponse, error) {
	user := middleware.GetUserFromContext(ctx)

	reportID, err := strconv.ParseUint(req.ReportID, 10, 64)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid report ID")
	}

	notes := strings.TrimSpace(req.Body.Notes)

	dismissed, err := h.entityReportService.DismissEntityReport(uint(reportID), user.ID, notes)
	if err != nil {
		if mapped := shared.MapEntityReportError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("entity_report_dismiss_failed",
			"report_id", reportID,
			"admin_id", user.ID,
			"error", err.Error(),
		)
		return nil, huma.Error500InternalServerError("Failed to dismiss report")
	}

	logger.FromContext(ctx).Info("entity_report_dismissed",
		"report_id", reportID,
		"admin_id", user.ID,
		"entity_type", dismissed.EntityType,
		"entity_id", dismissed.EntityID,
	)

	// Fire-and-forget audit log
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "dismiss_entity_report", dismissed.EntityType, dismissed.EntityID, map[string]interface{}{
				"report_id":   dismissed.ID,
				"report_type": dismissed.ReportType,
				"notes":       notes,
			})
		})
	}

	return &AdminDismissEntityReportResponse{Body: dismissed}, nil
}
