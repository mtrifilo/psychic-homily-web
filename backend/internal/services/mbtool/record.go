package mbtool

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
)

// Record is the first line of a record file, on disk before the commit. The
// second, completion, follows it. C is one change.
type Record[C any] struct {
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Plan    string `json:"plan"`
	Changes []C    `json:"changes"`
}

type completion struct {
	Applied bool `json:"applied"`
}

// appendLine appends one JSON line and syncs it to disk.
func appendLine(f *os.File, doc any) error {
	line, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("record file: %w", err)
	}
	return f.Sync()
}

// ReadSaved is ReadRecord for the record of a save that is to be undone.
func ReadSaved[C any](path string, check func(Record[C]) error) (Record[C], bool, error) {
	r, applied, err := ReadRecord(path, func(r Record[C]) error {
		if !slices.Contains([]string{KindSave, KindCorrect, KindRepair, KindRemoval}, r.Kind) {
			return fmt.Errorf("it records %q, not a save", r.Kind)
		}
		return check(r)
	})
	if errors.Is(err, errRefused) {
		err = fmt.Errorf("%s cannot be undone: %w", path, err)
	}
	return r, applied, err
}

// errRefused is in the error for a file that is a record and cannot be used.
var errRefused = errors.New("the record is refused")

// ReadRecord reads the record of a run, and whether it says the run was
// committed. One whose commit failed does not say so, nor does one whose last
// line was cut short; the first line, on disk before the commit, has it all.
// check refuses a record that the command cannot have written.
func ReadRecord[C any](path string, check func(Record[C]) error) (Record[C], bool, error) {
	fail := func(err error) (Record[C], bool, error) { return Record[C]{}, false, err }
	raw, err := os.ReadFile(path)
	if err != nil {
		return fail(err)
	}
	first, rest, _ := bytes.Cut(raw, []byte("\n"))
	var r Record[C]
	if err := DecodeStrict(bytes.NewReader(first), &r); err != nil {
		return fail(fmt.Errorf("%s is not a record of this command: %w", path, err))
	}
	var end completion
	if bytes.HasSuffix(rest, []byte("\n")) {
		if err := DecodeStrict(bytes.NewReader(rest), &end); err != nil {
			return fail(fmt.Errorf("%s is not a record of this command: line 2: %w", path, err))
		}
	}
	if r.Target == "" || len(r.Changes) == 0 {
		err = errors.New("it names no database or no change")
	} else {
		err = check(r)
	}
	if err != nil {
		return fail(fmt.Errorf("%w: %s: %w", errRefused, path, err))
	}
	return r, end.Applied, nil
}
