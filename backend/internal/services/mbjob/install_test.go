package mbjob

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// newSchedule never reaches the real launchctl or the real home folder.
func newSchedule(t *testing.T) (*Schedule, *[]string) {
	calls, loaded := &[]string{}, false
	return &Schedule{
		home: t.TempDir(), uid: 501, sleep: func(time.Duration) {},
		launchctl: func(args ...string) (string, error) {
			*calls = append(*calls, strings.Join(args, " "))
			switch args[0] {
			case "print":
				if !loaded {
					return "", errors.New("no such service")
				}
			case "bootstrap":
				loaded = true
			case "bootout":
				loaded = false
			}
			return "", nil
		},
		git: func(args ...string) (string, error) {
			*calls = append(*calls, "git "+strings.Join(args, " "))
			return "", nil
		},
		find: func(name string) (string, error) { return "/tools/" + name + "/bin/" + name, nil },
	}, calls
}

func checkout(t *testing.T) Options {
	repo := filepath.Join(t.TempDir(), "a & <b>")
	for _, dir := range []string{".git", "out"} {
		if err := os.MkdirAll(filepath.Join(repo, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return Options{Repo: repo, Out: filepath.Join(repo, "out"), At: "13:05"}
}

func plistStrings(t *testing.T, raw []byte) []string {
	t.Helper()
	var texts []string
	d := xml.NewDecoder(strings.NewReader(string(raw)))
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			return texts
		}
		if err != nil {
			t.Fatal(err)
		}
		if text, ok := token.(xml.CharData); ok && strings.TrimSpace(string(text)) != "" {
			texts = append(texts, string(text))
		}
	}
}

func TestInstall(t *testing.T) {
	s, calls := newSchedule(t)
	o := checkout(t)
	if err := s.Install(o); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.agent().Plist())
	if err != nil {
		t.Fatal(err)
	}
	texts := plistStrings(t, raw)
	for _, want := range []string{label, "/bin/bash", filepath.Join(s.dir(), "starter.sh"), o.Repo, o.Out, "13", "5",
		"/tools/go/bin:/tools/git/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"} {
		if !slices.Contains(texts, want) {
			t.Errorf("the entry lacks %q: %q", want, texts)
		}
	}
	if slices.Contains(texts, "--reports") || !strings.Contains(s.Status(), "without reports; loaded") {
		t.Errorf("reports are on without being asked for: %s", s.Status())
	}
	if _, err := exec.LookPath("plutil"); err == nil {
		if out, err := exec.Command("plutil", "-lint", s.agent().Plist()).CombinedOutput(); err != nil {
			t.Errorf("plutil: %s", out)
		}
	}

	// Again, with reports: the loaded entry is replaced.
	*calls = nil
	o.Reports = true
	if err := s.Install(o); err != nil {
		t.Fatal(err)
	}
	if want := []string{"print " + s.agent().Service(), "bootout " + s.agent().Service(), "print " + s.agent().Service(), "bootstrap gui/501 " + s.agent().Plist()}; !slices.Equal(*calls, want) {
		t.Errorf("launchctl calls %q, want %q", *calls, want)
	}
	if !strings.Contains(s.Status(), "with reports from production; loaded") {
		t.Error(s.Status())
	}
}

// A run that is going takes a while to end, and launchctl may complain.
func TestUnload_WaitsForTheRunToEnd(t *testing.T) {
	for name, tc := range map[string]struct {
		prints int
		ok     bool
	}{"ends": {5, true}, "never ends": {1000, false}} {
		t.Run(name, func(t *testing.T) {
			s, _ := newSchedule(t)
			prints := 0
			s.launchctl = func(args ...string) (string, error) {
				if args[0] == "bootout" {
					return "", errors.New("operation now in progress")
				}
				if prints++; prints > tc.prints {
					return "", errors.New("no such service")
				}
				return "", nil
			}
			if err := s.agent().Unload(); (err == nil) != tc.ok {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestInstall_Refuses(t *testing.T) {
	for name, change := range map[string]func(*Options){
		"a time that is none": func(o *Options) { o.At = "25:00" },
		"a relative checkout": func(o *Options) { o.Repo = "repo" },
		"no checkout":         func(o *Options) { o.Repo = o.Out },
		"no output directory": func(o *Options) { o.Out += "/gone" },
	} {
		t.Run(name, func(t *testing.T) {
			s, calls := newSchedule(t)
			o := checkout(t)
			change(&o)
			if err := s.Install(o); err == nil {
				t.Error("it was installed")
			}
			if left, err := os.ReadDir(s.home); err != nil || len(left) != 0 || len(*calls) != 0 {
				t.Errorf("it did something: %v, %v, %q", left, err, *calls)
			}
		})
	}
	t.Run("a linked worktree", func(t *testing.T) {
		s, _ := newSchedule(t)
		o := checkout(t)
		o.Repo = t.TempDir()
		if err := os.WriteFile(filepath.Join(o.Repo, ".git"), []byte("gitdir: x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.Install(o); err == nil {
			t.Error("it was installed")
		}
	})
}

func TestUninstall(t *testing.T) {
	s, calls := newSchedule(t)
	if err := s.Uninstall(); err != nil {
		t.Fatalf("with nothing installed: %v", err)
	}
	if err := s.Install(checkout(t)); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(s.dir(), "source")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	*calls = nil
	if err := s.Uninstall(); err != nil {
		t.Fatal(err)
	}
	want := []string{"print " + s.agent().Service(), "bootout " + s.agent().Service(), "print " + s.agent().Service(), "git -C " + source + " worktree remove " + source}
	if !slices.Equal(*calls, want) {
		t.Errorf("calls %q, want %q", *calls, want)
	}
	if got := s.Status(); got != "not installed; not loaded" {
		t.Error(got)
	}
}

// starterWorld runs starter.sh with real git repositories in a temporary
// folder, and stand-ins for go and osascript.
type starterWorld struct {
	*testing.T
	dir string
}

func (w starterWorld) path(parts ...string) string {
	return filepath.Join(append([]string{w.dir}, parts...)...)
}

func (w starterWorld) write(path, content string, mode os.FileMode) {
	w.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		w.Fatal(err)
	}
}

func (w starterWorld) read(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		w.Fatal(err)
	}
	return string(raw)
}

func (w starterWorld) git(args ...string) {
	w.Helper()
	cmd := exec.Command("git", args...)
	cmd.Env = w.env()
	if out, err := cmd.CombinedOutput(); err != nil {
		w.Fatalf("git %q: %v: %s", args, err, out)
	}
}

func (w starterWorld) env() []string {
	return []string{
		"PATH=" + w.path("tools") + ":/usr/bin:/bin:/usr/sbin:/sbin:" + os.Getenv("PATH"), "HOME=" + w.dir,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "MUSICBRAINZ_JOB_FETCH_WAIT=0", "RECORD=" + w.dir,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	}
}

func (w starterWorld) commit(version string) {
	w.Helper()
	w.write(w.path("author", "backend", "version"), version, 0o600)
	w.git("-C", w.path("author"), "add", ".")
	w.git("-C", w.path("author"), "commit", "-q", "-m", version)
	w.git("-C", w.path("author"), "push", "-q", "origin", "HEAD:main")
}

func (w starterWorld) head() string {
	w.Helper()
	out, err := exec.Command("git", "-C", w.path("author"), "rev-parse", "HEAD").Output()
	if err != nil {
		w.Fatal(err)
	}
	return string(out[:12])
}

func (w starterWorld) command(repo string) *exec.Cmd {
	cmd := exec.Command("/bin/bash", w.path("job", "starter.sh"), w.path(repo), w.path("out"), "--reports")
	cmd.Env = w.env()
	return cmd
}

func (w starterWorld) run() error { return w.runIn("repo") }

func (w starterWorld) runIn(repo string) error {
	out, err := w.command(repo).CombinedOutput()
	w.Logf("starter: %v %s", err, out)
	return err
}

func newStarterWorld(t *testing.T) starterWorld {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := starterWorld{t, dir}
	w.git("init", "-q", "--bare", "-b", "main", w.path("origin"))
	w.git("clone", "-q", w.path("origin"), w.path("author"))
	w.write(w.path("author", "backend", "same"), "in every commit", 0o600)
	w.commit("one")
	w.git("clone", "-q", w.path("origin"), w.path("repo"))
	w.write(w.path("out", "keep"), "", 0o600)
	w.write(w.path("job", "starter.sh"), string(starter), 0o700)
	// "go build -o FILE PACKAGE" makes a job that records its code and arguments.
	w.write(w.path("tools", "go"), `#!/bin/bash
[ ! -e "$RECORD/broken" ] || exit 1
mkdir -p "$(dirname "$3")"
printf '#!/bin/bash\necho "%s $*" >>"$RECORD/ran"\n' "$(cat version)" >"$3"
[ ! -e "$RECORD/hang" ] || echo 'exec sleep 60' >>"$3"
if [ -e "$RECORD/exit" ]; then
  echo 'exit "$(cat "$RECORD/exit")"' >>"$3"
else
  echo 'echo "2026-12-26T20:00:00Z commit=x outcome=current" >>"$7/musicbrainz-copy-job.log"' >>"$3"
fi
chmod +x "$3"
`, 0o700)
	w.write(w.path("tools", "osascript"), "#!/bin/bash\necho notice >>\"$RECORD/notices\"\n[ ! -e \"$RECORD/mute\" ]\n", 0o700)
	w.write(w.path("tools", "caffeinate"), "#!/bin/bash\n", 0o700)
	return w
}

func TestStarter_RunsTheLatestMain(t *testing.T) {
	w := newStarterWorld(t)
	arguments := func() string {
		return " run --job " + w.path("job") + " --repo " + w.path("repo") + " --out " + w.path("out") + " --commit " + w.head() + " --reports\n"
	}
	want := "one" + arguments()
	if err := w.run(); err != nil {
		t.Fatal(err)
	}
	w.commit("two")
	want += "two" + arguments()
	// What an interrupted checkout can leave.
	if err := os.Remove(w.path("job", "source", "backend", "same")); err != nil {
		t.Fatal(err)
	}
	if err := w.run(); err != nil {
		t.Fatal(err)
	}
	if w.read(w.path("job", "source", "backend", "same")) == "" {
		t.Error("a file that was missing was not restored")
	}
	if got := w.read(w.path("ran")); got != want {
		t.Errorf("ran %q, want %q", got, want)
	}
	if got := w.read(w.path("repo", "backend", "version")); got != "one" {
		t.Errorf("the main checkout's files changed to %q", got)
	}
}

// After an install with another checkout, the worktree still belongs to the
// first, which nobody fetches in any more.
func TestStarter_AnotherCheckoutNeverRunsOldCode(t *testing.T) {
	w := newStarterWorld(t)
	if err := w.run(); err != nil {
		t.Fatal(err)
	}
	w.git("clone", "-q", w.path("origin"), w.path("other"))
	w.commit("two")
	before := w.read(w.path("ran"))
	if w.runIn("other") == nil || w.read(w.path("ran")) != before {
		t.Fatal("it ran old code")
	}
	// What the log says to do.
	if err := os.Rename(w.path("job", "source"), w.path("job", "away")); err != nil {
		t.Fatal(err)
	}
	if err := w.runIn("other"); err != nil || !strings.Contains(w.read(w.path("ran")), "two run") {
		t.Errorf("err = %v, ran %q", err, w.read(w.path("ran")))
	}
}

func TestStarter_JobThatEndsWithoutLogging(t *testing.T) {
	w := newStarterWorld(t)
	w.write(w.path("exit"), "2", 0o600)
	if w.run() == nil {
		t.Fatal("it passed")
	}
	log := w.read(w.path("out", logName))
	if !strings.Contains(log, "commit="+w.head()+" outcome=failed reason=the job ended without logging (exit 2)") {
		t.Errorf("the log holds:\n%s", log)
	}
}

func TestStarter_Stopped(t *testing.T) {
	w := newStarterWorld(t)
	w.write(w.path("hang"), "", 0o600)
	cmd := w.command("repo")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); w.read(w.path("ran")) == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the job did not start")
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if cmd.Wait() == nil {
		t.Error("a stopped run passed")
	}
	if log := w.read(w.path("out", logName)); strings.Count(log, "\n") != 1 || !strings.Contains(log, " outcome=interrupted ") {
		t.Errorf("the log holds:\n%s", log)
	}
	if got := w.read(w.path("notices")); got != "" {
		t.Errorf("notifications: %q", got)
	}
}

func TestStarter_FailuresAreLoggedAndNotifiedOnce(t *testing.T) {
	w := newStarterWorld(t)
	if err := os.Rename(w.path("origin"), w.path("away")); err != nil {
		t.Fatal(err)
	}
	// The first notification cannot be posted, so the second failure owes it.
	w.write(w.path("mute"), "", 0o600)
	if w.run() == nil {
		t.Fatal("a failed fetch passed")
	}
	if failed, posted := (&Job{out: w.path("out")}).previous(); !failed || posted {
		t.Errorf("the job reads the first failure as failed=%v, posted=%v", failed, posted)
	}
	if err := os.Remove(w.path("mute")); err != nil {
		t.Fatal(err)
	}
	if w.run() == nil {
		t.Fatal("a failed fetch passed")
	}
	if err := os.Rename(w.path("away"), w.path("origin")); err != nil {
		t.Fatal(err)
	}
	w.write(w.path("broken"), "", 0o600)
	if w.run() == nil {
		t.Fatal("a failed build passed")
	}
	log := w.read(w.path("out", logName))
	if strings.Count(log, "git fetch failed 6 times") != 2 || strings.Count(log, "does not build") != 1 {
		t.Errorf("the log holds:\n%s", log)
	}
	if strings.Count(log, "outcome=failed notice=unposted reason=") != 1 || strings.Count(log, "outcome=failed previous=failed reason=") != 2 {
		t.Errorf("the lines do not say what went before:\n%s", log)
	}
	if got := w.read(w.path("notices")); got != "notice\nnotice\n" {
		t.Errorf("notifications: %q, want one that failed and one", got)
	}
	if got := w.read(w.path("ran")); got != "" {
		t.Errorf("a job ran: %q", got)
	}
	// Both halves read each other's lines.
	if failed, posted := (&Job{out: w.path("out")}).previous(); !failed || !posted {
		t.Errorf("the job reads the last failure as failed=%v, posted=%v", failed, posted)
	}
}
