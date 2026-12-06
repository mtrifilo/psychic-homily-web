package catalog

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/services/contracts"
)

// announcedShowsAPI mounts the handler on a real huma API, so the request
// struct's tags are exercised: a handler called directly skips them.
func announcedShowsAPI(t *testing.T, mock *testhelpers.MockVenueService) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	h := NewVenueHandler(mock, nil, nil, nil)
	huma.Get(api, "/venues/{venue_id}/shows/announced", h.GetVenueAnnouncedShowsHandler)
	return api
}

func TestGetVenueAnnouncedShows_ReturnsTheDaysShowsForTheVenue(t *testing.T) {
	var gotVenue uint
	var gotDay time.Time
	api := announcedShowsAPI(t, &testhelpers.MockVenueService{
		GetVenueAnnouncedShowIDsFn: func(venueID uint, day time.Time) ([]uint, error) {
			gotVenue, gotDay = venueID, day
			return []uint{12, 7}, nil
		},
	})

	resp := api.Get("/venues/5/shows/announced?day=2026-11-19")
	if resp.Code != 200 {
		t.Fatalf("status = %d, want 200: %s", resp.Code, resp.Body.String())
	}
	if gotVenue != 5 {
		t.Errorf("venue = %d, want 5", gotVenue)
	}
	if got := gotDay.Format(time.DateOnly); got != "2026-11-19" {
		t.Errorf("day passed to the service = %s, want 2026-11-19", got)
	}

	var body struct {
		VenueID uint   `json:"venue_id"`
		Day     string `json:"day"`
		ShowIDs []uint `json:"show_ids"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.VenueID != 5 || body.Day != "2026-11-19" {
		t.Errorf("envelope = %+v", body)
	}
	if len(body.ShowIDs) != 2 || body.ShowIDs[0] != 12 || body.ShowIDs[1] != 7 {
		t.Errorf("show_ids = %v, want the service's order [12 7]", body.ShowIDs)
	}
}

func TestGetVenueAnnouncedShows_ResolvesASlug(t *testing.T) {
	api := announcedShowsAPI(t, &testhelpers.MockVenueService{
		GetVenueBySlugFn: func(slug string) (*contracts.VenueDetailResponse, error) {
			return &contracts.VenueDetailResponse{ID: 10}, nil
		},
		GetVenueAnnouncedShowIDsFn: func(venueID uint, _ time.Time) ([]uint, error) {
			if venueID != 10 {
				t.Errorf("venue = %d, want the slug's id 10", venueID)
			}
			return nil, nil
		},
	})

	resp := api.Get("/venues/valley-bar/shows/announced?day=2026-11-19")
	if resp.Code != 200 {
		t.Fatalf("status = %d, want 200: %s", resp.Code, resp.Body.String())
	}
	// No shows is an empty list, never null: the page reads it as a set.
	var body map[string]json.RawMessage
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(body["show_ids"]) != "[]" {
		t.Errorf("show_ids = %s, want []", body["show_ids"])
	}
}

func TestGetVenueAnnouncedShows_RefusesAMissingOrMalformedDay(t *testing.T) {
	called := false
	api := announcedShowsAPI(t, &testhelpers.MockVenueService{
		GetVenueAnnouncedShowIDsFn: func(uint, time.Time) ([]uint, error) {
			called = true
			return nil, nil
		},
	})

	for _, path := range []string{
		"/venues/5/shows/announced",
		"/venues/5/shows/announced?day=",
		"/venues/5/shows/announced?day=2026-11-9",
		"/venues/5/shows/announced?day=Nov%2019",
		"/venues/5/shows/announced?day=2026-11-19T00:00:00Z",
		"/venues/5/shows/announced?day=2026-02-30",
		"/venues/5/shows/announced?day=2026-13-01",
		"/venues/5/shows/announced?day=0000-01-01",
	} {
		resp := api.Get(path)
		if resp.Code != 422 {
			t.Errorf("GET %s = %d, want 422", path, resp.Code)
		}
	}
	if called {
		t.Error("a refused day must not reach the service")
	}
}

func TestGetVenueAnnouncedShows_ServiceFailureIs500(t *testing.T) {
	api := announcedShowsAPI(t, &testhelpers.MockVenueService{
		GetVenueAnnouncedShowIDsFn: func(uint, time.Time) ([]uint, error) {
			return nil, errors.New("boom")
		},
	})
	if resp := api.Get("/venues/5/shows/announced?day=2026-11-19"); resp.Code != 500 {
		t.Errorf("status = %d, want 500", resp.Code)
	}
}
