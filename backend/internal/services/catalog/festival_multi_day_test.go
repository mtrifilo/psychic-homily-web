package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/testutil"
)

// An act that played several days of a festival has one lineup row per day. This
// suite covers what follows from that: which rows may coexist, and that every
// read which counts or lists by festival or by artist counts such an act once.
type FestivalMultiDaySuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	svc    *FestivalService
	intel  *FestivalIntelligenceService
}

const (
	friday   = "2026-06-12"
	saturday = "2026-06-13"
	sunday   = "2026-06-14"
)

func TestFestivalMultiDay(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(FestivalMultiDaySuite))
}

func (s *FestivalMultiDaySuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	s.svc = NewFestivalService(s.db)
	s.intel = NewFestivalIntelligenceService(s.db)
}

func (s *FestivalMultiDaySuite) TearDownSuite() { s.testDB.Cleanup() }

func (s *FestivalMultiDaySuite) TearDownTest() {
	for _, table := range []string{"festivals", "artist_relationships", "artist_aliases", "artists"} {
		s.Require().NoError(s.db.Exec("DELETE FROM " + table).Error)
	}
}

func (s *FestivalMultiDaySuite) artist(name string) uint {
	a := &catalogm.Artist{Name: name}
	s.Require().NoError(s.db.Create(a).Error)
	return a.ID
}

func (s *FestivalMultiDaySuite) festival(name, series string, year int) uint {
	f, err := s.svc.CreateFestival(&contracts.CreateFestivalRequest{
		Name: name, SeriesSlug: series, EditionYear: year,
		StartDate: friday, EndDate: sunday, LineupOrder: "source",
	})
	s.Require().NoError(err)
	return f.ID
}

// play adds a lineup row; day "" means no known day.
func (s *FestivalMultiDaySuite) play(festivalID, artistID uint, day, tier string) *contracts.FestivalArtistResponse {
	row, err := s.tryPlay(festivalID, artistID, day, tier)
	s.Require().NoError(err)
	return row
}

func (s *FestivalMultiDaySuite) tryPlay(festivalID, artistID uint, day, tier string) (*contracts.FestivalArtistResponse, error) {
	req := &contracts.AddFestivalArtistRequest{ArtistID: artistID, BillingTier: tier}
	if day != "" {
		req.DayDate = &day
	}
	return s.svc.AddFestivalArtist(festivalID, req)
}

func (s *FestivalMultiDaySuite) requireCode(err error, code string) {
	var festErr *apperrors.FestivalError
	s.Require().ErrorAs(err, &festErr)
	s.Equal(code, festErr.Code)
}

func (s *FestivalMultiDaySuite) requireAlreadyInLineup(err error) {
	s.requireCode(err, apperrors.CodeFestivalArtistAlreadyInLineup)
}

// days returns the artist's days at a festival in order, "" for no known day.
func (s *FestivalMultiDaySuite) days(festivalID, artistID uint) []string {
	lineup, err := s.svc.GetFestivalArtists(festivalID, nil)
	s.Require().NoError(err)
	days := []string{}
	for _, row := range lineup {
		if row.ArtistID == nil || *row.ArtistID != artistID {
			continue
		}
		if row.DayDate == nil {
			days = append(days, "")
		} else {
			days = append(days, *row.DayDate)
		}
	}
	return days
}

// ── Which rows may coexist ──

func (s *FestivalMultiDaySuite) TestAdd_OneRowPerDay() {
	fest, act := s.festival("Row Fest", "row-fest", 2026), s.artist("Two Day Act")
	s.play(fest, act, sunday, "not_stated")
	s.play(fest, act, friday, "headliner")

	_, err := s.tryPlay(fest, act, friday, "not_stated")
	s.requireAlreadyInLineup(err)

	fridayOnly := friday
	lineup, err := s.svc.GetFestivalArtists(fest, &fridayOnly)
	s.Require().NoError(err)
	s.Require().Len(lineup, 1)
	s.Equal("headliner", lineup[0].BillingTier)
}

func (s *FestivalMultiDaySuite) TestAdd_NoDayRowStandsAlone() {
	fest := s.festival("No Day Fest", "no-day-fest", 2026)

	undated := s.artist("Undated Act")
	s.play(fest, undated, "", "")
	_, err := s.tryPlay(fest, undated, "", "")
	s.requireAlreadyInLineup(err)
	_, err = s.tryPlay(fest, undated, friday, "")
	s.requireCode(err, apperrors.CodeFestivalArtistDayNotSet)
	s.ErrorContains(err, "set the day on that entry first")

	dated := s.artist("Dated Act")
	s.play(fest, dated, friday, "")
	_, err = s.tryPlay(fest, dated, "", "")
	s.requireAlreadyInLineup(err)
}

func (s *FestivalMultiDaySuite) TestDayMustBeADate() {
	fest, act := s.festival("Date Fest", "date-fest", 2026), s.artist("Dated Badly")
	row := s.play(fest, act, friday, "")
	for _, day := range []string{"2026-06-31", "Friday", "06/12/2026"} {
		_, err := s.tryPlay(fest, act, day, "")
		s.requireCode(err, apperrors.CodeFestivalInvalidDayDate)
		bad := day
		_, err = s.svc.UpdateLineupEntry(fest, row.ID, &contracts.UpdateLineupEntryRequest{DayDate: &bad})
		s.requireCode(err, apperrors.CodeFestivalInvalidDayDate)
	}
	s.Equal([]string{friday}, s.days(fest, act))
}

// With no known order every position reads as 0, so the day decides.
func (s *FestivalMultiDaySuite) TestLineupOrder_AnActsDaysReadInOrder() {
	fest, act := s.festival("Order Fest", "order-fest", 2026), s.artist("Ordered Act")
	s.Require().NoError(s.db.Exec("UPDATE festivals SET lineup_order = 'unknown' WHERE id = ?", fest).Error)
	for _, day := range []string{sunday, friday, saturday} {
		s.play(fest, act, day, "")
	}
	s.Equal([]string{friday, saturday, sunday}, s.days(fest, act))
}

// The keys hold even for a writer that skips the service's check.
func (s *FestivalMultiDaySuite) TestDatabaseKeys() {
	fest, act := s.festival("Key Fest", "key-fest", 2026), s.artist("Key Act")
	day := friday
	s.Require().NoError(s.db.Create(&catalogm.FestivalArtist{FestivalID: fest, ArtistID: &act, DayDate: &day}).Error)
	s.Require().NoError(s.db.Create(&catalogm.FestivalArtist{FestivalID: fest, ArtistID: &act}).Error)

	err := s.db.Create(&catalogm.FestivalArtist{FestivalID: fest, ArtistID: &act, DayDate: &day}).Error
	s.True(shared.IsDuplicateKey(err), "same day twice: %v", err)
	err = s.db.Create(&catalogm.FestivalArtist{FestivalID: fest, ArtistID: &act}).Error
	s.True(shared.IsDuplicateKey(err), "no day twice: %v", err)
}

func (s *FestivalMultiDaySuite) TestUpdateAndRemove_TouchOneRow() {
	fest, act := s.festival("Edit Fest", "edit-fest", 2026), s.artist("Edited Act")
	fri := s.play(fest, act, friday, "not_stated")
	sun := s.play(fest, act, sunday, "not_stated")

	headliner, stage := "headliner", "Main"
	updated, err := s.svc.UpdateLineupEntry(fest, sun.ID, &contracts.UpdateLineupEntryRequest{BillingTier: &headliner, Stage: &stage})
	s.Require().NoError(err)
	s.Equal(sun.ID, updated.ID)
	s.Equal(sunday, *updated.DayDate)
	var untouched catalogm.FestivalArtist
	s.Require().NoError(s.db.First(&untouched, fri.ID).Error)
	s.Equal(catalogm.BillingTierNotStated, untouched.BillingTier)
	s.Nil(untouched.Stage)

	// Moving onto the act's other day is refused; saving its own day is not.
	taken, own, free := friday, sunday, saturday
	_, err = s.svc.UpdateLineupEntry(fest, sun.ID, &contracts.UpdateLineupEntryRequest{DayDate: &taken})
	s.requireAlreadyInLineup(err)
	_, err = s.svc.UpdateLineupEntry(fest, sun.ID, &contracts.UpdateLineupEntryRequest{DayDate: &own})
	s.Require().NoError(err)
	_, err = s.svc.UpdateLineupEntry(fest, sun.ID, &contracts.UpdateLineupEntryRequest{DayDate: &free})
	s.Require().NoError(err)

	// A row is reachable only through its own festival.
	other := s.festival("Other Edit Fest", "other-edit-fest", 2026)
	var festErr *apperrors.FestivalError
	s.Require().ErrorAs(s.svc.RemoveLineupEntry(other, fri.ID), &festErr)
	s.Equal(apperrors.CodeFestivalArtistNotInLineup, festErr.Code)
	_, err = s.svc.UpdateLineupEntry(other, fri.ID, &contracts.UpdateLineupEntryRequest{Stage: &stage})
	s.Require().ErrorAs(err, &festErr)

	s.Require().NoError(s.svc.RemoveLineupEntry(fest, fri.ID))
	s.Equal([]string{saturday}, s.days(fest, act))
}

// Dating an undated row is how its act gets a second day.
func (s *FestivalMultiDaySuite) TestUpdate_DatingARowAllowsAnotherDay() {
	fest, act := s.festival("Dating Fest", "dating-fest", 2026), s.artist("Later Dated Act")
	row := s.play(fest, act, "", "")
	day := friday
	_, err := s.svc.UpdateLineupEntry(fest, row.ID, &contracts.UpdateLineupEntryRequest{DayDate: &day})
	s.Require().NoError(err)
	s.play(fest, act, sunday, "")
	s.ElementsMatch([]string{friday, sunday}, s.days(fest, act))
}

// ── Reads count the festival, and the artist, once ──

func (s *FestivalMultiDaySuite) TestArtistReads_CountFestivalOnce() {
	act := s.artist("Phish")
	twoDay := s.festival("Bonnaroo 2026", "bonnaroo", 2026)
	oneDay := s.festival("Other 2026", "other", 2026)
	s.play(twoDay, act, sunday, "headliner")
	s.play(twoDay, act, friday, "not_stated")
	s.play(oneDay, act, "", "not_stated")

	list, err := s.svc.GetFestivalsForArtist(act)
	s.Require().NoError(err)
	s.Require().Len(list, 2)
	s.Equal("Bonnaroo 2026", list[0].Name)
	s.Equal("headliner", list[0].BillingTier, "the highest level stated on any day")
	s.Equal(friday, *list[0].DayDate, "the first day played")
	s.Equal(1, list[0].ArtistCount)

	traj, err := s.intel.GetArtistFestivalTrajectory(act)
	s.Require().NoError(err)
	s.Equal(2, traj.TotalAppearances)
	s.Require().Len(traj.Appearances, 2)
	s.Equal("headliner", traj.Appearances[0].Tier)
	s.Equal("headliner", traj.BestTier)

	stats := (&ArtistService{db: s.db}).buildArtistStats(act)
	s.Equal(2, stats.FestivalAppearances)
}

func (s *FestivalMultiDaySuite) TestFestivalReads_CountArtistOnce() {
	fest := s.festival("Count Fest", "count-fest", 2026)
	act, other := s.artist("Two Day Act"), s.artist("One Day Act")
	s.play(fest, act, friday, "")
	s.play(fest, act, sunday, "")
	s.play(fest, other, friday, "")

	detail, err := s.svc.GetFestival(fest)
	s.Require().NoError(err)
	s.Equal(2, detail.ArtistCount)

	list, _, err := s.svc.ListFestivals(map[string]interface{}{}, 0, 0)
	s.Require().NoError(err)
	s.Require().Len(list, 1)
	s.Equal(2, list[0].ArtistCount)

	tagged := (&TagService{db: s.db}).enrichFestivals([]uint{fest})
	s.Equal(2, *tagged[fest].ArtistCount)
}

// A two-day festival scores exactly like the same festival with one day per
// act, whichever day the higher level is on.
func (s *FestivalMultiDaySuite) TestScoring_TwoDayActCountsOnceAtItsHighestLevel() {
	source := s.festival("Source", "source", 2026)
	oneDay := s.festival("One Day", "one-day", 2026)
	headlinerFirst := s.festival("Headliner First", "headliner-first", 2026)
	headlinerLast := s.festival("Headliner Last", "headliner-last", 2026)
	acts := []uint{s.artist("A"), s.artist("B"), s.artist("C")}
	for i, act := range acts {
		tier := "not_stated"
		if i == 0 {
			tier = "headliner"
		}
		s.play(source, act, friday, "not_stated")
		s.play(source, act, sunday, "not_stated")
		s.play(oneDay, act, friday, tier)
		s.play(headlinerFirst, act, friday, tier)
		s.play(headlinerFirst, act, sunday, "not_stated")
		s.play(headlinerLast, act, friday, "not_stated")
		s.play(headlinerLast, act, sunday, tier)
	}

	similar, err := s.intel.GetSimilarFestivals(source, 10)
	s.Require().NoError(err)
	s.Require().Len(similar, 3)
	for _, sf := range similar {
		s.Equal(3, sf.SharedArtistCount, sf.Festival.Name)
		s.Equal(1.0, sf.Jaccard, sf.Festival.Name)
		s.Equal(7.0, sf.WeightedScore, sf.Festival.Name) // 5 + 1 + 1
		s.Len(sf.TopShared, 3, sf.Festival.Name)
	}

	overlap, err := s.intel.GetFestivalOverlap(headlinerFirst, headlinerLast)
	s.Require().NoError(err)
	s.Len(overlap.SharedArtists, 3)
	s.Equal(7.0, overlap.WeightedScore)
	s.Zero(overlap.AOnlyCount)
	s.Zero(overlap.BOnlyCount)
}

func (s *FestivalMultiDaySuite) TestSeriesComparison_CountsArtistOncePerEdition() {
	first := s.festival("Series 2025", "series", 2025)
	second := s.festival("Series 2026", "series", 2026)
	returning, newcomer := s.artist("Returning"), s.artist("Newcomer")
	s.play(first, returning, friday, "")
	s.play(first, returning, sunday, "")
	for _, day := range []string{friday, sunday} {
		tier := map[string]string{friday: "headliner", sunday: "not_stated"}[day]
		s.play(second, returning, day, tier)
		s.play(second, newcomer, day, tier)
	}

	cmp, err := s.intel.GetSeriesComparison("series", []int{2025, 2026})
	s.Require().NoError(err)
	s.Equal(1, cmp.Editions[0].ArtistCount)
	s.Equal(2, cmp.Editions[1].ArtistCount)
	s.Require().Len(cmp.ReturningArtists, 1)
	s.Equal([]int{2025, 2026}, cmp.ReturningArtists[0].Years)
	s.Equal("headliner", cmp.ReturningArtists[0].Tiers["2026"])
	s.Require().Len(cmp.Newcomers, 1)
	s.Equal("headliner", cmp.Newcomers[0].Tier)
	s.Equal(1.0, cmp.RetentionRate)
	s.Equal(1.0, cmp.LineupGrowth)
}

func (s *FestivalMultiDaySuite) TestGraph_OneNodePerArtist() {
	fest := s.festival("Graph Fest", "graph-fest", 2026)
	shared1 := s.festival("Shared 2025", "shared", 2025)
	shared2 := s.festival("Shared 2024", "shared", 2024)
	a, b := s.artist("Graph A"), s.artist("Graph B")
	for _, day := range []string{friday, sunday} {
		s.play(fest, a, day, map[string]string{friday: "dj", sunday: "not_stated"}[day])
		s.play(fest, b, day, "")
		for _, f := range []uint{shared1, shared2} {
			s.play(f, a, day, "")
			s.play(f, b, day, "")
		}
	}

	graph, err := s.svc.GetFestivalGraph(fest, nil)
	s.Require().NoError(err)
	s.Equal(2, graph.Festival.ArtistCount)
	s.Len(graph.Nodes, 2)
	s.Require().Len(graph.Clusters, 1)
	s.Equal(2, graph.Clusters[0].Size)
	s.Require().Len(graph.Links, 1)
	detail := graph.Links[0].Detail.(map[string]interface{})
	s.Equal(2, detail["count"])
	s.Equal("Shared 2025, Shared 2024", detail["festival_names"], "each festival named once")
}

func (s *FestivalMultiDaySuite) TestArtistConnections_ListSharedFestivalOnce() {
	fest := s.festival("Connection Fest", "connection-fest", 2026)
	a, b := s.artist("Connected A"), s.artist("Connected B")
	for _, day := range []string{friday, sunday} {
		s.play(fest, a, day, "")
		s.play(fest, b, day, "")
	}
	rel := NewArtistRelationshipService(s.db)

	graph, err := rel.GetArtistGraph(a, []string{"festival_cobill"}, 0)
	s.Require().NoError(err)
	s.Require().Len(graph.Links, 1)
	s.Equal("Connection Fest", graph.Links[0].Detail.(map[string]interface{})["festival_names"])

	prov, err := rel.GetRelationshipProvenance(a, b)
	s.Require().NoError(err)
	s.Require().Len(prov.Connections, 1)
	s.Equal(1, prov.Connections[0].EntityTotal)
	s.Len(prov.Connections[0].Entities, 1)
}

// ── Artist merge ──

func (s *FestivalMultiDaySuite) TestMergeArtists_KeepsDaysTheCanonicalLacks() {
	canonical, dupe := s.artist("Canonical"), s.artist("Dupe")
	both := s.festival("Both", "both", 2026)
	s.play(both, canonical, friday, "headliner")
	s.play(both, dupe, friday, "not_stated")
	s.play(both, dupe, sunday, "not_stated")
	canonicalUndated := s.festival("Canonical Undated", "canonical-undated", 2026)
	undated := s.play(canonicalUndated, canonical, "", "not_stated")
	dated := s.play(canonicalUndated, dupe, friday, "headliner")
	s.play(canonicalUndated, dupe, sunday, "")
	bothUndated := s.festival("Both Undated", "both-undated", 2026)
	s.play(bothUndated, canonical, "", "headliner")
	s.play(bothUndated, dupe, "", "")
	dupeUndated := s.festival("Dupe Undated", "dupe-undated", 2026)
	s.play(dupeUndated, canonical, friday, "")
	s.play(dupeUndated, dupe, "", "")
	onlyDupe := s.festival("Only Dupe", "only-dupe", 2026)
	s.play(onlyDupe, dupe, friday, "")
	s.play(onlyDupe, dupe, sunday, "")

	result, err := (&ArtistService{db: s.db}).MergeArtists(canonical, dupe)
	s.Require().NoError(err)

	s.Equal([]string{friday, sunday}, s.days(both, canonical))
	s.Equal([]string{""}, s.days(bothUndated, canonical))
	s.ElementsMatch([]string{friday, sunday, ""}, s.days(canonicalUndated, canonical), "no known day is lost")
	s.ElementsMatch([]string{friday, ""}, s.days(dupeUndated, canonical))
	s.Equal([]string{friday, sunday}, s.days(onlyDupe, canonical))
	s.Equal(int64(4), result.FestivalsMoved, "festivals, not rows")

	// Re-adding a day the merged pair already has is a repeat.
	_, err = s.tryPlay(canonicalUndated, canonical, friday, "")
	s.requireAlreadyInLineup(err)

	// The pair a merge leaves is still editable: resending a row's own day is
	// not a change, and the row with no day can be removed.
	own, stage := friday, "Main"
	_, err = s.svc.UpdateLineupEntry(canonicalUndated, dated.ID, &contracts.UpdateLineupEntryRequest{DayDate: &own, Stage: &stage})
	s.Require().NoError(err)
	s.Require().NoError(s.svc.RemoveLineupEntry(canonicalUndated, undated.ID))
	s.Equal([]string{friday, sunday}, s.days(canonicalUndated, canonical))

	day := friday
	lineup, err := s.svc.GetFestivalArtists(both, &day)
	s.Require().NoError(err)
	s.Require().Len(lineup, 1)
	s.Equal("headliner", lineup[0].BillingTier, "the canonical artist's own row for the day wins")
}

func TestKeepHighestTier(t *testing.T) {
	for _, order := range [][]string{
		{"headliner", "not_stated", "dj"},
		{"dj", "not_stated", "headliner"},
	} {
		tiers := map[uint]string{}
		for _, tier := range order {
			keepHighestTier(tiers, 1, tier)
		}
		assert.Equal(t, "headliner", tiers[1], "%v", order)
	}
}
