package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func writeList(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "list.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func encodeList(t *testing.T, list reviewedList) string {
	t.Helper()
	raw, err := json.Marshal(list)
	require.NoError(t, err)
	return string(raw)
}

func TestReadReviewed(t *testing.T) {
	entry := func(id uint, mbid string) string {
		return fmt.Sprintf(`{"artist_id": %d, "name": "Sun", "musicbrainz_id": %q, "musicbrainz_name": "The Sun", "reason": "same members", "reviewed": true}`, id, mbid)
	}
	list := func(entries ...string) string {
		return `{"database": "a database", "download_exported_at": "2026-12-16T00:28:11Z", "artists": [` + strings.Join(entries, ", ") + `]}`
	}
	good := list(entry(1, mbid(1)), entry(2, mbid(2)))
	got, err := readReviewed(writeList(t, good))
	require.NoError(t, err)
	require.Equal(t, reviewedList{Database: "a database", ExportedAt: time.Date(2026, 12, 16, 0, 28, 11, 0, time.UTC), Artists: []reviewedMatch{
		{ArtistID: 1, Name: "Sun", MBID: mbid(1), MBName: "The Sun", Reason: "same members", Reviewed: true},
		{ArtistID: 2, Name: "Sun", MBID: mbid(2), MBName: "The Sun", Reason: "same members", Reviewed: true}}}, got)

	without := func(field string) string {
		t.Helper()
		var e map[string]any
		require.NoError(t, json.Unmarshal([]byte(entry(1, mbid(1))), &e))
		require.Contains(t, e, field)
		delete(e, field)
		raw, err := json.Marshal(e)
		require.NoError(t, err)
		return list(string(raw))
	}
	swap := func(old, new string) string {
		t.Helper()
		require.Contains(t, good, old)
		return strings.Replace(good, old, new, 1)
	}
	for name, c := range map[string]struct{ content, want string }{
		"empty file":              {"", "is not a list of reviewed ids"},
		"a list without a top":    {"[" + entry(1, mbid(1)) + "]", "is not a list of reviewed ids"},
		"an unknown field":        {swap(`"reason"`, `"why": "", "reason"`), `unknown field "why"`},
		"an unknown field on top": {swap(`"database"`, `"note": "", "database"`), `unknown field "note"`},
		"a field twice":           {swap(`"reviewed": true`, `"reviewed": false, "reviewed": true`), `field "reviewed" is there twice`},
		"more after it":           {good + good, "more follows"},
		"no database":             {swap(`"a database"`, `""`), `lacks "database"`},
		"no export time":          {swap(`"download_exported_at": "2026-12-16T00:28:11Z", `, ""), `lacks "download_exported_at"`},
		"an export time in words": {swap("2026-12-16T00:28:11Z", "December"), "is not a list of reviewed ids"},
		"no entries":              {list(), "it lists no artist"},
		"null":                    {"null", `lacks "database"`},
		"no artist id":            {without("artist_id"), `lacks "artist_id"`},
		"no name":                 {without("name"), `lacks "name"`},
		"no MusicBrainz id":       {without("musicbrainz_id"), "is not a MusicBrainz id"},
		"no MusicBrainz name":     {without("musicbrainz_name"), `lacks "musicbrainz_name"`},
		"no reason":               {without("reason"), `lacks "reason"`},
		"a blank reason":          {swap("same members", " "), `lacks "reason"`},
		"not said to be reviewed": {without("reviewed"), `"reviewed" is not true`},
		"not reviewed":            {swap(`"reviewed": true`, `"reviewed": false`), `"reviewed" is not true`},
		"a malformed id":          {list(entry(1, "x")), "is not a MusicBrainz id"},
		"an id in capitals":       {list(entry(1, strings.ToUpper(mbid(1)))), "is not a MusicBrainz id as the download writes it"},
		"an artist twice":         {list(entry(1, mbid(1)), entry(1, mbid(2))), "entry 2: artist 1 is there twice"},
		"an id twice":             {list(entry(1, mbid(1)), entry(2, mbid(1))), "entry 2, artist 2: artist 1 has the same id"},
	} {
		_, err := readReviewed(writeList(t, c.content))
		require.ErrorContains(t, err, c.want, name)
	}
}

// review gives the entry of a list for an artist of ours.
func (s *ApplySuite) review(artist uint, name string, n int, mbName string) reviewedMatch {
	return reviewedMatch{ArtistID: artist, Name: name, MBID: mbid(n), MBName: mbName, Reason: "same label as " + name, Reviewed: true}
}

func (s *ApplySuite) reviewedOptions(matches ...reviewedMatch) options {
	return s.reviewedOptionsMadeAt(s.report.Download.ExportedAt, matches...)
}

func (s *ApplySuite) reviewedOptionsMadeAt(exported time.Time, matches ...reviewedMatch) options {
	list := reviewedList{Database: s.target, ExportedAt: exported, Artists: matches}
	return options{reviewedPath: writeList(s.T(), encodeList(s.T(), list)), dumpDir: s.dump}
}

// unnamed is the name a fixture's artist has by default.
const unnamed = "A\tname\nwith \\ in it"

func (s *ApplySuite) TestSavesAReviewedListAndUndoesIt() {
	sun, moon := s.artist("Sun", nil), s.artist("Moon", ptr(""))
	renamed, already, other := s.artist("New Name", nil), s.artist("Already", ptr(mbid(4))), s.artist("Other", ptr(mbid(200)))
	taken, takenOld := s.artist("Taken", nil), s.artist("Taken By Old Id", nil)
	holder, oldHolder := s.artist("Holder", ptr(strings.ToUpper(mbid(7)))), s.artist("Old Holder", ptr(mbid(108)))
	before := s.rest()
	untouched := map[uint]*string{}
	for _, id := range []uint{renamed, already, other, taken, takenOld, holder, oldHolder} {
		untouched[id] = s.idOf(id)
	}

	odd := s.review(sun, "Sun", 1, "The Sun")
	odd.Reason = "line one\nline \u202etwo"
	opts := s.reviewedOptions(odd, s.review(moon, "Moon", 2, "Moon"), s.review(renamed, "Old Name", 3, unnamed),
		s.review(already, "Already", 4, unnamed), s.review(other, "Other", 5, unnamed), s.review(taken, "Taken", 7, unnamed),
		s.review(takenOld, "Taken By Old Id", 8, unnamed), s.review(999999, "Gone", 9, unnamed))
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "save2-skip6-"), digest)
	for _, want := range []string{
		"8 artists that a person reviewed\nDownload: exported 2026-12-16T00:28:11Z\n",
		fmt.Sprintf("  artist %d \"Sun\" -> %s\n      MusicBrainz: \"The Sun\" (\"the \\\"bright\\\" one\"), the same act because: \"line one\\nline \\u202etwo\"\n", sun, mbid(1)),
		fmt.Sprintf("  artist %d \"Moon\" -> %s\n      MusicBrainz: \"Moon\", the same act because: \"same label as Moon\"\n", moon, mbid(2)),
		`the artist is now named "New Name"` + "\n" + `      MusicBrainz: "A\tname\nwith \\ in it", the same act because: "same label as Old Name"`,
		"the artist already has this id",
		fmt.Sprintf("the artist already has another id, %q", mbid(200)),
		fmt.Sprintf(`artist %d, "Holder", has this id`, holder),
		fmt.Sprintf(`artist %d, "Old Holder", has %s, an old id of the same MusicBrainz artist`, oldHolder, mbid(108)),
		"the artist no longer exists",
		"DRY RUN: nothing was written.",
	} {
		s.Contains(out, want)
	}
	s.Nil(s.idOf(sun), "a dry run writes nothing")

	opts = s.confirmed(opts, digest)
	out, err := s.run(opts)
	s.Require().NoError(err)
	s.Contains(out, "LIVE: committed.")
	s.Contains(out, `the same act because: "same label as Moon"`)
	s.Equal(mbid(1), *s.idOf(sun))
	s.Equal(mbid(2), *s.idOf(moon))
	for id, was := range untouched {
		s.Equal(was, s.idOf(id))
	}
	s.Equal(before, s.rest(), "no other column changes, updated_at included")

	undo := options{undoPath: opts.RecordPath}
	out, digest = s.dryRun(undo)
	s.True(strings.HasPrefix(digest, "undo2-skip0-"), digest)
	s.NotContains(out, "NOTE")
	_, err = s.run(s.confirmed(undo, digest))
	s.Require().NoError(err)
	s.Nil(s.idOf(sun))
	s.Equal("", *s.idOf(moon), "put back as it was stored")
	for id, was := range untouched {
		s.Equal(was, s.idOf(id))
	}
	s.Equal(before, s.rest())
}

func (s *ApplySuite) TestConfirmRefusesAListWithAnotherReason() {
	sun := s.artist("Sun", nil)
	entry := s.review(sun, "Sun", 1, "The Sun")
	_, digest := s.dryRun(s.reviewedOptions(entry))
	entry.Reason = "another reason"
	_, err := s.run(s.confirmed(s.reviewedOptions(entry), digest))
	s.Require().ErrorContains(err, "not the reviewed "+digest)
	s.Nil(s.idOf(sun))
}

func (s *ApplySuite) TestRefusesAReviewedListThatDoesNotFit() {
	sun, moon := s.artist("Sun", nil), s.artist("Moon", nil)
	good := s.review(sun, "Sun", 1, "The Sun")

	_, err := s.run(s.reviewedOptions(good, s.review(moon, "Moon", 3, "Moon"), s.review(3, "Unknown", 300, "Unknown"), s.review(4, "Merged", 108, "Merged")))
	s.Require().ErrorContains(err, "the list does not fit the MusicBrainz download")
	s.ErrorContains(err, fmt.Sprintf(`artist %d "Moon": %s is named "A\tname\nwith \\ in it" there, not "Moon"`, moon, mbid(3)))
	s.ErrorContains(err, fmt.Sprintf(`artist 3 "Unknown": %s is no artist there`, mbid(300)))
	s.ErrorContains(err, fmt.Sprintf(`artist 4 "Merged": %s is an old id, merged into %s`, mbid(108), mbid(8)))
	s.NotContains(err.Error(), `"Sun"`, "only the entries at fault")

	_, err = s.run(s.reviewedOptions(s.review(sun, "Sun", 1, "the sun")))
	s.ErrorContains(err, `is named "The Sun" there, not "the sun"`)

	var out bytes.Buffer
	s.ErrorContains(run(context.Background(), s.db, "production", s.reviewedOptions(good), &out), "the list was made for")

	exported := s.report.Download.ExportedAt
	_, err = s.run(s.reviewedOptionsMadeAt(exported.Add(time.Second), good))
	s.ErrorContains(err, "and this one is older")
	_, err = s.run(s.reviewedOptionsMadeAt(exported.Add(-24*time.Hour), good))
	s.NoError(err, "a newer download knows every merge that the older one did")

	_, err = s.run(options{proposalsPath: s.reviewedOptions(good).reviewedPath, dumpDir: s.dump})
	s.ErrorContains(err, "is not a proposals file")
	_, err = s.run(options{reviewedPath: s.writeReport(), dumpDir: s.dump})
	s.ErrorContains(err, "is not a list of reviewed ids")
	s.Nil(s.idOf(sun))
}
