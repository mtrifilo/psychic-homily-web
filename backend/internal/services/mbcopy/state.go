package mbcopy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	lockName   = "lock"
	statusName = "status.json"
	markerName = ".musicbrainz-copy-owned"
	markerJob  = "refresh-musicbrainz-copy"

	downloadPrefix = "download-"
	stagingPrefix  = "staging-"
	// A directory on its way in (made, not yet marked and named) or out.
	newPrefix      = "new-"
	deletingPrefix = "deleting-"

	finderFile = ".DS_Store"
)

var tableName = regexp.MustCompile(`^[a-z0-9_]+$`)

// ErrRunning reports that another run holds the lock.
var ErrRunning = errors.New("another run is going")

// errNotOurs reports a directory the job did not make. It is left alone.
var errNotOurs = errors.New("not marked as this job's, left alone")

// state is the job's own folder. Every file operation in it goes through root,
// which cannot reach outside it; only renames use path, because os.Root has
// none in Go 1.24.
//
// The folder is flat: a marker, the lock, the status file, and directories that
// each hold a marker, regular files and at most one subdirectory, mbdump. A
// directory gets its final name only once it is marked, and loses it before
// anything in it is deleted, so a name such as download-<export> or <export>
// is never on a half-made or half-deleted directory.
type state struct {
	root *os.Root
	path string
}

// marker is the content of the file that makes a directory, or the state folder
// itself, the job's.
type marker struct {
	Job string `json:"job"`
	// Published is set on a finished copy only.
	Published time.Time `json:"published,omitzero"`
	// Reader is the readerVersion a finished copy was checked by.
	Reader string `json:"reader,omitempty"`
}

// openState creates the folder when it is not there. It refuses a folder
// inside a git checkout, so that the data cannot be committed, and one that
// holds anything but was not made the job's, before it writes there.
func openState(dir string) (*state, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("the state folder must be an absolute path, not %q", dir)
	}
	// Looked at before anything is created there, and again with links resolved.
	if err := refuseGitCheckout(filepath.Clean(dir)); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("the state folder: %w", err)
	}
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("the state folder: %w", err)
	}
	if err := refuseGitCheckout(path); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, fmt.Errorf("the state folder: %w", err)
	}
	s := &state{root: root, path: path}
	if err := s.claim(); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// claim marks an empty folder as the job's, and refuses another program's.
func (s *state) claim() error {
	if _, err := s.readMarker("."); err == nil {
		return nil
	} else if !errors.Is(err, errNotOurs) {
		return err
	}
	entries, err := fs.ReadDir(s.root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		// The first is what a run leaves that was killed right here.
		if name := entry.Name(); name != markerName+".new" && name != finderFile {
			return fmt.Errorf("the state folder %s holds %q and is %w; give an empty or a new folder", s.path, name, errNotOurs)
		}
	}
	return s.mark(".", marker{Job: markerJob})
}

func refuseGitCheckout(path string) error {
	for dir := path; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return fmt.Errorf("the state folder %s is inside the git checkout %s; the data must stay out of git", path, dir)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("could not tell whether %s is a git checkout: %w", dir, err)
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

func (s *state) close() { _ = s.root.Close() }

// lock returns ErrRunning when another run holds it. The kernel drops the lock
// when the process ends, however it ends.
func (s *state) lock() (release func(), err error) {
	f, err := s.root.OpenFile(lockName, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("the run lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrRunning
		}
		return nil, fmt.Errorf("the run lock: %w", err)
	}
	return func() { _ = f.Close() }, nil
}

// uniqueName is a name no other directory has.
func uniqueName(prefix string) string {
	return fmt.Sprintf("%s%d-%d", prefix, time.Now().UnixNano(), os.Getpid())
}

// vacant returns an error when something has the name already.
func (s *state) vacant(name string) error {
	_, err := s.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s is in the way; move it elsewhere", filepath.Join(s.path, name))
}

func (s *state) rename(from, to string) error {
	if err := s.vacant(to); err != nil {
		return err
	}
	return os.Rename(filepath.Join(s.path, from), filepath.Join(s.path, to))
}

// makeDir makes an empty directory marked as the job's.
func (s *state) makeDir(name string) error {
	fresh := uniqueName(newPrefix)
	if err := s.root.Mkdir(fresh, 0o700); err != nil {
		return err
	}
	if err := s.mark(fresh, marker{Job: markerJob}); err != nil {
		return err
	}
	return s.rename(fresh, name)
}

func (s *state) mark(name string, m marker) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.writeFile(filepath.Join(name, markerName), raw)
}

// writeFile replaces a small file whole: whenever the run or the machine
// stops, the file has the old content or the new.
func (s *state) writeFile(name string, content []byte) error {
	fresh := name + ".new"
	f, err := s.root.OpenFile(fresh, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(s.path, fresh), filepath.Join(s.path, name)); err != nil {
		return err
	}
	return s.sync(filepath.Dir(name))
}

// sync waits until the names in a directory are on the disk.
func (s *state) sync(dir string) error {
	d, err := s.root.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// owned returns the marker of a directory the job made, or errNotOurs for
// everything else: a name that is not one plain entry of the state folder, a
// symlink, a file, a directory without a valid marker.
func (s *state) owned(name string) (marker, error) {
	refuse := func(why string) (marker, error) {
		return marker{}, fmt.Errorf("%q in %s is %s: %w", name, s.path, why, errNotOurs)
	}
	if name == "" || name == "." || !filepath.IsLocal(name) || strings.ContainsRune(name, filepath.Separator) {
		return refuse("not the name of an entry")
	}
	info, err := s.root.Lstat(name)
	if err != nil {
		return refuse("not there")
	}
	if !info.IsDir() {
		return refuse("not a directory")
	}
	m, err := s.readMarker(name)
	if errors.Is(err, errNotOurs) {
		return refuse("without the job's marker")
	}
	return m, err
}

// readMarker returns errNotOurs when dir has no valid marker of the job.
func (s *state) readMarker(dir string) (marker, error) {
	file := filepath.Join(dir, markerName)
	if info, err := s.root.Lstat(file); err != nil || !info.Mode().IsRegular() {
		return marker{}, errNotOurs
	}
	raw, err := fs.ReadFile(s.root.FS(), filepath.ToSlash(file))
	if err != nil {
		return marker{}, err
	}
	var m marker
	if json.Unmarshal(raw, &m) != nil || m.Job != markerJob {
		return marker{}, errNotOurs
	}
	return m, nil
}

// remove deletes one directory the job made. It is the only function here that
// deletes anything. It refuses, before it deletes a thing, a directory that
// owned refuses and one that holds what the job never writes there.
func (s *state) remove(name string) error {
	if _, err := s.owned(name); err != nil {
		return err
	}
	files, dirs, err := s.contents(name)
	if err != nil {
		return err
	}
	going := name
	if !strings.HasPrefix(name, deletingPrefix) {
		going = uniqueName(deletingPrefix)
		if err := s.rename(name, going); err != nil {
			return err
		}
	}
	// The marker goes last, so that a delete cut short can be finished.
	for _, entry := range append(append(files, dirs...), markerName, "") {
		if err := s.root.Remove(filepath.Join(going, entry)); err != nil {
			return fmt.Errorf("delete %s: %w", name, err)
		}
	}
	return nil
}

// ours says whether the job writes a file of this path in its directories. Any
// table name counts, so that a copy made for another list of tables can go too.
func ours(path string) bool {
	switch path {
	case markerName + ".new", "SCHEMA_SEQUENCE", "TIMESTAMP", partialName, sourceName:
		return true
	}
	dir, name := filepath.Split(path)
	// The Finder makes its file in any folder that someone opens.
	return name == finderFile || dir == "mbdump/" && tableName.MatchString(name)
}

// contents lists what a directory of the job holds, the marker aside.
func (s *state) contents(name string) (files, dirs []string, err error) {
	for _, dir := range []string{"", "mbdump"} {
		entries, err := fs.ReadDir(s.root.FS(), filepath.ToSlash(filepath.Join(name, dir)))
		if dir != "" && errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			switch {
			case path == markerName:
			case entry.Type().IsRegular() && ours(path):
				files = append(files, path)
			case path == "mbdump" && entry.IsDir():
				dirs = append(dirs, path)
			default:
				return nil, nil, fmt.Errorf("%s holds %s, which the job never writes: %w", filepath.Join(s.path, name), path, errNotOurs)
			}
		}
	}
	return files, dirs, nil
}

// directories names everything in the state folder but regular files, in order.
func (s *state) directories() ([]string, error) {
	entries, err := fs.ReadDir(s.root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// halfMade says whether a directory is one that no run goes on with.
func halfMade(name string) bool {
	return strings.HasPrefix(name, newPrefix) || strings.HasPrefix(name, stagingPrefix) || strings.HasPrefix(name, deletingPrefix)
}

// Copy is one complete unpacked export.
type Copy struct {
	Export    string
	Published time.Time
	// Reader is the readerVersion it was checked by.
	Reader string
}

// copies returns the published copies, the newest export first.
func (s *state) copies() ([]Copy, error) {
	names, err := s.directories()
	if err != nil {
		return nil, err
	}
	var copies []Copy
	for _, name := range slices.Backward(names) {
		if !exportName.MatchString(name) {
			continue
		}
		m, err := s.owned(name)
		if err != nil && !errors.Is(err, errNotOurs) {
			return nil, err
		}
		if err == nil && !m.Published.IsZero() {
			copies = append(copies, Copy{Export: name, Published: m.Published, Reader: m.Reader})
		}
	}
	return copies, nil
}

// status is what one run tells the next.
type status struct {
	// LastRun is the last run that had something to do.
	LastRun *lastRun `json:"last_run,omitempty"`
	// Rejected is an export that this program cannot use, so that a daily run
	// does not download it again.
	Rejected *rejection `json:"rejected,omitempty"`
}

type lastRun struct {
	Started time.Time `json:"started"`
	Export  string    `json:"export,omitempty"`
	// Error is empty when the run was good.
	Error string `json:"error,omitempty"`
}

func (s *state) readStatus() (status, error) {
	raw, err := fs.ReadFile(s.root.FS(), statusName)
	if errors.Is(err, fs.ErrNotExist) {
		return status{}, nil
	}
	if err != nil {
		return status{}, err
	}
	var st status
	if err := json.Unmarshal(raw, &st); err != nil {
		return status{}, fmt.Errorf("%s: %w", filepath.Join(s.path, statusName), err)
	}
	return st, nil
}

func (s *state) writeStatus(st status) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return s.writeFile(statusName, append(raw, '\n'))
}
