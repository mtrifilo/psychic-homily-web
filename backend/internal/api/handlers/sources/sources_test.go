package sources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/services/sourceregistry"
)

func TestMutationError(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantDetail string
	}{
		{
			name:       "invalid input keeps the service message",
			err:        fmt.Errorf("%w: fetch_kind must be non-empty", sourceregistry.ErrInvalidInput),
			wantStatus: http.StatusUnprocessableEntity,
			wantDetail: "invalid input: fetch_kind must be non-empty",
		},
		{
			name:       "a row gone since the existence check is not found",
			err:        fmt.Errorf("%w for venue 7", sourceregistry.ErrSourceNotFound),
			wantStatus: http.StatusNotFound,
			wantDetail: "Source config not registered for this entity",
		},
		{
			name:       "a storage failure hides its detail",
			err:        errors.New("failed to set fetch recipe: ERROR: canceling statement due to lock timeout"),
			wantStatus: http.StatusInternalServerError,
			wantDetail: "Failed to update source config",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := mutationError(context.Background(), "venue", 7, tc.err)
			var model *huma.ErrorModel
			if !errors.As(got, &model) {
				t.Fatalf("got %T, want *huma.ErrorModel", got)
			}
			if model.Status != tc.wantStatus {
				t.Errorf("status = %d, want %d", model.Status, tc.wantStatus)
			}
			if model.Detail != tc.wantDetail {
				t.Errorf("detail = %q, want %q", model.Detail, tc.wantDetail)
			}
		})
	}
}
