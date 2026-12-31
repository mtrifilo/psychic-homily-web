package main

import (
	"flag"
	"fmt"
)

const (
	partyNightsScenario = "party-nights"

	// The keys of the scenario's shows.
	discoKey   = "disco"
	djNightKey = "dj-night"
	concertKey = "concert"
	mixedKey   = "mixed"

	// Show dates, in days after today. The venue's page and the show page's
	// "more at" rail list a room in date order and cut it short, so these sit
	// ahead of the other scenarios' shows, and the party nights sit ahead of
	// the concert: where the concert is listed, a missing party night was left
	// out and not cut off.
	partyOffset   = 1
	concertOffset = 2
	mixedOffset   = 3
)

// partyNights is the test venue's nights that no artist, or not only artists,
// name: a party night that names nobody, one that names a DJ with no artist
// page, a titled concert with no artist, and a bill of two test artists with a
// text-only act between them.
//
// It has no options: its shows are the same four on every run, dated from today.
type partyNights struct{}

func (*partyNights) register(*flag.FlagSet) {}

func (*partyNights) apply(s *seeder) error {
	venue, err := s.ensureVenue(mainVenue)
	if err != nil {
		return err
	}
	artists := make([]int64, 2)
	for i := range artists {
		if artists[i], err = s.ensureArtist(partyNightsScenario, i+1); err != nil {
			return err
		}
	}

	day := today(s.now, s.loc)
	specs := []showSpec{
		{
			key: discoKey, eventDate: venueLocalDay(day, partyOffset, s.loc), venue: venue,
			partyNight: true, nightKind: "dance party",
		},
		{
			key: djNightKey, eventDate: venueLocalDay(day, partyOffset, s.loc), venue: venue,
			partyNight: true,
			textActs:   []textActSpec{{name: s.in.textActName(partyNightsScenario, 1), kind: "DJ set"}},
		},
		{key: concertKey, eventDate: venueLocalDay(day, concertOffset, s.loc), venue: venue},
		{
			key: mixedKey, eventDate: venueLocalDay(day, mixedOffset, s.loc), venue: venue,
			untitled: true, artists: artists,
			textActs: []textActSpec{{name: s.in.textActName(partyNightsScenario, 2), kind: "comedy", position: 1}},
		},
	}
	ids, err := s.ensureShows(partyNightsScenario, specs)
	if err != nil {
		return err
	}
	slugs, err := s.showSlugs(partyNightsScenario, specs, ids)
	if err != nil {
		return err
	}
	s.printf("party-nights: venue %d (%s), shows %v from %s to %s\n", venue, s.in.venueSlug(mainVenue), ids,
		s.day(specs[0].eventDate), s.day(specs[len(specs)-1].eventDate))
	return s.result(partyNightsScenario, venue,
		"disco_slug="+slugs[0], "dj_night_slug="+slugs[1], "concert_slug="+slugs[2], "mixed_slug="+slugs[3])
}

// showSlugs is each show's stored slug, which the tool never rewrites, or for a
// dry run's new show the one a confirmed run would give it.
func (s *seeder) showSlugs(scenario string, specs []showSpec, ids []int64) ([]string, error) {
	slugs := make([]string, len(specs))
	for i, spec := range specs {
		slugs[i] = s.in.showSlug(scenario, spec.key)
		if ids[i] == 0 {
			continue
		}
		var stored *string
		if err := s.tx.Raw(`SELECT slug FROM shows WHERE id = ?`, ids[i]).Scan(&stored).Error; err != nil {
			return nil, fmt.Errorf("read the slug of show %d: %w", ids[i], err)
		}
		if stored != nil {
			slugs[i] = *stored
		}
	}
	return slugs, nil
}
