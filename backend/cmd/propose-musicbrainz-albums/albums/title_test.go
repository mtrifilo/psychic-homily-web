package albums

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNearTitle(t *testing.T) {
	for _, same := range [][2]string{
		{"Gnosis", "GNOSIS"}, {"The Cooking EP", "Cooking"}, {"Never Come Around (Single)", "Never Come Around"}, {"Cool It : Single", "Cool It"},
		{"Ágætis byrjun", "Agaetis Byrjun"}, {"Ain’t That Enough?", "Aint That Enough"}, {"Obsessed lp", "Obsessed"}, {"Kite (4 track EP)", "Kite"},
		{"Cold Fact", "Cold Fact: The Lost Tapes"}, {"Resurection", "Resurrection"}, {"E.P.", "EP"}, {"東京", "東京"}, {"!!!", "!!!"}, {"(III)", "(iii)"}, {"The EP", "the E.P."}, {"Dirt", "Dirt: The Lost Tapes"}, {"Demo", "Demos"},
		{"Songs, Vol. 2", "Songs, Volume 2"}, {"Kite Pt. 2", "Kite, Part II"}, {"Gnosis 2", "Gnosis II"}, {"Songs Vol. I", "Songs Volume 1"}, {"Kite, Part One", "Kite, Pt. 1"}, {"Kite Vol.XI", "Kite, Volume 11"},
	} {
		assert.True(t, nearTitle(titleWords(same[0]), titleWords(same[1])), same)
		assert.True(t, nearTitle(titleWords(same[1]), titleWords(same[0])), same)
	}
	for _, different := range [][2]string{
		{"Volume 1", "Volume 2"}, {"Automatic Montage 2024", "Automatic Montage 2025"}, {"Red", "Rex"}, {"Automatic Montage Songs", "Automatic Montage Greys"}, {"Redroses", "Red Roses Again"},
		{"Physical Address", "Physical Culture"}, {"!!!", "???"}, {"東京", "大阪"}, {"I", "II"}, {"The EP", "The Album"}, {"Kite Pt. I", "Kite Pt. V"}, {"Vitamin X", "Vitamin 10"}, {"Kite, Part One", "Kite, Part Two"},
	} {
		assert.False(t, nearTitle(titleWords(different[0]), titleWords(different[1])), different)
	}
}

func TestWholeTitle(t *testing.T) {
	assert.Equal(t, WholeTitle("Dream Griever"), WholeTitle("DreamGriever EP"))
	assert.Equal(t, WholeTitle("Southern Air (B-Sides)"), WholeTitle("Southern Air (b\u2010sides)"))
	assert.NotEqual(t, WholeTitle("Southern Air"), WholeTitle("Southern Air (Deluxe)"))
}

func TestShareTitle(t *testing.T) {
	assert.True(t, shareKey(TitleKeys("Songs, Volume 2"), TitleKeys("Songs (Vol. 2)")))
	assert.True(t, shareKey(TitleKeys("Songs"), TitleKeys("Songs (Deluxe)")))
	assert.False(t, shareKey(TitleKeys("Songs (Vol. 1)"), TitleKeys("Songs, Volume 2")))
}

func TestOfAct(t *testing.T) {
	act := []string{"sun", "moon"}
	for title, want := range map[string]string{"Self-Titled": "sun moon", "s/t": "sun moon", "Untitled": "sun moon", "Sun Moon - Gnosis": "gnosis", "Sun Moon": "sun moon", "Sun": "sun"} {
		assert.Equal(t, strings.Fields(want), ofAct(titleWords(title), act), title)
	}
	for _, act := range []string{"The Sun", "Part Time"} {
		assert.Equal(t, titleWords(act), ofAct(titleWords("S/T"), titleWords(act)))
		assert.Equal(t, []string{"gnosis"}, ofAct(titleWords(act+": Gnosis"), titleWords(act)))
	}
}

func TestDistance(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{{"", "", 0}, {"", "abc", 3}, {"kitten", "sitting", 3}, {"björk", "bjork", 1}, {"ab", "ba", 2}} {
		assert.Equal(t, tc.want, distance([]rune(tc.a), []rune(tc.b)), tc)
	}
}
