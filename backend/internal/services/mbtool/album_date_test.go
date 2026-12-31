package mbtool

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/internal/services/mbdump"
)

func TestReadAlbumDate(t *testing.T) {
	pressing := func(status string, year, month, day int) *mbdump.Pressing {
		return &mbdump.Pressing{Status: status, Date: mbdump.Date{Year: year, Month: month, Day: day}}
	}
	for name, c := range map[string]struct {
		pressings   []*mbdump.Pressing
		first, full string
		year        int
		older       string
	}{
		"the first official date":       {[]*mbdump.Pressing{pressing("Official", 2026, 5, 1), pressing("Official", 2026, 3, 9)}, "2026-03-09", "2026-03-09", 2026, ""},
		"a month is stored as the year": {[]*mbdump.Pressing{pressing("Official", 2026, 3, 0)}, "2026-03", "", 2026, ""},
		"an undated official pressing": {[]*mbdump.Pressing{pressing("Official", 2026, 0, 0), pressing("Official", 0, 0, 0)}, "2026", "", 2026,
			"1 of its 2 official pressings have no date"},
		"an earlier promotion": {[]*mbdump.Pressing{pressing("Official", 2026, 0, 0), pressing("Promotion", 2025, 0, 0)}, "2026", "", 2026,
			"a pressing of status Promotion is dated 2025"},
		"an earlier promotion and an undated one": {[]*mbdump.Pressing{pressing("Official", 2026, 0, 0), pressing("Official", 0, 0, 0), pressing("Promotion", 2025, 0, 0)}, "2026", "", 2026,
			"a pressing of status Promotion is dated 2025"},
		"an earlier bootleg":   {[]*mbdump.Pressing{pressing("Official", 2026, 0, 0), pressing("Bootleg", 2025, 0, 0)}, "2026", "", 2026, ""},
		"no official pressing": {[]*mbdump.Pressing{pressing("", 2025, 1, 1)}, "", "", 0, ""},
		"no pressing whatever": {nil, "", "", 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := ReadAlbumDate(c.pressings)
			date, year := got.Stored()
			assert.Equal(t, c.first, got.First.String())
			assert.Equal(t, c.full, deref(date))
			assert.Equal(t, c.year, deref(year))
			assert.Equal(t, c.older, got.MayBeOlder())
		})
	}
}

func deref[T any](p *T) (out T) {
	if p != nil {
		out = *p
	}
	return out
}
