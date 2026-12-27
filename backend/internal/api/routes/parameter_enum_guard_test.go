package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// closedSetParameterNames are the query and path parameter names that nearly
// always carry a fixed vocabulary.
var closedSetParameterNames = map[string]bool{
	"status":      true,
	"entity_type": true,
	"type":        true,
	"kind":        true,
	"state":       true,
}

// Why a parameter with one of those names declares no enum. Only openRegion is
// permanent. Every other reason records what an unknown value gets today, which
// declaring the set would turn into a 422.
const (
	openRegion = "open by design: a state or region, compared with the stored text"

	unknownMatchesNothing = "undeclared closed set: an unknown value answers 200 with no rows"
	unknownIsServerError  = "undeclared closed set: an unknown value answers 500"
	unknownReadsAsEmpty   = "undeclared closed set: an unknown value answers 200 with the empty answer an unseen entity gets"
	unknownReadsAsMissing = "undeclared closed set: an unknown value answers 404 at the visibility gate, the same as a missing or hidden show or collection, on purpose"
	unknownIsNotFound     = "undeclared closed set: an unknown value answers 404"

	// The relationship_type column has no constraint, so its stored values are
	// not proven to be the declared constants.
	relationshipMatchesNothing = "stored set not proven closed: an unknown value answers 200 with no rows"
	relationshipIsServerError  = "stored set not proven closed: an unknown value answers 500"
	relationshipIsNotFound     = "stored set not proven closed: an unknown value answers 404"
)

// parametersWithoutEnum is keyed by "METHOD path in name". Prefer an enum tag
// on a new parameter to an entry here.
var parametersWithoutEnum = map[string]string{
	"GET /admin/export/shows query state":  openRegion,
	"GET /admin/export/venues query state": openRegion,
	"GET /artists query state":             openRegion,
	"GET /festivals query state":           openRegion,
	"GET /labels query state":              openRegion,
	"GET /shows query state":               openRegion,
	"GET /shows/calendar query state":      openRegion,
	"GET /shows/months query state":        openRegion,
	"GET /shows/upcoming query state":      openRegion,
	"GET /venues query state":              openRegion,

	"GET /admin/audit-logs query entity_type":               unknownMatchesNothing,
	"GET /admin/entity-reports query entity_type":           unknownMatchesNothing,
	"GET /admin/entity-reports query status":                unknownMatchesNothing,
	"GET /admin/export/shows query status":                  unknownIsServerError,
	"GET /admin/pending-edits query entity_type":            unknownMatchesNothing,
	"GET /admin/pending-edits query status":                 unknownMatchesNothing,
	"GET /admin/shows query status":                         unknownIsServerError,
	"GET /auth/profile/contributions query entity_type":     unknownMatchesNothing,
	"GET /collections query entity_type":                    unknownMatchesNothing,
	"GET /crates query entity_type":                         unknownMatchesNothing,
	"GET /festivals query status":                           unknownMatchesNothing,
	"GET /labels query status":                              unknownMatchesNothing,
	"GET /requests query entity_type":                       unknownMatchesNothing,
	"GET /requests query status":                            unknownMatchesNothing,
	"GET /users/{username}/contributions query entity_type": unknownMatchesNothing,

	"GET /tags/{tag_id}/entities query entity_type": unknownIsServerError,

	"GET /entities/{entity_type}/{entity_id}/comments path entity_type":         unknownReadsAsEmpty,
	"GET /entities/{entity_type}/{entity_id}/subscribe/status path entity_type": unknownReadsAsEmpty,
	"GET /entities/{entity_type}/{entity_id}/tags path entity_type":             unknownReadsAsEmpty,

	"POST /entities/{entity_type}/{entity_id}/comments path entity_type":              unknownReadsAsMissing,
	"POST /entities/{entity_type}/{entity_id}/mark-read path entity_type":             unknownReadsAsMissing,
	"POST /entities/{entity_type}/{entity_id}/subscribe path entity_type":             unknownReadsAsMissing,
	"POST /entities/{entity_type}/{entity_id}/tags path entity_type":                  unknownReadsAsMissing,
	"DELETE /entities/{entity_type}/{entity_id}/tags/{tag_id} path entity_type":       unknownReadsAsMissing,
	"POST /tags/{tag_id}/entities/{entity_type}/{entity_id}/votes path entity_type":   unknownReadsAsMissing,
	"DELETE /tags/{tag_id}/entities/{entity_type}/{entity_id}/votes path entity_type": unknownReadsAsMissing,

	"HEAD /entities/{entity_type}/{entity_id}/exists path entity_type": unknownIsNotFound,

	"GET /artists/{artist_id}/related query type":                           relationshipMatchesNothing,
	"DELETE /artists/relationships/{source_id}/{target_id} query type":      relationshipIsServerError,
	"DELETE /artists/relationships/{source_id}/{target_id}/vote query type": relationshipIsNotFound,
}

// Every query or path parameter in the served OpenAPI document whose name
// promises a closed set either declares its values or is listed in
// parametersWithoutEnum. Without the values the generated frontend types say
// string, and a misspelled value type-checks.
//
// The document is the one a non-development server serves, so a parameter on a
// route registered only in development is not seen here.
func TestClosedSetParametersDeclareTheirValues(t *testing.T) {
	rr := httptest.NewRecorder()
	newTestRouter(t).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json = %d, want 200", rr.Code)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name   string `json:"name"`
				In     string `json:"in"`
				Schema struct {
					Enum []any `json:"enum"`
				} `json:"schema"`
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &spec); err != nil {
		t.Fatalf("decode spec: %v", err)
	}

	declared := 0
	undeclared := map[string]bool{}
	for path, operations := range spec.Paths {
		for method, operation := range operations {
			for _, parameter := range operation.Parameters {
				if !closedSetParameterNames[parameter.Name] || (parameter.In != "query" && parameter.In != "path") {
					continue
				}
				if len(parameter.Schema.Enum) > 0 {
					declared++
					continue
				}
				key := strings.Join([]string{strings.ToUpper(method), path, parameter.In, parameter.Name}, " ")
				undeclared[key] = true
				if parametersWithoutEnum[key] == "" {
					t.Errorf("%s declares no allowed values: add an enum tag listing what the handler accepts, or an entry with a reason in parametersWithoutEnum", key)
				}
			}
		}
	}
	// A walk that reads the document wrongly finds neither kind.
	if declared == 0 {
		t.Error("no parameter in the served document declares an enum; the walk is not reading the schemas")
	}
	for key := range parametersWithoutEnum {
		if !undeclared[key] {
			t.Errorf("parametersWithoutEnum lists %s, which now declares its values or is not served; remove the entry", key)
		}
	}
}

// A declared set is enforced by the declaration, not only by the handler: the
// refusal names the parameter's location, which no handler check does. An
// optional filter sent empty still means no filter.
func TestDeclaredParameterValuesAreEnforced(t *testing.T) {
	router := newTestRouter(t)
	for _, tc := range []struct {
		target string
		// refusedAt is the location the refusal names, empty for an accepted value.
		refusedAt string
	}{
		{"/tags?entity_type=bogus", "query.entity_type"},
		{"/tags?entity_type=", ""},
		{"/tags?entity_type=collection", ""},
		{"/users/1/followers/list", "path.entity_type"},
		{"/radio-shows/1/followers/list", ""},
		{"/revisions/bogus/1", "path.entity_type"},
		{"/collections/entity/bogus/1", "path.entity_type"},
	} {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, tc.target, nil))
		if tc.refusedAt == "" {
			switch rr.Code {
			case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusUnprocessableEntity:
				t.Errorf("GET %s = %d, want the value accepted; body: %s", tc.target, rr.Code, rr.Body.String())
			}
			continue
		}
		if rr.Code != http.StatusUnprocessableEntity || !strings.Contains(rr.Body.String(), `"location":"`+tc.refusedAt+`"`) {
			t.Errorf("GET %s = %d, want 422 located at %s; body: %s", tc.target, rr.Code, tc.refusedAt, rr.Body.String())
		}
	}
}
