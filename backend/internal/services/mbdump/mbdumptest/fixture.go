// Package mbdumptest writes small MusicBrainz downloads for tests.
package mbdumptest

import (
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
		row("artist", 19, map[int]string{0: strconv.Itoa(id), 1: gid, 2: `A\tname\nwith \\ in it`})
	}
	// A merge into an artist no fixture asks for, so the table is never empty.
	row("artist", 19, map[int]string{0: "900001", 1: "99999999-0000-4000-8000-000000000001"})
	row("artist_gid_redirect", 3, map[int]string{0: "99999999-0000-4000-8000-000000000002", 1: "900001"})
	for gid, id := range d.Merged {
		row("artist_gid_redirect", 3, map[int]string{0: gid, 1: strconv.Itoa(id)})
	}
	for id, gid := range map[int]string{
		MemberOfBand: "5be4c609-9afa-4ea0-910b-12ffb71e3821",
		Married:      "b2bf7a5d-2da6-4742-baf4-e38d8a7ad029",
		IsPerson:     "dd9886f2-1dfe-4270-97db-283f6839a666",
	} {
		row("link_type", 16, map[int]string{0: strconv.Itoa(id), 3: gid})
	}
	links := append([]Link{{Kind: Married, A: 900001, B: 900001}}, d.Links...)
	for i, l := range links {
		id := strconv.Itoa(i + 1)
		ended := "f"
		if l.Ended {
			ended = "t"
		}
		row("link", 11, map[int]string{0: id, 1: strconv.Itoa(l.Kind), 10: ended})
		row("l_artist_artist", 9, map[int]string{0: id, 1: id, 2: strconv.Itoa(l.A), 3: strconv.Itoa(l.B)})
	}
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
