package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

type fakeRadioSearcher struct {
	calls     int
	lastQuery string
	lastLimit int
	resp      *contracts.RadioSearchResponse
	err       error
}

func (f *fakeRadioSearcher) SearchRadio(query string, limit int) (*contracts.RadioSearchResponse, error) {
	f.calls++
	f.lastQuery = query
	f.lastLimit = limit
	if f.err != nil {
		return nil, f.err
	}
	if f.resp != nil {
		return f.resp, nil
	}
	return &contracts.RadioSearchResponse{
		Stations: []contracts.RadioSearchStation{},
		Shows:    []contracts.RadioSearchShow{},
	}, nil
}

func radioSearchTestAPI(t *testing.T, searcher *fakeRadioSearcher) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	huma.Get(api, "/radio/search", NewRadioSearchHandler(searcher).SearchRadioHandler)
	return api
}

// A missing q is not a validation error: the search box asks as the visitor
// types, and the service answers a short query with empty lists.
func TestSearchRadioRoute_MissingQueryIsOK(t *testing.T) {
	searcher := &fakeRadioSearcher{}
	api := radioSearchTestAPI(t, searcher)

	resp := api.Get("/radio/search")
	if resp.Code != http.StatusOK {
		t.Fatalf("GET /radio/search = %d, want 200: %s", resp.Code, resp.Body.String())
	}
	if searcher.lastQuery != "" {
		t.Errorf("query passed = %q, want empty", searcher.lastQuery)
	}
	if searcher.lastLimit != catalog.RadioSearchDefaultLimit {
		t.Errorf("limit passed = %d, want the default %d", searcher.lastLimit, catalog.RadioSearchDefaultLimit)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if string(body["stations"]) != "[]" || string(body["shows"]) != "[]" {
		t.Errorf("body = %s, want stations and shows as []", resp.Body.String())
	}
}

func TestSearchRadioRoute_PassesQueryUntrimmed(t *testing.T) {
	searcher := &fakeRadioSearcher{}
	api := radioSearchTestAPI(t, searcher)

	if resp := api.Get("/radio/search?q=%20sydney%20&limit=7"); resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.Code)
	}
	if searcher.lastQuery != " sydney " || searcher.lastLimit != 7 {
		t.Errorf("passed (%q, %d), want (\" sydney \", 7); the service owns trimming", searcher.lastQuery, searcher.lastLimit)
	}
}

// The request's tags are literals (Huma reads them as strings), so they are
// checked against the service constants they must agree with: a tag left
// behind when a constant moves would make the API reject or silently clamp
// limits the service accepts, and misdescribe the minimum query length.
func TestSearchRadioRequestTagsMatchServiceBounds(t *testing.T) {
	requestType := reflect.TypeOf(SearchRadioRequest{})
	limit, _ := requestType.FieldByName("Limit")
	if got, want := limit.Tag.Get("default"), strconv.Itoa(catalog.RadioSearchDefaultLimit); got != want {
		t.Errorf("limit default tag = %s, want %s (catalog.RadioSearchDefaultLimit)", got, want)
	}
	if got, want := limit.Tag.Get("maximum"), strconv.Itoa(catalog.RadioSearchMaxLimit); got != want {
		t.Errorf("limit maximum tag = %s, want %s (catalog.RadioSearchMaxLimit)", got, want)
	}
	if got := limit.Tag.Get("minimum"); got != "1" {
		t.Errorf("limit minimum tag = %s, want 1", got)
	}
	query, _ := requestType.FieldByName("Query")
	wantDoc := fmt.Sprintf("fewer than %d characters", catalog.RadioSearchMinQueryRunes)
	if doc := query.Tag.Get("doc"); !strings.Contains(doc, wantDoc) {
		t.Errorf("q doc tag = %q, want it to say %q (catalog.RadioSearchMinQueryRunes)", doc, wantDoc)
	}
}

func TestSearchRadioRoute_Bounds(t *testing.T) {
	limitPath := func(n int) string { return "/radio/search?q=ken&limit=" + strconv.Itoa(n) }
	cases := []struct {
		path string
		want int
	}{
		{limitPath(0), http.StatusUnprocessableEntity},
		{limitPath(catalog.RadioSearchMaxLimit + 1), http.StatusUnprocessableEntity},
		{"/radio/search?q=ken&limit=abc", http.StatusUnprocessableEntity},
		{limitPath(1), http.StatusOK},
		{limitPath(catalog.RadioSearchMaxLimit), http.StatusOK},
		{"/radio/search?q=" + strings.Repeat("a", 200), http.StatusOK},
		{"/radio/search?q=" + strings.Repeat("a", 201), http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		searcher := &fakeRadioSearcher{}
		api := radioSearchTestAPI(t, searcher)
		resp := api.Get(c.path)
		if resp.Code != c.want {
			t.Errorf("GET %s = %d, want %d", c.path, resp.Code, c.want)
		}
		if c.want != http.StatusOK && searcher.calls != 0 {
			t.Errorf("GET %s reached the service on a rejected request", c.path)
		}
	}
}

func TestSearchRadioRoute_ServiceErrorIs500(t *testing.T) {
	searcher := &fakeRadioSearcher{err: errors.New("boom")}
	api := radioSearchTestAPI(t, searcher)

	if resp := api.Get("/radio/search?q=ken"); resp.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", resp.Code)
	}
}

// Pins the wire names the frontend reads.
func TestSearchRadioRoute_ResultFieldNames(t *testing.T) {
	host, latest := "Host", "2026-12-01"
	searcher := &fakeRadioSearcher{resp: &contracts.RadioSearchResponse{
		Stations: []contracts.RadioSearchStation{{
			ID: 1, Slug: "wfmu", Name: "WFMU", BroadcastType: "both",
			Network: &contracts.RadioNetworkInfo{Slug: "wfmu", Name: "WFMU", IsFlagship: true},
		}},
		Shows: []contracts.RadioSearchShow{{
			ID: 2, Slug: "sydney", Name: "Sydney", HostName: &host, StationID: 1,
			StationSlug: "wfmu", StationName: "WFMU", LifecycleState: "active",
			EpisodeCount: 3, LatestAirDate: &latest,
		}},
	}}
	api := radioSearchTestAPI(t, searcher)

	resp := api.Get("/radio/search?q=sydney")
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d", resp.Code)
	}
	var body struct {
		Stations []map[string]json.RawMessage `json:"stations"`
		Shows    []map[string]json.RawMessage `json:"shows"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	wantKeys := func(kind string, got map[string]json.RawMessage, keys []string) {
		t.Helper()
		if len(got) != len(keys) {
			t.Errorf("%s has %d keys, want %d: %v", kind, len(got), len(keys), got)
		}
		for _, k := range keys {
			if _, ok := got[k]; !ok {
				t.Errorf("%s is missing %q", kind, k)
			}
		}
	}
	wantKeys("station", body.Stations[0], []string{
		"id", "slug", "name", "city", "state", "logo_url", "broadcast_type", "frequency_mhz", "network",
	})
	wantKeys("show", body.Shows[0], []string{
		"id", "slug", "name", "host_name", "station_id", "station_slug", "station_name",
		"lifecycle_state", "episode_count", "latest_air_date", "image_url",
	})
	if string(body.Stations[0]["network"]) != `{"slug":"wfmu","name":"WFMU","is_flagship":true}` {
		t.Errorf("network = %s", body.Stations[0]["network"])
	}
}
