package mbtool

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

// SortedKeys gives the keys of m in order.
func SortedKeys[K cmp.Ordered, V any](m map[K]V) []K { return slices.Sorted(maps.Keys(m)) }

// CheckOutPath refuses, before any work, a path that exists or whose directory
// does not.
func CheckOutPath(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s already exists; choose a new path", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || !info.IsDir() {
		return fmt.Errorf("the directory of %s does not exist", path)
	}
	return nil
}

// WriteReport leaves no file behind when it fails, since a rerun refuses a path
// that exists.
func WriteReport(path string, report any) (err error) {
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the report: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err = errors.Join(err, f.Close()); err != nil {
			err = errors.Join(err, os.Remove(path))
		}
	}()
	_, err = f.WriteString(escapeInvisible(string(raw)) + "\n")
	return err
}

// escapeInvisible writes the characters of a JSON document that a reader cannot
// see, or that reorder the line, as JSON escapes. The data stays the same.
func escapeInvisible(doc string) string {
	var b strings.Builder
	for _, r := range doc {
		if !unicode.Is(unicode.Cf, r) && (r == '\n' || !unicode.IsControl(r)) {
			b.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\u%04x`, unit)
		}
	}
	return b.String()
}

// Clean drops characters that could rewrite or reorder what a person reads.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, s)
}

// Say writes one line of a summary. A summary that cannot be printed is not worth
// stopping for: the file holds everything.
func Say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

// SayCounts writes counts on the rest of a line, the most frequent first.
func SayCounts[K ~string](w io.Writer, counts map[K]int) {
	keys := slices.SortedFunc(maps.Keys(counts), func(a, b K) int { return cmp.Or(counts[b]-counts[a], cmp.Compare(a, b)) })
	for _, key := range keys {
		Say(w, "  %q %d", Clean(string(key)), counts[key])
	}
	if len(keys) == 0 {
		Say(w, "  none")
	}
	Say(w, "\n")
}

// SayGone prints the excluded artists that this database does not have, and what
// became of the exclusion of each.
func SayGone(w io.Writer, who string, gone []GoneArtist) {
	Say(w, "%s that this database does not have: %d\n", who, len(gone))
	for _, g := range gone {
		switch name := Clean(strings.Join(g.Names, " or ")); {
		case len(g.Names) == 0:
			Say(w, "  artist %d: THE FILE GIVES NO NAME to look for, so the exclusion does nothing: add the name\n", g.ArtistID)
		case len(g.AppliesTo) == 0:
			Say(w, "  artist %d, %s: NOBODY has the name, so the exclusion does nothing: look for the entry it was joined into\n", g.ArtistID, name)
		default:
			Say(w, "  artist %d, %s: counts for ours with the name: %v\n", g.ArtistID, name, g.AppliesTo)
		}
	}
}
