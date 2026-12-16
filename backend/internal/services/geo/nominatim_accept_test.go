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
// them, the answers for three stored lines production once placed wrongly, and
// two answers that show how Nominatim names a city (Manhattan, the Las Vegas
// Strip); rows trimmed to the fields the client reads.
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

// structuredAsk is the parameter set GeocodeAddress sends for a street.
func structuredAsk(street, city, state, postcode string) map[string]string {
	p := map[string]string{
		"format": "jsonv2", "limit": "5", "addressdetails": "1",
		"street": street, "city": city, "state": state,
	}
	if postcode != "" {
		p["postalcode"] = postcode
	}
	return p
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

// bodyServer answers every request with body.
func bodyServer(t *testing.T, body []byte, calls *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// recordedRows returns the recorded rows for recordedFor, all of them, or
// only those at the given indexes.
func recordedRows(t *testing.T, rec recordedVenues, recordedFor map[string]string, only ...int) []byte {
	t.Helper()
	raw, ok := rec.rowsFor(recordedFor)
	if !ok {
		t.Fatalf("no recorded answer for %v", recordedFor)
	}
	if len(only) == 0 {
		return raw
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("parse rows: %v", err)
	}
	var picked []json.RawMessage
	for _, i := range only {
		picked = append(picked, rows[i])
	}
	b, _ := json.Marshal(picked)
	return b
}

// geocodeWith answers q with body and reports the outcome.
func geocodeWith(t *testing.T, body []byte, q AddressQuery) (AddressResult, bool) {
	t.Helper()
	var calls int32
	res, ok, err := newTestClient(bodyServer(t, body, &calls).URL).GeocodeAddress(context.Background(), q)
	if err != nil {
		t.Fatalf("GeocodeAddress: %v", err)
	}
	return res, ok
}

// TestRecordedVenueLadders runs the whole lookup ladder for every recorded
// venue against the recorded answers: the stored form finds nothing acceptable
// for any of them (as in production), and the rewrite resolves every one
// except The Aquarium, whose "226 Broadway N" has nothing to rewrite.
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
					t.Errorf("requests = %d, want 1: nothing to rewrite", calls)
				}
				return
			}
			if hitRung < 1 {
				t.Fatalf("want a rewrite hit (the stored form found nothing in production), got rung %d", hitRung+1)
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

// TestProductionWrongHits replays the recorded answers for three stored lines
// production placed wrongly when it took the first row unchecked. Each must
// now be refused or placed on the venue.
func TestProductionWrongHits(t *testing.T) {
	rec := loadRecordedVenues(t)
	teragram := structuredAsk("1234 W. 7th Street", "Los Angeles", "CA", "")
	tests := []struct {
		name     string
		body     []byte
		q        AddressQuery
		wantHit  bool
		lat, lng float64
	}{
		{"Balboa Theatre: the only row is in Escondido (guard a), not placed",
			recordedRows(t, rec, structuredAsk("868 Fourth Avenue", "San Diego", "CA", "92101")),
			AddressQuery{Street: "868 Fourth Avenue", City: "San Diego", State: "CA", Zipcode: "92101"}, false, 0, 0},
		{"Teragram Ballroom without a zipcode: San Pedro and downtown both pass, 35 km apart (guard d), not placed",
			recordedRows(t, rec, teragram),
			AddressQuery{Street: "1234 W. 7th Street", City: "Los Angeles", State: "CA"}, false, 0, 0},
		{"Teragram Ballroom with its zipcode: the San Pedro row is refused (guard c), placed downtown",
			recordedRows(t, rec, teragram),
			AddressQuery{Street: "1234 W. 7th Street", City: "Los Angeles", State: "CA", Zipcode: "90017"}, true, 34.0516899, -118.2671329},
		{"Teragram Ballroom with its zipcode when only the San Pedro row comes back: refused (guard c)",
			recordedRows(t, rec, teragram, 0),
			AddressQuery{Street: "1234 W. 7th Street", City: "Los Angeles", State: "CA", Zipcode: "90017"}, false, 0, 0},
		{"Armory: the road point production took has no house number (guard b); placed on the venue",
			recordedRows(t, rec, structuredAsk("500 6th Street South", "Minneapolis", "MN", "55415")),
			AddressQuery{Street: "500 6th Street South", City: "Minneapolis", State: "MN", Zipcode: "55415"}, true, 44.9752066, -93.2635039},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, ok := geocodeWith(t, tt.body, tt.q)
			if ok != tt.wantHit {
				t.Fatalf("ok=%v, want %v (res %+v)", ok, tt.wantHit, res)
			}
			if tt.wantHit && (math.Abs(res.Latitude-tt.lat) > 1e-6 || math.Abs(res.Longitude-tt.lng) > 1e-6) {
				t.Fatalf("placed at %v,%v, want %v,%v", res.Latitude, res.Longitude, tt.lat, tt.lng)
			}
		})
	}
}

// TestGeocodeAddress_CityAsNominatimNamesIt replays recorded answers for a
// Manhattan venue stored as "New York" and a Las Vegas Strip venue stored as
// "Las Vegas": the rows carry those city names, so guard (a) passes them.
func TestGeocodeAddress_CityAsNominatimNamesIt(t *testing.T) {
	rec := loadRecordedVenues(t)
	bowery := structuredAsk("6 Delancey St", "New York", "NY", "10002")
	boweryQ := AddressQuery{Street: "6 Delancey St", City: "New York", State: "NY", Zipcode: "10002"}

	// OSM also holds a "6 Delancey Street" about 800 m east of the venue, so
	// with every recorded row the lookup is two places (guard d), a miss.
	if _, ok := geocodeWith(t, recordedRows(t, rec, bowery), boweryQ); ok {
		t.Fatal("two passing places 800 m apart must be a miss")
	}
	// Without that row, the venue's own rows pass every guard.
	res, ok := geocodeWith(t, recordedRows(t, rec, bowery, 0, 2), boweryQ)
	if !ok || math.Abs(res.Latitude-40.7204449) > 1e-6 {
		t.Fatalf("the venue's own rows must pass: ok=%v res=%+v", ok, res)
	}

	strip := structuredAsk("3545 S Las Vegas Blvd", "Las Vegas", "NV", "")
	res, ok = geocodeWith(t, recordedRows(t, rec, strip), AddressQuery{Street: "3545 S Las Vegas Blvd", City: "Las Vegas", State: "NV"})
	if !ok || math.Abs(res.Latitude-36.1177429) > 1e-6 {
		t.Fatalf("a Strip address stored as Las Vegas must resolve: ok=%v res=%+v", ok, res)
	}
}

// TestGeocodeAddress_RoadRowWithTheVenuesPostcode: a road row carries no house
// number, so guard (b) alone refuses it even when its city and postcode are
// the venue's.
func TestGeocodeAddress_RoadRowWithTheVenuesPostcode(t *testing.T) {
	road := []byte(`[{"lat":"44.9684","lon":"-93.2492","osm_type":"way","category":"highway","type":"residential","place_rank":26,
	  "address":{"road":"6th Street South","city":"Minneapolis","ISO3166-2-lvl4":"US-MN","postcode":"55415","country_code":"us"}}]`)
	if _, ok := geocodeWith(t, road, AddressQuery{Street: "500 6th Street South", City: "Minneapolis", State: "MN", Zipcode: "55415"}); ok {
		t.Fatal("a road row without the house number must be refused")
	}
}

// TestGeocodeAddress_HoldsTheMatch replays Union Transfer's recorded rows
// (1026 Spring Garden Street, Philadelphia, 19123) against queries they do
// and do not answer.
func TestGeocodeAddress_HoldsTheMatch(t *testing.T) {
	rec := loadRecordedVenues(t)
	body := recordedRows(t, rec, structuredAsk("1026 Spring Garden St", "Philadelphia", "PA", ""))
	tests := []struct {
		name string
		q    AddressQuery
		want bool
	}{
		{"the query the rows answer", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", State: "PA"}, true},
		{"the same, with the rows' postcode", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", State: "PA", Zipcode: "19123"}, true},
		{"another postcode (guard c)", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", State: "PA", Zipcode: "19130"}, false},
		{"another city (guard a)", AddressQuery{Street: "1026 Spring Garden St", City: "Pittsburgh", State: "PA"}, false},
		{"the same city name in another state", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", State: "MS"}, false},
		{"another country", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", Country: "Canada"}, false},
		{"another street sharing only its type (guard b)", AddressQuery{Street: "1026 Arch Street", City: "Philadelphia", State: "PA"}, false},
		{"another street, abbreviated", AddressQuery{Street: "1026 Arch St", City: "Philadelphia", State: "PA"}, false},
		{"a longer street name", AddressQuery{Street: "1026 Spring Garden Hill St", City: "Philadelphia", State: "PA"}, false},
		{"another house number", AddressQuery{Street: "1028 Spring Garden St", City: "Philadelphia", State: "PA"}, false},
		{"a state stored by name", AddressQuery{Street: "1026 Spring Garden St", City: "Philadelphia", State: "Pennsylvania", Country: "US"}, true},
		{"a stored line with its tail is compared as its street", AddressQuery{Street: "1026 Spring Garden St, Philadelphia, PA 19123", City: "Philadelphia", State: "PA"}, true},
		{"a tail postcode that is not the rows' (guard c)", AddressQuery{Street: "1026 Spring Garden St, Philadelphia, PA 19130", City: "Philadelphia", State: "PA"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := geocodeWith(t, body, tt.q); ok != tt.want {
				t.Fatalf("ok=%v, want %v", ok, tt.want)
			}
		})
	}
}

// TestGeocodeAddress_ComparesTheNormalisedStreet: The Basement's recorded rows
// name "8th Avenue South"; its stored "1604 Eighth Ave South" matches them
// only once normalised, which is what every lookup compares against.
func TestGeocodeAddress_ComparesTheNormalisedStreet(t *testing.T) {
	rec := loadRecordedVenues(t)
	body := recordedRows(t, rec, map[string]string{
		"format": "jsonv2", "limit": "5", "addressdetails": "1",
		"street": "1604 8th Ave South", "city": "Nashville", "state": "TN", "country": "USA",
	})
	if _, ok := geocodeWith(t, body, AddressQuery{Street: "1604 Eighth Ave South", City: "Nashville", State: "TN", Country: "USA"}); !ok {
		t.Fatal("the stored spelling must be compared as its normalised street")
	}
}

// TestGeocodeAddress_DirectionsAndGrid replays recorded rows whose road
// carries a direction against queries naming another street or side.
func TestGeocodeAddress_DirectionsAndGrid(t *testing.T) {
	rec := loadRecordedVenues(t)
	lastExit := recordedRows(t, rec, structuredAsk("717 S Central Ave", "Phoenix", "AZ", ""))
	urban := recordedRows(t, rec, structuredAsk("241 South 500 East", "Salt Lake City", "UT", ""))
	tests := []struct {
		name string
		body []byte
		q    AddressQuery
		want bool
	}{
		{"South Central Avenue for its own address", lastExit,
			AddressQuery{Street: "717 S Central Ave", City: "Phoenix", State: "AZ"}, true},
		{"South Central Avenue for North Central", lastExit,
			AddressQuery{Street: "717 N Central Ave", City: "Phoenix", State: "AZ"}, false},
		{"the grid street 500 East for its own address", urban,
			AddressQuery{Street: "241 South 500 East", City: "Salt Lake City", State: "UT", Zipcode: "84102"}, true},
		{"the grid street 500 East for the other side of the baseline (guard c)", urban,
			AddressQuery{Street: "241 North 500 East", City: "Salt Lake City", State: "UT", Zipcode: "84103"}, false},
		{"the grid street 500 East for the transposed 241 East 500 South", urban,
			AddressQuery{Street: "241 East 500 South", City: "Salt Lake City", State: "UT", Zipcode: "84102"}, false},
		{"a grid line with a trailing type", urban,
			AddressQuery{Street: "241 S 500 E St", City: "Salt Lake City", State: "UT", Zipcode: "84102"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := geocodeWith(t, tt.body, tt.q); ok != tt.want {
				t.Fatalf("ok=%v, want %v", ok, tt.want)
			}
		})
	}
}

// templeRow is a constructed Salt Lake City row: no live answer for these
// streets was recorded.
func templeRow(road string) []byte {
	return []byte(`[{"lat":"40.7690","lon":"-111.8930","osm_type":"node","category":"place","type":"house","place_rank":30,
	  "address":{"house_number":"123","road":"` + road + `","city":"Salt Lake City","ISO3166-2-lvl4":"US-UT","postcode":"84101","country_code":"us"}}]`)
}

// TestGeocodeAddress_DirectionInsideTheName: in Salt Lake City "South
// Temple", "North Temple" and "West Temple" are different streets in one
// downtown postcode, so a direction inside the name is part of it.
func TestGeocodeAddress_DirectionInsideTheName(t *testing.T) {
	tests := []struct {
		street, road string
		want         bool
	}{
		{"123 W South Temple", "West South Temple", true},
		{"123 W South Temple", "West Temple", false},
		{"123 W South Temple", "South West Temple", false},
		{"123 W North Temple", "West Temple", false},
		{"123 S West Temple", "South West Temple", true},
	}
	for _, tt := range tests {
		q := AddressQuery{Street: tt.street, City: "Salt Lake City", State: "UT", Zipcode: "84101"}
		if _, ok := geocodeWith(t, templeRow(tt.road), q); ok != tt.want {
			t.Errorf("%q against %q: ok=%v, want %v", tt.street, tt.road, ok, tt.want)
		}
	}
}

// TestGeocodeAddress_PostcodeOnEveryPath: Kilby Court's recorded rows carry
// 84101. A venue postcode that disagrees refuses them, whether it is the
// zipcode, the LinePostcode a ladder passes, or the tail of the street sent.
func TestGeocodeAddress_PostcodeOnEveryPath(t *testing.T) {
	rec := loadRecordedVenues(t)
	body := recordedRows(t, rec, structuredAsk("741 South Kilby Court", "Salt Lake City", "UT", ""))
	base := AddressQuery{Street: "741 South Kilby Court", City: "Salt Lake City", State: "UT"}
	tests := []struct {
		name string
		edit func(q *AddressQuery)
		want bool
	}{
		{"no postcode known", func(q *AddressQuery) {}, true},
		{"the zipcode agrees", func(q *AddressQuery) { q.Zipcode = "84101" }, true},
		{"the zipcode disagrees", func(q *AddressQuery) { q.Zipcode = "84111" }, false},
		{"the ladder's LinePostcode disagrees", func(q *AddressQuery) { q.LinePostcode = "84111" }, false},
		{"the tail of the street sent agrees", func(q *AddressQuery) { q.Street = "741 South Kilby Court, Salt Lake City, UT 84101" }, true},
		{"the tail of the street sent disagrees", func(q *AddressQuery) { q.Street = "741 South Kilby Court, Salt Lake City, UT 84111" }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := base
			tt.edit(&q)
			if _, ok := geocodeWith(t, body, q); ok != tt.want {
				t.Fatalf("ok=%v, want %v", ok, tt.want)
			}
		})
	}
}

// TestGeocodeAddress_WithoutAHouseNumber: a line that does not start with a
// house number skips guard (b), but the city, postcode and one-place guards
// still hold.
func TestGeocodeAddress_WithoutAHouseNumber(t *testing.T) {
	row := func(city, postcode, lat string) string {
		return `{"lat":"` + lat + `","lon":"-111.9","osm_type":"way","category":"amenity","type":"marketplace","place_rank":30,
		  "address":{"road":"Mill Avenue","city":"` + city + `","postcode":"` + postcode + `","ISO3166-2-lvl4":"US-AZ","country_code":"us"}}`
	}
	q := AddressQuery{Street: "Downtown Market", City: "Phoenix", State: "AZ"}
	tests := []struct {
		name string
		body string
		q    AddressQuery
		want bool
	}{
		{"in the city", "[" + row("Phoenix", "85004", "33.45") + "]", q, true},
		{"in another city (guard a)", "[" + row("Tempe", "85281", "33.42") + "]", q, false},
		{"another postcode (guard c)", "[" + row("Phoenix", "85004", "33.45") + "]",
			AddressQuery{Street: q.Street, City: q.City, State: q.State, Zipcode: "85008"}, false},
		{"two places in the city (guard d)", "[" + row("Phoenix", "85004", "33.45") + "," + row("Phoenix", "85004", "33.55") + "]", q, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := geocodeWith(t, []byte(tt.body), tt.q); ok != tt.want {
				t.Fatalf("ok=%v, want %v", ok, tt.want)
			}
		})
	}
}

// TestGeocodeAddress_CityIsALocalityNotTheState: the display name of any row
// in New York State ends in "New York", so the city must come from the row's
// locality components alone.
func TestGeocodeAddress_CityIsALocalityNotTheState(t *testing.T) {
	buffalo := []byte(`[{"lat":"42.88","lon":"-78.87","osm_type":"node","category":"place","type":"house","place_rank":30,
	  "display_name":"100, Main Street, Buffalo, Erie County, New York, 14202, United States",
	  "address":{"house_number":"100","road":"Main Street","city":"Buffalo","state":"New York","ISO3166-2-lvl4":"US-NY","country_code":"us"}}]`)
	if _, ok := geocodeWith(t, buffalo, AddressQuery{Street: "100 Main St", City: "New York", State: "NY"}); ok {
		t.Fatal("a Buffalo row must not pass for New York City")
	}
	if _, ok := geocodeWith(t, buffalo, AddressQuery{Street: "100 Main St", City: "Buffalo", State: "NY"}); !ok {
		t.Fatal("the row must pass for its own city")
	}
}

// TestGeocodeAddress_RowsApartAreAmbiguous: two rows that both pass but stand
// blocks apart are two candidate places, and neither is taken (guard d); rows
// of one address a few metres apart still resolve.
func TestGeocodeAddress_RowsApartAreAmbiguous(t *testing.T) {
	row := func(lat, lon string) string {
		return `{"lat":"` + lat + `","lon":"` + lon + `","osm_type":"node","category":"place","type":"house","place_rank":30,
		  "address":{"house_number":"300","road":"Broadway","city":"Seattle","ISO3166-2-lvl4":"US-WA","country_code":"us"}}`
	}
	q := AddressQuery{Street: "300 Broadway", City: "Seattle", State: "WA"}
	if _, ok := geocodeWith(t, []byte("["+row("47.6100", "-122.3200")+","+row("47.6102", "-122.3201")+"]"), q); !ok {
		t.Fatal("rows metres apart are one address")
	}
	if _, ok := geocodeWith(t, []byte("["+row("47.6100", "-122.3200")+","+row("47.6190", "-122.3200")+"]"), q); ok {
		t.Fatal("rows a kilometre apart are two places")
	}
}

// TestGeocodeAddress_RejectsRoadLevelRows: Urban Lounge with the grid
// directions still abbreviated reaches only the road "500 East", which carries
// no house number (guard b).
func TestGeocodeAddress_RejectsRoadLevelRows(t *testing.T) {
	rec := loadRecordedVenues(t)
	var calls int32
	c := newTestClient(replayServer(t, rec, &calls).URL)
	_, ok, err := c.GeocodeAddress(context.Background(),
		AddressQuery{Street: "241 S 500 E", City: "Salt Lake City", State: "UT", LinePostcode: "84102"})
	if err != nil || ok || calls != 1 {
		t.Fatalf("want a clean miss after one request, got ok=%v err=%v calls=%d", ok, err, calls)
	}
}

// TestUnmappedAddressStaysAMiss: an address OpenStreetMap does not hold
// answers nothing to the stored form or the rewritten one. The address is
// synthetic.
func TestUnmappedAddressStaysAMiss(t *testing.T) {
	var calls int32
	c := newTestClient(bodyServer(t, []byte(`[]`), &calls).URL)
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

// TestGeocodeAddress_NoStreetOrCityNoRequest: without a street there is
// nothing to look up, and without a city no row can pass guard (a).
func TestGeocodeAddress_NoStreetOrCityNoRequest(t *testing.T) {
	var calls int32
	c := newTestClient(bodyServer(t, []byte(`[]`), &calls).URL)
	for _, q := range []AddressQuery{
		{Street: "  ", City: "Springfield", State: "IL"},
		{Street: "4321 Unmapped Ln", State: "IL"},
	} {
		if _, ok, err := c.GeocodeAddress(context.Background(), q); ok || err != nil {
			t.Fatalf("%+v: ok=%v err=%v", q, ok, err)
		}
	}
	if calls != 0 {
		t.Fatalf("requests = %d, want 0", calls)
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
		{"241 S 500 E St", "500 East", true},
		{"500 6th Street South", "South 6th Street", true},
		{"1337 India Street", "Kettner Street", false},
		{"1337 India Street", "West India Street", false},
		{"717 S Central Ave", "North Central Avenue", false},
		{"241 South 500 East", "500 South", false},
		{"241 S 500 E St", "500 South", false},
		{"1001 N 7th St", "North 7th Avenue", false},
		{"100 Main St", "Main Avenue", false},
		{"94 Pike St", "Pike Place", false},
		{"100 Park Pl", "Park Avenue", false},
		{"1001 N 7th St", "North 7th Street", true},
		{"100 Court St", "Court Street", true},
		{"100 St Marks Pl", "Saint Marks Place", true},
		{"100 Ave A", "Avenue A", true},
		{"123 W South Temple", "West South Temple", true},
		{"123 W South Temple", "West Temple", false},
		{"123 W South Temple", "South West Temple", false},
		{"100 Street", "Main Street", false},
		{"Main Street", "Main Street", false},
	}
	for _, tt := range tests {
		if got := streetNameAgrees(tt.street, tt.road); got != tt.want {
			t.Errorf("streetNameAgrees(%q, %q) = %v, want %v", tt.street, tt.road, got, tt.want)
		}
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
