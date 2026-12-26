package community

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/jackc/pgx/v5/pgconn"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	apperrors "psychic-homily-backend/internal/errors"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
)

// approve decides a pending request whose catalog create fails with createErr.
func approve(t *testing.T, ctx context.Context, entityType string, payload communitym.EntityRequestPayload, createErr error) error {
	t.Helper()
	raw, err := communitym.MarshalPayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	pending, decided := pendingRequest(44, entityType), pendingRequest(44, entityType)
	pending.Payload, decided.Payload = &raw, &raw
	decided.DecisionState = communitym.EntityRequestStateApproved
	h := NewEntityRequestHandler(
		&testhelpers.MockEntityRequestService{
			GetRequestFn: func(uint) (*communitym.EntityRequest, error) { return pending, nil },
			DecideFn: func(uint, uint, communitym.EntityRequestDecisionState, *string, *time.Time) (*communitym.EntityRequest, error) {
				return decided, nil
			},
		},
		&testhelpers.MockEntityRequestFulfiller{
			CreateVenueFn: func(*contracts.CreateVenueRequest, bool) (*contracts.VenueDetailResponse, error) {
				return nil, createErr
			},
			CreateShowFn: func(*contracts.CreateShowRequest) (*contracts.ShowResponse, error) { return nil, createErr },
		},
		&testhelpers.MockAuditLogService{},
	)
	req := &AdminDecideEntityRequestRequest{ID: "44"}
	req.Body.Decision = "approved"
	if entityType == "show" {
		req.Body.ShowVenue = &ShowVenueInput{Name: "Valley Bar", City: "Phoenix", State: "AZ"}
		req.Body.ShowArtists = []ShowArtistInput{{Name: "Boris"}}
	}
	_, err = h.AdminDecideEntityRequestHandler(ctx, req)
	return err
}

func driverFault() error {
	return fmt.Errorf("failed to create: %w", &pgconn.PgError{Severity: "ERROR", Code: "22001", Message: "value too long"})
}

func TestAdminDecide_VenueCreateFaultKeepsDriverTextFromTheClient(t *testing.T) {
	venue := communitym.VenueRequestPayload{Name: "Valley Bar", City: "Phoenix", State: "AZ"}

	err := approve(t, erAdminCtx(), "venue", venue, driverFault())
	testhelpers.AssertHumaError(t, err, 500)
	if strings.Contains(err.Error(), "SQLSTATE") || strings.Contains(err.Error(), "value too long") {
		t.Errorf("driver text reached the client: %v", err)
	}

	testhelpers.AssertHumaError(t, approve(t, erAdminCtx(), "venue", venue, apperrors.ErrVenueExists("Valley Bar", "Phoenix")), 409)
}

func TestAdminDecide_ShowCreateFaultIsReported(t *testing.T) {
	reported := 0
	client, err := sentry.NewClient(sentry.ClientOptions{
		BeforeSend: func(*sentry.Event, *sentry.EventHint) *sentry.Event { reported++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := sentry.SetHubOnContext(erAdminCtx(), sentry.NewHub(client, sentry.NewScope()))
	show := communitym.ShowRequestPayload{Title: "Fault", EventDate: "2026-07-04"}

	testhelpers.AssertHumaError(t, approve(t, ctx, "show", show, driverFault()), 422)
	testhelpers.AssertHumaError(t, approve(t, ctx, "show", show, apperrors.ErrShowDuplicate(7, nil)), 422)
	if reported != 1 {
		t.Errorf("reported %d, want the driver fault alone", reported)
	}
}
