package mbtool

import (
	"os"
	"path/filepath"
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
