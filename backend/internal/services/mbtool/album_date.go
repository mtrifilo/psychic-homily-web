package mbtool

import (
	"cmp"
	"fmt"

	"psychic-homily-backend/internal/services/mbdump"
)

// Years outside of these are mistakes in the download.
const MinAlbumYear, MaxAlbumYear = 1900, 2100

// AlbumDate is the date of an album: the first one of its official pressings.
type AlbumDate struct {
	// First is the zero Date when no official pressing has a plausible one.
	First mbdump.Date
	// Official counts the official pressings, and Undated those of them without a
	// plausible date.
	Official, Undated int
	// Other is the first date of the pressings of another status, and OtherStatus
	// is theirs. Bootlegs and pseudo-releases do not count.
	Other       mbdump.Date
	OtherStatus string
}

// ReadAlbumDate reads the date from all pressings of one album.
func ReadAlbumDate(pressings []*mbdump.Pressing) AlbumDate {
	var out AlbumDate
	for _, p := range pressings {
		dated := p.Date.Year >= MinAlbumYear && p.Date.Year <= MaxAlbumYear
		switch {
		case p.Status == mbdump.StatusOfficial:
			out.Official++
			if !dated {
				out.Undated++
			} else if p.Date.Before(out.First) {
				out.First = p.Date
			}
		case dated && !p.IsUnauthorized() && p.Date.Before(out.Other):
			out.Other, out.OtherStatus = p.Date, cmp.Or(p.Status, "none")
		}
	}
	return out
}

// Stored is First as our releases can hold it: a date only when the day is known,
// and the year whenever there is one.
func (d AlbumDate) Stored() (date *string, year *int) {
	if d.First.Precision() == mbdump.FullDate {
		full := d.First.String()
		date = &full
	}
	if d.First.Year != 0 {
		year = &d.First.Year
	}
	return date, year
}

// MayBeOlder says why the album can be of an earlier year than First. Else it is
// empty.
func (d AlbumDate) MayBeOlder() string {
	switch {
	case d.First.Year == 0:
		return ""
	case d.Undated > 0:
		return fmt.Sprintf("%d of its %d official pressings have no date", d.Undated, d.Official)
	case d.Other.Year != 0 && d.Other.Year < d.First.Year:
		return fmt.Sprintf("a pressing of status %s is dated %s", d.OtherStatus, d.Other)
	}
	return ""
}
