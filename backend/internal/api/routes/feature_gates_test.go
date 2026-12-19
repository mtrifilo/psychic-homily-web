package routes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/go-chi/chi/v5"

	"psychic-homily-backend/internal/config"
	engagementm "psychic-homily-backend/internal/models/engagement"
)

// hiddenFeatureRouteShape matches every path that reads or writes comments,
// field notes or comment subscriptions. A new route of that shape must be
// gated or listed in hiddenFeatureUngatedRoutes with its reason.
var hiddenFeatureRouteShape = regexp.MustCompile(`comment|field-notes|^/entities/\{entity_type\}/\{entity_id\}/(subscribe|mark-read)`)

// hiddenFeatureUngatedRoutes stay reachable while both features are off.
var hiddenFeatureUngatedRoutes = map[string]string{
	// Moderation stays, so an admin can act on what was written before.
	"GET /admin/comments/pending":                 "moderation",
	"POST /admin/comments/{comment_id}/hide":      "moderation",
	"POST /admin/comments/{comment_id}/restore":   "moderation",
	"POST /admin/comments/{comment_id}/approve":   "moderation",
	"POST /admin/comments/{comment_id}/reject":    "moderation",
	"GET /admin/comments/{comment_id}/edits":      "moderation",
	"PATCH /auth/preferences/comment-notifications": "a preference on the account, writes no comment",
	// An unsubscribe link already sent by email must keep working.
	"POST /unsubscribe/comment-subscription": "unsubscribe link in sent email",
}

// Every route of the comment and field-note shape is either gated (carries
// its feature in the operation metadata) or deliberately left open above.
// The walk is over the BUILT router's OpenAPI document, so a route added
// anywhere is seen.
func TestHiddenFeatureRouteInventory(t *testing.T) {
	cfg := testConfig()
	api := SetupRoutes(chi.NewRouter(), testContainer(cfg), cfg)

	var gated, missing []string
	seenUngated := map[string]bool{}
	for path, item := range api.OpenAPI().Paths {
		if !hiddenFeatureRouteShape.MatchString(path) {
			continue
		}
		for method, op := range pathOperations(item) {
			key := method + " " + path
			if _, open := hiddenFeatureUngatedRoutes[key]; open {
				seenUngated[key] = true
				if op.Metadata[hiddenFeatureMetadataKey] != nil {
					t.Errorf("%s is listed as ungated but carries a feature gate", key)
				}
				continue
			}
			if op.Metadata[hiddenFeatureMetadataKey] == nil {
				missing = append(missing, key)
				continue
			}
			gated = append(gated, key)
		}
	}
	sort.Strings(missing)
	for _, key := range missing {
		t.Errorf("%s reads or writes a hidden feature but has no feature gate; gate it or list it in hiddenFeatureUngatedRoutes", key)
	}
	for key := range hiddenFeatureUngatedRoutes {
		if !seenUngated[key] {
			t.Errorf("hiddenFeatureUngatedRoutes lists %s, which is not registered", key)
		}
	}
	// The ticket's own list: these must be among the gated routes.
	for _, key := range []string{
		"GET /entities/{entity_type}/{entity_id}/comments",
		"POST /entities/{entity_type}/{entity_id}/comments",
		"GET /comments/{comment_id}",
		"POST /comments/{entity_id}/report",
		"GET /shows/{show_id}/field-notes",
		"POST /shows/{show_id}/field-notes",
		"GET /venues/{venue_id}/field-notes",
		"GET /users/{username}/field-notes",
	} {
		if !contains(gated, key) {
			t.Errorf("%s is not gated", key)
		}
	}
	if len(gated) < 20 {
		t.Errorf("only %d gated routes found; the shape regexp no longer matches the family", len(gated))
	}
}

func pathOperations(item *huma.PathItem) map[string]*huma.Operation {
	ops := map[string]*huma.Operation{}
	for method, op := range map[string]*huma.Operation{
		http.MethodGet: item.Get, http.MethodPost: item.Post, http.MethodPut: item.Put,
		http.MethodPatch: item.Patch, http.MethodDelete: item.Delete,
	} {
		if op != nil {
			ops[method] = op
		}
	}
	return ops
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// With both switches off the public reads answer the gate's 404; with both on
// the same requests reach their handlers (which, with no database, fail with
// something other than the gate's answer). An admin moderation route is not
// gated either way.
func TestHiddenFeaturePublicReadsThroughTheRouter(t *testing.T) {
	reads := []string{
		"/entities/show/1/comments",
		"/comments/1",
		"/comments/1/thread",
		"/shows/1/field-notes",
		"/venues/1/field-notes",
		"/users/someone/field-notes",
	}

	off := testConfig()
	off.Features = config.FeaturesConfig{}
	offRouter := chi.NewRouter()
	SetupRoutes(offRouter, testContainer(off), off)

	on := testConfig()
	onRouter := chi.NewRouter()
	SetupRoutes(onRouter, testContainer(on), on)

	for _, path := range reads {
		status, body := getRequest(t, offRouter, path, "")
		if status != http.StatusNotFound || errorDetail(t, body) != featureOffMessage {
			t.Errorf("off: GET %s = %d %s, want 404 with detail %q", path, status, body, featureOffMessage)
		}
		status, body = getRequest(t, onRouter, path, "")
		if status == http.StatusNotFound && errorDetail(t, body) == featureOffMessage {
			t.Errorf("on: GET %s answered the gate's 404", path)
		}
	}

	status, body := getRequest(t, offRouter, "/admin/comments/pending", "")
	if status != http.StatusUnauthorized {
		t.Errorf("off: GET /admin/comments/pending = %d %s, want 401 (auth, not the gate)", status, body)
	}
}

func errorDetail(t *testing.T, body []byte) string {
	t.Helper()
	var model struct {
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &model)
	return model.Detail
}

type fakeThreadKinds map[uint]engagementm.CommentKind

var errThreadKindLookup = errors.New("lookup failed")

func (f fakeThreadKinds) ThreadKind(id uint) (engagementm.CommentKind, bool, error) {
	if id == 99 {
		return "", false, errThreadKindLookup
	}
	kind, ok := f[id]
	return kind, ok, nil
}

// The comment-id routes serve both features. With exactly one switch on, the
// thread's root decides; a hidden comment answers what a missing one does.
func TestCommentThreadGate(t *testing.T) {
	threads := fakeThreadKinds{
		1: engagementm.CommentKindComment,
		2: engagementm.CommentKindFieldNote,
	}
	type result struct {
		status int
		detail string
	}
	reached := result{http.StatusOK, ""}
	hidden := result{http.StatusNotFound, "comment not found"}
	off := result{http.StatusNotFound, featureOffMessage}

	cases := []struct {
		name     string
		features config.FeaturesConfig
		id       string
		want     result
	}{
		{"both on, comment", config.FeaturesConfig{Discussions: true, FieldNotes: true}, "1", reached},
		{"both on, field note", config.FeaturesConfig{Discussions: true, FieldNotes: true}, "2", reached},
		{"both off, comment", config.FeaturesConfig{}, "1", off},
		{"both off, missing", config.FeaturesConfig{}, "7", off},
		{"discussions only, comment", config.FeaturesConfig{Discussions: true}, "1", reached},
		{"discussions only, field note", config.FeaturesConfig{Discussions: true}, "2", hidden},
		{"field notes only, comment", config.FeaturesConfig{FieldNotes: true}, "1", hidden},
		{"field notes only, field note", config.FeaturesConfig{FieldNotes: true}, "2", reached},
		{"one on, missing id goes to the handler", config.FeaturesConfig{FieldNotes: true}, "7", reached},
		{"one on, unparsable id goes to the handler", config.FeaturesConfig{FieldNotes: true}, "x", reached},
		{"one on, lookup failure", config.FeaturesConfig{FieldNotes: true}, "99", result{http.StatusInternalServerError, "Failed to fetch comment"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, api := humatest.New(t, huma.DefaultConfig("feature-gates", "1.0.0"))
			gates := featureGates{api: api, features: c.features, threads: threads}
			huma.Get(api, "/comments/{comment_id}", func(context.Context, *struct {
				CommentID string `path:"comment_id"`
			}) (*struct{}, error) {
				return &struct{}{}, nil
			}, gates.commentThread("comment_id", commentNotFoundDetail))

			req := httptest.NewRequest(http.MethodGet, "/comments/"+c.id, nil)
			w := httptest.NewRecorder()
			api.Adapter().ServeHTTP(w, req)

			got := result{w.Code, ""}
			if w.Code != http.StatusOK && w.Code != http.StatusNoContent {
				got.detail = errorDetail(t, w.Body.Bytes())
			}
			if got.status == http.StatusNoContent {
				got.status = http.StatusOK
			}
			if got != c.want {
				t.Errorf("GET /comments/%s = %+v (%s), want %+v", c.id, got, strings.TrimSpace(w.Body.String()), c.want)
			}
		})
	}
}

// The detail a hidden comment gets is the one the report route gives a
// comment id nobody has used, so the gate is no existence oracle there either.
func TestCommentReportNotFoundDetailMatchesTheService(t *testing.T) {
	if got, want := commentReportNotFoundDetail(5), "entity not found: comment 5"; got != want {
		t.Errorf("commentReportNotFoundDetail(5) = %q, want %q", got, want)
	}
}
