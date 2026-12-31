package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-ids/proposals"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/utils"
)

// record is the first line of a record file, on disk before the commit. The
// second, completion, follows it.
type record struct {
	Kind    string   `json:"kind"`
	Target  string   `json:"target"`
	Plan    string   `json:"plan"`
	Changes []change `json:"changes"`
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

// readSaved reads the record of a save, and whether it says the save was
// committed. One whose commit failed does not say so, nor does one whose last
// line was cut short; the first line, on disk before the commit, has it all.
func readSaved(path string) (record, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return record{}, false, err
	}
	first, rest, _ := bytes.Cut(raw, []byte("\n"))
	var r record
	if err := proposals.DecodeStrict(bytes.NewReader(first), &r); err != nil {
		return record{}, false, fmt.Errorf("%s is not a record of this command: %w", path, err)
	}
	var end completion
	if bytes.HasSuffix(rest, []byte("\n")) {
		if err := proposals.DecodeStrict(bytes.NewReader(rest), &end); err != nil {
			return record{}, false, fmt.Errorf("%s is not a record of this command: line 2: %w", path, err)
		}
	}
	if err := r.validateSaved(); err != nil {
		return record{}, false, fmt.Errorf("%s cannot be undone: %w", path, err)
	}
	return r, end.Applied, nil
}

func (r record) validateSaved() error {
	if r.Kind != kindSave {
		return fmt.Errorf("it records %q, not a save", r.Kind)
	}
	if r.Target == "" || len(r.Changes) == 0 {
		return errors.New("it names no database or no artist")
	}
	artists, ids := map[uint]bool{}, map[string]bool{}
	for _, c := range r.Changes {
		if c.ArtistID == 0 || c.After == nil || !utils.IsValidMBID(*c.After) || *c.After != mbdump.IDKey(*c.After) {
			return fmt.Errorf("artist %d has no well-formed saved id", c.ArtistID)
		}
		if c.Before != nil && strings.TrimSpace(*c.Before) != "" {
			return fmt.Errorf("artist %d had an id before the save", c.ArtistID)
		}
		if artists[c.ArtistID] || ids[*c.After] {
			return fmt.Errorf("artist %d or its id is there twice", c.ArtistID)
		}
		artists[c.ArtistID], ids[*c.After] = true, true
	}
	return nil
}
