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

// LabelTouringArtistsHandler serves a label's artists with a show booked, one
// row per artist. The same shows listed by date are LabelShowsHandler's.
type LabelTouringArtistsHandler struct {
	labelService contracts.LabelServiceInterface
	reader       contracts.LabelTouringArtistsReader
}

func NewLabelTouringArtistsHandler(labelService contracts.LabelServiceInterface, reader contracts.LabelTouringArtistsReader) *LabelTouringArtistsHandler {
	return &LabelTouringArtistsHandler{labelService: labelService, reader: reader}
}

// GetLabelTouringArtistsRequest is the label page's Upcoming read.
type GetLabelTouringArtistsRequest struct {
	LabelID   string `path:"label_id" doc:"Label ID or slug" example:"sub-pop"`
	Cities    string `query:"cities" maxLength:"1024" doc:"The visitor's near cities, in the upcoming shows list's format: pipe-delimited City,ST pairs, max 10, matched exactly on the show's city and state. Omit for no Near group." example:"Phoenix,AZ|Mesa,AZ"`
	NearLimit int    `query:"near_limit" default:"5" minimum:"0" maximum:"100" doc:"Most Near artists to return."`
	Limit     int    `query:"limit" default:"10" minimum:"1" maximum:"100" doc:"Most Everywhere artists to return."`
}

// LabelTouringNear is the artists playing the visitor's cities.
type LabelTouringNear struct {
	Artists      []contracts.LabelTouringArtist `json:"artists" nullable:"false" doc:"The soonest-playing near_limit artists with a show in the given cities, each with their soonest show there"`
	TotalArtists int64                          `json:"total_artists" doc:"Every artist with a show in those cities"`
	TotalShows   int64                          `json:"total_shows" doc:"Every upcoming show in those cities"`
}

// GetLabelTouringArtistsResponse is one row per artist in two groups.
type GetLabelTouringArtistsResponse struct {
	Body struct {
		Near         LabelTouringNear               `json:"near"`
		Everywhere   []contracts.LabelTouringArtist `json:"everywhere" nullable:"false" doc:"The soonest-playing artists not returned in near, each with their soonest show anywhere"`
		TotalArtists int64                          `json:"total_artists" doc:"Every roster artist with an upcoming show, near included"`
		TotalShows   int64                          `json:"total_shows" doc:"Every upcoming show by a roster artist, near included"`
		TotalCities  int64                          `json:"total_cities" doc:"Distinct cities among those shows"`
	}
}

// GetLabelTouringArtistsHandler handles GET /labels/{label_id}/touring-artists.
//
// Counts the shows GET /labels/{label_id}/shows lists, and like it answers every
// caller with the same parameters alike.
func (h *LabelTouringArtistsHandler) GetLabelTouringArtistsHandler(ctx context.Context, req *GetLabelTouringArtistsRequest) (*GetLabelTouringArtistsResponse, error) {
	labelID, err := resolveLabelIDOrSlug(h.labelService, req.LabelID)
	if err != nil {
		return nil, err
	}

	result, err := h.reader.GetLabelTouringArtists(labelID, contracts.LabelTouringArtistsQuery{
		NearCities: parseCityStateFilters(req.Cities),
		NearLimit:  req.NearLimit,
		Limit:      req.Limit,
	})
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		// The error stays in the log: it can carry SQL text this anonymous route
		// must not publish.
		requestID := logger.GetRequestID(ctx)
		logger.FromContext(ctx).Error("label_touring_artists_failed",
			"label_id", labelID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to fetch label touring artists (request_id: %s)", requestID),
		)
	}

	resp := &GetLabelTouringArtistsResponse{}
	resp.Body.Near = LabelTouringNear{
		Artists:      result.Near,
		TotalArtists: result.NearArtists,
		TotalShows:   result.NearShows,
	}
	resp.Body.Everywhere = result.Everywhere
	resp.Body.TotalArtists = result.TotalArtists
	resp.Body.TotalShows = result.TotalShows
	resp.Body.TotalCities = result.TotalCities
	return resp, nil
}
