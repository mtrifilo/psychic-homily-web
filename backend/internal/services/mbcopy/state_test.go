package mbcopy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openTestState(t *testing.T, dir string) *state {
	t.Helper()
	s, err := openState(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	return s
}

// makeTestDir makes a marked directory with a file and a table in it.
func makeTestDir(t *testing.T, s *state, name string) {
	t.Helper()
	if err := s.makeDir(name); err != nil {
		t.Fatal(err)
	}
	if err := s.root.Mkdir(filepath.Join(name, "mbdump"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"TIMESTAMP", filepath.Join("mbdump", "artist")} {
		if err := s.writeFile(filepath.Join(name, file), []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("it is gone: %v", err)
	}
}

func TestRemove_DeletesADirectoryOfTheJob(t *testing.T) {
	s := openTestState(t, filepath.Join(t.TempDir(), "state"))
	makeTestDir(t, s, "staging-1")
	if err := s.remove("staging-1"); err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadDir(s.path)
	if err != nil || len(left) != 1 || left[0].Name() != markerName {
		t.Fatalf("left: %v, %v", left, err)
	}
}

// Every refusal leaves everything where it was.
func TestRemove_Refuses(t *testing.T) {
	markerContent := `{"job":"` + markerJob + `"}`
	for name, tc := range map[string]struct {
		arrange func(t *testing.T, s *state, outside string)
		remove  string
		// keeps is a path in the state folder that must still be there.
		keeps string
	}{
		"the empty name":     {remove: ""},
		"the folder itself":  {remove: "."},
		"the parent":         {remove: ".."},
		"the root directory": {remove: "/"},
		"a path outside":     {remove: "../outside"},
		"an absolute path":   {remove: "ABSOLUTE"},
		"a path below an entry": {
			arrange: func(t *testing.T, s *state, _ string) { makeTestDir(t, s, "staging-1") },
			remove:  "staging-1/mbdump", keeps: "staging-1/mbdump/artist",
		},
		"nothing there": {remove: "staging-1"},
		"a file": {
			arrange: func(t *testing.T, s *state, _ string) { writeTestFile(t, filepath.Join(s.path, "file"), "x") },
			remove:  "file", keeps: "file",
		},
		"no marker": {
			arrange: func(t *testing.T, s *state, _ string) { writeTestFile(t, filepath.Join(s.path, newExport, "x"), "x") },
			remove:  newExport, keeps: newExport + "/x",
		},
		"another program's marker": {
			arrange: func(t *testing.T, s *state, _ string) {
				writeTestFile(t, filepath.Join(s.path, newExport, markerName), `{"job":"another"}`)
			},
			remove: newExport, keeps: newExport,
		},
		"a marker that is a link": {
			arrange: func(t *testing.T, s *state, outside string) {
				writeTestFile(t, filepath.Join(s.path, newExport, "x"), "x")
				symlink(t, filepath.Join(outside, markerName), filepath.Join(s.path, newExport, markerName))
			},
			remove: newExport, keeps: newExport + "/x",
		},
		"a link to a marked directory outside": {
			arrange: func(t *testing.T, s *state, outside string) { symlink(t, outside, filepath.Join(s.path, newExport)) },
			remove:  newExport, keeps: newExport,
		},
		"a link to a directory of the job": {
			arrange: func(t *testing.T, s *state, _ string) {
				makeTestDir(t, s, "staging-1")
				symlink(t, "staging-1", filepath.Join(s.path, newExport))
			},
			remove: newExport, keeps: "staging-1/TIMESTAMP",
		},
		"a link inside": {
			arrange: func(t *testing.T, s *state, outside string) {
				makeTestDir(t, s, "staging-1")
				symlink(t, outside, filepath.Join(s.path, "staging-1", "link"))
			},
			remove: "staging-1", keeps: "staging-1/TIMESTAMP",
		},
		"a folder the job never makes": {
			arrange: func(t *testing.T, s *state, _ string) {
				makeTestDir(t, s, "staging-1")
				writeTestFile(t, filepath.Join(s.path, "staging-1", "mbdump", "deeper", "x"), "x")
			},
			remove: "staging-1", keeps: "staging-1/mbdump/deeper/x",
		},
		"someone's file beside the tables": {
			arrange: func(t *testing.T, s *state, _ string) {
				makeTestDir(t, s, "staging-1")
				writeTestFile(t, filepath.Join(s.path, "staging-1", "mbdump", "labels.csv"), "x")
			},
			remove: "staging-1", keeps: "staging-1/mbdump/labels.csv",
		},
		"someone's file in the directory": {
			arrange: func(t *testing.T, s *state, _ string) {
				makeTestDir(t, s, "staging-1")
				writeTestFile(t, filepath.Join(s.path, "staging-1", "notes"), "x")
			},
			remove: "staging-1", keeps: "staging-1/notes",
		},
	} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			outside := filepath.Join(parent, "outside")
			writeTestFile(t, filepath.Join(outside, markerName), markerContent)
			writeTestFile(t, filepath.Join(outside, "precious"), "x")
			s := openTestState(t, filepath.Join(parent, "state"))
			if tc.arrange != nil {
				tc.arrange(t, s, outside)
			}
			if tc.remove == "ABSOLUTE" {
				tc.remove = outside
			}
			if err := s.remove(tc.remove); !errors.Is(err, errNotOurs) {
				t.Errorf("err = %v, want errNotOurs", err)
			}
			mustExist(t, filepath.Join(outside, "precious"))
			mustExist(t, filepath.Join(outside, markerName))
			mustExist(t, filepath.Join(s.path, tc.keeps))
		})
	}
}

// The run names what it left alone and still does its work.
func TestRefresh_LeavesWhatIsNotItsOwn(t *testing.T) {
	w := newWorld(t)
	openTestState(t, w.dir)
	writeTestFile(t, filepath.Join(w.dir, "staging-1", "precious"), "x")
	writeTestFile(t, filepath.Join(w.dir, "20261201-002810", "precious"), "x")
	w.mustRun()
	mustExist(t, filepath.Join(w.dir, "staging-1", "precious"))
	mustExist(t, filepath.Join(w.dir, "20261201-002810", "precious"))
	w.wantCopy(newExport)
	for _, name := range []string{"staging-1", "20261201-002810"} {
		if !strings.Contains(w.said.String(), `"`+name+`"`) {
			t.Errorf("it does not name %s: %s", name, w.said.String())
		}
	}
}

func TestOpenState_Refuses(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "repo")
	writeTestFile(t, filepath.Join(repo, ".git", "HEAD"), "x")
	// A linked worktree has a .git file, not a directory.
	worktree := filepath.Join(parent, "worktree")
	writeTestFile(t, filepath.Join(worktree, ".git"), "gitdir: elsewhere")
	symlink(t, repo, filepath.Join(parent, "link"))
	writeTestFile(t, filepath.Join(repo, "sub", "file"), "x")
	symlink(t, filepath.Join(repo, "sub"), filepath.Join(parent, "sublink"))

	for name, tc := range map[string]struct{ dir, why string }{
		"a relative path":           {"state", "absolute"},
		"the empty path":            {"", "absolute"},
		"a git checkout":            {repo, "git checkout"},
		"a folder in a checkout":    {filepath.Join(repo, "a", "state"), "git checkout"},
		"a folder in a worktree":    {filepath.Join(worktree, "state"), "git checkout"},
		"a checkout through a link": {filepath.Join(parent, "link", "state"), "git checkout"},
		"a link into a checkout":    {filepath.Join(parent, "sublink"), "git checkout"},
	} {
		t.Run(name, func(t *testing.T) {
			if s, err := openState(tc.dir); err == nil {
				s.close()
				t.Fatal("it was accepted")
			} else if !strings.Contains(err.Error(), tc.why) {
				t.Fatalf("err = %v, want it to say %q", err, tc.why)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(repo, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a folder was made in the checkout: %v", err)
	}
}

// Another program's folder is refused before anything is written to it.
func TestOpenState_RefusesAFolderInUse(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, statusName), "precious")
	if s, err := openState(dir); !errors.Is(err, errNotOurs) {
		if err == nil {
			s.close()
		}
		t.Fatalf("err = %v, want errNotOurs", err)
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 1 {
		t.Errorf("the folder holds %v, %v", left, err)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, statusName)); err != nil || string(raw) != "precious" {
		t.Errorf("the file holds %q, %v", raw, err)
	}
}

func TestOpenState_KilledWhileMarking(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, markerName+".new"), "")
	openTestState(t, dir)
	openTestState(t, dir)
}
