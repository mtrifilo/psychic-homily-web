package catalog

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/services/contracts"
)

// labelRosterAPI mounts the roster handler on a real huma API, so the request
// struct's query tags (bounds, defaults) are exercised.
func labelRosterAPI(t *testing.T, mock *testhelpers.MockLabelService) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	h := NewLabelHandler(mock, nil, nil)
	huma.Get(api, "/labels/{label_id}/artists", h.GetLabelRosterHandler)
	return api
}

func labelRosterFixture() []*contracts.LabelArtistResponse {
	city, state := "Olympia", "WA"
	return []*contracts.LabelArtistResponse{
		{
			ID: 1, Slug: "booked", Name: "Booked", City: &city, State: &state,
			UpcomingShowCount: 2,
			NextShow: &contracts.LabelArtistNextShow{
				ID: 9, Slug: "a-show", EventDate: "2026-12-30",
				VenueName: "Room", VenueSlug: "room", VenueCity: "Seattle", VenueState: "WA",
			},
		},
		{ID: 2, Slug: "quiet", Name: "Quiet"},
	}
}

func sortedJSONKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// With no parameters the endpoint is today's unpaged read: the whole roster,
// with every field today's callers render, plus the additive ones.
func TestGetLabelRoster_NoParamsIsTheUnpagedReadWithTodaysFields(t *testing.T) {
	pageCalled := false
	api := labelRosterAPI(t, &testhelpers.MockLabelService{
		GetLabelRosterFn: func(labelID uint) ([]*contracts.LabelArtistResponse, error) {
			if labelID != 7 {
				t.Errorf("label = %d, want 7", labelID)
			}
			return labelRosterFixture(), nil
		},
		GetLabelRosterPageFn: func(uint, contracts.LabelRosterSort, int, int) ([]*contracts.LabelArtistResponse, int64, error) {
			pageCalled = true
			return nil, 0, nil
		},
	})

	resp := api.Get("/labels/7/artists")
	if resp.Code != 200 {
		t.Fatalf("status = %d, want 200: %s", resp.Code, resp.Body.String())
	}
	if pageCalled {
		t.Error("a request without limit must not take the paged read")
	}

	var body map[string]json.RawMessage
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, key := range []string{"artists", "count", "total"} {
		if _, ok := body[key]; !ok {
			t.Errorf("response is missing %q; keys %v", key, sortedJSONKeys(body))
		}
	}
	if string(body["count"]) != "2" || string(body["total"]) != "2" {
		t.Errorf("count = %s, total = %s; want 2 and 2", body["count"], body["total"])
	}

	var artists []map[string]json.RawMessage
	if err := json.Unmarshal(body["artists"], &artists); err != nil {
		t.Fatalf("decode artists: %v", err)
	}
	if len(artists) != 2 {
		t.Fatalf("artists = %d, want 2", len(artists))
	}
	// Today's id, slug and name, plus the additive fields. next_show is absent,
	// not null, for an artist with no upcoming show.
	wantBooked := []string{"city", "id", "name", "next_show", "slug", "state", "upcoming_show_count"}
	wantQuiet := []string{"city", "id", "name", "slug", "state", "upcoming_show_count"}
	if got := sortedJSONKeys(artists[0]); !slices.Equal(got, wantBooked) {
		t.Errorf("booked artist keys = %v, want %v", got, wantBooked)
	}
	if got := sortedJSONKeys(artists[1]); !slices.Equal(got, wantQuiet) {
		t.Errorf("quiet artist keys = %v, want %v", got, wantQuiet)
	}
	var next map[string]json.RawMessage
	if err := json.Unmarshal(artists[0]["next_show"], &next); err != nil {
		t.Fatalf("decode next_show: %v", err)
	}
	wantNext := []string{"event_date", "id", "slug", "venue_city", "venue_name", "venue_slug", "venue_state"}
	if got := sortedJSONKeys(next); !slices.Equal(got, wantNext) {
		t.Errorf("next_show keys = %v, want %v", got, wantNext)
	}
}

func TestGetLabelRoster_LimitTakesThePagedRead(t *testing.T) {
	var gotLabel uint
	var gotLimit, gotOffset int
	api := labelRosterAPI(t, &testhelpers.MockLabelService{
		GetLabelRosterFn: func(uint) ([]*contracts.LabelArtistResponse, error) {
			t.Error("a request with limit must not take the unpaged read")
			return nil, nil
		},
		GetLabelRosterPageFn: func(labelID uint, _ contracts.LabelRosterSort, limit, offset int) ([]*contracts.LabelArtistResponse, int64, error) {
			gotLabel, gotLimit, gotOffset = labelID, limit, offset
			return labelRosterFixture()[:1], 273, nil
		},
	})

	resp := api.Get("/labels/7/artists?limit=10&offset=100")
	if resp.Code != 200 {
		t.Fatalf("status = %d, want 200: %s", resp.Code, resp.Body.String())
	}
	if gotLabel != 7 || gotLimit != 10 || gotOffset != 100 {
		t.Errorf("page call = (%d, %d, %d), want (7, 10, 100)", gotLabel, gotLimit, gotOffset)
	}
	var body struct {
		Count int   `json:"count"`
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Count != 1 || body.Total != 273 {
		t.Errorf("count = %d, total = %d; want 1 and 273", body.Count, body.Total)
	}

	// offset defaults to 0.
	resp = api.Get("/labels/7/artists?limit=100")
	if resp.Code != 200 {
		t.Fatalf("status = %d, want 200: %s", resp.Code, resp.Body.String())
	}
	if gotLimit != 100 || gotOffset != 0 {
		t.Errorf("page call = (%d, %d), want (100, 0)", gotLimit, gotOffset)
	}
}

func TestGetLabelRoster_RejectsBadPaging(t *testing.T) {
	api := labelRosterAPI(t, &testhelpers.MockLabelService{
		GetLabelRosterFn: func(uint) ([]*contracts.LabelArtistResponse, error) {
			t.Error("a rejected request must not reach the service")
			return nil, nil
		},
		GetLabelRosterPageFn: func(uint, contracts.LabelRosterSort, int, int) ([]*contracts.LabelArtistResponse, int64, error) {
			t.Error("a rejected request must not reach the service")
			return nil, 0, nil
		},
	})

	for path, want := range map[string]int{
		"/labels/7/artists?limit=101":          422,
		"/labels/7/artists?limit=0":            422,
		"/labels/7/artists?limit=10&offset=-1": 422,
		"/labels/7/artists?offset=10":          400,
	} {
		if resp := api.Get(path); resp.Code != want {
			t.Errorf("%s: status = %d, want %d: %s", path, resp.Code, want, resp.Body.String())
		}
	}
}

func labelPlayerFixture() *contracts.LabelPlayerArtist {
	return &contracts.LabelPlayerArtist{
		ID: 1, Slug: "booked", Name: "Booked",
		BandcampEmbedURL: "https://booked.bandcamp.com/album/x",
		NextShow: &contracts.LabelArtistNextShow{
			ID: 9, Slug: "a-show", EventDate: "2026-12-30",
			VenueName: "Room", VenueSlug: "room", VenueCity: "Seattle", VenueState: "WA",
		},
	}
}

func decodeRosterBody(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return body
}

// The player pick rides on the first page of a paged read only: the label
// page's summary read, which the server already seeds, so the pick costs the
// page no extra request.
func TestGetLabelRoster_PlayerArtistOnTheFirstPagedPageOnly(t *testing.T) {
	playerCalls := 0
	api := labelRosterAPI(t, &testhelpers.MockLabelService{
		GetLabelRosterFn: func(uint) ([]*contracts.LabelArtistResponse, error) {
			return labelRosterFixture(), nil
		},
		GetLabelRosterPageFn: func(uint, contracts.LabelRosterSort, int, int) ([]*contracts.LabelArtistResponse, int64, error) {
			return labelRosterFixture(), 2, nil
		},
		GetLabelPlayerArtistFn: func(labelID uint) (*contracts.LabelPlayerArtist, error) {
			playerCalls++
			if labelID != 7 {
				t.Errorf("label = %d, want 7", labelID)
			}
			return labelPlayerFixture(), nil
		},
	})

	resp := api.Get("/labels/7/artists?limit=10")
	if resp.Code != 200 {
		t.Fatalf("status = %d, want 200: %s", resp.Code, resp.Body.String())
	}
	body := decodeRosterBody(t, resp.Body.Bytes())
	var player map[string]json.RawMessage
	if err := json.Unmarshal(body["player_artist"], &player); err != nil {
		t.Fatalf("decode player_artist: %v (body keys %v)", err, sortedJSONKeys(body))
	}
	wantPlayer := []string{"bandcamp_embed_url", "id", "name", "next_show", "slug"}
	if got := sortedJSONKeys(player); !slices.Equal(got, wantPlayer) {
		t.Errorf("player_artist keys = %v, want %v", got, wantPlayer)
	}
	if string(player["bandcamp_embed_url"]) != `"https://booked.bandcamp.com/album/x"` {
		t.Errorf("bandcamp_embed_url = %s", player["bandcamp_embed_url"])
	}

	for _, path := range []string{"/labels/7/artists?limit=10&offset=10", "/labels/7/artists"} {
		resp := api.Get(path)
		if resp.Code != 200 {
			t.Fatalf("%s: status = %d, want 200: %s", path, resp.Code, resp.Body.String())
		}
		if _, ok := decodeRosterBody(t, resp.Body.Bytes())["player_artist"]; ok {
			t.Errorf("%s: player_artist present, want absent", path)
		}
	}
	if playerCalls != 1 {
		t.Errorf("player pick ran %d times, want once (first paged page only)", playerCalls)
	}
}

func TestGetLabelRoster_PlayerArtistAbsentWhenNoneOrFailed(t *testing.T) {
	for name, pick := range map[string]func(uint) (*contracts.LabelPlayerArtist, error){
		"none": func(uint) (*contracts.LabelPlayerArtist, error) { return nil, nil },
		// A failed pick costs the page its player, not its roster.
		"failed": func(uint) (*contracts.LabelPlayerArtist, error) { return nil, errors.New("boom") },
	} {
		t.Run(name, func(t *testing.T) {
			api := labelRosterAPI(t, &testhelpers.MockLabelService{
				GetLabelRosterPageFn: func(uint, contracts.LabelRosterSort, int, int) ([]*contracts.LabelArtistResponse, int64, error) {
					return labelRosterFixture(), 2, nil
				},
				GetLabelPlayerArtistFn: pick,
			})
			resp := api.Get("/labels/7/artists?limit=10")
			if resp.Code != 200 {
				t.Fatalf("status = %d, want 200: %s", resp.Code, resp.Body.String())
			}
			body := decodeRosterBody(t, resp.Body.Bytes())
			if _, ok := body["player_artist"]; ok {
				t.Errorf("player_artist present, want absent: %s", body["player_artist"])
			}
			if string(body["total"]) != "2" {
				t.Errorf("total = %s, want 2", body["total"])
			}
		})
	}
}
