package main

import (
	"bytes"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var base = time.Date(2026, 5, 22, 14, 0, 0, 0, time.UTC)

// planNow is the plan run's time in these tests: every fixture episode
// started more than filingSettleTime before it.
var planNow = base.Add(72 * time.Hour)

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

// withFill returns c with column set to value.
func withFill(c playCopy, column, value string) playCopy {
	c.set(column, value)
	return c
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
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered("p"), 2: answered("other")}, planNow)
	require.Equal(t, kindDecided, d.Kind)
	assert.Equal(t, ruleFiling, d.Rule)
	assert.Equal(t, uint(11), d.Kept.RowID)
	assert.Equal(t, uint(12), d.ClockKeptRowID, "the clock alone keeps the later start")
	require.Len(t, d.Removed, 1)
	assert.Equal(t, uint(12), d.Removed[0].RowID)
}

func TestDecidePlay_FailedHolderFetchLeavesPlayAlone(t *testing.T) {
	episodes, copies := fixture()
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered("p"), 2: {}}, planNow)
	assert.Equal(t, kindUndecided, d.Kind, "one holder answering is not enough when another failed")
	assert.Equal(t, undecidedHolderFetchFailed, d.UndecidedReason)
	assert.Empty(t, d.Removed)
}

func TestDecidePlay_HolderWithoutBroadcastIDLeavesPlayAlone(t *testing.T) {
	episodes, copies := fixture()
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered("p"), 2: {NotFetchable: true}}, planNow)
	assert.Equal(t, kindUndecided, d.Kind)
	assert.Equal(t, undecidedHolderNotFetchable, d.UndecidedReason)
}

func TestDecidePlay_HolderThatStartedTooRecentlyLeavesPlayAlone(t *testing.T) {
	answers := map[uint]episodeAnswer{1: answered("p"), 2: answered()}
	tests := []struct {
		name string
		now  time.Time
		want string
	}{
		{"the later holder started under a day ago", base.Add(23 * time.Hour), kindUndecided},
		{"a holder starts after the plan run", base.Add(-time.Hour), kindUndecided},
		{"both holders started at least a day ago", base.Add(25 * time.Hour), kindDecided},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			episodes, copies := fixture()
			d := decidePlay(copies, episodes, answers, tt.now)
			assert.Equal(t, tt.want, d.Kind)
			if tt.want == kindUndecided {
				assert.Equal(t, undecidedTooRecent, d.UndecidedReason)
				assert.Empty(t, d.Removed)
			}
		})
	}

	t.Run("a conflict is listed as a conflict even when recent", func(t *testing.T) {
		episodes, copies := fixture()
		copies[0].ArtistID, copies[1].ArtistID = uptr(1), uptr(2)
		d := decidePlay(copies, episodes, answers, base)
		assert.Equal(t, kindConflict, d.Kind)
		assert.True(t, d.ConflictHolderTooRecent)

		d = decidePlay(copies, episodes, answers, planNow)
		assert.False(t, d.ConflictHolderTooRecent)
	})
}

func TestDecidePlay_HolderWithNoStartLeavesPlayAlone(t *testing.T) {
	tests := []struct {
		name    string
		answers map[uint]episodeAnswer
	}{
		{"even when KEXP's answers name one holder", map[uint]episodeAnswer{1: answered("p"), 2: answered()}},
		{"when the clock would decide", map[uint]episodeAnswer{1: answered(), 2: answered()}},
		{"when no holder was asked", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			episodes, copies := fixture()
			episodes[1] = episodeInfo{ID: 1, ExternalID: "101"}
			d := decidePlay(copies, episodes, tt.answers, planNow)
			assert.Equal(t, kindUndecided, d.Kind)
			assert.Equal(t, undecidedHolderHasNoStart, d.UndecidedReason, "its filing cannot be shown to be final")
			assert.Empty(t, d.Removed)
		})
	}
	t.Run("a too recent holder outranks one with no start", func(t *testing.T) {
		episodes, copies := fixture()
		episodes[1] = episodeInfo{ID: 1, ExternalID: "101"}
		d := decidePlay(copies, episodes, nil, base)
		assert.Equal(t, undecidedTooRecent, d.UndecidedReason)
	})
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
			d := decidePlay(copies, episodes, tt.answers, planNow)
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
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered(), 2: answered()}, planNow)
	require.Equal(t, kindDecided, d.Kind)
	assert.Equal(t, ruleTieBreak, d.Rule)
	assert.Equal(t, uint(1), d.Kept.EpisodeID)
}

func TestDecidePlay_ClockCannotPlace(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(map[uint]episodeInfo, []playCopy)
		reason string
	}{
		{"no air time", func(_ map[uint]episodeInfo, c []playCopy) { c[0].AiredAt, c[1].AiredAt = nil, nil }, undecidedClockCannotPlace},
		{"every holder starts after it", func(_ map[uint]episodeInfo, c []playCopy) { c[0].AiredAt, c[1].AiredAt = at(-5), at(-5) }, undecidedClockCannotPlace},
		{"copies disagree on the air time", func(_ map[uint]episodeInfo, c []playCopy) { c[1].AiredAt = at(91) }, undecidedAirTimesDisagree},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			episodes, copies := fixture()
			tt.mutate(episodes, copies)
			d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered(), 2: answered()}, planNow)
			assert.Equal(t, kindUndecided, d.Kind)
			assert.Equal(t, tt.reason, d.UndecidedReason)
			assert.Equal(t, causeHolderAnsweredEmpty, d.ClockCause)
		})
	}
	t.Run("clockPick on its own cannot place a play with a startless holder", func(t *testing.T) {
		episodes, copies := fixture()
		episodes[1] = episodeInfo{ID: 1, ExternalID: "101"}
		rowID, _, reason := clockPick(copies, episodes)
		assert.Zero(t, rowID)
		assert.Equal(t, undecidedHolderHasNoStart, reason)
	})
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
			d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered("p"), 2: answered()}, planNow)
			assert.Equal(t, kindConflict, d.Kind)
			assert.Equal(t, []string{col}, d.ConflictColumns)
			assert.Empty(t, d.Removed)
		})
	}
}

func TestDecidePlay_RawFieldDifferenceIsNotAConflict(t *testing.T) {
	episodes, copies := fixture()
	copies[0] = withFill(copies[0], rawColumnDJComment, "kept comment")
	copies[1] = withFill(copies[1], rawColumnDJComment, "other comment")
	copies[1].IsRequest = true
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered("p"), 2: answered()}, planNow)
	require.Equal(t, kindDecided, d.Kind)
	assert.Equal(t, uint(11), d.Kept.RowID)
	assert.Equal(t, fieldDifferences{KeptValueStays: []string{rawColumnDJComment}, ReportOnly: []string{reportColumnIsRequest}}, d.Fields)
	assert.True(t, d.KeptRowUpdate.empty(), "a non-empty kept value is never overwritten")
}

func TestDecidePlay_ThreeCopiesKeepOneRemoveTwo(t *testing.T) {
	episodes, copies := fixture()
	copies = append(copies, playCopy{RowID: 13, EpisodeID: 3, StationID: 7, PlayID: "p", AiredAt: at(90)})
	d := decidePlay(copies, episodes, map[uint]episodeAnswer{1: answered(), 2: answered("p"), 3: answered()}, planNow)
	require.Equal(t, kindDecided, d.Kind)
	assert.Equal(t, uint(12), d.Kept.RowID)
	var removed []uint
	for _, r := range d.Removed {
		removed = append(removed, r.RowID)
		assert.NotEqual(t, d.Kept.RowID, r.RowID, "the kept row is never removed")
	}
	assert.Equal(t, []uint{11, 13}, removed)
}

func TestPlanKeptRowUpdate(t *testing.T) {
	kept := playCopy{RowID: 1, MatchState: "unmatched"}
	t.Run("artist moves with its match_state", func(t *testing.T) {
		m := planKeptRowUpdate(kept, []playCopy{{RowID: 2, MatchState: "no_match"}, {RowID: 3, ArtistID: uptr(9), MatchState: "matched"}})
		assert.Equal(t, &artistMove{FromRowID: 3, ArtistID: 9, MatchState: "matched"}, m.Artist)
	})
	t.Run("kept artist stays", func(t *testing.T) {
		k := kept
		k.ArtistID, k.MatchState = uptr(9), "matched"
		m := planKeptRowUpdate(k, []playCopy{{RowID: 2, ArtistID: uptr(9), MatchState: "matched"}})
		assert.True(t, m.empty())
	})
	t.Run("release moves with its source, an admin source preferred", func(t *testing.T) {
		m := planKeptRowUpdate(kept, []playCopy{
			{RowID: 2, ReleaseID: uptr(5), ReleaseLinkSource: sptr("matcher")},
			{RowID: 3, ReleaseID: uptr(5), ReleaseLinkSource: sptr("admin")},
		})
		assert.Equal(t, &releaseMove{FromRowID: 3, ReleaseID: 5, LinkSource: sptr("admin")}, m.Release)
		assert.Nil(t, m.AdminSource)
	})
	t.Run("same release, admin on a removed copy marks the kept row", func(t *testing.T) {
		k := kept
		k.ReleaseID, k.ReleaseLinkSource = uptr(5), sptr("matcher")
		m := planKeptRowUpdate(k, []playCopy{{RowID: 2, ReleaseID: uptr(5), ReleaseLinkSource: sptr("admin")}})
		assert.Nil(t, m.Release)
		assert.Equal(t, &adminSourceMove{FromRowID: 2, ReleaseID: 5}, m.AdminSource)
	})
	t.Run("label moves", func(t *testing.T) {
		m := planKeptRowUpdate(kept, []playCopy{{RowID: 2, LabelID: uptr(4)}})
		assert.Equal(t, &labelMove{FromRowID: 2, LabelID: 4}, m.Label)
	})
	t.Run("an empty value is filled, a set one never overwritten", func(t *testing.T) {
		k := withFill(withFill(kept, mbColumnArtist, "kept-artist-mbid"), mbColumnRelease, "  ")
		k = withFill(k, rawColumnAlbumTitle, "Kept Album")
		m := planKeptRowUpdate(k, []playCopy{
			withFill(withFill(playCopy{RowID: 2}, mbColumnArtist, "other-artist-mbid"), rawColumnAlbumTitle, "Other Album"),
			withFill(withFill(withFill(playCopy{RowID: 3}, mbColumnRecording, "rec-mbid"), mbColumnRelease, "rel-mbid"), rawColumnReleaseYear, "1994"),
		})
		assert.Equal(t, []fieldFill{
			{Column: mbColumnRecording, Value: "rec-mbid", FromRowID: 3},
			{Column: mbColumnRelease, Value: "rel-mbid", FromRowID: 3},
			{Column: rawColumnReleaseYear, Value: "1994", FromRowID: 3},
		}, m.Fills)
	})
	t.Run("disagreeing copies fill from the most recently created", func(t *testing.T) {
		older := withFill(playCopy{RowID: 9, CreatedAt: base}, rawColumnDJComment, "old comment")
		newer := withFill(playCopy{RowID: 2, CreatedAt: base.Add(time.Hour)}, rawColumnDJComment, "new comment")
		empty := playCopy{RowID: 10, CreatedAt: base.Add(2 * time.Hour)}
		m := planKeptRowUpdate(kept, []playCopy{newer, older, empty})
		assert.Equal(t, []fieldFill{{Column: rawColumnDJComment, Value: "new comment", FromRowID: 2}}, m.Fills,
			"the newest copy carrying a value, not the newest copy")
	})
	t.Run("equal creation times fill from the higher row id", func(t *testing.T) {
		a := withFill(playCopy{RowID: 2, CreatedAt: base}, mbColumnRecording, "rec-a")
		b := withFill(playCopy{RowID: 3, CreatedAt: base}, mbColumnRecording, "rec-b")
		m := planKeptRowUpdate(kept, []playCopy{a, b})
		assert.Equal(t, []fieldFill{{Column: mbColumnRecording, Value: "rec-b", FromRowID: 3}}, m.Fills)
	})
}

func TestLinkCompanionsDiffer(t *testing.T) {
	kept := playCopy{RowID: 1, MatchState: "unmatched"}
	t.Run("copies of the moved artist and release disagree on their companions", func(t *testing.T) {
		removed := []playCopy{
			{RowID: 2, ArtistID: uptr(9), MatchState: "matched", ReleaseID: uptr(5), ReleaseLinkSource: sptr("matcher")},
			{RowID: 3, ArtistID: uptr(9), MatchState: "manual", ReleaseID: uptr(5)},
		}
		m := planKeptRowUpdate(kept, removed)
		assert.Equal(t, &artistMove{FromRowID: 2, ArtistID: 9, MatchState: "matched"}, m.Artist, "the lowest row id supplies the link")
		assert.Equal(t, []string{"match_state", "release_link_source"}, linkCompanionsDiffer(m, removed))
	})
	t.Run("agreeing copies, and copies without the link, do not count", func(t *testing.T) {
		removed := []playCopy{
			{RowID: 2, ArtistID: uptr(9), MatchState: "matched"},
			{RowID: 3, ArtistID: uptr(9), MatchState: "matched"},
			{RowID: 4, MatchState: "no_match"},
		}
		assert.Empty(t, linkCompanionsDiffer(planKeptRowUpdate(kept, removed), removed))
	})
	t.Run("no moved link, nothing to count", func(t *testing.T) {
		k := kept
		k.ArtistID, k.MatchState = uptr(9), "matched"
		removed := []playCopy{{RowID: 2, ArtistID: uptr(9), MatchState: "matched"}, {RowID: 3, ArtistID: uptr(9), MatchState: "manual"}}
		assert.Empty(t, linkCompanionsDiffer(planKeptRowUpdate(k, removed), removed))
	})
}

func TestCompareFields(t *testing.T) {
	kept := withFill(playCopy{RowID: 1, reportValues: reportValues{ArtistName: "A"}}, rawColumnLabelName, "Kept Label")
	removed := []playCopy{
		withFill(withFill(playCopy{RowID: 2, reportValues: reportValues{ArtistName: "A"}}, rawColumnTrackTitle, "Song"), rawColumnLabelName, "Kept Label"),
		withFill(withFill(playCopy{RowID: 3, reportValues: reportValues{ArtistName: "A ", IsNew: true}}, rawColumnTrackTitle, "Song (Edit)"), rawColumnLabelName, " Kept Label "),
	}
	assert.Equal(t, fieldDifferences{
		FilledFromNewest: []string{rawColumnTrackTitle},
		ReportOnly:       []string{reportColumnArtistName, reportColumnIsNew},
	}, compareFields(kept, removed), "values equal after trimming do not differ; artist_name is compared as stored")

	removed[1] = withFill(removed[1], rawColumnLabelName, "Another Label")
	assert.Equal(t, []string{rawColumnLabelName}, compareFields(kept, removed).KeptValueStays)
}

func TestMBIDsDiffer(t *testing.T) {
	assert.False(t, mbIDsDiffer([]playCopy{withFill(playCopy{}, mbColumnArtist, "a"), withFill(playCopy{}, mbColumnArtist, " a ")}))
	assert.True(t, mbIDsDiffer([]playCopy{withFill(playCopy{}, mbColumnArtist, "a"), {}}))
	assert.True(t, mbIDsDiffer([]playCopy{withFill(playCopy{}, mbColumnRelease, "a"), withFill(playCopy{}, mbColumnRelease, "b")}))
}

// storedWith returns a storedRow carrying value in column.
func storedWith(r storedRow, column, value string) storedRow {
	r.Fill.set(column, value)
	return r
}

func TestWouldLoseLinkAndValue(t *testing.T) {
	kept := storedWith(storedRow{ArtistID: uptr(1), ReleaseID: uptr(5), ReleaseLinkSource: sptr("matcher")}, mbColumnArtist, "x")
	assert.False(t, wouldLoseLink(storedRow{ArtistID: uptr(1)}, kept))
	assert.True(t, wouldLoseLink(storedRow{ArtistID: uptr(2)}, kept), "another artist")
	assert.True(t, wouldLoseLink(storedRow{LabelID: uptr(3)}, kept), "a label the kept row lacks")
	assert.True(t, wouldLoseLink(storedRow{ReleaseID: uptr(5), ReleaseLinkSource: sptr("admin")}, kept), "the admin mark")
	assert.True(t, wouldLoseLink(storedRow{ReleaseID: uptr(6), ReleaseLinkSource: sptr("matcher")}, kept), "another release")
	assert.True(t, wouldLoseLink(storedRow{ReleaseID: uptr(6), ReleaseLinkSource: sptr("matcher")}, storedRow{}), "a release the kept row lacks")
	assert.False(t, wouldLoseLink(storedRow{ReleaseID: uptr(5), ReleaseLinkSource: sptr("matcher")}, kept), "the same release")
	assert.False(t, wouldLoseLink(storedWith(storedRow{}, mbColumnRecording, "r"), kept), "a fill value is not a link")

	assert.False(t, wouldLoseValue(storedWith(storedRow{}, mbColumnArtist, "y"), kept), "a set kept value is never overwritten, so a differing one is not kept")
	assert.True(t, wouldLoseValue(storedWith(storedRow{}, mbColumnRecording, "r"), kept), "an id the kept row has none of")
	assert.True(t, wouldLoseValue(storedWith(storedRow{}, rawColumnDJComment, "c"), kept), "a raw value the kept row has none of")
	assert.False(t, wouldLoseValue(storedRow{LabelID: uptr(3)}, kept), "a link is not a fill value")
}

func TestMoveUpdates(t *testing.T) {
	move := &keptRowUpdate{
		Artist: &artistMove{FromRowID: 2, ArtistID: 9, MatchState: "matched"},
		Label:  &labelMove{FromRowID: 2, LabelID: 4},
		Fills: []fieldFill{
			{Column: mbColumnRecording, Value: "rec", FromRowID: 2},
			{Column: rawColumnReleaseYear, Value: "1994", FromRowID: 2},
		},
	}
	source := storedWith(storedWith(storedRow{ID: 2, ArtistID: uptr(9), MatchState: "matched", LabelID: uptr(4)}, mbColumnRecording, "rec"), rawColumnReleaseYear, "1994")

	t.Run("moves into empty targets", func(t *testing.T) {
		kept := storedRow{ID: 1, MatchState: "unmatched"}
		updates, applied, ok := mustMoveUpdates(t, move, &kept, []storedRow{source})
		require.True(t, ok)
		assert.Equal(t, map[string]any{"artist_id": uint(9), "match_state": "matched", "label_id": uint(4), mbColumnRecording: "rec", rawColumnReleaseYear: 1994}, updates,
			"release_year is written as an integer")
		assert.Equal(t, moveCounts{Artist: 1, Label: 1, KeptRowsWithFill: 1, KeptRowsWithMBIDFill: 1, Fills: map[string]int{mbColumnRecording: 1, rawColumnReleaseYear: 1}}, applied)
		assert.False(t, wouldLoseLink(source, kept) || wouldLoseValue(source, kept), "after the update the source copy is removable")
	})
	t.Run("a source row no longer being removed makes the move moot", func(t *testing.T) {
		kept := storedRow{ID: 1, MatchState: "unmatched"}
		updates, _, ok := mustMoveUpdates(t, move, &kept, nil)
		require.True(t, ok)
		assert.Empty(t, updates)
	})
	t.Run("another copy carrying the planned value stands in for a gone source", func(t *testing.T) {
		kept := storedRow{ID: 1, MatchState: "unmatched"}
		other := source
		other.ID = 3
		updates, applied, ok := mustMoveUpdates(t, move, &kept, []storedRow{other})
		require.True(t, ok)
		assert.Equal(t, uint(9), updates["artist_id"])
		assert.Equal(t, 1, applied.Artist)
		assert.False(t, wouldLoseLink(other, kept) || wouldLoseValue(other, kept))
	})
	t.Run("a source row that lost the value moves nothing", func(t *testing.T) {
		kept := storedRow{ID: 1, MatchState: "unmatched"}
		changed := storedRow{ID: 2, MatchState: "unmatched"}
		updates, _, ok := mustMoveUpdates(t, move, &kept, []storedRow{changed})
		require.True(t, ok)
		assert.Empty(t, updates)
	})
	t.Run("a kept row with another artist now conflicts", func(t *testing.T) {
		kept := storedRow{ID: 1, ArtistID: uptr(8), MatchState: "matched"}
		_, _, ok := mustMoveUpdates(t, move, &kept, []storedRow{source})
		assert.False(t, ok)
	})
	t.Run("a kept row that already carries the value needs nothing", func(t *testing.T) {
		kept := storedWith(storedWith(storedRow{ID: 1, ArtistID: uptr(9), MatchState: "matched", LabelID: uptr(4)}, mbColumnRecording, "other"), rawColumnReleaseYear, "1993")
		updates, _, ok := mustMoveUpdates(t, move, &kept, []storedRow{source})
		require.True(t, ok)
		assert.Empty(t, updates, "a set value is never overwritten")
	})
	t.Run("a fill a validated plan cannot hold is an error, not a skip", func(t *testing.T) {
		for _, f := range []fieldFill{{Column: "dedup_key", Value: "x", FromRowID: 2}, {Column: rawColumnReleaseYear, Value: "199x", FromRowID: 2}} {
			kept := storedRow{ID: 1}
			bad := storedWith(storedRow{ID: 2}, rawColumnReleaseYear, "199x")
			_, _, _, err := moveUpdates(&keptRowUpdate{Fills: []fieldFill{f}}, &kept, []storedRow{bad})
			assert.Error(t, err, f.Column)
		}
	})
}

// mustMoveUpdates calls moveUpdates and fails the test on an error.
func mustMoveUpdates(t *testing.T, m *keptRowUpdate, kept *storedRow, candidates []storedRow) (map[string]any, moveCounts, bool) {
	t.Helper()
	updates, applied, fits, err := moveUpdates(m, kept, candidates)
	require.NoError(t, err)
	return updates, applied, fits
}

func TestEpisodesToFetch_SkipsPlaysLeftAloneBeforeFetch(t *testing.T) {
	episodes := map[uint]episodeInfo{
		1: {ID: 1, StartsAt: at(0)},
		2: {ID: 2, StartsAt: at(60)},
		3: {ID: 3, StartsAt: at(0)},
		4: {ID: 4, StartsAt: at(0)},
		5: {ID: 5, StartsAt: at(0)},
		6: {ID: 6, StartsAt: at(23 * 60)},
		7: {ID: 7, StartsAt: at(0)},
		8: {ID: 8},
	}
	snap := &snapshot{Episodes: episodes, Plays: [][]playCopy{
		{{RowID: 1, EpisodeID: 1}, {RowID: 2, EpisodeID: 2}},
		{{RowID: 3, EpisodeID: 3, ArtistID: uptr(1)}, {RowID: 4, EpisodeID: 4, ArtistID: uptr(2)}},
		{{RowID: 5, EpisodeID: 5}, {RowID: 6, EpisodeID: 6}},
		{{RowID: 7, EpisodeID: 7}, {RowID: 8, EpisodeID: 8}},
	}}
	now := base.Add(36 * time.Hour)
	assert.Equal(t, []uint{1, 2}, episodesToFetch(snap, now),
		"a conflict, a holder that started twelve hours before the plan run, and a holder with no start are not fetched")
	for _, copies := range snap.Plays[1:] {
		d := decidePlay(copies, episodes, nil, now)
		assert.NotEqual(t, undecidedHolderFetchFailed, d.UndecidedReason, "a play whose episodes were not asked is never read as a failed fetch")
	}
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
			plan := buildPlan(snap, map[uint]episodeAnswer{1: answered("p"), 2: answered("p")}, fetchStats{}, "db", realKEXPSource, planNow)
			require.Len(t, plan.Plays, 1)
			assert.Equal(t, uint(12), plan.Plays[0].Kept.RowID)
			assert.Equal(t, tt.want, plan.Summary.RowsRefetchMayRestore)
		})
	}
}

func TestBuildPlan_CountsFieldsAndRecentPlays(t *testing.T) {
	episodes, copies := fixture()
	episodes[4] = episodeInfo{ID: 4, ExternalID: "104", StartsAt: &planNow}
	copies[0] = withFill(copies[0], rawColumnAlbumTitle, "Album")
	copies[1] = withFill(copies[1], rawColumnAlbumTitle, "Album (Deluxe)")
	copies[1] = withFill(copies[1], rawColumnDJComment, "comment")
	recent := []playCopy{
		{RowID: 21, EpisodeID: 1, StationID: 7, PlayID: "q", AiredAt: at(90)},
		{RowID: 22, EpisodeID: 4, StationID: 7, PlayID: "q", AiredAt: at(90)},
	}
	snap := &snapshot{Plays: [][]playCopy{copies, recent}, Episodes: episodes}
	plan := buildPlan(snap, map[uint]episodeAnswer{1: answered("p"), 2: answered()}, fetchStats{}, "db", realKEXPSource, planNow)

	s := plan.Summary
	require.Len(t, plan.Plays, 1)
	assert.Equal(t, uint(11), plan.Plays[0].Kept.RowID)
	assert.Equal(t, map[string]int{rawColumnDJComment: 1}, s.Moves.Fills)
	assert.Equal(t, map[string]int{rawColumnAlbumTitle: 1}, s.KeptValueStays)
	assert.Empty(t, s.FilledFromNewest)
	assert.Equal(t, map[string]int{undecidedTooRecent: 1}, s.UndecidedByReason)
	require.Len(t, plan.Undecided, 1)
	assert.Equal(t, "q", plan.Undecided[0].ProviderPlayID)
	assert.Equal(t, realKEXPSource, plan.KEXPSource)
}

func TestBuildPlan_CountsRecentConflictsUndecidedCausesAndMBIDFills(t *testing.T) {
	episodes, _ := fixture()
	episodes[4] = episodeInfo{ID: 4, ExternalID: "104", StartsAt: &planNow}
	nextRowID := uint(100)
	play := func(id string, ep1, ep2 uint, mutate func([]playCopy)) []playCopy {
		nextRowID += 2
		c := []playCopy{
			{RowID: nextRowID, EpisodeID: ep1, StationID: 7, PlayID: id, AiredAt: at(90)},
			{RowID: nextRowID + 1, EpisodeID: ep2, StationID: 7, PlayID: id, AiredAt: at(90)},
		}
		if mutate != nil {
			mutate(c)
		}
		return c
	}
	snap := &snapshot{Episodes: episodes, Plays: [][]playCopy{
		// A conflict one of whose holders started too recently.
		play("conflict", 1, 4, func(c []playCopy) { c[0].ArtistID, c[1].ArtistID = uptr(1), uptr(2) }),
		// Neither answer lists it and episode 2's is empty; the clock cannot
		// place it with no air time.
		play("noair", 1, 2, func(c []playCopy) { c[0].AiredAt, c[1].AiredAt = nil, nil }),
		// KEXP keeps episode 1's copy; the removed copy carries a MusicBrainz id
		// the kept row lacks.
		play("mb", 1, 2, func(c []playCopy) { c[1] = withFill(c[1], mbColumnRecording, "rec") }),
	}}
	answers := map[uint]episodeAnswer{1: answered("mb"), 2: answered()}
	plan := buildPlan(snap, answers, fetchStats{}, "db", realKEXPSource, planNow)

	s := plan.Summary
	assert.Equal(t, 1, s.Conflicts)
	assert.Equal(t, 1, s.ConflictsWithRecentHolder)
	assert.Equal(t, map[string]int{undecidedClockCannotPlace: 1}, s.UndecidedByReason)
	assert.Equal(t, map[string]int{causeHolderAnsweredEmpty: 1}, s.UndecidedClockCauses, "the clock cause is counted for an undecided play too")
	assert.Equal(t, 1, s.Moves.KeptRowsWithMBIDFill)
	assert.Equal(t, 1, s.Moves.KeptRowsWithFill)
	assert.Empty(t, s.ClockCauses)
	assertPrintedBreakdownsAddUp(t, s)
}

// assertPrintedBreakdownsAddUp checks that every reason and cause the plan
// counted is one the summary prints, so the printed lines add up to the
// totals.
func assertPrintedBreakdownsAddUp(t *testing.T, s planSummary) {
	t.Helper()
	sum := func(m map[string]int, keys []string) int {
		n := 0
		for _, k := range keys {
			n += m[k]
		}
		return n
	}
	total := func(m map[string]int) int { return sum(m, slices.Collect(maps.Keys(m))) }
	assert.Equal(t, s.Undecided, sum(s.UndecidedByReason, undecidedReasons))
	assert.Equal(t, total(s.ClockCauses), sum(s.ClockCauses, clockCauses))
	assert.Equal(t, total(s.UndecidedClockCauses), sum(s.UndecidedClockCauses, clockCauses))
	assert.Equal(t, total(s.ConflictsByColumn), sum(s.ConflictsByColumn, linkColumns))
	assert.Equal(t, total(s.LinkCompanionsDiffer), sum(s.LinkCompanionsDiffer, linkCompanionColumns))
	assert.Equal(t, total(s.ReportOnlyDiffer), sum(s.ReportOnlyDiffer, reportColumns))
}

func TestBuildPlan_CountsTieBreaksSeveralHoldersReportOnlyAndCompanions(t *testing.T) {
	episodes, _ := fixture()
	episodes[5] = episodeInfo{ID: 5, ExternalID: "105", StartsAt: at(60)}
	nextRowID := uint(300)
	play := func(id string, eps []uint, mutate func([]playCopy)) []playCopy {
		var c []playCopy
		for _, ep := range eps {
			nextRowID++
			c = append(c, playCopy{RowID: nextRowID, EpisodeID: ep, StationID: 7, PlayID: id, AiredAt: at(90), MatchState: "unmatched"})
		}
		if mutate != nil {
			mutate(c)
		}
		return c
	}
	snap := &snapshot{Episodes: episodes, Plays: [][]playCopy{
		// Episodes 2 and 5 both start at 60 and both list it: the clock ties,
		// the lower episode id stays.
		play("tie", []uint{2, 5}, nil),
		// KEXP keeps episode 1's copy; the two removed copies carry the same
		// artist with different match states and differ in is_new from it.
		play("companions", []uint{1, 2, 3}, func(c []playCopy) {
			c[1].ArtistID, c[1].MatchState = uptr(9), "matched"
			c[2].ArtistID, c[2].MatchState = uptr(9), "manual"
			c[2].IsNew = true
		}),
	}}
	answers := map[uint]episodeAnswer{1: answered("companions"), 2: answered("tie"), 3: answered(), 5: answered("tie")}
	plan := buildPlan(snap, answers, fetchStats{}, "db", realKEXPSource, planNow)

	s := plan.Summary
	assert.Equal(t, 1, s.PlaysByTieBreak)
	assert.Equal(t, map[string]int{causeSeveralHoldersReturned: 1}, s.ClockCauses)
	assert.Equal(t, 1, s.PlaysByFiling)
	assert.Equal(t, map[string]int{"match_state": 1}, s.LinkCompanionsDiffer)
	assert.Equal(t, map[string]int{reportColumnIsNew: 1}, s.ReportOnlyDiffer)
	assertPrintedBreakdownsAddUp(t, s)

	var out bytes.Buffer
	printSummary(&out, s)
	assert.Contains(t, out.String(), "Decided by the lower episode id (same start): 1")
}
