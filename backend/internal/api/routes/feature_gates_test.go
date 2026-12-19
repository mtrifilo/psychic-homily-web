package routes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/go-chi/chi/v5"

	handlershared "psychic-homily-backend/internal/api/handlers/shared"
	"psychic-homily-backend/internal/config"
	apperrors "psychic-homily-backend/internal/errors"
	engagementm "psychic-homily-backend/internal/models/engagement"
)

// hiddenFeatureRouteShape matches, by path spelling, the routes that read or
// write comments, field notes, comment subscriptions or their preferences. A
// new route of that shape must be gated or listed in hiddenFeatureUngatedRoutes
// with its reason; a route of the family spelled otherwise is not seen, so
// name new ones after what they serve.
var hiddenFeatureRouteShape = regexp.MustCompile(`comment|field-notes|reply-permission|mention|^/entities/\{entity_type\}/\{entity_id\}/(subscribe|mark-read)`)

// hiddenFeatureUngatedRoutes stay reachable while both features are off.
var hiddenFeatureUngatedRoutes = map[string]string{
	// Moderation stays, so an admin can act on what was written before.
	"GET /admin/comments/pending":                 "moderation",
	"POST /admin/comments/{comment_id}/hide":      "moderation",
	"POST /admin/comments/{comment_id}/restore":   "moderation",
	"POST /admin/comments/{comment_id}/approve":   "moderation",
	"POST /admin/comments/{comment_id}/reject":    "moderation",
	"GET /admin/comments/{comment_id}/edits":      "moderation",
	"PATCH /auth/preferences/comment-notifications":    "a preference on the account, writes no comment",
	"PATCH /auth/preferences/default-reply-permission": "a preference on the account, writes no comment",
	// An unsubscribe link already sent by email must keep working.
	"POST /unsubscribe/comment-subscription": "unsubscribe link in sent email",
	"POST /unsubscribe/mention":              "unsubscribe link in sent email",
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
	// The routes each feature is known by must be among the gated ones, so a
	// shape regexp that stops matching the family fails here.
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
		if !slices.Contains(gated, key) {
			t.Errorf("%s is not gated", key)
		}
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
	both := config.FeaturesConfig{Discussions: true, FieldNotes: true}
	none := config.FeaturesConfig{}
	discussionsOnly := config.FeaturesConfig{Discussions: true}
	fieldNotesOnly := config.FeaturesConfig{FieldNotes: true}

	cases := []struct {
		name     string
		features config.FeaturesConfig
		id       string
		want     result
	}{
		{"both on, comment", both, "1", reached},
		{"both on, field note", both, "2", reached},
		{"both off, comment", none, "1", off},
		{"both off, missing", none, "7", off},
		{"discussions only, comment", discussionsOnly, "1", reached},
		{"discussions only, field note", discussionsOnly, "2", hidden},
		{"field notes only, comment", fieldNotesOnly, "1", hidden},
		{"field notes only, field note", fieldNotesOnly, "2", reached},
		{"one on, missing id goes to the handler", fieldNotesOnly, "7", reached},
		{"one on, unparsable id goes to the handler", fieldNotesOnly, "x", reached},
		{"one on, lookup failure", fieldNotesOnly, "99", result{http.StatusInternalServerError, "Failed to fetch comment"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, api := humatest.New(t, huma.DefaultConfig("feature-gates", "1.0.0"))
			gates := featureGates{api: api, features: c.features, threads: threads}
			huma.Get(api, "/comments/{comment_id}", func(context.Context, *struct {
				CommentID string `path:"comment_id"`
			}) (*struct{ Body string }, error) {
				return &struct{ Body string }{Body: "reached"}, nil
			}, gates.commentThread("comment_id", commentNotFoundDetail))

			req := httptest.NewRequest(http.MethodGet, "/comments/"+c.id, nil)
			w := httptest.NewRecorder()
			api.Adapter().ServeHTTP(w, req)

			got := result{w.Code, ""}
			if w.Code >= http.StatusBadRequest {
				got.detail = errorDetail(t, w.Body.Bytes())
			}
			if got != c.want {
				t.Errorf("GET /comments/%s = %+v (%s), want %+v", c.id, got, strings.TrimSpace(w.Body.String()), c.want)
			}
		})
	}
}

// A hidden comment must get the detail the handlers give a comment id nobody
// has used, or the gate tells the two apart. The handlers build that answer
// through the shared mappers, so the gate's copies are checked against them.
func TestCommentNotFoundDetailsMatchTheHandlers(t *testing.T) {
	cases := []struct {
		name    string
		gate    string
		handler error
	}{
		{"comment routes", commentNotFoundDetail(5), handlershared.MapCommentError(apperrors.ErrCommentNotFound())},
		{"vote routes", commentNotFoundDetail(5), handlershared.MapCommentVoteError(apperrors.ErrCommentVoteCommentNotFound())},
		{"thread route", commentThreadNotFoundDetail(5), handlershared.MapCommentError(apperrors.ErrCommentThreadRootNotFound())},
		{"comment report route", commentReportNotFoundDetail(5),
			handlershared.MapEntityReportError(apperrors.ErrEntityReportEntityNotFound("comment", 5))},
	}
	for _, c := range cases {
		body, err := json.Marshal(c.handler)
		if err != nil {
			t.Fatalf("%s: marshal handler error: %v", c.name, err)
		}
		var status huma.StatusError
		if !errors.As(c.handler, &status) || status.GetStatus() != http.StatusNotFound {
			t.Errorf("%s: handler answers %v, want a 404", c.name, c.handler)
		}
		if got := errorDetail(t, body); got != c.gate {
			t.Errorf("%s: gate detail %q, handler detail %q", c.name, c.gate, got)
		}
	}
}
