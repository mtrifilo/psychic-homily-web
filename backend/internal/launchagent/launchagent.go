// Package launchagent writes, loads and removes a launchd entry of the user who
// runs it: a job that this Mac starts on a schedule.
package launchagent

import (
	"bytes"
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

// Agent is one launchd entry, installed or not.
type Agent struct {
	Label string
	Home  string
	UID   int
	// Launchctl runs that program and returns what it prints.
	Launchctl func(args ...string) (string, error)
	Sleep     func(time.Duration)
	// Patience is how many seconds Unload waits for a run to end.
	Patience int
}

// Entry is what launchd runs, and when.
type Entry struct {
	Args []string
	// Path is the job's PATH; see Path.
	Path string
	// Output receives what the job prints.
	Output string
	// Every starts the job at that interval; when it is 0, At gives the local
	// time of day. launchd starts no second run beside one that is going.
	Every time.Duration
	At    time.Time
	// StopTime is how many seconds a run that is stopped gets before launchd
	// kills it; 0 leaves launchd's own limit, 20 seconds.
	StopTime int
}

// Plist is the file that holds the entry.
func (a Agent) Plist() string {
	return filepath.Join(a.Home, "Library", "LaunchAgents", a.Label+".plist")
}

func (a Agent) domain() string { return fmt.Sprintf("gui/%d", a.UID) }

// Service is launchd's name for the entry.
func (a Agent) Service() string { return a.domain() + "/" + a.Label }

// Load writes the entry and loads it, in place of one that is there.
func (a Agent) Load(e Entry) error {
	if err := os.MkdirAll(filepath.Dir(a.Plist()), 0o700); err != nil {
		return err
	}
	if err := ReplaceFile(a.Plist(), e.xml(a.Label), 0o600); err != nil {
		return err
	}
	// launchd reads a changed entry only when it is loaded again.
	if err := a.Unload(); err != nil {
		return err
	}
	_, err := a.Launchctl("bootstrap", a.domain(), a.Plist())
	return err
}

// Loaded says whether launchd knows the entry.
func (a Agent) Loaded() bool {
	_, err := a.Launchctl("print", a.Service())
	return err == nil
}

// Unload also stops a run that is going. launchctl can return, even with an
// error, while such a run is still ending, so the result is whether the entry
// is gone within the agent's patience.
func (a Agent) Unload() error {
	if !a.Loaded() {
		return nil
	}
	_, err := a.Launchctl("bootout", a.Service())
	for range a.Patience {
		if !a.Loaded() {
			return nil
		}
		a.Sleep(time.Second)
	}
	return errors.Join(errors.New("the job is still loaded; run this again in a minute"), err)
}

// Path is the PATH for a job: the directories of the programs it starts, as
// they are found now. launchd's own PATH has none of them, and a login shell
// would load secrets that the job does not need. A program in optional may be
// missing.
func Path(find func(name string) (string, error), programs []string, optional ...string) (string, error) {
	var dirs []string
	for _, name := range slices.Concat(programs, optional) {
		file, err := find(name)
		if err != nil && slices.Contains(optional, name) {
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

// Program returns a function that runs a program and returns what it prints.
func Program(name string) func(args ...string) (string, error) {
	return func(args ...string) (string, error) {
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			err = fmt.Errorf("%s %s: %w: %s", name, args[0], err, bytes.TrimSpace(out))
		}
		return string(out), err
	}
}

// ReplaceFile writes a file that is never seen half written.
func ReplaceFile(path string, content []byte, mode os.FileMode) error {
	fresh := path + ".new"
	if err := os.WriteFile(fresh, content, mode); err != nil {
		return err
	}
	return os.Rename(fresh, path)
}

func (e Entry) xml(label string) []byte {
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
	for _, arg := range e.Args {
		fmt.Fprintf(&b, "\t\t%s\n", text(arg))
	}
	b.WriteString("\t</array>\n")
	fmt.Fprintf(&b, "\t<key>EnvironmentVariables</key><dict><key>PATH</key>%s</dict>\n", text(e.Path))
	fmt.Fprintf(&b, "\t<key>StandardOutPath</key>%s\n\t<key>StandardErrorPath</key>%s\n", text(e.Output), text(e.Output))
	if e.Every > 0 {
		fmt.Fprintf(&b, "\t<key>StartInterval</key><integer>%d</integer>\n", int(e.Every.Seconds()))
	} else {
		fmt.Fprintf(&b, "\t<key>StartCalendarInterval</key><dict><key>Hour</key><integer>%d</integer><key>Minute</key><integer>%d</integer></dict>\n", e.At.Hour(), e.At.Minute())
	}
	if e.StopTime > 0 {
		fmt.Fprintf(&b, "\t<key>ExitTimeOut</key><integer>%d</integer>\n", e.StopTime)
	}
	b.WriteString("\t<key>ProcessType</key><string>Background</string>\n\t<key>RunAtLoad</key><false/>\n</dict>\n</plist>\n")
	return b.Bytes()
}
