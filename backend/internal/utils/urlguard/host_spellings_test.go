package urlguard

import (
	"encoding/json"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
)

// hostSpelling is one row of testdata/host_spellings.json. The image fetcher's
// tests (frontend/lib/og/remoteImage.hosts.test.ts) read the same file, so a
// host gets one class on both sides.
type hostSpelling struct {
	Group string `json:"group"`
	Host  string `json:"host"`
	// Parsed is the hostname the WHATWG URL parser reads, nil when it refuses
	// the host. The frontend test holds this column to a real parser.
	Parsed *string `json:"parsed"`
	Public bool    `json:"public"`
}

func readHostSpellings(t *testing.T) []hostSpelling {
	t.Helper()
	raw, err := os.ReadFile("testdata/host_spellings.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []hostSpelling `json:"cases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	if len(table.Cases) == 0 {
		t.Fatal("the shared table has no cases")
	}
	return table.Cases
}

// TestCheckLiteralHost_SharedSpellings holds the write-time check to the shared
// table: a host is read as the URL parser reads it. CheckLiteralHost never
// resolves, so no row looks anything up.
func TestCheckLiteralHost_SharedSpellings(t *testing.T) {
	for _, c := range readHostSpellings(t) {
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
