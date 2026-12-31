package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbdump"
)

func label(id uint, name string) ourLabel {
	return ourLabel{OurLabel: albumlabels.OurLabel{LabelID: id, Name: name}}
}

func TestCandidatesOf(t *testing.T) {
	theirs := []mbdump.LabelDetail{{Label: mbdump.Label{MBID: "a", Name: "Warp"}}, {Label: mbdump.Label{MBID: "b", Name: "Warp Records", Type: "Holding"}},
		{Label: mbdump.Label{MBID: "c", Name: "Sun"}, Area: "Leeds", BeginYear: 1990}}
	got := candidatesOf([]ourLabel{label(1, "Warp Records"), label(2, "Moon")}, theirs, albumlabels.Confirmed{2: {"c"}})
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
		comparable int
		decision   albumlabels.Decision
		ids        []string
	}{
		"none":                           {nil, 9, albumlabels.NoCandidate, []string{}},
		"one with evidence":              {[]*albumlabels.Candidate{c("a", 0, 5)}, 50, albumlabels.OnlyCandidate, []string{"a"}},
		"one with less than its share":   {[]*albumlabels.Candidate{c("a", 0, 4)}, 50, albumlabels.Undecided, []string{}},
		"one, with both of two":          {[]*albumlabels.Candidate{c("a", 1, 1)}, 2, albumlabels.OnlyCandidate, []string{"a"}},
		"one, with one of two":           {[]*albumlabels.Candidate{c("a", 0, 1)}, 2, albumlabels.NameAlone, []string{}},
		"one, with the only one":         {[]*albumlabels.Candidate{c("a", 0, 1)}, 1, albumlabels.NameAlone, []string{}},
		"one, with two of ten":           {[]*albumlabels.Candidate{c("a", 0, 2)}, 10, albumlabels.Undecided, []string{}},
		"one, and nothing but the name":  {[]*albumlabels.Candidate{c("a", 0, 0)}, 2, albumlabels.NameAlone, []string{}},
		"one that nothing of ours is on": {[]*albumlabels.Candidate{c("a", 0, 0)}, 3, albumlabels.Undecided, []string{}},
		"a company with less":            {[]*albumlabels.Candidate{c("a", 30, 10), other}, 50, albumlabels.OnlyCandidate, []string{"a"}},
		"a company with more":            {[]*albumlabels.Candidate{other, c("a", 30, 9)}, 50, albumlabels.Undecided, []string{}},
		"a company with more, several":   {[]*albumlabels.Candidate{other, c("a", 30, 9), c("b", 0, 0)}, 50, albumlabels.Undecided, []string{}},
		"only a company":                 {[]*albumlabels.Candidate{other}, 50, albumlabels.Undecided, []string{}},
		"several and a clear winner":     {[]*albumlabels.Candidate{c("a", 5, 5), c("b", 1, 1)}, 50, albumlabels.ByEvidence, []string{"a"}},
		"several and no clear winner":    {[]*albumlabels.Candidate{c("a", 5, 4), c("b", 1, 1)}, 50, albumlabels.Undecided, []string{}},
		"several and less than a share":  {[]*albumlabels.Candidate{c("a", 5, 5), c("b", 0, 0)}, 101, albumlabels.Undecided, []string{}},
		"several and little evidence":    {[]*albumlabels.Candidate{c("a", 2, 0), c("b", 0, 0)}, 2, albumlabels.Undecided, []string{}},
	} {
		decision, ids := choose(label(1, "Sun"), test.candidates, test.comparable, albumlabels.Confirmed{2: {"z"}})
		assert.Equal(t, test.decision, decision, name)
		assert.Equal(t, test.ids, ids, name)
	}
	decision, ids := choose(label(1, "Sun"), []*albumlabels.Candidate{c("a", 5, 5)}, 50, albumlabels.Confirmed{1: {}})
	assert.Equal(t, albumlabels.FromFile, decision, "the file decides, also that there is none")
	assert.Empty(t, ids)
}

func TestHasIndependently(t *testing.T) {
	r := ourRelease{stored: map[uint][]string{1: {"musicbrainz"}, 2: {"musicbrainz", "unknown"}, 3: {"editor"}}}
	assert.Equal(t, []bool{false, true, true, false}, []bool{r.hasIndependently(1), r.hasIndependently(2), r.hasIndependently(3), r.hasIndependently(4)})
}

func TestParseOptions(t *testing.T) {
	opts, err := parseOptions([]string{"--env", "e", "--dump", "d", "--out", "o", "--labels", "l", "--exclude", "a", "--exclude", "b", "--exclude-releases", "c", "--exclude-albums", "f", "--new-from-year", "2027"})
	require.NoError(t, err)
	assert.Equal(t, options{envFile: "e", dumpDir: "d", outPath: "o", mappingPath: "l", newFromYear: 2027, excludePaths: []string{"a", "b"}, excludeReleasePaths: []string{"c"}, excludeAlbumPaths: []string{"f"}}, opts)
	required := []string{"--env", "e", "--dump", "d", "--out", "o"}
	for _, args := range [][]string{required[2:], required[:4], append(required[:2:2], required[4:]...),
		append(required[:6:6], "stray", "--labels", "l"), append(required[:6:6], "--new-from-year", "26")} {
		_, err := parseOptions(args)
		assert.Error(t, err, args)
	}
}

func TestUndecideShared(t *testing.T) {
	labels := []albumlabels.Label{{Decision: albumlabels.OnlyCandidate, Theirs: []string{"a"}}, {Decision: albumlabels.OnlyCandidate, Theirs: []string{"a"}},
		{Decision: albumlabels.FromFile, Theirs: []string{"b"}}, {Decision: albumlabels.ByEvidence, Theirs: []string{"b"}}, {Decision: albumlabels.ByEvidence, Theirs: []string{"c"}}}
	undecideShared(labels)
	assert.Equal(t, []albumlabels.Label{{Decision: albumlabels.Shared, Theirs: []string{}}, {Decision: albumlabels.Shared, Theirs: []string{}},
		{Decision: albumlabels.FromFile, Theirs: []string{"b"}}, {Decision: albumlabels.Shared, Theirs: []string{}}, {Decision: albumlabels.ByEvidence, Theirs: []string{"c"}}}, labels)
}
