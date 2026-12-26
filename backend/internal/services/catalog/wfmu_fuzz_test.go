package catalog

import (
	"bytes"
	"regexp"
	"runtime"
	"strings"
	"testing"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// allocatedBy returns the bytes parse allocated.
func allocatedBy(parse func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	parse()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// countTag counts the places body could open tag, so it is never below the
// number of such elements the HTML parser builds.
func countTag(body []byte, tag string) int {
	return bytes.Count(bytes.ToLower(body), []byte("<"+tag))
}

// Rule: a play has an artist, positions run from 0 without a gap, an optional
// field is absent rather than blank, and each play has at least two cells of
// its own in the page.
func FuzzParseWFMUPlaylistPage(f *testing.F) {
	for _, s := range []string{
		"", wfmuPlaylistPageHTML, wfmuPlaylistWithPromosHTML, wfmuEmptyPlaylistHTML, wfmuMinimalColumnsHTML,
		`<table class="showlist"><tr><td>東京 22<td>ⓁⒾⓋⒺ<td>Мумий Тролль</table>`,
		`<table id="playlist"><tr><td>Jose` + "\u0301" + `<td>🔥<tr><td>bad` + "\xff" + `<td>x</table>`,
		`<table><tr><td>A<td>B<tr><td>&nbsp;<td>C<tr><td>D<td>E</table>`,
		`<TABLE CLASS=showlist><TR><TD COLSPAN=99999999>A<TD>B`,
		`<table class="showlist"><tr><td>A<td><table class="showlist"><tr><td>B<td>C`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		plays, err := parseWFMUPlaylistPage(body)
		if err != nil {
			if plays != nil {
				t.Fatalf("returned %d plays with error %v", len(plays), err)
			}
			return
		}
		if cells := countTag(body, "td"); 2*len(plays) > cells {
			t.Fatalf("read %d plays from %d cells", len(plays), cells)
		}
		for i, play := range plays {
			if play.Position != i {
				t.Fatalf("play %d has position %d", i, play.Position)
			}
			if strings.TrimSpace(play.ArtistName) == "" {
				t.Fatalf("play %d names no artist", i)
			}
			for field, value := range map[string]*string{
				"track": play.TrackTitle, "album": play.AlbumTitle, "label": play.LabelName, "comment": play.DJComment,
			} {
				if value != nil && strings.TrimSpace(*value) == "" {
					t.Fatalf("play %d has a blank %s instead of none", i, field)
				}
			}
			if y := play.ReleaseYear; y != nil && (*y < 1900 || *y > 2100) {
				t.Fatalf("play %d has release year %d", i, *y)
			}
		}
	})
}

var (
	wfmuProgramCode = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	spanAttribute   = regexp.MustCompile(`(?i)((?:col|row)spa)n`)
)

// Rule: each program code appears once and with a schedule that passes the
// check its writer applies, no more cells are skipped than the page has, and
// the numbers in rowspan and colspan do not drive the memory used. The last is
// measured against the same page without them, because the HTML parser's own
// memory is not in proportion to a page's length.
func FuzzParseWFMUScheduleTable(f *testing.F) {
	const show = `<span id="KDBprogram-WA"></span><a class="show-title-link" href="/playlists/WA">Wake</a>`
	for _, s := range []string{
		"", "<table></table>",
		`<table><tr><th class="day" colspan="10000000">MONDAY</th></tr></table>`,
		`<table><tr><th class="day" colspan="99999999999999999999">MONDAY</th></tr></table>`,
		`<table><tr><td class="hour"><th class="day">MONDAY<th class="day">SATURDAY<tr><td class="hour">6am` +
			`<td class="program" rowspan="2">` + show + `<span class="program_time">6-9am</span>` +
			`<td class="program" rowspan="99999999">` + show + `<span class="program_time">Mid-3am</span>` +
			`<tr><td class="hour">9am<td class="program">` + show + `</table>`,
		`<table><tr><td class="hour"><th class="day">MONDAY<tr><td class="hour">3pm<td class="program">` +
			show + `(3 - 3:01)<span id="KDBprogram-SW"></span><a class="show-title-link">東京 🔥</a>(3:01 - 6)</table>`,
		`<p>` + strings.Repeat(`<b a=1><b a=2><b a=3>`, 100) + strings.Repeat(`<p>x`, 1000) +
			`<table><tr><th class="day">MONDAY</table>`,
		`<table><tr><th class="day">` + "\xff" + `<th class="day" rowspan="-1" colspan="0">sunday</table>`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		var entries []WFMUScheduleEntry
		var skipped int
		var err error
		allocated := allocatedBy(func() { entries, skipped, err = parseWFMUScheduleTable(body) })

		plain := spanAttribute.ReplaceAll(body, []byte("${1}x"))
		if base := allocatedBy(func() { _, _, _ = parseWFMUScheduleTable(plain) }); allocated > 10*base+8<<20 {
			t.Fatalf("a page of %d bytes allocated %d bytes, and %d without its spans", len(body), allocated, base)
		}
		cells := countTag(body, "td") + countTag(body, "th")
		if err != nil {
			if entries != nil || skipped != 0 {
				t.Fatalf("returned %d entries, %d skipped with error %v", len(entries), skipped, err)
			}
			return
		}
		if skipped < 0 || skipped > cells {
			t.Fatalf("skipped %d of %d cells", skipped, cells)
		}
		seen := map[string]bool{}
		for _, e := range entries {
			if !wfmuProgramCode.MatchString(e.Code) || seen[e.Code] {
				t.Fatalf("program code %q is malformed or repeated", e.Code)
			}
			seen[e.Code] = true
			if len(e.Slots) == 0 {
				t.Fatalf("program %q has no slot", e.Code)
			}
			if err := (catalogm.RadioSchedule{Timezone: wfmuScheduleTimezone, Slots: e.Slots}).Validate(); err != nil {
				t.Fatalf("program %q: %v", e.Code, err)
			}
		}
	})
}

// A colspan above the HTML standard's 1000 is read as 1000, also when the
// number does not fit an int.
func TestParseWFMUScheduleTable_ColspanLimit(t *testing.T) {
	for _, colspan := range []string{"1000", "1001", "10000000", "99999999999999999999"} {
		t.Run(colspan, func(t *testing.T) {
			page := `<table><tr><td class="hour" colspan="` + colspan + `"></td><th class="day">MONDAY</th></tr>
				<tr><td colspan="1000"></td><td class="program"><span id="KDBprogram-WA"></span>
				<span class="program_time">6-9am</span></td></tr></table>`
			entries, skipped, err := parseWFMUScheduleTable([]byte(page))
			if err != nil || skipped != 0 || len(entries) != 1 || !hasSlot(&entries[0], 1, "06:00", "09:00") {
				t.Fatalf("got %+v, %d skipped, %v; want WA on Monday 06:00-09:00", entries, skipped, err)
			}
		})
	}
}

// The columns of many wide cells do not multiply with the rows below them: 10
// times the page costs about 10 times the steps, not 100 times. Allocation
// stands in for steps, because the columns a page reaches are what each row
// walks.
func TestParseWFMUScheduleTable_GridCost(t *testing.T) {
	page := `<table><tr><th class="day">MONDAY</th></tr><tr>` + strings.Repeat(`<td colspan="1000">`, 500) + `</table>`
	var err error
	allocated := allocatedBy(func() { _, _, err = parseWFMUScheduleTable([]byte(page)) })
	if err != nil || allocated > 4<<20 {
		t.Fatalf("500 wide cells allocated %d bytes, %v; want at most 4 MB", allocated, err)
	}
}
