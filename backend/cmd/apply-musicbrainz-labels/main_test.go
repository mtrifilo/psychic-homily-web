package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbtool"
)

func TestParseOptions(t *testing.T) {
	save := []string{"--report", "r.json", "--earliest-pressing"}
	for name, tc := range map[string]struct {
		args []string
		ok   bool
	}{
		"a dry run of a save":    {save, true},
		"a dry run of an undo":   {[]string{"--undo", "r.jsonl"}, true},
		"a save":                 {append(save[:3:3], "--confirm", "--expect-plan", "x", "--record", "new.jsonl"), true},
		"neither":                {nil, false},
		"both":                   {append(save[:3:3], "--undo", "r.jsonl"), false},
		"no group":               {save[:2], false},
		"an undo with a group":   {[]string{"--undo", "r.jsonl", "--earliest-pressing"}, false},
		"no digest":              {append(save[:3:3], "--confirm", "--record", "new.jsonl"), false},
		"no record":              {append(save[:3:3], "--confirm", "--expect-plan", "x"), false},
		"a group that is a word": {append(save[:3:3], "later-pressing-same-year"), false},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseOptions(append([]string{"--env", "some.env"}, tc.args...))
			assert.Equal(t, tc.ok, err == nil, err)
		})
	}
	o, err := parseOptions([]string{"--env", "e", "--report", "r", "--later-pressing-same-year", "--order-unclear-same-year"})
	require.NoError(t, err)
	assert.Equal(t, []albumlabels.Group{albumlabels.OrderUnclearSameYear, albumlabels.LaterPressingSameYear}, o.groups)
}

func TestGroupFlagsCoverEveryGroup(t *testing.T) {
	var groups []albumlabels.Group
	for _, g := range groupFlags {
		groups = append(groups, g.group)
	}
	assert.Equal(t, albumlabels.Groups, groups)
}

func TestChosenRefusesWhatNoFileNamed(t *testing.T) {
	missing := albumlabels.Missing{Label: albumlabels.OurLabel{LabelID: 1, Name: "Warp"}, Decision: albumlabels.FromFile}
	r := &albumlabels.Report{Mapping: []albumlabels.Mapping{{LabelID: 1, IDs: []string{"a"}}}, Proposed: []albumlabels.Missing{missing}}
	groups := []albumlabels.Group{albumlabels.EarliestPressing}
	got, err := chosen(r, groups)
	require.NoError(t, err)
	assert.Len(t, got, 1)

	_, err = chosen(r, []albumlabels.Group{albumlabels.LaterPressingSameYear})
	assert.ErrorContains(t, err, "nothing in the groups to save")
	r.Proposed[0].Decision = albumlabels.ByEvidence
	_, err = chosen(r, groups)
	assert.ErrorContains(t, err, `label 1, "Warp", was not confirmed: it is "by_evidence"`)
	r.Proposed[0].Decision, r.Mapping = albumlabels.FromFile, nil
	_, err = chosen(r, groups)
	assert.ErrorContains(t, err, "was not confirmed")
}

func TestCheckSaved(t *testing.T) {
	good := change{ReleaseID: 1, LabelID: 2, Group: albumlabels.EarliestPressing}
	with := func(edit func(*change)) []change {
		c := good
		edit(&c)
		return []change{c}
	}
	assert.NoError(t, checkSaved(mbtool.Record[change]{Kind: mbtool.KindSave, Changes: []change{good}}))
	for name, r := range map[string]mbtool.Record[change]{
		"a repair":      {Kind: mbtool.KindRepair, Changes: []change{good}},
		"no album":      {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.ReleaseID = 0 })},
		"no label":      {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.LabelID = 0 })},
		"another group": {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.Group = "later_pressing_only" })},
		"twice":         {Kind: mbtool.KindSave, Changes: []change{good, good}},
	} {
		assert.Error(t, checkSaved(r), name)
	}
}
