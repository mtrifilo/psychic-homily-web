package explore

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// ExploreServiceIntegrationSuite drives the /explore reads against a
// real Postgres testcontainer. The shape under test — chronological
// ordering and ±90d shuffle pool membership — only exercises end-to-end
// against actual rows + joins. Pure-unit mocking the GORM layer would
// assert syntax, not behaviour.
type ExploreServiceIntegrationSuite struct {
	suite.Suite
	testDB         *testutil.TestDatabase
	db             *gorm.DB
	exploreService *ExploreService
}

func (s *ExploreServiceIntegrationSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	s.exploreService = NewExploreService(s.db)
}

func (s *ExploreServiceIntegrationSuite) TearDownSuite() {
	s.testDB.Cleanup()
}

func (s *ExploreServiceIntegrationSuite) TearDownTest() {
	sqlDB, err := s.db.DB()
	s.Require().NoError(err)
	// Order respects FKs — children before parents.
	for _, stmt := range []string{
		"DELETE FROM audit_logs",
		"DELETE FROM show_artists",
		"DELETE FROM show_venues",
		"DELETE FROM shows",
		"DELETE FROM artists",
		"DELETE FROM venues",
		"DELETE FROM collection_items",
		"DELETE FROM collections",
		"DELETE FROM users",
	} {
		_, _ = sqlDB.Exec(stmt)
	}
}

func TestExploreServiceIntegrationSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(ExploreServiceIntegrationSuite))
}

// ──────────────────────────────────────────────
// Helpers
// ──────────────────────────────────────────────

func (s *ExploreServiceIntegrationSuite) createShow(title string, daysFromNow int) (*catalogm.Show, *catalogm.Artist, *catalogm.Venue) {
	city := "Phoenix"
	state := "AZ"
	slug := fmt.Sprintf("show-%s-%d", title, time.Now().UnixNano())
	show := &catalogm.Show{
		Title:     title,
		Slug:      &slug,
		EventDate: time.Now().UTC().AddDate(0, 0, daysFromNow),
		City:      &city,
		State:     &state,
		Status:    catalogm.ShowStatusApproved,
	}
	s.Require().NoError(s.db.Create(show).Error)

	venue := &catalogm.Venue{
		Name:     title + " Venue",
		City:     "Phoenix",
		State:    "AZ",
		Verified: true,
	}
	s.Require().NoError(s.db.Create(venue).Error)

	artistSlug := fmt.Sprintf("artist-%s-%d", title, time.Now().UnixNano())
	artist := &catalogm.Artist{
		Name: title + " Artist",
		Slug: &artistSlug,
	}
	s.Require().NoError(s.db.Create(artist).Error)

	s.db.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", show.ID, venue.ID)
	s.db.Exec(`INSERT INTO show_artists (show_id, artist_id, position, set_type, event_date, venue_id)
	             VALUES (?, ?, 0, 'headliner', ?, ?)`,
		show.ID, artist.ID, show.EventDate, venue.ID)

	return show, artist, venue
}

// createShowInCity inserts an approved, future-dated show in a specific
// city/state with no venue/artist joins — the city filter only reads
// shows.city/state. Also the right seed for a test that wants to attach its
// own bill, since it leaves show_artists empty. It leaves show_venues empty
// too, and bill rows a caller inserts are outside the artist/venue/event_date
// dedup index unless the caller also stamps event_date and venue_id; use
// createShow instead when either matters.
func (s *ExploreServiceIntegrationSuite) createShowInCity(title string, daysFromNow int, city, state string) *catalogm.Show {
	slug := fmt.Sprintf("show-%s-%d", title, time.Now().UnixNano())
	show := &catalogm.Show{
		Title:     title,
		Slug:      &slug,
		EventDate: time.Now().UTC().AddDate(0, 0, daysFromNow),
		City:      &city,
		State:     &state,
		Status:    catalogm.ShowStatusApproved,
	}
	s.Require().NoError(s.db.Create(show).Error)
	return show
}

// createBilledShowInCity is createShowInCity with one artist on the bill, which
// a show needs to be on Explore at all.
func (s *ExploreServiceIntegrationSuite) createBilledShowInCity(title string, daysFromNow int, city, state string) *catalogm.Show {
	show := s.createShowInCity(title, daysFromNow, city, state)
	s.billArtist(show)
	return show
}

func (s *ExploreServiceIntegrationSuite) billArtist(show *catalogm.Show) {
	artist := &catalogm.Artist{Name: show.Title + " Artist"}
	s.Require().NoError(s.db.Create(artist).Error)
	s.Require().NoError(s.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: artist.ID, Position: 0}).Error)
}

// ──────────────────────────────────────────────
// GetUpcomingShows
// ──────────────────────────────────────────────

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_Empty() {
	resp, err := s.exploreService.GetUpcomingShows(20, 0, nil)
	s.Require().NoError(err)
	s.Require().NotNil(resp)
	s.Equal(int64(0), resp.Total)
	s.Empty(resp.Shows)
	s.Equal(20, resp.Limit)
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_ChronologicalOrder() {
	// Insert in non-chronological order so the test asserts SQL
	// ORDER BY, not insertion order.
	s.createShow("c-far", 30)
	s.createShow("a-soon", 1)
	s.createShow("b-mid", 7)

	resp, err := s.exploreService.GetUpcomingShows(20, 0, nil)
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 3)
	s.Equal(int64(3), resp.Total)

	// Verify ascending event_date order.
	for i := 1; i < len(resp.Shows); i++ {
		s.True(resp.Shows[i-1].EventDate.Before(resp.Shows[i].EventDate),
			"shows must be in ascending event_date order")
	}
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_ExcludesPast() {
	// Past show should not surface even though it's approved.
	s.createShow("past", -3)
	future, _, _ := s.createShow("future", 5)

	resp, err := s.exploreService.GetUpcomingShows(20, 0, nil)
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 1)
	s.Equal(future.ID, resp.Shows[0].ID)
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_ExcludesNonApproved() {
	// Pending + Private + Rejected shows must not leak through.
	city := "Phoenix"
	state := "AZ"
	for _, status := range []catalogm.ShowStatus{
		catalogm.ShowStatusPending, catalogm.ShowStatusPrivate, catalogm.ShowStatusRejected,
	} {
		show := &catalogm.Show{
			Title:     fmt.Sprintf("non-approved %s", status),
			EventDate: time.Now().UTC().AddDate(0, 0, 5),
			City:      &city,
			State:     &state,
			Status:    status,
		}
		s.Require().NoError(s.db.Create(show).Error)
		s.billArtist(show)
	}
	visible, _, _ := s.createShow("approved", 5)

	resp, err := s.exploreService.GetUpcomingShows(20, 0, nil)
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 1)
	s.Equal(visible.ID, resp.Shows[0].ID)
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_DeterministicPaginationOnTie() {
	// Two shows with identical event_date — pagination must order by
	// id ASC so the page boundary is reproducible across calls.
	eventDate := time.Now().UTC().AddDate(0, 0, 7)
	city := "Phoenix"
	state := "AZ"
	a := &catalogm.Show{Title: "tie-a", EventDate: eventDate, City: &city, State: &state, Status: catalogm.ShowStatusApproved}
	b := &catalogm.Show{Title: "tie-b", EventDate: eventDate, City: &city, State: &state, Status: catalogm.ShowStatusApproved}
	s.Require().NoError(s.db.Create(a).Error)
	s.Require().NoError(s.db.Create(b).Error)
	s.billArtist(a)
	s.billArtist(b)

	resp, err := s.exploreService.GetUpcomingShows(10, 0, nil)
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 2)
	s.True(resp.Shows[0].ID < resp.Shows[1].ID, "tied shows must sort by id ASC")
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_HeadlinerAndVenueHydrated() {
	show, artist, venue := s.createShow("primary", 5)

	resp, err := s.exploreService.GetUpcomingShows(20, 0, nil)
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 1)
	s.Equal(show.ID, resp.Shows[0].ID)
	s.Equal(artist.Name, resp.Shows[0].HeadlinerName)
	s.Equal(venue.Name, resp.Shows[0].VenueName)
	s.Equal("Phoenix", resp.Shows[0].VenueCity)
	s.Equal("AZ", resp.Shows[0].VenueState)
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_LimitClamped() {
	for i := 0; i < 5; i++ {
		s.createShow(fmt.Sprintf("show-%d", i), i+1)
	}

	// Limit 2 only returns 2 shows but total stays accurate.
	resp, err := s.exploreService.GetUpcomingShows(2, 0, nil)
	s.Require().NoError(err)
	s.Len(resp.Shows, 2)
	s.Equal(int64(5), resp.Total)

	// Out-of-range limit gets clamped to maxUpcomingShowsLimit.
	resp, err = s.exploreService.GetUpcomingShows(9999, 0, nil)
	s.Require().NoError(err)
	s.Equal(maxUpcomingShowsLimit, resp.Limit)
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_OffsetPaginates() {
	for i := 0; i < 5; i++ {
		s.createShow(fmt.Sprintf("show-%d", i), i+1)
	}

	page1, err := s.exploreService.GetUpcomingShows(2, 0, nil)
	s.Require().NoError(err)
	s.Len(page1.Shows, 2)

	page2, err := s.exploreService.GetUpcomingShows(2, 2, nil)
	s.Require().NoError(err)
	s.Len(page2.Shows, 2)

	// Page 2 IDs must be disjoint from page 1 IDs.
	page1IDs := map[uint]bool{page1.Shows[0].ID: true, page1.Shows[1].ID: true}
	for _, sh := range page2.Shows {
		s.False(page1IDs[sh.ID], "page 2 must not overlap page 1")
	}
}

// ──────────────────────────────────────────────
// GetUpcomingShows — city filter (PSY-840)
// ──────────────────────────────────────────────

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_FilterByCity() {
	s.createBilledShowInCity("phx-show", 3, "Phoenix", "AZ")
	omaha := s.createBilledShowInCity("omaha-show", 4, "Omaha", "NE")
	s.createBilledShowInCity("austin-show", 5, "Austin", "TX")

	resp, err := s.exploreService.GetUpcomingShows(20, 0,
		[]contracts.CityStateFilter{{City: "Omaha", State: "NE"}})
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 1)
	s.Equal(omaha.ID, resp.Shows[0].ID)
	s.Equal(int64(1), resp.Total, "total reflects the filter, not all rows")
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_FilterByMultipleCities() {
	s.createBilledShowInCity("phx-show", 3, "Phoenix", "AZ")
	s.createBilledShowInCity("omaha-show", 4, "Omaha", "NE")
	s.createBilledShowInCity("austin-show", 5, "Austin", "TX")

	resp, err := s.exploreService.GetUpcomingShows(20, 0, []contracts.CityStateFilter{
		{City: "Omaha", State: "NE"},
		{City: "Austin", State: "TX"},
	})
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 2)
	s.Equal(int64(2), resp.Total)
	seen := map[string]bool{}
	for _, sh := range resp.Shows {
		if sh.City != nil {
			seen[*sh.City] = true
		}
	}
	s.True(seen["Omaha"] && seen["Austin"], "only the two selected cities surface")
	s.False(seen["Phoenix"], "unselected city must be excluded")
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_CityFilterRespectsStateDisambiguation() {
	// Same city name, different states — the filter matches the (city,
	// state) pair, not city alone (Phoenix AZ vs Phoenix IL).
	azPhx := s.createBilledShowInCity("phx-az", 3, "Phoenix", "AZ")
	s.createBilledShowInCity("phx-il", 4, "Phoenix", "IL")

	resp, err := s.exploreService.GetUpcomingShows(20, 0,
		[]contracts.CityStateFilter{{City: "Phoenix", State: "AZ"}})
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 1)
	s.Equal(azPhx.ID, resp.Shows[0].ID)
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_CityFilterNoMatchReturnsEmpty() {
	s.createBilledShowInCity("phx-show", 3, "Phoenix", "AZ")

	resp, err := s.exploreService.GetUpcomingShows(20, 0,
		[]contracts.CityStateFilter{{City: "Nowhere", State: "ZZ"}})
	s.Require().NoError(err)
	s.Empty(resp.Shows)
	s.Equal(int64(0), resp.Total)
}

// ──────────────────────────────────────────────
// GetShuffleTarget
// ──────────────────────────────────────────────

func (s *ExploreServiceIntegrationSuite) TestGetShuffleTarget_EmptyPoolReturnsNil() {
	resp, err := s.exploreService.GetShuffleTarget()
	s.Require().NoError(err)
	s.Require().NotNil(resp)
	s.Nil(resp.ArtistID)
	s.Nil(resp.ArtistName)
}

// TestGetShuffleTarget_ReturnsFromQualifyingPool asserts membership in
// the ±90-day window. We seed three artists: one with a show 30 days
// ago, one with a show 30 days in the future, one with a show 200 days
// out. Repeated picks must come from the first two artists.
func (s *ExploreServiceIntegrationSuite) TestGetShuffleTarget_ReturnsFromQualifyingPool() {
	_, recentArtist, _ := s.createShow("recent", -30)    // within window (past)
	_, upcomingArtist, _ := s.createShow("upcoming", 30) // within window (future)
	_, farArtist, _ := s.createShow("far", 200)          // outside window

	qualifying := map[uint]bool{
		recentArtist.ID:   true,
		upcomingArtist.ID: true,
	}

	// 10 picks — strict pool membership.
	for i := 0; i < 10; i++ {
		resp, err := s.exploreService.GetShuffleTarget()
		s.Require().NoError(err)
		s.Require().NotNil(resp.ArtistID)
		s.True(qualifying[*resp.ArtistID],
			"shuffle picked artist %d, expected one of {%d, %d}; far-out artist %d should never appear",
			*resp.ArtistID, recentArtist.ID, upcomingArtist.ID, farArtist.ID)
	}
}

func (s *ExploreServiceIntegrationSuite) TestGetShuffleTarget_RespectsApprovedStatus() {
	// Insert a single artist whose only show is non-approved. Should
	// not appear in the shuffle pool.
	city := "Phoenix"
	state := "AZ"
	show := &catalogm.Show{
		Title:     "pending-only",
		EventDate: time.Now().UTC().AddDate(0, 0, 30),
		City:      &city,
		State:     &state,
		Status:    catalogm.ShowStatusPending,
	}
	s.Require().NoError(s.db.Create(show).Error)
	slug := "pending-artist"
	artist := &catalogm.Artist{Name: "Pending Artist", Slug: &slug}
	s.Require().NoError(s.db.Create(artist).Error)
	s.Require().NoError(s.db.Exec(`INSERT INTO show_artists (show_id, artist_id, position, set_type)
	                                  VALUES (?, ?, 0, 'headliner')`, show.ID, artist.ID).Error)

	resp, err := s.exploreService.GetShuffleTarget()
	s.Require().NoError(err)
	s.Nil(resp.ArtistID, "artist with only non-approved shows must NOT be eligible")
}

// Guards the NULL-safe rank in headlinerNameByShow (see its doc comment for
// why the CASE form is required).
//
// The bill is deliberately arranged so the rank arm is load-bearing and the
// row that must win is LAST by position. It fails two ways without the
// current expression:
//
//   - the boolean `(set_type = 'headliner') DESC` form is NULLS FIRST, so the
//     unslotted act wins;
//   - deleting the rank and ordering on position alone picks the stated
//     opener, which is the curated-bill misread that motivated this rule.
//
// Only "headliner outranks everything, then lowest position" names the
// curated headliner. The trailing artist_id tiebreak is NOT exercised here;
// these three rows hold distinct positions.
// TestGetUpcomingShows_TiedBillPicksLowestArtistID covers that.
func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_NullSetTypeDoesNotOutrankCuratedHeadliner() {
	show := s.createShowInCity("Null Set Type Bill", 10, "Phoenix", "AZ")

	headlinerSlug := "curated-headliner"
	headliner := &catalogm.Artist{Name: "Curated Headliner", Slug: &headlinerSlug}
	s.Require().NoError(s.db.Create(headliner).Error)

	unslottedSlug := "unslotted-act"
	unslotted := &catalogm.Artist{Name: "Unslotted Act", Slug: &unslottedSlug}
	s.Require().NoError(s.db.Create(unslotted).Error)

	openerSlug := "stated-opener"
	opener := &catalogm.Artist{Name: "Stated Opener", Slug: &openerSlug}
	s.Require().NoError(s.db.Create(opener).Error)

	// First by position, and curated as something other than the headliner:
	// this is the row that wins if the rank arm is ever dropped.
	s.Require().NoError(s.db.Exec(
		`INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 0, 'opener')`,
		show.ID, opener.ID).Error)
	// Explicit NULL: the column is nullable, so a row can carry no role at all.
	// This is the row that wins under the boolean NULLS FIRST ordering.
	s.Require().NoError(s.db.Exec(
		`INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 1, NULL)`,
		show.ID, unslotted.ID).Error)
	// Last by position, and the only correct answer.
	s.Require().NoError(s.db.Exec(
		`INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 2, 'headliner')`,
		show.ID, headliner.ID).Error)

	var storedNulls int64
	s.Require().NoError(s.db.Raw(
		`SELECT COUNT(*) FROM show_artists WHERE show_id = ? AND set_type IS NULL`,
		show.ID).Scan(&storedNulls).Error)
	s.Require().EqualValues(1, storedNulls,
		"the NULL row must survive insertion, or this test proves nothing. Do not "+
			"convert these raw inserts to db.Create: ShowArtist.SetType is a "+
			"non-pointer string, so GORM would omit it and the column default "+
			"'performer' would land instead of the NULL this test needs")

	resp, err := s.exploreService.GetUpcomingShows(50, 0, nil)
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 1, "the seeded upcoming show must be listed")
	s.Assert().Equal("Curated Headliner", resp.Shows[0].HeadlinerName,
		"a NULL set_type row must not outrank the curated headliner")
}

// Pins the trailing artist_id tiebreak. The PK is (show_id, artist_id) and
// idx_show_artists_position is not unique, so a bill can hold two rows at the
// same position; the data-quality report for bills left entirely at position 0
// exists because such shows are in the corpus. Without the tiebreak the winner
// is planner order, which is stable enough to look correct in a test and can
// change in production after an unrelated UPDATE rewrites the tuples.
func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_TiedBillPicksLowestArtistID() {
	show := s.createShowInCity("Tied Bill", 11, "Phoenix", "AZ")

	// Neither row states a role and both sit at position 0, so the rank and
	// position arms both tie and only artist_id can decide.
	lowerSlug := "tied-lower-id"
	lower := &catalogm.Artist{Name: "Tied Lower ID", Slug: &lowerSlug}
	s.Require().NoError(s.db.Create(lower).Error)

	higherSlug := "tied-higher-id"
	higher := &catalogm.Artist{Name: "Tied Higher ID", Slug: &higherSlug}
	s.Require().NoError(s.db.Create(higher).Error)
	s.Require().Less(lower.ID, higher.ID, "fixture assumes ascending artist ids")

	// Inserted highest-id first so insertion order cannot masquerade as the
	// tiebreak working.
	s.Require().NoError(s.db.Exec(
		`INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 0, 'performer')`,
		show.ID, higher.ID).Error)
	s.Require().NoError(s.db.Exec(
		`INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 0, 'performer')`,
		show.ID, lower.ID).Error)

	resp, err := s.exploreService.GetUpcomingShows(50, 0, nil)
	s.Require().NoError(err)
	s.Require().Len(resp.Shows, 1, "the seeded upcoming show must be listed")
	s.Assert().Equal("Tied Lower ID", resp.Shows[0].HeadlinerName,
		"a bill tied on rank and position must resolve to the lowest artist_id")
}

func (s *ExploreServiceIntegrationSuite) TestGetUpcomingShows_LeavesOutShowsWithNoArtist() {
	concert, _, _ := s.createShow("Concert", 3)
	party, _, _ := s.createShow("Emo Night", 4)
	s.Require().NoError(s.db.Exec("DELETE FROM show_artists WHERE show_id = ?", party.ID).Error)

	resp, err := s.exploreService.GetUpcomingShows(10, 0, nil)
	s.Require().NoError(err)
	s.EqualValues(1, resp.Total)
	s.Require().Len(resp.Shows, 1)
	s.Equal(concert.ID, resp.Shows[0].ID)
}
