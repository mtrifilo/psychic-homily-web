package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
)

// The two nav shortcuts endpoints. The document's rules are pinned in
// models/auth; what these assert is the TRANSPORT mapping on top of them,
// which is where a rejected document and a failed write would otherwise blur
// into one status.

func navShortcutsRequest() *SetNavShortcutsRequest {
	req := &SetNavShortcutsRequest{}
	req.Body = authm.NavShortcuts{
		Version:   authm.NavShortcutsVersion,
		BottomBar: []string{"shows", "atlas", "browse"},
		TopBar:    []string{"atlas", "graph"},
	}
	return req
}

// Both endpoints act on the session user's own preferences, so neither may
// answer without a session.
func TestNavShortcutsHandlers_NoAuth(t *testing.T) {
	h := userPrefsHandler(&testhelpers.MockUserService{})

	_, err := h.SetNavShortcutsHandler(context.Background(), navShortcutsRequest())
	testhelpers.AssertHumaError(t, err, 401)

	_, err = h.ClearNavShortcutsHandler(context.Background(), &ClearNavShortcutsRequest{})
	testhelpers.AssertHumaError(t, err, 401)
}

// The handler forwards the whole document and renders whatever the service
// hands back, rather than echoing the request body it was given.
func TestSetNavShortcutsHandler_EchoesTheStoredDocument(t *testing.T) {
	var got *authm.NavShortcuts
	stored := &authm.NavShortcuts{
		Version: authm.NavShortcutsVersion,
		TopBar:  []string{"radio"},
	}
	h := userPrefsHandler(&testhelpers.MockUserService{
		SetNavShortcutsFn: func(_ uint, shortcuts *authm.NavShortcuts) (*authm.NavShortcuts, error) {
			got = shortcuts
			return stored, nil
		},
	})

	resp, err := h.SetNavShortcutsHandler(authedPrefsCtx(), navShortcutsRequest())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got == nil || len(got.BottomBar) != 3 || len(got.TopBar) != 2 {
		t.Fatalf("handler should forward the whole document, got %+v", got)
	}
	if resp.Body.Shortcuts != stored {
		t.Errorf("expected the stored document echoed, got %+v", resp.Body.Shortcuts)
	}
	if !resp.Body.Success {
		t.Errorf("expected success")
	}
}

// A rejected document is the client's mistake: 422, and the reason is echoed
// so the caller can see which rule it broke.
func TestSetNavShortcutsHandler_InvalidDocumentIs422(t *testing.T) {
	rejection := fmt.Errorf("%w: bottom_bar holds 2 ids, expected exactly 3", authm.ErrInvalidNavShortcuts)
	h := userPrefsHandler(&testhelpers.MockUserService{
		SetNavShortcutsFn: func(uint, *authm.NavShortcuts) (*authm.NavShortcuts, error) {
			return nil, rejection
		},
	})

	_, err := h.SetNavShortcutsHandler(authedPrefsCtx(), navShortcutsRequest())

	testhelpers.AssertHumaErrorWithDetail(t, err, 422, rejection.Error())
}

// A nil document with a nil error must not render as a reset; see the guard in
// SetNavShortcutsHandler.
func TestSetNavShortcutsHandler_NilResultIs500(t *testing.T) {
	h := userPrefsHandler(&testhelpers.MockUserService{
		SetNavShortcutsFn: func(uint, *authm.NavShortcuts) (*authm.NavShortcuts, error) {
			return nil, nil
		},
	})

	_, err := h.SetNavShortcutsHandler(authedPrefsCtx(), navShortcutsRequest())

	testhelpers.AssertHumaErrorWithDetail(t, err, 500, "Failed to save nav shortcuts")
}

// A failed write is OUR mistake: 5xx, and its detail stays in the log rather
// than being handed to the caller as though they could fix it.
func TestSetNavShortcutsHandler_WriteFailureIs500(t *testing.T) {
	h := userPrefsHandler(&testhelpers.MockUserService{
		SetNavShortcutsFn: func(uint, *authm.NavShortcuts) (*authm.NavShortcuts, error) {
			return nil, errors.New("connection refused on 10.0.0.4:5432")
		},
	})

	_, err := h.SetNavShortcutsHandler(authedPrefsCtx(), navShortcutsRequest())

	testhelpers.AssertHumaErrorWithDetail(t, err, 500, "Failed to save nav shortcuts")
}

// The reset reports no document, which is the client's signal to render the
// default bars.
func TestClearNavShortcutsHandler_ReportsNoDocument(t *testing.T) {
	cleared := false
	h := userPrefsHandler(&testhelpers.MockUserService{
		ClearNavShortcutsFn: func(uint) error {
			cleared = true
			return nil
		},
	})

	resp, err := h.ClearNavShortcutsHandler(authedPrefsCtx(), &ClearNavShortcutsRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cleared {
		t.Errorf("expected the service to be asked to clear the shortcuts")
	}
	if resp.Body.Shortcuts != nil {
		t.Errorf("expected no document on a reset, got %+v", resp.Body.Shortcuts)
	}
	if !resp.Body.Success {
		t.Errorf("expected success")
	}
}

func TestClearNavShortcutsHandler_WriteFailureIs500(t *testing.T) {
	h := userPrefsHandler(&testhelpers.MockUserService{
		ClearNavShortcutsFn: func(uint) error {
			return errors.New("connection refused on 10.0.0.4:5432")
		},
	})

	_, err := h.ClearNavShortcutsHandler(authedPrefsCtx(), &ClearNavShortcutsRequest{})

	testhelpers.AssertHumaErrorWithDetail(t, err, 500, "Failed to reset nav shortcuts")
}
