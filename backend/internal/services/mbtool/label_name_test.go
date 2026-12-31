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
