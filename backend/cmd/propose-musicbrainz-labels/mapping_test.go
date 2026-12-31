package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbdump"
)

const (
	idA = "90000000-0000-4000-8000-00000000000a"
	idB = "90000000-0000-4000-8000-00000000000b"
)

func label(id uint, name string) ourLabel {
	return ourLabel{OurLabel: albumlabels.OurLabel{LabelID: id, Name: name}}
}

func TestReadMapping(t *testing.T) {
	labels := []ourLabel{label(1, "Domino Recording Co."), label(2, "Warp")}
	read := func(content string) (mapping, error) {
		path := filepath.Join(t.TempDir(), "labels.json")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		return readMapping(path, labels)
	}
	got, err := read(fmt.Sprintf(`[{"label_id": 1, "name": "domino recording co.", "musicbrainz_label_ids": ["90000000-0000-4000-8000-00000000000A", %q]}, {"label_id": 2, "name": "Warp", "musicbrainz_label_ids": []}]`, idB))
	require.NoError(t, err)
	assert.Equal(t, mapping{1: {idA, idB}, 2: {}}, got)
	assert.Equal(t, []string{idA, idB}, got.ids())

	got, err = readMapping("", labels)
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
	m := mapping{1: {"old", idA}}
	require.NoError(t, m.toCurrent(map[string]string{"old": idB, idA: idA}))
	assert.Equal(t, mapping{1: {idB, idA}}, m)
	assert.ErrorContains(t, mapping{1: {"gone"}}.toCurrent(nil), "has no label gone, which the mapping gives to label 1")
	assert.ErrorContains(t, mapping{1: {"old"}, 2: {idB}}.toCurrent(map[string]string{"old": idB, idB: idB}), "to label 1 and to label 2")
}

func TestCandidatesOf(t *testing.T) {
	theirs := []mbdump.LabelDetail{{Label: mbdump.Label{MBID: "a", Name: "Warp"}}, {Label: mbdump.Label{MBID: "b", Name: "Warp Records", Type: "Holding"}},
		{Label: mbdump.Label{MBID: "c", Name: "Sun"}, Area: "Leeds", BeginYear: 1990}}
	got := candidatesOf([]ourLabel{label(1, "Warp Records"), label(2, "Moon")}, theirs, mapping{2: {"c"}})
	assert.Equal(t, map[uint][]*albumlabels.Candidate{
		1: {{MBID: "a", Name: "Warp", RecordLabel: true}, {MBID: "b", Name: "Warp Records", Type: "Holding", SameName: true}},
		2: {{MBID: "c", Name: "Sun", Area: "Leeds", BeginYear: 1990, RecordLabel: true}},
	}, got)
}

func TestChoose(t *testing.T) {
	c := func(id string, agree, roster int) *albumlabels.Candidate {
		return &albumlabels.Candidate{MBID: id, RecordLabel: true, AlbumsAgree: agree, Roster: roster}
	}
	other := &albumlabels.Candidate{MBID: "h", Roster: 40}
	for name, test := range map[string]struct {
		candidates []*albumlabels.Candidate
		roster     int
		decision   albumlabels.Decision
		ids        []string
	}{
		"none":                                {nil, 9, albumlabels.NoCandidate, []string{}},
		"one with evidence":                   {[]*albumlabels.Candidate{c("a", 0, 1)}, 50, albumlabels.OnlyCandidate, []string{"a"}},
		"one, and a roster too small to tell": {[]*albumlabels.Candidate{c("a", 0, 0)}, 2, albumlabels.OnlyCandidate, []string{"a"}},
		"one that nobody of the roster is on": {[]*albumlabels.Candidate{c("a", 0, 0)}, 3, albumlabels.Undecided, []string{}},
		"a company beside one":                {[]*albumlabels.Candidate{c("a", 1, 1), other}, 50, albumlabels.OnlyCandidate, []string{"a"}},
		"only a company":                      {[]*albumlabels.Candidate{other}, 50, albumlabels.Undecided, []string{}},
		"several and a clear winner":          {[]*albumlabels.Candidate{c("b", 1, 1), c("a", 5, 5)}, 50, albumlabels.ByEvidence, []string{"a"}},
		"several and no clear winner":         {[]*albumlabels.Candidate{c("b", 1, 1), c("a", 5, 4)}, 50, albumlabels.Undecided, []string{}},
		"several and little evidence":         {[]*albumlabels.Candidate{c("b", 0, 0), c("a", 2, 0)}, 50, albumlabels.Undecided, []string{}},
	} {
		decision, ids := choose(label(1, "Sun"), test.candidates, test.roster, mapping{2: {"z"}})
		assert.Equal(t, test.decision, decision, name)
		assert.Equal(t, test.ids, ids, name)
	}
	decision, ids := choose(label(1, "Sun"), []*albumlabels.Candidate{c("a", 5, 5)}, 50, mapping{1: {}})
	assert.Equal(t, albumlabels.FromFile, decision, "the file decides, also that there is none")
	assert.Empty(t, ids)
}

func TestUndecideShared(t *testing.T) {
	labels := []albumlabels.Label{{Decision: albumlabels.OnlyCandidate, Theirs: []string{"a"}}, {Decision: albumlabels.OnlyCandidate, Theirs: []string{"a"}},
		{Decision: albumlabels.FromFile, Theirs: []string{"b"}}, {Decision: albumlabels.ByEvidence, Theirs: []string{"b"}}, {Decision: albumlabels.ByEvidence, Theirs: []string{"c"}}}
	undecideShared(labels)
	assert.Equal(t, []albumlabels.Label{{Decision: albumlabels.Undecided, Theirs: []string{}}, {Decision: albumlabels.Undecided, Theirs: []string{}},
		{Decision: albumlabels.FromFile, Theirs: []string{"b"}}, {Decision: albumlabels.Undecided, Theirs: []string{}}, {Decision: albumlabels.ByEvidence, Theirs: []string{"c"}}}, labels)
}
