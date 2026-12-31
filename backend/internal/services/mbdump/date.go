package mbdump

import (
	"fmt"
	"strconv"
	"time"
)

// Date is a date as far as MusicBrainz knows it: a day, or a month or year with
// the rest 0. The zero Date is no date.
type Date struct{ Year, Month, Day int }

// Years outside of these are mistakes in the download.
const MinYear, MaxYear = 1900, 2100

// The values of Date.Precision.
const (
	FullDate  = "full"
	MonthOnly = "month"
	YearOnly  = "year"
	NoDate    = "none"
)

// Precision says how much of the date is known.
func (d Date) Precision() string {
	switch {
	case d.Year == 0:
		return NoDate
	case d.Month == 0:
		return YearOnly
	case d.Day == 0:
		return MonthOnly
	}
	return FullDate
}

// String is the known part: "2026-03-14", "2026-03", "2026", or empty.
func (d Date) String() string {
	switch d.Precision() {
	case FullDate:
		return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day)
	case MonthOnly:
		return fmt.Sprintf("%04d-%02d", d.Year, d.Month)
	case YearOnly:
		return fmt.Sprintf("%04d", d.Year)
	}
	return ""
}

// Before orders dates as MusicBrainz does for the first release of an album:
// where one is unknown and the other is not, the known one comes first. So
// 2026-03 is before 2026, and any date before none.
func (d Date) Before(other Date) bool {
	for _, part := range [][2]int{{d.Year, other.Year}, {d.Month, other.Month}, {d.Day, other.Day}} {
		if a, b := part[0], part[1]; a != b {
			return a != 0 && (b == 0 || a < b)
		}
	}
	return false
}

// parseDate reads the columns year, month and day. What follows an unknown part
// is dropped, and so is a day that its month does not have.
func parseDate(fields [][]byte) (Date, error) {
	var parts [3]int
	for i, field := range fields {
		if string(field) == null {
			break
		}
		n, err := strconv.Atoi(string(field))
		if err != nil || n < 0 || i == 1 && n > 12 || i == 2 && n > 31 {
			return Date{}, fmt.Errorf("%q is not a part of a date", field)
		}
		if n == 0 {
			break
		}
		parts[i] = n
	}
	d := Date{Year: parts[0], Month: parts[1], Day: parts[2]}
	if d.Day != 0 && time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC).Day() != d.Day {
		d.Day = 0
	}
	return d, nil
}
