package mbtool

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLabelNamesThatNameNoLabel(t *testing.T) {
	for name, want := range map[string]bool{
		"3245973 Records": true, " 12345 records us ": true, "1234 Records": false, "4AD": false,
		"2000 Records": false, "12345 Recordings": false, "12345 Records USA": false,
	} {
		assert.Equal(t, want, IsDistributorPlaceholder(name), name)
	}
	for name, want := range map[string]bool{"[no label]": true, " [unknown] ": true, "[PIAS] Recordings": false, "[": false} {
		assert.Equal(t, want, IsLabelPlaceholder(name), name)
	}
	for name, want := range map[string]bool{"Self‐Released": true, "DistroKid": true, "Independent": true, "Independent Project Records": false} {
		assert.Equal(t, want, StandsForNoLabel(name), name)
	}
}

func TestShortLabelName(t *testing.T) {
	for name, want := range map[string]string{
		"Domino Recording Co.": "domino", "Everloving, Inc.": "everloving", "Records": "records", "4AD": "4ad", "Sunny Records": "sunny", "Label Records": "label",
	} {
		assert.Equal(t, want, ShortLabelName(name), name)
	}
}

func TestIsRecordLabel(t *testing.T) {
	assert.True(t, IsRecordLabel("Warp", "Original Production"))
	assert.True(t, IsRecordLabel("Warp", ""))
	for _, l := range [][2]string{{"Warp", "Holding"}, {"Warp", "Bootleg Production"}, {"[no label]", ""}, {"Bandcamp", ""}, {"3245973 Records", ""}} {
		assert.False(t, IsRecordLabel(l[0], l[1]), l)
	}
}
