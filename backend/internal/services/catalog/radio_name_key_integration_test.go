package catalog

import (
	"math/rand"
	"strings"
	"testing"
	"unicode"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"

	"psychic-homily-backend/internal/testutil"
)

// accentedLatin returns every letter up to U+1EFF that is one ASCII letter
// with combining marks, such as "é", both as one character and as the letter
// followed by its marks. U+1E9B is left out as a known difference.
func accentedLatin() []string {
	var letters []string
	for r := rune(0x80); r <= 0x1EFF; r++ {
		parts := []rune(norm.NFKD.String(string(r)))
		if r == 0x1E9B || len(parts) < 2 || parts[0] > unicode.MaxASCII || !unicode.IsLetter(parts[0]) {
			continue
		}
		onlyMarks := true
		for _, mark := range parts[1:] {
			onlyMarks = onlyMarks && unicode.Is(unicode.Mn, mark)
		}
		if onlyMarks {
			letters = append(letters, string(r), norm.NFD.String(string(r)))
		}
	}
	return letters
}

// normalizeName and radio_normalize_name are compared with each other by
// whereRadioNormalized, so they must give one key for every name written in
// ASCII and accented Latin letters.
//
// They do not agree beyond that, and stated below is how. The SQL key trims
// every character outside a-z and 0-9 from the edges; the Go key keeps letters
// and digits of every script. unaccent spells out letters that the Go key keeps,
// and keeps compatibility characters that the Go key folds. It runs after
// lowercasing, so where both spell a sign out, the capitals it writes are lost
// at an edge. A pair moving into agreement is as much a change in what matches
// as a pair moving out of it.
func TestRadioNameKeys_GoAndSQLAgree(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	testDB := testutil.SetupTestPostgres(t)
	defer testDB.Cleanup()

	sqlKeys := func(names []string) []string {
		var keys []string
		require.NoError(t, testDB.DB.Raw(
			`SELECT radio_normalize_name(name) FROM unnest(?::text[]) WITH ORDINALITY AS n(name, at) ORDER BY at`,
			pq.Array(names)).Scan(&keys).Error)
		require.Len(t, keys, len(names))
		return keys
	}

	t.Run("generated Latin names", func(t *testing.T) {
		accented := accentedLatin()
		require.Greater(t, len(accented), 800, "the accented alphabet")
		var ascii []string
		for r := rune(1); r <= unicode.MaxASCII; r++ { // Postgres text cannot hold NUL
			ascii = append(ascii, string(r))
		}
		// Every character alone, at each edge and inside, then random mixes.
		names := []string{""}
		for _, c := range append(append([]string{}, ascii...), accented...) {
			names = append(names, c, c+"ab", "ab"+c, "ab"+c+"cd")
		}
		rng := rand.New(rand.NewSource(1))
		for range 5000 {
			var name strings.Builder
			for range 1 + rng.Intn(16) {
				switch rng.Intn(4) {
				case 0:
					name.WriteString(accented[rng.Intn(len(accented))])
				case 1:
					name.WriteString([]string{" ", "  ", "\t", "\n", "&", ".", "/", "'", "-", "!"}[rng.Intn(10)])
				default:
					name.WriteString(ascii[rng.Intn(len(ascii))])
				}
			}
			names = append(names, name.String())
		}
		differing := 0
		for i, sqlKey := range sqlKeys(names) {
			if goKey := normalizeName(names[i]); goKey != sqlKey {
				if differing++; differing <= 10 {
					t.Errorf("%q: Go key %q, SQL key %q", names[i], goKey, sqlKey)
				}
			}
		}
		if differing > 0 {
			t.Errorf("%d of %d names have two keys", differing, len(names))
		}
	})

	t.Run("known differences", func(t *testing.T) {
		differences := []struct{ name, goKey, sqlKey string }{
			{"東京 22", "東京 22", "22"},
			{"Мумий Тролль", "мумии тролль", ""},
			{"فيروز", "فيروز", ""},
			{"Røyksopp", "røyksopp", "royksopp"},
			{"Straße", "straße", "strasse"},
			{"Łona", "łona", "lona"},
			{"Æther", "æther", "aether"},
			{"ANOHNI’s", "anohni’s", "anohni's"},
			{"a\u00a0b", "a b", "a\u00a0b"},
			{"a–b", "a–b", "a-b"},
			{"a®b", "a®b", "a(R)b"},
			{"Foo™", "footm", "foo"},
			{"№ 5", "no 5", "o 5"},
			{"a²b", "a2b", "a²b"},
			{"a½b", "a1⁄2b", "a 1/2b"},
			{"ⓁⒾⓋⒺ", "live", ""},
			{"a\u1e9bb", "asb", "a\u1e9bb"},
			{"ae\u0363b", "aeb", "ae\u0363b"}, // a combining letter, not an accent
		}
		var names []string
		for _, d := range differences {
			names = append(names, d.name)
		}
		for i, sqlKey := range sqlKeys(names) {
			d := differences[i]
			if goKey := normalizeName(d.name); goKey != d.goKey || sqlKey != d.sqlKey {
				t.Errorf("%q: Go key %q, SQL key %q; stated as %q and %q", d.name, goKey, sqlKey, d.goKey, d.sqlKey)
			}
		}
	})
}
