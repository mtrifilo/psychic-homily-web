package mbdump

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
)

func discographyDump() mbdumptest.Dump {
	d := albumDump()
	by := func(artist, kind int) mbdumptest.AlbumCredit {
		return mbdumptest.AlbumCredit{Title: "T", PrimaryType: kind, Names: []mbdumptest.CreditName{{Artist: artist, As: "x"}}}
	}
	d.AlbumCredits = map[int]mbdumptest.AlbumCredit{11: by(2, mbdumptest.Album), 12: by(1, mbdumptest.Single), 13: by(1, 0)}
	d.Releases[0].Dates = []string{"2026-03", "2026-03-14", "2025"}
	return d
}

func findAlbums(t *testing.T, dir string, artists []string, label string) (*FoundAlbums, error) {
	t.Helper()
	dump, err := Open(dir)
	require.NoError(t, err)
	return dump.FindAlbums(context.Background(), artists, func(name string) bool { return name == label })
}

func TestFindAlbums(t *testing.T) {
	dir := mbdumptest.Write(t, discographyDump())
	got, err := findAlbums(t, dir, []string{strings.ToUpper(bandOldID), nobodyID}, "Tab\tand \\t")
	require.NoError(t, err)
	assert.Equal(t, []FoundAlbum{
		{MBID: albumID, PrimaryType: "Album", ByArtist: true, ByLabel: true},
		{MBID: otherAlbum, ByLabel: true},
	}, got.Albums, "a merged artist counts as the one it was merged into")
	assert.Equal(t, []Label{{MBID: labelAID, Name: "Tab\tand \\t", Type: "Original Production", Disambiguation: "the US one"}}, got.Labels)

	got, err = findAlbums(t, dir, []string{personID}, "none")
	require.NoError(t, err)
	assert.Equal(t, []FoundAlbum{{MBID: emptyID, PrimaryType: "Single", ByArtist: true}, {MBID: otherAlbum, ByArtist: true}}, got.Albums)
	assert.Empty(t, got.Labels)
}

func TestFindAlbums_RefusesAMissingType(t *testing.T) {
	dir := mbdumptest.Write(t, discographyDump())
	mbdumptest.WriteTable(t, dir, "release_group_primary_type", "3\tEP\t\\N\t0\t\\N\tx\n")
	_, err := findAlbums(t, dir, []string{bandID}, "none")
	assert.ErrorContains(t, err, "table release_group_primary_type")
}

func TestLoadAlbumPressings_TakesTheEarliestDateOfAnyCountry(t *testing.T) {
	dir := mbdumptest.Write(t, discographyDump())
	got, err := loadAlbums(t, dir, []string{albumID}, nil)
	require.NoError(t, err)
	ps, err := got.OfReleaseGroup(albumID)
	require.NoError(t, err)
	assert.Equal(t, []string{"2025", ""}, []string{ps[0].Date.String(), ps[1].Date.String()})

	mbdumptest.WriteTable(t, dir, "release_country", "77\t1\t2026\t1\t1\n")
	_, err = loadAlbums(t, dir, []string{albumID}, nil)
	assert.ErrorContains(t, err, "names row 77 of table release,")
}
