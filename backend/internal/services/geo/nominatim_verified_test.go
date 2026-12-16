package geo

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
)

// recordedVenues is testdata/nominatim_recorded_venues.json: production venues
// whose street geocode missed, the live Nominatim answers the tests replay for
// them, and the answers for three stored lines production once placed wrongly;
// rows trimmed to the fields the client reads.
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
// (as it did in production), and the verified rung resolves every one except
// The Aquarium. Its "226 Broadway N" has nothing to rewrite, and the rows OSM
// holds for it are filed under plain "Broadway", which cannot show the N side
// without a postcode the venue does not carry; it must stay a miss.
func TestRecordedVenueLadders(t *testing.T) {
	rec := loadRecordedVenues(t)
	stillMissing := map[int]bool{375: true}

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
				if calls != 1 {
					t.Errorf("requests = %d, want 1: nothing to rewrite means no fallback", calls)
				}
				return
			}
			if hitRung < 1 {
				t.Fatalf("want a fallback hit (the stored form missed in production), got rung %d", hitRung+1)
			}
			if res.Precision != PrecisionRooftop && res.Precision != PrecisionInterpolated {
				t.Errorf("precision = %q, want street level", res.Precision)
			}
			if int(calls) != hitRung+1 {
				t.Errorf("requests = %d, want one per rung tried (%d)", calls, hitRung+1)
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
		AddressQuery{Street: "241 S 500 E", City: "Salt Lake City", State: "UT", LinePostcode: "84102"})
	if err != nil || ok {
		t.Fatalf("want a clean miss, got ok=%v err=%v", ok, err)
	}
	if calls != 1 {
		t.Fatalf("requests = %d", calls)
	}
}

// TestProductionWrongHits replays the recorded answers for three stored lines
// the structured search placed wrongly on production when its first row was
// taken unchecked. Each must now be refused or placed on the venue.
func TestProductionWrongHits(t *testing.T) {
	rec := loadRecordedVenues(t)
	recorded := func(street, city, state, postcode string) map[string]string {
		p := map[string]string{
			"format": "jsonv2", "limit": "5", "addressdetails": "1",
			"street": street, "city": city, "state": state,
		}
		if postcode != "" {
			p["postalcode"] = postcode
		}
		return p
	}
	tests := []struct {
		name     string
		q        AddressQuery
		wantHit  bool
		lat, lng float64
	}{
		// The only row is 868 East 4th Avenue in Escondido: another locality,
		// and a direction the line does not name.
		{"Balboa Theatre: refused, not placed in Escondido",
			AddressQuery{Street: "868 Fourth Avenue", City: "San Diego", State: "CA", Zipcode: "92101"}, false, 0, 0},
		// Rows for 1234 West 7th Street in San Pedro and downtown both carry
		// "Los Angeles" and pass; with no zipcode to choose between them they
		// are two candidate places 35 km apart, so neither is taken.
		{"Teragram Ballroom without a zipcode: ambiguous, refused",
			AddressQuery{Street: "1234 W. 7th Street", City: "Los Angeles", State: "CA"}, false, 0, 0},
		// The first of five rows is the Armory itself; production took a road
		// point for "6th Street South" a kilometre east, which carries no house
		// number and is refused.
		{"Armory: placed on the venue",
			AddressQuery{Street: "500 6th Street South", City: "Minneapolis", State: "MN", Zipcode: "55415"}, true, 44.9752066, -93.2635039},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int32
			params := recorded(tt.q.Street, tt.q.City, tt.q.State, tt.q.Zipcode)
			if _, ok := rec.rowsFor(params); !ok {
				t.Fatalf("no recorded answer for %v", params)
			}
			c := newTestClient(replayServer(t, rec, &calls).URL)
			res, ok, err := c.GeocodeAddressVerified(context.Background(), tt.q)
			if err != nil || ok != tt.wantHit {
				t.Fatalf("ok=%v err=%v, want ok=%v (res %+v)", ok, err, tt.wantHit, res)
			}
			if tt.wantHit && (math.Abs(res.Latitude-tt.lat) > 1e-6 || math.Abs(res.Longitude-tt.lng) > 1e-6) {
				t.Fatalf("placed at %v,%v, want %v,%v", res.Latitude, res.Longitude, tt.lat, tt.lng)
			}
		})
	}
}

// TestUnmappedAddressStaysAMiss: an address OpenStreetMap does not hold
// answers nothing to the stored form or the rewritten one, and the ladder ends
// in a clean miss after one request per form. The address is synthetic.
func TestUnmappedAddressStaysAMiss(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	c := newTestClient(srv.URL)
	stored := "4321 Unmapped Ln Unit 2, Springfield, IL 62701"
	q := AddressQuery{Street: stored, City: "Springfield", State: "IL"}

	for _, rung := range StreetLookupLadder(q, stored) {
		if _, ok, err := rung.Run(context.Background(), c, q); ok || err != nil {
			t.Fatalf("rung %+v: ok=%v err=%v", rung, ok, err)
		}
	}
	if calls != 2 {
		t.Fatalf("requests = %d, want 2 (the stored form, then the rewritten one)", calls)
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
		{"another street sharing only its type", AddressQuery{Street: "1026 Arch Street", City: "Philadelphia", State: "PA"}, false},
		{"another street, abbreviated", AddressQuery{Street: "1026 Arch St", City: "Philadelphia", State: "PA"}, false},
		{"a longer street name", AddressQuery{Street: "1026 Spring Garden Hill St", City: "Philadelphia", State: "PA"}, false},
		{"a direction the road lacks, without a postcode", AddressQuery{Street: "1026 N Spring Garden St", City: "Philadelphia", State: "PA"}, false},
		{"a direction the road lacks, with the row's postcode", AddressQuery{Street: "1026 N Spring Garden St", City: "Philadelphia", State: "PA", Zipcode: "19123"}, true},
		{"a state stored by name", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", State: "Pennsylvania", Country: "US"}, true},
		{"no resolvable country", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia"}, false},
		{"another house number", AddressQuery{Street: "1028 Spring Garden St", City: "Philadelphia", State: "PA"}, false},
		{"no city", AddressQuery{Street: "1026 Spring Garden St", State: "PA"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int32
			c := newTestClient(fixedRowsServer(t, rec, unionTransfer, &calls).URL)
			_, ok, err := c.GeocodeAddressVerified(context.Background(), tt.q)
			if err != nil || ok != tt.want {
				t.Fatalf("ok=%v err=%v, want ok=%v", ok, err, tt.want)
			}
		})
	}
}

// TestGeocodeAddressVerified_HoldsTheDirection replays recorded rows whose
// road carries a direction against queries naming the other half of the
// street: each must be refused.
func TestGeocodeAddressVerified_HoldsTheDirection(t *testing.T) {
	rec := loadRecordedVenues(t)
	structured := func(street, city, state string) map[string]string {
		return map[string]string{
			"format": "jsonv2", "limit": "5", "addressdetails": "1",
			"street": street, "city": city, "state": state,
		}
	}
	tests := []struct {
		name        string
		recordedFor map[string]string
		q           AddressQuery
		want        bool
	}{
		{"South Central Avenue for its own address",
			structured("717 S Central Ave", "Phoenix", "AZ"),
			AddressQuery{Street: "717 S Central Ave", City: "Phoenix", State: "AZ"}, true},
		{"South Central Avenue for North Central",
			structured("717 S Central Ave", "Phoenix", "AZ"),
			AddressQuery{Street: "717 N Central Ave", City: "Phoenix", State: "AZ"}, false},
		{"the grid street 500 East for its own address and postcode",
			structured("241 South 500 East", "Salt Lake City", "UT"),
			AddressQuery{Street: "241 South 500 East", City: "Salt Lake City", State: "UT", LinePostcode: "84102"}, true},
		{"the grid street 500 East with the venue's zipcode",
			structured("241 South 500 East", "Salt Lake City", "UT"),
			AddressQuery{Street: "241 South 500 East", City: "Salt Lake City", State: "UT", Zipcode: "84102"}, true},
		{"a grid row without a postcode to check: the house's side cannot be told",
			structured("241 South 500 East", "Salt Lake City", "UT"),
			AddressQuery{Street: "241 South 500 East", City: "Salt Lake City", State: "UT"}, false},
		{"a grid row in another postcode: the other side of the baseline",
			structured("241 South 500 East", "Salt Lake City", "UT"),
			AddressQuery{Street: "241 North 500 East", City: "Salt Lake City", State: "UT", LinePostcode: "84103"}, false},
		{"the grid street 500 East for the transposed 241 East 500 South",
			structured("241 South 500 East", "Salt Lake City", "UT"),
			AddressQuery{Street: "241 East 500 South", City: "Salt Lake City", State: "UT", LinePostcode: "84102"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int32
			c := newTestClient(fixedRowsServer(t, rec, tt.recordedFor, &calls).URL)
			_, ok, err := c.GeocodeAddressVerified(context.Background(), tt.q)
			if err != nil || ok != tt.want {
				t.Fatalf("ok=%v err=%v, want ok=%v", ok, err, tt.want)
			}
		})
	}
}

// TestGeocodeAddressVerified_SideNeedsThePostcode: Kilby Court's recorded
// rows are filed under plain "Kilby Court", so the "South" of its stored line
// is not on them; only the postcode can say the row is on that side.
func TestGeocodeAddressVerified_SideNeedsThePostcode(t *testing.T) {
	rec := loadRecordedVenues(t)
	kilby := map[string]string{
		"format": "jsonv2", "limit": "5", "addressdetails": "1",
		"street": "741 South Kilby Court", "city": "Salt Lake City", "state": "UT",
	}
	tests := []struct {
		name     string
		postcode string
		want     bool
	}{
		{"the postcode of the stored line", "84101", true},
		{"no postcode to check", "", false},
		{"another postcode", "84111", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int32
			c := newTestClient(fixedRowsServer(t, rec, kilby, &calls).URL)
			_, ok, err := c.GeocodeAddressVerified(context.Background(),
				AddressQuery{Street: "741 South Kilby Court", City: "Salt Lake City", State: "UT", LinePostcode: tt.postcode})
			if err != nil || ok != tt.want {
				t.Fatalf("ok=%v err=%v, want ok=%v", ok, err, tt.want)
			}
		})
	}
}

func TestSideUnpinned(t *testing.T) {
	tests := []struct {
		street, road string
		want         bool
	}{
		{"226 Broadway N", "Broadway", true},
		{"241 South 500 East", "500 East", true},
		{"123 W South Temple", "West Temple", true},
		{"241 S 500 E St", "500 South", true},
		{"741 South Kilby Court", "Kilby Court", true},
		{"717 S Central Ave", "South Central Avenue", false},
		{"740 Water Street SW", "Water Street Southwest", false},
		{"1026 Spring Garden St", "Spring Garden Street", false},
	}
	for _, tt := range tests {
		if got := sideUnpinned(tt.street, tt.road); got != tt.want {
			t.Errorf("sideUnpinned(%q, %q) = %v, want %v", tt.street, tt.road, got, tt.want)
		}
	}
}

// TestVerifyAddressRow_CityIsALocalityNotTheState: the display name of any row
// in New York State ends in "New York", so the city must come from the row's
// locality components alone.
func TestVerifyAddressRow_CityIsALocalityNotTheState(t *testing.T) {
	buffalo := placeRow{
		DisplayName: "100, Main Street, Buffalo, Erie County, New York, 14202, United States",
		Address: map[string]string{
			"house_number": "100", "road": "Main Street", "city": "Buffalo",
			"state": "New York", "ISO3166-2-lvl4": "US-NY", "country_code": "us",
		},
	}
	q := AddressQuery{Street: "100 Main St", City: "New York", State: "NY"}
	if verifyAddressRow(buffalo, q, "100", "US") {
		t.Fatal("a Buffalo row must not pass for New York City")
	}
	q.City = "Buffalo"
	if !verifyAddressRow(buffalo, q, "100", "US") {
		t.Fatal("the row must pass for its own city")
	}
}

// TestGeocodeAddressVerified_RowsApartAreAmbiguous: two rows that both pass
// verification but stand blocks apart are two candidate places, and neither
// is taken; rows of one address a few metres apart still resolve.
func TestGeocodeAddressVerified_RowsApartAreAmbiguous(t *testing.T) {
	row := func(lat, lon string) string {
		return `{"lat":"` + lat + `","lon":"` + lon + `","osm_type":"node","category":"place","type":"house","place_rank":30,
		  "address":{"house_number":"300","road":"Broadway","city":"Seattle","ISO3166-2-lvl4":"US-WA","country_code":"us"}}`
	}
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"one address, two rows metres apart", "[" + row("47.6100", "-122.3200") + "," + row("47.6102", "-122.3201") + "]", true},
		{"two places a kilometre apart", "[" + row("47.6100", "-122.3200") + "," + row("47.6190", "-122.3200") + "]", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			_, ok, err := newTestClient(srv.URL).GeocodeAddressVerified(context.Background(),
				AddressQuery{Street: "300 Broadway", City: "Seattle", State: "WA"})
			if err != nil || ok != tt.want {
				t.Fatalf("ok=%v err=%v, want ok=%v", ok, err, tt.want)
			}
		})
	}
}

func TestRowInState(t *testing.T) {
	ontario := placeRow{Address: map[string]string{"state": "Ontario", "ISO3166-2-lvl4": "CA-ON"}}
	tests := []struct {
		state, country string
		want           bool
	}{
		{"ON", "CA", true},
		{"BC", "CA", false},
		{"Ontario", "CA", true},
		{"British Columbia", "CA", false},
		{"", "CA", true},
		{"ON", "US", false},
		{"CA", "CA", true}, // the state field holds the country code
	}
	for _, tt := range tests {
		if got := rowInState(ontario, tt.state, tt.country); got != tt.want {
			t.Errorf("rowInState(%q, %q) = %v, want %v", tt.state, tt.country, got, tt.want)
		}
	}
}

func TestStreetNameAgrees(t *testing.T) {
	tests := []struct {
		street, road string
		want         bool
	}{
		{"3730 N. Clark Street", "North Clark Street", true},
		{"70 SW Century Drive", "Southwest Century Drive", true},
		{"226 Broadway N", "Broadway", true},
		{"1604 8th Ave South", "8th Avenue South", true},
		{"20 Market Place", "Market Place", true},
		{"241 South 500 East", "500 East", true},
		{"1337 India Street", "Kettner Street", false},
		{"1337 India Street", "West India Street", false},
		{"717 S Central Ave", "North Central Avenue", false},
		{"241 South 500 East", "500 South", false},
		{"1001 N 7th St", "North 7th Avenue", false},
		{"100 Main St", "Main Avenue", false},
		{"94 Pike St", "Pike Place", false},
		{"100 Park Pl", "Park Avenue", false},
		{"1001 N 7th St", "North 7th Street", true},
		{"100 Court St", "Court Street", true},
		{"100 St Marks Pl", "Saint Marks Place", true},
		{"300 Broadway E", "Broadway", true},
		{"100 Street", "Main Street", false},
		{"Main Street", "Main Street", false},
	}
	for _, tt := range tests {
		if got := streetNameAgrees(tt.street, tt.road); got != tt.want {
			t.Errorf("streetNameAgrees(%q, %q) = %v, want %v", tt.street, tt.road, got, tt.want)
		}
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
	unverifiable := []AddressQuery{
		{Street: "Unmapped Ln", City: "Springfield", State: "IL"}, // no house number
		{Street: "4321 Unmapped Ln", City: "Springfield"},         // no country resolves
	}
	for _, q := range unverifiable {
		_, ok, err := newTestClient(srv.URL).GeocodeAddressVerified(context.Background(), q)
		if ok || err != nil {
			t.Fatalf("%+v: ok=%v err=%v", q, ok, err)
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
