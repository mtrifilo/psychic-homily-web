package mbdump

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
)

func creditDump() mbdumptest.Dump {
	d := albumDump()
	d.Details = map[int]mbdumptest.Detail{2: {Comment: "Special Purpose Artist"}}
	d.AlbumCredits = map[int]mbdumptest.AlbumCredit{
		11: {Title: `Two\tsides`, Names: []mbdumptest.CreditName{{Artist: 2, As: "The Band", JoinPhrase: " & "}, {Artist: 1, As: "P.", JoinPhrase: " and friends"}},
			SecondaryTypes: []int{mbdumptest.Live, mbdumptest.Compilation}},
		12: {Title: "Alone", Names: []mbdumptest.CreditName{{Artist: 1, As: "Person"}}},
	}
	return d
}

func loadCredits(t *testing.T, dir string, groups, artists []string) (*AlbumCredits, error) {
	t.Helper()
	dump, err := Open(dir)
	require.NoError(t, err)
	return dump.LoadAlbumCredits(context.Background(), groups, artists)
}

func TestLoadAlbumCredits(t *testing.T) {
	got, err := loadCredits(t, mbdumptest.Write(t, creditDump()), []string{strings.ToUpper(albumOldID), albumID, emptyID, nobodyID}, []string{bandOldID, strings.ToUpper(personID), nobodyID})
	require.NoError(t, err)

	album := got.Albums[albumID]
	assert.Equal(t, &AlbumCredit{MBID: albumID, Title: "Two\tsides", SecondaryTypes: []string{"Compilation", "Live"}, Credits: []CreditedArtist{
		{MBID: bandID, CreditedAs: "The Band", Name: "Back\\slash \\t\tTab", Disambiguation: "Special Purpose Artist", JoinPhrase: " & "},
		{MBID: personID, CreditedAs: "P.", Name: "Person", JoinPhrase: " and friends"},
	}}, album)
	assert.Equal(t, "The Band & P. and friends", CreditText(album.Credits))
	assert.Same(t, album, got.Albums[albumOldID], "an old id gives the album it was merged into")
	assert.Len(t, got.Albums, 3, "an unknown id is left out")
	assert.Len(t, got.Albums[emptyID].Credits, 1)
	assert.Empty(t, got.Albums[emptyID].SecondaryTypes)
	assert.Equal(t, map[string]string{bandOldID: bandID, personID: personID}, got.Artists)

	onlyOld, err := loadCredits(t, mbdumptest.Write(t, creditDump()), []string{albumOldID}, nil)
	require.NoError(t, err)
	assert.Equal(t, albumID, onlyOld.Albums[albumOldID].MBID)
	assert.Len(t, onlyOld.Albums, 1)
}

func TestIsSpecialPurpose(t *testing.T) {
	for comment, want := range map[string]bool{"Special Purpose Artist": true, "special purpose artist - do not add releases": true, "NOT a Special Purpose Artist": false, "": false} {
		assert.Equal(t, want, CreditedArtist{MBID: personID, Disambiguation: comment}.IsSpecialPurpose(), comment)
	}
	assert.True(t, CreditedArtist{MBID: variousArtists, Disambiguation: "add compilations to this artist"}.IsSpecialPurpose())
}

func TestLoadAlbumCredits_RefusesBrokenTables(t *testing.T) {
	for name, tc := range map[string]struct{ table, prefix, wantErr string }{
		"credit":                     {"artist_credit_name", "700011\t", "table release_group: it names row 700011 of table artist_credit_name"},
		"one name of a credit":       {"artist_credit_name", "700011\t1\t", "table artist_credit_name has 1 artists of credit 700011, and table artist_credit says 2"},
		"artist":                     {"artist", "2\t", "table artist_credit_name: it names row 2 of table artist"},
		"release group of an old id": {"release_group", "900001\t", "names row 900001 of table release_group"},
		"secondary type":             {"release_group_secondary_type", "6\t", "names row 6 of table release_group_secondary_type"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := mbdumptest.Write(t, creditDump())
			var kept strings.Builder
			for _, row := range strings.SplitAfter(mbdumptest.ReadTable(t, dir, tc.table), "\n") {
				if !strings.HasPrefix(row, tc.prefix) {
					kept.WriteString(row)
				}
			}
			mbdumptest.WriteTable(t, dir, tc.table, kept.String())
			_, err := loadCredits(t, dir, []string{albumID}, []string{personID})
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}
