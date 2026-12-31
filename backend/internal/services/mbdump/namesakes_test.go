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
	lunaID      = "50000000-0000-4000-8000-000000000001"
	otherLunaID = "50000000-0000-4000-8000-000000000002"
	moonID      = "50000000-0000-4000-8000-000000000003"
	drummerID   = "50000000-0000-4000-8000-000000000004"
	splitID     = "50000000-0000-4000-8000-000000000005"
	splitOldID  = "50000000-0000-4000-8000-0000000000a5"
	lunaOldID   = "50000000-0000-4000-8000-0000000000a1"
)

func namesakeDump() mbdumptest.Dump {
	return mbdumptest.Dump{
		Artists: map[int]string{1: lunaID, 2: otherLunaID, 3: moonID, 4: drummerID, 5: splitID},
		Names:   map[int]string{1: "Luna", 2: "LUNA", 3: "Moon", 4: "Drummer", 5: "Split Partner"},
		Merged:  map[string]int{splitOldID: 5, lunaOldID: 1},
		Details: map[int]mbdumptest.Detail{
			1: {Comment: "a \\\\ band", Area: 13, BeginArea: 14},
			2: {Ended: true, EndYear: 1978, Area: 13, BeginArea: 13},
		},
		OtherNames: map[int][]string{1: {"luna"}, 3: {"Luna", "luna"}, 4: {"Nobody asked"}},
		Areas: []mbdumptest.Area{
			{ID: 11, Name: "United States", Type: mbdumptest.Country},
			{ID: 12, Name: "New York", Type: mbdumptest.Subdivision, Within: 11},
			{ID: 13, Name: "New York", Type: mbdumptest.City, Within: 12},
			{ID: 14, Name: "Brooklyn", Type: mbdumptest.District, Within: 13},
			{ID: 15, Name: "Red Hook", Type: mbdumptest.District, Within: 14},
			// The city lies in the district too, so the areas circle.
			{ID: 13, Name: "New York", Type: mbdumptest.City, Within: 14},
		},
		URLs: []mbdumptest.URL{
			{Artist: 1, URL: "https://luna.example/"},
			{Artist: 1, URL: "https://old.example/", Ended: true},
			{Artist: 4, URL: "https://drummer.example/"},
		},
		Links: []mbdumptest.Link{
			{Kind: mbdumptest.MemberOfBand, A: 4, B: 1},
			{Kind: mbdumptest.MemberOfBand, A: 4, B: 1, Ended: true},
			{Kind: mbdumptest.MemberOfBand, A: 3, B: 2},
		},
		Labels: []mbdumptest.Label{{ID: 21, MBID: labelAID, Name: "First Label"}, {ID: 22, MBID: labelBID, Name: "FIRST label"}},
		Releases: []mbdumptest.Release{
			{ID: 31, MBID: firstID, Title: "Split", Album: 900001, Credits: []int{1, 5}, Labels: []mbdumptest.ReleaseLabel{{Label: 21}, {CatalogNumber: "X 1"}}},
			{ID: 32, MBID: secondID, Title: "Again", Album: 900001, Credits: []int{1, 5}, Labels: []mbdumptest.ReleaseLabel{{Label: 21}}},
			{ID: 33, MBID: otherID, Title: "Theirs", Album: 900001, Credits: []int{4}, Labels: []mbdumptest.ReleaseLabel{{Label: 22}}},
		},
	}
}

func loadNamesakes(t *testing.T, dir string, names ...string) (*Namesakes, error) {
	t.Helper()
	dump, err := Open(dir)
	require.NoError(t, err)
	q := NamesakeQuery{Key: strings.ToLower, Names: map[string]bool{}, Peers: []string{strings.ToUpper(drummerID), splitOldID}}
	for _, name := range names {
		q.Names[name] = true
	}
	return dump.LoadNamesakes(context.Background(), q)
}

func TestLoadNamesakes(t *testing.T) {
	found, err := loadNamesakes(t, mbdumptest.Write(t, namesakeDump()), "luna", "nobody", "")
	require.NoError(t, err)

	byID := map[string]*Namesake{}
	for _, n := range found.ByName["luna"] {
		byID[n.MBID] = n
	}
	require.Len(t, byID, 2)
	assert.Len(t, found.ByName, 1, "an empty key and an unknown name match nothing")

	luna := byID[lunaID]
	assert.Equal(t, "Luna", luna.Name)
	assert.Equal(t, `a \ band`, luna.Disambiguation)
	assert.Equal(t, []string{lunaOldID}, luna.MergedIDs)
	assert.False(t, luna.Ended)
	district, city := Area{Name: "Brooklyn", Type: "District"}, Area{Name: "New York", Type: "City", Districts: []string{"Brooklyn", "Red Hook"}}
	state, country := Area{Name: "New York", Type: "Subdivision"}, Area{Name: "United States", Type: "Country"}
	assert.Equal(t, [][]Area{{district, city, state, country}, {city, state, district, country}}, luna.Places,
		"where it began, then its area, each with what contains it, and a circle ends")
	assert.ElementsMatch(t, []ArtistURL{{URL: "https://luna.example/", Relation: "official homepage"}, {URL: "https://old.example/", Relation: "official homepage", Ended: true}}, luna.URLs)
	assert.Equal(t, []NamesakePeer{{drummerID, "member of band"}, {splitOldID, CreditedTogether}}, luna.Peers,
		"each relation once, and a merged peer by the id asked for")
	assert.Equal(t, []NamesakeLabel{{Name: "First Label", SameName: 2}}, luna.Labels)

	other := byID[otherLunaID]
	assert.True(t, other.Ended)
	assert.Equal(t, 1978, other.EndYear)
	assert.Len(t, other.Places, 1, "one area for both is listed once")
	assert.Empty(t, other.Peers, "a link to an artist that is no peer is left out")

	require.Len(t, found.ByOtherName["luna"], 1, "an artist found by its own name is not listed again")
	assert.Equal(t, moonID, found.ByOtherName["luna"][0].MBID)
}

func TestLoadNamesakes_RefusesBrokenTables(t *testing.T) {
	dropRow := func(table, prefix string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			content := mbdumptest.ReadTable(t, dir, table)
			kept, dropped := "", 0
			for _, r := range strings.SplitAfter(content, "\n") {
				if strings.HasPrefix(r, prefix) {
					dropped++
					continue
				}
				kept += r
			}
			require.NotZero(t, dropped)
			mbdumptest.WriteTable(t, dir, table, kept)
		}
	}
	type breakage struct {
		name    string
		do      func(*testing.T, string)
		wantErr string
	}
	cases := []breakage{
		{"an artist with another name is gone", dropRow("artist", "3\t"), "table artist_alias: it names row 3 of table artist"},
		{"the link between areas is gone", dropRow("link_type", "356\t"), "lacks the link from an area to one inside it"},
		{"a link type is gone", dropRow("link_type", "183\t"), "names row 183 of table link_type"},
		{"a link is gone", dropRow("link", "800002\t"), "names row 800002 of table link"},
		{"a web address is gone", dropRow("url", "2\t"), "table l_artist_url: it names row 2 of table url"},
		{"an area type is gone", dropRow("area_type", "5\t"), "names row 5 of table area_type"},
		{"an area is gone", dropRow("area", "14\t"), "names row 14 of table area"},
		{"a credit is gone", dropRow("artist_credit_name", "31\t"), "names row 31 of table artist_credit_name"},
		{"a release is gone", dropRow("release", "31\t"), "names row 31 of table release"},
		{"a label is gone", dropRow("label", "21\t"), "table release_label: it names row 21 of table label"},
	}
	for _, table := range []string{"artist_alias", "artist", "artist_gid_redirect", "link_type", "link", "l_artist_artist", "l_artist_url", "url",
		"area_type", "area", "l_area_area", "artist_credit_name", "release", "release_label", "label"} {
		cases = append(cases,
			breakage{table + " is missing", func(t *testing.T, dir string) {
				require.NoError(t, os.Remove(filepath.Join(dir, "mbdump", table)))
			}, "lacks tables this needs: " + table},
			breakage{table + " is empty", func(t *testing.T, dir string) {
				mbdumptest.WriteTable(t, dir, table, "")
			}, "table " + table + " is empty"},
			breakage{table + " is cut inside its last row", func(t *testing.T, dir string) {
				content := mbdumptest.ReadTable(t, dir, table)
				mbdumptest.WriteTable(t, dir, table, content[:len(content)-1])
			}, "cut off"},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := mbdumptest.Write(t, namesakeDump())
			tc.do(t, dir)
			_, err := loadNamesakes(t, dir, "luna")
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}
