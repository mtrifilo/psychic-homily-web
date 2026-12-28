package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/services/contracts"
)

type failingLabelProfileReader struct{ err error }

func (r failingLabelProfileReader) GetLabelProfile(uint) (*contracts.LabelProfile, error) {
	return nil, r.err
}

func labelProfileStatus(t *testing.T, readErr error) huma.StatusError {
	t.Helper()
	h := NewLabelProfileHandler(nil, failingLabelProfileReader{err: readErr})
	_, err := h.GetLabelProfileHandler(context.Background(), &GetLabelProfileRequest{LabelID: "7"})
	var status huma.StatusError
	if !errors.As(err, &status) {
		t.Fatalf("err = %v, want a status error", err)
	}
	return status
}

// A failed read answers 500 without the service error's text, which can carry
// SQL, because the route is anonymous.
func TestGetLabelProfileHandler_FailureDoesNotPublishTheError(t *testing.T) {
	status := labelProfileStatus(t, errors.New("ERROR: canceling statement (SQLSTATE 57014)"))
	if status.GetStatus() != 500 {
		t.Fatalf("status = %d, want 500", status.GetStatus())
	}
	if strings.Contains(status.Error(), "SQLSTATE") {
		t.Fatalf("500 carries the service error: %v", status)
	}
	var em *huma.ErrorModel
	if errors.As(status, &em) && len(em.Errors) != 0 {
		t.Fatalf("500 carries error details: %v", em.Errors)
	}
}

func TestGetLabelProfileHandler_MissingLabelIs404(t *testing.T) {
	if got := labelProfileStatus(t, apperrors.ErrLabelNotFound(7)).GetStatus(); got != 404 {
		t.Fatalf("status = %d, want 404", got)
	}
}
