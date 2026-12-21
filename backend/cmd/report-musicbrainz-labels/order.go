package main

import (
	"cmp"
	"slices"
	"time"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
)

// showDates is when an artist's next show and last show are; nil means it has
// none.
type showDates struct {
	next, last *time.Time
}

// upcoming reports whether the artist has an upcoming show.
func (d showDates) upcoming() bool { return d.next != nil }

// showGroup ranks an artist for orderByNextShow: an upcoming show first, then
// only a past show, then no show.
func (d showDates) showGroup() int {
	switch {
	case d.upcoming():
		return 0
	case d.last != nil:
		return 1
	default:
		return 2
	}
}

// orderByNextShow returns the artists in labelreport.OrderByNextShow order:
// those with a next show, the soonest first; then those with only a last
// show, the most recent first; then those with neither. Ties go by id
// ascending, so the order is total. An artist missing from dates has neither.
// artists is left as it is.
func orderByNextShow(artists []labelreport.Artist, dates map[uint]showDates) []labelreport.Artist {
	out := slices.Clone(artists)
	slices.SortFunc(out, func(a, b labelreport.Artist) int {
		da, db := dates[a.ID], dates[b.ID]
		ga, gb := da.showGroup(), db.showGroup()
		if ga != gb {
			return cmp.Compare(ga, gb)
		}
		switch ga {
		case 0:
			if c := da.next.Compare(*db.next); c != 0 {
				return c
			}
		case 1:
			if c := db.last.Compare(*da.last); c != 0 {
				return c
			}
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}
