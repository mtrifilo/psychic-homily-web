package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/mbtool"
)

func writeJSON(t *testing.T, doc any) string {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "doc.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	return path
}

func proposed(field, value string) fills.Link {
	return fills.Link{Field: field, Status: fills.Proposed, Value: value, Found: []string{value}}
}

func entryOf(artist uint, name, mbid string, place fills.Place, links ...fills.Link) fills.Entry {
	if links == nil {
		links = []fills.Link{}
	}
	if place.Status == "" {
		place.Status = fills.Set
	}
	return fills.Entry{ArtistID: artist, Name: name, MusicBrainz: fills.MusicBrainz{ID: mbid, Name: name}, Links: links, Place: place,
		Contradictions: []fills.Contradiction{}, Agrees: []string{}, NotCompared: []string{}}
}

var chicago = fills.Place{Status: fills.Proposed, City: "Chicago", State: "IL", Country: "United States"}

func TestReadExclusions(t *testing.T) {
	r := &fills.Report{Artists: []fills.Entry{
		entryOf(1, "Sun", mbid(1), chicago, proposed("instagram", "https://instagram.com/sun"), fills.Link{Field: "twitter", Status: fills.None}),
		entryOf(2, "Moon", mbid(2), fills.Place{}),
	}, LeftOut: []fills.LeftOut{{ArtistID: 3, Name: "Star"}}}
	good := []exclusion{
		{ArtistID: 1, Name: "Sun", Field: "instagram", Reason: "wrong", Why: "another band", Proposal: []fills.Link{proposed("instagram", "https://instagram.com/sun")}},
		{ArtistID: 1, Name: "Sun", Field: "place", Reason: "wrong"},
		{ArtistID: 1, Name: "Sun", Field: "*", Reason: "two bands"},
	}
	list, err := readExclusions(writeJSON(t, good), r)
	require.NoError(t, err)
	assert.Equal(t, good, list.entries)
	// Nothing is proposed for these two, so there is nothing to mistype.
	_, err = readExclusions(writeJSON(t, []exclusion{{ArtistID: 2, Name: "Moon", Field: "*", Reason: "wrong"}, {ArtistID: 2, Name: "Moon", Field: "place", Reason: "wrong"},
		{ArtistID: 3, Name: "Star", Field: "*", Reason: "wrong"}}), r)
	require.NoError(t, err)
	list, err = readExclusions(writeJSON(t, []exclusion{}), r)
	require.NoError(t, err)
	assert.Empty(t, list.entries)

	for want, x := range map[string]exclusion{
		"the report has no such artist":      {ArtistID: 9, Name: "Sun", Field: "instagram", Reason: "wrong"},
		`the report has the artist as "Sun"`: {ArtistID: 1, Name: "Moon", Field: "instagram", Reason: "wrong"},
		"it gives no reason":                 {ArtistID: 1, Name: "Sun", Field: "instagram", Reason: " "},
		"no such field":                      {ArtistID: 1, Name: "Sun", Field: "Instagram", Reason: "wrong"},
		"the report proposes nothing there":  {ArtistID: 1, Name: "Sun", Field: "twitter", Reason: "wrong"},
		"which the report does not propose": {ArtistID: 1, Name: "Sun", Field: "instagram", Reason: "wrong",
			Proposal: []fills.Link{proposed("instagram", "https://instagram.com/oldsun")}},
	} {
		_, err := readExclusions(writeJSON(t, []exclusion{x}), r)
		assert.ErrorContains(t, err, want)
	}
	_, err = readExclusions(writeJSON(t, []exclusion{good[1], good[1]}), r)
	assert.ErrorContains(t, err, "it is there twice")
	_, err = readExclusions(writeJSON(t, nil), r)
	assert.ErrorContains(t, err, "holds no list")
	_, err = readExclusions(writeJSON(t, []map[string]any{{"artist": 1}}), r)
	assert.ErrorContains(t, err, "is not a list of exclusions")
}

func TestParseOptions(t *testing.T) {
	save := []string{"--env", "e", "--fills", "p", "--dump", "d", "--exclude", "x"}
	undo := []string{"--env", "e", "--undo", "r"}
	confirm := []string{"--confirm", "--expect-plan", "x", "--record", "n"}
	with := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }

	for _, args := range [][]string{save, undo, {"--env", "e", "--corrections", "c"}, with(save, confirm...), with(undo, confirm...), with(save, "--list")} {
		_, err := parseOptions(args)
		require.NoError(t, err, args)
	}
	for want, args := range map[string][]string{
		"--env is required":        {"--undo", "r"},
		"give one of --fills":      {"--env", "e"},
		"and --undo":               with(save, "--undo", "r"),
		"--corrections <list> and": with(save, "--corrections", "c"),
		"--dump <directory>":       {"--env", "e", "--fills", "p", "--exclude", "x"},
		"with [] to leave nothing": {"--env", "e", "--fills", "p", "--dump", "d"},
		"--exclude <list> goes":    with(undo, "--exclude", "x"),
		"--confirm needs":          with(save, "--confirm"),
		"go with --confirm":        with(save, "--record", "n"),
		"unexpected argument":      with(save, "yes", "--confirm"),
	} {
		_, err := parseOptions(args)
		require.ErrorContains(t, err, want)
	}
}

func TestCheckSaved_RefusesWhatThisCommandDidNotSave(t *testing.T) {
	link := func() change {
		return change{ArtistID: 1, Name: "Sun", Field: "instagram", Before: values{"instagram": nil}, After: values{"instagram": ptr("https://instagram.com/sun")}}
	}
	place := func() change {
		return change{ArtistID: 1, Name: "Sun", Field: "place", Before: values{"city": ptr(" "), "state": nil, "country": nil, "metro": ptr("16980")},
			After: values{"city": nil, "state": nil, "country": ptr("Canada"), "metro": nil}}
	}
	saved := func(kind string, changes ...change) error {
		return checkSaved(mbtool.Record[change]{Kind: kind, Changes: changes})
	}
	require.NoError(t, saved(mbtool.KindSave, link(), place()))
	replaced := link()
	replaced.Before = values{"instagram": ptr("https://instagram.com/moon")}
	require.NoError(t, saved(mbtool.KindCorrect, replaced, place()))
	require.ErrorContains(t, saved(mbtool.KindSave, replaced), "a save does not make such a change")
	require.Error(t, saved(mbtool.KindCorrect, change{ArtistID: 1, Field: "instagram", Before: link().After, After: link().After}), "no change")
	for name, changes := range map[string][]change{
		"no artist":              {{Field: "instagram", Before: link().Before, After: link().After}},
		"an unknown field":       {{ArtistID: 1, Field: "name", Before: values{"name": nil}, After: values{"name": ptr("x")}}},
		"another column":         {{ArtistID: 1, Field: "instagram", Before: values{"instagram": nil}, After: values{"name": ptr("x")}}},
		"a column too many":      {{ArtistID: 1, Field: "instagram", Before: values{"instagram": nil}, After: values{"instagram": ptr("x"), "name": nil}}},
		"no columns":             {{ArtistID: 1, Field: "instagram"}},
		"no saved value":         {{ArtistID: 1, Field: "instagram", Before: values{"instagram": nil}, After: values{"instagram": nil}}},
		"a value before it":      {{ArtistID: 1, Field: "instagram", Before: values{"instagram": ptr("x")}, After: values{"instagram": ptr("y")}}},
		"a metro is no place":    {{ArtistID: 1, Field: "place", Before: place().Before, After: values{"city": nil, "state": nil, "country": nil, "metro": ptr("1")}}},
		"a field is there twice": {link(), link()},
	} {
		require.Error(t, saved(mbtool.KindSave, changes...), name)
	}
	path := writeJSON(t, mbtool.Record[change]{Kind: mbtool.KindUndo, Target: "a database", Changes: []change{link()}})
	_, _, err := mbtool.ReadSaved(path, checkSaved)
	require.ErrorContains(t, err, `it records "undo", not a save`)
	// A record of apply-musicbrainz-ids.
	path = writeJSON(t, map[string]any{"kind": "save", "target": "a database", "plan": "x", "changes": []map[string]any{{"artist_id": 1, "name": "Sun", "before": nil, "after": mbid(1)}}})
	_, _, err = mbtool.ReadSaved(path, checkSaved)
	require.ErrorContains(t, err, "is not a record of this command")
}

// A record is the only way back from a save, so one that is on somebody's disk
// has to stay readable. Do not adapt this text to a new format.
func TestReadSaved_ReadsTheFirstFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(`{"kind":"save","target":"ENVIRONMENT=\"production\" db=x (oid 1), cluster 2","plan":"save2-skip0-ab","changes":[`+
		`{"artist_id":1,"name":"Sun","field":"instagram","before":{"instagram":null},"after":{"instagram":"https://instagram.com/sun"}},`+
		`{"artist_id":2,"name":"Moon","field":"place","before":{"city":null,"country":null,"metro":null,"state":null},"after":{"city":"Chicago","country":"United States","metro":"16980","state":"IL"}}]}`+
		"\n{\"applied\":true}\n"), 0o600))
	record, applied, err := mbtool.ReadSaved(path, checkSaved)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, []change{
		{ArtistID: 1, Name: "Sun", Field: "instagram", Before: values{"instagram": nil}, After: values{"instagram": ptr("https://instagram.com/sun")}},
		{ArtistID: 2, Name: "Moon", Field: "place", Before: values{"city": nil, "state": nil, "country": nil, "metro": nil},
			After: values{"city": ptr("Chicago"), "state": ptr("IL"), "country": ptr("United States"), "metro": ptr("16980")}},
	}, record.Changes)
}
