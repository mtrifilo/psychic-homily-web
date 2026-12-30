package community

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/logger"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testlog"
	"psychic-homily-backend/internal/testutil"
)

// In a structured log line, request_id is the HTTP correlation id the request
// middleware attaches to the context logger. A community row's database id
// travels under a key naming its table (entity_request_id for entity_requests,
// data_request_id for requests), so a search for one never matches another.

const httpCorrelationID = "http-correlation-id-for-log-key-tests"

// logKeyRowID is the row every test here addresses, and logKeyRowIDParam is
// the same id as the path parameter carries it.
const logKeyRowID uint = 7041

var logKeyRowIDParam = strconv.FormatUint(uint64(logKeyRowID), 10)

// withCapturedLogger returns ctx carrying a JSON logger shaped like the one the
// request middleware installs: request_id already bound to the HTTP id.
func withCapturedLogger(ctx context.Context) (context.Context, *bytes.Buffer) {
	l, buf := testlog.NewJSONCapture(slog.LevelDebug)
	return logger.NewContext(ctx, logger.WithRequestID(l, httpCorrelationID)), buf
}

// assertRowIDLogKey finds the record whose msg is event and checks that rowKey
// holds logKeyRowID and request_id still holds the HTTP id. A record that carried
// request_id twice decodes to the LAST value, so a row id logged under
// request_id fails the correlation-id check.
func assertRowIDLogKey(t *testing.T, buf *bytes.Buffer, event, rowKey string) {
	t.Helper()
	scanner := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
	for scanner.Scan() {
		var rec map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			t.Fatalf("captured line is not JSON: %v\n%s", err, scanner.Text())
		}
		if rec["msg"] != event {
			continue
		}
		if got, ok := rec[rowKey].(float64); !ok || uint(got) != logKeyRowID {
			t.Errorf("%s: %s = %v, want %d", event, rowKey, rec[rowKey], logKeyRowID)
		}
		if got := rec["request_id"]; got != httpCorrelationID {
			t.Errorf("%s: request_id = %v, want the HTTP correlation id %q", event, got, httpCorrelationID)
		}
		return
	}
	t.Fatalf("no %q record in the capture:\n%s", event, buf.String())
}

var errLogKeyStore = errors.New("store unavailable")

func TestEntityRequestLogKey_DecideFailure(t *testing.T) {
	h := NewEntityRequestHandler(
		&testhelpers.MockEntityRequestService{
			DecideFn: func(uint, uint, communitym.EntityRequestDecisionState, *string, *time.Time) (*communitym.EntityRequest, error) {
				return nil, errLogKeyStore
			},
		},
		nil, nil,
	)
	ctx, buf := withCapturedLogger(erAdminCtx())
	req := &AdminDecideEntityRequestRequest{ID: logKeyRowIDParam}
	req.Body.Decision = string(communitym.EntityRequestStateRejected)

	_, err := h.AdminDecideEntityRequestHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 500)
	assertRowIDLogKey(t, buf, "entity_request_decide_failed", "entity_request_id")
}

func TestEntityRequestLogKey_RescueVoidFailure(t *testing.T) {
	h := NewEntityRequestHandler(
		&testhelpers.MockEntityRequestService{
			VoidApprovedUnfulfilledFn: func(uint, uint, *string) (bool, error) {
				return false, errLogKeyStore
			},
		},
		nil, nil,
	)
	ctx, buf := withCapturedLogger(erAdminCtx())
	req := &AdminFulfillEntityRequestRequest{ID: logKeyRowIDParam}
	req.Body.Action = rescueActionVoid

	_, err := h.AdminFulfillEntityRequestHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 500)
	assertRowIDLogKey(t, buf, "entity_request_rescue_void_failed", "entity_request_id")
}

func TestEntityRequestLogKey_WithdrawFailure(t *testing.T) {
	h := NewEntityRequestHandler(
		&testhelpers.MockEntityRequestService{
			WithdrawFn: func(uint, uint) (*communitym.EntityRequest, error) {
				return nil, errLogKeyStore
			},
		},
		nil, nil,
	)
	ctx, buf := withCapturedLogger(erUserCtx())

	_, err := h.WithdrawEntityRequestHandler(ctx, withdrawRequest(logKeyRowIDParam))
	testhelpers.AssertHumaError(t, err, 500)
	assertRowIDLogKey(t, buf, "entity_request_withdraw_failed", "entity_request_id")
}

func TestDataRequestLogKey_EntityRefResolveFailure(t *testing.T) {
	referenced := uint(99)
	h := NewRequestHandler(&testhelpers.MockRequestService{
		GetRequestFn: func(requestID uint) (*communitym.Request, error) {
			return &communitym.Request{
				ID:                requestID,
				Title:             "Missing artist",
				EntityType:        "artist",
				RequestedEntityID: &referenced,
				Status:            communitym.RequestStatusPending,
				RequesterID:       testutil.Ptr[uint](1),
			}, nil
		},
		PublishableEntityIDsFn: publishEveryEntityID,
		ResolveEntityRefFn: func(string, uint, contracts.ShowViewer) (*contracts.EntityRef, error) {
			return nil, errLogKeyStore
		},
	}, nil)
	ctx, buf := withCapturedLogger(requestUserCtx())

	// A failed resolve is non-fatal: the request still renders.
	if _, err := h.GetRequestHandler(ctx, &GetRequestHandlerRequest{RequestID: logKeyRowIDParam}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertRowIDLogKey(t, buf, "request_entity_ref_resolve_failed", "data_request_id")
}
