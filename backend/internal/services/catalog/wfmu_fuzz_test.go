package catalog

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

func loadWFMUFixture(f *testing.F, name string) []byte {
	f.Helper()
	body, err := os.ReadFile("testdata/" + name)
	if err != nil {
		f.Fatal(err)
	}
	return body
}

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
		`<table class="showlist"><tr><td>Set break</table>`,
		`<table class="showlist"><tr><td>A<td><table class="showlist"><tr><td>B<td>C`,
	} {
		f.Add([]byte(s))
	}
	f.Add(loadWFMUFixture(f, "wfmu_playlist_comment_widget.html"))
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

// The comments table is never read as the song table, and an unmarked table
// needs 3 rows to be read as one.
func TestParseWFMUPlaylistPage_UnmarkedTable(t *testing.T) {
	const row = "<tr><td>Artist<td>Track"
	for page, want := range map[string]int{
		"<table>" + strings.Repeat(row, 2):                     0,
		"<table>" + strings.Repeat(row, 3):                     3,
		`<table id="comments-table">` + strings.Repeat(row, 3): 0,
	} {
		plays, err := parseWFMUPlaylistPage([]byte(page))
		if err != nil || len(plays) != want {
			t.Errorf("%q: read %d plays, %v; want %d", page, len(plays), err, want)
		}
	}
}

// Nested tables do not each search the tables below them again.
func TestParseWFMUPlaylistPage_NestedTableCost(t *testing.T) {
	var page strings.Builder
	page.WriteString(strings.Repeat("<table><caption>", 150) + "<p>")
	for i := range 100 {
		fmt.Fprintf(&page, "<b a=%d>", i)
	}
	page.WriteString(strings.Repeat("<p>x", 1000))

	start := time.Now()
	_, err := parseWFMUPlaylistPage([]byte(page.String()))
	if took := time.Since(start); err != nil || took > 3*time.Second {
		t.Fatalf("a page of %d bytes took %v, %v; want at most 3 s", page.Len(), took, err)
	}
}

var wfmuProgramCode = regexp.MustCompile(`^[A-Za-z0-9]+$`)

// Rule: each program code appears once and with a schedule that passes the
// check its writer applies, and no more cells are skipped than the page has.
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
	f.Add(loadWFMUFixture(f, "wfmu_table.html"))
	f.Fuzz(func(t *testing.T, body []byte) {
		entries, skipped, err := parseWFMUScheduleTable(body)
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
				<tr><td colspan="500"></td><td colspan="500"></td><td class="program"><span id="KDBprogram-WA"></span>
				<span class="program_time">6-9am</span></td></tr></table>`
			entries, skipped, err := parseWFMUScheduleTable([]byte(page))
			if err != nil || skipped != 0 || len(entries) != 1 || !hasSlot(&entries[0], 1, "06:00", "09:00") {
				t.Fatalf("got %+v, %d skipped, %v; want WA on Monday 06:00-09:00", entries, skipped, err)
			}
		})
	}
}

// Neither one huge colspan nor the columns of many wide cells may cost more
// than a small page does. Allocation stands in for steps, because each column a
// cell takes is a map entry.
func TestParseWFMUScheduleTable_GridCost(t *testing.T) {
	for name, page := range map[string]string{
		"one huge colspan": `<table><tr><th class="day" colspan="10000000">MONDAY</th></tr></table>`,
		"500 wide cells":   `<table><tr><th class="day">MONDAY</th></tr><tr>` + strings.Repeat(`<td colspan="1000">`, 500) + `</table>`,
	} {
		t.Run(name, func(t *testing.T) {
			var err error
			allocated := allocatedBy(func() { _, _, err = parseWFMUScheduleTable([]byte(page)) })
			if err != nil || allocated > 4<<20 {
				t.Fatalf("a page of %d bytes allocated %d bytes, %v; want at most 4 MB", len(page), allocated, err)
			}
		})
	}
}

// A program cell too far right to be read is counted, not lost.
func TestParseWFMUScheduleTable_SkipsProgramPastGrid(t *testing.T) {
	page := `<table><tr><th class="day">MONDAY</th></tr><tr><td colspan="1000"></td><td colspan="1000"></td>
		<td class="program"><span id="KDBprogram-WA"></span></td></tr></table>`
	entries, skipped, err := parseWFMUScheduleTable([]byte(page))
	if err != nil || len(entries) != 0 || skipped != 1 {
		t.Fatalf("got %+v, %d skipped, %v; want no entry and 1 skipped", entries, skipped, err)
	}
}

// Each row walks only the columns a rowspan still holds.
func TestParseWFMUScheduleTable_ReleasedColumnCost(t *testing.T) {
	page := `<table><tr><th class="day">MONDAY</th></tr><tr><td colspan="1000"></td><td colspan="1000"></td></tr>` +
		strings.Repeat("<tr>", 200000) + "</table>"
	start := time.Now()
	_, _, err := parseWFMUScheduleTable([]byte(page))
	if took := time.Since(start); err != nil || took > 3*time.Second {
		t.Fatalf("200000 empty rows took %v, %v; want at most 3 s", took, err)
	}
}

// Nested program cells do not each read the text of every title link inside them
// once per link.
func TestParseWFMUScheduleTable_NestedCellCost(t *testing.T) {
	page := `<table><tr><td class="hour"><th class="day">MONDAY<tr>` +
		strings.Repeat(`<td class="hour">3pm<td class="program"><a class="show-title-link"><table><tr>`, 60) +
		"<td>" + strings.Repeat("x", 40000)
	var err error
	allocated := allocatedBy(func() { _, _, err = parseWFMUScheduleTable([]byte(page)) })
	if err != nil || allocated > 20<<20 {
		t.Fatalf("a page of %d bytes allocated %d bytes, %v; want at most 20 MB", len(page), allocated, err)
	}
}

// One unclosed table in a program cell puts the rest of the grid inside that
// cell. Its programs are still read: a short but successful read would clear the
// stored schedule of every program it lost.
func TestParseWFMUScheduleTable_UnclosedTableInCell(t *testing.T) {
	body, err := os.ReadFile("testdata/wfmu_table.html")
	if err != nil {
		t.Fatal(err)
	}
	intact, _, err := parseWFMUScheduleTable(body)
	if err != nil {
		t.Fatal(err)
	}
	cell := regexp.MustCompile(`(?i)<td[^>]*class="?program[^>]*>`)
	cells := cell.FindAllIndex(body, -1)
	if len(cells) < 50 {
		t.Fatalf("found %d program cells in the saved page", len(cells))
	}
	for _, i := range []int{5, 25, 40} {
		at := cells[i][1]
		broken := string(body[:at]) + "<table>" + string(body[at:])
		entries, skipped, err := parseWFMUScheduleTable([]byte(broken))
		if err != nil || len(entries) < len(intact)-1 {
			t.Errorf("table opened in cell %d: read %d programs, %d skipped, %v; the intact page has %d",
				i, len(entries), skipped, err, len(intact))
		}
	}
}
