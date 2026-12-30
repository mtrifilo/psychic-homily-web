package mergequeue

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// holdLimit is when a switch that keeps ready pull requests waiting looks
	// forgotten.
	holdLimit = 3 * time.Hour
	// batchesARun bounds one run; the next one goes on.
	batchesARun = 12
	logLimit    = 1 << 20
)

func (q *Queue) logPath() string { return filepath.Join(q.dir, "merge-queue.log") }

// pass is one run.
type pass struct {
	*Queue
	state *State
	// excluded are obstacles found in this run, by Member.key: what
	// merge-batch.sh reported, and the marks this run took back, which GitHub
	// may go on showing for a moment.
	excluded map[string]Obstacle
}

// news writes a line to the log. A run with nothing to do writes none.
func (p *pass) news(format string, args ...any) {
	text := clean(fmt.Sprintf(format, args...))
	p.state.LastNews = p.now().UTC().Format(time.RFC3339) + " " + text
	_, _ = fmt.Fprintln(p.out, text)
	if err := p.log(p.state.LastNews); err != nil {
		_, _ = fmt.Fprintln(p.out, "the log could not be written:", err)
	}
}

func (q *Queue) log(line string) error {
	if info, err := os.Stat(q.logPath()); err == nil && info.Size() > logLimit {
		if err := os.Rename(q.logPath(), q.logPath()+".1"); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(q.logPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line + "\n")
	return errors.Join(err, f.Close())
}

// tell gives a person each notice once.
func (p *pass) tell(notices ...Notice) {
	for _, n := range notices {
		if !p.state.tell(n.Key, p.now()) {
			continue
		}
		p.news("%s", n.Text)
		if err := p.notify(cut(clean(n.Text), 300)); err != nil {
			p.news("that notification could not be posted: %v", err)
			p.state.Unposted = append(p.state.Unposted, Unposted{Text: n.Text, At: p.now()})
		}
	}
}

// postLate posts the notices that an earlier run could not.
func (p *pass) postLate() {
	for len(p.state.Unposted) > 0 {
		late := p.state.Unposted[0]
		if p.now().Sub(late.At) < noticeMemory {
			text := late.At.Local().Format("Jan 2 15:04") + ": " + late.Text
			if p.notify(cut(clean(text), 300)) != nil {
				return
			}
		}
		p.state.Unposted = p.state.Unposted[1:]
	}
}

// Run merges what is ready. Every run may stop anywhere: what it knows is
// saved after each batch, and GitHub holds the rest.
func (q *Queue) Run(ctx context.Context) error {
	running, err := lock(q.runLock())
	if err != nil {
		return err
	}
	if running == nil {
		_, _ = fmt.Fprintln(q.out, "another run is going")
		return nil
	}
	defer func() { _ = running.Close() }()
	state, err := loadState(q.statePath())
	if err != nil {
		return err
	}
	p := &pass{Queue: q, state: state, excluded: map[string]Obstacle{}}
	state.LastRun = q.now().UTC()
	p.postLate()
	for goOn, batches := true, 0; goOn && err == nil && batches < batchesARun; {
		var ran bool
		goOn, ran, err = p.step(ctx)
		if ran {
			batches++
		}
		err = errors.Join(err, state.save(q.statePath()))
	}
	return err
}

// step reads the queue afresh and runs at most one batch. It returns whether
// this run goes on, and whether merge-batch.sh ran.
func (p *pass) step(ctx context.Context) (goOn, ran bool, err error) {
	if h := p.hold.read(); h != nil {
		return false, false, p.held(ctx, *h)
	}
	extra := p.state.aside()
	maps.Copy(extra, p.excluded)
	s, err := p.survey(ctx, extra)
	if err != nil {
		return false, false, err
	}
	p.state.forget(s.snap.ready())
	if len(p.state.Owed) > 0 {
		return true, false, p.settleDebts(ctx, s)
	}
	// Also with nothing ready: nobody else may be watching the run of a batch
	// that this queue merged.
	if s.main.State == "red" {
		p.tell(Notice{Key: "red:" + s.main.Commit, Text: "Nothing merges: main is " + s.main.Text})
	}
	if len(s.snap.ready()) == 0 || s.main.State != "green" {
		return false, false, nil
	}
	p.tell(s.plan.Notices...)
	if len(s.plan.Faults) > 0 {
		return true, false, p.blame(ctx, s, s.plan.Faults)
	}
	numbersNow := p.state.next(s.plan)
	if len(numbersNow) == 0 {
		return false, false, nil
	}
	batch := s.members(numbersNow)
	key := stallKey(batch, s.history.Main)
	if !p.state.mayTry(key, p.now()) {
		return false, false, nil
	}
	if busy, err := isLocked(p.mergeLock); err != nil || busy {
		return false, false, err
	}
	tried, err := p.try(ctx, batch)
	if err != nil {
		p.news("%v", err)
		p.tellStall(p.state.notStarted(key, err.Error(), p.now()))
		return false, false, nil
	}
	if len(tried.LeftOut) > 0 {
		return true, false, p.leftOut(ctx, s, batch, tried.LeftOut)
	}
	for _, m := range batch {
		delete(p.state.Skipped, m.key())
	}
	p.news("merging %s", numbers(numbersNow))
	p.state.Merging = numbersNow
	if err := p.state.save(p.statePath()); err != nil {
		return false, false, err
	}
	outcome, err := p.merge(ctx, batch)
	p.state.Merging = nil
	if err != nil {
		return false, true, err
	}
	goOn, err = p.settleBatch(ctx, s, batch, outcome, key)
	return goOn, true, err
}

// held says when the switch looks forgotten.
func (p *pass) held(ctx context.Context, h Hold) error {
	key := "hold:" + h.At.UTC().Format(time.RFC3339)
	if _, told := p.state.Told[key]; told || p.now().Sub(h.At) < holdLimit {
		return nil
	}
	snap, err := p.github.Snapshot(ctx)
	if err == nil && len(snap.ready()) > 0 {
		p.tell(Notice{Key: key, Text: fmt.Sprintf("%d ready pull request(s) wait: the stop switch is %s", len(snap.ready()), h)})
	}
	return err
}

// leftOut takes in what merge-batch.sh said before anything was started.
func (p *pass) leftOut(ctx context.Context, s survey, batch []Member, reasons map[int]string) error {
	var faults []Fault
	for _, m := range batch {
		reason, ok := reasons[m.PR]
		if !ok {
			continue
		}
		if strings.HasPrefix(reason, "it conflicts with main") {
			faults = append(faults, Fault{PR: m.PR, Reason: reason})
			continue
		}
		p.excluded[m.key()] = Obstacle{Text: reason, Passes: true}
		p.news("#%d is not in this batch: %s", m.PR, reason)
		if n := p.state.skipped(m, reason); n != nil {
			p.tell(*n)
		}
	}
	return p.blame(ctx, s, faults)
}

func (p *pass) settleBatch(ctx context.Context, s survey, batch []Member, o Outcome, key string) (goOn bool, err error) {
	if o.Merged {
		faults := p.state.merged(batch)
		p.news("merged %s as batch #%d", numbers(prsOf(batch)), o.BatchPR)
		// The marks of those are read again by the next step.
		return len(p.state.Suspects) > 0, p.blame(ctx, s, faults)
	}
	if o.Failed == "" || !p.checksSay(ctx, o.BatchPR) {
		p.news("%s did not merge, and no pull request is at fault: %s", numbers(prsOf(batch)), o.Why)
		if ctx.Err() == nil && p.hold.read() == nil {
			p.tellStall(p.state.stalled(batch, s.plan.Without(batch[0].PR), key, o.Why, p.now()))
		}
		return false, nil
	}
	p.news("%s failed as batch #%d: %s", numbers(prsOf(batch)), o.BatchPR, o.Failed)
	fault, goOn := p.state.failed(batch, o.BatchPR, o.Failed)
	if fault != nil {
		return goOn, p.blame(ctx, s, []Fault{*fault})
	}
	for _, m := range batch {
		if aside, ok := p.state.Aside[m.key()]; ok {
			p.tell(Notice{Key: "aside:" + m.key(), Text: fmt.Sprintf("Two pull requests in a row failed alone, so the checks themselves may be broken. #%d waits until a batch merges: %s", m.PR, aside.Reason)})
		}
	}
	return goOn, nil
}

func (p *pass) tellStall(n *Notice) {
	if n != nil {
		p.tell(*n)
	}
}

// checksSay tells a check that ran and failed from one that was cancelled or
// ran out of time.
func (p *pass) checksSay(ctx context.Context, batchPR int) bool {
	return slices.ContainsFunc(p.github.Checks(ctx, batchPR), func(c Check) bool { return c.State == "FAILURE" })
}

// blame takes the ready marks away, says why on each pull request, and tells a
// person.
func (p *pass) blame(ctx context.Context, s survey, faults []Fault) error {
	for _, f := range faults {
		if pr, ok := s.pr(f.PR); ok {
			p.state.Owed[pr.member().key()] = f
		}
	}
	return p.settleDebts(ctx, s)
}

// settleDebts delivers every fault that is owed. One whose call to GitHub fails
// stays owed, for the next run. The mark goes first: with it gone, nothing is
// said twice.
func (p *pass) settleDebts(ctx context.Context, s survey) error {
	for _, key := range slices.Sorted(maps.Keys(p.state.Owed)) {
		f := p.state.Owed[key]
		pr, ok := s.pr(f.PR)
		if !ok || pr.member().key() != key {
			delete(p.state.Owed, key)
			continue
		}
		if _, err := p.github.SetMark(ctx, pr.Head, notReadyDescription(f.Reason)); err != nil {
			return err
		}
		delete(p.state.Owed, key)
		p.excluded[key] = Obstacle{Text: "its mark was taken back: " + f.Reason}
		p.tell(Notice{Key: "fault:" + key, Text: fmt.Sprintf("#%d is out of the merge queue: %s", f.PR, f.Reason)})
		body := fmt.Sprintf("This pull request is out of the merge queue: %s.\n\nFix it, then mark it ready again with `scripts/merge-queue.sh ready %d`. If the cause was not this pull request, marking it again is enough.\n", quoted(f.Reason), f.PR)
		if err := p.github.Comment(ctx, f.PR, body); err != nil {
			p.news("the reason could not be written on #%d: %v", f.PR, err)
		}
	}
	return nil
}

// quoted keeps names of checks and files from being read as Markdown or as a
// mention of someone.
func quoted(reason string) string {
	return strings.NewReplacer("`", "'", "@", "(at)", "<", "(", ">", ")", "[", "(", "]", ")").Replace(clean(reason))
}

func prsOf(batch []Member) []int {
	prs := make([]int, len(batch))
	for i, m := range batch {
		prs[i] = m.PR
	}
	return prs
}

func (s survey) members(prs []int) []Member {
	members := make([]Member, len(prs))
	for i, n := range prs {
		pr, _ := s.pr(n)
		members[i] = pr.member()
	}
	return members
}
