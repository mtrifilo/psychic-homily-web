package catalog

import (
	"context"
	"slices"
	"testing"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/geo"
)

// The verified fallback rung of geocodeStreetAddress, on venues from the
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
	g := &recordingGeocoder{hits: map[string]geo.AddressResult{
		"1026 Spring Garden St": {Latitude: 39.96, Longitude: -75.16, Precision: geo.PrecisionRooftop},
	}}

	res, ok, err := geocodeStreetAddress(context.Background(), g, unionTransferQuery(), unionTransferStored)

	if err != nil || !ok || res.Precision != geo.PrecisionRooftop {
		t.Fatalf("want the normalised hit: res=%+v ok=%v err=%v", res, ok, err)
	}
	want := []string{unionTransferStored, "1026 Spring Garden St"}
	if !slices.Equal(g.asked, want) || !slices.Equal(g.verified, want) {
		t.Fatalf("asked %v (verified %v), want the stored form then the street, both verified", g.asked, g.verified)
	}
}

// TestLinePostcodeReachesTheVerifiedLookup: the postcode in the stored line's
// tail is what lets a row filed under a road without the line's direction be
// taken (geo verifyAddressRow), so it must reach the verified lookup even
// though the normalised street no longer carries it.
func TestLinePostcodeReachesTheVerifiedLookup(t *testing.T) {
	stored := "741 South Kilby Court, Salt Lake City, UT 84101"
	q := geo.AddressQuery{Street: stored, City: "Salt Lake City", State: "UT"}
	g := &recordingGeocoder{}

	_, _, _ = geocodeStreetAddress(context.Background(), g, q, stored)

	if !slices.Equal(g.verified, []string{stored, "741 South Kilby Court"}) ||
		!slices.Equal(g.verifiedPostcodes, []string{"84101", "84101"}) {
		t.Fatalf("verified %v with postcodes %v", g.verified, g.verifiedPostcodes)
	}
}

// TestNothingToRewriteNoFallback: The Aquarium's "226 Broadway N" has nothing
// to normalise, so a second rung would resend the stored form and is
// skipped: one verified request, then a miss.
func TestNothingToRewriteNoFallback(t *testing.T) {
	q := geo.AddressQuery{Street: "226 Broadway N", City: "Fargo", State: "ND"}
	g := &recordingGeocoder{}

	_, ok, err := geocodeStreetAddress(context.Background(), g, q, "226 Broadway N")

	if ok || err != nil || len(g.asked) != 1 || len(g.verified) != 1 {
		t.Fatalf("ok=%v err=%v asked=%v verified=%v", ok, err, g.asked, g.verified)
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
	want := []string{stored, "75 Martin Luther King Jr Dr SW, Atlanta, GA", "75 Martin Luther King Jr Dr SW"}
	if !slices.Equal(g.asked, want) || !slices.Equal(g.verified, want) {
		t.Fatalf("asked %v (verified %v), want %v, all verified", g.asked, g.verified, want)
	}
}

// TestStoredHitSkipsEveryFallback: a stored form that resolves costs one
// request and is taken as it comes back.
func TestStoredHitSkipsEveryFallback(t *testing.T) {
	g := &recordingGeocoder{hits: map[string]geo.AddressResult{
		unionTransferStored: {Latitude: 1, Longitude: 2, Precision: geo.PrecisionInterpolated},
	}}

	res, ok, err := geocodeStreetAddress(context.Background(), g, unionTransferQuery(), unionTransferStored)

	if err != nil || !ok || res.Precision != geo.PrecisionInterpolated {
		t.Fatalf("want the stored-form hit unchanged: res=%+v ok=%v err=%v", res, ok, err)
	}
	if len(g.asked) != 1 {
		t.Fatalf("got %v", g.asked)
	}
}

// TestNoHouseNumberNoVerifiedRungs: a row cannot be verified against a street
// without a house number, so such an address keeps the plain stored-form
// lookup and gets no rewrite.
func TestNoHouseNumberNoVerifiedRungs(t *testing.T) {
	q := geo.AddressQuery{Street: "Downtown, Austin, TX", City: "Austin", State: "TX"}
	g := &recordingGeocoder{}

	_, ok, err := geocodeStreetAddress(context.Background(), g, q, "Downtown, Austin, TX")

	if ok || err != nil || len(g.asked) != 1 || len(g.verified) != 0 {
		t.Fatalf("ok=%v err=%v asked=%v verified=%v", ok, err, g.asked, g.verified)
	}
}

// TestDeclinedVerifiedRungReportsAnError: the budget guard covers the verified
// rung too. Returning the held miss would memoize it, and the sweep would
// skip the venue until the rules next change.
func TestDeclinedVerifiedRungReportsAnError(t *testing.T) {
	g := &recordingGeocoder{hits: map[string]geo.AddressResult{
		"1026 Spring Garden St": {Latitude: 39.96, Longitude: -75.16, Precision: geo.PrecisionRooftop},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	_, ok, err := geocodeStreetAddress(ctx, g, unionTransferQuery(), unionTransferStored)

	if ok || err == nil {
		t.Fatalf("want an error, not a miss: ok=%v err=%v", ok, err)
	}
	if !slices.Equal(g.asked, []string{unionTransferStored}) {
		t.Fatalf("the second rung must be declined, got %v", g.asked)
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
