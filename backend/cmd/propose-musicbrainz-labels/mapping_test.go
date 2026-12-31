package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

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
		"several and a clear winner":          {[]*albumlabels.Candidate{c("a", 5, 5), c("b", 1, 1)}, 50, albumlabels.ByEvidence, []string{"a"}},
		"several and no clear winner":         {[]*albumlabels.Candidate{c("a", 5, 4), c("b", 1, 1)}, 50, albumlabels.Undecided, []string{}},
		"several and little evidence":         {[]*albumlabels.Candidate{c("a", 2, 0), c("b", 0, 0)}, 50, albumlabels.Undecided, []string{}},
	} {
		decision, ids := choose(label(1, "Sun"), test.candidates, test.roster, albumlabels.Confirmed{2: {"z"}})
		assert.Equal(t, test.decision, decision, name)
		assert.Equal(t, test.ids, ids, name)
	}
	decision, ids := choose(label(1, "Sun"), []*albumlabels.Candidate{c("a", 5, 5)}, 50, albumlabels.Confirmed{1: {}})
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
