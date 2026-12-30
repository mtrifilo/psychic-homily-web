package mergequeue

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRun_MergesWhatIsReadyTogether(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12)
	w.pull(13, "f13.txt")
	w.pass()
	w.wantBatches([]int{11, 12})
	w.wantMerged(11, 12)
	w.wantOpen(13)
	if len(w.notices) != 0 {
		t.Errorf("notifications: %q", w.notices)
	}
}

func TestRun_WithNothingReadyIsQuietAndCheap(t *testing.T) {
	w := newWorld(t)
	w.pull(11, "f11.txt")
	w.hub(func(h *fakeHub) { h.Calls = nil })
	w.pass()
	w.hub(func(h *fakeHub) {
		if len(h.Calls) != 2 {
			t.Errorf("an idle run made %d calls to GitHub: %q", len(h.Calls), h.Calls)
		}
	})
	if _, err := os.Stat(w.q.logPath()); err == nil || w.out.Len() > 0 {
		t.Errorf("an idle run said something: %s", w.out)
	}
}

func TestRun_APushTakesTheMarkAway(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.pull(11, "again.txt")
	w.pass()
	w.wantBatches()
	w.mark(11, Mark{})
	w.pass()
	w.wantMerged(11)
}

func TestRun_WaitsForChecks(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.edit(11, func(p *fakePR) { p.Checks = []Check{{"Lint", "pending", "QUEUED"}} })
	w.pass()
	w.wantBatches()
	w.edit(11, func(p *fakePR) { p.Checks = passing() })
	w.pass()
	w.wantMerged(11)
}

func TestRun_StacksGoInWhole(t *testing.T) {
	w := twoStacks(t)
	w.pass()
	w.wantBatches([]int{87, 90, 91, 108, 126})
	w.mark(92, Mark{})
	w.pass()
	w.wantBatches([]int{87, 90, 91, 108, 126}, []int{92, 94, 109, 120, 128})
	w.wantMerged(87, 90, 91, 92, 94, 108, 109, 120, 126, 128)
}

// merge-batch.sh must see it the same way.
func TestRun_AForkHoldsNothingUp(t *testing.T) {
	w := newWorld(t)
	w.pull(9, "f9.txt")
	w.edit(9, func(p *fakePR) { p.Fork = true })
	w.pull(11, "f11.txt", 9)
	w.mark(11, Mark{})
	// Nor does it get the mark of a commit that it shares.
	w.pull(10, "f10.txt")
	head := w.pr(11).Head
	w.edit(10, func(p *fakePR) { p.Fork, p.Head = true, head })
	w.pass()
	w.wantBatches([]int{11})
	w.wantMerged(11)
}

func TestRun_CountsOnlyTheOwnersMark(t *testing.T) {
	w := newWorld(t)
	w.pull(11, "f11.txt")
	head := w.pr(11).Head
	w.hub(func(h *fakeHub) { h.mark(head, "ready", "github-actions[bot]") })
	w.pass()
	w.wantBatches()
}

func TestRun_TheSwitch(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	if err := w.q.SetHold(t.Context(), "release", "promote"); err != nil {
		t.Fatal(err)
	}
	w.pass()
	w.wantUntouched()
	if got := w.status(); !strings.Contains(got, "set by release: promote") {
		t.Error(got)
	}
	// Forgotten: a person hears of it once.
	later := w.q.now().Add(4 * time.Hour)
	w.q.now = func() time.Time { return later }
	w.pass()
	w.pass()
	if len(w.notices) != 1 || !strings.Contains(w.notices[0], "1 ready pull request(s) wait") {
		t.Errorf("notifications: %q", w.notices)
	}
	if err := w.q.Resume("release"); err != nil {
		t.Fatal(err)
	}
	w.pass()
	w.wantMerged(11)
}

func TestRun_AnUnreadableSwitchCountsAsOn(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	if err := os.MkdirAll(w.q.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.q.hold.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.pass()
	w.wantUntouched()
}

// What happens while the batch's checks run must stop it.
func TestRun_StopsABatchThatIsRunning(t *testing.T) {
	for name, tc := range map[string]struct{ event, why string }{
		"the switch goes on": {"hold 0", "the stop switch is on"},
		"a mark goes away":   {"unmark 12", "#12 is not marked ready any more"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.simple(11, 12)
			w.hub(func(h *fakeHub) { h.AtPoll, h.Pending = tc.event, true })
			w.pass()
			w.wantBatches([]int{11, 12})
			w.wantUntouched()
			if !strings.Contains(w.out.String(), tc.why) {
				t.Errorf("it does not say why:\n%s", w.out)
			}
			if h := w.pr(11).History; !slices.Equal(h, []string{"ready"}) || len(w.notices) != 0 {
				t.Errorf("someone was blamed: %q, %q", h, w.notices)
			}
		})
	}
}

func TestRun_RedMainStopsAndIsToldOnce(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	green := fakeRun{ID: 90, Status: "completed", Conclusion: "success", Commit: "c0"}
	w.mainRuns(fakeRun{ID: 93, Status: "in_progress"}, fakeRun{ID: 92, Status: "completed", Conclusion: "cancelled"},
		fakeRun{ID: 91, Status: "completed", Conclusion: "failure", Commit: "c1"}, green)
	w.pass()
	w.pass()
	w.wantUntouched()
	if len(w.notices) != 1 || !strings.Contains(w.notices[0], "CI run 91 ended as failure") {
		t.Errorf("notifications: %q", w.notices)
	}
	w.mainRuns(fakeRun{ID: 94, Status: "completed", Conclusion: "failure", Commit: "c2"}, green)
	w.pass()
	if len(w.notices) != 2 {
		t.Errorf("another red commit gave notifications: %q", w.notices)
	}
	w.mainRuns(fakeRun{ID: 95, Status: "in_progress"}, fakeRun{ID: 94, Status: "completed", Conclusion: "cancelled"}, green)
	w.pass()
	w.wantMerged(11)
}

// The fix goes in by hand while an older run, without it, is still going. That
// run ends red too, before the fix's own run or after it.
func TestRun_AnOlderRedRunIsNotTheFixs(t *testing.T) {
	ended := func(id int64, conclusion, commit string) fakeRun {
		return fakeRun{ID: id, Status: "completed", Conclusion: conclusion, Commit: commit, Started: true}
	}
	red, older, fix := ended(91, "failure", "c1"), ended(92, "failure", "c2"), ended(93, "success", "c3")
	going := func(r fakeRun) fakeRun { return fakeRun{ID: r.ID, Status: "in_progress", Commit: r.Commit} }
	for name, tc := range map[string]struct {
		next    fakeRun // the older run, when the fix's own has or has not ended
		fix     fakeRun
		merges  bool
		notices int
	}{
		"before the fix's run": {older, going(fix), false, 2},
		"after the fix's run":  {going(older), fix, true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.simple(11, 12)
			w.mainRuns(going(older), red)
			w.pass()
			w.wantUntouched()
			if out, err := w.script("--fixes-main", "12@"+w.pr(12).Head); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			w.wantMerged(12)
			w.mainRuns(going(fix), going(older), red)
			w.pass()
			w.wantOpen(11)
			w.mainRuns(tc.fix, tc.next, red)
			w.pass()
			if tc.merges {
				w.wantMerged(11)
			} else {
				w.wantOpen(11)
			}
			w.simple(13)
			w.mainRuns(fix, older, red)
			w.pass()
			w.wantMerged(11, 13)
			if len(w.notices) != tc.notices {
				t.Errorf("notifications: %q", w.notices)
			}
			for _, text := range w.notices {
				if strings.Contains(text, "#12") || !strings.Contains(text, "a newer commit is still being tested") {
					t.Errorf("notification: %s", text)
				}
			}
			if marks := w.pr(12).History; len(marks) != 1 {
				t.Errorf("the fix was blamed: %q", marks)
			}
		})
	}
}

func TestRun_FindsTheOneAtFault(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12, 13, 14, 15, 16, 17, 18)
	w.hub(func(h *fakeHub) { h.Bad = [][]int{{15}} })
	w.pass()
	if got := w.pr(15).History; len(got) != 1 {
		t.Errorf("one failure alone took its mark: %q", got)
	}
	w.pass()
	w.wantBatches([]int{11, 12, 13, 14, 15, 16, 17, 18}, []int{11, 12, 13, 14}, []int{15, 16}, []int{15}, []int{15}, []int{16, 17, 18})
	w.wantMerged(11, 12, 13, 14, 16, 17, 18)
	w.wantOpen(15)
	bad := w.pr(15)
	if len(bad.History) != 2 || !strings.HasPrefix(bad.History[1], "not ready: checks failed on main with only this added (batch #9005: Lint)") {
		t.Errorf("its marks: %q", bad.History)
	}
	if len(bad.Said) != 1 || !strings.Contains(bad.Said[0], "batch #9005: Lint") || !strings.Contains(bad.Said[0], "ready 15 --head <reviewed sha>`") {
		t.Errorf("the comments on it: %q", bad.Said)
	}
	if len(w.notices) != 1 {
		t.Errorf("notifications: %q", w.notices)
	}
	w.pass()
	if got := len(w.batches()); got != 6 {
		t.Errorf("the next run started batch %d", got)
	}
}

func TestRun_FindsACombination(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12, 13, 14)
	w.hub(func(h *fakeHub) { h.Bad = [][]int{{11, 13}} })
	w.pass()
	w.pass()
	w.wantBatches([]int{11, 12, 13, 14}, []int{11, 12}, []int{13}, []int{13}, []int{14})
	w.wantMerged(11, 12, 14)
	w.wantOpen(13)
	if said := w.pr(13).Said; len(said) != 1 || !strings.Contains(said[0], "had #11 #12 from the same batch") {
		t.Errorf("the comments on it: %q", said)
	}
}

func TestRun_OneAloneIsTriedAgainByTheNextRun(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.hub(func(h *fakeHub) { h.Bad = [][]int{{11}} })
	w.pass()
	w.wantBatches([]int{11})
	if len(w.pr(11).History) != 1 {
		t.Error("it lost its mark after one failure")
	}
	w.pass()
	w.wantBatches([]int{11}, []int{11})
	if len(w.pr(11).History) != 2 {
		t.Error("it kept its mark after two failures")
	}
	// Marked again, it starts afresh.
	w.hub(func(h *fakeHub) { h.Bad = nil })
	w.mark(11, Mark{})
	w.pass()
	w.wantMerged(11)
}

// A check that fails once, also right after a batch failed, costs no mark.
func TestRun_AFlakeBlamesNobody(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12)
	w.hub(func(h *fakeHub) { h.Bad = [][]int{{11}} })
	w.pass()
	w.wantBatches([]int{11, 12}, []int{11})
	w.hub(func(h *fakeHub) { h.Bad = nil })
	w.pass()
	w.pass()
	w.wantMerged(11, 12)
	if a, b := w.pr(11), w.pr(12); len(a.History)+len(b.History) != 2 || len(a.Said)+len(b.Said) != 0 {
		t.Errorf("marks %q %q, comments %q %q", a.History, b.History, a.Said, b.Said)
	}
}

// The child still carries the old copy of a commit that its parent brought to
// main after a rebase, with a migration in it.
func TestRun_TheParentWasRebasedAndMerged(t *testing.T) {
	w := newWorld(t)
	w.pull(11, migrationsPath+"/20260202000000_new.up.sql")
	w.pull(12, "f12.txt", 11)
	w.run("checkout", "-q", branch(11))
	w.run("commit", "-q", "--amend", "-m", "PSY-11: rebased")
	w.publish(11)
	w.mark(11, Mark{})
	w.pass()
	w.wantMerged(11)
	w.mark(12, Mark{})
	w.pass()
	w.wantMerged(12)
	if got := w.pr(12); len(got.History) != 1 {
		t.Errorf("marks %q", got.History)
	}
}

func TestRun_ALeftoverBatchBlocksNobody(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.pull(40, "f40.txt", 11)
	w.edit(40, func(p *fakePR) { p.Branch = "batch/20261228-100000" })
	w.run("checkout", "-q", branch(11))
	w.write("more.txt", "more\n")
	w.run("add", "-A")
	w.run("commit", "-q", "--amend", "-m", "WIP")
	w.publish(11)
	w.mark(11, Mark{})
	if got := w.status(); !strings.Contains(got, "goes in next:\n  #11") {
		t.Error(got)
	}
}

// When every check is broken, one pull request at most loses its mark, and the
// others go in once the checks work again.
func TestRun_BrokenChecksDoNotEmptyTheQueue(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12, 13)
	w.hub(func(h *fakeHub) { h.Bad = [][]int{{11}, {12}, {13}} })
	for range 6 {
		w.pass()
	}
	tried := len(w.batches())
	w.pass()
	if got := len(w.batches()); got != tried {
		t.Errorf("it goes on trying: %v", w.batches())
	}
	if !slices.ContainsFunc(w.notices, func(n string) bool { return strings.Contains(n, "the checks themselves may be broken") }) {
		t.Errorf("notifications: %q", w.notices)
	}
	w.hub(func(h *fakeHub) { h.Bad = nil })
	w.hours(2)
	w.wantMerged(12, 13)
	if a, b, c := len(w.pr(11).History), len(w.pr(12).History), len(w.pr(13).History); a != 2 || b != 1 || c != 1 {
		t.Errorf("marks were set %d, %d and %d times", a, b, c)
	}
}

// The second one that is really bad loses its mark too, after a merge.
func TestRun_TwoAtFault(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12, 13)
	w.hub(func(h *fakeHub) { h.Bad = [][]int{{11}, {12}} })
	for range 6 {
		w.pass()
	}
	w.wantMerged(13)
	if a, b := len(w.pr(11).History), len(w.pr(12).History); a != 2 || b != 2 {
		t.Errorf("marks were set %d and %d times\n%s", a, b, w.out)
	}
}

func TestRun_NobodyIsAtFault(t *testing.T) {
	for name, change := range map[string]func(h *fakeHub){
		"a cancelled check":         func(h *fakeHub) { h.Bad, h.FailWith = [][]int{{11}}, "CANCELLED" },
		"a check that timed out":    func(h *fakeHub) { h.Bad, h.FailWith = [][]int{{11}}, "TIMED_OUT" },
		"checks that do not finish": func(h *fakeHub) { h.Pending = true },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.simple(11, 12)
			w.hub(change)
			w.pass()
			w.wantBatches([]int{11, 12})
			w.wantUntouched()
			if len(w.pr(11).History) != 1 || len(w.notices) != 0 || !strings.Contains(w.out.String(), "no pull request is at fault") {
				t.Errorf("marks %q, notifications %q\n%s", w.pr(11).History, w.notices, w.out)
			}
		})
	}
}

func (w *world) hours(n int) {
	w.Helper()
	for range n {
		later := w.q.now().Add(time.Hour)
		w.q.now = func() time.Time { return later }
		w.pass()
	}
}

func TestRun_TheSameBatchIsNotTriedForEver(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.hub(func(h *fakeHub) { h.Bad, h.FailWith = [][]int{{11}}, "CANCELLED" })
	for range stallsInARow + 2 {
		w.pass()
	}
	if got := len(w.batches()); got != stallsInARow || len(w.notices) != 1 {
		t.Errorf("%d batches, notifications %q", got, w.notices)
	}
	w.hours(stallsInAll)
	if got := len(w.batches()); got != stallsInAll || len(w.notices) != 2 {
		t.Errorf("%d batches, notifications %q", got, w.notices)
	}
}

// One pull request on which the checks never end holds up nobody else, and
// keeps its mark.
func TestRun_OneThatHangsIsPassedOver(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12, 13)
	w.hub(func(h *fakeHub) { h.Bad, h.FailWith = [][]int{{11}}, "TIMED_OUT" })
	for range 6 {
		w.pass()
	}
	all, one := []int{11, 12, 13}, []int{11}
	w.wantBatches(all, all, all, one, one, []int{12, 13})
	w.wantMerged(12, 13)
	if len(w.notices) != 1 || !strings.Contains(w.notices[0], "#11 is put aside: its batch got no verdict, also alone: ") {
		t.Errorf("notifications %q", w.notices)
	}
	w.simple(14)
	for range 6 {
		w.pass()
	}
	w.wantMerged(14)
	tried := len(w.batches())
	w.hours(3)
	if got := len(w.batches()); got != tried {
		t.Errorf("it goes on trying: %v", w.batches())
	}
	if got := w.status(); !strings.Contains(got, "#11 it is put aside: its batch got no verdict, also alone: ") {
		t.Error(got)
	}
	if len(w.notices) != 2 || !strings.Contains(w.notices[1], "It stays out until") || len(w.pr(11).History) != 1 {
		t.Errorf("notifications %q, marks %q", w.notices, w.pr(11).History)
	}
}

// What the queue gave up on must not hold up what is marked later.
func TestRun_GivenUpHoldsNothingUp(t *testing.T) {
	for name, mark := range map[string]Mark{"alone": {Alone: true}, "with one that needs it": {}} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.pull(11, "f11.txt")
			w.mark(11, mark)
			w.pull(12, "f12.txt", 11)
			w.mark(12, Mark{})
			w.hub(func(h *fakeHub) { h.Bad, h.FailWith = [][]int{{11}}, "CANCELLED" })
			w.hours(stallsInAll + 6)
			tried := len(w.batches())
			w.pass()
			if got := len(w.batches()); got != tried {
				t.Errorf("it goes on trying: %v", w.batches())
			}
			w.simple(14)
			w.pass()
			w.wantMerged(14)
			if len(w.pr(11).History) != 1 {
				t.Errorf("marks %q", w.pr(11).History)
			}
		})
	}
}

// When the checks work again, everything goes in without a person.
func TestRun_AnOutageEnds(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12, 13)
	w.hub(func(h *fakeHub) { h.Bad, h.FailWith = [][]int{{11}, {12}, {13}}, "CANCELLED" })
	for range 8 {
		w.pass()
	}
	w.wantUntouched()
	w.hub(func(h *fakeHub) { h.Bad = nil })
	w.hours(2)
	w.wantMerged(11, 12, 13)
}

// Also one so long that the queue gave up on the batch it could still try.
func TestRun_ALongOutageEnds(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12)
	w.hub(func(h *fakeHub) { h.Bad, h.FailWith = [][]int{{11}, {12}}, "CANCELLED" })
	for range 6 {
		w.pass()
	}
	tried := len(w.batches())
	for range 2 {
		w.hours(1)
		w.pass()
	}
	if got := w.batches()[tried:]; !slices.ContainsFunc(got, func(b []int) bool { return slices.Contains(b, 11) }) {
		t.Errorf("the one put aside was not tried again: %v", w.batches())
	}
	if a, b := len(w.pr(11).History), len(w.pr(12).History); a != 1 || b != 1 {
		t.Errorf("marks were set %d and %d times", a, b)
	}
}

// A fault is delivered by the next run when GitHub does not take it.
func TestRun_AFaultIsNotLost(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.hub(func(h *fakeHub) { h.Bad = [][]int{{11}} })
	w.pass()
	w.hub(func(h *fakeHub) { h.LostMarks = 1 })
	if err := w.q.Run(t.Context()); err == nil {
		t.Error("a lost call is no error")
	}
	if got := w.pr(11); len(got.History) != 1 || len(got.Said) != 0 {
		t.Errorf("marks %q, comments %q", got.History, got.Said)
	}
	w.pass()
	w.wantBatches([]int{11}, []int{11})
	if got := w.pr(11); len(got.History) != 2 || len(got.Said) != 1 {
		t.Errorf("marks %q, comments %q", got.History, got.Said)
	}
}

// GitHub took the mark away, but its answer got lost.
func TestRun_AFaultWithALostAnswerIsStillTold(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.hub(func(h *fakeHub) { h.Bad = [][]int{{11}} })
	w.pass()
	w.hub(func(h *fakeHub) { h.LostAnswers = 1 })
	if err := w.q.Run(t.Context()); err == nil {
		t.Error("a lost call is no error")
	}
	w.pass()
	w.pass()
	if got := w.pr(11); len(got.History) != 2 || len(got.Said) != 1 || len(w.notices) != 1 {
		t.Errorf("marks %q, comments %q, notifications %q", got.History, got.Said, w.notices)
	}
}

func TestRun_ARedMainIsToldBehindTheSwitch(t *testing.T) {
	w := newWorld(t)
	if err := w.q.SetHold(t.Context(), "release", "promote"); err != nil {
		t.Fatal(err)
	}
	w.mainRuns(fakeRun{ID: 91, Status: "completed", Conclusion: "failure", Commit: w.start})
	w.pass()
	w.pass()
	if len(w.notices) != 1 || !strings.Contains(w.notices[0], "Nothing merges: main is red") {
		t.Errorf("notifications %q", w.notices)
	}
}

// The author can act while a batch runs. A fault counts for the mark it was
// found with, not for a later one.
func TestRun_AFaultIsNotForALaterMark(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.hub(func(h *fakeHub) { h.Bad = [][]int{{11}} })
	w.pass()
	w.hub(func(h *fakeHub) { h.LostMarks = 1 })
	if err := w.q.Run(t.Context()); err == nil {
		t.Error("a lost call is no error")
	}
	w.hub(func(h *fakeHub) { h.Bad = nil })
	w.pull(11, "again.txt")
	w.mark(11, Mark{})
	w.pass()
	w.wantMerged(11)
	if got := w.pr(11).Said; len(got) != 0 {
		t.Errorf("comments %q", got)
	}
}

func TestRun_ALostLookAtChecksKeepsTheSearch(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12, 13, 14)
	w.hub(func(h *fakeHub) { h.Bad, h.LostChecks = [][]int{{12}}, 0 })
	state, err := loadState(w.q.statePath())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{11, 12} {
		p, err := w.q.github.Pulls(t.Context(), []int{n})
		if err != nil {
			t.Fatal(err)
		}
		state.Suspects = append(state.Suspects, p[n].member())
	}
	if err := errors.Join(os.MkdirAll(w.q.dir, 0o700), state.save(w.q.statePath())); err != nil {
		t.Fatal(err)
	}
	w.hub(func(h *fakeHub) { h.LostChecks = 1 })
	if err := w.q.Run(t.Context()); err == nil {
		t.Error("checks that could not be read are no error")
	}
	w.wantBatches()
	w.pass()
	if got := w.batches(); len(got) == 0 || !slices.Equal(got[0], []int{11}) {
		t.Errorf("the search was dropped: %v", got)
	}
}

// Anyone can open a pull request on the batch's own commit, and what fails
// there shows as the batch's.
func TestRun_AStrangerOnTheBatchBlamesNobody(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	for range 3 {
		w.hub(func(h *fakeHub) { h.AtPoll, h.Bad = "stranger 99", [][]int{{11}} })
		w.pass()
	}
	if got := w.pr(11); len(got.History) != 1 || len(got.Said) != 0 {
		t.Errorf("marks %q, comments %q", got.History, got.Said)
	}
	if len(w.notices) == 0 || !strings.Contains(w.notices[0], "is the head of #99 from a fork") {
		t.Errorf("notifications %q", w.notices)
	}
}

// Nobody looks at a pull request after it was marked.
func TestRun_TellsWhatStopsAMarkedOne(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(p *fakePR)
		why    string
	}{
		"a check fails":    {func(p *fakePR) { p.Checks = []Check{{"Lint", "fail", "FAILURE"}} }, "failed checks: Lint"},
		"it is a draft":    {func(p *fakePR) { p.Draft = true }, "it is a draft"},
		"checks never end": {func(p *fakePR) { p.Checks = nil }, "still no result"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.simple(11)
			w.edit(11, tc.change)
			w.hours(4)
			w.wantBatches()
			if len(w.notices) != 1 || !strings.Contains(w.notices[0], "#11 is marked ready, but cannot go in: "+tc.why) {
				t.Errorf("notifications %q", w.notices)
			}
		})
	}
}

func TestRun_TellsWhatBlocksForLong(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.mainRuns(fakeRun{ID: 91, Status: "completed", Conclusion: "cancelled"})
	w.pass()
	if len(w.notices) != 0 {
		t.Errorf("at once: %q", w.notices)
	}
	w.hours(4)
	if len(w.notices) != 1 || !strings.Contains(w.notices[0], "main is untested") {
		t.Errorf("notifications %q", w.notices)
	}
	w.mainRuns(fakeRun{ID: 92, Status: "completed", Conclusion: "success", Commit: w.start})
	script, err := lock(w.q.mergeLock)
	if err != nil || script == nil {
		t.Fatal(script, err)
	}
	defer func() { _ = script.Close() }()
	w.hours(4)
	if len(w.notices) != 2 || !strings.Contains(w.notices[1], "holds the merge lock") {
		t.Errorf("notifications %q", w.notices)
	}
	if got := w.status(); !strings.Contains(got, "merge-batch.sh is running") {
		t.Error(got)
	}
}

// batchScript replaces what the script does after its dry run.
func (w *world) batchScript(lines string) {
	w.write("scripts/merge-batch.sh", "[ \"$1\" != --dry-run ] || exit 0\n"+lines)
}

func TestRun_FindsOutWhetherItMerged(t *testing.T) {
	for state, merged := range map[string]bool{"MERGED": true, "OPEN": false} {
		t.Run(state, func(t *testing.T) {
			w := newWorld(t)
			w.simple(11)
			w.batchScript("echo 'batch PR #12, waiting for its checks'\necho 'origin does not answer, so batch #12 may or may not have merged: look at it'\nexit 2\n")
			w.pass()
			if !strings.Contains(w.out.String(), "may or may not have merged") || strings.Contains(w.out.String(), "did not merge") {
				t.Error(w.out)
			}
			w.pull(12, "f12.txt")
			w.edit(12, func(p *fakePR) { p.State = state })
			w.edit(11, func(p *fakePR) { p.State = "MERGED" })
			w.pass()
			if got := strings.Contains(w.out.String(), "merged #11 as batch #12 after all"); got != merged || len(w.notices) != map[bool]int{true: 0, false: 1}[merged] {
				t.Errorf("notifications %q\n%s", w.notices, w.out)
			}
		})
	}
}

func TestRun_PassesWarningsOn(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.batchScript("echo 'batch PR #12, waiting for its checks'\necho 'MERGED batch #12 as abc123'\necho 'WARNING: main moved in the moment of the merge'\necho 'main checkout not updated: it has unsaved edits'\n")
	w.pass()
	if len(w.notices) != 2 || !strings.Contains(w.notices[0], "After batch #12: WARNING: main moved") || !strings.Contains(w.notices[1], "unsaved edits") {
		t.Errorf("notifications %q", w.notices)
	}
	if !strings.Contains(w.out.String(), "merged #11 as batch #12 abc123") {
		t.Error(w.out)
	}
	if got := w.file(w.q.batchLogPath()); strings.Count(got, "\n") != 4 {
		t.Errorf("the output of the batch: %q", got)
	}
}

// A run that waits for ever would keep its lock, and nothing would merge.
func TestPostWithin_Ends(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "osascript"), []byte("#!/bin/bash\nexec /bin/sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	begun := time.Now()
	if err := postWithin(200*time.Millisecond, "text"); err == nil || time.Since(begun) > 20*time.Second {
		t.Errorf("%v after %s", err, time.Since(begun))
	}
}

func TestRun_ANotificationIsPostedLater(t *testing.T) {
	w := newWorld(t)
	post := w.q.notify
	w.q.notify = func(string) error { return errors.New("no desktop") }
	w.mainRuns(fakeRun{ID: 91, Status: "completed", Conclusion: "failure", Commit: "c1"})
	w.pass()
	w.q.notify = post
	w.pass()
	w.pass()
	if len(w.notices) != 1 || !strings.Contains(w.notices[0], ": Nothing merges: main is red") {
		t.Errorf("notifications %q", w.notices)
	}
}

// A run can die and leave merge-batch.sh going.
func TestSwitch_WaitsForWhatADeadRunLeft(t *testing.T) {
	w := newWorld(t)
	state, err := loadState(w.q.statePath())
	if err != nil {
		t.Fatal(err)
	}
	state.Merging = []int{11}
	if err := errors.Join(os.MkdirAll(w.q.dir, 0o700), state.save(w.q.statePath())); err != nil {
		t.Fatal(err)
	}
	script, err := lock(w.q.mergeLock)
	if err != nil || script == nil {
		t.Fatal(script, err)
	}
	done := make(chan error)
	go func() { done <- w.q.SetHold(t.Context(), "release", "promote") }()
	select {
	case err := <-done:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := script.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// merge-batch.sh has the last word on what may go in. If it keeps leaving out
// what the plan has, a person hears of it.
func TestRun_LeftOutEveryTime(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.write("scripts/merge-batch.sh", "echo '#11 left out: it is odd'\nexit 1\n")
	for range skipsTold + 1 {
		w.pass()
	}
	w.wantBatches()
	if len(w.notices) != 1 || !strings.Contains(w.notices[0], "#11 is ready, but merge-batch.sh leaves it out every time: it is odd") {
		t.Errorf("notifications %q", w.notices)
	}
	if got := w.status(); !strings.Contains(got, "left #11 out 7 time(s), last because: it is odd") {
		t.Error(got)
	}
}

func TestRun_MainMovedMeanwhile(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.pull(12, "f12.txt")
	w.hub(func(h *fakeHub) { h.AtPoll = "main 12" })
	w.pass()
	if !strings.Contains(w.out.String(), "no pull request is at fault: main moved during the checks") {
		t.Errorf("%s", w.out)
	}
	w.pass()
	w.wantMerged(11)
}

func TestRun_GitHubIsDown(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.hub(func(h *fakeHub) { h.Down = true })
	if w.q.Run(t.Context()) == nil {
		t.Error("the run passed")
	}
	w.hub(func(h *fakeHub) { h.Down = false })
	w.pass()
	w.wantMerged(11)
}

func TestRun_ConflictWithMain(t *testing.T) {
	w := newWorld(t)
	w.pull(11, "shared.txt")
	w.mark(11, Mark{})
	w.pull(12, "shared.txt")
	w.mark(12, Mark{})
	w.pull(13, "f13.txt")
	w.mark(13, Mark{After: []int{12}})
	w.pass()
	// The other half of the conflict is no fault yet, and holds back what must
	// follow it.
	w.wantBatches([]int{11})
	w.pass()
	w.wantOpen(12, 13)
	if h := w.pr(12).History; len(h) != 2 || !strings.HasPrefix(h[1], "not ready: it conflicts with main: shared.txt") {
		t.Errorf("its marks: %q", h)
	}
	w.wantBatches([]int{11})
}

func TestRun_AloneAndDependencies(t *testing.T) {
	w := newWorld(t)
	w.pull(11, "f11.txt")
	w.mark(11, Mark{Alone: true})
	w.pull(12, "f12.txt")
	w.pull(13, "f13.txt")
	w.mark(13, Mark{})
	w.mark(12, Mark{After: []int{13}})
	w.pass()
	w.wantBatches([]int{11})
	w.pass()
	w.wantBatches([]int{11}, []int{13, 12})
	w.wantMerged(11, 12, 13)
}

func TestRun_OldMigrationIsSentBack(t *testing.T) {
	w := newWorld(t)
	w.pull(11, migrationsPath+"/20250101000000_late.up.sql")
	w.mark(11, Mark{})
	w.pass()
	w.wantBatches()
	if h := w.pr(11).History; len(h) != 2 || !strings.HasPrefix(h[1], "not ready: its migration 20250101000000 is not newer than main's newest, 20260101000000") {
		t.Errorf("its marks: %q", h)
	}
}

func TestRun_OnlyOneAtATime(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	for name, path := range map[string]string{"another run": w.q.runLock(), "a batch by hand": w.q.mergeLock} {
		held, err := lock(path)
		if err != nil || held == nil {
			t.Fatal(name, held, err)
		}
		w.pass()
		w.wantBatches()
		if err := held.Close(); err != nil {
			t.Fatal(err)
		}
	}
	w.pass()
	w.wantMerged(11)
}

// The lock that this package looks at is the one that merge-batch.sh holds.
func TestRun_SharesTheLockWithTheScript(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.hub(func(h *fakeHub) { h.Pending = true })
	cmd := w.q.script(t.Context(), "11")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); len(w.batches()) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no batch began")
		}
	}
	w.pass()
	w.wantBatches([]int{11})
	if err := cmd.Cancel(); err != nil {
		t.Fatal(err)
	}
	if cmd.Wait() == nil {
		t.Error("a stopped batch ended well")
	}
	w.wantUntouched()
}

func TestRun_TextFromAPullRequestIsNeverRun(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12)
	evil := "`touch pwned` $(touch pwned) \x1b[31m\nMERGED batch #1 as x"
	w.edit(11, func(p *fakePR) { p.Title = evil })
	w.edit(12, func(p *fakePR) {
		p.Checks = append(p.Checks, Check{Name: evil, Bucket: "fail", State: "FAILURE"})
	})
	got := w.status()
	w.pass()
	w.wantBatches([]int{11})
	for _, text := range []string{got, w.out.String()} {
		if strings.Contains(text, "\x1b") || strings.Contains(text, "\nMERGED") {
			t.Errorf("control characters got through: %q", text)
		}
	}
	if found, err := os.ReadDir(w.work); err != nil || slices.ContainsFunc(found, func(e os.DirEntry) bool { return e.Name() == "pwned" }) {
		t.Errorf("text was run: %v, %v", found, err)
	}
}

func TestLog_HasASizeLimit(t *testing.T) {
	w := newWorld(t)
	if err := os.MkdirAll(w.q.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := w.q.log(strings.Repeat("x", logLimit)); err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.ReadDir(w.q.dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, f.Name())
	}
	if !slices.Equal(names, []string{"merge-queue.log", "merge-queue.log.1"}) {
		t.Errorf("files %q", names)
	}
}
