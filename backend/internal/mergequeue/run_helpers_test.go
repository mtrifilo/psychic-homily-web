package mergequeue

import (
	"slices"
	"strings"
)

func (w *world) pass() {
	w.Helper()
	if err := w.q.Run(w.Context()); err != nil {
		w.Fatal(err)
	}
}

func (w *world) batches() (b [][]int) {
	w.hub(func(h *fakeHub) { b = h.Batches })
	return b
}

func (w *world) wantBatches(want ...[]int) {
	w.Helper()
	if got := w.batches(); !slices.EqualFunc(got, want, slices.Equal[[]int]) {
		w.Errorf("batches %v, want %v\n%s", got, want, w.out)
	}
}

func (w *world) wantMerged(prs ...int) {
	w.Helper()
	for _, n := range prs {
		if state := w.pr(n).State; state != "MERGED" {
			w.Errorf("#%d is %s, want it merged\n%s", n, state, w.out)
		}
	}
}

func (w *world) wantOpen(prs ...int) {
	w.Helper()
	for _, n := range prs {
		if state := w.pr(n).State; state != "OPEN" {
			w.Errorf("#%d is %s, want it open\n%s", n, state, w.out)
		}
	}
}

// wantUntouched checks that main did not move and no batch was left behind.
func (w *world) wantUntouched() {
	w.Helper()
	if main := remoteGit("rev-parse", "refs/heads/main"); main != w.start {
		w.Errorf("main moved\n%s", w.out)
	}
	if left := remoteGit("for-each-ref", "refs/heads/batch"); left != "" {
		w.Errorf("a batch branch was left: %s", left)
	}
	w.hub(func(h *fakeHub) {
		for n, p := range h.PRs {
			if strings.HasPrefix(p.Branch, "batch/") && p.State == "OPEN" {
				w.Errorf("batch #%d was left open", n)
			}
		}
	})
}
