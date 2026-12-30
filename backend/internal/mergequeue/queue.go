package mergequeue

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// endLimit is how long merge-batch.sh gets to close its batch once it was told
// to stop. Once its merge has begun it ignores that and finishes.
const endLimit = 5 * time.Minute

// Queue is the merge queue of this machine.
type Queue struct {
	// dir holds the switch, the state and the log.
	dir string
	// repo is the checkout whose merge-batch.sh runs.
	repo      string
	mergeLock string
	hold      stopSwitch
	github    GitHub
	git       Git
	out       io.Writer
	notify    func(text string) error
	now       func() time.Time

	holdEvery, marksEvery time.Duration
}

// New returns the queue as seen from a checkout.
func New(repo string, out io.Writer) (*Queue, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, "Library", "Application Support", "psychic-homily-merge-queue")
	return &Queue{
		dir: dir, repo: repo,
		// merge-batch.sh spells this path too.
		mergeLock: filepath.Join(home, ".claude", "psy-merge.lock"),
		hold:      stopSwitch{path: filepath.Join(dir, "hold.json")},
		github:    GitHub{dir: repo}, git: Git{dir: repo},
		out: out, notify: postNotification, now: time.Now,
		holdEvery: 2 * time.Second, marksEvery: time.Minute,
	}, nil
}

func (q *Queue) statePath() string { return filepath.Join(q.dir, "state.json") }
func (q *Queue) runLock() string   { return filepath.Join(q.dir, "run.lock") }

func postNotification(text string) error { return postWithin(10*time.Second, text) }

// postWithin passes the text as an argument, never as script. It needs a limit:
// the caller holds the run lock, and while that is held nothing merges.
func postWithin(limit time.Duration, text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return exec.CommandContext(ctx, "osascript", "-e", "on run argv",
		"-e", `display notification (item 1 of argv) with title "Merge queue"`, "-e", "end run", text).Run()
}
