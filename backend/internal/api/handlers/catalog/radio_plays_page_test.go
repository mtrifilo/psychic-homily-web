package catalog

import (
	"encoding/json"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/services/contracts"
)

// radioPlaysAPI mounts both "as heard on" handlers on a real huma API, so the
// request structs' query tags (bounds, defaults) are exercised.
func radioPlaysAPI(t *testing.T, mock *testhelpers.MockRadioService) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	h := testRadioHandler(mock)
	huma.Get(api, "/artists/{slug}/radio-plays", h.GetArtistRadioPlaysHandler)
	huma.Get(api, "/releases/{slug}/radio-plays", h.GetReleaseRadioPlaysHandler)
	return api
}

type radioPlaysBody struct {
	Stations []json.RawMessage `json:"stations"`
	Count    int               `json:"count"`
	Total    int64             `json:"total"`
}

func getRadioPlays(t *testing.T, api humatest.TestAPI, path string) radioPlaysBody {
	t.Helper()
	resp := api.Get(path)
	if resp.Code != 200 {
		t.Fatalf("%s: status = %d, want 200: %s", path, resp.Code, resp.Body.String())
	}
	var body radioPlaysBody
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s: unmarshal: %v", path, err)
	}
	return body
}

var radioPlaysPaths = []string{"/artists/42/radio-plays", "/releases/42/radio-plays"}

// Without a limit the endpoint returns every row, which callers that send no
// parameters depend on.
func TestRadioPlays_NoLimitReturnsEveryRow(t *testing.T) {
	whole := func(uint) ([]*contracts.RadioAsHeardOnResponse, error) {
		return make([]*contracts.RadioAsHeardOnResponse, 143), nil
	}
	// The page reads are left unset: the unpaged read must not go through them.
	api := radioPlaysAPI(t, &testhelpers.MockRadioService{
		GetAsHeardOnForArtistFn:  whole,
		GetAsHeardOnForReleaseFn: whole,
	})
	for _, path := range radioPlaysPaths {
		body := getRadioPlays(t, api, path)
		if len(body.Stations) != 143 || body.Count != 143 || body.Total != 143 {
			t.Errorf("%s: rows %d count %d total %d, want 143 each", path, len(body.Stations), body.Count, body.Total)
		}
	}
}

func TestRadioPlays_LimitReadsOnePageWithTheWholeTotal(t *testing.T) {
	var gotID uint
	var gotLimit, gotOffset int
	page := func(id uint, limit, offset int) ([]*contracts.RadioAsHeardOnResponse, int64, error) {
		gotID, gotLimit, gotOffset = id, limit, offset
		return make([]*contracts.RadioAsHeardOnResponse, 43), 143, nil
	}
	api := radioPlaysAPI(t, &testhelpers.MockRadioService{
		GetAsHeardOnForArtistPageFn:  page,
		GetAsHeardOnForReleasePageFn: page,
	})
	for _, path := range radioPlaysPaths {
		gotID, gotLimit, gotOffset = 0, 0, 0
		body := getRadioPlays(t, api, path+"?limit=100&offset=100")
		if gotID != 42 || gotLimit != 100 || gotOffset != 100 {
			t.Errorf("%s: read id %d limit %d offset %d, want 42 100 100", path, gotID, gotLimit, gotOffset)
		}
		if body.Count != 43 || body.Total != 143 {
			t.Errorf("%s: count %d total %d, want 43 and 143", path, body.Count, body.Total)
		}
	}
}

func TestRadioPlays_RejectsBadPaging(t *testing.T) {
	api := radioPlaysAPI(t, &testhelpers.MockRadioService{})
	for _, path := range radioPlaysPaths {
		for query, want := range map[string]int{
			"?offset=10":          400,
			"?limit=0":            422,
			"?limit=101":          422,
			"?limit=10&offset=-1": 422,
		} {
			if resp := api.Get(path + query); resp.Code != want {
				t.Errorf("%s%s: status = %d, want %d", path, query, resp.Code, want)
			}
		}
	}
}
