package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbtool"
)

func TestParseOptions(t *testing.T) {
	save := []string{"--env", "e", "--albums", "a", "--era", "new", "--exclude", "x"}
	undo := []string{"--env", "e", "--undo", "r"}
	confirm := []string{"--confirm", "--expect-plan", "x", "--record", "n"}
	with := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }

	for _, args := range [][]string{save, undo, with(save, "--limit", "25"), with(save, "--exclude", "y"), with(save, "--earlier", "r", "--earlier", "s"), with(save, confirm...), with(undo, confirm...)} {
		_, err := parseOptions(args)
		require.NoError(t, err, args)
	}
	for name, args := range map[string][]string{
		"no env":               {"--undo", "r"},
		"no source":            {"--env", "e"},
		"both sources":         with(save, "--undo", "r"),
		"no era":               {"--env", "e", "--albums", "a", "--exclude", "x"},
		"an unknown era":       with(save, "--era", "2026"),
		"no exclusions":        {"--env", "e", "--albums", "a", "--era", "new"},
		"a limit of nothing":   with(save, "--limit", "0"),
		"a negative limit":     with(save, "--limit", "-1"),
		"an undo with an era":  with(undo, "--era", "new"),
		"an undo with a limit": with(undo, "--limit", "3"),
		"an undo with a list":  with(undo, "--exclude", "x"),
		"an undo of a second":  with(undo, "--earlier", "x"),
		"confirm alone":        with(save, "--confirm"),
		"a stray argument":     with(save, "yes", "--confirm"),
	} {
		_, err := parseOptions(args)
		require.Error(t, err, name)
	}
}

func TestCheckRecord(t *testing.T) {
	good := func() change {
		return change{ReleaseID: 5, ReleaseGroupID: groupID(1), Title: "Kite", Type: "lp", Artists: []credit{{ArtistID: 1, Name: "Sun", Role: "main"}}}
	}
	record := func(changes ...change) mbtool.Record[change] {
		return mbtool.Record[change]{Kind: mbtool.KindSave, Target: "a database", Changes: changes}
	}
	require.NoError(t, checkRecord(record(good())))
	other := good()
	other.ReleaseGroupID = groupID(2)
	assert.ErrorContains(t, checkRecord(record(good(), other)), "there twice")
	other = good()
	other.ReleaseID = 6
	assert.ErrorContains(t, checkRecord(record(good(), other)), "there twice")
	undo := record(good())
	undo.Kind = mbtool.KindUndo
	require.NoError(t, checkRecord(undo))
	undo.Kind = mbtool.KindCorrect
	assert.ErrorContains(t, checkRecord(undo), "neither a save nor an undo")
	for name, spoil := range map[string]func(*change){
		"no release id": func(c *change) { c.ReleaseID = 0 },
		"no group id":   func(c *change) { c.ReleaseGroupID = "x" },
		"no title":      func(c *change) { c.Title = "" },
		"no artist":     func(c *change) { c.Artists = nil },
	} {
		c := good()
		spoil(&c)
		assert.Error(t, checkRecord(record(c)), name)
	}
}
