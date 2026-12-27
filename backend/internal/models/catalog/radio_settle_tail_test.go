package catalog

import (
	"fmt"
	"testing"
	"time"
)

// The settle tail: a post-air fetch that returns plays settles 'complete' only at or
// after ends_at + RadioPlaylistSettleTail. These tests drive the settle -> plan round
// trip the way the sweeps do: settle a fetch, write the row it implies, then ask the
// predicate about that row at a later sweep.

const hourlySweep = time.Hour // DefaultBackfillInterval

// rowAfterFetch is the row recordPlaylistOutcome writes for one fetch at now: the
// settled state and attempts, a play count once the fetch returned plays, and the
// retry memo when the settle asks for it.
func rowAfterFetch(f PlaylistFetchFacts, hasPlays bool, now time.Time) PlaylistFetchFacts {
	state, attempts, stampRetryMemo := SettlePlaylistStateAfterFetch(f, hasPlays, now)
	f.PlaylistState = state
	f.Attempts = attempts
	if hasPlays && f.PlayCount == 0 {
		f.PlayCount = 3
	}
	if stampRetryMemo {
		at := now
		f.LastBackfillAttemptAt = &at
	}
	return f
}

func TestFetchInsideSettleTailWithPlaysLeavesThePlaylistOpen(t *testing.T) {
	fetchAt := epEnd.Add(time.Minute)
	facts := windowedFacts(RadioPlaylistStatePending, 2)

	state, attempts, stampRetryMemo := SettlePlaylistStateAfterFetch(facts, true, fetchAt)
	if state != RadioPlaylistStatePartial {
		t.Errorf("state = %q, want partial: a fetch inside the tail is not the final playlist", state)
	}
	if attempts != 2 {
		t.Errorf("attempts = %d, want 2: a fetch that returned plays burns no attempt", attempts)
	}
	if stampRetryMemo {
		t.Error("stampRetryMemo = true: a memo would hold the final fetch a full cooldown past the tail")
	}

	row := rowAfterFetch(facts, true, fetchAt)
	tailEnd := epEnd.Add(RadioPlaylistSettleTail)

	// Inside the tail the episode waits: no fetch, and it is not terminal.
	for _, at := range []time.Time{fetchAt, epEnd.Add(20 * time.Minute), tailEnd.Add(-time.Nanosecond)} {
		if plan := PlanPlaylistFetch(row, at); plan != (PlaylistFetchPlan{}) {
			t.Errorf("at %s (inside the tail) plan = %+v, want a wait", at.Sub(epEnd), plan)
		}
	}
	// From the tail's end it is eligible, so the first sweep at or after it fetches.
	for _, at := range []time.Time{tailEnd, fetchAt.Add(hourlySweep)} {
		if plan := PlanPlaylistFetch(row, at); !plan.Fetch {
			t.Errorf("at %s (past the tail) plan = %+v, want a fetch", at.Sub(epEnd), plan)
		}
	}

	// That final fetch settles it, and nothing fetches it again.
	final := rowAfterFetch(row, true, fetchAt.Add(hourlySweep))
	if final.PlaylistState != RadioPlaylistStateComplete || final.Attempts != 2 {
		t.Errorf("after the final fetch = (%q, %d), want (complete, 2)", final.PlaylistState, final.Attempts)
	}
	if plan := PlanPlaylistFetch(final, fetchAt.Add(2*hourlySweep)); plan.Fetch {
		t.Errorf("a complete playlist was planned for another fetch: %+v", plan)
	}
}

func TestFetchAtOrPastSettleTailWithPlaysSettlesComplete(t *testing.T) {
	for _, at := range []time.Time{epEnd.Add(RadioPlaylistSettleTail), epEnd.Add(RadioPlaylistSettleTail + time.Minute)} {
		for _, prior := range []string{RadioPlaylistStatePending, RadioPlaylistStatePartial} {
			t.Run(fmt.Sprintf("%s/%s", at.Sub(epEnd), prior), func(t *testing.T) {
				state, attempts, stampRetryMemo := SettlePlaylistStateAfterFetch(windowedFacts(prior, 1), true, at)
				if state != RadioPlaylistStateComplete || attempts != 1 || !stampRetryMemo {
					t.Errorf("= (%q, %d, memo %v), want (complete, 1, memo true)", state, attempts, stampRetryMemo)
				}
			})
		}
	}
}

// An episode with no ends_at has no tail: its rules are the ones that held before
// the tail existed. One row per kind pins that.
func TestEpisodesWithoutAnEndHaveNoSettleTail(t *testing.T) {
	airDate := time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC)
	startOnly := PlaylistFetchFacts{StartsAt: tp(epStart), AirDate: airDate, PlaylistState: RadioPlaylistStatePending}
	windowless := PlaylistFetchFacts{AirDate: airDate, PlaylistState: RadioPlaylistStatePending}

	cases := []struct {
		name  string
		facts PlaylistFetchFacts
		now   time.Time
	}{
		{"start only (NTS), one minute after start", startOnly, epStart.Add(time.Minute)},
		{"windowless (WFMU), any time", windowless, epDuring},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, attempts, stampRetryMemo := SettlePlaylistStateAfterFetch(tc.facts, true, tc.now)
			if state != RadioPlaylistStateComplete || attempts != 0 || !stampRetryMemo {
				t.Errorf("fetch with plays = (%q, %d, memo %v), want (complete, 0, memo true)", state, attempts, stampRetryMemo)
			}

			partial := tc.facts
			partial.PlaylistState = RadioPlaylistStatePartial
			partial.PlayCount = 4
			if plan := PlanPlaylistFetch(partial, tc.now); !plan.Fetch {
				t.Errorf("partial row plan = %+v, want a fetch: nothing holds an episode with no end", plan)
			}

			if got, _ := RederivePlaylistState(withPlays(withState(tc.facts, RadioPlaylistStateComplete), 4), tc.now); got != RadioPlaylistStateComplete {
				t.Errorf("re-derived complete row = %q, want complete", got)
			}
		})
	}
}

// A fetch inside the tail that returns nothing is a failed post-air attempt, exactly
// as it is outside the tail: it burns an attempt, stamps the memo, and the cooldown
// then holds the episode past the tail's end.
func TestEmptyFetchInsideSettleTailIsAFailedAttempt(t *testing.T) {
	fetchAt := epEnd.Add(time.Minute)
	cases := []struct {
		name      string
		facts     PlaylistFetchFacts
		wantState string
	}{
		{"no plays yet", windowedFacts(RadioPlaylistStatePending, 0), RadioPlaylistStatePending},
		{"plays from the live refresh", withPlays(windowedFacts(RadioPlaylistStatePartial, 0), 5), RadioPlaylistStatePartial},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, attempts, stampRetryMemo := SettlePlaylistStateAfterFetch(tc.facts, false, fetchAt)
			if state != tc.wantState || attempts != 1 || !stampRetryMemo {
				t.Errorf("= (%q, %d, memo %v), want (%q, 1, memo true)", state, attempts, stampRetryMemo, tc.wantState)
			}
			row := rowAfterFetch(tc.facts, false, fetchAt)
			if plan := PlanPlaylistFetch(row, epEnd.Add(RadioPlaylistSettleTail)); plan.Fetch {
				t.Errorf("at the tail's end plan = %+v, want the cooldown to hold it", plan)
			}
			if plan := PlanPlaylistFetch(row, fetchAt.Add(RadioPlaylistRetryCooldown)); !plan.Fetch {
				t.Errorf("one cooldown later plan = %+v, want a fetch", plan)
			}
		})
	}
}

// The two state writers agree across the tail boundary: the row
// SettlePlaylistStateAfterFetch writes is one RederivePlaylistState leaves as it is,
// and for an episode that already has plays an empty fetch settles to the label
// RederivePlaylistState gives the row before it.
func TestStateWritersAgreeAcrossTheSettleTail(t *testing.T) {
	rows := []struct {
		name  string
		facts PlaylistFetchFacts
	}{
		{"pending, no plays", windowedFacts(RadioPlaylistStatePending, 0)},
		{"partial with plays", withPlays(windowedFacts(RadioPlaylistStatePartial, 1), 5)},
		{"complete with plays", withPlays(windowedFacts(RadioPlaylistStateComplete, 1), 5)},
		{"start only, partial with plays", withPlays(PlaylistFetchFacts{StartsAt: tp(epStart), PlaylistState: RadioPlaylistStatePartial}, 5)},
	}
	instants := []struct {
		name string
		at   time.Time
	}{
		{"ends_at + 1m", epEnd.Add(time.Minute)},
		{"one ns before the tail ends", epEnd.Add(RadioPlaylistSettleTail - time.Nanosecond)},
		{"the tail's end", epEnd.Add(RadioPlaylistSettleTail)},
		{"one minute past the tail", epEnd.Add(RadioPlaylistSettleTail + time.Minute)},
	}

	for _, row := range rows {
		for _, in := range instants {
			for _, hasPlays := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%s/plays=%v", row.name, in.name, hasPlays), func(t *testing.T) {
					written := rowAfterFetch(row.facts, hasPlays, in.at)
					state, attempts := RederivePlaylistState(written, in.at)
					if state != written.PlaylistState || attempts != written.Attempts {
						t.Errorf("settle wrote (%q, %d); re-derive turns it into (%q, %d)",
							written.PlaylistState, written.Attempts, state, attempts)
					}
				})
			}
			if row.facts.PlayCount > 0 {
				t.Run(fmt.Sprintf("%s/%s/empty fetch keeps the re-derived label", row.name, in.name), func(t *testing.T) {
					insideTail := row.facts.EndsAt != nil && in.at.Before(row.facts.EndsAt.Add(RadioPlaylistSettleTail))
					if row.facts.PlaylistState == RadioPlaylistStateComplete && !insideTail {
						return // a final playlist is never fetched, so there is no empty fetch to compare
					}
					rederived, _ := RederivePlaylistState(row.facts, in.at)
					settled, _, _ := SettlePlaylistStateAfterFetch(row.facts, false, in.at)
					if settled != rederived {
						t.Errorf("empty fetch settles %q; re-derive gives %q", settled, rederived)
					}
				})
			}
		}
	}
}

func withState(f PlaylistFetchFacts, state string) PlaylistFetchFacts {
	f.PlaylistState = state
	return f
}
