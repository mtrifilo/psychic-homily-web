package geo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
)

// recordedVenues is testdata/nominatim_recorded_venues.json: production venues
// whose street geocode missed, and the live Nominatim answers to every lookup
// form tried for them, rows trimmed to the fields the client reads.
type recordedVenues struct {
	Venues []struct {
		ID      int    `json:"id"`
		Name    string `json:"name"`
		City    string `json:"city"`
		State   string `json:"state"`
		Country string `json:"country"`
		Zipcode string `json:"zipcode"`
		Address string `json:"address"`
	} `json:"venues"`
	Answers []struct {
		Params map[string]string `json:"params"`
		Rows   json.RawMessage   `json:"rows"`
	} `json:"answers"`
}

func loadRecordedVenues(t *testing.T) recordedVenues {
	t.Helper()
	b, err := os.ReadFile("testdata/nominatim_recorded_venues.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var rec recordedVenues
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return rec
}

// rowsFor returns the recorded rows for exactly these request parameters.
func (rec recordedVenues) rowsFor(params map[string]string) (json.RawMessage, bool) {
	for _, a := range rec.Answers {
		if reflect.DeepEqual(a.Params, params) {
			return a.Rows, true
		}
	}
	return nil, false
}

// replayServer answers each request with the recorded answer to exactly its
// parameters. A request nothing was recorded for fails the test: the client
// sent a form the evidence does not cover.
func replayServer(t *testing.T, rec recordedVenues, calls *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		params := map[string]string{}
		for k := range r.URL.Query() {
			params[k] = r.URL.Query().Get(k)
		}
		rows, ok := rec.rowsFor(params)
		if !ok {
			t.Errorf("no recorded answer for request %v", params)
			w.WriteHeader(http.StatusBadRequest) // not retryable, so the test fails fast
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(rows)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fixedRowsServer answers every request with the recorded rows of the answer
// whose parameters are given, to ask how verification judges real rows
// against a query they were not returned for.
func fixedRowsServer(t *testing.T, rec recordedVenues, recordedFor map[string]string, calls *int32) *httptest.Server {
	t.Helper()
	rows, ok := rec.rowsFor(recordedFor)
	if !ok {
		t.Fatalf("no recorded answer for %v", recordedFor)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(rows)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestRecordedVenueLadders runs the whole lookup ladder for every recorded
// venue against the recorded answers: the stored form misses for all of them
// (as it did in production), and a fallback rung resolves every one except
// Junebug Boogie Ranch, which OpenStreetMap does not hold at address level in
// Cookeville.
func TestRecordedVenueLadders(t *testing.T) {
	rec := loadRecordedVenues(t)
	stillMissing := map[int]bool{1383: true}

	for _, v := range rec.Venues {
		t.Run(v.Name, func(t *testing.T) {
			var calls int32
			c := newTestClient(replayServer(t, rec, &calls).URL)
			q := AddressQuery{
				Street:  ExpandStreetAbbreviations(v.Address),
				City:    v.City,
				State:   v.State,
				Zipcode: v.Zipcode,
				Country: v.Country,
			}

			var res AddressResult
			var hitRung = -1
			for i, rung := range StreetLookupLadder(q, v.Address) {
				r, ok, err := rung.Run(context.Background(), c, q)
				if err != nil {
					t.Fatalf("rung %d %+v: %v", i+1, rung, err)
				}
				if ok {
					res, hitRung = r, i
					break
				}
			}

			if stillMissing[v.ID] {
				if hitRung >= 0 {
					t.Fatalf("must stay a miss, resolved at rung %d: %+v", hitRung+1, res)
				}
				return
			}
			if hitRung < 1 {
				t.Fatalf("want a fallback hit (the stored form missed in production), got rung %d", hitRung+1)
			}
			if res.Precision != PrecisionRooftop && res.Precision != PrecisionInterpolated {
				t.Errorf("precision = %q, want street level", res.Precision)
			}
			if calls != 2 {
				t.Errorf("requests = %d, want 2 (the stored form, then one fallback)", calls)
			}
		})
	}
}

// TestGeocodeAddressVerified_RejectsRoadLevelRows: Urban Lounge with the grid
// directions still abbreviated reaches only the road "500 East". A road is a
// doubtful hit for a fallback, so it is a miss.
func TestGeocodeAddressVerified_RejectsRoadLevelRows(t *testing.T) {
	rec := loadRecordedVenues(t)
	var calls int32
	c := newTestClient(replayServer(t, rec, &calls).URL)

	_, ok, err := c.GeocodeAddressVerified(context.Background(),
		AddressQuery{Street: "241 S 500 E", City: "Salt Lake City", State: "UT"}, LookupStructured)
	if err != nil || ok {
		t.Fatalf("want a clean miss, got ok=%v err=%v", ok, err)
	}
	if calls != 1 {
		t.Fatalf("requests = %d", calls)
	}
}

// TestGeocodeAddressVerified_RejectsRowsWithoutTheCity: across Tennessee,
// OpenStreetMap holds several interpolated "115 Waterloo Road" points, none in
// Cookeville. Were the free-text search to return them for Junebug Boogie
// Ranch, none may be taken.
func TestGeocodeAddressVerified_RejectsRowsWithoutTheCity(t *testing.T) {
	rec := loadRecordedVenues(t)
	var calls int32
	statewide := map[string]string{
		"format": "jsonv2", "limit": "5", "addressdetails": "1",
		"q": "115 Waterloo Rd, TN", "countrycodes": "us",
	}
	c := newTestClient(fixedRowsServer(t, rec, statewide, &calls).URL)

	_, ok, err := c.GeocodeAddressVerified(context.Background(),
		AddressQuery{Street: "115 Waterloo Rd", City: "Cookeville", State: "TN", Country: "United States"}, LookupFreeText)
	if err != nil || ok {
		t.Fatalf("want a clean miss, got ok=%v err=%v", ok, err)
	}
}

// TestGeocodeAddressVerified_HoldsTheMatch replays Union Transfer's recorded
// hit rows against queries they do not answer: each must be refused.
func TestGeocodeAddressVerified_HoldsTheMatch(t *testing.T) {
	rec := loadRecordedVenues(t)
	unionTransfer := map[string]string{
		"format": "jsonv2", "limit": "5", "addressdetails": "1",
		"street": "1026 Spring Garden St", "city": "Philadelphia", "state": "PA",
	}
	tests := []struct {
		name string
		q    AddressQuery
		want bool
	}{
		{"the query the rows answer", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", State: "PA"}, true},
		{"another city", AddressQuery{Street: "1026 Spring Garden St", City: "Pittsburgh", State: "PA"}, false},
		{"the same city name in another state", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", State: "MS"}, false},
		{"another country", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", State: "", Country: "Canada"}, false},
		{"another street", AddressQuery{Street: "1026 Arch St", City: "Philadelphia", State: "PA"}, false},
		{"another house number", AddressQuery{Street: "1028 Spring Garden St", City: "Philadelphia", State: "PA"}, false},
		{"no city", AddressQuery{Street: "1026 Spring Garden St", State: "PA"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int32
			c := newTestClient(fixedRowsServer(t, rec, unionTransfer, &calls).URL)
			_, ok, err := c.GeocodeAddressVerified(context.Background(), tt.q, LookupStructured)
			if err != nil || ok != tt.want {
				t.Fatalf("ok=%v err=%v, want ok=%v", ok, err, tt.want)
			}
		})
	}
}

// TestGeocodeAddressVerified_NoHouseNumberNoRequest: a row cannot be verified
// without a house number, so none is requested.
func TestGeocodeAddressVerified_NoHouseNumberNoRequest(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer srv.Close()
	for _, form := range []LookupForm{LookupStructured, LookupFreeText} {
		_, ok, err := newTestClient(srv.URL).GeocodeAddressVerified(context.Background(),
			AddressQuery{Street: "Waterloo Rd", City: "Cookeville", State: "TN"}, form)
		if ok || err != nil {
			t.Fatalf("form %d: ok=%v err=%v", form, ok, err)
		}
	}
	if calls != 0 {
		t.Fatalf("requests = %d, want 0", calls)
	}
}

func TestHasHouseNumber(t *testing.T) {
	tests := []struct {
		row, number string
		want        bool
	}{
		{"1604", "1604", true},
		{"1604;1606", "1606", true},
		{"12a", "12A", true},
		{"16040", "1604", false},
		{"", "1604", false},
	}
	for _, tt := range tests {
		if got := hasHouseNumber(tt.row, tt.number); got != tt.want {
			t.Errorf("hasHouseNumber(%q, %q) = %v", tt.row, tt.number, got)
		}
	}
}
