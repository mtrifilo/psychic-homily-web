package mergequeue

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Hold is the stop switch while it is on. It stops this queue; a run of
// scripts/merge-batch.sh that a person starts does not look at it.
type Hold struct {
	By     string    `json:"by"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

func (h Hold) String() string {
	return fmt.Sprintf("on since %s, set by %s: %s", h.At.Local().Format("2006-01-02 15:04"), clean(h.By), clean(h.Reason))
}

// stopSwitch is one file for this machine. While the file exists, whatever it
// holds, nothing merges.
type stopSwitch struct{ path string }

// read returns nil when the switch is off.
func (s stopSwitch) read() *Hold {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	h := &Hold{}
	if err != nil || json.Unmarshal(raw, h) != nil {
		return &Hold{By: "unknown", Reason: s.path + " cannot be read, which counts as on"}
	}
	return h
}

// set turns the switch on, unless it is on already; then it returns who holds
// it. The file appears whole, and for only one of two callers.
func (s stopSwitch) set(h Hold) (*Hold, error) {
	raw, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return nil, err
	}
	fresh := fmt.Sprintf("%s.%d", s.path, os.Getpid())
	if err := os.WriteFile(fresh, raw, 0o600); err != nil {
		return nil, err
	}
	err = os.Link(fresh, s.path)
	if removeErr := os.Remove(fresh); removeErr != nil {
		err = errors.Join(err, removeErr)
	}
	if errors.Is(err, os.ErrExist) {
		return s.read(), nil
	}
	return nil, err
}

func (s stopSwitch) clear() error { return os.Remove(s.path) }

// lock takes a lock that ends with the process, or returns nil when another
// process holds it. merge-batch.sh takes its own with lockf, which is the same
// kind.
func lock(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return flock(path, os.O_CREATE|os.O_RDWR)
}

func flock(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return f, nil
	}
	_ = f.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, nil
	}
	return nil, err
}

// isLocked says whether a process holds the lock. It creates nothing.
func isLocked(path string) (bool, error) {
	f, err := flock(path, os.O_RDWR)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if f != nil {
		_ = f.Close()
	}
	return f == nil && err == nil, err
}
