package main

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
)

func TestOrderByNextShow(t *testing.T) {
	base := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	at := func(days int) *time.Time {
		tm := base.AddDate(0, 0, days)
		return &tm
	}
	artists := func(ids ...uint) []labelreport.Artist {
		out := make([]labelreport.Artist, len(ids))
		for i, id := range ids {
			out[i] = labelreport.Artist{ID: id}
		}
		return out
	}

	for _, tc := range []struct {
		name  string
		in    []uint
		dates map[uint]showDates
		want  []uint
	}{
		{
			name: "upcoming first soonest first, then past most recent first, then neither by id",
			in:   []uint{1, 2, 3, 4, 5, 6, 7},
			dates: map[uint]showDates{
				2: {last: at(-30)},
				3: {next: at(7)},
				4: {last: at(-2)},
				6: {next: at(1)},
			},
			want: []uint{6, 3, 4, 2, 1, 5, 7},
		},
		{
			name: "a past show does not lift an artist with an upcoming show",
			in:   []uint{1, 2},
			dates: map[uint]showDates{
				1: {last: at(-1)},
				2: {next: at(300), last: at(-400)},
			},
			want: []uint{2, 1},
		},
		{
			name: "within the upcoming group the past show plays no part",
			in:   []uint{1, 2},
			dates: map[uint]showDates{
				1: {next: at(3), last: at(-1)},
				2: {next: at(2), last: at(-900)},
			},
			want: []uint{2, 1},
		},
		{
			name: "ties on the next show go by id",
			in:   []uint{9, 4, 7},
			dates: map[uint]showDates{
				9: {next: at(1)},
				4: {next: at(1)},
				7: {next: at(1)},
			},
			want: []uint{4, 7, 9},
		},
		{
			name: "ties on the last show go by id",
			in:   []uint{8, 3},
			dates: map[uint]showDates{
				8: {last: at(-5)},
				3: {last: at(-5)},
			},
			want: []uint{3, 8},
		},
		{
			name: "one second apart is not a tie",
			in:   []uint{1, 2},
			dates: map[uint]showDates{
				1: {next: ptr(base.Add(time.Second))},
				2: {next: ptr(base)},
			},
			want: []uint{2, 1},
		},
		{
			name: "with no shows at all the order is by id",
			in:   []uint{5, 2, 9, 1},
			want: []uint{1, 2, 5, 9},
		},
		{
			name: "dates for an artist not walked are ignored",
			in:   []uint{2, 1},
			dates: map[uint]showDates{
				99: {next: at(1)},
			},
			want: []uint{1, 2},
		},
		{
			name: "no artists",
			in:   []uint{},
			want: []uint{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := artists(tc.in...)
			before := slices.Clone(in)
			got := orderByNextShow(in, tc.dates)
			ids := make([]uint, len(got))
			for i, a := range got {
				ids[i] = a.ID
			}
			assert.Equal(t, tc.want, ids)
			assert.Equal(t, before, in, "the input is left as it is")
		})
	}
}

// The order does not depend on the order the artists arrive in.
func TestOrderByNextShow_IsTotal(t *testing.T) {
	day := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	past := day.AddDate(0, -1, 0)
	dates := map[uint]showDates{3: {next: &day}, 1: {next: &day}, 5: {last: &past}, 4: {last: &past}}
	want := []labelreport.Artist{{ID: 1}, {ID: 3}, {ID: 4}, {ID: 5}, {ID: 2}, {ID: 6}}
	for _, in := range [][]uint{{1, 2, 3, 4, 5, 6}, {6, 5, 4, 3, 2, 1}, {4, 6, 1, 5, 3, 2}} {
		artists := make([]labelreport.Artist, len(in))
		for i, id := range in {
			artists[i] = labelreport.Artist{ID: id}
		}
		assert.Equal(t, want, orderByNextShow(artists, dates), "%v", in)
	}
}

// An order loadSnapshot does not know is refused before the database is
// touched.
func TestLoadSnapshot_RefusesAnUnknownOrder(t *testing.T) {
	for _, order := range []string{"", "name", "next_show"} {
		_, err := loadSnapshot(nil, order)
		assert.ErrorContains(t, err, "unknown artist order", order)
	}
}

func ptr[T any](v T) *T { return &v }
