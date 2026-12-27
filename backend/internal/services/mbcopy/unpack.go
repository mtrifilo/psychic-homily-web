package mbcopy

import (
	"archive/tar"
	"bufio"
	"compress/bzip2"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"psychic-homily-backend/internal/services/mbdump"
)

// unusable reports an export that this program cannot use, for a reason that
// another run would most likely find again.
type unusable struct {
	reason string
	// everyExport is set when the exports after this one will be the same.
	everyExport bool
	// checksum is the published one that the archive did not match, if any.
	checksum string
}

func (e unusable) Error() string { return e.reason }

// unpack writes exactly the files a copy needs from the archive in from into
// to. Only plain, non-empty files are taken: a link in an archive could name
// any file of this machine.
//
// compress/bzip2 took twice as long as the system's bzip2 in a measurement
// (47 against 24 seconds for 1 GB unpacked). It is used all the same: that is
// minutes, once every two weeks, for no child process to look after.
func unpack(ctx context.Context, from, to *os.Root, room func(need int64) error) error {
	archive, err := from.Open(partialName)
	if err != nil {
		return err
	}
	defer func() { _ = archive.Close() }()
	if err := to.Mkdir("mbdump", 0o700); err != nil {
		return err
	}
	needed := map[string]bool{"SCHEMA_SEQUENCE": true, "TIMESTAMP": true}
	for _, table := range mbdump.Tables() {
		needed["mbdump/"+table] = true
	}
	// Buffered below contextReader, so that ctx is looked at once per buffer.
	entries := tar.NewReader(bzip2.NewReader(bufio.NewReaderSize(contextReader(ctx, archive), 1<<20)))
	for len(needed) > 0 {
		entry, err := entries.Next()
		if errors.Is(err, io.EOF) {
			// What is still missing is named when the copy is checked.
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the archive: %w", err)
		}
		if !needed[entry.Name] || entry.Typeflag != tar.TypeReg || entry.Size == 0 {
			continue
		}
		if err := room(entry.Size); err != nil {
			return err
		}
		if err := writeEntry(to, entry.Name, entries); err != nil {
			return fmt.Errorf("unpack %s: %w", entry.Name, err)
		}
		delete(needed, entry.Name)
		// The export has it before the tables, so another schema stops the
		// work within seconds.
		if entry.Name == "SCHEMA_SEQUENCE" {
			if err := checkSchema(to); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeEntry writes a file and waits until it is on the disk, so that a copy
// published before a power loss is whole after it.
func writeEntry(to *os.Root, name string, content io.Reader) error {
	f, err := to.OpenFile(filepath.FromSlash(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, content); err != nil {
		return errors.Join(err, f.Close())
	}
	return errors.Join(f.Sync(), f.Close())
}

func checkSchema(dir *os.Root) error {
	f, err := dir.Open("SCHEMA_SEQUENCE")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var sequence string
	if _, err := fmt.Fscan(io.LimitReader(f, 32), &sequence); err != nil {
		return fmt.Errorf("SCHEMA_SEQUENCE: %w", err)
	}
	if sequence != mbdump.SchemaSequence {
		return unusable{everyExport: true, reason: fmt.Sprintf(
			"the export has schema %q and our readers know schema %s only; check the column positions in internal/services/mbdump, then raise its schema number",
			sequence, mbdump.SchemaSequence)}
	}
	return nil
}

// verify opens the unpacked export the way a report does. A file that is there
// but cannot be read is this machine's fault, not the export's.
func verify(dir string) error {
	dump, err := mbdump.Open(dir)
	if err == nil {
		err = dump.CheckComplete()
	}
	var local *fs.PathError
	if err == nil || errors.As(err, &local) && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return unusable{reason: err.Error()}
}
