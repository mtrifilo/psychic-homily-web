package mergequeue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

// stopLimit is how long SetHold waits for a run to end. A run looks at the
// switch every few seconds; merge-batch.sh then takes some seconds to close its
// batch.
const stopLimit = endLimit + time.Minute

// Ready marks the head of a pull request ready. expected, when not empty, is
// the start of the commit that the caller means. It refuses what
// merge-batch.sh would leave out until someone changes it; checks that still
// run are fine, because the queue waits for them.
func (q *Queue) Ready(ctx context.Context, n int, mark Mark, expected string) error {
	description, err := mark.Description()
	if err != nil {
		return err
	}
	if slices.Contains(mark.After, n) {
		return fmt.Errorf("#%d cannot go after itself", n)
	}
	found, err := q.github.Pulls(ctx, append([]int{n}, mark.After...))
	if err != nil {
		return err
	}
	pr, ok := found[n]
	if !ok {
		return fmt.Errorf("#%d is not a pull request", n)
	}
	if problem := lastingProblem(pr); problem != "" {
		return fmt.Errorf("#%d is not marked: %s", n, problem)
	}
	if expected != "" && !strings.HasPrefix(pr.Head, strings.ToLower(expected)) {
		return fmt.Errorf("#%d is not marked: its head is %s, not %s", n, pr.Head, clean(expected))
	}
	for _, first := range mark.After {
		switch other, ok := found[first]; {
		case !ok:
			return fmt.Errorf("#%d is not marked: #%d is not a pull request", n, first)
		case other.State == "CLOSED":
			return fmt.Errorf("#%d is not marked: #%d was closed and not merged", n, first)
		case other.State == "MERGED" && other.Base != "main":
			return fmt.Errorf("#%d is not marked: #%d was merged into %s, not into main; name the pull request that brings it to main", n, first, clean(other.Base))
		case other.State == "OPEN" && other.Mark == nil:
			_, _ = fmt.Fprintf(q.out, "#%d waits until #%d is ready too\n", n, first)
		}
	}
	// A second mark on one head would count as a new one, and end a batch that
	// is running with the first.
	if pr.Mark != nil {
		if now, err := pr.Mark.Description(); err == nil && now == description {
			_, _ = fmt.Fprintf(q.out, "#%d is marked already at %.12s: %s. To start afresh, take the mark back first.\n", n, pr.Head, description)
			return nil
		}
	}
	if failed, _ := checkProblems(q.github.Checks(ctx, n), nil); len(failed) > 0 {
		return fmt.Errorf("#%d is not marked: failed checks: %s", n, strings.Join(failed, ", "))
	}
	snap, err := q.github.Snapshot(ctx)
	if err != nil {
		return err
	}
	creator, err := q.github.SetMark(ctx, pr.Head, description)
	if err != nil {
		return err
	}
	if creator != snap.Owner {
		return fmt.Errorf("the mark does not count: GitHub says %s set it, and only %s can", clean(creator), clean(snap.Owner))
	}
	_, _ = fmt.Fprintf(q.out, "#%d is marked at %.12s: %s. A push takes the mark away.\n", n, pr.Head, description)
	return nil
}

// NotReady takes the mark back.
func (q *Queue) NotReady(ctx context.Context, n int, reason string) error {
	found, err := q.github.Pulls(ctx, []int{n})
	if err != nil {
		return err
	}
	pr, ok := found[n]
	if !ok {
		return fmt.Errorf("#%d is not a pull request", n)
	}
	if pr.State != "OPEN" {
		return fmt.Errorf("#%d is %s", n, strings.ToLower(clean(pr.State)))
	}
	if _, err := q.github.SetMark(ctx, pr.Head, notReadyDescription(reason)); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(q.out, "#%d is not ready. If a batch with it is running, that batch stops within %s, unless it merges first.\n", n, q.marksEvery)
	return nil
}

// SetHold turns the stop switch on. When it returns without an error, this
// queue merges nothing until Resume.
func (q *Queue) SetHold(ctx context.Context, by, reason string) error {
	if clean(by) == "" || clean(reason) == "" {
		return errors.New("a hold needs --by and --reason")
	}
	held, err := q.hold.set(Hold{By: clean(by), Reason: clean(reason), At: q.now().UTC()})
	if err != nil {
		return err
	}
	if held != nil && held.By != clean(by) {
		return fmt.Errorf("the switch was on already, and stays theirs to take off: %s", held)
	}
	for deadline := time.Now().Add(stopLimit); ; {
		running, err := isLocked(q.runLock())
		if err != nil {
			return err
		}
		if !running {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("the switch is on, but a run is still going; see the status")
		}
		select {
		case <-ctx.Done():
			return errors.New("the switch is on, but a run may still be going")
		case <-time.After(q.holdEvery):
		}
	}
	_, _ = fmt.Fprintln(q.out, "The queue merges nothing now. The switch is", q.hold.read())
	if byHand, err := isLocked(q.mergeLock); err != nil || byHand {
		_, _ = fmt.Fprintln(q.out, "A run of merge-batch.sh that someone started by hand is going. The switch does not stop it.")
	}
	return nil
}

// Resume turns the switch off for the one who turned it on.
func (q *Queue) Resume(by string) error {
	held := q.hold.read()
	if held == nil {
		_, _ = fmt.Fprintln(q.out, "The switch is off already.")
		return nil
	}
	if held.By != clean(by) {
		return fmt.Errorf("not yours to take off (--by must name who set it): the switch is %s", held)
	}
	if err := q.hold.clear(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, _ = fmt.Fprintln(q.out, "The switch is off. The next run merges what is ready.")
	return nil
}

// Status prints what is ready, what waits and why, the switch and main's
// verdict. It changes nothing.
func (q *Queue) Status(ctx context.Context) error {
	s, err := q.survey(ctx, nil)
	if err != nil {
		return err
	}
	line := func(format string, args ...any) { _, _ = fmt.Fprintln(q.out, clean(fmt.Sprintf(format, args...))) }
	if h := q.hold.read(); h != nil {
		line("switch:   %s", h)
	} else {
		line("switch:   off")
	}
	line("main:     %s", s.main.Text)
	if running, err := isLocked(q.runLock()); err == nil && running {
		line("run:      one is going now")
	}
	title := func(n int) string {
		pr, _ := s.pr(n)
		return cut(clean(pr.Title), 80)
	}
	next := s.plan.Batch
	section(q.out, "goes in next", next, title)
	section(q.out, "goes in after that", slices.DeleteFunc(slices.Clone(s.plan.Order), func(n int) bool { return slices.Contains(next, n) }), title)
	section(q.out, "marked, and waits", slices.Sorted(maps.Keys(s.plan.Waits)), func(n int) string { return clean(s.plan.Waits[n].Text) })
	var back []int
	for _, p := range s.snap.Open {
		if p.TakenBack != "" {
			back = append(back, p.Number)
		}
	}
	section(q.out, "mark taken back", back, func(n int) string { pr, _ := s.pr(n); return clean(pr.TakenBack) })
	for _, text := range s.plan.Behind {
		line("note: %s", text)
	}
	line("%d open pull request(s), %d marked ready", len(s.snap.Open), len(s.snap.ready()))
	return nil
}

func section(out io.Writer, name string, prs []int, text func(int) string) {
	if len(prs) == 0 {
		return
	}
	_, _ = fmt.Fprintln(out, name+":")
	for _, n := range prs {
		_, _ = fmt.Fprintf(out, "  #%d %s\n", n, text(n))
	}
}
