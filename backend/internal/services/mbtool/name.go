package mbtool

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// plainPunctuation writes the typographic marks MusicBrainz prefers as the ones
// on a keyboard.
var plainPunctuation = strings.NewReplacer(
	"\u2010", "-", "\u2011", "-", "\u2012", "-", "\u2013", "-", "\u2014", "-", "\u2015", "-", "\u2212", "-",
	"\u2018", "'", "\u2019", "'", "\u02bc", "'", "\u201c", `"`, "\u201d", `"`)

// NameKey is the form names are compared in: letter case, the shape of a
// quote or a hyphen, "&" for "and", spacing and invisible characters do not
// matter. Accents and all other punctuation do.
func NameKey(name string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || (unicode.IsControl(r) && !unicode.IsSpace(r)) {
			return -1
		}
		return r
	}, norm.NFKC.String(name))
	s = plainPunctuation.Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(strings.ReplaceAll(s, " & ", " and ")), " ")
}

// IsLabelPlaceholder reports whether a label's name is in square brackets, as
// MusicBrainz's [no label] is. Such an entry stands for no label.
func IsLabelPlaceholder(name string) bool {
	name = strings.TrimSpace(name)
	return len(name) >= 2 && strings.HasPrefix(name, "[") && strings.HasSuffix(name, "]")
}
