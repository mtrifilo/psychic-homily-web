package catalog

import (
	"context"
	"testing"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/geo"
)

// The verified fallback rungs of geocodeStreetAddress, on venues from the
// recorded production set (geo/testdata/nominatim_recorded_venues.json, whose
// answers geo.TestRecordedVenueLadders replays against the real client). These
// tests pin what the ladder asks for and in which order; the recorded answers
// pin what Nominatim says to each ask.

const unionTransferStored = "1026 Spring Garden St, Philadelphia, PA"

func unionTransferQuery() geo.AddressQuery {
	return geo.AddressQuery{Street: unionTransferStored, City: "Philadelphia", State: "PA"}
}

// TestNormalisedFormRunsAfterTheStoredFormMisses: Union Transfer's street field
// holds the whole postal line, which the structured search cannot find; the
// line cut to its street resolves. Two requests.
func TestNormalisedFormRunsAfterTheStoredFormMisses(t *testing.T) {
	g := &recordingGeocoder{verifiedHits: map[string]geo.AddressResult{
		verifiedAsk(geo.LookupStructured, "1026 Spring Garden St"): {Latitude: 39.96, Longitude: -75.16, Precision: geo.PrecisionRooftop},
	}}

	res, ok, err := geocodeStreetAddress(context.Background(), g, unionTransferQuery(), unionTransferStored)

	if err != nil || !ok || res.Precision != geo.PrecisionRooftop {
		t.Fatalf("want the normalised hit: res=%+v ok=%v err=%v", res, ok, err)
	}
	if len(g.asked) != 1 || g.asked[0] != unionTransferStored {
		t.Fatalf("the stored form must go first and alone, got %v", g.asked)
	}
	if len(g.verified) != 1 {
		t.Fatalf("a structured hit must not also cost the free-text search, got %v", g.verified)
	}
}

// TestFreeTextRunsLast: The Aquarium's "226 Broadway N" has nothing to
// normalise, so the structured verified rung would resend the stored form and
// is skipped; only the free-text search finds OSM's "Broadway".
func TestFreeTextRunsLast(t *testing.T) {
	q := geo.AddressQuery{Street: "226 Broadway N", City: "Fargo", State: "ND"}
	g := &recordingGeocoder{verifiedHits: map[string]geo.AddressResult{
		verifiedAsk(geo.LookupFreeText, "226 Broadway N"): {Latitude: 46.88, Longitude: -96.79, Precision: geo.PrecisionRooftop},
	}}

	_, ok, err := geocodeStreetAddress(context.Background(), g, q, "226 Broadway N")

	if err != nil || !ok {
		t.Fatalf("want the free-text hit: ok=%v err=%v", ok, err)
	}
	if len(g.asked) != 1 || len(g.verified) != 1 || g.verified[0] != "free text: 226 Broadway N" {
		t.Fatalf("got %v then %v", g.asked, g.verified)
	}
}

// TestFullLadderOrder: every rung, in order, when each misses.
func TestFullLadderOrder(t *testing.T) {
	stored := "75 M.L.K. Jr Dr SW, Atlanta, GA"
	q := geo.AddressQuery{Street: geo.ExpandStreetAbbreviations(stored), City: "Atlanta", State: "GA"}
	g := &recordingGeocoder{}

	_, ok, err := geocodeStreetAddress(context.Background(), g, q, stored)

	if ok || err != nil {
		t.Fatalf("want a clean miss: ok=%v err=%v", ok, err)
	}
	wantAsked := []string{stored, "75 Martin Luther King Jr Dr SW, Atlanta, GA"}
	wantVerified := []string{
		"structured: 75 Martin Luther King Jr Dr SW",
		"free text: 75 Martin Luther King Jr Dr SW",
	}
	if len(g.asked) != 2 || g.asked[0] != wantAsked[0] || g.asked[1] != wantAsked[1] {
		t.Fatalf("asked %v, want %v", g.asked, wantAsked)
	}
	if len(g.verified) != 2 || g.verified[0] != wantVerified[0] || g.verified[1] != wantVerified[1] {
		t.Fatalf("verified %v, want %v", g.verified, wantVerified)
	}
}

// TestStoredHitSkipsEveryFallback: anything resolving as stored today must
// resolve identically, at the cost of one request.
func TestStoredHitSkipsEveryFallback(t *testing.T) {
	g := &recordingGeocoder{hits: map[string]geo.AddressResult{
		unionTransferStored: {Latitude: 1, Longitude: 2, Precision: geo.PrecisionInterpolated},
	}}

	res, ok, err := geocodeStreetAddress(context.Background(), g, unionTransferQuery(), unionTransferStored)

	if err != nil || !ok || res.Precision != geo.PrecisionInterpolated {
		t.Fatalf("want the stored-form hit unchanged: res=%+v ok=%v err=%v", res, ok, err)
	}
	if len(g.asked) != 1 || len(g.verified) != 0 {
		t.Fatalf("got %v then %v", g.asked, g.verified)
	}
}

// TestNoHouseNumberNoVerifiedRungs: a fallback hit is verified against the
// house number, so a street without one gets no fallback request.
func TestNoHouseNumberNoVerifiedRungs(t *testing.T) {
	q := geo.AddressQuery{Street: "Downtown, Austin, TX", City: "Austin", State: "TX"}
	g := &recordingGeocoder{}

	_, ok, err := geocodeStreetAddress(context.Background(), g, q, "Downtown, Austin, TX")

	if ok || err != nil || len(g.asked) != 1 || len(g.verified) != 0 {
		t.Fatalf("ok=%v err=%v asked=%v verified=%v", ok, err, g.asked, g.verified)
	}
}

// TestDeclinedVerifiedRungReportsAnError: the budget guard covers the verified
// rungs too. Returning the held miss would memoize it, and the sweep would
// skip the venue until the rules next change.
func TestDeclinedVerifiedRungReportsAnError(t *testing.T) {
	g := &recordingGeocoder{verifiedHits: map[string]geo.AddressResult{
		verifiedAsk(geo.LookupStructured, "1026 Spring Garden St"): {Latitude: 39.96, Longitude: -75.16, Precision: geo.PrecisionRooftop},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	_, ok, err := geocodeStreetAddress(ctx, g, unionTransferQuery(), unionTransferStored)

	if ok || err == nil {
		t.Fatalf("want an error, not a miss: ok=%v err=%v", ok, err)
	}
	if len(g.verified) != 0 {
		t.Fatalf("the verified rung must be declined, got %v", g.verified)
	}
}

// TestStreetGeocodeQueryKeepsTheStoredLine: normalisation is for the lookup
// only. The key a geocode is stored under, and so the freshness gate, stays on
// the address as stored.
func TestStreetGeocodeQueryKeepsTheStoredLine(t *testing.T) {
	addr := unionTransferStored
	v := &catalogm.Venue{Address: &addr, City: "Philadelphia", State: "PA"}

	if got := streetGeocodeQuery(v).Key(); got != unionTransferStored+", Philadelphia, PA" {
		t.Fatalf("key = %q", got)
	}
}

// TestStreetGeocodeAttempted pins the retry rule: a hit or a miss recorded
// under the current rules is skipped; a miss recorded under any older rules,
// including the unversioned memo, is retried.
func TestStreetGeocodeAttempted(t *testing.T) {
	addr := "226 Broadway N"
	key := "226 Broadway N, Fargo, ND"
	lat, lng := 46.88, -96.79
	str := func(s string) *string { return &s }
	tests := []struct {
		name     string
		stored   *string
		hasCoord bool
		want     bool
	}{
		{"never attempted", nil, false, false},
		{"hit under the current key", str(key), true, true},
		{"unversioned miss memo", str(key), false, false},
		{"miss under the current rules", str(streetGeocodeMissMemo(key)), false, true},
		{"miss under older rules", str("miss v1 | " + key), false, false},
		{"miss for an older address", str(streetGeocodeMissMemo("1 Old St, Fargo, ND")), false, false},
		{"hit for an older address", str("1 Old St, Fargo, ND"), true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &catalogm.Venue{Address: &addr, City: "Fargo", State: "ND", GeocodedAddress: tt.stored}
			if tt.hasCoord {
				v.StreetLatitude, v.StreetLongitude = &lat, &lng
			}
			if got := streetGeocodeAttempted(v); got != tt.want {
				t.Fatalf("streetGeocodeAttempted = %v, want %v", got, tt.want)
			}
		})
	}
}
