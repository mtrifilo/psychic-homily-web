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
// ownership checks and dry-run handling. Adding one that writes the tables the
// seeder already knows (venues, artists, shows with their links and text-only
// names, the test user's bookmarks) is a file with a type that implements this interface and
// one entry in scenarios. It bills its own artists (artistName takes the
// scenario), so it can never collide with another scenario's bill. A scenario
// that writes any other table must also teach the reference check which of
// those rows are the tool's own (ownedChildPredicate or userOwnedRefTables in
// refs.go) and the counts (counts.go), or clean will refuse its rows as
// someone else's. Alert state of the main venue belongs to venue-alert.
type scenario interface {
	// register adds the scenario's own flags.
	register(fs *flag.FlagSet)
	// apply writes through s; a refusal is an error and rolls everything back.
	apply(s *seeder) error
}

// scenarios is every scenario by the name a run, a feature-map entry or a
// skill refers to it by. The name is also part of each of its shows' keys.
var scenarios = map[string]func() scenario{
	venueAlertScenario:  func() scenario { return &venueAlert{} },
	savedShowsScenario:  func() scenario { return &savedShows{} },
	partyNightsScenario: func() scenario { return &partyNights{} },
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
	d, err := time.ParseInLocation(time.DateOnly, raw, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a YYYY-MM-DD day", raw)
	}
	return d, nil
}

// parseDayWithin reads the day flag named name and refuses a day outside
// today plus minDays to today plus maxDays, venue-local.
func (s *seeder) parseDayWithin(name, raw string, minDays, maxDays int) (time.Time, error) {
	day, err := parseDay(raw, s.now, s.loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("--%s: %w", name, err)
	}
	todayLocal := today(s.now, s.loc)
	if offset := int(day.Sub(todayLocal).Hours() / 24); offset < minDays || offset > maxDays {
		return time.Time{}, fmt.Errorf("--%s must be from %d to %d days from today (venue-local today is %s)",
			name, minDays, maxDays, todayLocal.Format(time.DateOnly))
	}
	return day, nil
}
