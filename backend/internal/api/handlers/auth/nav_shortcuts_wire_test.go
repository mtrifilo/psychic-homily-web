package auth

import (
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
)

// The handler unit tests hand the handler an already-decoded document, so they
// never see the two things huma does on the wire that this endpoint's contract
// rests on: its schema check runs BEFORE the handler, and its encoder decides
// whether an empty list survives into the response. These send real requests.

// navShortcutsWire is a huma API serving the two endpoints, with a stand-in
// service that records every document that reached it.
type navShortcutsWire struct {
	api      humatest.TestAPI
	received []*authm.NavShortcuts
}

func newNavShortcutsWire(t *testing.T) *navShortcutsWire {
	t.Helper()
	wire := &navShortcutsWire{}
	// The stand-in applies the real rules. A document the schema lets through
	// that the service would refuse then answers 422 with a recorded call,
	// instead of passing because a permissive mock accepted it.
	h := userPrefsHandler(&testhelpers.MockUserService{
		SetNavShortcutsFn: func(_ uint, shortcuts *authm.NavShortcuts) (*authm.NavShortcuts, error) {
			wire.received = append(wire.received, shortcuts)
			if err := shortcuts.Validate(); err != nil {
				return nil, err
			}
			return shortcuts, nil
		},
	})

	api, withUser := newWireTestAPI(t)
	huma.Register(api, huma.Operation{
		OperationID: "put-nav-shortcuts",
		Method:      http.MethodPut,
		Path:        "/auth/preferences/nav-shortcuts",
		Middlewares: withUser,
	}, h.SetNavShortcutsHandler)
	huma.Register(api, huma.Operation{
		OperationID: "delete-nav-shortcuts",
		Method:      http.MethodDelete,
		Path:        "/auth/preferences/nav-shortcuts",
		Middlewares: withUser,
	}, h.ClearNavShortcutsHandler)
	wire.api = api
	return wire
}

// put sends one document and returns the status and the decoded body.
func (w *navShortcutsWire) put(t *testing.T, document map[string]any) (int, map[string]any) {
	t.Helper()
	resp := w.api.Put("/auth/preferences/nav-shortcuts", document)
	return resp.Code, decodeWireBody(t, resp.Body.Bytes())
}

// An empty top bar is a choice, not the default. It has to arrive as an empty
// list and leave as one; an encoder that dropped it would hand the client back
// "the default links" for a bar the person had just emptied.
func TestNavShortcutsWire_EmptyTopBarSurvivesBothDirections(t *testing.T) {
	wire := newNavShortcutsWire(t)

	status, body := wire.put(t, map[string]any{"version": 1, "top_bar": []string{}})

	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %v", status, body)
	}
	if len(wire.received) != 1 {
		t.Fatalf("expected one document at the service, got %d", len(wire.received))
	}
	got := wire.received[0]
	if got.TopBar == nil || len(got.TopBar) != 0 {
		t.Errorf("the service must receive an empty list, got %#v", got.TopBar)
	}
	if got.BottomBar != nil {
		t.Errorf("an absent bottom bar must reach the service as nil, got %#v", got.BottomBar)
	}

	document, _ := body["nav_shortcuts"].(map[string]any)
	topBar, present := document["top_bar"]
	if list, isList := topBar.([]any); !present || !isList || len(list) != 0 {
		t.Errorf("the response must carry top_bar as an empty list, got %#v (present: %v)", topBar, present)
	}
	if _, present := document["bottom_bar"]; present {
		t.Errorf("a bar at its default must be left out of the response, got %v", document)
	}
}

// The generated client types each list as nullable, so null is a request a
// client can send. It means what leaving the key out means.
func TestNavShortcutsWire_NullBarMeansDefault(t *testing.T) {
	wire := newNavShortcutsWire(t)

	status, body := wire.put(t, map[string]any{
		"version":    1,
		"bottom_bar": nil,
		"top_bar":    []string{"atlas"},
	})

	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %v", status, body)
	}
	if len(wire.received) != 1 || wire.received[0].BottomBar != nil {
		t.Fatalf("a null bottom bar must reach the service as nil, got %+v", wire.received)
	}
	document, _ := body["nav_shortcuts"].(map[string]any)
	if _, present := document["bottom_bar"]; present {
		t.Errorf("a bar at its default must be left out of the response, got %v", document)
	}
}

// The size rules, the required version and the closed key set are stated in
// the schema, so huma answers these itself and the service is never asked.
func TestNavShortcutsWire_SchemaRefusesBeforeTheService(t *testing.T) {
	cases := []struct {
		name     string
		document map[string]any
	}{
		{"two bottom tabs", map[string]any{"version": 1, "bottom_bar": []string{"shows", "atlas"}}},
		{"four bottom tabs", map[string]any{"version": 1, "bottom_bar": []string{"shows", "atlas", "radio", "browse"}}},
		{"an empty bottom bar", map[string]any{"version": 1, "bottom_bar": []string{}}},
		{"seven top links", map[string]any{"version": 1, "top_bar": []string{"a", "b", "c", "d", "e", "f", "g"}}},
		{"no version", map[string]any{"top_bar": []string{"atlas"}}},
		{"a key the document does not have", map[string]any{"version": 1, "side_bar": []string{"atlas"}}},
		{"an id that is not a string", map[string]any{"version": 1, "top_bar": []any{7}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wire := newNavShortcutsWire(t)

			status, body := wire.put(t, tc.document)

			if status != http.StatusUnprocessableEntity {
				t.Errorf("status = %d, want 422; body: %v", status, body)
			}
			if len(wire.received) != 0 {
				t.Errorf("the service must not be asked, got %+v", wire.received[0])
			}
		})
	}
}

// The rules this schema does not state pass huma and are refused by the
// service: the id format, which huma cannot tag on a string list, and the
// version value and uniqueness, which are left to Validate so the rejection
// names the rule. The client must still get a 422 with that reason, not a 500.
func TestNavShortcutsWire_ServiceRulesAnswer422WithTheReason(t *testing.T) {
	cases := []struct {
		name     string
		document map[string]any
		reason   string
	}{
		{"an unsupported version", map[string]any{"version": 2, "top_bar": []string{"atlas"}}, "unsupported version 2"},
		{"a malformed id", map[string]any{"version": 1, "top_bar": []string{"Atlas"}}, "lowercase letters"},
		{"a link listed twice", map[string]any{"version": 1, "top_bar": []string{"atlas", "atlas"}}, "twice"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wire := newNavShortcutsWire(t)

			status, body := wire.put(t, tc.document)

			if status != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422; body: %v", status, body)
			}
			if len(wire.received) != 1 {
				t.Errorf("expected the document to reach the service, got %d calls", len(wire.received))
			}
			if detail, _ := body["detail"].(string); !strings.Contains(detail, tc.reason) {
				t.Errorf("detail = %q, want it to name the rule (%q)", detail, tc.reason)
			}
		})
	}
}

// A reset reports no document at all, which is the client's signal to render
// the default bars. A null or empty nav_shortcuts would be a third state the
// contract does not have.
func TestNavShortcutsWire_ResetLeavesTheDocumentOut(t *testing.T) {
	wire := newNavShortcutsWire(t)

	resp := wire.api.Delete("/auth/preferences/nav-shortcuts")

	requireWireSuccess(t, resp)
	if _, present := decodeWireBody(t, resp.Body.Bytes())["nav_shortcuts"]; present {
		t.Errorf("a reset must leave nav_shortcuts out, got %s", resp.Body.String())
	}
}
