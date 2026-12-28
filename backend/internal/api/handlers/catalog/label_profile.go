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

// LabelProfileHandler serves the label page's profile: what the roster
// sounds like, where it is based, which stations play the label, and which
// labels share its artists.
type LabelProfileHandler struct {
	labelService  contracts.LabelServiceInterface
	profileReader contracts.LabelProfileReader
}

func NewLabelProfileHandler(labelService contracts.LabelServiceInterface, profileReader contracts.LabelProfileReader) *LabelProfileHandler {
	return &LabelProfileHandler{labelService: labelService, profileReader: profileReader}
}

// GetLabelProfileRequest addresses one label.
type GetLabelProfileRequest struct {
	LabelID string `path:"label_id" doc:"Label ID or slug" example:"sub-pop"`
}

// GetLabelProfileResponse is the label's profile. Every list is present and
// possibly empty; an empty list means the page shows nothing for it.
type GetLabelProfileResponse struct {
	Body contracts.LabelProfile
}

// GetLabelProfileHandler handles GET /labels/{label_id}/profile.
func (h *LabelProfileHandler) GetLabelProfileHandler(ctx context.Context, req *GetLabelProfileRequest) (*GetLabelProfileResponse, error) {
	labelID, err := resolveLabelIDOrSlug(h.labelService, req.LabelID)
	if err != nil {
		return nil, err
	}

	profile, err := h.profileReader.GetLabelProfile(labelID)
	if err != nil {
		var labelErr *apperrors.LabelError
		if errors.As(err, &labelErr) && labelErr.Code == apperrors.CodeLabelNotFound {
			return nil, huma.Error404NotFound("Label not found")
		}
		// The error stays in the log: it can carry SQL text this anonymous route
		// must not publish.
		requestID := logger.GetRequestID(ctx)
		logger.FromContext(ctx).Error("label_profile_failed",
			"label_id", labelID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to fetch label profile (request_id: %s)", requestID),
		)
	}

	return &GetLabelProfileResponse{Body: *profile}, nil
}
