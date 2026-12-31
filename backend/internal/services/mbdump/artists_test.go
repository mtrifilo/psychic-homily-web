package mbdump

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
)

const unknownID = "50000000-0000-4000-8000-0000000000ff"

func loadArtists(t *testing.T, dir string, ids ...string) (*Artists, error) {
	t.Helper()
	dump, err := Open(dir)
	require.NoError(t, err)
	return dump.LoadArtists(context.Background(), ids)
}

// artistsDump is namesakeDump with Luna as a person.
func artistsDump() mbdumptest.Dump {
	d := namesakeDump()
	luna := d.Details[1]
	luna.Type = mbdumptest.Person
	d.Details[1] = luna
	return d
}

func TestLoadArtists(t *testing.T) {
	d := artistsDump()
	d.URLs = append(d.URLs, mbdumptest.URL{Artist: 1, URL: "https://www.instagram.com/luna/", Relation: "social network"},
		mbdumptest.URL{Artist: 1, URL: "https://alabel.example/", Relation: "social network"},
		mbdumptest.URL{Artist: 1, URL: "https://alabel.example/", Relation: "official homepage"},
		mbdumptest.URL{Artist: 2, URL: "https://alabel.example/", Relation: "official homepage"},
		mbdumptest.URL{Artist: 1, URL: "https://was.example/", Relation: "social network"},
		mbdumptest.URL{Artist: 2, URL: "https://was.example/", Relation: "social network", Ended: true})
	found, err := loadArtists(t, mbdumptest.Write(t, d), " "+strings.ToUpper(lunaID), moonID, splitOldID, unknownID)
	require.NoError(t, err)

	require.Len(t, found.ByID, 2, "neither the merged artist, nor one that is unknown or was not asked for")
	assert.Equal(t, map[string]string{splitOldID: splitID}, found.MergedInto)

	luna := found.ByID[lunaID]
	require.NotNil(t, luna)
	assert.Equal(t, "Luna", luna.Name)
	assert.Equal(t, `a \ band`, luna.Disambiguation)
	assert.ElementsMatch(t, []ArtistURL{
		{URL: "https://luna.example/", Relation: "official homepage"},
		{URL: "https://old.example/", Relation: "official homepage", Ended: true},
		{URL: "https://www.instagram.com/luna/", Relation: "social network"},
		{URL: "https://alabel.example/", Relation: "social network", Shared: true},
		{URL: "https://alabel.example/", Relation: "official homepage", Shared: true},
		{URL: "https://was.example/", Relation: "social network"},
	}, luna.URLs, "shared only with an artist that has the link now, asked for or not")
	assert.Equal(t, "Person", luna.Type)
	assert.True(t, luna.BeganApart)
	require.Len(t, luna.Places, 2)
	assert.Equal(t, "Brooklyn", luna.Places[0][0].Name, "where it began comes first")
	assert.Equal(t, "New York", luna.Places[1][0].Name)
	assert.Equal(t, Area{Name: "United States", Type: "Country"}, luna.Places[1][len(luna.Places[1])-1])

	moon := found.ByID[moonID]
	require.NotNil(t, moon)
	assert.Empty(t, moon.URLs)
	assert.Empty(t, moon.Places)
	assert.Empty(t, moon.Type)
	assert.False(t, moon.BeganApart)
	assert.NotEmpty(t, found.Rows)
}

func TestLoadArtists_OneAreaForBothIsNotApart(t *testing.T) {
	d := artistsDump()
	luna := d.Details[1]
	luna.BeginArea = luna.Area
	d.Details[1] = luna
	found, err := loadArtists(t, mbdumptest.Write(t, d), lunaID)
	require.NoError(t, err)
	assert.False(t, found.ByID[lunaID].BeganApart)
	assert.Len(t, found.ByID[lunaID].Places, 1, "the area is given once")
}

func TestLoadArtists_RefusesBrokenTables(t *testing.T) {
	for _, tc := range []struct{ table, prefix, wantErr string }{
		{"artist_type", "1\t", "names row 1 of table artist_type"},
		{"artist", "5\t", "table artist_gid_redirect: it names row 5 of table artist"},
		{"link", "800002\t", "names row 800002 of table link"},
		{"url", "2\t", "table l_artist_url: it names row 2 of table url"},
		{"area", "14\t", "names row 14 of table area"},
	} {
		t.Run(tc.table, func(t *testing.T) {
			dir := mbdumptest.Write(t, artistsDump())
			kept := ""
			for _, r := range strings.SplitAfter(mbdumptest.ReadTable(t, dir, tc.table), "\n") {
				if !strings.HasPrefix(r, tc.prefix) {
					kept += r
				}
			}
			mbdumptest.WriteTable(t, dir, tc.table, kept)
			_, err := loadArtists(t, dir, lunaID)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}
