// Package mbdump reads tables of an unpacked MusicBrainz database export
// (mbdump.tar.bz2). It is the only place that knows the export's file format
// and column positions, and it never opens a network connection.
package mbdump

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/bits"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// maxRowBytes bounds one row; a longer one means the file is not a table.
const maxRowBytes = 16 << 20

// rowsPerContextCheck is how many rows are read between two looks at ctx.
const rowsPerContextCheck = 1 << 16

// Dump is one unpacked export.
type Dump struct {
	tables string
	// ExportedAt is the export's own time stamp.
	ExportedAt time.Time
}

// Open checks that dir is the directory the archive was unpacked into, the one
// that holds SCHEMA_SEQUENCE, TIMESTAMP and mbdump/, and that the export has
// the schema this package's column positions are for.
func Open(dir string) (*Dump, error) {
	sequence, err := readStamp(dir, "SCHEMA_SEQUENCE")
	if err != nil {
		return nil, err
	}
	if sequence != schemaSequence {
		if _, err := strconv.Atoi(sequence); err != nil {
			sequence = "(not a number)"
		}
		return nil, fmt.Errorf("the MusicBrainz download has schema %s; this program reads schema %s only", sequence, schemaSequence)
	}
	exportedAt, err := readStamp(dir, "TIMESTAMP")
	if err != nil {
		return nil, err
	}
	at, err := time.Parse(stampLayout, exportedAt)
	if err != nil {
		return nil, errors.New("the MusicBrainz download's TIMESTAMP file holds no time")
	}
	return &Dump{tables: filepath.Join(dir, "mbdump"), ExportedAt: at}, nil
}

// maxStampBytes is far above what a stamp file holds.
const maxStampBytes = 256

// readStamp reads one of the small files beside the tables. Callers keep its
// raw content out of their errors: a link in a hostile archive can make it any
// file of this machine.
func readStamp(dir, name string) (string, error) {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return "", fmt.Errorf("not an unpacked MusicBrainz download (pass the directory that holds SCHEMA_SEQUENCE, TIMESTAMP and mbdump/): %w", err)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxStampBytes))
	if err != nil {
		return "", fmt.Errorf("the MusicBrainz download's %s file: %w", name, err)
	}
	stamp := strings.TrimSpace(string(raw))
	if stamp == "" {
		return "", fmt.Errorf("the MusicBrainz download's %s file is empty", name)
	}
	return stamp, nil
}

var errCutOff = errors.New("the file ends in the middle of a row: it is cut off")

// table names one file of the export and how many columns its rows have.
type table struct {
	name    string
	columns int
}

// requireTables fails, before anything is read, when a file of ts is missing.
func (d *Dump) requireTables(ts ...table) error {
	var missing []string
	for _, t := range ts {
		if _, err := os.Stat(filepath.Join(d.tables, t.name)); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, t.name)
		} else if err != nil {
			return fmt.Errorf("table %s: %w", t.name, err)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("the unpacked MusicBrainz download lacks tables this needs: %s; unpack them from the same archive into %s", strings.Join(missing, ", "), d.tables)
	}
	return nil
}

// read calls row for every row of t, in file order, and returns how many there
// were. The fields are raw COPY text, valid only during the call: a tab,
// newline or backslash inside a value is still escaped, and null is \N.
//
// Every row must have t.columns fields and end in a newline, and a table with
// no row is refused. The export writes no end marker and no row count, so a
// file cut off exactly between two rows reads as a shorter table; only the
// references between tables can show that.
func (d *Dump) read(ctx context.Context, t table, row func(fields [][]byte) error) (int, error) {
	f, err := os.Open(filepath.Join(d.tables, t.name))
	if err != nil {
		return 0, fmt.Errorf("table %s: %w", t.name, err)
	}
	defer func() { _ = f.Close() }()

	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 1<<20), maxRowBytes)
	lines.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return i + 1, data[:i], nil
		}
		if atEOF && len(data) > 0 {
			return 0, nil, errCutOff
		}
		return 0, nil, nil
	})

	rows := 0
	fields := make([][]byte, 0, t.columns)
	for lines.Scan() {
		if rows%rowsPerContextCheck == 0 {
			if err := ctx.Err(); err != nil {
				return rows, err
			}
		}
		rows++
		line := lines.Bytes()
		if got := bytes.Count(line, []byte{'\t'}) + 1; got != t.columns {
			return rows, fmt.Errorf("table %s, row %d: %d columns, want %d", t.name, rows, got, t.columns)
		}
		fields = fields[:0]
		for {
			i := bytes.IndexByte(line, '\t')
			if i < 0 {
				break
			}
			fields = append(fields, line[:i])
			line = line[i+1:]
		}
		fields = append(fields, line)
		if err := row(fields); err != nil {
			return rows, fmt.Errorf("table %s, row %d: %w", t.name, rows, err)
		}
	}
	if err := lines.Err(); err != nil {
		return rows, fmt.Errorf("table %s, after row %d: %w", t.name, rows, err)
	}
	if rows == 0 {
		return 0, fmt.Errorf("table %s is empty", t.name)
	}
	return rows, nil
}

// parseID reads a row id: a positive Postgres integer.
func parseID(field []byte) (int32, error) {
	n, err := strconv.ParseInt(string(field), 10, 32)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%q is not a row id", field)
	}
	return int32(n), nil
}

// parseGID reads a MusicBrainz id: a UUID in its lower-case text form.
func parseGID(field []byte) (string, error) {
	ok := len(field) == 36
	for i := 0; ok && i < len(field); i++ {
		c := field[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			ok = c == '-'
		} else {
			ok = c >= '0' && c <= '9' || c >= 'a' && c <= 'f'
		}
	}
	if !ok {
		return "", fmt.Errorf("%q is not a MusicBrainz id", field)
	}
	return string(field), nil
}

// parseOptionalID reads a reference that may be null, which it returns as 0.
func parseOptionalID(field []byte) (int32, error) {
	if string(field) == null {
		return 0, nil
	}
	return parseID(field)
}

// parseOptionalYear reads a year that may be null, which it returns as 0.
func parseOptionalYear(field []byte) (int, error) {
	if string(field) == null {
		return 0, nil
	}
	year, err := strconv.Atoi(string(field))
	if err != nil {
		return 0, fmt.Errorf("%q is not a year", field)
	}
	return year, nil
}

// null is how COPY writes a null value.
const null = `\N`

// copyEscapes are the characters COPY writes after a backslash for one that
// cannot stand in a row.
var copyEscapes = strings.NewReplacer(`\\`, `\`, `\b`, "\b", `\f`, "\f", `\n`, "\n", `\r`, "\r", `\t`, "\t", `\v`, "\v")

// parseText reads a text value; null reads as empty.
func parseText(field []byte) string {
	if string(field) == null {
		return ""
	}
	return copyEscapes.Replace(string(field))
}

func parseBool(field []byte) (bool, error) {
	switch string(field) {
	case "t":
		return true, nil
	case "f":
		return false, nil
	}
	return false, fmt.Errorf("%q is not a boolean", field)
}

// idSet is a set of row ids.
type idSet []uint64

func (s *idSet) add(id int32) {
	word := int(id) / 64
	if word >= len(*s) {
		*s = append(*s, make([]uint64, word+1-len(*s))...)
	}
	(*s)[word] |= 1 << (id % 64)
}

func (s idSet) has(id int32) bool {
	word := int(id) / 64
	return word < len(s) && s[word]&(1<<(id%64)) != 0
}

// firstMissing returns the lowest id of s that other lacks, or 0.
func (s idSet) firstMissing(other idSet) int32 {
	for word, ids := range s {
		if word < len(other) {
			ids &^= other[word]
		}
		if ids != 0 {
			return int32(word*64 + bits.TrailingZeros64(ids))
		}
	}
	return 0
}
