package catalog

import (
	"context"
	"errors"
	"fmt"

	"github.com/danielgtaylor/huma/v2"

	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	"psychic-homily-backend/internal/services/contracts"
)

// LabelShowsHandler serves the upcoming shows of a label's roster artists.
//
// Its own type rather than a LabelHandler method because it reads through the
// show service, which owns the upcoming-list predicates and the show row shape;
// LabelHandler's other readers need neither.
type LabelShowsHandler struct {
	labelService contracts.LabelServiceInterface
	showReader   contracts.LabelUpcomingShowsReader
}

func NewLabelShowsHandler(labelService contracts.LabelServiceInterface, showReader contracts.LabelUpcomingShowsReader) *LabelShowsHandler {
	return &LabelShowsHandler{labelService: labelService, showReader: showReader}
}

// GetLabelShowsRequest is the label page's Upcoming read.
type GetLabelShowsRequest struct {
	LabelID   string `path:"label_id" doc:"Label ID or slug" example:"sub-pop"`
	Cities    string `query:"cities" maxLength:"1024" doc:"The visitor's near cities, in the upcoming shows list's format: pipe-delimited City,ST pairs, max 10, matched exactly on the show's city and state. Omit for no Near group." example:"Phoenix,AZ|Mesa,AZ"`
	ArtistID  uint   `query:"artist_id" maximum:"2147483647" doc:"Only the shows billing this roster artist; every total counts them alone. An artist who is not on the roster has none."`
	NearLimit int    `query:"near_limit" default:"2" minimum:"0" maximum:"100" doc:"Most Near rows to return. near.total still counts every near show."`
	Limit     int    `query:"limit" default:"10" minimum:"1" maximum:"100" doc:"Everywhere rows per page."`
	Offset    int    `query:"offset" default:"0" minimum:"0" doc:"Everywhere rows to skip. Everywhere excludes the Near rows of the same request, so every page must send the same cities and near_limit."`
}

// LabelShowsGroup is one group of the label's upcoming shows.
type LabelShowsGroup struct {
	Shows []*contracts.ShowResponse `json:"shows" doc:"Rows in date order, in the upcoming shows list's row shape"`
	Total int64                     `json:"total" doc:"Size of the set the rows are drawn from"`
}

// GetLabelShowsResponse splits the label's upcoming shows into Near and
// Everywhere. Everywhere never repeats a returned Near row, so its total is
// total_shows minus the Near rows returned.
type GetLabelShowsResponse struct {
	Body struct {
		Near        LabelShowsGroup `json:"near" doc:"The soonest near_limit shows in the given cities; total counts every upcoming show in them"`
		Everywhere  LabelShowsGroup `json:"everywhere" doc:"One page of every other upcoming show (the returned Near rows excluded); total is the rows this group pages through"`
		TotalShows  int64           `json:"total_shows" doc:"Every upcoming show by a roster artist, Near included"`
		TotalCities int64           `json:"total_cities" doc:"Distinct cities among those shows"`
		Limit       int             `json:"limit" doc:"Everywhere page size used"`
		Offset      int             `json:"offset" doc:"Everywhere offset used"`
	}
}

// GetLabelShowsHandler handles GET /labels/{label_id}/shows.
//
// Roster artists only, approved, not cancelled, on or after today in each
// show's own venue zone. Public for every viewer, admins included, so the
// response is the same for any caller with the same parameters.
func (h *LabelShowsHandler) GetLabelShowsHandler(ctx context.Context, req *GetLabelShowsRequest) (*GetLabelShowsResponse, error) {
	labelID, err := resolveLabelIDOrSlug(h.labelService, req.LabelID)
	if err != nil {
		return nil, err
	}

	result, err := h.showReader.GetLabelUpcomingShows(labelID, contracts.LabelUpcomingShowsQuery{
		NearCities: parseCityStateFilters(req.Cities),
		ArtistID:   req.ArtistID,
		NearLimit:  req.NearLimit,
		Limit:      req.Limit,
		Offset:     req.Offset,
	})
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		// The error stays in the log: it can carry SQL text this anonymous route
		// must not publish.
		requestID := logger.GetRequestID(ctx)
		logger.FromContext(ctx).Error("label_shows_failed",
			"label_id", labelID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to fetch label shows (request_id: %s)", requestID),
		)
	}

	resp := &GetLabelShowsResponse{}
	resp.Body.Near = labelShowsGroup(result.Near)
	resp.Body.Everywhere = labelShowsGroup(result.Everywhere)
	resp.Body.TotalShows = result.TotalShows
	resp.Body.TotalCities = result.TotalCities
	resp.Body.Limit = req.Limit
	resp.Body.Offset = req.Offset
	return resp, nil
}

// labelShowsGroup maps a service group to the wire, with an empty group's rows
// as [] rather than null: the field has no omitempty, and null would read as
// "unknown" rather than "none".
func labelShowsGroup(group contracts.LabelUpcomingShowsGroup) LabelShowsGroup {
	shows := group.Shows
	if shows == nil {
		shows = []*contracts.ShowResponse{}
	}
	return LabelShowsGroup{Shows: shows, Total: group.Total}
}
