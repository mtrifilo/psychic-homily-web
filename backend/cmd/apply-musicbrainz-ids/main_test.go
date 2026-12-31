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
	save := []string{"--env", "e", "--proposals", "p", "--dump", "d"}
	reviewed := []string{"--env", "e", "--reviewed", "l", "--dump", "d"}
	undo := []string{"--env", "e", "--undo", "r"}
	confirm := []string{"--confirm", "--expect-plan", "x", "--record", "n"}
	with := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }

	for _, args := range [][]string{save, reviewed, undo, with(save, confirm...), with(reviewed, confirm...), with(undo, confirm...)} {
		_, err := parseOptions(args)
		require.NoError(t, err, args)
	}
	for name, args := range map[string][]string{
		"no env":                {"--undo", "r"},
		"no source":             {"--env", "e"},
		"a report and a record": with(save, "--undo", "r"),
		"a report and a list":   with(save, "--reviewed", "l"),
		"a list and a record":   with(reviewed, "--undo", "r"),
		"all sources":           with(save, "--reviewed", "l", "--undo", "r"),
		"proposals, no dump":    {"--env", "e", "--proposals", "p"},
		"a list, no dump":       {"--env", "e", "--reviewed", "l"},
		"undo with a dump":      with(undo, "--dump", "d"),
		"confirm alone":         with(save, "--confirm"),
		"confirm, no record":    with(save, "--confirm", "--expect-plan", "x"),
		"confirm, no plan":      with(undo, "--confirm", "--record", "n"),
		"dry run with a plan":   with(save, "--expect-plan", "x"),
		"dry run with a record": with(save, "--record", "n"),
		"a stray argument":      with(save, "yes", "--confirm"),
	} {
		_, err := parseOptions(args)
		require.Error(t, err, name)
	}
}

// A digest from an earlier dry run of a report has to stay good.
func TestDigestOfAPlanWithoutReviews(t *testing.T) {
	p := plan{Kind: mbtool.KindSave, Changes: []change{{ArtistID: 1, Name: "Sun", After: ptr(mbid(1))}},
		Skips: []skip{{ArtistID: 2, Name: "Moon", MBID: mbid(2), Reason: "the artist no longer exists"}}}
	digest, err := p.Digest("a database")
	require.NoError(t, err)
	assert.Equal(t, "save1-skip1-24a8b23c3ad446ad", digest)
}

type record = mbtool.Record[change]

func TestReadSaved_RefusesWhatThisCommandDidNotSave(t *testing.T) {
	id := mbid(1)
	good := func() record {
		return record{Kind: mbtool.KindSave, Target: "a database", Plan: "x", Changes: []change{{ArtistID: 1, Name: "Sun", After: &id}}}
	}
	write := func(content string) string {
		path := filepath.Join(t.TempDir(), "record.jsonl")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		return path
	}
	encode := func(r record) string {
		raw, err := json.Marshal(r)
		require.NoError(t, err)
		return string(raw) + "\n"
	}

	_, applied, err := mbtool.ReadSaved(write(encode(good())+`{"applied":true}`+"\n"), checkSaved)
	require.NoError(t, err)
	assert.True(t, applied)
	for _, last := range []string{"", `{"appl`} {
		_, applied, err = mbtool.ReadSaved(write(encode(good())+last), checkSaved)
		require.NoError(t, err, "a last line that is missing or cut short")
		assert.False(t, applied)
	}

	for name, change := range map[string]func(*record){
		"an undo":                func(r *record) { r.Kind = mbtool.KindUndo },
		"no database":            func(r *record) { r.Target = "" },
		"no changes":             func(r *record) { r.Changes = nil },
		"no artist":              func(r *record) { r.Changes[0].ArtistID = 0 },
		"no saved id":            func(r *record) { r.Changes[0].After = nil },
		"a malformed saved id":   func(r *record) { r.Changes[0].After = ptr("x") },
		"a saved id in capitals": func(r *record) { r.Changes[0].After = ptr(strings.ToUpper(id)) },
		"an id before the save":  func(r *record) { r.Changes[0].Before = ptr(mbid(2)) },
		"an artist twice": func(r *record) {
			r.Changes = append(r.Changes, r.Changes[0])
			r.Changes[1].After = ptr(mbid(2))
		},
		"an id twice": func(r *record) {
			r.Changes = append(r.Changes, r.Changes[0])
			r.Changes[1].ArtistID = 2
		},
	} {
		r := good()
		change(&r)
		_, _, err := mbtool.ReadSaved(write(encode(r)), checkSaved)
		require.ErrorContains(t, err, "cannot be undone", name)
	}
	for name, content := range map[string]string{
		"empty":              "",
		"another record":     `{"plan": "x", "removed_artist_labels": []}`,
		"another last line":  encode(good()) + `{"done":true}` + "\n",
		"more than one line": encode(good()) + `{"applied":true}` + "\n" + encode(good()),
	} {
		_, _, err := mbtool.ReadSaved(write(content), checkSaved)
		require.ErrorContains(t, err, "is not a record of this command", name)
	}
}
