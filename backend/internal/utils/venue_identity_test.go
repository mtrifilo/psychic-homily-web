package utils

import (
	"encoding/json"
	"os"
	"testing"
)

type corpusVenue struct{ Name, City, State, Country string }

func sameRoom(a, b corpusVenue) bool {
	id := func(v corpusVenue) VenueIdentity {
		return IdentifyVenue(v.Name, VenuePlace{City: v.City, State: v.State, Country: v.Country})
	}
	return id(a).SameRoom(id(b))
}

// The ph CLI's tests read the same file, which is what holds the two rules together.
func TestVenueMatchCorpus(t *testing.T) {
	raw, err := os.ReadFile("testdata/venue_match_corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	type pair struct {
		Why  string
		A, B corpusVenue
	}
	var corpus struct{ Same, Different []pair }
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	if len(corpus.Same) == 0 || len(corpus.Different) == 0 {
		t.Fatal("the corpus is empty")
	}
	check := func(pairs []pair, want bool) {
		for _, p := range pairs {
			if sameRoom(p.A, p.B) != want || sameRoom(p.B, p.A) != want {
				t.Errorf("%s: %+v and %+v: want same room = %v", p.Why, p.A, p.B, want)
			}
		}
	}
	check(corpus.Same, true)
	check(corpus.Different, false)
}

func TestIdentifyVenue_NamesWithoutARoom(t *testing.T) {
	phoenix := VenuePlace{City: "Phoenix", State: "AZ"}
	for name, want := range map[string]string{
		"The Phoenix": "phoenix", "Phoenix": "phoenix", "Phoenix, AZ": "phoenixaz", "The": "the", "???": "???", " ": "",
	} {
		if got := IdentifyVenue(name, phoenix).key; got != want {
			t.Errorf("key of %q = %q, want %q", name, got, want)
		}
	}
}

// Rule: the name followed by its own city is the same room as the name, unless
// the name is nothing but the city or an article.
func FuzzIdentifyVenue(f *testing.F) {
	for _, s := range awkwardNames {
		f.Add(s, "Tucson")
		f.Add("Hall "+s, s)
	}
	f.Add("Myth Live", "St. Paul")
	f.Add("Dosey Doe", "The Woodlands")
	f.Fuzz(func(t *testing.T, name, city string) {
		words := venueWords(name)
		p := VenuePlace{City: city, State: "TX"}
		if len(words) == 0 || (len(words) == 1 && words[0] == "the") || withoutTail(words, placeWords(city)) != nil {
			return
		}
		if got, want := IdentifyVenue(name+" "+city, p).key, nameKey(words); len(placeWords(city)) > 0 && got != want {
			t.Fatalf("key of %q in %q = %q, want %q", name+" "+city, city, got, want)
		}
	})
}
