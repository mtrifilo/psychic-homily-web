package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/testutil"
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

func TestEveryGroupHasAUsage(t *testing.T) {
	for _, g := range albumlabels.Groups {
		assert.NotEmpty(t, usageOf[g], g)
	}
}

func TestChosenRefusesWhatNoFileNamed(t *testing.T) {
	missing := albumlabels.Missing{Label: albumlabels.OurLabel{LabelID: 1, Name: "Warp"}, Decision: albumlabels.FromFile}
	r := &albumlabels.Report{Proposed: []albumlabels.Missing{missing}}
	groups := []albumlabels.Group{albumlabels.EarliestPressing}
	got, err := chosen(r, groups)
	require.NoError(t, err)
	assert.Len(t, got, 1)

	_, err = chosen(r, []albumlabels.Group{albumlabels.LaterPressingSameYear})
	assert.ErrorContains(t, err, "nothing in the groups to save")
	r.Proposed[0].Decision = albumlabels.ByEvidence
	_, err = chosen(r, groups)
	assert.ErrorContains(t, err, `label 1, "Warp", was not confirmed: it is "by_evidence"`)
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
		"a repair": {Kind: mbtool.KindRepair, Changes: []change{good}},
		"no album": {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.ReleaseID = 0 })},
		"no label": {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.LabelID = 0 })},
		"twice":    {Kind: mbtool.KindSave, Changes: []change{good, good}},
	} {
		assert.Error(t, checkSaved(r), name)
	}
}

// A record that was written once stays readable, also when the report has other
// groups by then. Do not change this record to make the test pass.
func TestReadsAnOldRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(`{"kind":"save","target":"a database","changes":[{"release_id":1,"title":"Split","release_group_id":"fedcba00-0000-4000-8000-000000000001","year":2001,`+
		`"artists":[{"artist_id":7,"musicbrainz_artist_id":""}],"artist_names":["Sun"],"label_id":2,"label":"Warp","musicbrainz_label_ids":["abcdef00-0000-4000-8000-000000000002"],"group":"a group of then"}]}
{"applied":true}
`), 0o600))
	r, applied, err := mbtool.ReadSaved(path, checkSaved)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, []change{{ReleaseID: 1, Title: "Split", ReleaseGroupID: "fedcba00-0000-4000-8000-000000000001", Year: testutil.Ptr(2001), Artists: []albumlabels.CreditedArtist{{ArtistID: 7}}, ArtistNames: []string{"Sun"},
		LabelID: 2, Name: "Warp", Theirs: []string{"abcdef00-0000-4000-8000-000000000002"}, Group: "a group of then"}}, r.Changes)
}

// Plans of the same size differ by what is in them, and by the database.
func TestDigestCoversThePlan(t *testing.T) {
	plans := func() plan {
		return plan{Kind: mbtool.KindSave, Changes: []change{{ReleaseID: 1, Title: "Split", LabelID: 2}}, Skips: []skip{{change{ReleaseID: 3, LabelID: 2}, "gone"}}}
	}
	digest := func(p plan, target string) string {
		d, err := p.Digest(target)
		require.NoError(t, err)
		assert.Contains(t, d, "save1-skip1-")
		return d
	}
	want := digest(plans(), "a database")
	assert.Equal(t, want, digest(plans(), "a database"))
	assert.NotEqual(t, want, digest(plans(), "another"))
	for name, edit := range map[string]func(*plan){
		"album":         func(p *plan) { p.Changes[0].ReleaseID = 9 },
		"title":         func(p *plan) { p.Changes[0].Title = "Other" },
		"label":         func(p *plan) { p.Changes[0].LabelID = 9 },
		"skipped album": func(p *plan) { p.Skips[0].ReleaseID = 9 },
		"reason":        func(p *plan) { p.Skips[0].Reason = "renamed" },
	} {
		p := plans()
		edit(&p)
		assert.NotEqual(t, want, digest(p, "a database"), name)
	}
}
