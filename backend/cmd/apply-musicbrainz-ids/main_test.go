package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseOptions(t *testing.T) {
	save := []string{"--env", "e", "--proposals", "p", "--dump", "d"}
	undo := []string{"--env", "e", "--undo", "r"}
	confirm := []string{"--confirm", "--expect-plan", "x", "--record", "n"}
	with := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }

	for _, args := range [][]string{save, undo, with(save, confirm...), with(undo, confirm...)} {
		_, err := parseOptions(args)
		require.NoError(t, err, args)
	}
	for name, args := range map[string][]string{
		"no env":                {"--undo", "r"},
		"no source":             {"--env", "e"},
		"both sources":          with(save, "--undo", "r"),
		"proposals, no dump":    {"--env", "e", "--proposals", "p"},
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

func TestReadSaved_RefusesWhatThisCommandDidNotSave(t *testing.T) {
	id := mbid(1)
	good := func() record {
		return record{Kind: kindSave, Target: "a database", Plan: "x", Changes: []change{{ArtistID: 1, Name: "Sun", After: &id}}}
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

	_, applied, err := readSaved(write(encode(good()) + `{"applied":true}` + "\n"))
	require.NoError(t, err)
	assert.True(t, applied)
	for _, last := range []string{"", `{"appl`} {
		_, applied, err = readSaved(write(encode(good()) + last))
		require.NoError(t, err, "a last line that is missing or cut short")
		assert.False(t, applied)
	}

	for name, change := range map[string]func(*record){
		"an undo":                func(r *record) { r.Kind = kindUndo },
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
		_, _, err := readSaved(write(encode(r)))
		require.ErrorContains(t, err, "cannot be undone", name)
	}
	for name, content := range map[string]string{
		"empty":              "",
		"another record":     `{"plan": "x", "removed_artist_labels": []}`,
		"another last line":  encode(good()) + `{"done":true}` + "\n",
		"more than one line": encode(good()) + `{"applied":true}` + "\n" + encode(good()),
	} {
		_, _, err := readSaved(write(content))
		require.ErrorContains(t, err, "is not a record of this command", name)
	}
}

func TestLoadNamedEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://shell/db")
	t.Setenv("ENVIRONMENT", "development")
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	require.Error(t, loadNamedEnv(filepath.Join(dir, "none")))
	require.ErrorContains(t, loadNamedEnv(write("no-url", "ENVIRONMENT=test\n")), "sets no DATABASE_URL")
	require.ErrorContains(t, loadNamedEnv(write("no-env", "DATABASE_URL=postgres://file/db\n")), "sets no ENVIRONMENT")
	assert.NotContains(t, loadNamedEnv(write("bad", "s3cret value without equals\n")).Error(), "s3cret")
	require.NoError(t, loadNamedEnv(write("good", "DATABASE_URL=postgres://file/db\nENVIRONMENT=production\n")))
	assert.Equal(t, "postgres://file/db", os.Getenv("DATABASE_URL"), "the named file wins")
	assert.Equal(t, "production", os.Getenv("ENVIRONMENT"))
}
