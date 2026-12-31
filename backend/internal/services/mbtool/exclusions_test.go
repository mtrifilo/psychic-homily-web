package mbtool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadReleaseExclusions(t *testing.T) {
	write := func(body string) string {
		path := filepath.Join(t.TempDir(), "releases")
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	first := write(`[{"release_id": 1, "reason": "wrong act"}, {"release_id": 2}]`)
	got, err := ReadReleaseExclusions([]string{first, write(`[{"release_id": 1, "reason": "wrong act"}, {"release_id": 1, "reason": "unclear"}]`)})
	require.NoError(t, err)
	assert.Equal(t, map[uint][]string{1: {"wrong act", "unclear"}, 2: {""}}, got)

	_, err = ReadReleaseExclusions([]string{first, write(`[{"artist_id": 1, "field": "*"}]`)})
	assert.ErrorContains(t, err, "entry 1: an exclusion needs a release_id")
	_, err = ReadExclusions([]string{first})
	assert.ErrorContains(t, err, "needs an artist_id", "a file given to the wrong flag is refused")
}

func TestReadExclusions(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	first := write("first", `[{"artist_id": 1, "field": "*", "reason": "wrong act", "name": "One"}, {"artist_id": 2, "field": "twitter", "reason": "dead"}, {"artist_id": 2, "field": "place"}, {"artist_id": 3, "field": "*"}]`)
	second := write("second", `[{"artist_id": 1, "field": "*", "reason": "unclear"}, {"artist_id": 1, "field": "*", "reason": "unclear"}]`)

	got, err := ReadExclusions([]string{first, second})
	require.NoError(t, err)
	assert.Equal(t, Exclusions{Artists: map[uint][]string{1: {"wrong act", "unclear"}, 3: {""}}, Names: map[uint][]string{1: {"One"}}, FieldEntries: 2}, got)
	assert.NoError(t, got.CheckNames(map[uint]string{1: "ONE", 2: "Two"}))
	assert.NoError(t, got.CheckNames(nil), "an artist we do not have")
	assert.ErrorContains(t, got.CheckNames(map[uint]string{1: "Won"}), `artist 1 as "One", and we have it as "Won"`)

	none, err := ReadExclusions(nil)
	require.NoError(t, err)
	assert.Empty(t, none.Artists)

	for name, body := range map[string]string{
		"no field":      `[{"artist_id": 1, "match": {"verdict": "MATCH_WRONG"}}]`,
		"a wrong field": `[{"artist_id": 1, "field": "all"}]`,
		"a space more":  `[{"artist_id": 1, "field": "* "}]`,
		"no artist":     `[{"field": "*"}]`,
		"empty":         `[]`,
		"another kind":  `{"artist_id": 1, "field": "*"}`,
	} {
		_, err := ReadExclusions([]string{first, write(name, body)})
		assert.Error(t, err, name)
	}
	_, err = ReadExclusions([]string{filepath.Join(dir, "none")})
	assert.Error(t, err)
}

func TestReadAlbumExclusions(t *testing.T) {
	write := func(body string) string {
		path := filepath.Join(t.TempDir(), "albums")
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	const id = "1a1ad42d-7369-4371-99cf-a9bde5a4744e"
	first := write(`[{"artist_id": 1, "name": "One", "release_id": 5, "wrong_artist_mbid": "x", "release_group_mbid": "1A1AD42D-7369-4371-99CF-A9BDE5A4744E"}]`)
	got, err := ReadAlbumExclusions([]string{first, write(`[{"artist_id": 2, "release_group_mbid": "1a1ad42d7369437199cfa9bde5a4744e"}]`)})
	require.NoError(t, err)
	assert.Equal(t, AlbumExclusions{{ArtistID: 1, ReleaseGroupID: id, Name: "One"}, {ArtistID: 2, ReleaseGroupID: id}}, got)
	assert.NoError(t, got.CheckNames(map[uint]string{1: "ONE", 2: "Two"}))
	assert.ErrorContains(t, got.CheckNames(map[uint]string{1: "Won"}), `artist 1 as "One", and we have it as "Won"`)

	for name, body := range map[string]string{
		"no artist": `[{"release_group_mbid": "` + id + `"}]`, "no album": `[{"artist_id": 1}]`, "no id": `[{"artist_id": 1, "release_group_mbid": "1a1ad42d"}]`,
		"a list of artists": `[{"artist_id": 1, "field": "*"}]`, "a list of releases": `[{"release_id": 1, "reason": "wrong"}]`, "nothing": `[]`,
	} {
		_, err := ReadAlbumExclusions([]string{first, write(body)})
		assert.Error(t, err, name)
	}
}

func TestForArtists_AGoneArtistCountsForThoseWithTheName(t *testing.T) {
	ours := []*OurArtist{{ArtistID: 1, Name: "MDC"}, {ArtistID: 2, Name: "Other"}, {ArtistID: 3, Name: "M D C"}}
	e := Exclusions{Artists: map[uint][]string{2: {"wrong"}, 8: {"unnamed"}, 9: {"suspect", "unclear"}, 3: {"own"}}, Names: map[uint][]string{9: {"M.D.C."}}}
	got, gone := e.ForArtists(ours)
	inherited := "artist 9, who had the name and is gone, is excluded: suspect; unclear"
	assert.Equal(t, map[uint][]string{1: {inherited}, 2: {"wrong"}, 3: {"own", inherited}, 8: {"unnamed"}, 9: {"suspect", "unclear"}}, got)
	want := []GoneArtist{{ArtistID: 8, Names: []string{}, AppliesTo: []uint{}}, {ArtistID: 9, Names: []string{"M.D.C."}, AppliesTo: []uint{1, 3}}}
	assert.Equal(t, want, gone)
	assert.Equal(t, []string{"own"}, e.Artists[3], "e stays as it was")

	albums := AlbumExclusions{{ArtistID: 9, ReleaseGroupID: "x", Name: "M.D.C."}, {ArtistID: 9, ReleaseGroupID: "y"}, {ArtistID: 2, ReleaseGroupID: "z"}}
	more, gone := albums.ForArtists(ours)
	assert.Equal(t, append(albums[:3:3], AlbumExclusion{ArtistID: 1, ReleaseGroupID: "x"}, AlbumExclusion{ArtistID: 3, ReleaseGroupID: "x"},
		AlbumExclusion{ArtistID: 1, ReleaseGroupID: "y"}, AlbumExclusion{ArtistID: 3, ReleaseGroupID: "y"}), more)
	assert.Equal(t, want[1:], gone)
}

func TestSayGone(t *testing.T) {
	var out strings.Builder
	SayGone(&out, "Excluded artists", []GoneArtist{{ArtistID: 7}, {ArtistID: 8, Names: []string{"Sun"}}, {ArtistID: 9, Names: []string{"Moon", "Luna"}, AppliesTo: []uint{2, 3}}})
	assert.Equal(t, `Excluded artists that this database does not have: 3
  artist 7: THE FILE GIVES NO NAME to look for, so the exclusion does nothing: add the name
  artist 8, Sun: NOBODY has the name, so the exclusion does nothing: look for the entry it was joined into
  artist 9, Moon or Luna: counts for ours with the name: [2 3]
`, out.String())
}
