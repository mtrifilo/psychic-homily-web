package mbdump

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
)

const (
	personID    = "10000000-0000-4000-8000-000000000001"
	bandID      = "10000000-0000-4000-8000-000000000002"
	bandOldID   = "10000000-0000-4000-8000-0000000000a2"
	aliasID     = "10000000-0000-4000-8000-000000000003"
	strangerID  = "10000000-0000-4000-8000-000000000004"
	nobodyID    = "10000000-0000-4000-8000-00000000dead"
	notAskedFor = "10000000-0000-4000-8000-00000000beef"
)

func smallDump() mbdumptest.Dump {
	return mbdumptest.Dump{
		Artists: map[int]string{1: personID, 2: bandID, 3: aliasID, 4: strangerID},
		Merged:  map[string]int{bandOldID: 2},
		Links: []mbdumptest.Link{
			{Kind: mbdumptest.MemberOfBand, A: 1, B: 2, Ended: true},
			{Kind: mbdumptest.IsPerson, A: 3, B: 1},
			{Kind: mbdumptest.Married, A: 1, B: 3},
			{Kind: mbdumptest.MemberOfBand, A: 4, B: 2},
		},
	}
}

func load(t *testing.T, dir string, ids ...string) (*ArtistLinks, error) {
	t.Helper()
	dump, err := Open(dir)
	require.NoError(t, err)
	return dump.LoadArtistLinks(context.Background(), ids)
}

func TestLoadArtistLinks_BothSidesOfBothKindsAmongTheIdsAskedFor(t *testing.T) {
	links, err := load(t, mbdumptest.Write(t, smallDump()), personID, bandID, aliasID)
	require.NoError(t, err)

	assert.Equal(t, []TableRows{
		{"artist", 5}, {"artist_gid_redirect", 2}, {"link_type", 3}, {"link", 5}, {"l_artist_artist", 5},
	}, links.Rows)

	got, err := links.Of(personID)
	require.NoError(t, err)
	assert.Equal(t, []ArtistLink{
		{Kind: MemberOfBand, PeerMBID: bandID, Ended: true},
		{Kind: IsPerson, PeerMBID: aliasID},
	}, got, "a marriage is not read")
	got, err = links.Of(bandID)
	require.NoError(t, err)
	assert.Equal(t, []ArtistLink{{Kind: MemberOfBand, PeerMBID: personID, Ended: true}}, got,
		"a member who was not asked for is left out")
}

func TestLoadArtistLinks_MergedIDs(t *testing.T) {
	dir := mbdumptest.Write(t, smallDump())

	links, err := load(t, dir, personID, bandOldID)
	require.NoError(t, err)
	got, err := links.Of(personID)
	require.NoError(t, err)
	assert.Equal(t, []ArtistLink{{Kind: MemberOfBand, PeerMBID: bandOldID, Ended: true}}, got,
		"the peer is named by the id that was asked for")
	got, err = links.Of(bandOldID)
	require.NoError(t, err)
	assert.Equal(t, []ArtistLink{{Kind: MemberOfBand, PeerMBID: personID, Ended: true}}, got)

	links, err = load(t, dir, personID, bandOldID, bandID)
	require.NoError(t, err)
	got, err = links.Of(personID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []ArtistLink{
		{Kind: MemberOfBand, PeerMBID: bandOldID, Ended: true},
		{Kind: MemberOfBand, PeerMBID: bandID, Ended: true},
	}, got, "both ids asked for name the band")
}

func TestLoadArtistLinks_UnknownAndUnloadedIDsDiffer(t *testing.T) {
	links, err := load(t, mbdumptest.Write(t, smallDump()), personID, nobodyID, "not a uuid", strings.ToUpper(aliasID)+" ")
	require.NoError(t, err)
	for _, id := range []string{nobodyID, "not a uuid"} {
		_, err = links.Of(id)
		assert.ErrorIs(t, err, ErrArtistNotFound, id)
	}
	_, err = links.Of(notAskedFor)
	assert.ErrorIs(t, err, ErrNotLoaded)
	assert.NotErrorIs(t, err, ErrArtistNotFound)

	got, err := links.Of(strings.ToUpper(aliasID) + " ")
	require.NoError(t, err, "case and outer spaces do not matter")
	assert.Equal(t, []ArtistLink{{Kind: IsPerson, PeerMBID: personID}}, got)
}

func TestLoadArtistLinks_RefusesBrokenTables(t *testing.T) {
	replace := func(table, old, new string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			content := mbdumptest.ReadTable(t, dir, table)
			require.Contains(t, content, old)
			mbdumptest.WriteTable(t, dir, table, strings.Replace(content, old, new, 1))
		}
	}
	dropRow := func(table, prefix string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			rows := strings.SplitAfter(mbdumptest.ReadTable(t, dir, table), "\n")
			kept := ""
			dropped := 0
			for _, r := range rows {
				if strings.HasPrefix(r, prefix) {
					dropped++
					continue
				}
				kept += r
			}
			require.Equal(t, 1, dropped)
			mbdumptest.WriteTable(t, dir, table, kept)
		}
	}
	type breakage struct {
		name    string
		do      func(*testing.T, string)
		wantErr string
	}
	cases := []breakage{
		{"a row with a column too few", replace("l_artist_artist", "\t\\N\n", "\n"), "table l_artist_artist, row 1: 8 columns, want 9"},
		{"a row with a column too many", replace("artist", "\n", "\tx\n"), "20 columns, want 19"},
		{"an id that is no number", replace("link", "1\t", "one\t"), "is not a row id"},
		{"an artist id that is no UUID", replace("artist", personID, "nope"), "is not a MusicBrainz id"},
		{"an ended flag that is no boolean", replace("link", "\tt\n", "\tyes\n"), "is not a boolean"},
		{"the member type is gone", dropRow("link_type", "103\t"), "1 of the 2 link types"},
		{"a link type row is gone", dropRow("link_type", "104\t"), "table link, row 1: it names row 104 of table link_type"},
		{"a link row is gone", dropRow("link", "2\t"), "names row 2 of table link"},
		{"an artist with a link is gone", dropRow("artist", "4\t"), "names row 4 of table artist"},
		{"the artist of a merged id is gone", dropRow("artist", "900001\t"), "table artist_gid_redirect, row 1: it names row 900001"},
		{"an artist pair is gone", dropRow("l_artist_artist", "5\t"), "table l_artist_artist lacks rows: 1 links"},
	}
	for _, table := range []string{"artist", "artist_gid_redirect", "l_artist_artist", "link", "link_type"} {
		cases = append(cases,
			breakage{table + " is missing", func(t *testing.T, dir string) {
				require.NoError(t, os.Remove(filepath.Join(dir, "mbdump", table)))
			}, "table " + table},
			breakage{table + " is empty", func(t *testing.T, dir string) {
				mbdumptest.WriteTable(t, dir, table, "")
			}, "table " + table + " is empty"},
			breakage{table + " lost only its last newline", func(t *testing.T, dir string) {
				mbdumptest.WriteTable(t, dir, table, strings.TrimSuffix(mbdumptest.ReadTable(t, dir, table), "\n"))
			}, "cut off"},
			breakage{table + " is cut inside its last row", func(t *testing.T, dir string) {
				content := mbdumptest.ReadTable(t, dir, table)
				mbdumptest.WriteTable(t, dir, table, content[:len(content)-6])
			}, "cut off"},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := mbdumptest.Write(t, smallDump())
			tc.do(t, dir)
			_, err := load(t, dir, personID, bandID)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

// A redirect table cut between two rows leaves no trace in the other tables.
// The ids it lost must then read as unknown, never as artists without links.
func TestLoadArtistLinks_LostMergedIDIsNotFound(t *testing.T) {
	dir := mbdumptest.Write(t, smallDump())
	rows := strings.SplitAfter(mbdumptest.ReadTable(t, dir, "artist_gid_redirect"), "\n")
	mbdumptest.WriteTable(t, dir, "artist_gid_redirect", rows[0])
	links, err := load(t, dir, personID, bandOldID)
	require.NoError(t, err)
	_, err = links.Of(bandOldID)
	assert.ErrorIs(t, err, ErrArtistNotFound)
}

func TestLoadArtistLinks_StopsWhenCancelled(t *testing.T) {
	dump, err := Open(mbdumptest.Write(t, smallDump()))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = dump.LoadArtistLinks(ctx, []string{personID})
	require.ErrorIs(t, err, context.Canceled)
}

func TestOpen_RefusesAnotherSchemaOrDirectory(t *testing.T) {
	dir := mbdumptest.Write(t, smallDump())
	dump, err := Open(dir)
	require.NoError(t, err)
	assert.True(t, dump.ExportedAt.Equal(time.Date(2026, 12, 16, 0, 28, 11, 465666000, time.UTC)), dump.ExportedAt)

	_, err = Open(filepath.Join(dir, "mbdump"))
	require.ErrorContains(t, err, "pass the directory that holds SCHEMA_SEQUENCE")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "SCHEMA_SEQUENCE"), []byte("32\n"), 0o644))
	_, err = Open(dir)
	require.ErrorContains(t, err, "schema 32")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "SCHEMA_SEQUENCE"), []byte("31"+strings.Repeat(" ", maxStampBytes)+"x"), 0o644))
	_, err = Open(dir)
	require.NoError(t, err, "nothing past the limit is read")

	// A stamp file that is really another file of this machine.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SCHEMA_SEQUENCE"), []byte("PASSWORD=hunter2"), 0o644))
	_, err = Open(dir)
	require.ErrorContains(t, err, "not a number")
	require.NotContains(t, err.Error(), "hunter2")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "SCHEMA_SEQUENCE"), []byte("31\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "TIMESTAMP"), []byte("PASSWORD=hunter2\n"), 0o644))
	_, err = Open(dir)
	require.ErrorContains(t, err, "TIMESTAMP")
	require.NotContains(t, err.Error(), "hunter2")
}
