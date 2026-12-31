package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbtool"
)

func TestParseOptions(t *testing.T) {
	list := []string{"--list", "l.json"}
	for name, tc := range map[string]struct {
		args []string
		ok   bool
	}{
		"a dry run of a removal": {list, true},
		"a dry run of an undo":   {[]string{"--undo", "r.jsonl"}, true},
		"a removal":              {append(list[:2:2], "--confirm", "--expect-plan", "x", "--record", "new.jsonl"), true},
		"neither":                {nil, false},
		"both":                   {append(list[:2:2], "--undo", "r.jsonl"), false},
		"no digest":              {append(list[:2:2], "--confirm", "--record", "new.jsonl"), false},
		"no record":              {append(list[:2:2], "--confirm", "--expect-plan", "x"), false},
		"a stray word":           {append(list[:2:2], "confirm"), false},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseOptions(append([]string{"--env", "some.env"}, tc.args...))
			assert.Equal(t, tc.ok, err == nil, err)
		})
	}
}

func TestOpenListRefusesAnUnclearList(t *testing.T) {
	const good = `{"release_id":1,"slug":"split","title":"Split","label_id":2,"label":"Warp"}`
	open := func(doc string) (source, error) {
		path := filepath.Join(t.TempDir(), "list.json")
		require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
		return openList(path)
	}
	from, err := open("[" + good + "]")
	require.NoError(t, err)
	assert.Equal(t, []albumLabel{{ReleaseID: 1, Slug: "split", Title: "Split", LabelID: 2, Label: "Warp"}}, from.named)
	for name, doc := range map[string]string{
		"nothing":          `[]`,
		"twice":            "[" + good + "," + good + "]",
		"an unknown field": `[{"release_id":1,"slug":"split","title":"Split","label_id":2,"label":"Warp","group":"keep"}]`,
		"no album":         `[{"slug":"split","title":"Split","label_id":2,"label":"Warp"}]`,
		"no slug":          `[{"release_id":1,"title":"Split","label_id":2,"label":"Warp"}]`,
		"no title":         `[{"release_id":1,"slug":"split","label_id":2,"label":"Warp"}]`,
		"no label":         `[{"release_id":1,"slug":"split","title":"Split","label_id":2}]`,
		"no label id":      `[{"release_id":1,"slug":"split","title":"Split","label":"Warp"}]`,
	} {
		_, err := open(doc)
		assert.Error(t, err, name)
	}
}

func TestCheckSaved(t *testing.T) {
	const unknown = `{"release_id":1,"label_id":2,"source":"unknown","asserted_by_user_id":null,"created_at":null}`
	source := func(from, to string) func(*change) {
		return func(c *change) { c.Sources[0] = json.RawMessage(strings.Replace(unknown, from, to, 1)) }
	}
	good := func() change {
		return change{albumLabel: albumLabel{ReleaseID: 1, Slug: "split", Title: "Split", LabelID: 2, Label: "Warp"},
			Row: json.RawMessage(`{"release_id":1,"label_id":2,"catalog_number":null}`), Sources: []json.RawMessage{json.RawMessage(unknown)}}
	}
	with := func(edit func(*change)) []change {
		c := good()
		edit(&c)
		return []change{c}
	}
	assert.NoError(t, checkSaved(mbtool.Record[change]{Kind: mbtool.KindRemoval, Changes: []change{good()}}))
	for name, r := range map[string]mbtool.Record[change]{
		"a save":                       {Kind: mbtool.KindSave, Changes: []change{good()}},
		"twice":                        {Kind: mbtool.KindRemoval, Changes: []change{good(), good()}},
		"no copy":                      {Kind: mbtool.KindRemoval, Changes: with(func(c *change) { c.Row = nil })},
		"no source":                    {Kind: mbtool.KindRemoval, Changes: with(func(c *change) { c.Sources = nil })},
		"a copy of another album":      {Kind: mbtool.KindRemoval, Changes: with(func(c *change) { c.ReleaseID = 9 })},
		"a source of another label":    {Kind: mbtool.KindRemoval, Changes: with(source(`"label_id":2`, `"label_id":9`))},
		"a source of an editor":        {Kind: mbtool.KindRemoval, Changes: with(source("unknown", "editor"))},
		"a source with a person":       {Kind: mbtool.KindRemoval, Changes: with(source(`_user_id":null`, `_user_id":1`))},
		"a source with a time":         {Kind: mbtool.KindRemoval, Changes: with(source(`created_at":null`, `created_at":"2026-12-30T00:00:00Z"`))},
		"two sources":                  {Kind: mbtool.KindRemoval, Changes: with(func(c *change) { c.Sources = append(c.Sources, c.Sources[0]) })},
		"a number that is not text":    {Kind: mbtool.KindRemoval, Changes: with(func(c *change) { c.Row = json.RawMessage(`{"release_id":1,"label_id":2,"catalog_number":7}`) })},
		"a removal of another command": {Kind: mbtool.KindRemoval, Changes: []change{{}}},
	} {
		assert.Error(t, checkSaved(r), name)
	}
}

// A record that was written once stays readable. Do not change this record to make
// the test pass.
func TestReadsAnOldRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(`{"kind":"removal","target":"a database","plan":"x","changes":[{"release_id":1,"slug":"split","title":"Split","label_id":2,"label":"Warp",`+
		`"release_labels":{"label_id":2,"release_id":1,"catalog_number":"W1"},"release_label_assertions":[{"source":"unknown","label_id":2,"created_at":null,"release_id":1,"asserted_by_user_id":null}]}]}
{"applied":true}
`), 0o600))
	r, applied, err := mbtool.ReadSaved(path, checkSaved)
	require.NoError(t, err)
	assert.True(t, applied)
	require.Len(t, r.Changes, 1)
	assert.Equal(t, albumLabel{ReleaseID: 1, Slug: "split", Title: "Split", LabelID: 2, Label: "Warp"}, r.Changes[0].albumLabel)
	assert.Equal(t, `, catalog number "W1"`, r.Changes[0].catalogNumber())
}

// Plans of the same size differ by what is in them, and by the database.
func TestDigestCoversThePlan(t *testing.T) {
	plans := func() plan {
		return plan{Kind: mbtool.KindRemoval, Changes: []change{{albumLabel: albumLabel{ReleaseID: 1, LabelID: 2}, Row: json.RawMessage(`{}`), Sources: []json.RawMessage{json.RawMessage(`{}`)}}},
			Skips: []skip{{albumLabel{ReleaseID: 3, LabelID: 2}, "gone"}}}
	}
	digest := func(p plan, target string) string {
		d, err := p.Digest(target)
		require.NoError(t, err)
		assert.Contains(t, d, "removal1-skip1-")
		return d
	}
	want := digest(plans(), "a database")
	assert.Equal(t, want, digest(plans(), "a database"))
	assert.NotEqual(t, want, digest(plans(), "another"))
	for name, edit := range map[string]func(*plan){
		"album":         func(p *plan) { p.Changes[0].ReleaseID = 9 },
		"label":         func(p *plan) { p.Changes[0].LabelID = 9 },
		"copied row":    func(p *plan) { p.Changes[0].Row = json.RawMessage(`{"catalog_number":"W1"}`) },
		"copied source": func(p *plan) { p.Changes[0].Sources[0] = json.RawMessage(`{"source":"unknown"}`) },
		"skipped album": func(p *plan) { p.Skips[0].ReleaseID = 9 },
		"reason":        func(p *plan) { p.Skips[0].Reason = "renamed" },
	} {
		p := plans()
		edit(&p)
		assert.NotEqual(t, want, digest(p, "a database"), name)
	}
}
