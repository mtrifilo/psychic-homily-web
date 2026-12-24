package catalog

import (
	"strings"
	"unicode/utf8"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
)

// tagTextIgnored is every character that does not distinguish one spelling of a
// tag from another: whitespace, ASCII punctuation, and the typographic quotes,
// dashes and spaces that keyboards substitute for them. Letters of every script
// are kept.
const tagTextIgnored = " \t\r\n!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~" +
	"\u00a0\u2010\u2011\u2012\u2013\u2014\u2018\u2019\u201c\u201d"

// foldTagText drops the ignored characters from s. foldedTagTextSQL is the same
// rule for a column, plus the lowercasing.
func foldTagText(s string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(tagTextIgnored, r) {
			return -1
		}
		return r
	}, s)
}

// foldedTagTextSQL binds tagTextIgnored as @ignored. column is a literal in the
// calling code.
func foldedTagTextSQL(column string) string {
	return "TRANSLATE(LOWER(" + column + "), @ignored, '')"
}

// tagSearch is one typed query against tag names and aliases, as written and
// folded.
type tagSearch struct {
	raw    string
	folded string
}

// newTagSearch lowercases and trims the query. A query that folds to fewer than
// two characters is matched only as written: "c++" folds to "c", which nearly
// every tag contains.
func newTagSearch(query string) tagSearch {
	raw := strings.ToLower(strings.TrimSpace(query))
	if raw == "" {
		raw = query
	}
	folded := foldTagText(raw)
	if utf8.RuneCountInString(folded) < 2 {
		folded = raw
	}
	return tagSearch{raw: raw, folded: folded}
}

// binds are the named arguments of tagSearchMatchSQL and tagSearchSelectSQL.
func (q tagSearch) binds() map[string]any {
	return map[string]any{
		"ignored":        tagTextIgnored,
		"raw":            q.raw,
		"folded":         q.folded,
		"raw_pattern":    shared.LikePattern(q.raw),
		"folded_pattern": shared.LikePattern(q.folded),
	}
}

func tagAliasExistsSQL(condition string) string {
	return "EXISTS (SELECT 1 FROM tag_aliases WHERE tag_aliases.tag_id = tags.id AND (" + condition + "))"
}

var (
	// tagSearchMatchSQL is membership: a tag whose name or any alias contains
	// the query.
	tagSearchMatchSQL = "(LOWER(tags.name) LIKE @raw_pattern OR " +
		foldedTagTextSQL("tags.name") + " LIKE @folded_pattern OR " +
		tagAliasExistsSQL("LOWER(alias) LIKE @raw_pattern OR "+foldedTagTextSQL("alias")+" LIKE @folded_pattern") + ")"

	// tagSearchSelectSQL adds how closely each tag matches, closest lowest: the
	// name as typed, the name in another spelling, an alias, text containing the
	// query as typed, and last a match that exists only once folded, which can
	// join the end of one word to the start of the next.
	//
	// It is computed from public text alone, so ordering by it says nothing
	// about rows the visible count withholds.
	tagSearchSelectSQL = "tags.*, CASE" +
		" WHEN LOWER(tags.name) = @raw THEN 0" +
		" WHEN " + foldedTagTextSQL("tags.name") + " = @folded THEN 1" +
		" WHEN " + tagAliasExistsSQL("LOWER(alias) = @raw OR "+foldedTagTextSQL("alias")+" = @folded") + " THEN 2" +
		" WHEN LOWER(tags.name) LIKE @raw_pattern OR " + tagAliasExistsSQL("LOWER(alias) LIKE @raw_pattern") + " THEN 3" +
		" ELSE 4 END AS search_distance"
)

// tagSearchOrderSQL precedes any other ordering of a query selecting
// tagSearchSelectSQL.
const tagSearchOrderSQL = "search_distance ASC"

// containedIn is tagSearchMatchSQL's rule for one name or alias.
func (q tagSearch) containedIn(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, q.raw) || strings.Contains(foldTagText(text), q.folded)
}

// matchedAlias picks the alias to credit for a match: an exact one if there is
// one, otherwise the first that contains the query, otherwise "".
func (q tagSearch) matchedAlias(aliases []catalogm.TagAlias) string {
	first := ""
	for _, a := range aliases {
		if foldTagText(strings.ToLower(a.Alias)) == q.folded {
			return a.Alias
		}
		if first == "" && q.containedIn(a.Alias) {
			first = a.Alias
		}
	}
	return first
}
