package catalog

import (
	"slices"
	"strings"
)

// placeholderArtistNames are the credits that stand for "no named artist": a
// compilation, an act nobody identified, or one not announced. This is THE
// list. The ph CLI and the frontend each hold a copy, because they resolve
// names against search results themselves; their tests and this package's hold
// all three to testdata/placeholder_artist_names.json.
//
// The radio_play_exclusions table is a separate list: it decides which credits
// the radio rankings count, and a name added here is not added there.
//
// A placeholder credit never resolves by name to an artist and never creates
// one, even when an artist carries that name: such an artist is reachable by id
// only, and a MusicBrainz id does not reach it either. Bills are the exception
// (FindOrCreateBillArtistTx). Renaming an artist is an explicit act by id and
// may give it such a name.
//
// The whole name is compared, under normalizeName, so "The Unknown" and
// "Untitled Band" are ordinary names.
var placeholderArtistNames = []string{
	"various artists",
	"various",
	"v/a",
	"va",
	"unknown artist",
	"unknown",
	"TBA",
	"TBD",
	"untitled",
}

// placeholderArtistKeys are placeholderArtistNames as normalizeName and
// radio_normalize_name spell them.
var placeholderArtistKeys = func() []string {
	keys := make([]string, len(placeholderArtistNames))
	for i, name := range placeholderArtistNames {
		keys[i] = normalizeName(name)
	}
	return keys
}()

// placeholderArtistKeysSQL is placeholderArtistKeys as a parenthesized SQL
// list, to follow IN or NOT IN after a radio_normalize_name value.
var placeholderArtistKeysSQL = func() string {
	quoted := make([]string, len(placeholderArtistKeys))
	for i, key := range placeholderArtistKeys {
		quoted[i] = "'" + strings.ReplaceAll(key, "'", "''") + "'"
	}
	return "(" + strings.Join(quoted, ", ") + ")"
}()

// placeholderNameSQL returns a boolean SQL expression that is true when the text
// column is a placeholder name, as IsPlaceholderArtistName is. The key alone
// does not tell: radio_normalize_name drops characters it cannot fold, so
// "Untitled 東京" has the key "untitled" and is an ordinary name. Panics on a
// column that is not an identifier.
func placeholderNameSQL(column string) string {
	return "(radio_normalize_name(" + mustSQLColumnRef(column) + ") IN " + placeholderArtistKeysSQL +
		" AND NOT " + radioNonLatinSQL(column) + ")"
}

// IsPlaceholderArtistName reports whether the whole name is a placeholder
// credit.
func IsPlaceholderArtistName(name string) bool {
	return slices.Contains(placeholderArtistKeys, normalizeName(name))
}

// PlaceholderArtistKeys returns a copy of the placeholder names in the form
// radio_normalize_name returns.
func PlaceholderArtistKeys() []string {
	return slices.Clone(placeholderArtistKeys)
}

// CreditNamesPlaceholder reports whether a play's artist credit is a
// placeholder, or is a joined credit with a placeholder among its parts
// ("Preymo & Various Artists").
func CreditNamesPlaceholder(credit string) bool {
	return IsPlaceholderArtistName(credit) ||
		slices.ContainsFunc(splitCollabArtistName(credit), IsPlaceholderArtistName)
}
