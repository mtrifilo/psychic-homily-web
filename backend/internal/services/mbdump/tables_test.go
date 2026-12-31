package mbdump_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
)

// A loader called here that starts to read another table fails until Tables has
// it. A new loader is to be called here too.
func TestTables_HoldsEveryTableTheLoadersRead(t *testing.T) {
	const artist, album = "11111111-0000-4000-8000-000000000001", "11111111-0000-4000-8000-000000000002"
	dump, err := mbdump.Open(mbdumptest.Write(t, mbdumptest.Dump{
		Artists:  map[int]string{1: artist},
		Albums:   map[int]string{1: album},
		Releases: []mbdumptest.Release{{ID: 1, MBID: "11111111-0000-4000-8000-000000000003", Album: 1, Credits: []int{1}}},
		Areas:    []mbdumptest.Area{{ID: 1, Name: "Somewhere"}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	links, err := dump.LoadArtistLinks(context.Background(), []string{artist})
	if err != nil {
		t.Fatal(err)
	}
	pressings, err := dump.LoadAlbumPressings(context.Background(), []string{album}, []string{artist})
	if err != nil {
		t.Fatal(err)
	}
	credits, err := dump.LoadAlbumCredits(context.Background(), []string{album}, []string{artist})
	if err != nil {
		t.Fatal(err)
	}
	found, err := dump.FindAlbums(context.Background(), []string{artist}, func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	labels, err := dump.FindLabels(context.Background(), func(string) bool { return true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	tables := mbdump.Tables()
	for _, read := range slices.Concat(links.Rows, pressings.Rows, credits.Rows, found.Rows, labels.Rows) {
		if !slices.Contains(tables, read.Table) {
			t.Errorf("a loader reads table %s, which Tables lacks", read.Table)
		}
	}
	slices.Sort(tables)
	if unique := slices.Compact(slices.Clone(tables)); len(unique) != len(tables) {
		t.Errorf("Tables names a table twice: %v", tables)
	}
}

// A new sum here means that every copy counts as out of date and about 8 GB are
// downloaded again. That is right for a table more, and wrong for a tidier order.
func TestTables_KeepsTheVersionOfTheCopies(t *testing.T) {
	const want = "40a165383b73292b"
	sum := sha256.Sum256([]byte(strings.Join(mbdump.Tables(), " ")))
	if got := hex.EncodeToString(sum[:8]); got != want {
		t.Errorf("the names or their order changed: %s, want %s", got, want)
	}
}

func TestCheckComplete(t *testing.T) {
	dir := mbdumptest.Write(t, mbdumptest.Dump{})
	for _, name := range mbdump.Tables() {
		if _, err := os.Stat(filepath.Join(dir, "mbdump", name)); err != nil {
			mbdumptest.WriteTable(t, dir, name, "1\n")
		}
	}
	dump, err := mbdump.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := dump.CheckComplete(); err != nil {
		t.Fatalf("a complete download: %v", err)
	}
	mbdumptest.WriteTable(t, dir, "url", "")
	if err := os.Rename(filepath.Join(dir, "mbdump", "area"), filepath.Join(dir, "area")); err != nil {
		t.Fatal(err)
	}
	if err := dump.CheckComplete(); err == nil || !strings.HasSuffix(err.Error(), ": area, url") {
		t.Fatalf("err = %v, want it to name area and url", err)
	}
}
