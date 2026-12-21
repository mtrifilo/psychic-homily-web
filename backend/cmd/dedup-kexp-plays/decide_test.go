package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/catalog"
)

var base = time.Date(2026, 5, 22, 14, 0, 0, 0, time.UTC)

func at(minutes int) *time.Time {
	t := base.Add(time.Duration(minutes) * time.Minute)
	return &t
}

func uptr(v uint) *uint     { return &v }
func sptr(v string) *string { return &v }
func answered(ids ...string) episodeAnswer {
	a := episodeAnswer{Answered: true, PlayIDs: map[string]bool{}}
	for _, id := range ids {
		a.PlayIDs[id] = true
	}
	return a
}

// Episodes 1, 2 and 3 start at 0, 60 and 120 minutes; the play aired at 90, so
// the clock alone keeps episode 2's copy.
func fixture() (map[uint]episodeInfo, []playCopy) {
	episodes := map[uint]episodeInfo{
		1: {ID: 1, ExternalID: "101", StartsAt: at(0)},
		2: {ID: 2, ExternalID: "102", StartsAt: at(60)},
		3: {ID: 3, ExternalID: "103", StartsAt: at(120)},
	}
	copies := []playCopy{
		{RowID: 11, EpisodeID: 1, StationID: 7, PlayID: "p", AiredAt: at(90), MatchState: "unmatched"},
		{RowID: 12, EpisodeID: 2, StationID: 7, PlayID: "p", AiredAt: at(90), MatchState: "unmatched"},
	}
	return episodes, copies
}

func TestDecidePlay_FilingNamesOneHolder(t *testing.T) {
	episodes, copies := fixture()
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered("p"), 2: answered("other")})
	require.Equal(t, kindDecided, d.Kind)
	assert.Equal(t, ruleFiling, d.Rule)
	assert.Equal(t, uint(11), d.Kept.RowID)
	assert.Equal(t, uint(12), d.ClockKeptRowID, "the clock alone keeps the later start")
	require.Len(t, d.Removed, 1)
	assert.Equal(t, uint(12), d.Removed[0].RowID)
}

func TestDecidePlay_FailedHolderFetchLeavesPlayAlone(t *testing.T) {
	episodes, copies := fixture()
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered("p"), 2: {}})
	assert.Equal(t, kindUndecided, d.Kind, "one holder answering is not enough when another failed")
	assert.Equal(t, undecidedHolderFetchFailed, d.UndecidedReason)
	assert.Empty(t, d.Removed)
}

func TestDecidePlay_HolderWithoutBroadcastIDLeavesPlayAlone(t *testing.T) {
	episodes, copies := fixture()
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered("p"), 2: {NotFetchable: true}})
	assert.Equal(t, kindUndecided, d.Kind)
	assert.Equal(t, undecidedHolderNotFetchable, d.UndecidedReason)
}

func TestDecidePlay_ClockCauses(t *testing.T) {
	tests := []struct {
		name    string
		answers map[uint]episodeAnswer
		cause   string
	}{
		{"several holders return it", map[uint]episodeAnswer{1: answered("p"), 2: answered("p")}, causeSeveralHoldersReturned},
		{"a holder answered empty", map[uint]episodeAnswer{1: answered(), 2: answered("x")}, causeHolderAnsweredEmpty},
		{"no holder returns it", map[uint]episodeAnswer{1: answered("x"), 2: answered("y")}, causeNoHolderReturned},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			episodes, copies := fixture()
			d := decidePlay(copies, episodes, tt.answers)
			require.Equal(t, kindDecided, d.Kind)
			assert.Equal(t, ruleClock, d.Rule)
			assert.Equal(t, tt.cause, d.ClockCause)
			assert.Equal(t, uint(12), d.Kept.RowID, "the episode that started most recently at or before the air time")
		})
	}
}

func TestDecidePlay_SameStartKeepsLowerEpisodeID(t *testing.T) {
	episodes, copies := fixture()
	episodes[1] = episodeInfo{ID: 1, ExternalID: "101", StartsAt: at(60)}
	// Row order and episode order disagree, so the tie-break is by episode id.
	copies[0].RowID, copies[1].RowID = 22, 21
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered(), 2: answered()})
	require.Equal(t, kindDecided, d.Kind)
	assert.Equal(t, ruleTieBreak, d.Rule)
	assert.Equal(t, uint(1), d.Kept.EpisodeID)
}

func TestDecidePlay_ClockCannotPlace(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(map[uint]episodeInfo, []playCopy)
	}{
		{"no air time", func(_ map[uint]episodeInfo, c []playCopy) { c[0].AiredAt, c[1].AiredAt = nil, nil }},
		{"every holder starts after it", func(_ map[uint]episodeInfo, c []playCopy) { c[0].AiredAt, c[1].AiredAt = at(-5), at(-5) }},
		{"copies disagree on the air time", func(_ map[uint]episodeInfo, c []playCopy) { c[1].AiredAt = at(91) }},
		{"one holder has no start", func(e map[uint]episodeInfo, _ []playCopy) {
			e[1] = episodeInfo{ID: 1, ExternalID: "101"}
		}},
		{"no holder has a start", func(e map[uint]episodeInfo, _ []playCopy) {
			e[1] = episodeInfo{ID: 1, ExternalID: "101"}
			e[2] = episodeInfo{ID: 2, ExternalID: "102"}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			episodes, copies := fixture()
			tt.mutate(episodes, copies)
			d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered(), 2: answered()})
			assert.Equal(t, kindUndecided, d.Kind)
			assert.Equal(t, undecidedClockCannotPlace, d.UndecidedReason)
			assert.Equal(t, causeHolderAnsweredEmpty, d.ClockCause)
		})
	}
}

func TestDecidePlay_ConflictLeftAloneWhateverKEXPSays(t *testing.T) {
	for _, col := range []string{"artist_id", "release_id", "label_id"} {
		t.Run(col, func(t *testing.T) {
			episodes, copies := fixture()
			switch col {
			case "artist_id":
				copies[0].ArtistID, copies[1].ArtistID = uptr(1), uptr(2)
			case "release_id":
				copies[0].ReleaseID, copies[1].ReleaseID = uptr(1), uptr(2)
				copies[0].ReleaseLinkSource, copies[1].ReleaseLinkSource = sptr("admin"), sptr("admin")
			case "label_id":
				copies[0].LabelID, copies[1].LabelID = uptr(1), uptr(2)
			}
			d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered("p"), 2: answered()})
			assert.Equal(t, kindConflict, d.Kind)
			assert.Equal(t, []string{col}, d.ConflictColumns)
			assert.Empty(t, d.Removed)
		})
	}
}

func TestDecidePlay_ThreeCopiesKeepOneRemoveTwo(t *testing.T) {
	episodes, copies := fixture()
	copies = append(copies, playCopy{RowID: 13, EpisodeID: 3, StationID: 7, PlayID: "p", AiredAt: at(90)})
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered(), 2: answered("p"), 3: answered()})
	require.Equal(t, kindDecided, d.Kind)
	assert.Equal(t, uint(12), d.Kept.RowID)
	var removed []uint
	for _, r := range d.Removed {
		removed = append(removed, r.RowID)
		assert.NotEqual(t, d.Kept.RowID, r.RowID, "the kept row is never removed")
	}
	assert.Equal(t, []uint{11, 13}, removed)
}

func TestPlanMatchMove(t *testing.T) {
	kept := playCopy{RowID: 1, MatchState: "unmatched"}
	t.Run("artist moves with its match_state", func(t *testing.T) {
		m := planMatchMove(kept, []playCopy{{RowID: 2, MatchState: "no_match"}, {RowID: 3, ArtistID: uptr(9), MatchState: "matched"}})
		assert.Equal(t, &artistMove{FromRowID: 3, ArtistID: 9, MatchState: "matched"}, m.Artist)
	})
	t.Run("kept artist stays", func(t *testing.T) {
		k := kept
		k.ArtistID, k.MatchState = uptr(9), "matched"
		m := planMatchMove(k, []playCopy{{RowID: 2, ArtistID: uptr(9), MatchState: "matched"}})
		assert.True(t, m.empty())
	})
	t.Run("release moves with its source, an admin source preferred", func(t *testing.T) {
		m := planMatchMove(kept, []playCopy{
			{RowID: 2, ReleaseID: uptr(5), ReleaseLinkSource: sptr("matcher")},
			{RowID: 3, ReleaseID: uptr(5), ReleaseLinkSource: sptr("admin")},
		})
		assert.Equal(t, &releaseMove{FromRowID: 3, ReleaseID: 5, LinkSource: sptr("admin")}, m.Release)
		assert.Nil(t, m.AdminSource)
	})
	t.Run("same release, admin on a removed copy marks the kept row", func(t *testing.T) {
		k := kept
		k.ReleaseID, k.ReleaseLinkSource = uptr(5), sptr("matcher")
		m := planMatchMove(k, []playCopy{{RowID: 2, ReleaseID: uptr(5), ReleaseLinkSource: sptr("admin")}})
		assert.Nil(t, m.Release)
		assert.Equal(t, &adminSourceMove{FromRowID: 2, ReleaseID: 5}, m.AdminSource)
	})
	t.Run("label moves", func(t *testing.T) {
		m := planMatchMove(kept, []playCopy{{RowID: 2, LabelID: uptr(4)}})
		assert.Equal(t, &labelMove{FromRowID: 2, LabelID: 4}, m.Label)
	})
	t.Run("an empty MusicBrainz id is filled, a set one never overwritten", func(t *testing.T) {
		k := kept
		k.MBArtistID = sptr("kept-artist-mbid")
		k.MBReleaseID = sptr("  ")
		m := planMatchMove(k, []playCopy{
			{RowID: 2, MBArtistID: sptr("other-artist-mbid")},
			{RowID: 3, MBRecordingID: sptr("rec-mbid"), MBReleaseID: sptr("rel-mbid")},
		})
		assert.Equal(t, []mbFill{
			{Column: mbColumnRecording, Value: "rec-mbid", FromRowID: 3},
			{Column: mbColumnRelease, Value: "rel-mbid", FromRowID: 3},
		}, m.MBFills)
	})
}

func TestMBIDsDiffer(t *testing.T) {
	assert.False(t, mbIDsDiffer([]playCopy{{MBArtistID: sptr("a")}, {MBArtistID: sptr(" a ")}}))
	assert.True(t, mbIDsDiffer([]playCopy{{MBArtistID: sptr("a")}, {}}))
	assert.True(t, mbIDsDiffer([]playCopy{{MBReleaseID: sptr("a")}, {MBReleaseID: sptr("b")}}))
}

func TestWouldLoseMatch(t *testing.T) {
	kept := storedRow{ArtistID: uptr(1), ReleaseID: uptr(5), ReleaseLinkSource: sptr("matcher"), MusicbrainzArtistID: sptr("x")}
	assert.False(t, wouldLoseMatch(storedRow{ArtistID: uptr(1)}, kept))
	assert.True(t, wouldLoseMatch(storedRow{ArtistID: uptr(2)}, kept), "another artist")
	assert.True(t, wouldLoseMatch(storedRow{LabelID: uptr(3)}, kept), "a label the kept row lacks")
	assert.True(t, wouldLoseMatch(storedRow{ReleaseID: uptr(5), ReleaseLinkSource: sptr("admin")}, kept), "the admin mark")
	assert.False(t, wouldLoseMatch(storedRow{MusicbrainzArtistID: sptr("y")}, kept), "a set kept id is never overwritten, so a differing one is not kept")
	assert.True(t, wouldLoseMatch(storedRow{MusicbrainzRecordingID: sptr("r")}, kept), "an id the kept row has none of")
}

func TestMoveUpdates(t *testing.T) {
	move := &matchMove{
		Artist:  &artistMove{FromRowID: 2, ArtistID: 9, MatchState: "matched"},
		Label:   &labelMove{FromRowID: 2, LabelID: 4},
		MBFills: []mbFill{{Column: mbColumnRecording, Value: "rec", FromRowID: 2}},
	}
	source := storedRow{ID: 2, ArtistID: uptr(9), MatchState: "matched", LabelID: uptr(4), MusicbrainzRecordingID: sptr("rec")}

	t.Run("moves into empty targets", func(t *testing.T) {
		kept := storedRow{ID: 1, MatchState: "unmatched"}
		updates, applied, ok := moveUpdates(move, &kept, []storedRow{source})
		require.True(t, ok)
		assert.Equal(t, map[string]any{"artist_id": uint(9), "match_state": "matched", "label_id": uint(4), mbColumnRecording: "rec"}, updates)
		assert.Equal(t, moveCounts{Artist: 1, Label: 1, KeptRowsWithMBFill: 1, MBFills: 1}, applied)
		assert.False(t, wouldLoseMatch(source, kept), "after the move the source copy is removable")
	})
	t.Run("a source row no longer being removed makes the move moot", func(t *testing.T) {
		kept := storedRow{ID: 1, MatchState: "unmatched"}
		updates, _, ok := moveUpdates(move, &kept, nil)
		require.True(t, ok)
		assert.Empty(t, updates)
	})
	t.Run("another copy carrying the planned value stands in for a gone source", func(t *testing.T) {
		kept := storedRow{ID: 1, MatchState: "unmatched"}
		other := source
		other.ID = 3
		updates, applied, ok := moveUpdates(move, &kept, []storedRow{other})
		require.True(t, ok)
		assert.Equal(t, uint(9), updates["artist_id"])
		assert.Equal(t, 1, applied.Artist)
		assert.False(t, wouldLoseMatch(other, kept))
	})
	t.Run("a source row that lost the value moves nothing", func(t *testing.T) {
		kept := storedRow{ID: 1, MatchState: "unmatched"}
		changed := storedRow{ID: 2, MatchState: "unmatched"}
		updates, _, ok := moveUpdates(move, &kept, []storedRow{changed})
		require.True(t, ok)
		assert.Empty(t, updates)
	})
	t.Run("a kept row with another artist now conflicts", func(t *testing.T) {
		kept := storedRow{ID: 1, ArtistID: uptr(8), MatchState: "matched"}
		_, _, ok := moveUpdates(move, &kept, []storedRow{source})
		assert.False(t, ok)
	})
	t.Run("a kept row that already carries the value needs nothing", func(t *testing.T) {
		kept := storedRow{ID: 1, ArtistID: uptr(9), MatchState: "matched", LabelID: uptr(4), MusicbrainzRecordingID: sptr("other")}
		updates, _, ok := moveUpdates(move, &kept, []storedRow{source})
		require.True(t, ok)
		assert.Empty(t, updates, "a set MusicBrainz id is never overwritten")
	})
}

// Both holders' answers list the play, so the clock keeps episode 2's copy.
// The removed copy sits under episode 1; only while that episode is not
// complete can a later fetch store the play under it again.
func TestBuildPlan_CountsRowsALaterFetchMayStoreAgain(t *testing.T) {
	for _, tt := range []struct {
		state string
		want  int
	}{{"partial", 1}, {"pending", 1}, {"complete", 0}} {
		t.Run(tt.state, func(t *testing.T) {
			episodes, copies := fixture()
			e := episodes[1]
			e.PlaylistState = tt.state
			episodes[1] = e
			snap := &snapshot{Plays: [][]playCopy{copies}, Episodes: episodes}
			plan := buildPlan(snap, map[uint]episodeAnswer{1: answered("p"), 2: answered("p")}, fetchStats{}, "db", base)
			require.Len(t, plan.Plays, 1)
			assert.Equal(t, uint(12), plan.Plays[0].Kept.RowID)
			assert.Equal(t, tt.want, plan.Summary.RowsRefetchMayRestore)
		})
	}
}

func validPlan() planFile {
	return planFile{
		Command: planCommand, FormatVersion: planFormatVersion,
		Plays: []plannedPlay{{
			StationID: 1, ProviderPlayID: "p", Rule: ruleFiling,
			Kept: rowRef{RowID: 1, EpisodeID: 10}, Removed: []rowRef{{RowID: 2, EpisodeID: 20}},
			MatchMove: &matchMove{Artist: &artistMove{FromRowID: 2, ArtistID: 3, MatchState: "matched"}},
		}},
	}
}

func TestValidatePlan(t *testing.T) {
	p := validPlan()
	require.NoError(t, validatePlan(&p))
	tests := []struct {
		name   string
		mutate func(*planFile)
	}{
		{"wrong command", func(p *planFile) { p.Command = "other" }},
		{"wrong format", func(p *planFile) { p.FormatVersion = 2 }},
		{"no removed row", func(p *planFile) { p.Plays[0].Removed = nil }},
		{"kept row also removed", func(p *planFile) { p.Plays[0].Removed[0].RowID = 1 }},
		{"two rows under one episode", func(p *planFile) { p.Plays[0].Removed[0].EpisodeID = 10 }},
		{"blank play id", func(p *planFile) { p.Plays[0].ProviderPlayID = " " }},
		{"unknown rule", func(p *planFile) { p.Plays[0].Rule = "guess" }},
		{"row in two plays", func(p *planFile) {
			p.Plays = append(p.Plays, plannedPlay{StationID: 1, ProviderPlayID: "q", Rule: ruleClock, Kept: rowRef{RowID: 3, EpisodeID: 10}, Removed: []rowRef{{RowID: 2, EpisodeID: 20}}})
		}},
		{"play listed twice", func(p *planFile) {
			p.Plays = append(p.Plays, plannedPlay{StationID: 1, ProviderPlayID: "p", Rule: ruleClock, Kept: rowRef{RowID: 3, EpisodeID: 10}, Removed: []rowRef{{RowID: 4, EpisodeID: 20}}})
		}},
		{"move from the kept row", func(p *planFile) { p.Plays[0].MatchMove.Artist.FromRowID = 1 }},
		{"unknown match_state", func(p *planFile) { p.Plays[0].MatchMove.Artist.MatchState = "maybe" }},
		{"unknown release source", func(p *planFile) {
			p.Plays[0].MatchMove.Release = &releaseMove{FromRowID: 2, ReleaseID: 4, LinkSource: sptr("guess")}
		}},
		{"unknown MusicBrainz column", func(p *planFile) {
			p.Plays[0].MatchMove.MBFills = []mbFill{{Column: "dedup_key", Value: "x", FromRowID: 2}}
		}},
		{"empty move", func(p *planFile) { p.Plays[0].MatchMove = &matchMove{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validPlan()
			tt.mutate(&p)
			assert.Error(t, validatePlan(&p))
		})
	}
}

func TestReadPlanFile_RejectsUnknownFieldsAndTrailingData(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	require.NoError(t, writePlanFile(good, validPlan()))
	_, err := readPlanFile(good)
	require.NoError(t, err)
	assert.Error(t, writePlanFile(good, validPlan()), "an existing plan file is never overwritten")

	raw, err := os.ReadFile(good)
	require.NoError(t, err)
	trailing := filepath.Join(dir, "trailing.json")
	require.NoError(t, os.WriteFile(trailing, append(raw, []byte("{}")...), 0o644))
	_, err = readPlanFile(trailing)
	assert.Error(t, err)

	unknown := filepath.Join(dir, "unknown.json")
	require.NoError(t, os.WriteFile(unknown, []byte(`{"command":"dedup-kexp-plays","format_version":1,"delete_everything":true}`), 0o644))
	_, err = readPlanFile(unknown)
	assert.Error(t, err)
}

func TestValidateOptions(t *testing.T) {
	plan := options{outPath: "p.json", cacheDir: "c", batchSize: 200}
	apply := options{confirm: true, planPath: "p.json", batchSize: 200}
	require.NoError(t, validateOptions(plan))
	require.NoError(t, validateOptions(apply))

	bad := []options{
		{confirm: true, batchSize: 200},
		{planPath: "p.json", outPath: "o", cacheDir: "c", batchSize: 200},
		{confirm: true, planPath: "p.json", outPath: "o", batchSize: 200},
		{confirm: true, planPath: "p.json", kexpBaseURL: "http://127.0.0.1:1", batchSize: 200},
		{cacheDir: "c", batchSize: 200},
		{outPath: "o", batchSize: 200},
		{outPath: "o", cacheDir: "c", batchSize: 0},
		{outPath: "o", cacheDir: "c", batchSize: maxBatchSize + 1},
		{outPath: "o", cacheDir: "c", batchSize: 200, kexpBaseURL: "https://api.kexp.org"},
		{outPath: "o", cacheDir: "c", batchSize: 200, kexpBaseURL: "http://10.0.0.1:80"},
		{outPath: "o", cacheDir: "c", batchSize: 200, kexpBaseURL: "ftp://127.0.0.1"},
	}
	for _, o := range bad {
		assert.Error(t, validateOptions(o), "%+v", o)
	}
	for _, ok := range []string{"http://127.0.0.1:8080", "http://localhost:1", "http://[::1]:9"} {
		assert.NoError(t, requireLoopback(ok), ok)
	}
}

type stubFetcher struct {
	calls   []string
	answers map[string][]string
	fail    map[string]bool
}

func (s *stubFetcher) FetchPlaylist(ext string) ([]catalog.RadioPlayImport, error) {
	s.calls = append(s.calls, ext)
	if s.fail[ext] {
		return nil, errors.New("status 500")
	}
	var plays []catalog.RadioPlayImport
	for _, id := range s.answers[ext] {
		plays = append(plays, catalog.RadioPlayImport{ProviderPlayID: sptr(id)})
	}
	return plays, nil
}

func TestFetchAnswers_CachesOnlySuccessAndResumes(t *testing.T) {
	cache, err := newAnswerCache(t.TempDir())
	require.NoError(t, err)
	episodes := map[uint]episodeInfo{
		1: {ID: 1, ExternalID: "101"},
		2: {ID: 2, ExternalID: "102"},
		3: {ID: 3, ExternalID: "../etc"},
		4: {ID: 4, ExternalID: "101"},
	}
	ids := []uint{1, 2, 3, 4}
	first := &stubFetcher{answers: map[string][]string{"101": {"a", "b"}}, fail: map[string]bool{"102": true}}
	var out bytes.Buffer
	answers, stats, err := fetchAnswers(ids, episodes, first, cache, &out)
	require.NoError(t, err)
	assert.Equal(t, []string{"101", "102"}, first.calls, "one request per broadcast; an unsafe id is never fetched")
	assert.Equal(t, fetchStats{Fetched: 2, Failed: 1, NotFetchable: 1}, stats)
	assert.True(t, answers[1].PlayIDs["b"])
	assert.Equal(t, answers[1], answers[4], "episodes sharing a broadcast share its answer")
	assert.False(t, answers[2].Answered)
	assert.True(t, answers[3].NotFetchable)

	second := &stubFetcher{answers: map[string][]string{"102": {}}}
	answers, stats, err = fetchAnswers(ids, episodes, second, cache, &out)
	require.NoError(t, err)
	assert.Equal(t, []string{"102"}, second.calls, "a re-run reuses the cached answer and retries only the failed fetch")
	assert.Equal(t, fetchStats{Fetched: 1, FromCache: 1, NotFetchable: 1}, stats)
	assert.True(t, answers[2].Answered, "an empty answer is an answer")
	assert.Empty(t, answers[2].PlayIDs)

	third := &stubFetcher{answers: map[string][]string{"102": {"c"}}}
	answers, _, err = fetchAnswers(ids, episodes, third, cache, &out)
	require.NoError(t, err)
	assert.Equal(t, []string{"102"}, third.calls, "an empty answer is not cached, so a later run asks again")
	assert.True(t, answers[2].PlayIDs["c"])
}

func TestAnswerCache_IgnoresAMismatchedEntry(t *testing.T) {
	dir := t.TempDir()
	cache, err := newAnswerCache(dir)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "101.json"), []byte(`{"external_id":"999","play_ids":["a"]}`), 0o644))
	_, ok, err := cache.load("101")
	assert.False(t, ok)
	assert.Error(t, err)
}
