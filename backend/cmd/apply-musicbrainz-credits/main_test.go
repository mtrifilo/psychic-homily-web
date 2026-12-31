package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/internal/services/mbtool"
)

func TestParseOptions(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		ok   bool
	}{
		"a dry run of a save":  {[]string{"--credits", "r.json"}, true},
		"a dry run of an undo": {[]string{"--undo", "r.jsonl"}, true},
		"a save":               {[]string{"--credits", "r.json", "--confirm", "--expect-plan", "x", "--record", "new.jsonl"}, true},
		"neither":              {nil, false},
		"both":                 {[]string{"--credits", "r.json", "--undo", "r.jsonl"}, false},
		"no digest":            {[]string{"--credits", "r.json", "--confirm", "--record", "new.jsonl"}, false},
		"no record":            {[]string{"--credits", "r.json", "--confirm", "--expect-plan", "x"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseOptions(append(tc.args, "--env", "some.env"))
			assert.Equal(t, tc.ok, err == nil, err)
		})
	}
}

func TestCheckSaved(t *testing.T) {
	good := change{ReleaseID: 1, ArtistID: 2, Role: mainRole, Position: 1, Before: []creditKey{{3, mainRole}}}
	with := func(edit func(*change)) []change {
		c := good
		edit(&c)
		return []change{c}
	}
	assert.NoError(t, checkSaved(mbtool.Record[change]{Kind: mbtool.KindSave, Changes: []change{good}}))
	for name, r := range map[string]mbtool.Record[change]{
		"an undo":         {Kind: mbtool.KindUndo, Changes: []change{good}},
		"no album":        {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.ReleaseID = 0 })},
		"no artist":       {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.ArtistID = 0 })},
		"the first place": {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.Position = 0 })},
		"none before":     {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.Before = nil })},
		"another role":    {Kind: mbtool.KindSave, Changes: with(func(c *change) { c.Role = "producer" })},
		"twice":           {Kind: mbtool.KindSave, Changes: []change{good, good}},
	} {
		assert.Error(t, checkSaved(r), name)
	}
}
