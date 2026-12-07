package auth

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
)

// The nameplate preferences endpoint's transport mapping. What the column
// holds after a write is pinned in the service's integration suite, and the
// whole round trip through the router in the routes package.

// nameplateHandlerThatMustNotWrite fails the test if the handler reaches the
// service: every refusal must happen before any write.
func nameplateHandlerThatMustNotWrite(t *testing.T) *UserPreferencesHandler {
	t.Helper()
	return userPrefsHandler(&testhelpers.MockUserService{
		SetNameplatePreferencesFn: func(uint, authm.NameplatePreferencesUpdate) (authm.NameplatePreferences, error) {
			t.Fatal("the service was reached by a request that must be refused")
			return authm.NameplatePreferences{}, nil
		},
	})
}

func TestSetNameplatePreferencesHandler_NoAuth(t *testing.T) {
	off := false
	req := &SetNameplatePreferencesRequest{}
	req.Body.NameplateMotion = &off
	_, err := nameplateHandlerThatMustNotWrite(t).SetNameplatePreferencesHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

// A body naming neither preference is a client mistake, not a silent success.
func TestSetNameplatePreferencesHandler_EmptyBodyRejected(t *testing.T) {
	_, err := nameplateHandlerThatMustNotWrite(t).SetNameplatePreferencesHandler(authedPrefsCtx(), &SetNameplatePreferencesRequest{})
	testhelpers.AssertHumaErrorWithDetail(t, err, 422, "No nameplate preferences provided")
}

// Each field reaches the service as sent, an absent one as nil (leave it as
// stored), and the response reports what the service STORED rather than
// echoing the request.
func TestSetNameplatePreferencesHandler_PassesOnlyWhatWasSent(t *testing.T) {
	off := false
	cases := []struct {
		name        string
		motion      *bool
		pauseButton *bool
	}{
		{"motion alone", &off, nil},
		{"pause button alone", nil, &off},
		{"both", &off, &off},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotUser uint
			var got authm.NameplatePreferencesUpdate
			// The stored state deliberately differs from the request so an
			// echoing handler would fail.
			stored := authm.NameplatePreferences{Motion: true, PauseButton: true}
			h := userPrefsHandler(&testhelpers.MockUserService{
				SetNameplatePreferencesFn: func(userID uint, update authm.NameplatePreferencesUpdate) (authm.NameplatePreferences, error) {
					gotUser = userID
					got = update
					return stored, nil
				},
			})

			req := &SetNameplatePreferencesRequest{}
			req.Body.NameplateMotion = tc.motion
			req.Body.NameplatePauseButton = tc.pauseButton
			resp, err := h.SetNameplatePreferencesHandler(authedPrefsCtx(), req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if gotUser != 7 {
				t.Errorf("wrote for user %d, want the session user 7", gotUser)
			}
			if describeBool(got.Motion) != describeBool(tc.motion) {
				t.Errorf("motion reached the service as %s, want %s", describeBool(got.Motion), describeBool(tc.motion))
			}
			if describeBool(got.PauseButton) != describeBool(tc.pauseButton) {
				t.Errorf("pause button reached the service as %s, want %s", describeBool(got.PauseButton), describeBool(tc.pauseButton))
			}
			if !resp.Body.Success {
				t.Error("success = false, want true")
			}
			if resp.Body.NameplateMotion != stored.Motion || resp.Body.NameplatePauseButton != stored.PauseButton {
				t.Errorf("response = (%v, %v), want the stored (%v, %v)",
					resp.Body.NameplateMotion, resp.Body.NameplatePauseButton, stored.Motion, stored.PauseButton)
			}
		})
	}
}

// A failed write is ours, so it is a 5xx whose detail stays in the log.
func TestSetNameplatePreferencesHandler_ServiceError(t *testing.T) {
	h := userPrefsHandler(&testhelpers.MockUserService{
		SetNameplatePreferencesFn: func(uint, authm.NameplatePreferencesUpdate) (authm.NameplatePreferences, error) {
			return authm.NameplatePreferences{}, errors.New("pq: connection refused")
		},
	})

	on := true
	req := &SetNameplatePreferencesRequest{}
	req.Body.NameplatePauseButton = &on
	_, err := h.SetNameplatePreferencesHandler(authedPrefsCtx(), req)
	testhelpers.AssertHumaError(t, err, 500)
	if strings.Contains(err.Error(), "connection refused") {
		t.Errorf("the driver error reached the client: %q", err.Error())
	}
}

// describeBool renders an optional bool by value, so a comparison checks what
// reached the service rather than which pointer carried it.
func describeBool(b *bool) string {
	if b == nil {
		return "absent"
	}
	return strconv.FormatBool(*b)
}
