package albums

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"psychic-homily-backend/internal/services/mbtool"
)

var (
	inBrackets = regexp.MustCompile(`[(\[][^()\[\]]*[)\]]`)
	formatWord = regexp.MustCompile(`[\s:,-]+(ep|e\.p\.|lp|l\.p\.|album|single)$`)
	// partDot is the dot in "vol.2", which has no space after it.
	partDot = regexp.MustCompile(`\b(vol|pt)\.`)
)

// titleWords are the words of a title without what one entry of an album has and
// another lacks: notes in brackets, a format at the end, a "the" at the start,
// accents and punctuation. A title made of nothing else keeps all its words.
func titleWords(title string) []string {
	key := mbtool.NameKey(title)
	return wordsOf(key, inBrackets.ReplaceAllString(key, " "))
}

// WholeTitle is a title in one word, brackets included: an edition with a note in
// them has another one.
func WholeTitle(title string) string {
	key := mbtool.NameKey(title)
	return strings.Join(wordsOf(key, key), "")
}

// wordsOf gives the words of short, or of all of key when short leaves none.
func wordsOf(key, short string) []string {
	key, short = partDot.ReplaceAllString(key, "$1 "), partDot.ReplaceAllString(short, "$1 ")
	short = formatWord.ReplaceAllString(strings.TrimSpace(short), "")
	words := bareWords(strings.TrimPrefix(short, "the "))
	if len(words) == 0 || len(words) == 1 && words[0] == "the" {
		words = bareWords(key)
	}
	if len(words) == 0 {
		words = strings.Fields(key)
	}
	for i, word := range words {
		if same, ok := sameWord[word]; ok {
			words[i] = same
		} else if same, ok := partNumber[word]; ok && i > 0 && (words[i-1] == "vol" || words[i-1] == "pt") {
			words[i] = same
		}
	}
	return words
}

// sameWord gives one form to words that titles write in two ways. The Roman
// numerals I, V and X are letters and words too, so they and other ways to write a
// number are in partNumber, which counts only after "vol" or "pt".
var sameWord = map[string]string{"volume": "vol", "part": "pt", "ii": "2", "iii": "3", "iv": "4", "vi": "6", "vii": "7", "viii": "8", "ix": "9"}

var partNumber = func() map[string]string {
	numbers := map[string]string{}
	for _, written := range []string{
		"i ii iii iv v vi vii viii ix x xi xii xiii xiv xv xvi xvii xviii xix xx",
		"one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty",
	} {
		for i, word := range strings.Fields(written) {
			numbers[word] = strconv.Itoa(i + 1)
		}
	}
	return numbers
}()

// ofAct are the words of a title without the act's name before them, both from
// titleWords. A title that says it has none is the name itself.
func ofAct(words, act []string) []string {
	switch joined := strings.Join(words, ""); {
	case joined == "selftitled" || joined == "untitled" || joined == "st":
		return act
	case len(words) > len(act) && slices.Equal(words[:len(act)], act):
		return words[len(act):]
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
	// In a title shorter than the first no letter may differ, and in one shorter
	// than the second only one: it would be another word. In any other, two.
	oneSlipLetters, twoSlipLetters = 4, 8
)

func sameTitle(a, b []string) bool { return strings.Join(a, "") == strings.Join(b, "") }

// TitleKeys are the texts of which two titles of one album share at least one: the
// title without its brackets, and with them, since a volume can stand in them.
func TitleKeys(title string) []string {
	return slices.Compact([]string{strings.Join(titleWords(title), ""), WholeTitle(title)})
}

func shareTitle(a, b string) bool {
	return slices.ContainsFunc(TitleKeys(a), func(key string) bool { return slices.Contains(TitleKeys(b), key) })
}

// nearTitle reports whether two titles can name one album: they are the same, or
// one is the beginning of the other, as without its subtitle, or they differ in a
// letter or two and in no digit: 1 and 2 are two parts of a series. A beginning can
// be the first part of one too, and counts all the same.
func nearTitle(a, b []string) bool {
	if sameTitle(a, b) {
		return true
	}
	short, long := a, b
	if len(short) > len(long) {
		short, long = long, short
	}
	if slices.Equal(short, long[:len(short)]) {
		return true
	}
	x, y := []rune(strings.Join(a, "")), []rune(strings.Join(b, ""))
	slips := 2
	switch n := min(len(x), len(y)); {
	case n < oneSlipLetters:
		return false
	case n < twoSlipLetters:
		slips = 1
	}
	return digits(x) == digits(y) && distance(x, y) <= slips
}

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
