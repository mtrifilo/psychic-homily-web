package albumlabels

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	idA = "90000000-0000-4000-8000-00000000000a"
	idB = "90000000-0000-4000-8000-00000000000b"
)

func TestReadMapping(t *testing.T) {
	labels := []OurLabel{{LabelID: 1, Name: "Domino Recording Co."}, {LabelID: 2, Name: "Warp"}}
	read := func(content string) (Confirmed, error) {
		path := filepath.Join(t.TempDir(), "labels.json")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		return ReadMapping(path, labels)
	}
	got, err := read(fmt.Sprintf(`[{"label_id": 1, "name": "domino recording co.", "musicbrainz_label_ids": ["90000000-0000-4000-8000-00000000000A", %q]}, {"label_id": 2, "name": "Warp", "musicbrainz_label_ids": []}]`, idB))
	require.NoError(t, err)
	assert.Equal(t, Confirmed{1: {idA, idB}, 2: {}}, got)
	assert.Equal(t, []string{idA, idB}, got.IDs())

	got, err = ReadMapping("", labels)
	require.NoError(t, err)
	assert.Empty(t, got)

	for content, want := range map[string]string{
		`[]`: "maps nothing",
		`[{"label_id": 9, "name": "Warp", "musicbrainz_label_ids": []}]`:                                                               "we have no label 9",
		`[{"label_id": 2, "name": "4AD", "musicbrainz_label_ids": []}]`:                                                                `label 2 is "Warp" here`,
		`[{"label_id": 2, "musicbrainz_label_ids": []}]`:                                                                               `label 2 is "Warp" here`,
		`[{"label_id": 2, "name": "Warp"}]`:                                                                                            "musicbrainz_label_ids is missing",
		`[{"label_id": 2, "name": "Warp", "musicbrainz_label_ids": ["46"]}]`:                                                           "no MusicBrainz id",
		`[{"label_id": 2, "name": "Warp", "musicbrainz_label_ids": []}, {"label_id": 2, "name": "Warp", "musicbrainz_label_ids": []}]`: "label 2 is there twice",
		`[{"label_id": 2, "name": "Warp", "musicbrainz_label_ids": ["` + idA + `"]}, {"label_id": 1, "name": "Domino Recording Co.", "musicbrainz_label_ids": ["` + idA + `"]}]`: "already, for label 2",
		`[{"label_id": 2, "name": "Warp", "ids": []}]`: "unknown field",
	} {
		_, err := read(content)
		assert.ErrorContains(t, err, want, content)
	}
}

func TestMappingToCurrent(t *testing.T) {
	m := Confirmed{1: {"old", idA}}
	require.NoError(t, m.ToCurrent(map[string]string{"old": idB, idA: idA}))
	assert.Equal(t, Confirmed{1: {idB, idA}}, m)
	assert.ErrorContains(t, Confirmed{1: {"gone"}}.ToCurrent(nil), "has no label gone, which the mapping gives to label 1")
	assert.ErrorContains(t, Confirmed{1: {"old"}, 2: {idB}}.ToCurrent(map[string]string{"old": idB, idB: idB}), "to label 1 and to label 2")
}
