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

// LooseKey is wider than NameKey: accents, spaces and punctuation do not matter
// either, since two entries of ours for one act often differ in those. A name
// made of nothing else keeps its NameKey.
func LooseKey(name string) string {
	key := NameKey(name)
	if bare := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, norm.NFKD.String(key)); bare != "" {
		return bare
	}
	return key
}
