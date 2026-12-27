package catalog

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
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

// minFoldedContainsLength is the shortest folded query that matches part of a
// longer name. A shorter one still matches a whole name: "dc" is "D.C.", and is
// not the start of every tag beginning with those letters.
const minFoldedContainsLength = 4

// matchesNothing is a pattern no text satisfies, in Postgres and in Go.
const matchesNothing = "a^"

// foldedPrefixPattern matches text that spells folded from the start of a word,
// with any ignored characters between its letters. The word start is what keeps
// "trap" from matching "alt rap", where only dropping the space puts the letters
// side by side.
//
// The ignored set covers every ASCII punctuation character, so nothing left in
// folded is a regular-expression operator. The syntax used means the same to
// Postgres and to Go.
func foldedPrefixPattern(folded string) string {
	length := utf8.RuneCountInString(folded)
	if length < minFoldedContainsLength || length > catalogm.MaxTagNameLength {
		return matchesNothing
	}
	var class strings.Builder
	for _, r := range tagTextIgnored {
		if strings.ContainsRune(`\]^-[`, r) {
			class.WriteByte('\\')
		}
		class.WriteRune(r)
	}
	letters := strings.Split(folded, "")
	return "(?:^|[" + class.String() + "])" + strings.Join(letters, "["+class.String()+"]*")
}

// tagSearch is one typed query against tag names and aliases, as written and
// folded. Case is folded by whichever side compares, so the two operands always
// go through the same LOWER.
type tagSearch struct {
	raw     string
	folded  string
	pattern string
}

// newTagSearch trims the query. One that folds to fewer than two characters is
// matched only as written: "c++" is not the tag "c".
func newTagSearch(query string) tagSearch {
	raw := strings.TrimSpace(query)
	if raw == "" {
		raw = query
	}
	folded := foldTagText(raw)
	// Built before the fallback below, which puts punctuation back.
	pattern := foldedPrefixPattern(folded)
	if utf8.RuneCountInString(folded) < 2 {
		folded = raw
	}
	return tagSearch{raw: raw, folded: folded, pattern: pattern}
}

// binds are the named arguments of tagSearchMatchSQL and tagSearchSelectSQL.
func (q tagSearch) binds() map[string]any {
	return map[string]any{
		"ignored":        tagTextIgnored,
		"raw":            q.raw,
		"folded":         q.folded,
		"raw_pattern":    shared.LikePattern(q.raw),
		"folded_pattern": q.pattern,
	}
}

func tagAliasExistsSQL(condition string) string {
	return "EXISTS (SELECT 1 FROM tag_aliases WHERE tag_aliases.tag_id = tags.id AND (" + condition + "))"
}

// Each takes a column that is a literal in the calling code.
func tagTextIsQuerySQL(column string) string {
	return "LOWER(" + column + ") = LOWER(@raw)"
}

func tagTextIsQueryFoldedSQL(column string) string {
	return foldedTagTextSQL(column) + " = LOWER(@folded)"
}

func tagTextContainsQuerySQL(column string) string {
	return "LOWER(" + column + ") LIKE LOWER(@raw_pattern)"
}

func tagTextMatchesQuerySQL(column string) string {
	return "(" + tagTextContainsQuerySQL(column) + " OR " + tagTextIsQueryFoldedSQL(column) +
		" OR LOWER(" + column + ") ~ LOWER(@folded_pattern))"
}

var (
	// tagSearchMatchSQL is membership: a tag whose name or any alias matches the
	// query as typed or folded.
	tagSearchMatchSQL = "(" + tagTextMatchesQuerySQL("tags.name") + " OR " +
		tagAliasExistsSQL(tagTextMatchesQuerySQL("alias")) + ")"

	// tagSearchSelectSQL adds how closely each tag matches, closest lowest: the
	// name as typed, the name in another spelling, an alias, text containing the
	// query as typed, and last text containing it in another spelling.
	//
	// It is computed from public text alone, so ordering by it says nothing
	// about rows the visible count withholds.
	tagSearchSelectSQL = "tags.*, CASE" +
		" WHEN " + tagTextIsQuerySQL("tags.name") + " THEN 0" +
		" WHEN " + tagTextIsQueryFoldedSQL("tags.name") + " THEN 1" +
		" WHEN " + tagAliasExistsSQL(tagTextIsQuerySQL("alias")+" OR "+tagTextIsQueryFoldedSQL("alias")) + " THEN 2" +
		" WHEN " + tagTextContainsQuerySQL("tags.name") + " OR " + tagAliasExistsSQL(tagTextContainsQuerySQL("alias")) + " THEN 3" +
		" ELSE 4 END AS search_distance"
)

// tagSearchOrderSQL precedes any other ordering of a query selecting
// tagSearchSelectSQL.
const tagSearchOrderSQL = "search_distance ASC"

// creditAliases fills MatchedAlias on each result an alias found better than
// the name did: an alias that is the query, unless the name is too; otherwise,
// when the name does not match at all, the first alias that does. The add tag
// dialog reads an exact alias as "this tag exists", so a name that merely
// contains the query must not hide one. It restates tagSearchMatchSQL's rule, and
// TestTagSearch_AliasCreditAgreesWithSQL holds the two together.
//
// aliases arrive in the order ties are to be broken in.
func (q tagSearch) creditAliases(results []contracts.TagSearchResult, aliases []catalogm.TagAlias) error {
	spelling, err := regexp.Compile(strings.ToLower(q.pattern))
	if err != nil {
		return fmt.Errorf("failed to compile tag search pattern: %w", err)
	}
	raw, folded := strings.ToLower(q.raw), strings.ToLower(q.folded)
	is := func(text string) bool {
		text = strings.ToLower(text)
		return text == raw || foldTagText(text) == folded
	}
	matches := func(text string) bool {
		return is(text) || strings.Contains(strings.ToLower(text), raw) ||
			spelling.MatchString(strings.ToLower(text))
	}

	byTag := make(map[uint][]string, len(results))
	for _, a := range aliases {
		byTag[a.TagID] = append(byTag[a.TagID], a.Alias)
	}
	for i := range results {
		name := results[i].Tag.Name
		if is(name) {
			continue
		}
		candidates := byTag[results[i].Tag.ID]
		at := slices.IndexFunc(candidates, is)
		if at < 0 && !matches(name) {
			at = slices.IndexFunc(candidates, matches)
		}
		if at >= 0 {
			results[i].MatchedAlias = candidates[at]
		}
	}
	return nil
}
