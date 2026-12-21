package sources

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"psychic-homily-backend/internal/services/sourceregistry"
	"psychic-homily-backend/internal/testutil"
)

// These send real requests through huma to a real database, so they cover
// what the service tests cannot: the schema check that runs before a handler,
// how a JSON null or an omitted fetch_config arrives, and which fields the
// responses carry.

func newSourcesWire(t *testing.T) humatest.TestAPI {
	t.Helper()
	testDB := testutil.SetupTestPostgres(t)
	t.Cleanup(testDB.Cleanup)

	h := NewSourceHandler(sourceregistry.NewSourceConfigService(testDB.DB))
	_, api := humatest.New(t)
	huma.Get(api, "/admin/sources", h.ListStaleHandler)
	huma.Get(api, "/admin/sources/{entity_type}/{entity_id}", h.GetHandler)
	huma.Put(api, "/admin/sources", h.RegisterHandler)
	huma.Put(api, "/admin/sources/recipe", h.SetRecipeHandler)
	huma.Post(api, "/admin/sources/refresh", h.RefreshHandler)
	huma.Post(api, "/admin/sources/failure", h.FailHandler)
	return api
}

func decodeSource(t *testing.T, code int, body []byte, wantCode int) map[string]any {
	t.Helper()
	if code != wantCode {
		t.Fatalf("status = %d, want %d; body: %s", code, wantCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode body: %v; body: %s", err, body)
	}
	return out
}

func TestSourcesWire(t *testing.T) {
	api := newSourcesWire(t)
	const url = "https://venue.example.com/calendar"
	register := map[string]any{"entity_type": "venue", "entity_id": 7, "source_url": url}

	get := func(t *testing.T) map[string]any {
		t.Helper()
		resp := api.Get("/admin/sources/venue/7")
		return decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
	}

	t.Run("a recipe set over the wire is returned by both reads", func(t *testing.T) {
		resp := api.Put("/admin/sources", register)
		decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)

		resp = api.Put("/admin/sources/recipe", map[string]any{
			"entity_type": "venue", "entity_id": 7, "fetch_kind": "test_kind_a",
			"fetch_config": map[string]any{"id": json.Number("12345678901234567890"), "rooms": map[string]any{"main": 7}},
		})
		set := decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
		if set["fetch_kind"] != "test_kind_a" || set["recipe_checked_at"] == nil {
			t.Fatalf("recipe response missing fields: %v", set)
		}

		resp = api.Get("/admin/sources/venue/7")
		one := decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
		if one["fetch_kind"] != "test_kind_a" || one["fetch_config"] == nil {
			t.Fatalf("GET one missing recipe: %v", one)
		}
		// Checked on the raw body: decoding into a map would round the id itself.
		if !bytes.Contains(resp.Body.Bytes(), []byte(`"id":12345678901234567890`)) {
			t.Fatalf("GET one did not keep the id's digits: %s", resp.Body.Bytes())
		}

		resp = api.Get("/admin/sources")
		var list struct {
			Sources []map[string]any `json:"sources"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &list); err != nil || len(list.Sources) != 1 {
			t.Fatalf("GET list: %v, body %s", err, resp.Body.Bytes())
		}
		if list.Sources[0]["fetch_kind"] != "test_kind_a" || list.Sources[0]["fetch_config"] == nil {
			t.Fatalf("GET list row missing recipe: %v", list.Sources[0])
		}
	})

	t.Run("re-registering with only a URL keeps the recipe", func(t *testing.T) {
		resp := api.Put("/admin/sources", register)
		out := decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
		if out["fetch_kind"] != "test_kind_a" || out["fetch_config"] == nil || out["recipe_checked_at"] == nil {
			t.Fatalf("register erased the recipe: %v", out)
		}
	})

	t.Run("a failure stores its reason and a refresh clears it", func(t *testing.T) {
		resp := api.Post("/admin/sources/failure", map[string]any{"entity_type": "venue", "entity_id": 7, "reason": "HTTP 403"})
		out := decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
		if out["consecutive_failures"] != float64(1) || out["last_failure_reason"] != "HTTP 403" {
			t.Fatalf("failure not recorded: %v", out)
		}

		resp = api.Post("/admin/sources/refresh", map[string]any{"entity_type": "venue", "entity_id": 7})
		out = decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
		if out["consecutive_failures"] != float64(0) || out["last_failure_reason"] != nil {
			t.Fatalf("refresh did not clear failure state: %v", out)
		}
		if out["fetch_kind"] != "test_kind_a" {
			t.Fatalf("refresh changed the recipe: %v", out)
		}
	})

	t.Run("a null or omitted config stores none", func(t *testing.T) {
		for name, body := range map[string]map[string]any{
			"null":    {"entity_type": "venue", "entity_id": 7, "fetch_kind": "test_kind_b", "fetch_config": nil},
			"omitted": {"entity_type": "venue", "entity_id": 7, "fetch_kind": "test_kind_b"},
		} {
			api.Put("/admin/sources/recipe", map[string]any{
				"entity_type": "venue", "entity_id": 7, "fetch_kind": "test_kind_a", "fetch_config": map[string]any{"a": 1},
			})
			resp := api.Put("/admin/sources/recipe", body)
			out := decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
			if out["fetch_kind"] != "test_kind_b" || out["fetch_config"] != nil {
				t.Fatalf("%s: %v", name, out)
			}
		}
	})

	t.Run("an event list stamped over the wire is returned only by the read of one source", func(t *testing.T) {
		if v, has := get(t)["last_events"]; !has || v != nil {
			t.Fatalf("a source never stamped with a list: last_events present=%v value=%v", has, v)
		}
		event := map[string]any{"key": "id:1518071", "date": "2026-12-26", "hash": strings.Repeat("a", 64), "title": "Kat Edmonson"}
		resp := api.Post("/admin/sources/refresh", map[string]any{
			"entity_type": "venue", "entity_id": 7, "content_hash": strings.Repeat("b", 64), "events": []any{event},
		})
		stamped := decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
		if _, has := stamped["last_events"]; has {
			t.Fatalf("the refresh response carries the list: %v", stamped)
		}

		one := get(t)
		list, ok := one["last_events"].([]any)
		if !ok || len(list) != 1 {
			t.Fatalf("GET one last_events = %v", one["last_events"])
		}
		if got := list[0].(map[string]any); got["key"] != event["key"] || got["date"] != event["date"] || got["hash"] != event["hash"] || got["title"] != event["title"] {
			t.Fatalf("GET one event = %v, want %v", got, event)
		}

		resp = api.Get("/admin/sources")
		var rows struct {
			Sources []map[string]any `json:"sources"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &rows); err != nil || len(rows.Sources) != 1 {
			t.Fatalf("GET list: %v, body %s", err, resp.Body.Bytes())
		}
		if _, has := rows.Sources[0]["last_events"]; has {
			t.Fatalf("GET list row carries the list: %v", rows.Sources[0])
		}

		resp = api.Post("/admin/sources/refresh", map[string]any{"entity_type": "venue", "entity_id": 7, "events": []any{}})
		decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
		if got, ok := get(t)["last_events"].([]any); !ok || len(got) != 0 {
			t.Fatalf("an empty list stamped over the wire reads back as %v", get(t)["last_events"])
		}

		for name, body := range map[string]map[string]any{
			"null":    {"entity_type": "venue", "entity_id": 7, "events": nil},
			"omitted": {"entity_type": "venue", "entity_id": 7},
		} {
			resp = api.Post("/admin/sources/refresh", map[string]any{"entity_type": "venue", "entity_id": 7, "events": []any{event}})
			decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
			resp = api.Post("/admin/sources/refresh", body)
			decodeSource(t, resp.Code, resp.Body.Bytes(), http.StatusOK)
			if v, has := get(t)["last_events"]; !has || v != nil {
				t.Fatalf("%s: after a stamp without a list, last_events present=%v value=%v", name, has, v)
			}
		}
	})

	t.Run("refusals", func(t *testing.T) {
		stampEvents := func(events []any) int {
			return api.Post("/admin/sources/refresh", map[string]any{"entity_type": "venue", "entity_id": 7, "events": events}).Code
		}
		cases := []struct {
			name   string
			do     func() int
			status int
		}{
			{"read of an unregistered source", func() int { return api.Get("/admin/sources/venue/999").Code }, http.StatusNotFound},
			{"read with an entity type outside the enum", func() int { return api.Get("/admin/sources/show/7").Code }, http.StatusUnprocessableEntity},
			{"recipe for an unregistered source", func() int {
				return api.Put("/admin/sources/recipe", map[string]any{"entity_type": "venue", "entity_id": 999, "fetch_kind": "k"}).Code
			}, http.StatusNotFound},
			{"kind outside the pattern", func() int {
				return api.Put("/admin/sources/recipe", map[string]any{"entity_type": "venue", "entity_id": 7, "fetch_kind": "Bad Kind"}).Code
			}, http.StatusUnprocessableEntity},
			{"config that is not an object", func() int {
				return api.Put("/admin/sources/recipe", map[string]any{"entity_type": "venue", "entity_id": 7, "fetch_kind": "k", "fetch_config": []int{1}}).Code
			}, http.StatusUnprocessableEntity},
			{"event with a malformed date", func() int {
				return stampEvents([]any{map[string]any{"key": "id:1", "date": "2027-1-1", "hash": strings.Repeat("a", 64), "title": ""}})
			}, http.StatusUnprocessableEntity},
			{"event with a date that is not a real day", func() int {
				return stampEvents([]any{map[string]any{"key": "id:1", "date": "2027-02-30", "hash": strings.Repeat("a", 64), "title": ""}})
			}, http.StatusUnprocessableEntity},
			{"event with a key outside the pattern", func() int {
				return stampEvents([]any{map[string]any{"key": "id 1", "date": "2027-01-01", "hash": strings.Repeat("a", 64), "title": ""}})
			}, http.StatusUnprocessableEntity},
			{"event with a short hash", func() int {
				return stampEvents([]any{map[string]any{"key": "id:1", "date": "2027-01-01", "hash": "abc", "title": ""}})
			}, http.StatusUnprocessableEntity},
			{"event with no title field", func() int {
				return stampEvents([]any{map[string]any{"key": "id:1", "date": "2027-01-01", "hash": strings.Repeat("a", 64)}})
			}, http.StatusUnprocessableEntity},
			{"more events than the limit", func() int {
				events := make([]any, sourceregistry.MaxSourceEvents+1)
				for i := range events {
					events[i] = map[string]any{"key": fmt.Sprintf("id:%d", i), "date": "2027-01-01", "hash": strings.Repeat("a", 64), "title": ""}
				}
				return stampEvents(events)
			}, http.StatusUnprocessableEntity},
		}
		for _, tc := range cases {
			if got := tc.do(); got != tc.status {
				t.Errorf("%s: status = %d, want %d", tc.name, got, tc.status)
			}
		}
		if got := get(t); got["fetch_kind"] != "test_kind_b" {
			t.Errorf("a refused write changed the row: %v", got)
		}
	})
}
