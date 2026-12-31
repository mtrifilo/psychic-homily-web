// Package mbdumptest writes small MusicBrainz downloads for tests.
package mbdumptest

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Kinds of link a fixture can hold, by their row in link_type.
const (
	MemberOfBand = 103
	Married      = 104
	IsPerson     = 108
)

// Dump is the content of a small download.
type Dump struct {
	// Artists maps an artist's row id to its MusicBrainz id.
	Artists map[int]string
	// Merged maps an old MusicBrainz id to the row that replaced it.
	Merged map[string]int
	Links  []Link

	// Names gives artists a name other than the default, by row, as COPY
	// writes it.
	Names map[int]string
	// Albums maps a release group's row id to its MusicBrainz id.
	Albums map[int]string
	// AlbumCredits gives release groups a title, a credit of their own and
	// secondary types, by row. One without has the credit of a stranger.
	AlbumCredits map[int]AlbumCredit
	// MergedAlbums maps an old release group id to the row that replaced it.
	MergedAlbums map[string]int
	Labels       []Label
	// MergedLabels maps an old label id to the row that replaced it.
	MergedLabels map[string]int
	Releases     []Release

	// Details gives artists a disambiguation, areas or an end, by row.
	Details map[int]Detail
	// OtherNames gives artists other names, by row, as COPY writes them.
	OtherNames map[int][]string
	Areas      []Area
	URLs       []URL
}

// Kinds of area a fixture can hold, by row.
const (
	Country     = 1
	Subdivision = 2
	City        = 3
	District    = 5
)

// Types of artist a fixture can hold, by row.
const (
	Person = 1
	Group  = 2
)

// Primary types of album a fixture can hold, by row.
const (
	Album  = 1
	Single = 2
	EP     = 3
)

// Secondary types of album a fixture can hold, by row.
const (
	Compilation = 1
	Live        = 6
)

// AlbumCredit is what else a release group's row holds.
type AlbumCredit struct {
	Title          string
	Names          []CreditName
	SecondaryTypes []int
	// PrimaryType 0 is none.
	PrimaryType int
}

// CreditName is one artist of a credit. JoinPhrase is the text after the name,
// as COPY writes it.
type CreditName struct {
	Artist         int
	As, JoinPhrase string
}

// Detail is what else an artist's row holds; 0 is none.
type Detail struct {
	Type                     int
	Comment                  string
	Area, BeginArea, EndYear int
	Ended                    bool
}

// Area is one area inside the area in row Within; 0 is none.
type Area struct {
	ID     int
	Name   string
	Type   int
	Within int
}

// URL is one web link of the artist in row Artist.
type URL struct {
	Artist int
	URL    string
	Ended  bool
	// Relation is the kind of link; empty is an official homepage.
	Relation string
}

// Kinds of label and release status a fixture can hold, by row.
const (
	OriginalProduction = 4
	BootlegProduction  = 5

	Official  = 1
	Promotion = 2
	Bootleg   = 3
	Cancelled = 6
)

// Label is one label; for each number 0 is none. Name is as COPY writes it.
type Label struct {
	ID                       int
	MBID, Name               string
	Type                     int
	Comment                  string
	Area, BeginYear, EndYear int
	Ended                    bool
}

// Release is one pressing of the release group in row Album; Status 0 is none.
type Release struct {
	ID          int
	MBID, Title string
	Album       int
	Status      int
	// Credits are the credited artists' rows, in order. Each is credited as
	// "credited <row>".
	Credits []int
	Labels  []ReleaseLabel
	// Dates are written as "2026-03-14", "2026-03" or "2026". The first is one
	// without a country, and the others each have one.
	Dates []string
}

// ReleaseLabel is one label entry; Label 0 is an entry without a label.
type ReleaseLabel struct {
	Label         int
	CatalogNumber string
}

// Link joins two artist rows.
type Link struct {
	Kind int
	A, B int
	// Ended is the link's own flag.
	Ended bool
}

// Write writes d as an unpacked download into a new directory.
func Write(t testing.TB, d Dump) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "mbdump"), 0o755); err != nil {
		t.Fatal(err)
	}
	tables := map[string]*strings.Builder{}
	row := func(table string, columns int, set map[int]string) {
		fields := make([]string, columns)
		for i := range fields {
			fields[i] = `\N`
			if v, ok := set[i]; ok {
				fields[i] = v
			}
		}
		if tables[table] == nil {
			tables[table] = &strings.Builder{}
		}
		tables[table].WriteString(strings.Join(fields, "\t") + "\n")
	}
	for id, gid := range d.Artists {
		// A name with a tab, a newline and a backslash, as COPY writes them.
		name := `A\tname\nwith \\ in it`
		if n, ok := d.Names[id]; ok {
			name = n
		}
		detail := d.Details[id]
		row("artist", 19, map[int]string{0: strconv.Itoa(id), 1: gid, 2: name, 7: optional(detail.EndYear), 10: optional(detail.Type), 11: optional(detail.Area),
			13: detail.Comment, 16: flag(detail.Ended), 17: optional(detail.BeginArea)})
	}
	for id, name := range map[int]string{Person: "Person", Group: "Group"} {
		row("artist_type", 6, map[int]string{0: strconv.Itoa(id), 1: name})
	}
	// A merge into an artist no fixture asks for, so the table is never empty.
	row("artist", 19, map[int]string{0: "900001", 1: "99999999-0000-4000-8000-000000000001", 16: "f"})
	row("artist_gid_redirect", 3, map[int]string{0: "99999999-0000-4000-8000-000000000002", 1: "900001"})
	for gid, id := range d.Merged {
		row("artist_gid_redirect", 3, map[int]string{0: gid, 1: strconv.Itoa(id)})
	}
	for id, kind := range map[int][2]string{
		MemberOfBand: {"5be4c609-9afa-4ea0-910b-12ffb71e3821", "member of band"},
		Married:      {"b2bf7a5d-2da6-4742-baf4-e38d8a7ad029", "married"},
		IsPerson:     {"dd9886f2-1dfe-4270-97db-283f6839a666", "is person"},
	} {
		row("link_type", 16, map[int]string{0: strconv.Itoa(id), 3: kind[0], 6: kind[1]})
	}
	links := append([]Link{{Kind: Married, A: 900001, B: 900001}}, d.Links...)
	for i, l := range links {
		id := strconv.Itoa(i + 1)
		row("link", 11, map[int]string{0: id, 1: strconv.Itoa(l.Kind), 10: flag(l.Ended)})
		row("l_artist_artist", 9, map[int]string{0: id, 1: id, 2: strconv.Itoa(l.A), 3: strconv.Itoa(l.B)})
	}
	writeAlbums(d, row)
	writePlacesAndURLs(d, row)
	for name, content := range tables {
		WriteTable(t, dir, name, content.String())
	}
	for name, content := range map[string]string{"SCHEMA_SEQUENCE": "31\n", "TIMESTAMP": "2026-12-16 00:28:11.465666+00\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// albumCredit is added to a release group's row to give the row of its credit.
const albumCredit = 700000

// writeAlbums writes the rows of the album tables. Row 900001 of each is there
// so that no table is empty, and no fixture asks for it.
func writeAlbums(d Dump, row func(table string, columns int, set map[int]string)) {
	for id, name := range map[int]string{OriginalProduction: "Original Production", BootlegProduction: "Bootleg Production"} {
		row("label_type", 6, map[int]string{0: strconv.Itoa(id), 1: name})
	}
	for id, name := range map[int]string{Official: "Official", Promotion: "Promotion", Bootleg: "Bootleg", Cancelled: "Cancelled"} {
		row("release_status", 6, map[int]string{0: strconv.Itoa(id), 1: name})
	}
	row("release_group", 8, map[int]string{0: "900001", 1: "99999999-0000-4000-8000-000000000003", 3: "900001"})
	for id, name := range map[int]string{Album: "Album", Single: "Single", EP: "EP"} {
		row("release_group_primary_type", 6, map[int]string{0: strconv.Itoa(id), 1: name})
	}
	for id, name := range map[int]string{Compilation: "Compilation", Live: "Live"} {
		row("release_group_secondary_type", 6, map[int]string{0: strconv.Itoa(id), 1: name})
	}
	row("release_group_secondary_type_join", 3, map[int]string{0: "900001", 1: strconv.Itoa(Live)})
	for id, gid := range d.Albums {
		album, credited := d.AlbumCredits[id]
		credit := "900001"
		if credited {
			credit = strconv.Itoa(albumCredit + id)
			row("artist_credit", 7, map[int]string{0: credit, 1: "credit", 2: strconv.Itoa(len(album.Names))})
			// Written last to first: the export keeps no order.
			for i := len(album.Names) - 1; i >= 0; i-- {
				n := album.Names[i]
				row("artist_credit_name", 5, map[int]string{0: credit, 1: strconv.Itoa(i), 2: strconv.Itoa(n.Artist), 3: n.As, 4: n.JoinPhrase})
			}
		}
		for _, kind := range album.SecondaryTypes {
			row("release_group_secondary_type_join", 3, map[int]string{0: strconv.Itoa(id), 1: strconv.Itoa(kind)})
		}
		row("release_group", 8, map[int]string{0: strconv.Itoa(id), 1: gid, 2: album.Title, 3: credit, 4: optional(album.PrimaryType)})
	}
	row("release_group_gid_redirect", 3, map[int]string{0: "99999999-0000-4000-8000-000000000006", 1: "900001"})
	for gid, id := range d.MergedAlbums {
		row("release_group_gid_redirect", 3, map[int]string{0: gid, 1: strconv.Itoa(id)})
	}
	for _, l := range append([]Label{{ID: 900001, MBID: "99999999-0000-4000-8000-000000000004"}}, d.Labels...) {
		row("label", 16, map[int]string{0: strconv.Itoa(l.ID), 1: l.MBID, 2: l.Name, 3: optional(l.BeginYear), 6: optional(l.EndYear), 10: optional(l.Type), 11: optional(l.Area),
			12: l.Comment, 15: flag(l.Ended)})
	}
	row("label_gid_redirect", 3, map[int]string{0: "99999999-0000-4000-8000-000000000007", 1: "900001"})
	for gid, id := range d.MergedLabels {
		row("label_gid_redirect", 3, map[int]string{0: gid, 1: strconv.Itoa(id)})
	}
	stranger := Release{ID: 900001, MBID: "99999999-0000-4000-8000-000000000005", Album: 900001, Credits: []int{900001}, Labels: []ReleaseLabel{{Label: 900001}}}
	row("release_country", 5, map[int]string{0: "900001", 1: "900001"})
	row("release_unknown_country", 4, map[int]string{0: "900001"})
	entries := 0
	for _, r := range append([]Release{stranger}, d.Releases...) {
		id := strconv.Itoa(r.ID)
		// Each release has an artist credit of its own, with the same row id.
		row("release", 14, map[int]string{0: id, 1: r.MBID, 2: r.Title, 3: id, 4: strconv.Itoa(r.Album), 5: optional(r.Status)})
		row("artist_credit", 7, map[int]string{0: id, 1: "credit", 2: strconv.Itoa(len(r.Credits))})
		// Written last to first: the export keeps no order.
		for i := len(r.Credits) - 1; i >= 0; i-- {
			artist := strconv.Itoa(r.Credits[i])
			row("artist_credit_name", 5, map[int]string{0: id, 1: strconv.Itoa(i), 2: artist, 3: "credited " + artist})
		}
		for i, date := range r.Dates {
			parts := strings.Split(date, "-")
			if i == 0 {
				row("release_unknown_country", 4, dateFields(map[int]string{0: id}, 1, parts))
			} else {
				row("release_country", 5, dateFields(map[int]string{0: id, 1: strconv.Itoa(i)}, 2, parts))
			}
		}
		for _, l := range r.Labels {
			entries++
			row("release_label", 5, map[int]string{0: strconv.Itoa(entries), 1: id, 2: optional(l.Label), 3: l.CatalogNumber})
		}
	}
}

// dateFields adds the parts of a date to set, from column year on, as COPY writes
// numbers.
func dateFields(set map[int]string, year int, parts []string) map[int]string {
	for i, part := range parts {
		set[year+i] = strings.TrimLeft(part, "0")
	}
	return set
}

// Rows of link and link_type that a fixture with places or web links has.
const (
	partOf       = 356
	homepage     = 183
	areaLink     = 800001
	urlLink      = 800002
	urlLinkEnded = 800003
	// Any other relation has a row of link_type and a row of link for each link.
	otherRelation = 900
	otherURLLink  = 800100
)

// writePlacesAndURLs writes the other names, areas and web links of a fixture
// that has any. A fixture without them keeps the tables other readers use as
// they are.
func writePlacesAndURLs(d Dump, row func(table string, columns int, set map[int]string)) {
	if len(d.OtherNames) == 0 && len(d.Areas) == 0 && len(d.URLs) == 0 {
		return
	}
	row("link_type", 16, map[int]string{0: strconv.Itoa(partOf), 3: "de7cc874-8b1b-3a05-8272-f3834c968fb7", 6: "part of"})
	row("link_type", 16, map[int]string{0: strconv.Itoa(homepage), 3: "fe33d22f-c3b0-4d68-bd53-a856badf2b15", 6: "official homepage"})
	row("link", 11, map[int]string{0: strconv.Itoa(areaLink), 1: strconv.Itoa(partOf), 10: "f"})
	row("link", 11, map[int]string{0: strconv.Itoa(urlLink), 1: strconv.Itoa(homepage), 10: "f"})
	row("link", 11, map[int]string{0: strconv.Itoa(urlLinkEnded), 1: strconv.Itoa(homepage), 10: "t"})

	alias := func(artist int, name string) {
		row("artist_alias", 16, map[int]string{0: "1", 1: strconv.Itoa(artist), 2: name})
	}
	alias(900001, "stranger")
	for artist, names := range d.OtherNames {
		for _, name := range names {
			alias(artist, name)
		}
	}
	for id, name := range map[int]string{Country: "Country", Subdivision: "Subdivision", City: "City", District: "District"} {
		row("area_type", 6, map[int]string{0: strconv.Itoa(id), 1: name})
	}
	for _, a := range append([]Area{{ID: 900001, Name: "Elsewhere", Within: 900002}, {ID: 900002, Name: "Far away"}}, d.Areas...) {
		row("area", 14, map[int]string{0: strconv.Itoa(a.ID), 2: a.Name, 3: optional(a.Type)})
		if a.Within != 0 {
			row("l_area_area", 9, map[int]string{0: "1", 1: strconv.Itoa(areaLink), 2: strconv.Itoa(a.Within), 3: strconv.Itoa(a.ID)})
		}
	}
	// One address is one row, whoever links to it.
	urlRows := map[string]string{}
	for i, u := range append([]URL{{Artist: 900001, URL: "https://stranger.example/"}}, d.URLs...) {
		id, link := strconv.Itoa(i+1), urlLink
		if u.Ended {
			link = urlLinkEnded
		}
		if u.Relation != "" {
			link = otherURLLink + i
			row("link_type", 16, map[int]string{0: strconv.Itoa(otherRelation + i), 3: "00000000-0000-4000-8000-" + fmt.Sprintf("%012d", i), 6: u.Relation})
			row("link", 11, map[int]string{0: strconv.Itoa(link), 1: strconv.Itoa(otherRelation + i), 10: flag(u.Ended)})
		}
		if urlRows[u.URL] == "" {
			urlRows[u.URL] = id
			row("url", 5, map[int]string{0: id, 2: u.URL})
		}
		row("l_artist_url", 9, map[int]string{0: id, 1: strconv.Itoa(link), 2: strconv.Itoa(u.Artist), 3: urlRows[u.URL]})
	}
}

// optional is a number as COPY writes it, 0 being none.
func optional(n int) string {
	if n == 0 {
		return `\N`
	}
	return strconv.Itoa(n)
}

func flag(on bool) string {
	if on {
		return "t"
	}
	return "f"
}

// ReadTable returns the content of one table of a download.
func ReadTable(t testing.TB, dir, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "mbdump", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// WriteTable replaces one table of a download.
func WriteTable(t testing.TB, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "mbdump", name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
