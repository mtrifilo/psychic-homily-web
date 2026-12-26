package utils

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// awkwardNames are the shapes example tests tend to miss: other scripts,
// combining marks, emoji, letters whose lowercase form has a different byte
// length, and invalid UTF-8.
var awkwardNames = []string{
	"東京 22", "Мумий Тролль", "فيروز", "Cafe\u0301 Du Nord", "🔥 Room 🔥",
	"İstanbul Hall", "Ⱥrena", "\u212Aelvin", "bad\xffbytes", "\u00a0", "&", "the", "'",
}

// httpWithHost restates the accepted shape without url.Parse: an http or https
// scheme, "://", and an authority that is a bracketed address or a name without
// a colon, with at most one port after it. Text before a bracketed address is
// not checked, because url.Parse drops it and the function never sees it.
var httpWithHost = regexp.MustCompile(`^(?i:https?)://(?:[^/?#]*@)?(?:[^/?#]*\[[^/?#]+\]|[^/?#:@]+)(?::\d*)?(?:[/?#]|$)`)

// Rule: an accepted value is blank, or an absolute http or https URL that names
// a host.
func FuzzValidateHTTPURL(f *testing.F) {
	for _, s := range []string{
		"", "   ", "https://example.com", "http://example.com:8080/a?b=c#d", " HTTPS://EXAMPLE.com ",
		"https://user:pw@example.com/", "https://[::1%25]]", "https://[2606:2800:220:1::1]:443/x", "https://例え.jp/",
		"javascript:alert(1)", "data:text/html,foo", "//example.com", "/path/only", "https://",
		"https:example.com", "https://::1", "https://::80/x", "https://2606:2800::1/x", "https://example.com:80:80/x", "https:///path", "https://?q", "://example.com", "https://%zz",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ValidateHTTPURL(s, "Website") != nil {
			return
		}
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return
		}
		if !httpWithHost.MatchString(trimmed) {
			t.Fatalf("accepted %q, which is not an http or https URL with a host", s)
		}
		u, err := url.Parse(trimmed)
		if err != nil {
			t.Fatalf("accepted %q, which does not parse: %v", s, err)
		}
		if u.Hostname() == "" {
			t.Fatalf("accepted %q, which names no host", s)
		}
	})
}

// Rule: an accepted value is "" or https://instagram.com/<handle>. The function
// refuses URLs by design, so stability is checked on the handle it stored: that
// handle normalizes to the same URL.
func FuzzNormalizeInstagramHandle(f *testing.F) {
	for _, s := range []string{
		"", "@", "bandname", "@new_ig", "  @new_ig  ", "band.name", "evil.com", "..", "@@x",
		"https://evil.test", "https://instagram.com/realband", "instagram.com/realband", "band/name", "javascript:alert(1)", "band name",
		strings.Repeat("a", 30), strings.Repeat("a", 31), "ｂａｎｄ", "band\n", "東京", "a\xff",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got, err := NormalizeInstagramHandle(raw)
		if err != nil {
			if got != "" {
				t.Fatalf("refused %q but returned %q", raw, got)
			}
			return
		}
		if got == "" {
			if s := strings.TrimSpace(raw); s != "" && s != "@" {
				t.Fatalf("%q states a handle but normalized to nothing", raw)
			}
			return
		}
		if err := ValidateSocialHost("instagram", "Instagram", got); err != nil {
			t.Fatalf("%q normalized to %q, which the stored-link rule refuses: %v", raw, got, err)
		}
		u, err := url.Parse(got)
		if err != nil || u.Scheme != "https" || u.Host != "instagram.com" || u.RawQuery != "" || u.Fragment != "" {
			t.Fatalf("%q normalized to %q, not an https://instagram.com/<handle> URL", raw, got)
		}
		handle := strings.TrimPrefix(u.Path, "/")
		if strings.ContainsAny(handle, "/:") {
			t.Fatalf("%q stored handle %q, which is URL-shaped", raw, handle)
		}
		again, err := NormalizeInstagramHandle(handle)
		if err != nil || again != got {
			t.Fatalf("%q stored handle %q, which normalizes to (%q, %v), want %q", raw, handle, again, err, got)
		}
	})
}

// Rule: the key is words of letters and numbers joined by single spaces, and
// surrounding space in the name does not change it.
func FuzzNormalizeVenueName(f *testing.F) {
	for _, s := range append([]string{
		"", "7th St Entry", "The Empty Bottle", "Mo's Irish Pub", "Haute & Freddy", "  Salt   Shed  ",
		"Venue/Annex", "Rock-n-Roll", "The The",
	}, awkwardNames...) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		key := NormalizeVenueName(name)
		if key != strings.Join(strings.Fields(key), " ") {
			t.Fatalf("NormalizeVenueName(%q) = %q, not single-spaced words", name, key)
		}
		for _, r := range key {
			if r != ' ' && !unicode.IsLetter(r) && !unicode.IsNumber(r) {
				t.Fatalf("NormalizeVenueName(%q) = %q, which keeps %q", name, key, r)
			}
		}
		if padded := NormalizeVenueName(" \t" + name + "\n "); padded != key {
			t.Fatalf("surrounding space changed the key of %q from %q to %q", name, key, padded)
		}
	})
}

// Rule: when ok is true the key is not empty, and the key followed by the
// city's words is the whole name's key, so exactly the city was removed. A
// city's leading "the" counts as one of its words.
func FuzzVenueNameWithoutTrailingCity(f *testing.F) {
	for _, s := range [][2]string{
		{"Rialto Theatre Tucson", "Tucson"}, {"Myth Live St Paul", "St. Paul"},
		{"Dosey Doe The Woodlands", "The Woodlands"}, {"The Woodlands", "The Woodlands"},
		{"The Phoenix", "Phoenix"}, {"Phoenix", "Phoenix"}, {"Valley Bar", ""}, {"", "Phoenix"},
		{"Le Dropkick Bar Orléans", "Orléans"}, {"Brooklyn Steel", "Brooklyn"},
	} {
		f.Add(s[0], s[1])
	}
	for _, s := range awkwardNames {
		f.Add("Hall "+s, s)
		f.Add(s+" Tucson", "Tucson")
	}
	f.Fuzz(func(t *testing.T, name, city string) {
		key, ok := VenueNameWithoutTrailingCity(name, city)
		if !ok {
			if key != "" {
				t.Fatalf("(%q, %q) = (%q, false), want an empty key", name, city, key)
			}
			return
		}
		if key == "" {
			t.Fatalf("(%q, %q) returned an empty key with ok true", name, city)
		}
		whole, cityKey := NormalizeVenueName(name), NormalizeVenueName(city)
		if words := strings.Fields(strings.ToLower(city)); len(words) > 1 && words[0] == "the" {
			cityKey = "the " + cityKey
		}
		if whole != key+" "+cityKey {
			t.Fatalf("(%q, %q) = %q, but the name's key is %q and the city's is %q", name, city, key, whole, cityKey)
		}
	})
}
