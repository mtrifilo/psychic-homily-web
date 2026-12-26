package pipeline

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Rule: the key is only a-z and 0-9, normalizing it again changes nothing, and
// "&" reads as "and".
func FuzzNormalizeArtistName(f *testing.F) {
	for _, s := range []string{
		"", "Club XCX", "Club X.C.X", "Florence & the Machine", "  Spaced  Out  ", "Mötley Crüe",
		"東京 22", "Мумий Тролль", "Jose\u0301", "🔥 Band 🔥", "\u212Aelvin", "bad\xffbytes",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		key := NormalizeArtistName(name)
		if strings.Trim(key, "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
			t.Fatalf("NormalizeArtistName(%q) = %q, which keeps other characters", name, key)
		}
		if again := NormalizeArtistName(key); again != key {
			t.Fatalf("NormalizeArtistName(%q) = %q, but normalizing that gives %q", name, key, again)
		}
		if spelled := NormalizeArtistName(strings.ReplaceAll(name, "&", "and")); spelled != key {
			t.Fatalf("%q keys to %q, but with & spelled out to %q", name, key, spelled)
		}
	})
}

// Rule: the date read is the one the string starts with, whatever zone follows,
// and dateOnly is true exactly when nothing follows.
func FuzzParseCalendarDate(f *testing.F) {
	for _, s := range []string{
		"2026-01-25", "2026-01-25T00:00:00Z", "2026-01-25T19:00:00Z", "2026-01-25T19:00:00-07:00", "2026-01-25T23:59:59.5+14:00",
		"2024-02-29", "2025-02-29", "0000-01-01", "2026-13-01", "", "Jan 25, 2026", "２０２６-01-25",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		date, dateOnly, err := parseCalendarDate(s)
		if err != nil {
			if !date.IsZero() || dateOnly {
				t.Fatalf("refused %q but returned (%v, %v)", s, date, dateOnly)
			}
			return
		}
		stated := date.Format("2006-01-02")
		if !strings.HasPrefix(s, stated) {
			t.Fatalf("%q was read as %s", s, stated)
		}
		if dateOnly != (s == stated) {
			t.Fatalf("%q reported dateOnly=%v", s, dateOnly)
		}
	})
}

// Rule: an accepted time is on the clock, a time with no am or pm is accepted
// only when it cannot be a 12-hour reading, and writing the result as a 12-hour
// time reads back the same.
func FuzzParseClockTime(f *testing.F) {
	for _, s := range []string{
		"7:00 pm", "6:30PM", "7:00 p.m.", "7:00\u00a0PM", "12:00 am", "12:00 pm", "19:00", "00:30",
		"7:00", "12:00", "19:00 pm", "0:30 am", "7:75 pm", "25:00", "doors at 7", "", "٧:٠٠ pm", "7:00\xffpm",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		hour, minute, ok := parseClockTime(raw)
		if !ok {
			if hour != 0 || minute != 0 {
				t.Fatalf("refused %q but returned %d:%d", raw, hour, minute)
			}
			return
		}
		if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
			t.Fatalf("%q was read as %d:%d", raw, hour, minute)
		}
		if !strings.ContainsAny(raw, "mM") && hour >= 1 && hour <= 12 {
			t.Fatalf("%q names no half of the day but was read as %d:%02d", raw, hour, minute)
		}
		half := "am"
		if hour >= 12 {
			half = "pm"
		}
		written := fmt.Sprintf("%d:%02d %s", (hour+11)%12+1, minute, half)
		if h, m, ok := parseClockTime(written); !ok || h != hour || m != minute {
			t.Fatalf("%q was read as %d:%02d, but %q reads as %d:%02d (%v)", raw, hour, minute, written, h, m, ok)
		}
	})
}

// billingSeparator finds the separators parseArtistsFromTitle checks first, in
// the title itself and so without any offset from a rewritten copy.
var billingSeparator = regexp.MustCompile(`(?i) (?:ft\.|feat\.|featuring|w/) `)

// loneBillingSeparator returns where the title's only billing separator starts,
// and false when it has none or several. Two can share a space ("A w/ ft. B").
func loneBillingSeparator(title string) (int, bool) {
	first := billingSeparator.FindStringIndex(title)
	if first == nil || billingSeparator.MatchString(title[first[0]+1:]) {
		return 0, false
	}
	return first[0], true
}

// Rule: a title that is not blank yields no blank name, every name is text
// from the title in title order, and the name before a lone billing separator
// is exactly what the title has there.
func FuzzParseArtistsFromTitle(f *testing.F) {
	for _, s := range []string{
		"", "The National", " Artist A , Artist B ", "Artist A with Artist B, Artist C", "A / B | C + D",
		"Tom & Jerry", "The National Band & Radiohead Group", "Red Vox ft. special guests Super Guitar Bros.",
		"Headliner featuring A, B", "A w/ B", "東京 22 feat. Мумий Тролль", "🔥 with Jose\u0301", "bad\xff with bytes",
		"ȺȺȺȺ ft. B", "İstanbul Trio with B", "A ft. specİal guests B", "A w/ ft. B",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, title string) {
		names := parseArtistsFromTitle(title)
		if strings.TrimSpace(title) == "" {
			return
		}
		rest := title
		for _, name := range names {
			if name == "" || name != strings.TrimSpace(name) {
				t.Fatalf("parseArtistsFromTitle(%q) = %q, which has a blank or untrimmed name", title, names)
			}
			at := strings.Index(rest, name)
			if at < 0 {
				t.Fatalf("parseArtistsFromTitle(%q) = %q, but %q is not next in the title", title, names, name)
			}
			rest = rest[at+len(name):]
		}
		at, ok := loneBillingSeparator(title)
		if !ok {
			return
		}
		if head := strings.TrimSpace(title[:at]); head != "" && (len(names) == 0 || names[0] != head) {
			t.Fatalf("parseArtistsFromTitle(%q) = %q, want %q first", title, names, head)
		}
	})
}

// writtenNumber matches each number a price string states.
var writtenNumber = regexp.MustCompile(`\d+(?:,\d+)*(?:\.\d+)?`)

// Rule: a price is finite, not negative, and a number the string states, or
// zero for a string that says free. An advance price is never above the door
// price, and an oversized string states none.
func FuzzParseEventPrices(f *testing.F) {
	for _, s := range []string{
		"", "$18", "$23.81", "20", "Free", "No Cover", "TBA", "$20 adv / $25 door", "$25 door / $20 adv",
		"$20adv/$25door", "$\u00a020 adv / $\u00a025 door", "$1,234.50", "$1,20", "$1234567", "$10.00-$30.00",
		"$20+", "1e10", "NaN", "-5", "Infinity", "0x1p10", "$20 advance, $5 more at the door", "$٢٠", "$20\xff",
		strings.Repeat("$1 adv ", 40),
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		advance, door := parseEventPrices(s)
		if len(s) > maxPriceTextBytes && (advance != nil || door != nil) {
			t.Fatalf("read a price from %d bytes", len(s))
		}
		for _, price := range []*float64{advance, door} {
			if price == nil {
				continue
			}
			if *price < 0 || math.IsNaN(*price) || math.IsInf(*price, 0) {
				t.Fatalf("%q was read as %v", s, *price)
			}
			if !statesPrice(s, *price) {
				t.Fatalf("%q was read as %v, which it does not state", s, *price)
			}
		}
		if advance != nil && door != nil && *advance > *door {
			t.Fatalf("%q was read as %v in advance and %v at the door", s, *advance, *door)
		}
	})
}

func statesPrice(s string, price float64) bool {
	for _, n := range writtenNumber.FindAllString(s, -1) {
		if v, err := strconv.ParseFloat(strings.ReplaceAll(n, ",", ""), 64); err == nil && v == price {
			return true
		}
	}
	words := strings.ToLower(strings.Join(strings.Fields(s), " "))
	return price == 0 && (words == "free" || words == "no cover")
}
