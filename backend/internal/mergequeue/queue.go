package mergequeue

import (
	"io"
	"os"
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
		out: out, now: time.Now,
		holdEvery: 2 * time.Second, marksEvery: time.Minute,
	}, nil
}

func (q *Queue) runLock() string { return filepath.Join(q.dir, "run.lock") }
