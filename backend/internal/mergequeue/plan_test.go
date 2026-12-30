package mergequeue

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// candidate builds an open pull request whose commits are its own number and
// everything that the named others hold.
func candidate(open map[int]*Candidate, n int, on ...int) *Candidate {
	c := &Candidate{PR: PR{Number: n, Head: fmt.Sprintf("h%d", n), Mark: &Mark{}, MarkedAt: time.Unix(int64(n), 0)},
		Change: Change{Commits: map[string]bool{fmt.Sprintf("h%d", n): true}}}
	for _, other := range on {
		for commit := range open[other].Commits {
			c.Commits[commit] = true
		}
		c.Stamps = append(c.Stamps, open[other].Stamps...)
	}
	c.Named = map[string]bool{c.Head: true}
	open[n] = c
	return c
}

func plan(open map[int]*Candidate, elsewhere map[int]string) Plan {
	var all []Candidate
	for _, c := range open {
		all = append(all, *c)
	}
	return MakePlan(all, elsewhere, "20260101000000")
}

// stack is ten pull requests that were open together: 2690, 2691 and 2708
// stand on 2687, 2694 on 2692, 2709 on both lines, and 2720 on 2709. 2728
// names 2692.
func stack() map[int]*Candidate {
	open := map[int]*Candidate{}
	candidate(open, 2687)
	candidate(open, 2690, 2687)
	candidate(open, 2691, 2690)
	candidate(open, 2708, 2691)
	candidate(open, 2692).Stamps = []string{"20261227000000"}
	candidate(open, 2694, 2692)
	candidate(open, 2709, 2691, 2694)
	candidate(open, 2720, 2709)
	candidate(open, 2726)
	candidate(open, 2728).Mark.After = []int{2692}
	return open
}

func TestPlan_Stack(t *testing.T) {
	got := plan(stack(), nil)
	want := []int{2687, 2690, 2691, 2692, 2694, 2708, 2709, 2720, 2726, 2728}
	if !slices.Equal(got.Batch, want) || len(got.Waits) != 0 {
		t.Errorf("batch %v, want %v; waits %v", got.Batch, want, got.Waits)
	}

	open := stack()
	open[2692].Mark = nil
	got = plan(open, nil)
	if want := []int{2687, 2690, 2691, 2708, 2726}; !slices.Equal(got.Batch, want) {
		t.Errorf("batch %v, want %v", got.Batch, want)
	}
	for n, why := range map[int]string{
		2694: "it carries commits of #2692, which is not marked ready", 2709: "it carries commits of #2692, which is not marked ready",
		2720: "it carries commits of #2692, which is not marked ready", 2728: "it must follow #2692, which is not marked ready",
	} {
		if got.Waits[n] != (Obstacle{Text: why}) {
			t.Errorf("#%d: %+v, want %q", n, got.Waits[n], why)
		}
	}
}

func TestPlan_ParentThatMovedOn(t *testing.T) {
	open := map[int]*Candidate{}
	candidate(open, 11)
	candidate(open, 12, 11)
	candidate(open, 13, 11)
	open[11].Commits["fix"], open[11].Head = true, "fix"
	open[11].Mark = nil
	got := plan(open, nil)
	if len(got.Batch) != 0 || got.Waits[12].Passes || !strings.Contains(got.Waits[13].Text, "commits of #11,") {
		t.Errorf("batch %v, waits %v", got.Batch, got.Waits)
	}
	// Neither child holds the parent, nor the other child.
	open[11].Mark, open[12].Mark = &Mark{}, nil
	if got := plan(open, nil); !slices.Equal(got.Batch, []int{11, 13}) {
		t.Errorf("batch %v, waits %v", got.Batch, got.Waits)
	}
}

// A pull request opened after its child is still the parent.
func TestPlan_SharedWithALaterOne(t *testing.T) {
	stacked := func() map[int]*Candidate {
		open := map[int]*Candidate{}
		parent := candidate(open, 15)
		candidate(open, 12, 15)
		parent.Commits["fix"], parent.Head, parent.Mark = true, "fix", nil
		return open
	}
	open := stacked()
	got := plan(open, nil)
	if len(got.Batch) != 0 || !strings.Contains(got.Waits[12].Text, "it shares commits with the later #15") || len(got.Notices) != 1 {
		t.Errorf("batch %v, waits %v, notices %v", got.Batch, got.Waits, got.Notices)
	}
	open[12].Mark.Before = []int{15}
	if got := plan(open, nil); !slices.Equal(got.Batch, []int{12}) {
		t.Errorf("its mark says that it is the parent: %v", got.Waits)
	}
	open = stacked()
	open[12].Named["h15"] = true
	if got := plan(open, nil); len(got.Batch) != 0 {
		t.Errorf("the shared commit is named after both: %v", got.Batch)
	}
	open = stacked()
	open[12].Named["h15"] = true
	delete(open[15].Named, "h15")
	if got := plan(open, nil); !slices.Equal(got.Batch, []int{12}) {
		t.Errorf("the shared commit is named after it: %v", got.Waits)
	}
	open = stacked()
	open[15].Mark = &Mark{}
	if got := plan(open, nil); !slices.Equal(got.Batch, []int{12, 15}) {
		t.Errorf("both are ready: %v", got.Waits)
	}
	open = stacked()
	open[15].Mark = &Mark{After: []int{20}}
	candidate(open, 20).Mark = nil
	if got := plan(open, nil); len(got.Batch) != 0 {
		t.Errorf("the later one waits for another: %v", got.Batch)
	}
	open = stacked()
	open[15].Mark, open[15].Stamps = &Mark{}, []string{"20260303000000"}
	older := candidate(open, 13)
	older.Stamps, older.Own = []string{"20260202000000"}, &Obstacle{Text: "waiting for checks", Passes: true}
	got = plan(open, nil)
	if len(got.Batch) != 0 || !got.Waits[12].Passes || len(got.Notices) != 0 {
		t.Errorf("the later one waits for an older migration: %v, %+v, %v", got.Batch, got.Waits, got.Notices)
	}
	open = stacked()
	open[15].Fork = true
	if got := plan(open, nil); !slices.Equal(got.Batch, []int{12}) {
		t.Errorf("the later one is from a fork: %v", got.Waits)
	}
}

func TestPlan_Migrations(t *testing.T) {
	open := map[int]*Candidate{}
	candidate(open, 11).Stamps = []string{"20260303000000"}
	candidate(open, 12)
	candidate(open, 13).Stamps = []string{"20260202000000"}
	if got := plan(open, nil); !slices.Equal(got.Batch, []int{12, 13, 11}) {
		t.Errorf("batch %v", got.Batch)
	}
	open[13].Own = &Obstacle{Text: "checks", Passes: true}
	got := plan(open, nil)
	if !slices.Equal(got.Batch, []int{12}) || !strings.Contains(got.Waits[11].Text, "#13 goes first and still waits: checks") {
		t.Errorf("behind one that only waits for checks: batch %v, waits %v", got.Batch, got.Waits)
	}
	for name, change := range map[string]func(){
		"not marked": func() { open[13].Mark, open[13].Own = nil, nil },
		"stuck":      func() { open[13].Mark, open[13].Own = &Mark{}, &Obstacle{Text: "failed"} },
	} {
		change()
		if got := plan(open, nil); !slices.Equal(got.Batch, []int{11, 12}) || len(got.Behind) != 1 || !strings.HasPrefix(got.Behind[0], "#13 has migration 20260202000000") {
			t.Errorf("%s: batch %v, behind %q", name, got.Batch, got.Behind)
		}
	}
	// A dependency wins over the timestamps.
	open[13].Mark, open[13].Own = &Mark{After: []int{11}}, nil
	if got := plan(open, nil); !slices.Equal(got.Batch, []int{11, 12, 13}) {
		t.Errorf("batch %v", got.Batch)
	}
	open[13].Stamps = []string{"20260101000000"}
	if got := plan(open, nil); len(got.Faults) != 1 || got.Faults[0].PR != 13 || !slices.Equal(got.Batch, []int{11, 12}) {
		t.Errorf("faults %v, batch %v", got.Faults, got.Batch)
	}
}

func TestPlan_NamedDependencies(t *testing.T) {
	for name, tc := range map[string]struct {
		state   string
		merges  bool
		notices int
	}{"merged": {"MERGED", true, 0}, "merged elsewhere": {mergedElsewhere, false, 1}, "closed": {"CLOSED", false, 1}, "gone": {"", false, 1}} {
		t.Run(name, func(t *testing.T) {
			open := map[int]*Candidate{}
			candidate(open, 11).Mark.After = []int{5}
			elsewhere := map[int]string{}
			if tc.state != "" {
				elsewhere[5] = tc.state
			}
			got := plan(open, elsewhere)
			if (len(got.Batch) == 1) != tc.merges || len(got.Notices) != tc.notices {
				t.Errorf("%+v", got)
			}
		})
	}
}

func TestPlan_Cycle(t *testing.T) {
	open := map[int]*Candidate{}
	candidate(open, 11).Mark.After = []int{13}
	candidate(open, 12).Mark.After = []int{11}
	candidate(open, 13).Mark.After = []int{12}
	candidate(open, 14).Mark.After = []int{13}
	candidate(open, 15)
	got := plan(open, nil)
	if !slices.Equal(got.Batch, []int{15}) || len(got.Waits) != 4 {
		t.Errorf("batch %v, waits %v", got.Batch, got.Waits)
	}
	if len(got.Notices) != 1 || !strings.Contains(got.Notices[0].Text, "#11 -> #13 -> #12 -> #11") {
		t.Errorf("notices %v", got.Notices)
	}
}

func TestPlan_Alone(t *testing.T) {
	open := map[int]*Candidate{}
	candidate(open, 11)
	candidate(open, 12).Mark.Alone = true
	candidate(open, 13, 12)
	candidate(open, 14)
	if got := plan(open, nil); !slices.Equal(got.Batch, []int{11, 14}) || len(got.Order) != 4 {
		t.Errorf("batch %v of %v", got.Batch, got.Order)
	}
	delete(open, 11)
	if got := plan(open, nil); !slices.Equal(got.Batch, []int{12}) {
		t.Errorf("batch %v", got.Batch)
	}
}

func TestMark_Description(t *testing.T) {
	for text, m := range map[string]Mark{
		"ready": {}, "ready, alone": {Alone: true}, "ready, after #5 #7": {After: []int{5, 7}}, "ready, alone, after #5": {Alone: true, After: []int{5}}, "ready, before #6": {Before: []int{6}}, "ready, after #5, before #6 #7": {After: []int{5}, Before: []int{6, 7}},
	} {
		got, err := m.Description()
		back, ok := ParseMark(got)
		if err != nil || got != text || !ok || back.Alone != m.Alone || !slices.Equal(back.After, m.After) || !slices.Equal(back.Before, m.Before) {
			t.Errorf("%+v is %q, read back as %+v; %v", m, got, back, err)
		}
	}
	for _, text := range []string{"", "Ready", "ready ", "ready\n", "not ready: x", "ready, after", "ready, after #0", "ready, after 5", "ready, after #5; alone", "ready, after #5 #x"} {
		if _, ok := ParseMark(text); ok {
			t.Errorf("%q counts as a mark", text)
		}
	}
	long := Mark{}
	for n := range 30 {
		long.After = append(long.After, 1000+n)
	}
	if text, err := long.Description(); err == nil {
		t.Errorf("a description of %d characters was accepted", len(text))
	}
	if got := notReadyDescription(strings.Repeat("é", 200)); len([]rune(got)) != maxDescription {
		t.Errorf("%d characters", len([]rune(got)))
	}
}
