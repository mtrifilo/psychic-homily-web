package main

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strconv"

	engagementm "psychic-homily-backend/internal/models/engagement"
	notificationm "psychic-homily-backend/internal/models/notification"
)

const (
	venueAlertScenario = "venue-alert"

	defaultAlertShows = 11
	// overCapShows is one past the inbox row's list cap of 100 shows.
	overCapShows  = 101
	maxAlertShows = 150
	// alertDayWindow is how far back the alert day may be: the first upcoming
	// show is two weeks after it, so every upcoming show is still ahead.
	alertDayWindow = 13
	// venueAlertArtists is how many of the instance's artists the scenario
	// rotates through; the last artist of the pool is left to saved-shows, so
	// the two scenarios never bill one artist at one venue on one night.
	venueAlertArtists = artistPoolSize - 1

	// movedKey is the key of the show that has moved to the annex.
	movedKey = "moved"
)

// venueAlert is the test user following the test venue and holding one venue
// show alert for one venue-local day, as the product's flush leaves it: one
// in-app notification_log row for (user, venue, day) and the day's batch
// members, every one stamped dispatched so the flush poller never selects
// them. The inbox row and GET /venues/{id}/shows/announced?day= both read the
// batch.
type venueAlert struct {
	day       string
	shows     int
	cancelled bool
	moved     bool
	past      bool
	overCap   bool
}

func (v *venueAlert) register(fs *flag.FlagSet) {
	fs.StringVar(&v.day, "day", "", "venue-local alert day, YYYY-MM-DD (default today, at most 13 days ago)")
	fs.IntVar(&v.shows, "shows", defaultAlertShows, "upcoming shows the alert lists, 1 to 150")
	fs.BoolVar(&v.cancelled, "cancelled", false, "add one cancelled show to the batch")
	fs.BoolVar(&v.moved, "moved", false, "add one show that has since moved to the instance's annex venue")
	fs.BoolVar(&v.past, "past", false, "add one show dated before the alert day")
	fs.BoolVar(&v.overCap, "over-cap", false, "list 101 upcoming shows, one over the inbox row's cap (instead of --shows)")
}

func (v *venueAlert) apply(s *seeder) error {
	shows := v.shows
	if v.overCap {
		if shows != defaultAlertShows {
			return errors.New("choose one of --shows and --over-cap")
		}
		shows = overCapShows
	}
	if shows < 1 || shows > maxAlertShows {
		return fmt.Errorf("--shows must be 1 to %d", maxAlertShows)
	}
	day, err := parseDay(v.day, s.now, s.loc)
	if err != nil {
		return err
	}
	todayLocal := today(s.now, s.loc)
	if age := daysBetween(day, todayLocal); age < 0 || age > alertDayWindow {
		return fmt.Errorf("--day must be today or up to %d days before it (venue-local today is %s)", alertDayWindow, todayLocal.Format(dayLayout))
	}
	dayText := day.Format(dayLayout)

	main, err := s.ensureVenue(mainVenue)
	if err != nil {
		return err
	}
	var annex int64
	if v.moved {
		if annex, err = s.ensureVenue(annexVenue); err != nil {
			return err
		}
	}
	artists := make([]int64, venueAlertArtists)
	for i := range artists {
		if artists[i], err = s.ensureArtist(i + 1); err != nil {
			return err
		}
	}

	// Upcoming shows every three days from two weeks after the alert day; the
	// flagged ones sit on days between and before them, so every show has its
	// own night and no two share a (artist, venue, date) key.
	specs := make([]showSpec, 0, shows+3)
	for i := 0; i < shows; i++ {
		specs = append(specs, showSpec{
			key:       fmt.Sprintf("%03d", i+1),
			eventDate: venueLocalDay(day, 14+3*i, s.loc),
			venue:     main,
			artist:    artists[i%len(artists)],
		})
	}
	if v.cancelled {
		specs = append(specs, showSpec{key: "cancelled", eventDate: venueLocalDay(day, 15, s.loc), cancelled: true, venue: main, artist: artists[0]})
	}
	if v.moved {
		specs = append(specs, showSpec{key: movedKey, eventDate: venueLocalDay(day, 16, s.loc), venue: annex, artist: artists[0]})
	}
	if v.past {
		specs = append(specs, showSpec{key: "past", eventDate: venueLocalDay(day, -2, s.loc), venue: main, artist: artists[0]})
	}
	ids, err := s.ensureShows(venueAlertScenario, specs)
	if err != nil {
		return err
	}
	members := make([]int64, 0, len(specs))
	for _, spec := range specs {
		members = append(members, ids[spec.key])
	}

	if err := s.ensureBookmarks(engagementm.BookmarkEntityVenue, engagementm.BookmarkActionFollow, []int64{main}, []int64{main}); err != nil {
		return err
	}
	if err := s.ensureAlertBatch(main, dayText, members); err != nil {
		return err
	}
	if err := s.ensureVenueAlertRow(main, dayText); err != nil {
		return err
	}

	// What the two reads should return: approved, not cancelled, still at
	// the main venue. A past show is still listed; only the flush's email
	// drops it.
	var listed []string
	for _, spec := range specs {
		// By key, not venue id: in a dry run a new main venue and a new annex
		// are both id 0.
		if !spec.cancelled && spec.key != movedKey {
			listed = append(listed, strconv.FormatInt(ids[spec.key], 10))
		}
	}
	s.printf("venue-alert: venue %d (%s), alert day %s, %d batch members; the inbox row and /venues/%d/shows/announced?day=%s should list %d: %v\n",
		main, s.in.venueSlug(mainVenue), dayText, len(members), main, dayText, len(listed), listed)
	return nil
}

// ensureAlertBatch makes the venue's batch exactly members on day, each row
// stamped dispatched. An undispatched row is what the stage flush poller
// selects, and a flush would resolve followers and could send mail; a
// stamped row is one the flush has already finished with.
func (s *seeder) ensureAlertBatch(venue int64, day string, members []int64) error {
	if venue == 0 {
		s.change(fmt.Sprintf("add %d batch members for the new venue on %s, stamped dispatched", len(members), day))
		return nil
	}
	var rows []struct {
		AlertDay   string
		ShowID     int64
		Dispatched bool
	}
	if err := s.tx.Raw(`SELECT to_char(alert_day, 'YYYY-MM-DD') AS alert_day, show_id, dispatched_at IS NOT NULL AS dispatched
		FROM venue_show_alert_batch WHERE venue_id = ? ORDER BY alert_day, show_id`, venue).Scan(&rows).Error; err != nil {
		return fmt.Errorf("read the alert batch of venue %d: %w", venue, err)
	}
	owned, err := s.ownedRows(nil)
	if err != nil {
		return err
	}
	have := map[int64]bool{}
	for _, r := range rows {
		if !slices.Contains(owned.shows, r.ShowID) {
			return fmt.Errorf("refusing: venue %d's alert batch holds show %d, which this tool did not create", venue, r.ShowID)
		}
		if r.AlertDay != day || !slices.Contains(members, r.ShowID) {
			if err := s.exec(fmt.Sprintf("remove show %d from venue %d's batch of %s", r.ShowID, venue, r.AlertDay),
				`DELETE FROM venue_show_alert_batch WHERE venue_id = ? AND alert_day = ?::date AND show_id = ?`,
				venue, r.AlertDay, r.ShowID); err != nil {
				return err
			}
			continue
		}
		have[r.ShowID] = true
		if !r.Dispatched {
			if err := s.exec(fmt.Sprintf("stamp show %d in venue %d's batch of %s dispatched", r.ShowID, venue, day),
				`UPDATE venue_show_alert_batch SET dispatched_at = NOW() WHERE venue_id = ? AND alert_day = ?::date AND show_id = ?`,
				venue, day, r.ShowID); err != nil {
				return err
			}
		}
	}
	for _, id := range members {
		if have[id] {
			continue
		}
		if err := s.exec(fmt.Sprintf("add show %d to venue %d's batch of %s, stamped dispatched", id, venue, day),
			`INSERT INTO venue_show_alert_batch (venue_id, alert_day, show_id, created_at, dispatched_at)
			 VALUES (?, ?::date, ?, NOW(), NOW())`, venue, day, id); err != nil {
			return err
		}
	}
	return nil
}

// ensureVenueAlertRow makes the test user's venue alerts for venue exactly one
// unread in-app row for day, written as the flush's claim writes it. The
// user's other rows for the venue (other days, the email lane) are removed;
// no other user's row is read or written.
func (s *seeder) ensureVenueAlertRow(venue int64, day string) error {
	if venue == 0 {
		s.change(fmt.Sprintf("add the test user's in-app venue alert for the new venue on %s", day))
		return nil
	}
	var rows []struct {
		ID      int64
		Bucket  string
		Channel string
		IsRead  bool
	}
	if err := s.tx.Raw(`SELECT id, to_char(alert_bucket, 'YYYY-MM-DD') AS bucket, channel, read_at IS NOT NULL AS is_read
		FROM notification_log WHERE user_id = ? AND entity_type = ? AND entity_id = ? ORDER BY id`,
		s.user.ID, venueAlertType, venue).Scan(&rows).Error; err != nil {
		return fmt.Errorf("read the test user's alerts for venue %d: %w", venue, err)
	}
	found := false
	for _, r := range rows {
		if r.Bucket == day && r.Channel == notificationm.NotificationChannelInApp {
			found = true
			if r.IsRead {
				if err := s.exec(fmt.Sprintf("mark the test user's alert %d unread", r.ID),
					`UPDATE notification_log SET read_at = NULL WHERE id = ?`, r.ID); err != nil {
					return err
				}
			}
			continue
		}
		if err := s.exec(fmt.Sprintf("remove the test user's %s alert %d for %s", r.Channel, r.ID, r.Bucket),
			`DELETE FROM notification_log WHERE id = ?`, r.ID); err != nil {
			return err
		}
	}
	if found {
		return nil
	}
	return s.exec(fmt.Sprintf("add the test user's in-app alert for venue %d on %s", venue, day),
		`INSERT INTO notification_log
		    (user_id, filter_id, entity_type, entity_id, subject_entity_id, channel, sent_at, alert_bucket)
		 VALUES (?, NULL, ?, ?, NULL, ?, NOW(), ?::date)
		 ON CONFLICT DO NOTHING`,
		s.user.ID, venueAlertType, venue, notificationm.NotificationChannelInApp, day)
}
