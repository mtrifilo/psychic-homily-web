package mergequeue

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// scriptLimit is more than merge-batch.sh needs, so reaching it means that
	// it hangs. It polls for 15 minutes.
	scriptLimit = 40 * time.Minute
	// marksLimit bounds one look at the marks. Two of them take less time than
	// the checks of a batch.
	marksLimit = 30 * time.Second
)

// These lines are the interface with merge-batch.sh.
var (
	leftOutLine = regexp.MustCompile(`^#([0-9]+) left out: (.*)$`)
	batchLine   = regexp.MustCompile(`^batch PR #([0-9]+), waiting for its checks$`)
	failedLine  = regexp.MustCompile(`^batch #[0-9]+ failed: (.*)$`)
	mergedLine  = regexp.MustCompile(`^(?:MERGED batch #[0-9]+ as ([0-9a-f]+)|batch #[0-9]+ did merge; the run stopped after it)`)
	warningLine = regexp.MustCompile(`^(?:WARNING: |main checkout not updated: |#[0-9]+ is in main, but GitHub still shows it as )`)
	// gh says this after the reason, when the script closes its batch.
	closedLine = regexp.MustCompile(`^\S+ Closed pull request `)
)

// exitUnsure is the script's exit code when origin stopped answering while it
// merged.
const exitUnsure = 2

// Outcome is what one run of merge-batch.sh did.
type Outcome struct {
	Merged bool
	// Commit is the merge commit, empty when the script did not name it.
	Commit string
	// Unsure says that nobody knows whether it merged.
	Unsure bool
	// BatchPR is the number of the batch's own pull request, 0 before it has
	// one.
	BatchPR int
	// Failed names the failed checks, empty when none was the reason.
	Failed  string
	LeftOut map[int]string
	// Warnings are for a person, after a merge.
	Warnings []string
	// Strangers names pull requests from forks on the batch's own commit, or is
	// empty. Then a failed check can be theirs.
	Strangers string
	// Why is its last line of its own, or why it was stopped.
	Why string
}

func (o *Outcome) read(line string) {
	if m := leftOutLine.FindStringSubmatch(line); m != nil {
		n, _ := strconv.Atoi(m[1])
		o.LeftOut[n] = m[2]
	} else if m := batchLine.FindStringSubmatch(line); m != nil {
		o.BatchPR, _ = strconv.Atoi(m[1])
	} else if m := failedLine.FindStringSubmatch(line); m != nil {
		o.Failed = m[1]
	} else if m := mergedLine.FindStringSubmatch(line); m != nil {
		o.Merged, o.Commit = true, m[1]
	} else if warningLine.MatchString(line) {
		o.Warnings = append(o.Warnings, line)
	}
	if line != "" && !closedLine.MatchString(line) {
		o.Why = line
	}
}

func (q *Queue) script(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "bash", append([]string{filepath.Join(q.repo, "scripts", "merge-batch.sh")}, args...)...)
	cmd.Dir = q.repo
	// On this signal it closes its batch pull request and deletes the branch.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = endLimit
	return cmd
}

// batchArgs name each head that was marked, so the script leaves out a pull
// request that got another one.
func batchArgs(batch []Member) []string {
	args := make([]string, len(batch))
	for i, m := range batch {
		args[i] = fmt.Sprintf("%d@%s", m.PR, m.Head)
	}
	return args
}

// try asks merge-batch.sh what it would do, which changes nothing.
func (q *Queue) try(ctx context.Context, batch []Member) (Outcome, error) {
	ctx, cancel := context.WithTimeout(ctx, scriptLimit)
	defer cancel()
	o := Outcome{LeftOut: map[int]string{}}
	out, err := q.script(ctx, append([]string{"--dry-run"}, batchArgs(batch)...)...).CombinedOutput()
	for line := range strings.Lines(string(out)) {
		o.read(clean(line))
	}
	// Only these are taken out of the plan, so the caller cannot ask for ever.
	maps.DeleteFunc(o.LeftOut, func(n int, _ string) bool { return !slices.Contains(prsOf(batch), n) })
	if err != nil && len(o.LeftOut) == 0 {
		return o, fmt.Errorf("merge-batch.sh --dry-run: %w: %s", err, o.Why)
	}
	return o, nil
}

// merge runs merge-batch.sh for exactly this batch and stops it, before it
// merges, when the switch goes on or when the batch is not what was planned:
// one was left out or lost its mark. A stop that comes once the merge itself
// has begun is too late, and the outcome is then a merge.
func (q *Queue) merge(ctx context.Context, batch []Member) (Outcome, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	ctx, cancel := context.WithTimeoutCause(ctx, scriptLimit, errors.New("merge-batch.sh hangs"))
	defer cancel()

	o := Outcome{LeftOut: map[int]string{}}
	// The whole output of the last batch, for a person who looks into it.
	record, err := os.OpenFile(q.batchLogPath(), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return o, err
	}
	defer func() { _ = record.Close() }()
	cmd := q.script(ctx, batchArgs(batch)...)
	output, input := io.Pipe()
	cmd.Stdout, cmd.Stderr = input, input
	if err := cmd.Start(); err != nil {
		return o, err
	}
	begun := make(chan struct{})
	begin := sync.OnceFunc(func() { close(begun) })
	var watchers sync.WaitGroup
	watchers.Add(2)
	go func() {
		defer watchers.Done()
		q.watchSwitch(ctx, stop)
	}()
	var seen []Snapshot
	go func() {
		defer watchers.Done()
		q.watchMarks(ctx, batch, begun, stop, func(s Snapshot) { seen = append(seen, s) })
	}()
	read := make(chan struct{})
	go func() {
		defer close(read)
		lines := bufio.NewScanner(output)
		for lines.Scan() {
			line := clean(lines.Text())
			_, _ = fmt.Fprintln(record, line)
			o.read(line)
			if leftOutLine.MatchString(line) {
				stop(errors.New("the batch was not the planned one: " + line))
			}
			if batchLine.MatchString(line) {
				begin()
			}
		}
		// A line too long to scan must not block the script.
		_, _ = io.Copy(io.Discard, output)
	}()
	err = cmd.Wait()
	_ = input.Close()
	<-read
	cause := context.Cause(ctx)
	stop(nil)
	watchers.Wait()
	if o.Merged {
		return o, nil
	}
	if cmd.ProcessState.ExitCode() == exitUnsure {
		o.Unsure = true
		return o, nil
	}
	for _, s := range seen {
		if i := slices.IndexFunc(s.Open, func(p PR) bool { return p.Number == o.BatchPR }); i >= 0 && o.Strangers == "" {
			o.Strangers = s.strangers(s.Open[i].Head)
		}
	}
	if cause != nil {
		o.Failed, o.Why = "", cause.Error()
	} else if err == nil {
		return o, errors.New("merge-batch.sh ended well but reported no merge")
	}
	return o, nil
}

// watchSwitch calls stop when the stop switch goes on.
func (q *Queue) watchSwitch(ctx context.Context, stop context.CancelCauseFunc) {
	tick := time.NewTicker(q.holdEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if h := q.hold.read(); h != nil {
				stop(errors.New("the stop switch is " + h.String()))
				return
			}
		}
	}
}

// watchMarks calls stop when a member of the batch is not marked any more. It
// looks when the batch begins, and then again and again.
func (q *Queue) watchMarks(ctx context.Context, batch []Member, begun <-chan struct{}, stop context.CancelCauseFunc, saw func(Snapshot)) {
	select {
	case <-ctx.Done():
		return
	case <-begun:
	}
	tick := time.NewTicker(q.marksEvery)
	defer tick.Stop()
	for {
		if err := q.stillMarked(ctx, batch, saw); err != nil {
			stop(err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (q *Queue) stillMarked(ctx context.Context, batch []Member, saw func(Snapshot)) error {
	read := func() (Snapshot, error) {
		ctx, cancel := context.WithTimeout(ctx, marksLimit)
		defer cancel()
		return q.github.Snapshot(ctx)
	}
	snap, err := read()
	if err != nil {
		snap, err = read()
	}
	if err != nil {
		return fmt.Errorf("the marks could not be read again: %w", err)
	}
	saw(snap)
	for _, m := range batch {
		if !slices.ContainsFunc(snap.ready(), func(p PR) bool { return p.member().key() == m.key() }) {
			return fmt.Errorf("#%d is not marked ready any more", m.PR)
		}
	}
	return nil
}
