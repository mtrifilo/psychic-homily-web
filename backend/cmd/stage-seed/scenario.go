package main

import (
	"flag"
	"fmt"
	"sort"
	"time"

	"psychic-homily-backend/internal/utils"
)

// scenario is one named state of stage test data. apply converges the
// instance's rows for the scenario to exactly what its options describe:
// missing rows are created, drifted ones restored, the scenario's other rows
// removed. Running it twice with the same options changes nothing.
//
// A scenario writes only through the seeder, which owns the markers, the
// ownership checks and dry-run handling. Adding one is a file with a type
// that implements this interface and one entry in scenarios.
type scenario interface {
	// register adds the scenario's own flags.
	register(fs *flag.FlagSet)
	// apply writes through s; a refusal is an error and rolls everything back.
	apply(s *seeder) error
}

// scenarios is every scenario by the name a run, a feature-map entry or a
// skill refers to it by.
var scenarios = map[string]func() scenario{
	"venue-alert": func() scenario { return &venueAlert{} },
	"saved-shows": func() scenario { return &savedShows{} },
}

func scenarioNames() []string {
	names := make([]string, 0, len(scenarios))
	for name := range scenarios {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// venueLocalDay is the instant a date-only show on day plus offset days takes
// place: the repo's 20:00 venue-local convention for a show with no stated
// time.
func venueLocalDay(day time.Time, offsetDays int, loc *time.Location) time.Time {
	d := day.AddDate(0, 0, offsetDays)
	return time.Date(d.Year(), d.Month(), d.Day(), utils.DateOnlyEventHour, 0, 0, 0, loc)
}

// today is the current venue-local calendar day, at midnight in loc.
func today(now time.Time, loc *time.Location) time.Time {
	n := now.In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
}

// parseDay reads a YYYY-MM-DD flag as a venue-local day; empty means today.
func parseDay(raw string, now time.Time, loc *time.Location) (time.Time, error) {
	if raw == "" {
		return today(now, loc), nil
	}
	d, err := time.ParseInLocation(dayLayout, raw, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a YYYY-MM-DD day", raw)
	}
	return d, nil
}

func daysBetween(from, to time.Time) int {
	return int(to.Sub(from).Hours() / 24)
}
