package geo

import "testing"

// TestNormalizeStreetForLookup_RecordedVenues pins the lookup form of every
// address in the recorded set (testdata/nominatim_recorded_venues.json). Each
// expected form is the one whose recorded answer TestRecordedVenueLadders
// replays, so a rule change that alters a form also has to bring a recorded
// answer for it.
func TestNormalizeStreetForLookup_RecordedVenues(t *testing.T) {
	want := map[int]string{
		37:   "241 South 500 East", // city tail cut, grid directions spelled out
		65:   "741 South Kilby Court",
		278:  "1604 8th Ave South", // spelled-out ordinal
		299:  "1026 Spring Garden St",
		326:  "1006 Texas Ave",
		329:  "740 Water Street SW",
		335:  "6281 N College Ave",
		340:  "2367 Shattuck Ave",
		375:  "226 Broadway N", // nothing to rewrite, so no fallback is sent
		390:  "255 N. Virginia St",
		392:  "722 W Broad St",
		403:  "1503 E 7th Ave",
		439:  "717 S Central Ave",
		441:  "70 SW Century Drive",
		566:  "46 North Orange Ave",
		655:  "126 E Cabarrus Street",
		677:  "833 E Fern Ave",
		678:  "238 Vernon St",
		697:  "1729 Naud Street",
		698:  "1337 India Street",
		727:  "2015 E Riverside Drive", // city tail and building designator
		883:  "1159 24th St",
		953:  "191 E Toole Ave",
		971:  "20 Market Place",
		1396: "94 Pike St",           // unit designator
		1413: "3730 N. Clark Street", // floor designator; the period is harmless
	}
	rec := loadRecordedVenues(t)
	if len(rec.Venues) != len(want) {
		t.Fatalf("recorded set has %d venues, the table %d", len(rec.Venues), len(want))
	}
	for _, v := range rec.Venues {
		if got := NormalizeStreetForLookup(v.Address, v.City); got != want[v.ID] {
			t.Errorf("venue %d %q: got %q, want %q", v.ID, v.Address, got, want[v.ID])
		}
	}
}

// TestNormalizeStreetForLookup_LeavesNearMissesAlone: each rule must stay
// inside the shape it was evidenced on.
func TestNormalizeStreetForLookup_LeavesNearMissesAlone(t *testing.T) {
	tests := []struct {
		name, street, city, want string
	}{
		{"letter-named street is not a grid address", "740 E St NW", "Washington", "740 E St NW"},
		{"a street named Unit keeps its name", "12 Unit Rd", "Austin", "12 Unit Rd"},
		{"a tail naming another city stays", "100 Mill Ave, Tempe, AZ", "Phoenix", "100 Mill Ave, Tempe, AZ"},
		{"a tail that is not a city stays", "1 Main St, Downtown", "Austin", "1 Main St, Downtown"},
		{"a suite before another city stays", "1 Mill Ave, Suite 2, Tempe, AZ", "Phoenix", "1 Mill Ave, Suite 2, Tempe, AZ"},
		{"a suite word in the name stays", "12 Suite Rd", "Austin", "12 Suite Rd"},
		{"a designator would leave no street", "1 Unit 5", "Austin", "1 Unit 5"},
		{"a designator without a value stays", "15 Main Fl", "Austin", "15 Main Fl"},
		{"the leading token is never an ordinal rewrite", "First Ave", "Seattle", "First Ave"},
		{"no city, no tail cut", "1 Main St, Austin, TX", "", "1 Main St, Austin, TX"},
		{"surrounding space is trimmed", "  1 Main St ", "Austin", "1 Main St"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeStreetForLookup(tt.street, tt.city); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNormalizeStreetForLookup_RulesCompose(t *testing.T) {
	tests := []struct {
		street, city, want string
	}{
		{"500 E 400 S Unit 2, Salt Lake City, UT", "Salt Lake City", "500 East 400 South"},
		{"100 Fifth Avenue Floor 3", "New York", "100 5th Avenue"},
		{"12 w. 3 n.", "Provo", "12 West 3 North"},
		{"9 Twentieth St Building B", "Oakland", "9 20th St"},
		{"100 Main St Suite 200", "Austin", "100 Main St"},
		{"100 Main St, Ste 2", "Austin", "100 Main St"},
		{"100 Main St Apt. 4B", "Austin", "100 Main St"},
		{"100 Main St #2", "Austin", "100 Main St"},
		{"100 Main St, Suite 200, Austin, TX 78701", "Austin", "100 Main St"},
		{"100 Main St, Ste. 2, Unit B, Austin, TX", "Austin", "100 Main St"},
	}
	for _, tt := range tests {
		if got := NormalizeStreetForLookup(tt.street, tt.city); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.street, got, tt.want)
		}
	}
}

func TestStreetLinePostcode(t *testing.T) {
	tests := []struct {
		street, city, want string
	}{
		{"241 S. 500 E, Salt Lake City, UT 84102", "Salt Lake City", "84102"},
		{"1 Main St, Austin, TX 78701-1234", "Austin", "78701"},
		{"1 Main St, Suite 200, Austin, TX 78701", "Austin", "78701"},
		{"1026 Spring Garden St, Philadelphia, PA", "Philadelphia", ""},
		{"100 Mill Ave, Tempe, AZ 85281", "Phoenix", ""},
		{"94 Pike St Unit 11", "Seattle", ""},
	}
	for _, tt := range tests {
		if got := StreetLinePostcode(tt.street, tt.city); got != tt.want {
			t.Errorf("StreetLinePostcode(%q, %q) = %q, want %q", tt.street, tt.city, got, tt.want)
		}
	}
}

func TestStreetHouseNumber(t *testing.T) {
	tests := map[string]string{
		"1604 8th Ave South": "1604",
		"12A Main St":        "12A",
		"4321, Unmapped Ln":  "4321",
		"Unmapped Ln":        "",
		"1604":               "",
		"":                   "",
	}
	for street, want := range tests {
		if got := StreetHouseNumber(street); got != want {
			t.Errorf("StreetHouseNumber(%q) = %q, want %q", street, got, want)
		}
	}
}
