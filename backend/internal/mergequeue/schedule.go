package mergequeue

import (
	_ "embed" // starter.sh
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"psychic-homily-backend/internal/launchagent"
)

const (
	label = "local.psychic-homily.merge-queue"
	every = 10 * time.Minute
)

//go:embed starter.sh
var starter []byte

// Schedule installs, shows and removes the launchd entry of the queue.
type Schedule struct {
	// dir is the queue's folder. The job adds starter.sh, its worktree source
	// and what is built to it.
	dir   string
	agent launchagent.Agent
	git   func(args ...string) (string, error)
	find  func(name string) (string, error)
}

// Schedule returns the schedule of the user who runs this.
func (q *Queue) Schedule() (*Schedule, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &Schedule{dir: q.dir, git: launchagent.Program("git"), find: exec.LookPath, agent: launchagent.Agent{
		Label: label, Home: home, UID: os.Getuid(), Launchctl: launchagent.Program("launchctl"), Sleep: time.Sleep,
		Patience: int((stopLimit + time.Minute).Seconds()),
	}}, nil
}

// Install writes the starter and the launchd entry, and loads it. Installing
// again replaces both. repo is the main checkout, in which the job fetches.
func (s *Schedule) Install(repo string) error {
	// A linked worktree has a file there, and is removed sooner or later.
	if info, err := os.Stat(filepath.Join(repo, ".git")); !filepath.IsAbs(repo) || err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a main git checkout", repo)
	}
	path, err := launchagent.Path(s.find, []string{"go", "git", "gh", "jq"})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	script := filepath.Join(s.dir, "starter.sh")
	if err := launchagent.ReplaceFile(script, starter, 0o700); err != nil {
		return err
	}
	return s.agent.Load(launchagent.Entry{Args: []string{"/bin/bash", script, repo}, Path: path, Output: "/dev/null", Every: every, StopTime: int(stopLimit.Seconds())})
}

// Status says whether the job is installed, and whether its last runs failed. A
// terminal can have a sign-in and tools that launchd's runs lack, so nothing
// else that a person sees there shows it.
func (s *Schedule) Status() string {
	_, err := os.Stat(s.agent.Plist())
	switch installed, loaded := err == nil, s.agent.Loaded(); {
	case installed && loaded && s.failures() > 1:
		return fmt.Sprintf("FAILING, %d run(s) in a row ended with an error, so nothing merges: see %s", s.failures(), filepath.Join(s.dir, "merge-queue.log"))
	case installed && loaded:
		return fmt.Sprintf("runs every %d minutes", int(every.Minutes()))
	case installed:
		return "installed, but launchd does not run it; install it again"
	case loaded:
		return "launchd runs it, but its file is gone; install it again, or uninstall it"
	}
	return "not installed"
}

// failures is how many runs in a row failed, as starter.sh counts them.
func (s *Schedule) failures() int {
	raw, err := os.ReadFile(filepath.Join(s.dir, "failures"))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 0
	}
	return n
}

// Uninstall unloads the job, which first stops a batch that is running, and
// deletes what Install wrote and the job's worktree. The switch, the log and
// what the queue remembers stay.
func (s *Schedule) Uninstall() error {
	if err := s.agent.Unload(); err != nil {
		return err
	}
	for _, file := range []string{s.agent.Plist(), filepath.Join(s.dir, "starter.sh")} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	source := filepath.Join(s.dir, "source")
	if _, err := os.Lstat(source); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// Without --force, git refuses a worktree that someone changed.
	if _, err := s.git("-C", source, "worktree", "remove", source); err != nil {
		return fmt.Errorf("the job is gone, but not its worktree %s, which can be deleted by hand: %w", source, err)
	}
	return nil
}
