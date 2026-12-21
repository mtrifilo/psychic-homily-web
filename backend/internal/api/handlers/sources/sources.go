// Package sources exposes admin endpoints over the source-config registry
// (PSY-1164). The /ingest skill (the Catalog Refresh executor) uses these to
// read the stalest sources and stamp last_refreshed_at after a run.
package sources

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/logger"
	adminm "psychic-homily-backend/internal/models/admin"
	"psychic-homily-backend/internal/services/sourceregistry"
)

// SourceHandler handles source-config registry admin endpoints.
type SourceHandler struct {
	svc *sourceregistry.SourceConfigService
}

// NewSourceHandler creates a new source registry handler.
func NewSourceHandler(svc *sourceregistry.SourceConfigService) *SourceHandler {
	return &SourceHandler{svc: svc}
}

// SourceConfigInfo is the API representation of a source-config row.
type SourceConfigInfo struct {
	ID                  uint       `json:"id"`
	EntityType          string     `json:"entity_type"`
	EntityID            uint       `json:"entity_id"`
	SourceURL           *string    `json:"source_url"`
	LastRefreshedAt     *time.Time `json:"last_refreshed_at"`
	LastContentHash     *string    `json:"last_content_hash"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	// FetchKind, FetchConfig and RecipeCheckedAt are the fetch recipe; all
	// three are null until a recipe is set.
	FetchKind         *string          `json:"fetch_kind" doc:"How the source is fetched, in a-z, 0-9, _ and -"`
	FetchConfig       *json.RawMessage `json:"fetch_config" doc:"JSON object with the settings for fetch_kind"`
	RecipeCheckedAt   *time.Time       `json:"recipe_checked_at" doc:"When the recipe was last written"`
	LastFailureReason *string          `json:"last_failure_reason" doc:"Reason given with the most recent failed refresh; cleared by a successful refresh"`
	CreatedAt         time.Time        `json:"created_at"`
	UpdatedAt         time.Time        `json:"updated_at"`
}

func toInfo(c *adminm.SourceConfig) SourceConfigInfo {
	return SourceConfigInfo{
		ID:                  c.ID,
		EntityType:          c.EntityType,
		EntityID:            c.EntityID,
		SourceURL:           c.SourceURL,
		LastRefreshedAt:     c.LastRefreshedAt,
		LastContentHash:     c.LastContentHash,
		ConsecutiveFailures: c.ConsecutiveFailures,
		FetchKind:           c.FetchKind,
		FetchConfig:         c.FetchConfig,
		RecipeCheckedAt:     c.RecipeCheckedAt,
		LastFailureReason:   c.LastFailureReason,
		CreatedAt:           c.CreatedAt,
		UpdatedAt:           c.UpdatedAt,
	}
}

// --- List stale ---

// ListStaleSourcesRequest is the Huma request for GET /admin/sources.
type ListStaleSourcesRequest struct {
	Limit       int `query:"limit" doc:"Max rows to return (0 = all)"`
	MaxFailures int `query:"max_failures" doc:"Exclude sources at or over this consecutive-failure count (0 = no filter)"`
}

// ListStaleSourcesResponse is the Huma response for GET /admin/sources.
type ListStaleSourcesResponse struct {
	Body struct {
		Sources []SourceConfigInfo `json:"sources"`
		Count   int                `json:"count"`
	}
}

// ListStaleHandler handles GET /admin/sources — stalest sources first.
func (h *SourceHandler) ListStaleHandler(ctx context.Context, req *ListStaleSourcesRequest) (*ListStaleSourcesResponse, error) {
	configs, err := h.svc.ListStale(req.Limit, req.MaxFailures)
	if err != nil {
		logger.FromContext(ctx).Error("source_list_stale_failed", "error", err.Error())
		return nil, huma.Error500InternalServerError("Failed to list stale sources")
	}

	resp := &ListStaleSourcesResponse{}
	resp.Body.Sources = make([]SourceConfigInfo, 0, len(configs))
	for i := range configs {
		resp.Body.Sources = append(resp.Body.Sources, toInfo(&configs[i]))
	}
	resp.Body.Count = len(configs)
	return resp, nil
}

// --- Get one ---

// GetSourceRequest is the Huma request for GET /admin/sources/{entity_type}/{entity_id}.
type GetSourceRequest struct {
	EntityType string `path:"entity_type" enum:"venue,label" doc:"Entity kind"`
	EntityID   uint   `path:"entity_id" doc:"ID of the venue or label"`
}

// SourceEventInfo is one event of a source's stored event list. Its tags
// repeat sourceregistry's MaxEventKeyLength, MaxEventTitleLength and event
// patterns so the bounds are in the OpenAPI schema; change them together.
type SourceEventInfo struct {
	Key   string `json:"key" minLength:"1" maxLength:"128" pattern:"^[!-~]+$" doc:"Identifies the event across reads of the same feed: 1 to 128 printable ASCII characters, no space, unique in the list"`
	Date  string `json:"date" pattern:"^[0-9]{4}-[0-9]{2}-[0-9]{2}$" doc:"The event's venue-local day, YYYY-MM-DD"`
	Hash  string `json:"hash" pattern:"^[0-9a-f]{64}$" doc:"64 lowercase hex digits over the event's fields; differs when the event changed"`
	Title string `json:"title" maxLength:"120" doc:"A label for reports, at most 120 characters with no control character; never compared"`
}

func toEventInfos(events adminm.SourceEvents) []SourceEventInfo {
	out := make([]SourceEventInfo, len(events))
	for i, e := range events {
		out[i] = SourceEventInfo(e)
	}
	return out
}

func fromEventInfos(events []SourceEventInfo) []adminm.SourceEvent {
	out := make([]adminm.SourceEvent, len(events))
	for i, e := range events {
		out[i] = adminm.SourceEvent(e)
	}
	return out
}

// SourceDetailInfo is one source-config row with the event list its last
// refresh stamp carried. Only the read of one source returns the list.
type SourceDetailInfo struct {
	SourceConfigInfo
	// No omitempty: the key is always present, as null when no list is
	// stored. The ph CLI reads an absent key as a server that does not store
	// lists and then never sends one.
	LastEvents *[]SourceEventInfo `json:"last_events" doc:"The upcoming events the last refresh stamp recorded; null when that stamp recorded none"`
}

// GetSourceResponse is the Huma response for GET /admin/sources/{entity_type}/{entity_id}.
type GetSourceResponse struct {
	Body SourceDetailInfo
}

// GetHandler handles GET /admin/sources/{entity_type}/{entity_id}: one source
// with its fetch recipe, failure state and stored event list.
func (h *SourceHandler) GetHandler(ctx context.Context, req *GetSourceRequest) (*GetSourceResponse, error) {
	cfg, err := h.svc.GetByEntity(req.EntityType, req.EntityID)
	if err != nil {
		logger.FromContext(ctx).Error("source_lookup_failed", "entity_type", req.EntityType, "entity_id", req.EntityID, "error", err.Error())
		return nil, huma.Error500InternalServerError("Failed to load source config")
	}
	if cfg == nil {
		return nil, huma.Error404NotFound("Source config not registered for this entity")
	}
	detail := SourceDetailInfo{SourceConfigInfo: toInfo(cfg)}
	if cfg.LastEvents != nil {
		events := toEventInfos(*cfg.LastEvents)
		detail.LastEvents = &events
	}
	return &GetSourceResponse{Body: detail}, nil
}

// --- Register (upsert) ---

// RegisterSourceRequest is the Huma request for PUT /admin/sources.
type RegisterSourceRequest struct {
	Body struct {
		EntityType string  `json:"entity_type" enum:"venue,label" doc:"Entity kind the source belongs to"`
		EntityID   uint    `json:"entity_id" doc:"ID of the venue or label"`
		SourceURL  *string `json:"source_url,omitempty" required:"false" doc:"URL of the roster/calendar source"`
	}
}

// RegisterSourceResponse is the Huma response for PUT /admin/sources.
type RegisterSourceResponse struct {
	Body SourceConfigInfo
}

// RegisterHandler handles PUT /admin/sources — register or update a source.
// It sets only the source URL: the fetch recipe has its own route, so
// registering again with just a URL keeps any recipe already stored.
func (h *SourceHandler) RegisterHandler(ctx context.Context, req *RegisterSourceRequest) (*RegisterSourceResponse, error) {
	out, err := h.svc.CreateOrUpdate(&adminm.SourceConfig{
		EntityType: req.Body.EntityType,
		EntityID:   req.Body.EntityID,
		SourceURL:  req.Body.SourceURL,
	})
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	return &RegisterSourceResponse{Body: toInfo(out)}, nil
}

// --- Set fetch recipe ---

// SetRecipeRequest is the Huma request for PUT /admin/sources/recipe.
// fetch_kind's pattern and maxLength tags repeat sourceregistry's
// fetchKindPattern and MaxFetchKindLength so the rule is in the OpenAPI
// schema; change them together.
type SetRecipeRequest struct {
	Body struct {
		EntityType  string           `json:"entity_type" enum:"venue,label" doc:"Entity kind"`
		EntityID    uint             `json:"entity_id" doc:"ID of the venue or label"`
		FetchKind   string           `json:"fetch_kind" pattern:"^[a-z0-9_-]+$" maxLength:"64" doc:"How the source is fetched: 1 to 64 characters of a-z, 0-9, _ and -"`
		FetchConfig *json.RawMessage `json:"fetch_config,omitempty" required:"false" doc:"JSON object (at most 16 KiB) with the settings for fetch_kind. Numbers must be written without an exponent. May hold a value the venue's public page gives every browser; never a private credential. Omitted or null stores none."`
	}
}

// SetRecipeResponse is the Huma response for PUT /admin/sources/recipe.
type SetRecipeResponse struct {
	Body SourceConfigInfo
}

// SetRecipeHandler handles PUT /admin/sources/recipe: replace a registered
// source's whole fetch recipe and stamp recipe_checked_at. The config is never
// logged.
func (h *SourceHandler) SetRecipeHandler(ctx context.Context, req *SetRecipeRequest) (*SetRecipeResponse, error) {
	out, err := h.mutate(ctx, req.Body.EntityType, req.Body.EntityID, func() error {
		return h.svc.SetRecipe(req.Body.EntityType, req.Body.EntityID, req.Body.FetchKind, req.Body.FetchConfig)
	})
	if err != nil {
		return nil, err
	}
	return &SetRecipeResponse{Body: toInfo(out)}, nil
}

// --- Record refresh ---

// RefreshSourceRequest is the Huma request for POST /admin/sources/refresh.
// events' maxItems repeats sourceregistry's MaxSourceEvents; change them
// together.
type RefreshSourceRequest struct {
	Body struct {
		EntityType  string             `json:"entity_type" enum:"venue,label" doc:"Entity kind"`
		EntityID    uint               `json:"entity_id" doc:"ID of the venue or label"`
		ContentHash *string            `json:"content_hash,omitempty" required:"false" doc:"Optional content hash for change detection"`
		Events      *[]SourceEventInfo `json:"events,omitempty" required:"false" maxItems:"1000" doc:"The source's upcoming events as this refresh read them, at most 1000, replacing the stored list. Omitted or null clears the stored list."`
	}
}

// RefreshSourceResponse is the Huma response for POST /admin/sources/refresh.
type RefreshSourceResponse struct {
	Body SourceConfigInfo
}

// RefreshHandler handles POST /admin/sources/refresh: stamp a successful
// refresh and replace the stored event list. The response omits the list.
func (h *SourceHandler) RefreshHandler(ctx context.Context, req *RefreshSourceRequest) (*RefreshSourceResponse, error) {
	var events *[]adminm.SourceEvent
	if req.Body.Events != nil {
		converted := fromEventInfos(*req.Body.Events)
		events = &converted
	}
	out, err := h.mutate(ctx, req.Body.EntityType, req.Body.EntityID, func() error {
		return h.svc.RecordRefresh(req.Body.EntityType, req.Body.EntityID, req.Body.ContentHash, events)
	})
	if err != nil {
		return nil, err
	}
	return &RefreshSourceResponse{Body: toInfo(out)}, nil
}

// --- Record failure ---

// FailSourceRequest is the Huma request for POST /admin/sources/failure.
type FailSourceRequest struct {
	Body struct {
		EntityType string  `json:"entity_type" enum:"venue,label" doc:"Entity kind"`
		EntityID   uint    `json:"entity_id" doc:"ID of the venue or label"`
		Reason     *string `json:"reason,omitempty" required:"false" doc:"Why the refresh failed, at most 1000 characters. Stored as last_failure_reason; omitted or blank clears an older reason."`
	}
}

// FailSourceResponse is the Huma response for POST /admin/sources/failure.
type FailSourceResponse struct {
	Body SourceConfigInfo
}

// FailHandler handles POST /admin/sources/failure — record a failed refresh.
func (h *SourceHandler) FailHandler(ctx context.Context, req *FailSourceRequest) (*FailSourceResponse, error) {
	out, err := h.mutate(ctx, req.Body.EntityType, req.Body.EntityID, func() error {
		return h.svc.IncrementFailures(req.Body.EntityType, req.Body.EntityID, req.Body.Reason)
	})
	if err != nil {
		return nil, err
	}
	return &FailSourceResponse{Body: toInfo(out)}, nil
}

// mutate guards a refresh/failure write: 404 if the entity has no registered
// source, runs the mutation, and returns the updated row.
func (h *SourceHandler) mutate(ctx context.Context, entityType string, entityID uint, fn func() error) (*adminm.SourceConfig, error) {
	existing, err := h.svc.GetByEntity(entityType, entityID)
	if err != nil {
		logger.FromContext(ctx).Error("source_lookup_failed", "entity_type", entityType, "entity_id", entityID, "error", err.Error())
		return nil, huma.Error500InternalServerError("Failed to load source config")
	}
	if existing == nil {
		return nil, huma.Error404NotFound("Source config not registered for this entity")
	}
	if err := fn(); err != nil {
		return nil, mutationError(ctx, entityType, entityID, err)
	}
	updated, err := h.svc.GetByEntity(entityType, entityID)
	if err != nil || updated == nil {
		return nil, huma.Error500InternalServerError("Failed to reload source config")
	}
	return updated, nil
}

// mutationError maps a service write error to an API error: a request the
// caller must change is a 422 with the service's message, a row deleted since
// the existence check is a 404, and anything else is a storage failure that is
// logged and answered with a generic 500, so no database detail reaches the
// client.
func mutationError(ctx context.Context, entityType string, entityID uint, err error) error {
	switch {
	case errors.Is(err, sourceregistry.ErrInvalidInput):
		return huma.Error422UnprocessableEntity(err.Error())
	case errors.Is(err, sourceregistry.ErrSourceNotFound):
		return huma.Error404NotFound("Source config not registered for this entity")
	default:
		logger.FromContext(ctx).Error("source_write_failed", "entity_type", entityType, "entity_id", entityID, "error", err.Error())
		return huma.Error500InternalServerError("Failed to update source config")
	}
}
