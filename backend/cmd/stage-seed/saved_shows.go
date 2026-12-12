package main

import (
	"flag"
	"fmt"

	engagementm "psychic-homily-backend/internal/models/engagement"
)

const (
	savedShowsScenario = "saved-shows"

	defaultSavedShows = 5
	maxSavedShows     = 20
	// maxSavedFromAhead bounds --from so the saved shows stay in the next few
	// months of the calendar panel.
	maxSavedFromAhead = 60
)

// savedShows is the test user having saved a handful of the test venue's
// upcoming shows, one a week from three days after --from, for the library
// and the saved-shows calendar.
type savedShows struct {
	count int
	from  string
}

func (v *savedShows) register(fs *flag.FlagSet) {
	fs.IntVar(&v.count, "count", defaultSavedShows, "saved shows, 1 to 20")
	fs.StringVar(&v.from, "from", "", "venue-local day the weekly shows count from, YYYY-MM-DD (default today, at most 60 days ahead)")
}

func (v *savedShows) apply(s *seeder) error {
	if v.count < 1 || v.count > maxSavedShows {
		return fmt.Errorf("--count must be 1 to %d", maxSavedShows)
	}
	from, err := s.parseDayWithin("from", v.from, 0, maxSavedFromAhead)
	if err != nil {
		return err
	}

	main, err := s.ensureVenue(mainVenue)
	if err != nil {
		return err
	}
	// The pool's last artist is this scenario's alone; see venueAlertArtists.
	artist, err := s.ensureArtist(artistPoolSize)
	if err != nil {
		return err
	}
	specs := make([]showSpec, 0, v.count)
	for i := 0; i < v.count; i++ {
		specs = append(specs, showSpec{
			key:       fmt.Sprintf("%02d", i+1),
			eventDate: venueLocalDay(from, 3+7*i, s.loc),
			venue:     main,
			artist:    artist,
		})
	}
	saved, err := s.ensureShows(savedShowsScenario, specs)
	if err != nil {
		return err
	}
	if err := s.ensureBookmarks(engagementm.BookmarkEntityShow, engagementm.BookmarkActionSave, saved); err != nil {
		return err
	}
	s.printf("saved-shows: venue %d (%s), the test user has saved %d shows: %v\n",
		main, s.in.venueSlug(mainVenue), len(saved), saved)
	return nil
}
