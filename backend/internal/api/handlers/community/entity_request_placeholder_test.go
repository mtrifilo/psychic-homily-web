package community

import (
	"encoding/json"
	"testing"
	"time"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
	communitym "psychic-homily-backend/internal/models/community"
)

// A row queued under a placeholder name is refused while still pending; after
// the claim nothing could create it or correct it.
func TestAdminDecide_RejectsPlaceholderArtistBeforeClaiming(t *testing.T) {
	payload := json.RawMessage(`{"name":"TBA"}`)
	queued := pendingRequest(61, "artist")
	queued.Payload = &payload
	h := NewEntityRequestHandler(
		&testhelpers.MockEntityRequestService{
			GetRequestFn: func(uint) (*communitym.EntityRequest, error) { return queued, nil },
			DecideFn: func(uint, uint, communitym.EntityRequestDecisionState, *string, *time.Time) (*communitym.EntityRequest, error) {
				t.Fatal("the row must not be claimed")
				return nil, nil
			},
		},
		&testhelpers.MockEntityRequestFulfiller{},
		&testhelpers.MockAuditLogService{},
	)
	req := &AdminDecideEntityRequestRequest{ID: "61"}
	req.Body.Decision = "approved"
	_, err := h.AdminDecideEntityRequestHandler(erAdminCtx(), req)
	testhelpers.AssertHumaError(t, err, 422)
}

func TestValidatePayloadArtistName(t *testing.T) {
	for _, tc := range []struct {
		entityType, payload string
		refused             bool
	}{
		{"artist", `{"name":"Various Artists"}`, true},
		{"artist", `{"name":" unknown "}`, true},
		{"artist", `{"name":"The Unknown"}`, false},
		{"label", `{"name":"Unknown"}`, false},
	} {
		err := validatePayloadArtistName(tc.entityType, json.RawMessage(tc.payload))
		if (err != nil) != tc.refused {
			t.Errorf("%s %s: err = %v, want refused=%v", tc.entityType, tc.payload, err, tc.refused)
		}
	}
}

func TestCreateEntityRequest_PlaceholderArtist422AtSubmit(t *testing.T) {
	h := NewEntityRequestHandler(
		&testhelpers.MockEntityRequestService{
			CreateRequestFn: func(*authm.User, string, []byte, string, []byte, bool) (*communitym.EntityRequest, *communitym.SupersededSubmission, error) {
				t.Fatal("the request must not be stored")
				return nil, nil, nil
			},
		},
		&testhelpers.MockEntityRequestFulfiller{},
		&testhelpers.MockAuditLogService{},
	)
	req := &CreateEntityRequestRequest{}
	req.Body.EntityType = "artist"
	req.Body.Payload = json.RawMessage(`{"name":"Unknown"}`)
	_, err := h.CreateEntityRequestHandler(erUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 422)
}
