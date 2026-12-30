package mergequeue

import (
	"cmp"
	"os"
	"strings"
	"testing"
	"time"
)

func TestReady_RefusesWhatTheScriptWouldLeaveOut(t *testing.T) {
	w := newWorld(t)
	for _, n := range []int{11, 12, 13} {
		w.pull(n, "f.txt")
	}
	w.edit(12, func(p *fakePR) { p.State = "CLOSED" })
	w.edit(13, func(p *fakePR) { p.State, p.Base = "MERGED", "PSY-9/other" })
	fine := w.pr(11)
	for name, tc := range map[string]struct {
		change func(p *fakePR)
		mark   Mark
		head   string // the pull request's own when empty
		why    string
	}{
		"a draft":                              {change: func(p *fakePR) { p.Draft = true }, why: "it is a draft"},
		"a fork":                               {change: func(p *fakePR) { p.Fork = true }, why: "it comes from a fork"},
		"another base":                         {change: func(p *fakePR) { p.Base = "b" }, why: "its base is b, not main"},
		"no review":                            {change: func(p *fakePR) { p.Body = "see ## Adversarial review" }, why: `no "## Adversarial review" section`},
		"a skip marker":                        {change: func(p *fakePR) { p.Title = "tidy [skip ci]" }, why: "skips CI"},
		"merged":                               {change: func(p *fakePR) { p.State = "MERGED" }, why: "it is merged"},
		"a failed check":                       {change: func(p *fakePR) { p.Checks = []Check{{"Extra", "fail", "FAILURE"}} }, why: "failed checks: Extra"},
		"a head from before a push":            {head: "0123456789", why: "not 0123456789; review what is new"},
		"itself first":                         {mark: Mark{After: []int{11}}, why: "after or before itself"},
		"after a closed one":                   {mark: Mark{After: []int{12}}, why: "#12 was closed and not merged"},
		"after one merged into another branch": {mark: Mark{After: []int{13}}, why: "#13 was merged into PSY-9/other, not into main"},
		"after one not there":                  {mark: Mark{After: []int{99}}, why: "#99 is not a pull request"},
	} {
		w.edit(11, func(p *fakePR) {
			*p = fine
			if tc.change != nil {
				tc.change(p)
			}
		})
		err := w.q.Ready(t.Context(), 11, tc.mark, cmp.Or(tc.head, fine.Head), false)
		if err == nil || !strings.Contains(err.Error(), tc.why) {
			t.Errorf("%s: %v, want %q", name, err, tc.why)
		}
		if h := w.pr(11).History; len(h) != 0 {
			t.Errorf("%s: it was marked: %q", name, h)
		}
	}
	w.edit(11, func(p *fakePR) { *p = fine; p.Checks = []Check{{"Lint", "pending", "QUEUED"}} })
	if err := w.q.Ready(t.Context(), 11, Mark{}, fine.Head[:10], false); err != nil {
		t.Errorf("checks that still run: %v", err)
	}
	if got := w.status(); !strings.Contains(got, "#11 waiting for checks: Lint, Build") {
		t.Error(got)
	}
}

// Nothing is asked of GitHub before the reviewed commit is named.
func TestReady_NeedsTheReviewedHead(t *testing.T) {
	w := newWorld(t)
	w.pull(11, "f11.txt")
	head := w.pr(11).Head
	w.hub(func(h *fakeHub) { h.Calls = nil })
	for name, given := range map[string]string{"missing": "", "too short": head[:6], "too long": head + "0", "no sha": "HEAD~1", "a branch": "feature"} {
		if err := w.q.Ready(t.Context(), 11, Mark{}, given, false); err == nil || !strings.Contains(err.Error(), "pass --head with the commit you reviewed, at least the first 7 characters") {
			t.Errorf("%s: %v", name, err)
		}
	}
	w.hub(func(h *fakeHub) {
		if len(h.Calls) != 0 {
			t.Errorf("calls: %q", h.Calls)
		}
	})
	w.pull(11, "again.txt")
	if err := w.q.Ready(t.Context(), 11, Mark{}, head, false); err == nil || !strings.Contains(err.Error(), "its head is "+w.pr(11).Head+", not "+head) {
		t.Errorf("a push since the review: %v", err)
	}
	if got := w.pr(11).History; len(got) != 0 {
		t.Errorf("it was marked: %q", got)
	}
	if err := w.q.Ready(t.Context(), 11, Mark{}, strings.ToUpper(w.pr(11).Head[:7]), false); err != nil {
		t.Error(err)
	}
}

func TestReady_NeedsTheOwnersYes(t *testing.T) {
	w := newWorld(t)
	w.pull(11, "f11.txt")
	fine := w.pr(11)
	ready := func(title, text string, approved bool) error {
		w.hub(func(h *fakeHub) {
			p := h.PRs[11]
			*p = fine
			p.Title, p.Body = cmp.Or(title, p.Title), p.Body+"\r\n\r\n"+text
			delete(h.Statuses, p.Head)
		})
		return w.q.Ready(t.Context(), 11, Mark{}, fine.Head, approved)
	}
	for name, tc := range map[string]struct{ title, text, why string }{
		"the first phrase":    {text: "Please do not merge this.", why: `its text says "do not merge"`},
		"the second phrase":   {text: "This waits for the owner.", why: `its text says "waits for the owner"`},
		"the third phrase":    {text: "It closes nothing until the switch is on.", why: `its text says "closes nothing until"`},
		"mixed case":          {text: "DO Not mErge", why: `"do not merge"`},
		"a line break":        {text: "It waits for\r\nthe owner.", why: `"waits for the owner"`},
		"repeated spaces":     {text: "closes  nothing \t until", why: `"closes nothing until"`},
		"emphasis":            {text: "Do **not** merge", why: `"do not merge"`},
		"hyphens":             {title: "DO-NOT-MERGE: a trial", why: `its title says "do not merge"`},
		"code":                {text: "Do `not` merge", why: `"do not merge"`},
		"a fixed space":       {text: "Do\u00a0not merge", why: `"do not merge"`},
		"a break in a quote":  {text: "> It waits for the\n> owner.", why: `"waits for the owner"`},
		"the title":           {title: "Do not merge: a trial", why: `its title says "do not merge"`},
		"the title, mid-line": {title: "A trial that Waits  For the Owner", why: `its title says "waits for the owner"`},
	} {
		err := ready(tc.title, tc.text, false)
		if err == nil || !strings.Contains(err.Error(), tc.why) || !strings.Contains(err.Error(), "pass --owner-approved only after the owner has said yes to this PR, or remove the line if it is out of date") {
			t.Errorf("%s: %v, want %q", name, err, tc.why)
		}
		if got := w.pr(11).History; len(got) != 0 {
			t.Errorf("%s: it was marked: %q", name, got)
		}
		if err := ready(tc.title, tc.text, true); err != nil || len(w.pr(11).History) != 1 {
			t.Errorf("%s, with the owner's yes: %v, marks %q", name, err, w.pr(11).History)
		}
	}
	// The yes covers the words alone, not what else is wrong.
	w.edit(11, func(p *fakePR) { *p = fine; p.Draft = true })
	if err := w.q.Ready(t.Context(), 11, Mark{}, fine.Head, true); err == nil || !strings.Contains(err.Error(), "it is a draft") {
		t.Errorf("a draft with the owner's yes: %v", err)
	}
	// Close to the phrases, but without one of them.
	if err := ready("Merge the owner list", "Do merge this. It waits for the build, and nothing closes until then.", false); err != nil || len(w.pr(11).History) != 1 {
		t.Errorf("a pull request without the phrases: %v", err)
	}
}

// The run goes by the mark: words that arrive after it do not hold it up, and a
// refused second mark must not sound as if they did.
func TestRun_DoesNotLookForTheOwnersPhrases(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.edit(11, func(p *fakePR) { p.Body += "\r\nDo not merge" })
	if err := w.q.Ready(t.Context(), 11, Mark{Alone: true}, w.pr(11).Head, false); err == nil || !strings.Contains(err.Error(), "#11 is still marked from before and can merge unless you take that back with not-ready") {
		t.Errorf("a second mark: %v", err)
	}
	w.pass()
	w.wantMerged(11)
}

// A second mark would end a batch that is running with the first.
func TestReady_Twice(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.mark(11, Mark{})
	if got := w.pr(11).History; len(got) != 1 || !strings.Contains(w.out.String(), "#11 is marked already") {
		t.Errorf("marks %q\n%s", got, w.out)
	}
	w.mark(11, Mark{Alone: true})
	if got := w.pr(11).History; len(got) != 2 {
		t.Errorf("another mark was not set: %q", got)
	}
}

func TestNotReady(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	if err := w.q.NotReady(t.Context(), 11, "found a bug"); err != nil {
		t.Fatal(err)
	}
	// It must not look like a failed check, or like one that still runs.
	checks, err := w.q.github.Checks(t.Context(), 11)
	if failed, missing := checkProblems(checks, []string{MarkContext}); err != nil || len(failed)+len(missing) != 0 {
		t.Errorf("checks %+v, %v", checks, err)
	}
	if got := w.status(); !strings.Contains(got, "mark taken back:\n  #11 found a bug") {
		t.Error(got)
	}
}

func TestStatus_ChangesNothing(t *testing.T) {
	w := newWorld(t)
	w.simple(11, 12)
	w.pull(13, migrationsPath+"/20260202000000_old.up.sql")
	w.pull(14, migrationsPath+"/20260303000000_new.up.sql", 11)
	w.mark(14, Mark{Alone: true})
	got := w.status()
	for _, want := range []string{"switch:   off", "main:     green", "goes in next:\n  #11 PSY-11: change\n  #12 PSY-12: change\n", "goes in after that:\n  #14 ",
		"#13 has migration 20260202000000, older than one in #14", "4 open pull request(s), 3 marked ready"} {
		if !strings.Contains(got, want) {
			t.Errorf("the status lacks %q:\n%s", want, got)
		}
	}
	if _, err := os.Stat(w.q.dir); !os.IsNotExist(err) {
		t.Errorf("it wrote into the queue's folder: %v", err)
	}
}

// Another session may be fetching the same branch at the same moment.
func TestGit_MovesNoRef(t *testing.T) {
	w := newWorld(t)
	w.simple(11)
	w.version("two")
	before := w.run("for-each-ref")
	h, err := w.q.git.Read(t.Context(), []PR{{Number: 11, Head: w.run("rev-parse", branch(11))}})
	if err != nil {
		t.Fatal(err)
	}
	if h.Main == w.start || len(h.Changes[11].Commits) == 0 {
		t.Errorf("it read %+v", h)
	}
	if after := w.run("for-each-ref"); after != before {
		t.Errorf("the refs were\n%s\nand are\n%s", before, after)
	}
}

// The heads of real branches: a parent that was rebased is still recognised in
// the child that holds its old commits.
func TestStack_OfRealBranches(t *testing.T) {
	w := newWorld(t)
	w.pull(11, "f11.txt")
	w.pull(12, "f12.txt")
	w.pull(13, "f13.txt", 11, 12)
	w.pull(14, "f14.txt", 11)
	for _, n := range []int{12, 13, 14} {
		w.mark(n, Mark{})
	}
	w.run("checkout", "-q", "main")
	w.write("other.txt", "x")
	w.run("add", "-A")
	w.run("commit", "-q", "-m", "main goes on")
	w.run("push", "-q", "origin", "main")
	w.run("rebase", "-q", "main", branch(11))
	w.publish(11)
	got := w.status()
	for _, want := range []string{"goes in next:\n  #12 ", "#13 it carries commits of #11, which is not marked ready", "#14 it carries commits of #11, which is not marked ready"} {
		if !strings.Contains(got, want) {
			t.Errorf("the status lacks %q:\n%s", want, got)
		}
	}
	w.mark(11, Mark{})
	if got := w.status(); !strings.Contains(got, "goes in next:\n  #11 PSY-11: change\n  #12 PSY-12: change\n  #13 PSY-13: change\n  #14 ") {
		t.Error(got)
	}
}

// twoStacks opens two stacks that meet in one pull request with two parents,
// and #128, which only its mark ties to #92. All but #92 are ready.
func twoStacks(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.pull(87, "f87.txt")
	w.pull(90, "f90.txt", 87)
	w.pull(91, "f91.txt", 90)
	w.pull(92, migrationsPath+"/20260303000000_new.up.sql")
	w.pull(94, "f94.txt", 92)
	w.pull(108, "f108.txt", 91)
	w.pull(109, "f109.txt", 91, 94)
	w.pull(120, "f120.txt", 109)
	w.pull(126, "f126.txt")
	w.pull(128, "f128.txt")
	for _, n := range []int{87, 90, 91, 94, 108, 109, 120, 126} {
		w.mark(n, Mark{})
	}
	w.mark(128, Mark{After: []int{92}})
	return w
}

func TestStack_WithTwoParents(t *testing.T) {
	w := twoStacks(t)
	got := w.status()
	for _, want := range []string{"#94 it carries commits of #92, which is not marked ready", "#109 it carries commits of #92, which is not marked ready",
		"#120 it carries commits of #92, which is not marked ready", "#128 it must follow #92, which is not marked ready"} {
		if !strings.Contains(got, want) {
			t.Errorf("the status lacks %q:\n%s", want, got)
		}
	}
	w.mark(92, Mark{})
	if got := w.status(); strings.Contains(got, "and waits") {
		t.Error(got)
	}
}

// Anyone can open a pull request from a fork, on somebody else's commit.
func TestStack_AForkHoldsNothingUp(t *testing.T) {
	w := newWorld(t)
	w.pull(9, "f9.txt")
	w.edit(9, func(p *fakePR) { p.Fork = true })
	w.pull(11, "f11.txt", 9)
	w.mark(11, Mark{})
	if got := w.status(); !strings.Contains(got, "goes in next:\n  #11 ") {
		t.Error(got)
	}
}

func TestSwitch(t *testing.T) {
	w := newWorld(t)
	if err := w.q.SetHold(t.Context(), "", "x"); err == nil {
		t.Error("a hold by nobody")
	}
	// It returns only when the run that was going has ended.
	running, err := lock(w.q.runLock())
	if err != nil || running == nil {
		t.Fatal(running, err)
	}
	done := make(chan error)
	go func() { done <- w.q.SetHold(t.Context(), "release", "promote") }()
	select {
	case err := <-done:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := running.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := w.q.SetHold(t.Context(), "someone", "else"); err == nil || !strings.Contains(err.Error(), "set by release: promote") {
		t.Errorf("a second hold: %v", err)
	}
	if err := w.q.SetHold(t.Context(), "release", "promote"); err != nil {
		t.Errorf("the same hold again: %v", err)
	}
	if err := w.q.SetHold(t.Context(), "release", "stage test"); err == nil {
		t.Error("another session with the same name believes that it holds the switch")
	}
	// The switch is a local matter, so it shows while GitHub is down.
	w.hub(func(h *fakeHub) { h.Down = true })
	w.out.Reset()
	if err := w.q.Status(t.Context()); err == nil || !strings.Contains(w.out.String(), "set by release: promote") {
		t.Errorf("%v\n%s", err, w.out)
	}
	w.hub(func(h *fakeHub) { h.Down = false })
	if err := w.q.Resume("someone"); err == nil || w.q.hold.read() == nil {
		t.Errorf("another took it off: %v", err)
	}
	if err := w.q.Resume("release"); err != nil || w.q.hold.read() != nil {
		t.Errorf("err = %v", err)
	}
	if err := w.q.Resume("release"); err != nil {
		t.Errorf("off already: %v", err)
	}
	// A file that cannot be read counts as on.
	if err := os.WriteFile(w.q.hold.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if h := w.q.hold.read(); h == nil || h.By != "unknown" {
		t.Errorf("a file that cannot be read: %v", h)
	}
}

func TestMain_Verdict(t *testing.T) {
	run := func(id int64, conclusion string, started bool) fakeRun {
		return fakeRun{ID: id, Status: "completed", Conclusion: conclusion, Started: started}
	}
	going := fakeRun{ID: 9, Status: "in_progress"}
	w := newWorld(t)
	for name, tc := range map[string]struct {
		runs []fakeRun
		want string
	}{
		"green":                          {[]fakeRun{going, run(8, "success", true)}, "green"},
		"replaced by a newer push":       {[]fakeRun{going, run(8, "cancelled", false), run(7, "success", true)}, "green"},
		"red behind a replaced one":      {[]fakeRun{going, run(8, "cancelled", false), run(7, "failure", true)}, "red"},
		"stopped after it started":       {[]fakeRun{going, run(8, "cancelled", true), run(7, "success", true)}, "red"},
		"cancelled, and nothing after":   {[]fakeRun{run(8, "cancelled", false), run(7, "success", true)}, "untested"},
		"no run that finished":           {[]fakeRun{going}, "untested"},
		"the newest is run again":        {[]fakeRun{{ID: 9, Status: "in_progress", Attempt: 2}, run(8, "success", true)}, "untested"},
		"no run":                         {nil, "untested"},
		"a time limit":                   {[]fakeRun{run(8, "timed_out", true)}, "red"},
		"the newest finished one counts": {[]fakeRun{run(8, "success", true), run(7, "failure", true)}, "green"},
	} {
		w.mainRuns(tc.runs...)
		got, err := w.q.github.Main(t.Context())
		if err != nil || got.State != tc.want {
			t.Errorf("%s: %+v, %v, want %s", name, got, err, tc.want)
		}
		// merge-batch.sh must agree.
		out, _ := w.script("--dry-run", "11")
		if stops, says := strings.Contains(out, "main is "), strings.Contains(out, "main is "+tc.want); stops != (tc.want != "green") || stops && !says {
			t.Errorf("%s: merge-batch.sh says %q", name, out)
		}
	}
}
