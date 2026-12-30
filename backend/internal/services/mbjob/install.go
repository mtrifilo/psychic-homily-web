package mbjob

import (
	"bytes"
	_ "embed" // starter.sh
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"psychic-homily-backend/internal/launchagent"
)

const label = "local.psychic-homily.musicbrainz-copy"

//go:embed starter.sh
var starter []byte

// Schedule installs, shows and removes the launchd entry.
type Schedule struct {
	home string
	uid  int
	// launchctl and git run those programs and return what they print.
	launchctl func(args ...string) (string, error)
	git       func(args ...string) (string, error)
	sleep     func(time.Duration)
	// find returns the full path of a program.
	find func(name string) (string, error)
}

// NewSchedule returns the schedule of the user who runs this.
func NewSchedule() (*Schedule, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &Schedule{home: home, uid: os.Getuid(), launchctl: launchagent.Program("launchctl"), git: launchagent.Program("git"), sleep: time.Sleep, find: exec.LookPath}, nil
}

// dir is the job's folder: starter.sh, the worktree source, and what is built.
// It is not mbcopy's state folder, which may hold no git checkout.
func (s *Schedule) dir() string {
	return filepath.Join(s.home, "Library", "Application Support", "psychic-homily-musicbrainz-job")
}

func (s *Schedule) agent() launchagent.Agent {
	return launchagent.Agent{Label: label, Home: s.home, UID: s.uid, Launchctl: s.launchctl, Sleep: s.sleep, Patience: 60}
}

// Options are the choices of an install.
type Options struct {
	// Repo is the main checkout; Out is an existing directory for the log and
	// the reports.
	Repo, Out string
	// At is the local time of day, HH:MM.
	At string
	// Reports turns on the dry runs against production.
	Reports bool
}

// Install writes the starter and the launchd entry, and loads it. Installing
// again replaces both.
func (s *Schedule) Install(o Options) error {
	at, err := time.Parse("15:04", o.At)
	if err != nil {
		return fmt.Errorf("the time must be HH:MM on a 24-hour clock, not %q", o.At)
	}
	if !filepath.IsAbs(o.Repo) || !filepath.IsAbs(o.Out) {
		return errors.New("the checkout and the output directory must be absolute paths")
	}
	// A linked worktree has a file there, and is removed sooner or later.
	if info, err := os.Stat(filepath.Join(o.Repo, ".git")); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a main git checkout", o.Repo)
	}
	if info, err := os.Stat(o.Out); err != nil || !info.IsDir() {
		return fmt.Errorf("the output directory %s does not exist", o.Out)
	}
	programs, optional := []string{"go", "git"}, []string(nil)
	if o.Reports {
		// The Railway CLI can be a node script.
		programs, optional = append(programs, "railway"), []string{"node"}
	}
	path, err := launchagent.Path(s.find, programs, optional...)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir(), 0o700); err != nil {
		return err
	}
	script := filepath.Join(s.dir(), "starter.sh")
	args := []string{"/bin/bash", script, o.Repo, o.Out}
	if o.Reports {
		args = append(args, "--reports")
	}
	if err := launchagent.ReplaceFile(script, starter, 0o700); err != nil {
		return err
	}
	return s.agent().Load(launchagent.Entry{Args: args, Path: path, Output: filepath.Join(s.dir(), "launchd-output.log"), At: at})
}

// Status says what is installed.
func (s *Schedule) Status() string {
	installed := "not installed"
	if raw, err := os.ReadFile(s.agent().Plist()); err == nil {
		installed = "installed in " + s.agent().Plist()
		if bytes.Contains(raw, []byte("<string>--reports</string>")) {
			installed += ", with reports from production"
		} else {
			installed += ", without reports"
		}
	}
	if s.agent().Loaded() {
		return installed + "; loaded"
	}
	return installed + "; not loaded"
}

// Uninstall unloads the job and deletes the files Install wrote and the job's
// worktree. The copy, the log, the reports and what was built stay.
func (s *Schedule) Uninstall() error {
	if err := s.agent().Unload(); err != nil {
		return err
	}
	for _, file := range []string{s.agent().Plist(), filepath.Join(s.dir(), "starter.sh")} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	source := filepath.Join(s.dir(), "source")
	if _, err := os.Lstat(source); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// Without --force, git refuses a worktree that someone changed.
	if _, err := s.git("-C", source, "worktree", "remove", source); err != nil {
		return fmt.Errorf("the job is gone, but not its worktree %s, which can be deleted by hand: %w", source, err)
	}
	return nil
}
