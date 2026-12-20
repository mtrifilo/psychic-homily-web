package catalog

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/services/contracts"
)

// RadioSearcher is the read the radio search endpoint needs.
type RadioSearcher interface {
	SearchRadio(query string, limit int) (*contracts.RadioSearchResponse, error)
}

// RadioSearchHandler serves the public radio search.
type RadioSearchHandler struct {
	searcher RadioSearcher
}

// NewRadioSearchHandler creates a RadioSearchHandler.
func NewRadioSearchHandler(searcher RadioSearcher) *RadioSearchHandler {
	return &RadioSearchHandler{searcher: searcher}
}

// SearchRadioRequest is the query and the per-list limit. q is optional: a
// missing, blank or one-character q answers two empty lists rather than an
// error, because the search box asks as the visitor types. The tags repeat the
// service's RadioSearchDefaultLimit, RadioSearchMaxLimit and
// RadioSearchMinQueryRunes; TestSearchRadioRequestTagsMatchServiceBounds keeps
// them in step.
type SearchRadioRequest struct {
	Query string `query:"q" required:"false" maxLength:"200" doc:"Search text, trimmed; fewer than 2 characters returns empty lists" example:"sydney"`
	Limit int    `query:"limit" required:"false" default:"5" minimum:"1" maximum:"20" doc:"Max results in EACH list (default 5)" example:"5"`
}

// SearchRadioResponse carries the stations and shows lists.
type SearchRadioResponse struct {
	Body *contracts.RadioSearchResponse
}

// SearchRadioHandler handles GET /radio/search.
func (h *RadioSearchHandler) SearchRadioHandler(_ context.Context, req *SearchRadioRequest) (*SearchRadioResponse, error) {
	results, err := h.searcher.SearchRadio(req.Query, req.Limit)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to search radio", err)
	}
	return &SearchRadioResponse{Body: results}, nil
}
