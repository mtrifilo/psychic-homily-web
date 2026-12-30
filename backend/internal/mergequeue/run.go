package mergequeue

import (
	"cmp"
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
	// blockLimit is more than any wait that ends by itself: a full CI run on
	// main, or a batch that someone merges by hand.
	blockLimit = 2 * time.Hour
)

func (q *Queue) logPath() string      { return filepath.Join(q.dir, "merge-queue.log") }
func (q *Queue) batchLogPath() string { return filepath.Join(q.dir, "last-batch.log") }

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
	if err := p.forgetMerging(); err != nil {
		return err
	}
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

// forgetMerging clears Merging once no merge-batch.sh runs any more. A script
// that was killed can leave a gh behind that still merges.
func (p *pass) forgetMerging() error {
	busy, err := isLocked(p.mergeLock)
	if err == nil && !busy {
		p.state.Merging = nil
	}
	return err
}

// step reads the queue afresh and runs at most one batch. It returns whether
// this run goes on, and whether merge-batch.sh ran.
func (p *pass) step(ctx context.Context) (goOn, ran bool, err error) {
	if h := p.hold.read(); h != nil {
		return false, false, p.held(ctx, *h)
	}
	extra := p.state.obstacles()
	maps.Copy(extra, p.excluded)
	s, err := p.survey(ctx, extra)
	if err != nil {
		return false, false, err
	}
	p.state.forget(s.snap.ready())
	if p.state.Unsure != nil {
		return true, false, p.settleUnsure(ctx)
	}
	if len(p.state.Owed) > 0 {
		return true, false, p.settleDebts(ctx, s)
	}
	p.tellRed(s.main)
	switch {
	case len(s.snap.ready()) == 0 || s.main.State == "red":
		p.state.Block = Block{}
		return false, false, nil
	case s.main.State != "green":
		p.blocked("main is " + s.main.Text)
		return false, false, nil
	}
	p.tell(s.plan.Notices...)
	if len(s.plan.Faults) > 0 {
		return true, false, p.blame(ctx, s, s.plan.Faults)
	}
	numbersNow := p.state.next(s.plan)
	if len(numbersNow) == 0 {
		p.state.Block = Block{}
		return p.state.letOut(p.now()), false, nil
	}
	batch := s.members(numbersNow)
	key := stallKey(batch, s.history.Main)
	if !p.state.mayTry(key, p.now()) {
		p.state.Block = Block{}
		// Others may have come since it was last tried.
		if len(batch) == 1 && p.state.Stall.Count >= stallsInARow && s.plan.Without(batch[0].PR) {
			p.tell(*p.state.park(batch[0], noVerdict+p.state.Stall.Why, p.now()))
			return true, false, nil
		}
		return p.state.letOut(p.now()), false, nil
	}
	busy, err := isLocked(p.mergeLock)
	if err != nil {
		return false, false, err
	}
	if busy {
		p.blocked("a merge-batch.sh that this run did not start holds the merge lock")
		return false, false, nil
	}
	p.state.Block = Block{}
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
	if err = errors.Join(err, p.forgetMerging()); err != nil {
		return false, true, err
	}
	return p.settleBatch(ctx, s, batch, outcome, key), true, nil
}

// blocked tells a person when nothing has merged for long for one reason that
// should have passed.
func (p *pass) blocked(why string) {
	if p.state.blockedFor(why, blockLimit, p.now()) {
		p.tell(Notice{Key: "block:" + p.state.Block.Since.UTC().Format(time.RFC3339) + why, Text: "Ready pull requests have waited for more than two hours: " + why})
	}
}

// settleUnsure finds out what became of a batch whose merge nobody saw end.
func (p *pass) settleUnsure(ctx context.Context) error {
	u := p.state.Unsure
	found, err := p.github.Pulls(ctx, []int{u.BatchPR})
	if err != nil {
		return err
	}
	p.state.Unsure = nil
	if found[u.BatchPR].State == "MERGED" {
		p.state.merged(u.Members)
		p.news("merged %s as batch #%d after all", numbers(prsOf(u.Members)), u.BatchPR)
		return nil
	}
	p.tell(Notice{Key: fmt.Sprintf("unsure:%d", u.BatchPR), Text: fmt.Sprintf("Origin stopped answering while batch #%d merged, and it is not merged now. Close it if it is still open", u.BatchPR)})
	return nil
}

// tellRed gives each red commit of main one notice, also with nothing ready:
// nobody else may be watching the run of a batch that this queue merged.
func (p *pass) tellRed(main Verdict) {
	if main.State == "red" {
		p.tell(Notice{Key: "red:" + main.Commit, Text: "Nothing merges: main is " + main.Text})
	}
}

// held says when main turns red behind the switch, and when the switch looks
// forgotten.
func (p *pass) held(ctx context.Context, h Hold) error {
	main, err := p.github.Main(ctx)
	if err != nil {
		return err
	}
	p.tellRed(main)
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

// settleBatch takes in how a batch ended and returns whether this run goes on.
// It only notes a fault: the next step reads the marks again before one goes,
// since a batch takes long enough for its author to act.
func (p *pass) settleBatch(ctx context.Context, s survey, batch []Member, o Outcome, key string) (goOn bool) {
	names := numbers(prsOf(batch))
	for i, text := range o.Warnings {
		notice := Notice{Key: fmt.Sprintf("warning:%d:%d", o.BatchPR, i), Text: fmt.Sprintf("After batch #%d: %s", o.BatchPR, text)}
		// This one comes back with every batch until someone acts.
		if strings.HasPrefix(text, "main checkout ") {
			notice.Key = "checkout:" + p.now().UTC().Format(time.DateOnly)
		}
		p.tell(notice)
	}
	switch {
	case o.Merged:
		p.state.merged(batch)
		p.news("merged %s as batch #%d %s", names, o.BatchPR, o.Commit)
		return len(p.state.Suspects) > 0
	case o.Unsure:
		p.state.Unsure = &Unsure{BatchPR: o.BatchPR, Members: batch}
		p.news("%s: %s", names, o.Why)
		return false
	}
	why, failed := o.Why, false
	if o.Failed != "" {
		why, failed = p.verdict(ctx, o)
	}
	if !failed {
		p.news("%s did not merge, and no pull request is at fault: %s", names, why)
		if ctx.Err() == nil && p.hold.read() == nil {
			p.tellStall(p.state.stalled(batch, s.plan.Without(batch[0].PR), key, why, p.now()))
		}
		return false
	}
	p.news("%s failed as batch #%d: %s", names, o.BatchPR, o.Failed)
	fault, aside, goOn := p.state.failed(batch, o.BatchPR, o.Failed, p.now())
	if fault != nil {
		p.state.Owed[batch[0].key()] = *fault
	}
	p.tellStall(aside)
	return goOn
}

func (p *pass) tellStall(n *Notice) {
	if n != nil {
		p.tell(*n)
	}
}

// verdict says whether the checks of a batch are evidence against its members.
// One that was cancelled or ran out of time is none, and neither is one that a
// pull request from a fork on the same commit can have failed.
func (p *pass) verdict(ctx context.Context, o Outcome) (why string, failed bool) {
	snap, err := p.github.Snapshot(ctx)
	if err != nil {
		return "whose checks failed could not be read: " + err.Error(), false
	}
	closed, err := p.github.Pulls(ctx, []int{o.BatchPR})
	if err != nil {
		return "whose checks failed could not be read: " + err.Error(), false
	}
	strangers := cmp.Or(o.Strangers, snap.strangers(closed[o.BatchPR].Head))
	if strangers != "" {
		text := fmt.Sprintf("batch #%d failed: %s%s", o.BatchPR, o.Failed, strangers)
		p.tell(Notice{Key: fmt.Sprintf("strangers:%d", o.BatchPR), Text: "Someone else's pull request can have stopped the queue: " + text})
		return text, false
	}
	checks, err := p.github.Checks(ctx, o.BatchPR)
	if err != nil {
		return "its checks could not be read: " + err.Error(), false
	}
	return o.Why, slices.ContainsFunc(checks, func(c Check) bool { return c.State == "FAILURE" })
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
// stays owed, for the next run. Then the mark may be gone already, if only the
// answer was lost.
func (p *pass) settleDebts(ctx context.Context, s survey) error {
	for _, key := range slices.Sorted(maps.Keys(p.state.Owed)) {
		f := p.state.Owed[key]
		pr, ok := s.pr(f.PR)
		text := notReadyDescription(f.Reason)
		switch {
		case ok && pr.member().key() == key:
			if _, err := p.github.SetMark(ctx, pr.Head, text); err != nil {
				return err
			}
		case !ok || notReadyPrefix+pr.TakenBack != text:
			delete(p.state.Owed, key)
			continue
		}
		delete(p.state.Owed, key)
		p.excluded[key] = Obstacle{Text: "its mark was taken back: " + f.Reason}
		p.tell(Notice{Key: "fault:" + key, Text: fmt.Sprintf("#%d is out of the merge queue: %s", f.PR, f.Reason)})
		body := fmt.Sprintf("This pull request is out of the merge queue: %s.\n\nFix it, then mark it ready again with `scripts/merge-queue.sh ready %d --head <reviewed sha>`. If the cause was not this pull request, marking it again is enough.\n", quoted(f.Reason), f.PR)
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
