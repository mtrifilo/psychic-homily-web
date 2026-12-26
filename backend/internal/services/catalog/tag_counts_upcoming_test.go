package catalog

import (
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// showFacetCounts reads the show-scoped facet, keyed by slug, under one sort.
func (s *TagFilterIntegrationTestSuite) showFacetCounts(sort string, cities []contracts.CityStateFilter) map[string]int {
	tags, _, err := s.tagService.ListTags("", "", nil, sort, 50, 0, catalogm.TagEntityShow, cities)
	s.Require().NoError(err)
	counts := make(map[string]int, len(tags))
	for _, t := range tags {
		counts[t.Slug] = t.UsageCount
	}
	return counts
}

// Each tag's number on /shows is the total /shows reports once that tag is
// chosen, under the same cities. The list is read for the comparison, and the
// literal expectations stop the two from agreeing on a wrong answer.
//
// The fixtures sit where a second spelling of "upcoming" would differ: a show
// under way since venue midnight, last night in two zones, a cancelled show
// (listed, badged) and a pending one (withheld). The Phoenix and Honolulu rows
// are both needed: at any hour a boundary on the UTC day misplaces at least one
// of them, but which one depends on the hour.
func (s *TagFilterIntegrationTestSuite) TestListTags_ShowCountsEqualTheUpcomingListTotals() {
	const phoenixZone, honoluluZone = "America/Phoenix", "Pacific/Honolulu"
	phoenixRoom := newVenueInZone(s.T(), s.db, "Count Phoenix Room", "AZ", phoenixZone, true)
	honoluluRoom := newVenueInZone(s.T(), s.db, "Count Honolulu Room", "HI", honoluluZone, true)

	shoegazer := s.seedArtist("CountShoegazer")
	secondShoegazer := s.seedArtist("CountSecondShoegazer")
	postPunk := s.seedArtist("CountPostPunk")
	s.tag("artist", shoegazer, "shoegaze")
	s.tag("artist", secondShoegazer, "shoegaze")
	s.tag("artist", postPunk, "post-punk")

	inPhoenix := func(day, hour int, artists ...uint) *catalogm.Show {
		show := newApprovedShowAt(s.T(), s.db, phoenixRoom.ID, s.user.ID, "Phoenix", "AZ",
			venueLocalInstant(s.T(), phoenixZone, day, hour))
		for i, artist := range artists {
			s.addArtistToShow(show.ID, artist, i)
		}
		return show
	}
	inHonolulu := func(day, hour int, artist uint) {
		show := newApprovedShowAt(s.T(), s.db, honoluluRoom.ID, s.user.ID, "Honolulu", "HI",
			venueLocalInstant(s.T(), honoluluZone, day, hour))
		s.addArtistToShow(show.ID, artist, 0)
	}

	// Phoenix shoegaze: today from midnight, a two-artist bill, a cancelled show.
	inPhoenix(0, 0, shoegazer)
	inPhoenix(5, 20, shoegazer, secondShoegazer)
	cancelled := inPhoenix(6, 20, shoegazer)
	s.Require().NoError(s.db.Model(cancelled).Update("is_cancelled", true).Error)
	pending := inPhoenix(7, 20, shoegazer)
	s.Require().NoError(s.db.Model(pending).Update("status", catalogm.ShowStatusPending).Error)
	inPhoenix(-1, 23, shoegazer)

	// Honolulu shoegaze: one ahead, and last night.
	inHonolulu(4, 20, shoegazer)
	inHonolulu(-1, 23, shoegazer)

	// Post-punk has the most shows in all and none ahead, so a count that takes
	// in past shows also ranks it first.
	for day := -40; day < -30; day++ {
		inPhoenix(day, 20, postPunk)
	}

	phoenix := contracts.CityStateFilter{City: "Phoenix", State: "AZ"}
	honolulu := contracts.CityStateFilter{City: "Honolulu", State: "HI"}
	for _, tc := range []struct {
		name         string
		cities       []contracts.CityStateFilter
		wantShoegaze int
	}{
		{"all cities", nil, 4},
		{"one city", []contracts.CityStateFilter{phoenix}, 3},
		{"other city", []contracts.CityStateFilter{honolulu}, 1},
		{"both cities", []contracts.CityStateFilter{phoenix, honolulu}, 4},
	} {
		for _, sort := range []string{"usage", "name"} {
			counts := s.showFacetCounts(sort, tc.cities)
			s.Equal(tc.wantShoegaze, counts["shoegaze"], "%s, sort=%s: shoegaze", tc.name, sort)
			s.Equal(0, counts["post-punk"], "%s, sort=%s: post-punk has only past shows", tc.name, sort)

			for slug := range s.tags {
				_, total, err := s.showService.GetUpcomingShowsPage(
					contracts.ShowCalendarQuery{Limit: 50}, false,
					&contracts.UpcomingShowsFilter{Cities: tc.cities, TagSlugs: []string{slug}})
				s.Require().NoError(err)
				s.EqualValues(total, counts[slug],
					"%s, sort=%s: the %q count and the list it opens disagree", tc.name, sort, slug)
			}
		}

		ranked, _, err := s.tagService.ListTags("", "", nil, "usage", 50, 0, catalogm.TagEntityShow, tc.cities)
		s.Require().NoError(err)
		s.Require().NotEmpty(ranked)
		s.Equal("shoegaze", ranked[0].Slug, "%s: past shows decided the ranking", tc.name)
	}
}

// A festival has no upcoming-only list, so its count keeps every edition.
func (s *TagFilterIntegrationTestSuite) TestListTags_FestivalCountsKeepPastEditions() {
	fest := s.seedFestival("CountPastFest")
	lastYear := time.Now().AddDate(-1, 0, 0).Format("2006-01-02")
	s.Require().NoError(s.db.Model(&catalogm.Festival{}).Where("id = ?", fest).
		Updates(map[string]interface{}{"start_date": lastYear, "end_date": lastYear}).Error)
	artist := s.seedArtist("CountFestArtist")
	s.addArtistToFestival(fest, artist)
	s.tag("artist", artist, "electronic")

	tags, _, err := s.tagService.ListTags("", "electronic", nil, "usage", 50, 0, catalogm.TagEntityFestival, nil)
	s.Require().NoError(err)
	s.Require().Len(tags, 1)
	s.Equal(1, tags[0].UsageCount)
}
