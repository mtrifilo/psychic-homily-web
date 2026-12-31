package main

import (
	"flag"
	"fmt"
	"strconv"
	"strings"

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
	artist, err := s.ensureArtist(savedShowsScenario, 1)
	if err != nil {
		return err
	}
	specs := make([]showSpec, 0, v.count)
	for i := 0; i < v.count; i++ {
		specs = append(specs, showSpec{
			key:       fmt.Sprintf("%02d", i+1),
			eventDate: venueLocalDay(from, 3+7*i, s.loc),
			venue:     main,
			artists:   []int64{artist},
		})
	}
	saved, err := s.ensureShows(savedShowsScenario, specs)
	if err != nil {
		return err
	}
	if err := s.ensureBookmarks(engagementm.BookmarkEntityShow, engagementm.BookmarkActionSave, saved); err != nil {
		return err
	}
	// Saves of other shows are the test user's own and not this scenario's to
	// remove; say how many there are, since the library and the calendar
	// panel list them too.
	others, err := count(s.tx, `SELECT count(*) FROM user_bookmarks
		WHERE user_id = ? AND entity_type = ? AND action = ? AND NOT (entity_id = ANY(?)) AND NOT (entity_id = ANY(?))`,
		s.user.ID, string(engagementm.BookmarkEntityShow), string(engagementm.BookmarkActionSave), idArray(saved), idArray(s.removedShows))
	if err != nil {
		return fmt.Errorf("count the test user's other saves: %w", err)
	}
	s.printf("saved-shows: venue %d (%s), the test user has saved %d shows: %v (and %d other shows, left as they are)\n",
		main, s.in.venueSlug(mainVenue), len(saved), saved, others)
	ids := make([]string, len(saved))
	for i, id := range saved {
		ids[i] = strconv.FormatInt(id, 10)
	}
	return s.result(savedShowsScenario, main, "saved="+strings.Join(ids, ","), "other_saves="+strconv.FormatInt(others, 10))
}
