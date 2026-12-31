package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNearTitle(t *testing.T) {
	for _, same := range [][2]string{
		{"Gnosis", "GNOSIS"}, {"The Cooking EP", "Cooking"}, {"Never Come Around (Single)", "Never Come Around"}, {"Cool It : Single", "Cool It"},
		{"Ágætis byrjun", "Agaetis Byrjun"}, {"Ain’t That Enough?", "Aint That Enough"}, {"Obsessed lp", "Obsessed"}, {"Kite (4 track EP)", "Kite"},
		{"Cold Fact", "Cold Fact: The Lost Tapes"}, {"Resurection", "Resurrection"}, {"E.P.", "EP"}, {"東京", "東京"}, {"!!!", "!!!"}, {"(III)", "(iii)"}, {"The EP", "the E.P."},
	} {
		assert.True(t, nearTitle(titleWords(same[0]), titleWords(same[1])), same)
		assert.True(t, nearTitle(titleWords(same[1]), titleWords(same[0])), same)
	}
	for _, different := range [][2]string{
		{"Demo", "Dema"}, {"Volume 1", "Volume 2"}, {"Automatic Montage 2024", "Automatic Montage 2025"}, {"Red", "Red Rose"}, {"Redroses", "Red Roses Again"},
		{"Physical Address", "Physical Culture"}, {"!!!", "???"}, {"東京", "大阪"}, {"I", "II"}, {"The EP", "The Album"},
	} {
		assert.False(t, nearTitle(titleWords(different[0]), titleWords(different[1])), different)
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
