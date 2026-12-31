package main

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"psychic-homily-backend/internal/services/mbtool"
)

var (
	inBrackets = regexp.MustCompile(`[(\[][^()\[\]]*[)\]]`)
	formatWord = regexp.MustCompile(`[\s:,-]+(ep|e\.p\.|lp|l\.p\.|album|single)$`)
)

// titleWords are the words of a title without what one entry of an album has and
// another lacks: notes in brackets, a format at the end, a "the" at the start,
// accents and punctuation. A title made of nothing else keeps all its words.
func titleWords(title string) []string {
	key := mbtool.NameKey(title)
	short := formatWord.ReplaceAllString(strings.TrimSpace(inBrackets.ReplaceAllString(key, " ")), "")
	words := bareWords(strings.TrimPrefix(short, "the "))
	if len(words) == 0 || len(words) == 1 && words[0] == "the" {
		words = bareWords(key)
	}
	if len(words) == 0 {
		words = strings.Fields(key)
	}
	return words
}

func bareWords(text string) []string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			return r
		case unicode.Is(unicode.Mn, r) || r == '\'' || r == '.':
			return -1
		}
		return ' '
	}, norm.NFKD.String(text))
	return strings.Fields(text)
}

const (
	// A title shorter than this has to be the same: one letter makes another word.
	minNearLetters = 5
	// lettersPerSlip is how many letters there are for each that may differ.
	lettersPerSlip = 8
)

func sameTitle(a, b []string) bool { return strings.Join(a, "") == strings.Join(b, "") }

// nearTitle reports whether two titles can name one album: they are the same, or
// one is the beginning of the other, as without its subtitle, or they differ in a
// letter or two. Titles with other digits are two parts of a series.
func nearTitle(a, b []string) bool {
	if sameTitle(a, b) {
		return true
	}
	short, long := a, b
	if len(short) > len(long) {
		short, long = long, short
	}
	if len(short) < len(long) && letters(short) >= minNearLetters && strings.Join(short, " ") == strings.Join(long[:len(short)], " ") {
		return true
	}
	x, y := []rune(strings.Join(a, "")), []rune(strings.Join(b, ""))
	if digits(x) != digits(y) || min(len(x), len(y)) < minNearLetters {
		return false
	}
	return distance(x, y) <= 1+min(len(x), len(y))/lettersPerSlip
}

func letters(words []string) int { return len([]rune(strings.Join(words, ""))) }

func digits(text []rune) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return r
		}
		return -1
	}, string(text))
}

// distance is how many letters have to be added, dropped or replaced to make b
// of a.
func distance(a, b []rune) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range a {
		above := row[0]
		row[0] = i + 1
		for j := range b {
			change := above
			if a[i] != b[j] {
				change++
			}
			above = row[j+1]
			row[j+1] = min(change, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(b)]
}
