package urlguard

import (
	"encoding/json"
	"maps"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
)

// hostSpellings is testdata/host_spellings.json. The image fetcher's tests
// (frontend/lib/og/remoteImage.hosts.test.ts) read the same file, so the two
// layers block the same names and give a host one class.
type hostSpellings struct {
	BlockedNames    []string       `json:"blockedNames"`
	BlockedSuffixes []string       `json:"blockedSuffixes"`
	Cases           []hostSpelling `json:"cases"`
}

// hostSpelling is one row. A host the two layers treat differently on purpose,
// or that URL parser versions read differently, belongs in a Go-only test
// instead: TestCheckLiteralHost_StricterThanTheParser when it is refused here,
// TestCheckLiteralHost_NewerIDNAMappings when a changed IDNA mapping is why.
type hostSpelling struct {
	// Group says what the spelling exercises; it only labels the test.
	Group string `json:"group"`
	// Host is the text between "https://" and the next slash, userinfo included.
	Host string `json:"host"`
	// Parsed is the hostname the WHATWG URL parser reads, nil when it refuses
	// the host. The frontend test holds this column to a real parser.
	Parsed *string `json:"parsed"`
	// Public is whether both layers let the host through. False covers an
	// internal address or name and a host that is no host at all.
	Public bool `json:"public"`
}

func readHostSpellings(t *testing.T) hostSpellings {
	t.Helper()
	raw, err := os.ReadFile("testdata/host_spellings.json")
	if err != nil {
		t.Fatal(err)
	}
	var table hostSpellings
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	if len(table.Cases) == 0 {
		t.Fatal("the shared table has no cases")
	}
	return table
}

// TestBlockedHosts_MatchTheSharedTable holds this package's lists to the shared
// ones; the frontend test does the same for its own.
func TestBlockedHosts_MatchTheSharedTable(t *testing.T) {
	table := readHostSpellings(t)
	names := slices.Sorted(maps.Keys(blockedHostNames))
	if want := slices.Sorted(slices.Values(table.BlockedNames)); !slices.Equal(names, want) {
		t.Errorf("blockedHostNames = %q, the shared table has %q", names, want)
	}
	suffixes := slices.Sorted(slices.Values(blockedHostSuffixes))
	if want := slices.Sorted(slices.Values(table.BlockedSuffixes)); !slices.Equal(suffixes, want) {
		t.Errorf("blockedHostSuffixes = %q, the shared table has %q", suffixes, want)
	}
}

// TestCheckLiteralHost_StricterThanTheParser covers hosts this side refuses
// although some or all URL parsers read a name in them.
func TestCheckLiteralHost_StricterThanTheParser(t *testing.T) {
	for _, host := range []string{
		"my_cdn.example.com",     // underscore
		"r3---sn-ab.example.com", // hyphens in positions three and four
		"-cdn.example.com",       // leading hyphen
		"xn--",                   // folds to an empty host
		"xn--localhost-",         // folds to localhost
		`example.com\[2606:4700::6810:85e5]`,
	} {
		if got, err := CheckLiteralHost("https://"+host+"/x.jpg", "Image URL"); err == nil {
			t.Errorf("CheckLiteralHost(%q) = %q, nil; want a refusal", host, got)
		}
	}
}

// TestCheckLiteralHost_NewerIDNAMappings covers letters whose IDNA mapping
// changed between Unicode versions. URL parsers read them as different public
// names, or refuse them, depending on the version, so they cannot be rows of the
// shared table. This side reads them by the newer mapping.
func TestCheckLiteralHost_NewerIDNAMappings(t *testing.T) {
	for host, want := range map[string]string{
		"stra\u1e9ee.example": "xn--strae-oqa.example",
		"\u04c0.example":      "xn--s5a.example",
	} {
		if got, err := CheckLiteralHost("https://"+host+"/x.jpg", "Image URL"); err != nil || got != want {
			t.Errorf("CheckLiteralHost(%+q) = %q, %v; want %q, nil", host, got, err, want)
		}
	}
}

// TestCheckLiteralHost_SharedSpellings holds the write-time check to the shared
// table: a host is read as the URL parser reads it. CheckLiteralHost never
// resolves, so no row looks anything up.
func TestCheckLiteralHost_SharedSpellings(t *testing.T) {
	for _, c := range readHostSpellings(t).Cases {
		t.Run(c.Group+"/"+url.PathEscape(c.Host), func(t *testing.T) {
			got, err := CheckLiteralHost("https://"+c.Host+"/x.jpg", "Image URL")
			if !c.Public {
				if err == nil {
					t.Fatalf("CheckLiteralHost(%+q) = %q, nil; want a refusal", c.Host, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckLiteralHost(%+q) = %v, want nil", c.Host, err)
			}
			// The name handed to the resolver is the one the fetcher would look
			// up; an address has nothing left to look up.
			want := strings.TrimSuffix(*c.Parsed, ".")
			if net.ParseIP(strings.Trim(want, "[]")) != nil {
				want = ""
			}
			if got != want {
				t.Errorf("CheckLiteralHost(%+q) = %q, want %q", c.Host, got, want)
			}
		})
	}
}
