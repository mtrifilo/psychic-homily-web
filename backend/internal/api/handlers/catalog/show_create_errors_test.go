package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/getsentry/sentry-go"
	"github.com/jackc/pgx/v5/pgconn"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
)

// createShowFailure runs the create handler over a service that fails with err
// and returns the response error and what reached Sentry.
func createShowFailure(t *testing.T, err error) (*huma.ErrorModel, []*sentry.Event) {
	t.Helper()
	var events []*sentry.Event
	client, clientErr := sentry.NewClient(sentry.ClientOptions{
		BeforeSend: func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			events = append(events, event)
			return nil
		},
	})
	if clientErr != nil {
		t.Fatal(clientErr)
	}
	ctx := sentry.SetHubOnContext(context.Background(), sentry.NewHub(client, sentry.NewScope()))
	ctx = context.WithValue(ctx, logger.RequestIDContextKey, "req-123")

	h := NewShowHandler(&testhelpers.MockShowService{
		CreateShowFn: func(*contracts.CreateShowRequest) (*contracts.ShowResponse, error) { return nil, err },
	}, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	_, got := h.CreateShowHandler(ctx, &CreateShowRequest{})

	var model *huma.ErrorModel
	if !errors.As(got, &model) {
		t.Fatalf("want a huma error model, got %v", got)
	}
	if model.Status != 422 {
		t.Fatalf("status %d, want 422", model.Status)
	}
	return model, events
}

func TestCreateShow_UnclassifiedFailureIsReportedWithTheRequestID(t *testing.T) {
	cause := fmt.Errorf("failed to create show: %w", &pgconn.PgError{
		Severity: "ERROR", Code: "22001", Message: "value too long for type character varying(10)",
	})

	model, events := createShowFailure(t, cause)

	if want := "Failed to create show [SHOW_CREATE_FAILED] (request_id: req-123)"; model.Detail != want {
		t.Errorf("detail %q, want %q", model.Detail, want)
	}
	if len(model.Errors) != 1 || fmt.Sprint(model.Errors[0].Value) != "map[code:SHOW_CREATE_FAILED]" {
		t.Errorf("want one structured error carrying the code, got %+v", model.Errors)
	}
	for _, text := range []string{model.Detail, model.Errors[0].Message} {
		if strings.Contains(text, "SQLSTATE") || strings.Contains(text, "character varying") {
			t.Errorf("driver text reached the client: %q", text)
		}
	}
	if len(events) != 1 {
		t.Fatalf("want one Sentry event, got %d", len(events))
	}
	for tag, want := range map[string]string{
		"request_id": "req-123", "error_code": "SHOW_CREATE_FAILED", "db_error": "22001",
	} {
		if got := events[0].Tags[tag]; got != want {
			t.Errorf("tag %s = %q, want %q", tag, got, want)
		}
	}
	if got := fmt.Sprint(events[0].Fingerprint); got != "[show_create_failed 22001]" {
		t.Errorf("fingerprint %s", got)
	}
}

func TestCreateShow_ClassifiedRefusalsAreNotReported(t *testing.T) {
	for name, err := range map[string]error{
		"duplicate":  apperrors.ErrShowDuplicate(7, errors.New("matched")),
		"date bound": apperrors.NewShowError(apperrors.CodeShowEventDateBeyondBound, "too far", nil),
		"validation": apperrors.ErrShowValidationFailed("music_at cannot be before doors_at"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, events := createShowFailure(t, err); len(events) != 0 {
				t.Errorf("want no Sentry event, got %d", len(events))
			}
		})
	}
}

func TestAdminCreateVenue_FailureTextIsWordedForAClient(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"name taken": {apperrors.ErrVenueExists("Valley Bar", "Phoenix"),
			"Failed to create venue: venue with name 'Valley Bar' already exists in Phoenix"},
		"driver error": {fmt.Errorf("failed to create venue: %w", &pgconn.PgError{Code: "22001", Message: "value too long"}),
			"Failed to create venue (request_id: req-123)"},
	} {
		t.Run(name, func(t *testing.T) {
			h := NewVenueHandler(&testhelpers.MockVenueService{
				CreateVenueFn: func(*contracts.CreateVenueRequest, bool) (*contracts.VenueDetailResponse, error) {
					return nil, tc.err
				},
			}, nil, nil, nil)
			ctx := context.WithValue(testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true}), logger.RequestIDContextKey, "req-123")

			_, err := h.AdminCreateVenueHandler(ctx, &AdminCreateVenueRequest{})

			var model *huma.ErrorModel
			if !errors.As(err, &model) || model.Status != 422 || model.Detail != tc.want {
				t.Fatalf("got %v, want a 422 saying %q", err, tc.want)
			}
		})
	}
}
