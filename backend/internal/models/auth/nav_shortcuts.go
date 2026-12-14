package auth

import (
	"errors"
	"fmt"
	"regexp"
)

// Nav shortcuts: which destinations a signed-in person put on the bottom tab
// bar and in the desktop top bar. Stored in user_preferences.nav_shortcuts as
// a nullable JSONB document. NULL means both bars are at their shipped
// defaults, and so does a document that names neither bar; a reader must treat
// the two alike.
//
// The ids are OPAQUE here. What can be chosen is "every page in the menus",
// and the menus live in the frontend, so the list that maps an id to a page
// belongs to the frontend and nowhere else. An id is a name, not a path: it
// has to fit navShortcutIDPattern, which a path such as /dj-sets does not.
// This package checks shape and size, never vocabulary: a second list of pages
// in Go would drift from the menus and would turn adding a menu page into a
// change to two services. The cost is that an id no page answers to can be
// stored. A reader MUST treat a list holding one as "use that bar's default",
// which it has to do anyway for a page that left the menus after it was
// chosen.

// NavShortcutsVersion is the only document version this server accepts. A
// newer client's document may place meaning in fields this build does not
// model, so storing it after a partial read would silently discard them.
const NavShortcutsVersion = 1

// Bar sizes. By design, Home and Account are fixed bottom tabs the document
// never names, so bottom_bar is exactly the tabs between them.
const (
	navShortcutsBottomBarLength = 3
	navShortcutsTopBarMaxLength = 6
)

// navShortcutIDMaxLength and navShortcutIDPattern bound an id's length and
// alphabet. They are what make an opaque, client-chosen string safe to store
// and to echo in a rejection: no separators, quotes or whitespace, and never
// more than a short word.
const navShortcutIDMaxLength = 40

var navShortcutIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ErrInvalidNavShortcuts marks every rejection below, so one errors.Is at the
// transport boundary separates "the client sent a bad document" (422) from
// "the write failed" (500). The wrapped text says which rule was broken.
var ErrInvalidNavShortcuts = errors.New("invalid nav shortcuts")

// NavShortcuts is the whole stored document. Replace semantics: a write
// carries both bars as the person wants them, and the stored value is exactly
// what the next read returns.
//
// A nil list means "this bar is at its default" and is left out of the encoded
// document. An EMPTY top bar is a real choice (no links). omitzero, not
// omitempty, is what keeps the two apart: omitempty would drop the empty list
// as well and turn "no links" back into "the default links" on the next read.
type NavShortcuts struct {
	Version   int      `json:"version" doc:"Document version; must be 1"`
	BottomBar []string `json:"bottom_bar,omitzero" minItems:"3" maxItems:"3" doc:"The three destination ids between the fixed Home and Account tabs, in order. Absent or null means the default tabs."`
	TopBar    []string `json:"top_bar,omitzero" maxItems:"6" doc:"Up to six destination ids for the desktop top bar, in order. An empty list means no links. Absent or null means the default links."`
}

// Validate reports whether the document may be stored. Every rejection wraps
// ErrInvalidNavShortcuts.
//
// The minItems and maxItems tags reject a wrong-sized list at the transport
// layer before this runs. These rules are still the authority: they are what a
// non-HTTP caller of the service gets, and the id format has no schema tag on
// a string list.
func (s *NavShortcuts) Validate() error {
	if s == nil {
		return fmt.Errorf("%w: document is missing", ErrInvalidNavShortcuts)
	}
	if s.Version != NavShortcutsVersion {
		return fmt.Errorf("%w: unsupported version %d, expected %d",
			ErrInvalidNavShortcuts, s.Version, NavShortcutsVersion)
	}
	// An empty bottom_bar is not the default (nil is): it names a bar with no
	// tabs, which cannot render.
	if s.BottomBar != nil && len(s.BottomBar) != navShortcutsBottomBarLength {
		return fmt.Errorf("%w: bottom_bar holds %d ids, expected exactly %d",
			ErrInvalidNavShortcuts, len(s.BottomBar), navShortcutsBottomBarLength)
	}
	if len(s.TopBar) > navShortcutsTopBarMaxLength {
		return fmt.Errorf("%w: top_bar holds %d ids, at most %d fit",
			ErrInvalidNavShortcuts, len(s.TopBar), navShortcutsTopBarMaxLength)
	}
	if err := validateNavShortcutIDs("bottom_bar", s.BottomBar); err != nil {
		return err
	}
	return validateNavShortcutIDs("top_bar", s.TopBar)
}

// validateNavShortcutIDs applies the per-id rules to one bar's list. The same
// id may sit on both bars; it may not sit twice on one.
func validateNavShortcutIDs(bar string, ids []string) error {
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		// Length first, and without quoting the id: this is the one rejection
		// whose input is unbounded, so its text must not carry the input.
		if len(id) > navShortcutIDMaxLength {
			return fmt.Errorf("%w: %s holds an id %d bytes long, at most %d fit",
				ErrInvalidNavShortcuts, bar, len(id), navShortcutIDMaxLength)
		}
		// Exact match: no trimming, no case folding. The ids are generated by
		// the client, so a value needing repair is a client defect, and
		// repairing it here would let two spellings of one page look valid.
		if !navShortcutIDPattern.MatchString(id) {
			return fmt.Errorf("%w: %s id %q may hold only lowercase letters, digits and underscores, starting with a letter",
				ErrInvalidNavShortcuts, bar, id)
		}
		if _, duplicate := seen[id]; duplicate {
			return fmt.Errorf("%w: %s lists %q twice", ErrInvalidNavShortcuts, bar, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}
