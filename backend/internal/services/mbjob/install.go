package mbjob

import (
	"bytes"
	_ "embed" // starter.sh
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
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
	output := func(name string) func(args ...string) (string, error) {
		return func(args ...string) (string, error) {
			out, err := exec.Command(name, args...).CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%s %s: %w: %s", name, args[0], err, bytes.TrimSpace(out))
			}
			return string(out), err
		}
	}
	return &Schedule{home: home, uid: os.Getuid(), launchctl: output("launchctl"), git: output("git"), sleep: time.Sleep, find: exec.LookPath}, nil
}

// dir is the job's folder: starter.sh, the worktree source, and what is built.
// It is not mbcopy's state folder, which may hold no git checkout.
func (s *Schedule) dir() string {
	return filepath.Join(s.home, "Library", "Application Support", "psychic-homily-musicbrainz-job")
}

func (s *Schedule) plist() string {
	return filepath.Join(s.home, "Library", "LaunchAgents", label+".plist")
}

func (s *Schedule) domain() string  { return fmt.Sprintf("gui/%d", s.uid) }
func (s *Schedule) service() string { return s.domain() + "/" + label }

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
	path, err := s.path(o.Reports)
	if err != nil {
		return err
	}
	for _, dir := range []string{s.dir(), filepath.Dir(s.plist())} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	script := filepath.Join(s.dir(), "starter.sh")
	args := []string{"/bin/bash", script, o.Repo, o.Out}
	if o.Reports {
		args = append(args, "--reports")
	}
	if err := replaceFile(script, starter, 0o700); err != nil {
		return err
	}
	if err := replaceFile(s.plist(), plistXML(args, path, filepath.Join(s.dir(), "launchd-output.log"), at), 0o600); err != nil {
		return err
	}
	// launchd reads a changed entry only when it is loaded again.
	if err := s.unload(); err != nil {
		return err
	}
	_, err = s.launchctl("bootstrap", s.domain(), s.plist())
	return err
}

// path is the PATH of the job: the directories of the programs it starts, as
// they are found now. launchd's own PATH has none of them, and a login shell
// would load secrets that the job does not need.
func (s *Schedule) path(reports bool) (string, error) {
	programs := []string{"go", "git"}
	if reports {
		// The Railway CLI can be a node script.
		programs = append(programs, "railway", "node")
	}
	var dirs []string
	for _, name := range programs {
		file, err := s.find(name)
		if err != nil && name == "node" {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("the job needs %s: %w", name, err)
		}
		dirs = append(dirs, filepath.Dir(file))
	}
	// The first two help when a directory found now is gone after an upgrade.
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin")
	var once []string
	for _, dir := range dirs {
		if !slices.Contains(once, dir) {
			once = append(once, dir)
		}
	}
	return strings.Join(once, ":"), nil
}

func (s *Schedule) loaded() bool {
	_, err := s.launchctl("print", s.service())
	return err == nil
}

// unload also stops a run that is going; the next one goes on where it was.
// launchctl can return, even with an error, while such a run is still ending,
// so the result is whether the entry is gone within a minute.
func (s *Schedule) unload() error {
	if !s.loaded() {
		return nil
	}
	_, err := s.launchctl("bootout", s.service())
	for range 60 {
		if !s.loaded() {
			return nil
		}
		s.sleep(time.Second)
	}
	return errors.Join(errors.New("the job is still loaded; run this again in a minute"), err)
}

// Status says what is installed.
func (s *Schedule) Status() string {
	installed := "not installed"
	if raw, err := os.ReadFile(s.plist()); err == nil {
		installed = "installed in " + s.plist()
		if bytes.Contains(raw, []byte("<string>--reports</string>")) {
			installed += ", with reports from production"
		} else {
			installed += ", without reports"
		}
	}
	if s.loaded() {
		return installed + "; loaded"
	}
	return installed + "; not loaded"
}

// Uninstall unloads the job and deletes the files Install wrote and the job's
// worktree. The copy, the log, the reports and what was built stay.
func (s *Schedule) Uninstall() error {
	if err := s.unload(); err != nil {
		return err
	}
	for _, file := range []string{s.plist(), filepath.Join(s.dir(), "starter.sh")} {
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

func replaceFile(path string, content []byte, mode os.FileMode) error {
	fresh := path + ".new"
	if err := os.WriteFile(fresh, content, mode); err != nil {
		return err
	}
	return os.Rename(fresh, path)
}

func plistXML(args []string, path, output string, at time.Time) []byte {
	var b bytes.Buffer
	text := func(s string) string {
		var escaped bytes.Buffer
		// A bytes.Buffer returns no error.
		_ = xml.EscapeText(&escaped, []byte(s))
		return "<string>" + escaped.String() + "</string>"
	}
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n<plist version=\"1.0\">\n<dict>\n")
	fmt.Fprintf(&b, "\t<key>Label</key>%s\n", text(label))
	b.WriteString("\t<key>ProgramArguments</key><array>\n")
	for _, arg := range args {
		fmt.Fprintf(&b, "\t\t%s\n", text(arg))
	}
	b.WriteString("\t</array>\n")
	fmt.Fprintf(&b, "\t<key>EnvironmentVariables</key><dict><key>PATH</key>%s</dict>\n", text(path))
	fmt.Fprintf(&b, "\t<key>StandardOutPath</key>%s\n\t<key>StandardErrorPath</key>%s\n", text(output), text(output))
	fmt.Fprintf(&b, "\t<key>StartCalendarInterval</key><dict><key>Hour</key><integer>%d</integer><key>Minute</key><integer>%d</integer></dict>\n", at.Hour(), at.Minute())
	b.WriteString("\t<key>ProcessType</key><string>Background</string>\n\t<key>RunAtLoad</key><false/>\n</dict>\n</plist>\n")
	return b.Bytes()
}
