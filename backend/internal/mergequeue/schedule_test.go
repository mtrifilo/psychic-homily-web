package mergequeue

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"psychic-homily-backend/internal/launchagent"
)

// newSchedule never reaches the real launchctl or the real home folder.
func newSchedule(t *testing.T) (*Schedule, *[]string) {
	calls, loaded := &[]string{}, false
	return &Schedule{
		dir: t.TempDir(), find: func(name string) (string, error) { return "/tools/" + name + "/" + name, nil },
		git: func(args ...string) (string, error) {
			*calls = append(*calls, "git "+strings.Join(args, " "))
			return "", nil
		},
		agent: launchagent.Agent{Label: label, Home: t.TempDir(), UID: 501, Patience: 3, Sleep: func(time.Duration) {}, Launchctl: func(args ...string) (string, error) {
			*calls = append(*calls, args[0])
			if args[0] == "print" && !loaded {
				return "", errors.New("no such service")
			}
			if args[0] != "print" {
				loaded = args[0] == "bootstrap"
			}
			return "", nil
		}},
	}, calls
}

func TestSchedule(t *testing.T) {
	s, calls := newSchedule(t)
	repo := filepath.Join(t.TempDir(), "a & b")
	if err := s.Install(repo); err == nil || len(*calls) != 0 {
		t.Errorf("installed for a folder that is no checkout: %v, %q", err, *calls)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Install(repo); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.agent.Plist())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<key>StartInterval</key><integer>600</integer>", "<key>ExitTimeOut</key><integer>360</integer>", "<string>/dev/null</string>",
		"<string>" + strings.ReplaceAll(repo, "&", "&amp;") + "</string>", "<string>/tools/go:/tools/git:/tools/gh:/tools/jq:/opt/homebrew/bin:"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the entry lacks %q:\n%s", want, raw)
		}
	}
	if _, err := exec.LookPath("plutil"); err == nil {
		if out, err := exec.Command("plutil", "-lint", s.agent.Plist()).CombinedOutput(); err != nil {
			t.Errorf("plutil: %s", out)
		}
	}
	if got := s.Status(); got != "runs every 10 minutes" {
		t.Error(got)
	}
	for text, want := range map[string]string{"3\n": "FAILING, 3 run(s) in a row", "0\n": "runs every 10 minutes"} {
		if err := os.WriteFile(filepath.Join(s.dir, "failures"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := s.Status(); !strings.HasPrefix(got, want) {
			t.Errorf("after %q: %s", text, got)
		}
	}
	source := filepath.Join(s.dir, "source")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	*calls = nil
	if err := s.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"print", "bootout", "print", "git -C " + source + " worktree remove " + source}; !slices.Equal(*calls, want) {
		t.Errorf("calls %q, want %q", *calls, want)
	}
	if got := s.Status(); got != "not installed" {
		t.Error(got)
	}
}

// installed puts the starter into the folder of the world's queue, beside
// stand-ins for go, osascript and caffeinate. "go build -o FILE PACKAGE" makes
// a queue that records the code it was built from.
func (w *world) installed() {
	w.Helper()
	bin := filepath.Join(os.Getenv("FAKE_DIR"), "bin")
	if err := os.MkdirAll(w.q.dir, 0o700); err != nil {
		w.Fatal(err)
	}
	for path, text := range map[string]string{
		filepath.Join(w.q.dir, "starter.sh"): string(starter),
		filepath.Join(bin, "go"): `#!/bin/bash
[ ! -e "$FAKE_DIR/broken" ] || exit 1
mkdir -p "$(dirname "$3")"
printf '#!/bin/bash\necho "%s in $PWD: $*" >>"$FAKE_DIR/ran"\n[ ! -e "$FAKE_DIR/hang" ] || exec /bin/sleep 60\n' "$(cat version)" >"$3"
chmod +x "$3"
`,
		filepath.Join(bin, "osascript"):  "#!/bin/bash\necho notice >>\"$FAKE_DIR/told\"\n",
		filepath.Join(bin, "caffeinate"): "#!/bin/bash\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			w.Fatal(err)
		}
	}
	w.version("one")
}

func (w *world) starter() *exec.Cmd {
	return exec.Command("/bin/bash", filepath.Join(w.q.dir, "starter.sh"), w.work)
}

func (w *world) file(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		w.Fatal(err)
	}
	return string(raw)
}

func TestStarter_RunsTheLatestMain(t *testing.T) {
	w := newWorld(t)
	w.installed()
	ran := filepath.Join(os.Getenv("FAKE_DIR"), "ran")
	tracked := w.run("rev-parse", "refs/remotes/origin/main")
	if err := w.starter().Run(); err != nil {
		t.Fatalf("%v: %s", err, w.file(filepath.Join(w.q.dir, "last-output.log")))
	}
	w.version("two")
	// What an interrupted checkout can leave.
	source := filepath.Join(w.q.dir, "source")
	if err := os.Remove(filepath.Join(source, "shared.txt")); err != nil {
		t.Fatal(err)
	}
	if err := w.starter().Run(); err != nil {
		t.Fatal(err)
	}
	in := " in " + filepath.Join(source, "backend") + ": run\n"
	if got, want := w.file(ran), "one"+in+"two"+in; got != want {
		t.Errorf("ran %q, want %q", got, want)
	}
	if w.file(filepath.Join(source, "shared.txt")) == "" {
		t.Error("a file that was missing was not restored")
	}
	if head := w.run("rev-parse", "HEAD"); head != w.start {
		t.Error("the main checkout moved")
	}
	if now := w.run("rev-parse", "refs/remotes/origin/main"); now != tracked {
		t.Error("a ref that other sessions fetch into moved")
	}
}

func TestStarter_FailuresAreToldOnceADay(t *testing.T) {
	w := newWorld(t)
	w.installed()
	broken := filepath.Join(os.Getenv("FAKE_DIR"), "broken")
	if err := os.WriteFile(broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 7 {
		if w.starter().Run() == nil {
			t.Fatal("a failed build passed")
		}
	}
	told := filepath.Join(os.Getenv("FAKE_DIR"), "told")
	if log := w.file(w.q.logPath()); strings.Count(log, "\n") != 2 || !strings.Contains(log, "run failed, 6 in a row: the queue does not build at origin/main") {
		t.Errorf("the log holds:\n%s", log)
	}
	if got := w.file(told); got != "notice\n" {
		t.Errorf("notifications: %q", got)
	}
	// A day later it is said again.
	if err := os.WriteFile(filepath.Join(w.q.dir, "failures"), []byte("149\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w.starter().Run() == nil || w.file(told) != "notice\nnotice\n" {
		t.Errorf("notifications: %q", w.file(told))
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if err := w.starter().Run(); err != nil {
		t.Fatal(err)
	}
	if got := w.file(filepath.Join(w.q.dir, "failures")); got != "0\n" {
		t.Errorf("failures: %q", got)
	}
}

func TestStarter_StopsTheQueueWhenItIsStopped(t *testing.T) {
	w := newWorld(t)
	w.installed()
	if err := os.WriteFile(filepath.Join(os.Getenv("FAKE_DIR"), "hang"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := w.starter()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); w.file(filepath.Join(os.Getenv("FAKE_DIR"), "ran")) == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the queue did not start")
		}
	}
	begun := time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if cmd.Wait() == nil || time.Since(begun) > 30*time.Second {
		t.Error("the run went on")
	}
	if log := w.file(w.q.logPath()); log != "" {
		t.Errorf("a stop counts as a failure: %s", log)
	}
}
