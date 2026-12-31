package catalog

import (
	"context"
	"fmt"
	"math"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/logger"
	"psychic-homily-backend/internal/services/contracts"
)

// LabelNearShowCountsHandler serves how many upcoming shows each of a set of
// labels has in the visitor's cities.
//
// Apart from the labels list so that the list's body depends on no visitor and
// can be rendered on the server.
type LabelNearShowCountsHandler struct {
	reader contracts.LabelNearShowCountsReader
}

func NewLabelNearShowCountsHandler(reader contracts.LabelNearShowCountsReader) *LabelNearShowCountsHandler {
	return &LabelNearShowCountsHandler{reader: reader}
}

// GetLabelNearShowCountsRequest names the labels of one list page and the
// visitor's cities. Its cities parameter is GetLabelShowsRequest's.
type GetLabelNearShowCountsRequest struct {
	LabelIDs []uint `query:"label_ids" required:"true" minItems:"1" maxItems:"100" nullable:"false" doc:"Comma-separated label IDs, max 100. An unknown ID is left out of the answer." example:"[12,40]"`
	Cities   string `query:"cities" maxLength:"1024" doc:"The visitor's near cities, in the upcoming shows list's format: pipe-delimited City,ST pairs, max 10, matched exactly on the show's city and state. Without a valid pair the answer is empty." example:"Phoenix,AZ|Mesa,AZ"`
}

// GetLabelNearShowCountsResponse lists only labels with a show in the cities.
type GetLabelNearShowCountsResponse struct {
	Body struct {
		Counts []contracts.LabelNearShowCount `json:"counts" nullable:"false" doc:"One entry per asked label with at least one near show, by label ID. A label not listed has none."`
	}
}

// GetLabelNearShowCountsHandler handles GET /labels/near-show-counts.
func (h *LabelNearShowCountsHandler) GetLabelNearShowCountsHandler(ctx context.Context, req *GetLabelNearShowCountsRequest) (*GetLabelNearShowCountsResponse, error) {
	labelIDs := make([]uint, 0, len(req.LabelIDs))
	for _, id := range req.LabelIDs {
		// labels.id is a 32-bit column: Postgres refuses a larger value with an
		// error, where the true answer is that no such label exists.
		if id <= math.MaxInt32 {
			labelIDs = append(labelIDs, id)
		}
	}

	counts, err := h.reader.GetLabelNearShowCounts(labelIDs, parseCityStateFilters(req.Cities))
	if err != nil {
		// The error stays in the log: it can carry SQL text this anonymous route
		// must not publish.
		requestID := logger.GetRequestID(ctx)
		logger.FromContext(ctx).Error("label_near_show_counts_failed",
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to fetch label near show counts (request_id: %s)", requestID),
		)
	}

	resp := &GetLabelNearShowCountsResponse{}
	resp.Body.Counts = counts
	return resp, nil
}
