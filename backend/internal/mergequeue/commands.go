package mergequeue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// stopLimit is how long SetHold waits for a run to end. A run looks at the
// switch every few seconds; merge-batch.sh then takes some seconds to close its
// batch.
const stopLimit = endLimit + time.Minute

var commitStart = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// ownerPhrases are how a pull request says that it needs the owner's yes. Any
// letter case counts, and between the words any spaces, line breaks, hyphens and
// Markdown marks.
var ownerPhrases = []string{"do not merge", "waits for the owner", "closes nothing until"}

var ownerPatterns = func() (found []*regexp.Regexp) {
	for _, phrase := range ownerPhrases {
		found = append(found, regexp.MustCompile(`(?i)`+strings.ReplaceAll(phrase, " ", `[\s\pZ*_>~\x60-]+`)))
	}
	return found
}()

// ownerPhrase is the first of ownerPhrases in the text, or empty.
func ownerPhrase(text string) string {
	for i, pattern := range ownerPatterns {
		if pattern.MatchString(text) {
			return ownerPhrases[i]
		}
	}
	return ""
}

// Ready marks the head of a pull request ready. reviewed is the start of the
// commit that was reviewed: nobody looks at the pull request after this, so a
// commit pushed since the review must not get the mark. It refuses what
// merge-batch.sh would leave out until someone changes it; checks that still
// run are fine, because the queue waits for them. ownerApproved says that the
// owner said yes to this pull request, whatever its title and text say.
func (q *Queue) Ready(ctx context.Context, n int, mark Mark, reviewed string, ownerApproved bool) error {
	reviewed = strings.ToLower(reviewed)
	if !commitStart.MatchString(reviewed) {
		return fmt.Errorf("#%d is not marked: pass --head with the commit you reviewed, at least the first 7 characters of its sha", n)
	}
	description, err := mark.Description()
	if err != nil {
		return err
	}
	if slices.Contains(mark.After, n) || slices.Contains(mark.Before, n) {
		return fmt.Errorf("#%d cannot go after or before itself", n)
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
	if !strings.HasPrefix(pr.Head, reviewed) {
		return fmt.Errorf("#%d is not marked: its head is %s, not %s; review what is new, then pass --head with the new head", n, pr.Head, reviewed)
	}
	if !ownerApproved {
		for _, part := range []struct{ name, text string }{{"title", pr.Title}, {"text", pr.Body}} {
			if phrase := ownerPhrase(part.text); phrase != "" {
				state := "is not marked"
				if pr.Mark != nil {
					// The run does not look at the words, so the earlier mark stands.
					state = "is still marked from before and can merge unless you take that back with not-ready; it is not marked again"
				}
				return fmt.Errorf("#%d %s: its %s says %q; pass --owner-approved only after the owner has said yes to this PR, or remove the line if it is out of date", n, state, part.name, phrase)
			}
		}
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
	checks, err := q.github.Checks(ctx, n)
	if err != nil {
		return err
	}
	if failed, _ := checkProblems(checks, nil); len(failed) > 0 {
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
	mine := func(h *Hold) bool { return h != nil && h.By == clean(by) && h.Reason == clean(reason) }
	held, err := q.hold.set(Hold{By: clean(by), Reason: clean(reason), At: q.now().UTC()})
	if err != nil {
		return err
	}
	// Two sessions can use one name. The second must not believe that the
	// switch stays on for it as well.
	if held != nil && !mine(held) {
		return fmt.Errorf("you are not covered: someone else holds the switch and will take it off. Agree with them, or wait and set your own hold before you go on: %s", held)
	}
	for deadline := time.Now().Add(stopLimit); ; {
		running, err := isLocked(q.runLock())
		if err != nil {
			return err
		}
		left, err := q.leftBehind()
		if err != nil {
			return err
		}
		if !running && len(left) == 0 {
			break
		}
		if time.Now().After(deadline) {
			if len(left) > 0 {
				return fmt.Errorf("the switch is on, but a run died and left merge-batch.sh going, which can still merge %s; it ends by itself, so set the hold again in a while", numbers(left))
			}
			return errors.New("the switch is on, but a run is still going; see the status")
		}
		select {
		case <-ctx.Done():
			return errors.New("the switch is on, but a run may still be going")
		case <-time.After(q.holdEvery):
		}
	}
	now := q.hold.read()
	if !mine(now) {
		return errors.New("someone took the switch off while this waited; set the hold again")
	}
	_, _ = fmt.Fprintln(q.out, "The queue merges nothing now. The switch is", now)
	if byHand, err := isLocked(q.mergeLock); err != nil || byHand {
		_, _ = fmt.Fprintln(q.out, "A run of merge-batch.sh that someone started by hand is going. The switch does not stop it.")
	}
	return nil
}

// leftBehind names the batch of a run that died while its merge-batch.sh goes
// on, as after a kill that the script did not get.
func (q *Queue) leftBehind() ([]int, error) {
	going, err := isLocked(q.mergeLock)
	if err != nil || !going {
		return nil, err
	}
	state, err := loadState(q.statePath())
	if err != nil {
		return nil, err
	}
	return state.Merging, nil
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

// Status prints what is ready, what waits and why, the switch, main's verdict
// and the last run. It changes nothing. What this machine knows comes first,
// so it also shows while GitHub does not answer.
func (q *Queue) Status(ctx context.Context) error {
	line := func(format string, args ...any) { _, _ = fmt.Fprintln(q.out, clean(fmt.Sprintf(format, args...))) }
	if h := q.hold.read(); h != nil {
		line("switch:   %s", h)
	} else {
		line("switch:   off")
	}
	if running, err := isLocked(q.runLock()); err == nil && running {
		line("run:      one is going now")
	}
	if merging, err := isLocked(q.mergeLock); err == nil && merging {
		line("merging:  merge-batch.sh is running")
	}
	state, err := loadState(q.statePath())
	if err != nil {
		return err
	}
	if !state.LastRun.IsZero() {
		line("last run: %s, %d minutes ago", state.LastRun.Format(time.RFC3339), int(q.now().Sub(state.LastRun).Minutes()))
	}
	if state.LastNews != "" {
		line("last news: %s", state.LastNews)
	}
	s, err := q.survey(ctx, state.obstacles())
	if err != nil {
		return err
	}
	state.forget(s.snap.ready())
	line("main:     %s", s.main.Text)
	title := func(n int) string {
		pr, _ := s.pr(n)
		return cut(clean(pr.Title), 80)
	}
	next := state.next(s.plan)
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
	for _, skip := range state.Skipped {
		line("note: merge-batch.sh left #%d out %d time(s), last because: %s", skip.PR, skip.Count, skip.Reason)
	}
	if len(state.Suspects) > 0 {
		line("note: a batch did not pass, and the search for the reason goes on among %s", numbers(prsOf(state.Suspects)))
	}
	if state.Stall.Count >= stallsInARow {
		line("note: a batch ended %d times with nobody at fault, so it is tried less often or not at all", state.Stall.Count)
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
