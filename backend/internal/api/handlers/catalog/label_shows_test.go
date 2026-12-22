package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/services/contracts"
)

type failingLabelShowsReader struct{ err error }

func (r failingLabelShowsReader) GetLabelUpcomingShows(uint, contracts.LabelUpcomingShowsQuery) (*contracts.LabelUpcomingShowsResult, error) {
	return nil, r.err
}

// A failed read answers 500 without the service error's text, which can carry
// SQL, because the route is anonymous.
func TestGetLabelShowsHandler_FailureDoesNotPublishTheError(t *testing.T) {
	const secret = "ERROR: canceling statement due to statement timeout (SQLSTATE 57014)"
	h := NewLabelShowsHandler(nil, failingLabelShowsReader{err: errors.New(secret)})

	_, err := h.GetLabelShowsHandler(context.Background(), &GetLabelShowsRequest{LabelID: "7", Limit: 10})

	var status huma.StatusError
	if !errors.As(err, &status) || status.GetStatus() != 500 {
		t.Fatalf("err = %v, want a 500", err)
	}
	if strings.Contains(err.Error(), "SQLSTATE") {
		t.Fatalf("500 carries the service error: %v", err)
	}
	var em *huma.ErrorModel
	if errors.As(err, &em) {
		for _, d := range em.Errors {
			if strings.Contains(d.Message, "SQLSTATE") {
				t.Fatalf("500 detail carries the service error: %v", d.Message)
			}
		}
	}
}
