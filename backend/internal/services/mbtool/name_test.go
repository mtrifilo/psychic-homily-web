package mbtool

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNameKey(t *testing.T) {
	assert.Equal(t, NameKey("Sam  & The Band\u2019s"), NameKey("SAM and the band's"))
	assert.Equal(t, NameKey("Jay-Z 'n' Co"), NameKey("Jay\u2010Z \u2018n\u2019 Co"))
	assert.Equal(t, NameKey("Ayr"), NameKey("A\u202ay\u200br"))
	for _, pair := range [][2]string{{"Bjork", "Björk"}, {"A.B.", "AB"}, {"坂本", "山本"}, {"The Moon", "Moon"}} {
		assert.NotEqual(t, NameKey(pair[0]), NameKey(pair[1]))
	}
}

func TestLooseKey(t *testing.T) {
	assert.Equal(t, LooseKey("P.O.S"), LooseKey("POS"))
	assert.Equal(t, LooseKey("Mini Skirt"), LooseKey("miniskirt"))
	assert.Equal(t, LooseKey("Sigur R\u00f3s"), LooseKey("Sigur Ros"))
	assert.NotEqual(t, LooseKey("Trh\u00e4"), LooseKey("Trh\u00e4 \u6771\u4eac"), "letters outside Latin count")
	assert.NotEqual(t, LooseKey("!!!"), LooseKey("???"))
}
