package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/testutil"
)

func writeTestFile(t *testing.T, content string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "*.csv")
	require.NoError(t, err)
	_, err = f.WriteString(content)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	return f.Name()
}

func TestReadKeepList(t *testing.T) {
	reviewed, err := readKeepList(writeTestFile(t, "play_id,release_id\n12,7\n13,7\n"))
	require.NoError(t, err)
	assert.Equal(t, map[uint]uint{12: 7, 13: 7}, reviewed)

	_, err = readKeepList(filepath.Join(t.TempDir(), "missing.csv"))
	require.ErrorContains(t, err, "keep list: opening")

	for _, tt := range []struct{ name, content, wantErr string }{
		{"empty file", "", "must start with the header play_id,release_id"},
		{"no header", "12,7\n", "must start with the header"},
		{"columns swapped", "release_id,play_id\n7,12\n", "must start with the header"},
		{"header only", "play_id,release_id\n", "lists no link"},
		{"missing column", "play_id,release_id\n12\n", "wrong number of fields"},
		{"extra column", "play_id,release_id\n12,7,x\n", "wrong number of fields"},
		{"empty release", "play_id,release_id\n12,\n", `entry 1: "" is not an id`},
		{"zero play", "play_id,release_id\n0,7\n", `entry 1: "0" is not an id`},
		{"negative release", "play_id,release_id\n11,7\n12,-7\n", `entry 2: "-7" is not an id`},
		{"padded play", "play_id,release_id\n 12,7\n", `entry 1: " 12" is not an id`},
		{"beyond bigint", "play_id,release_id\n9223372036854775808,7\n", "is not an id"},
		{"same entry twice", "play_id,release_id\n12,7\n12,7\n", "entry 2: play 12 is listed twice"},
		{"one play with two releases", "play_id,release_id\n12,7\n12,8\n", "entry 2: play 12 is listed twice"},
		{"broken quoting", "play_id,release_id\n\"12,7\n", "keep list: reading"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := readKeepList(writeTestFile(t, tt.content))
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestParseAppliedChanges(t *testing.T) {
	to, artistID := uint(12), uint(7)
	want := []catalog.RadioReleaseLinkChange{
		{PlayID: 1, EpisodeID: 3, ArtistID: &artistID, Outcome: catalog.RadioReleaseLinkRemovedNotCredited, CurrentReleaseID: 10, CurrentReleaseLinkSource: "matcher"},
		{PlayID: 2, EpisodeID: 4, Outcome: catalog.RadioReleaseLinkRelinkedCredited, CurrentReleaseID: 11, NewReleaseID: &to},
	}
	changes, err := parseAppliedChanges(changeListRows(want))
	require.NoError(t, err)
	assert.Equal(t, []catalog.RadioReleaseLinkApplied{
		{PlayID: 1, EpisodeID: 3, ArtistID: &artistID, FromReleaseID: 10, FromSource: "matcher"},
		{PlayID: 2, EpisodeID: 4, FromReleaseID: 11, ToReleaseID: &to},
	}, changes, "a written change list holds everything the undo needs")

	valid := []string{"1", "removed_not_credited", "7", "10", "", "false", "matcher", "3"}
	for _, tt := range []struct {
		name    string
		row     []string
		wantErr string
	}{
		{"play listed twice", valid, "entry 2: play 1 is listed twice"},
		{"bad play", []string{"x", "removed_not_credited", "", "10", "", "false", "", "3"}, "play_id"},
		{"no earlier release", []string{"2", "removed_not_credited", "", "", "", "false", "", "3"}, "from_release_id"},
		{"relink without a target", []string{"2", "relinked_credited", "", "10", "", "false", "", "3"}, "to_release_id"},
		{"removal with a target", []string{"2", "removed_not_credited", "", "10", "11", "false", "", "3"}, "a removal with the to_release_id"},
		{"kept link", []string{"2", "kept_credited", "", "10", "", "false", "", "3"}, "is not an outcome that changes a link"},
		{"admin source", []string{"2", "removed_not_credited", "", "10", "", "false", "admin", "3"}, "is not a from_source"},
		{"no episode", []string{"2", "removed_not_credited", "", "10", "", "false", "", ""}, "episode_id"},
		{"bad artist", []string{"2", "removed_not_credited", "x", "10", "", "false", "", "3"}, "artist_id"},
		{"unknown source", []string{"2", "removed_not_credited", "", "10", "", "false", "someone", "3"}, "is not a from_source"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseAppliedChanges([][]string{changeListHeader, valid, tt.row})
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestRunUndoRefusesARolledBackChangeList(t *testing.T) {
	err := runUndo(nil, runOptions{undoPath: "changes.csv" + notAppliedSuffix}, nil)
	require.ErrorContains(t, err, "rolled back")
}

// linkState is every play's release and source, keyed by play id.
func linkState(t *testing.T, db *gorm.DB) map[uint]string {
	t.Helper()
	var plays []catalogm.RadioPlay
	require.NoError(t, db.Find(&plays).Error)
	state := make(map[uint]string, len(plays))
	for _, p := range plays {
		source := ""
		if p.ReleaseLinkSource != nil {
			source = *p.ReleaseLinkSource
		}
		state[p.ID] = formatLink(p.ReleaseID, source)
	}
	return state
}

func TestRun_KeepListThenUndo(t *testing.T) {
	testDB := testutil.SetupTestPostgres(t)
	defer testDB.Cleanup()
	db := testDB.DB

	seed := newLinkSeeder(t, db)
	tySegall, niceNice := seed.artist("Ty Segall"), seed.artist("Nice Nice")
	boris, tmbg := seed.artist("Boris"), seed.artist("They Might Be Giants")
	chrome := seed.release("Chrome", niceNice)
	borisFlood := seed.release("Flood", boris)
	tmbgFlood := seed.release("Flood", tmbg)
	reviewed := seed.play(tySegall, "Chrome", chrome)
	removed := seed.play(tySegall, "Chrome", chrome)
	relinked := seed.play(tmbg, "Flood", borisFlood)
	credited := seed.play(tmbg, "Flood", tmbgFlood)
	require.NoError(t, db.Exec("UPDATE radio_plays SET release_link_source = ? WHERE id IN ?",
		catalogm.RadioPlayReleaseLinkSourceMatcher, []uint{reviewed, removed}).Error)
	before := linkState(t, db)

	const gonePlay = 999999
	keepPath := writeTestFile(t, fmt.Sprintf("play_id,release_id\n%d,%d\n%d,%d\n%d,%d\n",
		reviewed, chrome, relinked, chrome, gonePlay, chrome))
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }

	var out bytes.Buffer
	require.NoError(t, run(db, runOptions{outPath: path("plan.csv"), keepPath: keepPath}, &out))
	assert.Regexp(t, `(?m)^  Kept: on the reviewed list: +1$`, out.String())
	assert.Contains(t, out.String(), "3 entries, 1 kept, 2 not applied")
	assert.Contains(t, out.String(), fmt.Sprintf("play %d (reviewed with release %d) has release %d now", relinked, chrome, borisFlood))
	assert.Contains(t, out.String(), fmt.Sprintf("play %d (reviewed with release %d) is gone", gonePlay, chrome))
	assert.NotContains(t, out.String(), "beyond --limit")
	assert.Equal(t, before, linkState(t, db))

	refused := func(name, keep string) {
		t.Helper()
		err := run(db, runOptions{confirm: true, outPath: path(name), planPath: path("plan.csv"), keepPath: keep}, &out)
		require.ErrorContains(t, err, "0 planned rows absent, 1 rows not in the plan")
		assert.ErrorContains(t, err, "needs the --keep list")
		assert.NoFileExists(t, path(name))
		assert.Equal(t, before, linkState(t, db), "a refused run changes no play")
	}
	refused("without-keep.csv", "")
	refused("other-keep.csv", writeTestFile(t, fmt.Sprintf("play_id,release_id\n%d,%d\n", credited, tmbgFlood)))
	widerKeep := writeTestFile(t, fmt.Sprintf("play_id,release_id\n%d,%d\n%d,%d\n", reviewed, chrome, removed, chrome))
	err := run(db, runOptions{confirm: true, outPath: path("wider.csv"), planPath: path("plan.csv"), keepPath: widerKeep}, &out)
	require.ErrorContains(t, err, "1 planned rows absent, 0 rows not in the plan")

	changesPath := path("changes.csv")
	require.NoError(t, run(db, runOptions{confirm: true, outPath: changesPath, planPath: path("plan.csv"), keepPath: keepPath}, &out))
	after := linkState(t, db)
	assert.Equal(t, map[uint]string{
		reviewed: before[reviewed],
		removed:  "no release (no source)",
		relinked: fmt.Sprintf("release %d (backfill)", tmbgFlood),
		credited: before[credited],
	}, after)

	recorder := testutil.NewSQLRecorder()
	out.Reset()
	require.NoError(t, runUndo(db.Session(&gorm.Session{Logger: recorder}), runOptions{undoPath: changesPath, verbose: true}, &out))
	assert.Regexp(t, `(?m)^  Get their earlier link back: +2$`, out.String())
	assert.Contains(t, out.String(), fmt.Sprintf("play %d: no release (no source) -> release %d (matcher)", removed, chrome))
	assert.Contains(t, out.String(), "DRY RUN: no DB writes")
	assert.Equal(t, after, linkState(t, db))
	require.NotEmpty(t, recorder.Statements())
	for _, stmt := range recorder.Statements() {
		assert.True(t, strings.HasPrefix(strings.ToUpper(stmt), "SELECT"), "dry run issued a non-SELECT statement: %s", stmt)
	}

	// An admin decides one link after the run; the undo leaves that one alone.
	require.NoError(t, db.Exec("UPDATE radio_plays SET release_id = ?, release_link_source = ? WHERE id = ?",
		tmbgFlood, catalogm.RadioPlayReleaseLinkSourceAdmin, relinked).Error)
	out.Reset()
	require.NoError(t, runUndo(db, runOptions{undoPath: changesPath, confirm: true}, &out))
	assert.Contains(t, out.String(), "LIVE: 1 release links restored.")
	assert.Regexp(t, `(?m)^  Skipped: the play's link was changed since the run: +1$`, out.String())
	assert.Contains(t, out.String(), fmt.Sprintf("play %d: the play's link was changed since the run; earlier release %d (no source), left by the run release %d (backfill), now release %d (admin)",
		relinked, borisFlood, tmbgFlood, tmbgFlood))
	want := map[uint]string{
		reviewed: before[reviewed],
		removed:  before[removed],
		relinked: fmt.Sprintf("release %d (admin)", tmbgFlood),
		credited: before[credited],
	}
	assert.Equal(t, want, linkState(t, db))

	out.Reset()
	require.NoError(t, runUndo(db, runOptions{undoPath: changesPath, confirm: true}, &out))
	assert.Contains(t, out.String(), "LIVE: 0 release links restored.")
	assert.Regexp(t, `(?m)^  Skipped: the play already has its earlier link: +1$`, out.String())
	assert.Equal(t, want, linkState(t, db), "a repeated undo changes nothing")
}
