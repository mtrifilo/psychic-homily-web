package community

import (
	"context"
	"fmt"
	"net/http"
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

// CollectionHandler handles collection-related API requests
type CollectionHandler struct {
	collectionService contracts.CollectionServiceInterface
	auditLogService   contracts.AuditLogServiceInterface
	// showVisibility gates the per-entity backlinks route when the entity is a
	// show, on the rule GET /shows/{id} enforces (PSY-1939). Required; see
	// shared.ShowSubResourceVisible.
	showVisibility contracts.ShowVisibilityInterface
}

// NewCollectionHandler creates a new CollectionHandler
func NewCollectionHandler(
	collectionService contracts.CollectionServiceInterface,
	auditLogService contracts.AuditLogServiceInterface,
	showVisibility contracts.ShowVisibilityInterface,
) *CollectionHandler {
	return &CollectionHandler{
		collectionService: collectionService,
		auditLogService:   auditLogService,
		showVisibility:    showVisibility,
	}
}

// collectionItemAuditMetadata builds the metadata an ITEM audit row carries: the
// slug it was written against, and the durable id of the parent collection.
//
// entity_id on an item row is the ITEM's id and items are hard-deleted, so the
// parent id in this document is the only reference that survives the item.
//
// A ZERO IS NEVER STAMPED. The contributions timeline decides an item row by the
// recorded parent id, falls back to the recorded slug only when the key is
// ABSENT, and matches no collection for id 0, so a row carrying
// `"collection_id": 0` passes none of the three arms and is withheld from
// everyone including its own author on a public collection. Callers take the id
// from the service that authorised the write, which loaded the parent row to
// authorise it, so a successful write always has a real one; the guard below is
// what keeps the sentinel out if that ever stops being true.
func collectionItemAuditMetadata(slug string, collectionID uint) map[string]interface{} {
	metadata := map[string]interface{}{"slug": slug}
	if collectionID != 0 {
		metadata["collection_id"] = collectionID
	}
	return metadata
}

// ============================================================================
// List Collections
// ============================================================================

// ListCollectionsHandlerRequest represents the request for listing collections
type ListCollectionsHandlerRequest struct {
	EntityType string `query:"entity_type" required:"false" enum:"artist,release,label,show,venue,festival" doc:"Filter by entity type (artist, release, label, show, venue, festival)"`
	Featured   int    `query:"featured" required:"false" doc:"Filter featured collections (1=featured only)" example:"0"`
	// PSY-355: search now matches across title, description, item notes, and
	// tag names/aliases (case-insensitive ILIKE substring). Empty / whitespace
	// queries short-circuit before hitting the DB. Title-tier matches rank
	// above body-tier matches when the default sort is in effect.
	Search string `query:"search" required:"false" maxLength:"200" doc:"Search across collection title, description, item notes, and tag names/aliases (case-insensitive substring)"`
	// PSY-352: sort=popular orders by HN gravity (likes / age^1.8), sort=recent
	// by creation. Empty or omitted defaults to updated_at DESC.
	Sort string `query:"sort" required:"false" doc:"Sort order: 'popular' for HN-gravity ranking, 'recent' for newest created first. Defaults to recently-updated." enum:"popular,recent"`
	// PSY-354: filter the listing to collections tagged with the given slug.
	// Single-tag for the MVP — multi-tag intersection is out of scope.
	Tag    string `query:"tag" required:"false" doc:"Filter to collections tagged with this slug" example:"phoenix"`
	Limit  int    `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Max results (default 20)" example:"20"`
	Offset int    `query:"offset" required:"false" minimum:"0" doc:"Offset for pagination" example:"0"`
}

// ListCollectionsHandlerResponse represents the response for listing collections
type ListCollectionsHandlerResponse struct {
	Body struct {
		Collections []*contracts.CollectionListResponse `json:"collections" doc:"List of collections"`
		Total       int64                               `json:"total" doc:"Total number of matching collections"`
	}
}

// ListCollectionsHandler handles GET /collections
func (h *CollectionHandler) ListCollectionsHandler(ctx context.Context, req *ListCollectionsHandlerRequest) (*ListCollectionsHandlerResponse, error) {
	// Validate sort. Empty (default) is always allowed; explicit values must
	// be in the recognized set so unknown sorts produce a clean 400 rather
	// than silently falling back to the default. PSY-352.
	switch req.Sort {
	case contracts.CollectionSortDefault, contracts.CollectionSortPopular, contracts.CollectionSortRecent:
	default:
		return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("Unsupported sort value: %q", req.Sort))
	}

	// PSY-355: empty / whitespace-only search short-circuits at the boundary
	// so it never reaches the DB OR clause. Mirrors PSY-520's SearchShows
	// pattern. The service layer trims defensively too in case it's called
	// directly from tests or future internal callers.
	search := strings.TrimSpace(req.Search)

	filters := contracts.CollectionFilters{
		Search:     search,
		EntityType: req.EntityType,
		PublicOnly: true, // Public endpoint always filters to public
		Sort:       req.Sort,
		Tag:        req.Tag, // PSY-354
	}

	if req.Featured == 1 {
		filters.Featured = true
	}

	// If viewer is authenticated, don't restrict to public only for their own collections
	user := middleware.GetUserFromContext(ctx)
	if user != nil {
		// PSY-352: viewer ID is passed into filters so the list can populate
		// `user_likes_this` per row without an N+1.
		filters.ViewerID = user.ID
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}

	collections, total, err := h.collectionService.ListCollections(filters, limit, req.Offset)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to fetch collections", err)
	}

	resp := &ListCollectionsHandlerResponse{}
	resp.Body.Collections = collections
	resp.Body.Total = total

	return resp, nil
}

// ============================================================================
// Get Collection
// ============================================================================

// GetCollectionHandlerRequest represents the request for getting a single collection
type GetCollectionHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug or numeric ID" example:"my-favorite-artists"`
}

// GetCollectionHandlerResponse represents the response for the get collection endpoint
type GetCollectionHandlerResponse struct {
	Body *contracts.CollectionDetailResponse
}

// GetCollectionHandler handles GET /collections/{slug} - returns a single
// collection by slug or numeric ID
func (h *CollectionHandler) GetCollectionHandler(ctx context.Context, req *GetCollectionHandlerRequest) (*GetCollectionHandlerResponse, error) {
	var viewerID uint
	user := middleware.GetUserFromContext(ctx)
	if user != nil {
		viewerID = user.ID
	}

	// Try to parse as numeric ID first (PSY-940), matching the other entity
	// GET handlers; fall back to slug lookup.
	var collection *contracts.CollectionDetailResponse
	var err error
	if id, parseErr := strconv.ParseUint(req.Slug, 10, 32); parseErr == nil {
		collection, err = h.collectionService.GetByID(uint(id), viewerID)
	} else {
		collection, err = h.collectionService.GetBySlug(req.Slug, viewerID)
	}
	if err != nil {
		return nil, shared.MapCollectionError(err)
	}

	return &GetCollectionHandlerResponse{Body: collection}, nil
}

// ============================================================================
// Get Collection Stats
// ============================================================================

// GetCollectionStatsHandlerRequest represents the request for getting collection stats
type GetCollectionStatsHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
}

// GetCollectionStatsHandlerResponse represents the response for the collection stats endpoint
type GetCollectionStatsHandlerResponse struct {
	Body *contracts.CollectionStatsResponse
}

// GetCollectionStatsHandler handles GET /collections/{slug}/stats
func (h *CollectionHandler) GetCollectionStatsHandler(ctx context.Context, req *GetCollectionStatsHandlerRequest) (*GetCollectionStatsHandlerResponse, error) {
	// The viewer is optional-auth here, so an anonymous caller passes 0 and gets
	// the public answer.
	var viewerID uint
	if user := middleware.GetUserFromContext(ctx); user != nil {
		viewerID = user.ID
	}
	stats, err := h.collectionService.GetStats(req.Slug, viewerID)
	if err != nil {
		return nil, shared.MapCollectionError(err)
	}

	return &GetCollectionStatsHandlerResponse{Body: stats}, nil
}

// ============================================================================
// Create Collection
// ============================================================================

// CreateCollectionHandlerRequest represents the request for creating a collection
type CreateCollectionHandlerRequest struct {
	Body struct {
		Title         string  `json:"title" doc:"Collection title" example:"Phoenix Indie Shows"`
		Description   *string `json:"description,omitempty" required:"false" doc:"Collection description"`
		Collaborative bool    `json:"collaborative,omitempty" required:"false" doc:"Whether other users can add items"`
		CoverImageURL *string `json:"cover_image_url,omitempty" required:"false" doc:"Cover image URL"`
		IsPublic      bool    `json:"is_public,omitempty" required:"false" doc:"Whether the collection is publicly visible"`
		DisplayMode   *string `json:"display_mode,omitempty" required:"false" doc:"Display mode: 'ranked' (numbered, drag-to-reorder) or 'unranked' (flat list, default)" enum:"ranked,unranked"`
	}
}

// CreateCollectionHandlerResponse represents the response for creating a collection
type CreateCollectionHandlerResponse struct {
	Body *contracts.CollectionDetailResponse
}

// CreateCollectionHandler handles POST /collections
func (h *CollectionHandler) CreateCollectionHandler(ctx context.Context, req *CreateCollectionHandlerRequest) (*CreateCollectionHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if req.Body.Title == "" {
		return nil, huma.Error422UnprocessableEntity("Title is required")
	}

	// PSY-747: reject non-http/https cover image URLs (e.g. javascript:, data:)
	// and cap length.
	if err := shared.ValidateURLField(ctx, "cover_image_url", req.Body.CoverImageURL); err != nil {
		return nil, err
	}

	serviceReq := &contracts.CreateCollectionRequest{
		Title:         req.Body.Title,
		Description:   req.Body.Description,
		Collaborative: req.Body.Collaborative,
		CoverImageURL: req.Body.CoverImageURL,
		IsPublic:      req.Body.IsPublic,
		DisplayMode:   req.Body.DisplayMode,
	}

	collection, err := h.collectionService.CreateCollection(user.ID, serviceReq)
	if err != nil {
		mappedErr := shared.MapCollectionError(err)
		if mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("create_collection_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to create collection (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "create_collection", "collection", collection.ID, nil)
		})
	}

	return &CreateCollectionHandlerResponse{Body: collection}, nil
}

// ============================================================================
// Update Collection
// ============================================================================

// UpdateCollectionHandlerRequest represents the request for updating a collection
type UpdateCollectionHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
	Body struct {
		Title         *string `json:"title,omitempty" required:"false" doc:"Collection title"`
		Description   *string `json:"description,omitempty" required:"false" doc:"Collection description"`
		Collaborative *bool   `json:"collaborative,omitempty" required:"false" doc:"Whether other users can add items"`
		CoverImageURL *string `json:"cover_image_url,omitempty" required:"false" doc:"Cover image URL"`
		IsPublic      *bool   `json:"is_public,omitempty" required:"false" doc:"Whether the collection is publicly visible"`
		DisplayMode   *string `json:"display_mode,omitempty" required:"false" doc:"Display mode: 'ranked' (numbered, drag-to-reorder) or 'unranked' (flat list)" enum:"ranked,unranked"`
	}
}

// UpdateCollectionHandlerResponse represents the response for updating a collection
//
// Status carries 204 for the one case that has no body: a write that landed on a
// collection the caller may not read back. See UpdateCollectionHandler.
type UpdateCollectionHandlerResponse struct {
	Status int
	Body   *contracts.CollectionDetailResponse
}

// UpdateCollectionHandler handles PUT /collections/{slug}
func (h *CollectionHandler) UpdateCollectionHandler(ctx context.Context, req *UpdateCollectionHandlerRequest) (*UpdateCollectionHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// PSY-747: reject non-http/https cover image URLs (e.g. javascript:, data:)
	// and cap length.
	if err := shared.ValidateURLField(ctx, "cover_image_url", req.Body.CoverImageURL); err != nil {
		return nil, err
	}

	serviceReq := &contracts.UpdateCollectionRequest{
		Title:         req.Body.Title,
		Description:   req.Body.Description,
		Collaborative: req.Body.Collaborative,
		CoverImageURL: req.Body.CoverImageURL,
		IsPublic:      req.Body.IsPublic,
		DisplayMode:   req.Body.DisplayMode,
	}

	collection, updated, err := h.collectionService.UpdateCollection(req.Slug, user.ID, user.IsAdmin, serviceReq)
	if err != nil {
		collErr := shared.MapCollectionError(err)
		if collErr != nil {
			return nil, collErr
		}
		logger.FromContext(ctx).Error("update_collection_failed",
			"slug", req.Slug,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update collection (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget). Stamped with the id the service resolved from
	// the row it authorised the write against, which is the only id available on
	// the 204 path.
	//
	// A visibility change by somebody other than the creator is a moderation
	// decision, which profiles leave out, so it has an action of its own. One row
	// per request, also when other fields changed with it.
	action := "update_collection"
	var metadata map[string]interface{}
	if updated.VisibilityModerated {
		action = "moderate_collection_visibility"
		metadata = map[string]interface{}{"is_public": req.Body.IsPublic}
	}
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, action, "collection", updated.ID, metadata)
		})
	}

	// 204 WHEN THE WRITE LANDED AND THERE IS NOTHING THE CALLER MAY READ.
	// Returning the read's 404 would report a successful write as a failure and
	// invite a retry of an update that already applied; 204 says committed, no
	// body.
	//
	// The service decides this on the WRITE, not on the caller. An admin whose
	// update does not flip is_public is the case the moderation exception needs
	// (the remedy is a write power, not a read one), and a caller whose
	// collection stops being readable to them between the write and the read
	// reaches it on the same terms. A request that updates nothing is not a write
	// and still gets the refusal.
	//
	// The refusal itself is NOT softened by this: the collection is still
	// unreadable, and no field of it appears in a 204. A caller who RENAMES a
	// collection on this path therefore does not learn the regenerated slug,
	// because the slug is a field of a collection they may not read.
	if collection == nil {
		return &UpdateCollectionHandlerResponse{Status: http.StatusNoContent}, nil
	}

	return &UpdateCollectionHandlerResponse{Status: http.StatusOK, Body: collection}, nil
}

// ============================================================================
// Delete Collection
// ============================================================================

// DeleteCollectionHandlerRequest represents the request for deleting a collection
type DeleteCollectionHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
}

// DeleteCollectionHandler handles DELETE /collections/{slug}
func (h *CollectionHandler) DeleteCollectionHandler(ctx context.Context, req *DeleteCollectionHandlerRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// The service hands back the collection's id, which is the only place it can
	// come from here: the row is gone once DeleteCollection commits.
	collectionID, err := h.collectionService.DeleteCollection(req.Slug, user.ID, user.IsAdmin)
	if err != nil {
		mappedErr := shared.MapCollectionError(err)
		if mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("delete_collection_failed",
			"slug", req.Slug,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to delete collection (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "delete_collection", "collection", collectionID, map[string]interface{}{"slug": req.Slug})
		})
	}

	return nil, nil
}

// ============================================================================
// Add Item
// ============================================================================

// AddItemHandlerRequest represents the request for adding an item to a collection
type AddItemHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
	Body struct {
		EntityType string  `json:"entity_type" doc:"Entity type (artist, release, label, show, venue, festival)" example:"artist"`
		EntityID   uint    `json:"entity_id" doc:"Entity ID" example:"42"`
		Notes      *string `json:"notes,omitempty" required:"false" doc:"Optional notes about this item"`
	}
}

// AddItemHandlerResponse represents the response for adding an item
type AddItemHandlerResponse struct {
	Body *contracts.CollectionItemResponse
}

// AddItemHandler handles POST /collections/{slug}/items
func (h *CollectionHandler) AddItemHandler(ctx context.Context, req *AddItemHandlerRequest) (*AddItemHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if req.Body.EntityType == "" {
		return nil, huma.Error422UnprocessableEntity("Entity type is required")
	}
	if req.Body.EntityID == 0 {
		return nil, huma.Error422UnprocessableEntity("Entity ID is required")
	}

	serviceReq := &contracts.AddCollectionItemRequest{
		EntityType: req.Body.EntityType,
		EntityID:   req.Body.EntityID,
		Notes:      req.Body.Notes,
	}

	item, collectionID, err := h.collectionService.AddItem(req.Slug, user.ID, serviceReq)
	if err != nil {
		mappedErr := shared.MapCollectionError(err)
		if mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("add_collection_item_failed",
			"slug", req.Slug,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to add item to collection (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget). collection_id is the DURABLE parent
	// reference: entity_id on this row is the ITEM's id, and items are
	// hard-deleted, so nothing else on the row survives to decide it against
	// once the item is gone. The id comes from the service that authorised the
	// write, so a successful write always has one.
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			metadata := collectionItemAuditMetadata(req.Slug, collectionID)
			metadata["entity_type"] = req.Body.EntityType
			metadata["entity_id"] = req.Body.EntityID
			h.auditLogService.LogAction(user.ID, "add_collection_item", "collection", item.ID, metadata)
		})
	}

	return &AddItemHandlerResponse{Body: item}, nil
}

// ============================================================================
// Bulk Add Items (PSY-823)
// ============================================================================

// BulkAddItemRow is one entry in a BulkAddItemsHandlerRequest. Mirrors the
// single-add wire format so callers only learn one item shape.
type BulkAddItemRow struct {
	EntityType string  `json:"entity_type" doc:"Entity type (artist, release, label, show, venue, festival)" example:"artist"`
	EntityID   uint    `json:"entity_id" doc:"Entity ID" example:"42"`
	Notes      *string `json:"notes,omitempty" required:"false" doc:"Optional notes about this item"`
}

// BulkAddItemsHandlerRequest is the body for POST /collections/{slug}/items/bulk.
type BulkAddItemsHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
	Body struct {
		Items []BulkAddItemRow `json:"items" doc:"Items to add. Capped at MaxBulkAddCollectionItems."`
	}
}

// BulkAddItemsHandlerResponse carries the partial-success result: rows that
// committed inside the single transaction plus per-row errors that did not.
type BulkAddItemsHandlerResponse struct {
	Body *contracts.BulkAddCollectionItemsResponse
}

// BulkAddItemsHandler handles POST /collections/{slug}/items/bulk. Emits a
// single audit-log entry per invocation (not per row) so curator activity
// feeds stay readable at N=200. PSY-823.
func (h *CollectionHandler) BulkAddItemsHandler(ctx context.Context, req *BulkAddItemsHandlerRequest) (*BulkAddItemsHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	items := make([]contracts.AddCollectionItemRequest, len(req.Body.Items))
	for i, row := range req.Body.Items {
		items[i] = contracts.AddCollectionItemRequest{
			EntityType: row.EntityType,
			EntityID:   row.EntityID,
			Notes:      row.Notes,
		}
	}
	serviceReq := &contracts.BulkAddCollectionItemsRequest{Items: items}

	resp, collectionID, err := h.collectionService.BulkAddItems(req.Slug, user.ID, serviceReq)
	if err != nil {
		mappedErr := shared.MapCollectionError(err)
		if mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("bulk_add_collection_items_failed",
			"slug", req.Slug,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to bulk-add items to collection (request_id: %s)", requestID),
		)
	}

	// One audit-log event per batch (fire-and-forget). Surface the committed
	// count + rejected count so audit consumers can spot abuse without
	// expanding each row.
	if h.auditLogService != nil && (len(resp.Added) > 0 || len(resp.Errors) > 0) {
		addedCount := len(resp.Added)
		errorCount := len(resp.Errors)
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "bulk_add_collection_items", "collection", collectionID, map[string]interface{}{
				"slug":           req.Slug,
				"added_count":    addedCount,
				"rejected_count": errorCount,
			})
		})
	}

	return &BulkAddItemsHandlerResponse{Body: resp}, nil
}

// ============================================================================
// Update Item
// ============================================================================

// UpdateItemHandlerRequest represents the request for updating an item in a collection
type UpdateItemHandlerRequest struct {
	Slug   string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
	ItemID string `path:"item_id" doc:"Collection item ID" example:"1"`
	Body   struct {
		Notes *string `json:"notes" required:"false" doc:"Notes about this item"`
	}
}

// UpdateItemHandlerResponse represents the response for updating an item
type UpdateItemHandlerResponse struct {
	Body *contracts.CollectionItemResponse
}

// UpdateItemHandler handles PATCH /collections/{slug}/items/{item_id}
func (h *CollectionHandler) UpdateItemHandler(ctx context.Context, req *UpdateItemHandlerRequest) (*UpdateItemHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	itemID, err := strconv.ParseUint(req.ItemID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid item ID")
	}

	serviceReq := &contracts.UpdateCollectionItemRequest{
		Notes: req.Body.Notes,
	}

	item, collectionID, err := h.collectionService.UpdateItem(req.Slug, uint(itemID), user.ID, user.IsAdmin, serviceReq)
	if err != nil {
		mappedErr := shared.MapCollectionError(err)
		if mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("update_collection_item_failed",
			"slug", req.Slug,
			"item_id", itemID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update collection item (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget). collection_id is the durable parent
	// reference; see the add path.
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "update_collection_item", "collection", item.ID,
				collectionItemAuditMetadata(req.Slug, collectionID))
		})
	}

	return &UpdateItemHandlerResponse{Body: item}, nil
}

// ============================================================================
// Remove Item
// ============================================================================

// RemoveItemHandlerRequest represents the request for removing an item from a collection
type RemoveItemHandlerRequest struct {
	Slug   string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
	ItemID string `path:"item_id" doc:"Collection item ID" example:"1"`
}

// RemoveItemHandler handles DELETE /collections/{slug}/items/{item_id}
func (h *CollectionHandler) RemoveItemHandler(ctx context.Context, req *RemoveItemHandlerRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	itemID, err := strconv.ParseUint(req.ItemID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid item ID")
	}

	collectionID, err := h.collectionService.RemoveItem(req.Slug, uint(itemID), user.ID, user.IsAdmin)
	if err != nil {
		mappedErr := shared.MapCollectionError(err)
		if mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("remove_collection_item_failed",
			"slug", req.Slug,
			"item_id", itemID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to remove item from collection (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget). collection_id is the DURABLE parent
	// reference: entity_id on this row is the item's id and the item has just
	// been hard-deleted, so nothing else on the row survives to decide it
	// against. The service that removed the item hands the parent back, so this
	// row always carries one.
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "remove_collection_item", "collection", uint(itemID),
				collectionItemAuditMetadata(req.Slug, collectionID))
		})
	}

	return nil, nil
}

// ============================================================================
// Reorder Items
// ============================================================================

// ReorderItemsHandlerRequest represents the request for reordering collection items
type ReorderItemsHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
	Body struct {
		Items []contracts.ReorderItem `json:"items" doc:"Items with new positions"`
	}
}

// ReorderItemsHandler handles PUT /collections/{slug}/items/reorder
func (h *CollectionHandler) ReorderItemsHandler(ctx context.Context, req *ReorderItemsHandlerRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	serviceReq := &contracts.ReorderCollectionItemsRequest{
		Items: req.Body.Items,
	}

	err := h.collectionService.ReorderItems(req.Slug, user.ID, serviceReq)
	if err != nil {
		mappedErr := shared.MapCollectionError(err)
		if mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("reorder_collection_items_failed",
			"slug", req.Slug,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to reorder items (request_id: %s)", requestID),
		)
	}

	return nil, nil
}

// ============================================================================
// Subscribe / Unsubscribe
// ============================================================================

// SubscribeHandlerRequest represents the request for subscribing to a collection
type SubscribeHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
}

// SubscribeHandler handles POST /collections/{slug}/subscribe
func (h *CollectionHandler) SubscribeHandler(ctx context.Context, req *SubscribeHandlerRequest) (*struct{}, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	err := h.collectionService.Subscribe(req.Slug, user.ID)
	if err != nil {
		return nil, shared.MapCollectionError(err)
	}

	return nil, nil
}

// UnsubscribeHandlerRequest represents the request for unsubscribing from a collection
type UnsubscribeHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
}

// UnsubscribeHandler handles DELETE /collections/{slug}/subscribe
func (h *CollectionHandler) UnsubscribeHandler(ctx context.Context, req *UnsubscribeHandlerRequest) (*struct{}, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	err := h.collectionService.Unsubscribe(req.Slug, user.ID)
	if err != nil {
		return nil, shared.MapCollectionError(err)
	}

	return nil, nil
}

// ============================================================================
// Set Featured
// ============================================================================

// SetFeaturedHandlerRequest represents the request for setting a collection's featured status
type SetFeaturedHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
	Body struct {
		Featured bool `json:"featured" doc:"Whether the collection should be featured"`
	}
}

// SetFeaturedHandler handles PUT /collections/{slug}/feature
func (h *CollectionHandler) SetFeaturedHandler(ctx context.Context, req *SetFeaturedHandlerRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)

	// rc.Admin already enforces auth + IsAdmin, so user is non-nil here; the
	// actor ID is recorded as featured_by / unfeatured_by on the run (PSY-1500).
	var actorID uint
	if user != nil {
		actorID = user.ID
	}

	collectionID, err := h.collectionService.SetFeatured(req.Slug, req.Body.Featured, actorID)
	if err != nil {
		mappedErr := shared.MapCollectionError(err)
		if mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("set_collection_featured_failed",
			"slug", req.Slug,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update featured status (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget). entity_id is the durable identity rather than
	// a mutable slug, and it comes from the service that applied the flip.
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "set_collection_featured", "collection", collectionID, map[string]interface{}{
				"slug":     req.Slug,
				"featured": req.Body.Featured,
			})
		})
	}

	return nil, nil
}

// ============================================================================
// Get User Collections
// ============================================================================

// GetUserCollectionsHandlerRequest represents the request for getting the authenticated user's collections
type GetUserCollectionsHandlerRequest struct {
	// PSY-580: search across title, description, item notes, and tag
	// names/aliases — same field expansion as the public browse listing
	// (PSY-355). Empty / whitespace disables the predicate.
	Search string `query:"search" required:"false" maxLength:"200" doc:"Search across collection title, description, item notes, and tag names/aliases (case-insensitive substring)"`
	Limit  int    `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Max results (default 20)" example:"20"`
	Offset int    `query:"offset" required:"false" minimum:"0" doc:"Offset for pagination" example:"0"`
}

// GetUserCollectionsHandlerResponse represents the response for the user collections endpoint
type GetUserCollectionsHandlerResponse struct {
	Body struct {
		Collections []*contracts.CollectionListResponse `json:"collections" doc:"List of user's collections"`
		Total       int64                               `json:"total" doc:"Total number of collections"`
	}
}

// GetUserCollectionsHandler handles GET /auth/collections
func (h *CollectionHandler) GetUserCollectionsHandler(ctx context.Context, req *GetUserCollectionsHandlerRequest) (*GetUserCollectionsHandlerResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}

	// PSY-580: trim whitespace at the boundary so an all-spaces query never
	// reaches the SQL layer. Mirrors the public ListCollectionsHandler
	// short-circuit (PSY-520 + PSY-355 convention).
	search := strings.TrimSpace(req.Search)

	collections, total, err := h.collectionService.GetUserCollections(user.ID, search, limit, req.Offset)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to fetch collections", err)
	}

	resp := &GetUserCollectionsHandlerResponse{}
	resp.Body.Collections = collections
	resp.Body.Total = total

	return resp, nil
}

// ============================================================================
// Get User Collections Containing Entity (PSY-359)
// ============================================================================

// GetUserCollectionsContainingHandlerRequest is the query for the
// "which of MY collections already contain this entity?" lookup that backs
// the multi-select Add-to-Collection popover.
type GetUserCollectionsContainingHandlerRequest struct {
	EntityType string `query:"entity_type" required:"true" enum:"artist,release,label,show,venue,festival" doc:"Entity type (artist, release, label, show, venue, festival)" example:"artist"`
	EntityID   uint   `query:"entity_id" required:"true" doc:"Entity ID" example:"42"`
}

// GetUserCollectionsContainingHandlerResponse returns the user's collections
// (within their own + subscribed-to set) that already contain the entity, each
// paired with the collection_item id so the popover can both pre-check the row
// AND remove the entity by item id (PSY-829). Empty array — not null — when no
// match.
type GetUserCollectionsContainingHandlerResponse struct {
	Body struct {
		Items []contracts.ContainingCollectionItem `json:"items" doc:"The user's collections that already contain the entity, each with the collection_item id"`
	}
}

// GetUserCollectionsContainingHandler handles
// GET /auth/collections/contains?entity_type=&entity_id=
//
// Pre-checks the popover so users see which of their own collections already
// contain the entity in a single round-trip (no N+1 across cards).
func (h *CollectionHandler) GetUserCollectionsContainingHandler(ctx context.Context, req *GetUserCollectionsContainingHandlerRequest) (*GetUserCollectionsContainingHandlerResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if !communitym.IsValidCollectionEntityType(req.EntityType) {
		return nil, huma.Error422UnprocessableEntity("Invalid entity type")
	}
	if req.EntityID == 0 {
		return nil, huma.Error400BadRequest("entity_id must be > 0")
	}

	items, err := h.collectionService.GetUserCollectionsContainingEntity(user.ID, req.EntityType, req.EntityID)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to look up containing collections", err)
	}

	resp := &GetUserCollectionsContainingHandlerResponse{}
	resp.Body.Items = items
	return resp, nil
}

// ============================================================================
// Get Entity Collections
// ============================================================================

// GetEntityCollectionsHandlerRequest represents the request for getting collections containing an entity
type GetEntityCollectionsHandlerRequest struct {
	EntityType string `path:"entity_type" enum:"artist,release,label,show,venue,festival" doc:"Entity type (artist, release, label, show, venue, festival)" example:"artist"`
	EntityID   string `path:"entity_id" doc:"Entity ID" example:"42"`
	Limit      int    `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Max results (default 10)" example:"10"`
}

// GetEntityCollectionsHandlerResponse represents the response for entity collections
type GetEntityCollectionsHandlerResponse struct {
	Body struct {
		Collections []*contracts.CollectionListResponse `json:"collections" doc:"List of collections containing this entity"`
	}
}

// GetEntityCollectionsHandler handles GET /collections/entity/{entity_type}/{entity_id}
func (h *CollectionHandler) GetEntityCollectionsHandler(ctx context.Context, req *GetEntityCollectionsHandlerRequest) (*GetEntityCollectionsHandlerResponse, error) {
	entityID, err := strconv.ParseUint(req.EntityID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid entity ID")
	}

	// The MODEL's enumeration, not a hand-copied literal. AllCollectionEntityTypes'
	// own doc comment says anything reasoning about the set must iterate it rather
	// than re-list the constants, and a second copy here would be one more place a
	// seventh type has to be remembered.
	if !communitym.IsValidCollectionEntityType(req.EntityType) {
		return nil, huma.Error422UnprocessableEntity("Invalid entity type")
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 10
	}

	// Which collections an entity sits in is that entity's own sub-resource,
	// reached by the id its detail route refuses, so it answers to the same viewer
	// rule. An entity type with no registered rule is refused
	// rather than waved through, so this route's safety does not rest on the check
	// above having the same members as the registry — the gate refuses anything
	// the registry has not dispositioned, whatever reaches it.
	//
	// The EMPTY LIST, not a 404: an entity in no collections already answers
	// that way and the two must be indistinguishable.
	if !shared.EntitySubResourceVisible(h.showVisibility, req.EntityType, uint(entityID), middleware.GetShowViewerFromContext(ctx)) {
		resp := &GetEntityCollectionsHandlerResponse{}
		resp.Body.Collections = []*contracts.CollectionListResponse{}
		return resp, nil
	}

	// PSY-583: surface the viewer's own private collections so a creator
	// sees their own private collections in the entity backlinks block.
	// Anonymous viewers and non-owners continue to see only public ones.
	var viewerID uint
	if user := middleware.GetUserFromContext(ctx); user != nil {
		viewerID = user.ID
	}

	collections, err := h.collectionService.GetEntityCollections(req.EntityType, uint(entityID), viewerID, limit)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to fetch entity collections", err)
	}

	resp := &GetEntityCollectionsHandlerResponse{}
	resp.Body.Collections = collections

	return resp, nil
}

// ============================================================================
// Get User Public Collections
// ============================================================================

// GetUserPublicCollectionsHandlerRequest represents the request for getting a user's public collections
type GetUserPublicCollectionsHandlerRequest struct {
	Username string `path:"username" doc:"Username" example:"johndoe"`
	Limit    int    `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Max results (default 20)" example:"20"`
	Offset   int    `query:"offset" required:"false" minimum:"0" doc:"Offset for pagination" example:"0"`
}

// GetUserPublicCollectionsHandlerResponse represents the response for user public collections
type GetUserPublicCollectionsHandlerResponse struct {
	Body struct {
		Collections []*contracts.CollectionListResponse `json:"collections" doc:"List of user's public collections"`
		Total       int64                               `json:"total" doc:"Total number of public collections"`
	}
}

// GetUserPublicCollectionsHandler handles GET /users/{username}/collections
func (h *CollectionHandler) GetUserPublicCollectionsHandler(ctx context.Context, req *GetUserPublicCollectionsHandlerRequest) (*GetUserPublicCollectionsHandlerResponse, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}

	collections, total, err := h.collectionService.GetUserPublicCollectionsByUsername(req.Username, middleware.GetShowViewerFromContext(ctx), limit, req.Offset)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to fetch user collections", err)
	}

	resp := &GetUserPublicCollectionsHandlerResponse{}
	resp.Body.Collections = collections
	resp.Body.Total = total

	return resp, nil
}

// ============================================================================
// Clone Collection (PSY-351)
// ============================================================================

// CloneCollectionHandlerRequest represents the request for cloning a collection.
// No body required — the source slug is in the path. The clone is owned
// by the authenticated caller.
type CloneCollectionHandlerRequest struct {
	Slug string `path:"slug" doc:"Source collection slug to clone" example:"my-favorite-artists"`
}

// CloneCollectionHandlerResponse returns the newly created cloned collection.
type CloneCollectionHandlerResponse struct {
	Body *contracts.CollectionDetailResponse
}

// CloneCollectionHandler handles POST /collections/{slug}/clone.
//
// Cloning is open to any authenticated user (no trust-tier gate). Source
// must be public OR owned by the caller — the same visibility rule as
// GetBySlug. Items are copied with notes + positions preserved; the
// new collection's items are attributed to the cloner.
func (h *CollectionHandler) CloneCollectionHandler(ctx context.Context, req *CloneCollectionHandlerRequest) (*CloneCollectionHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	clone, err := h.collectionService.CloneCollection(req.Slug, user.ID)
	if err != nil {
		if mappedErr := shared.MapCollectionError(err); mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("clone_collection_failed",
			"slug", req.Slug,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to clone collection (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget). The audit feed renders this as
	// "collection_cloned" via mapActionToEventType in admin/stats.go.
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "clone_collection", "collection", clone.ID, map[string]interface{}{
				"source_slug": req.Slug,
				"source_id":   clone.ForkedFromCollectionID,
			})
		})
	}

	return &CloneCollectionHandlerResponse{Body: clone}, nil
}

// ============================================================================
// Add / Remove Collection Tags (PSY-354)
// ============================================================================

// AddCollectionTagHandlerRequest is POST /collections/{slug}/tags. Mirrors
// AddTagToEntity on entities — accept tag_id OR tag_name. Free-form
// tag_name routes through the polymorphic tag service's
// alias-resolve-or-create path; the trust-tier gate on inline creation is
// inherited (new_user can apply existing tags but cannot create new ones).
type AddCollectionTagHandlerRequest struct {
	Slug string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
	Body struct {
		TagID    uint   `json:"tag_id,omitempty" required:"false" doc:"Existing tag ID (provide tag_id OR tag_name)"`
		TagName  string `json:"tag_name,omitempty" required:"false" doc:"Tag name with alias resolution; creates the tag inline when not found"`
		Category string `json:"category,omitempty" required:"false" doc:"Tag category for inline creation (genre, locale, other, crew; default: other). Creating a crew tag requires admin; applying an existing crew tag does not."`
	}
}

// AddCollectionTagHandlerResponse returns the post-mutation tag list so the
// frontend can update the chip row in one round-trip.
type AddCollectionTagHandlerResponse struct {
	Body *contracts.AddCollectionTagResponse
}

// AddCollectionTagHandler handles POST /collections/{slug}/tags.
//
// Returns:
//   - 401 unauthenticated
//   - 403 caller cannot edit the collection
//   - 400 cap exceeded (>10 tags) OR malformed body
//   - 404 collection not found
//   - 409 tag already applied to this collection
//   - 200 with the post-mutation tag list
func (h *CollectionHandler) AddCollectionTagHandler(ctx context.Context, req *AddCollectionTagHandlerRequest) (*AddCollectionTagHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if req.Body.TagID == 0 && req.Body.TagName == "" {
		return nil, huma.Error422UnprocessableEntity("Either tag_id or tag_name is required")
	}

	serviceReq := &contracts.AddCollectionTagRequest{
		TagID:    req.Body.TagID,
		TagName:  req.Body.TagName,
		Category: req.Body.Category,
	}

	resp, collectionID, err := h.collectionService.AddTagToCollection(req.Slug, user.ID, serviceReq)
	if err != nil {
		// Collection-domain errors first (forbidden / cap / not-found / invalid).
		if mapped := shared.MapCollectionError(err); mapped != nil {
			return nil, mapped
		}
		// Tag-domain errors (already-applied, name-too-short, trust-tier gate).
		if mapped := shared.MapTagError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("add_collection_tag_failed",
			"slug", req.Slug,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to add tag to collection (request_id: %s)", requestID),
		)
	}

	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "add_collection_tag", "collection", collectionID, map[string]interface{}{
				"slug":     req.Slug,
				"tag_id":   req.Body.TagID,
				"tag_name": req.Body.TagName,
			})
		})
	}

	return &AddCollectionTagHandlerResponse{Body: resp}, nil
}

// RemoveCollectionTagHandlerRequest is DELETE /collections/{slug}/tags/{tag_id}.
type RemoveCollectionTagHandlerRequest struct {
	Slug  string `path:"slug" doc:"Collection slug" example:"my-favorite-artists"`
	TagID string `path:"tag_id" doc:"Tag ID to remove" example:"42"`
}

// RemoveCollectionTagHandler handles DELETE /collections/{slug}/tags/{tag_id}.
func (h *CollectionHandler) RemoveCollectionTagHandler(ctx context.Context, req *RemoveCollectionTagHandlerRequest) (*struct{}, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	tagID, err := strconv.ParseUint(req.TagID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid tag ID")
	}

	collectionID, err := h.collectionService.RemoveTagFromCollection(req.Slug, uint(tagID), user.ID)
	if err != nil {
		if mapped := shared.MapCollectionError(err); mapped != nil {
			return nil, mapped
		}
		if mapped := shared.MapTagError(err); mapped != nil {
			return nil, mapped
		}
		logger.FromContext(ctx).Error("remove_collection_tag_failed",
			"slug", req.Slug,
			"tag_id", tagID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to remove tag from collection (request_id: %s)", requestID),
		)
	}

	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "remove_collection_tag", "collection", collectionID, map[string]interface{}{
				"slug":   req.Slug,
				"tag_id": tagID,
			})
		})
	}

	return nil, nil
}

// ============================================================================
// Resolve Items (PSY-823) — Paste-URLs live preview helper
// ============================================================================

// ResolveCollectionItemEntryRow is one (entity_type, slug) lookup. Identical
// shape to the service contract; declared separately on the handler side so
// the OpenAPI doc strings stay attached to the request type.
type ResolveCollectionItemEntryRow struct {
	EntityType string `json:"entity_type" doc:"Entity type (artist, release, label, show, venue, festival)" example:"artist"`
	Slug       string `json:"slug" doc:"Canonical PH slug (no leading slash)" example:"kendrick-lamar"`
}

// ResolveCollectionItemsHandlerRequest is the body for POST /collections/resolve-items.
type ResolveCollectionItemsHandlerRequest struct {
	Body struct {
		Entries []ResolveCollectionItemEntryRow `json:"entries" doc:"Pairs to resolve. Capped at MaxBulkAddCollectionItems."`
	}
}

// ResolveCollectionItemsHandlerResponse partitions input entries into resolved
// (with entity_id + display metadata) and unresolved buckets.
type ResolveCollectionItemsHandlerResponse struct {
	Body *contracts.ResolveCollectionItemsResponse
}

// ResolveCollectionItemsHandler handles POST /collections/resolve-items.
// Authenticated read-only helper for the AddItemsPicker's Paste-URLs mode —
// returns the same name + subtitle + image_url shape as the search results so
// the preview chip can render without a follow-up fetch. PSY-823.
func (h *CollectionHandler) ResolveCollectionItemsHandler(ctx context.Context, req *ResolveCollectionItemsHandlerRequest) (*ResolveCollectionItemsHandlerResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	entries := make([]contracts.ResolveCollectionItemEntry, len(req.Body.Entries))
	for i, row := range req.Body.Entries {
		entries[i] = contracts.ResolveCollectionItemEntry{
			EntityType: row.EntityType,
			Slug:       row.Slug,
		}
	}
	serviceReq := &contracts.ResolveCollectionItemsRequest{Entries: entries}

	resp, err := h.collectionService.ResolveCollectionItems(serviceReq)
	if err != nil {
		mappedErr := shared.MapCollectionError(err)
		if mappedErr != nil {
			return nil, mappedErr
		}
		logger.FromContext(ctx).Error("resolve_collection_items_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to resolve collection items (request_id: %s)", requestID),
		)
	}

	return &ResolveCollectionItemsHandlerResponse{Body: resp}, nil
}

// ============================================================================
// Helpers
// ============================================================================

// (mapCollectionError moved to handlers/shared/error_mappers.go as
// MapCollectionError — shared between catalog/tag.go and
// community/collection.go after PSY-420.)
