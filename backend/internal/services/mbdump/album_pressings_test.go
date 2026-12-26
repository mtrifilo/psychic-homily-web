package mbdump

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
)

const (
	albumID    = "20000000-0000-4000-8000-000000000001"
	albumOldID = "20000000-0000-4000-8000-0000000000a1"
	emptyID    = "20000000-0000-4000-8000-000000000002"
	otherAlbum = "20000000-0000-4000-8000-000000000003"
	firstID    = "30000000-0000-4000-8000-000000000001"
	secondID   = "30000000-0000-4000-8000-000000000002"
	otherID    = "30000000-0000-4000-8000-000000000003"
	labelAID   = "40000000-0000-4000-8000-000000000001"
	labelBID   = "40000000-0000-4000-8000-000000000002"
)

func albumDump() mbdumptest.Dump {
	d := smallDump()
	d.Names = map[int]string{1: "Person", 2: `Back\\slash \\t\tTab`}
	d.Albums = map[int]string{11: albumID, 12: emptyID, 13: otherAlbum}
	d.MergedAlbums = map[string]int{albumOldID: 11}
	d.Labels = []mbdumptest.Label{
		{ID: 21, MBID: labelAID, Name: `Tab\tand \\t`, Type: mbdumptest.OriginalProduction, Comment: "the US one"},
		{ID: 22, MBID: labelBID, Name: "[no label]"},
	}
	d.Releases = []mbdumptest.Release{
		{ID: 31, MBID: firstID, Title: "First", Album: 11, Status: mbdumptest.Official, Credits: []int{2, 1},
			Labels: []mbdumptest.ReleaseLabel{{Label: 21, CatalogNumber: "CAT 1"}, {CatalogNumber: "CAT 2"}}},
		{ID: 32, MBID: secondID, Title: "Second", Album: 11, Credits: []int{1}, Labels: []mbdumptest.ReleaseLabel{{Label: 22}}},
		{ID: 33, MBID: otherID, Title: "Other", Album: 13, Status: mbdumptest.Bootleg, Credits: []int{1}, Labels: []mbdumptest.ReleaseLabel{{Label: 21}}},
	}
	return d
}

func loadAlbums(t *testing.T, dir string, groups, artists []string) (*AlbumPressings, error) {
	t.Helper()
	dump, err := Open(dir)
	require.NoError(t, err)
	return dump.LoadAlbumPressings(context.Background(), groups, artists)
}

func pressingIDs(ps []*Pressing) []string {
	ids := []string{}
	for _, p := range ps {
		ids = append(ids, p.MBID)
	}
	return ids
}

func TestLoadAlbumPressings(t *testing.T) {
	got, err := loadAlbums(t, mbdumptest.Write(t, albumDump()), []string{albumID, emptyID, nobodyID}, []string{personID, bandID, strangerID, nobodyID})
	require.NoError(t, err)

	album, err := got.OfReleaseGroup(albumID)
	require.NoError(t, err)
	assert.Equal(t, []*Pressing{
		{MBID: firstID, ReleaseGroups: []string{albumID}, Title: "First", Status: "Official",
			Labels: []PressingLabel{
				{MBID: labelAID, Name: "Tab\tand \\t", Type: "Original Production", Disambiguation: "the US one", CatalogNumber: "CAT 1"},
				{CatalogNumber: "CAT 2"},
			},
			Credits: []CreditedArtist{
				{MBID: bandID, CreditedAs: "credited 2", Name: "Back\\slash \\t\tTab"},
				{MBID: personID, CreditedAs: "credited 1", Name: "Person"},
			}},
		{MBID: secondID, ReleaseGroups: []string{albumID}, Title: "Second",
			Labels:  []PressingLabel{{MBID: labelBID, Name: "[no label]"}},
			Credits: []CreditedArtist{{MBID: personID, CreditedAs: "credited 1", Name: "Person"}}},
	}, album)

	none, err := got.OfReleaseGroup(emptyID)
	require.NoError(t, err, "a release group without a pressing is found")
	assert.Empty(t, none)
	_, err = got.OfReleaseGroup(nobodyID)
	assert.ErrorIs(t, err, ErrReleaseGroupNotFound)
	_, err = got.OfReleaseGroup(otherAlbum)
	assert.ErrorIs(t, err, ErrNotLoaded)

	for artist, want := range map[string][]string{personID: {firstID, secondID}, bandID: {firstID}, strangerID: {}} {
		ps, err := got.OfArtist(artist)
		require.NoError(t, err)
		assert.Equal(t, want, pressingIDs(ps), "only pressings of the release groups asked for")
	}
	_, err = got.OfArtist(nobodyID)
	assert.ErrorIs(t, err, ErrArtistNotFound)
	_, err = got.OfArtist(aliasID)
	assert.ErrorIs(t, err, ErrNotLoaded)
	assert.Zero(t, got.MergedArtists())
	assert.Zero(t, got.MergedReleaseGroups())
}

func TestLoadAlbumPressings_MergedIDs(t *testing.T) {
	dir := mbdumptest.Write(t, albumDump())
	got, err := loadAlbums(t, dir, []string{albumOldID, strings.ToUpper(albumID)}, []string{bandOldID})
	require.NoError(t, err)
	for _, id := range []string{albumOldID, albumID} {
		ps, err := got.OfReleaseGroup(id)
		require.NoError(t, err)
		require.Equal(t, []string{firstID, secondID}, pressingIDs(ps))
		assert.Equal(t, []string{albumID, albumOldID}, ps[0].ReleaseGroups)
	}
	ps, err := got.OfArtist(bandOldID)
	require.NoError(t, err)
	require.Equal(t, []string{firstID}, pressingIDs(ps))
	assert.Equal(t, bandID, ps[0].Credits[0].MBID, "a credit names the current artist")
	assert.Equal(t, 1, got.MergedArtists())
	assert.Equal(t, 1, got.MergedReleaseGroups())
}

func TestLoadAlbumPressings_RefusesBrokenTables(t *testing.T) {
	dropRow := func(table, prefix string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			rows := strings.SplitAfter(mbdumptest.ReadTable(t, dir, table), "\n")
			kept := []string{}
			for _, r := range rows {
				if !strings.HasPrefix(r, prefix) {
					kept = append(kept, r)
				}
			}
			require.Less(t, len(kept), len(rows))
			mbdumptest.WriteTable(t, dir, table, strings.Join(kept, ""))
		}
	}
	cases := []struct {
		name    string
		do      func(*testing.T, string)
		wantErr string
	}{
		{"release group", dropRow("release_group", "13\t"), "names row 13 of table release_group,"},
		{"release group of a merged id", dropRow("release_group", "900001\t"), "table release_group_gid_redirect, row 1: it names row 900001"},
		{"release", dropRow("release", "33\t"), "names row 33 of table release,"},
		{"status", dropRow("release_status", "3\t"), "names row 3 of table release_status"},
		{"credit", dropRow("artist_credit_name", "33\t"), "table release: it names row 33 of table artist_credit_name"},
		{"one artist of a joint credit", dropRow("artist_credit_name", "31\t1\t"), "table artist_credit_name has 1 artists of credit 31, and table artist_credit says 2"},
		{"credit's own row", dropRow("artist_credit", "31\t"), "table artist_credit says 0"},
		{"artist", dropRow("artist", "2\t"), "table artist_credit_name: it names row 2 of table artist"},
		{"artist of a merged id", dropRow("artist", "900001\t"), "names row 900001 of table artist"},
		{"label", dropRow("label", "22\t"), "table release_label: it names row 22 of table label"},
		{"label type", dropRow("label_type", "4\t"), "names row 4 of table label_type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := mbdumptest.Write(t, albumDump())
			tc.do(t, dir)
			_, err := loadAlbums(t, dir, []string{albumID}, []string{personID})
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
	for _, table := range []string{"release_group", "release_group_gid_redirect", "release", "release_status", "release_label", "label", "label_type", "artist_credit", "artist_credit_name", "artist", "artist_gid_redirect"} {
		t.Run(table+" missing", func(t *testing.T) {
			dir := mbdumptest.Write(t, albumDump())
			require.NoError(t, os.Remove(filepath.Join(dir, "mbdump", table)))
			_, err := loadAlbums(t, dir, []string{albumID}, []string{personID})
			require.ErrorContains(t, err, "lacks tables this needs: "+table+"; unpack")
		})
	}
}
