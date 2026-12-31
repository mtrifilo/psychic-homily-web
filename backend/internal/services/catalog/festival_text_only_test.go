package catalog

import (
	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// Lineups that mix artists with text-only acts, on FestivalMultiDaySuite's
// database and helpers.

// playText adds a text-only act; day "" means no known day.
func (s *FestivalMultiDaySuite) playText(festivalID uint, name, kind, day string) *contracts.FestivalArtistResponse {
	row, err := s.tryPlayText(festivalID, name, kind, day)
	s.Require().NoError(err)
	return row
}

func (s *FestivalMultiDaySuite) tryPlayText(festivalID uint, name, kind, day string) (*contracts.FestivalArtistResponse, error) {
	req := &contracts.AddFestivalArtistRequest{ActName: name, ActKind: kind}
	if day != "" {
		req.DayDate = &day
	}
	return s.svc.AddFestivalArtist(festivalID, req)
}

func (s *FestivalMultiDaySuite) lineupNames(festivalID uint) []string {
	lineup, err := s.svc.GetFestivalArtists(festivalID, nil)
	s.Require().NoError(err)
	names := make([]string, len(lineup))
	for i, row := range lineup {
		names[i] = row.ArtistName
	}
	return names
}

// The source order here is not A to Z, so a position that was lost or ignored
// changes the list.
func (s *FestivalMultiDaySuite) TestTextOnly_ListedInOrderAndMarked() {
	fest := s.festival("Mixed Fest", "mixed-fest", 2026)
	zed, mid := s.artist("Zed Band"), s.artist("Mid Band")
	s.play(fest, zed, "", "")
	added := s.playText(fest, "  Jane Doe ", " Comedy ", "")
	s.play(fest, mid, "", "")
	s.playText(fest, "Aaron Poe", "", "")

	s.Equal([]string{"Zed Band", "Jane Doe", "Mid Band", "Aaron Poe"}, s.lineupNames(fest))

	lineup, err := s.svc.GetFestivalArtists(fest, nil)
	s.Require().NoError(err)
	s.False(lineup[0].TextOnly)
	s.Equal(&zed, lineup[0].ArtistID)
	s.Nil(lineup[0].ActKind)

	jane := lineup[1]
	s.Equal(added, jane)
	s.True(jane.TextOnly)
	s.Nil(jane.ArtistID)
	s.Empty(jane.ArtistSlug)
	s.Equal(1, jane.Position)
	s.Equal("not_stated", jane.BillingTier)
	s.Require().NotNil(jane.ActKind)
	s.Equal("Comedy", *jane.ActKind, "the source's words, case kept")

	s.True(lineup[3].TextOnly)
	s.Nil(lineup[3].ActKind, "no kind when the source states none")

	var artists int64
	s.Require().NoError(s.db.Model(&catalogm.Artist{}).Count(&artists).Error)
	s.Equal(int64(2), artists, "a text-only act creates no artist")

	// With no known order, text-only acts take their place A to Z.
	s.Require().NoError(s.db.Exec("UPDATE festivals SET lineup_order = 'unknown' WHERE id = ?", fest).Error)
	s.Equal([]string{"Aaron Poe", "Jane Doe", "Mid Band", "Zed Band"}, s.lineupNames(fest))
}

func (s *FestivalMultiDaySuite) TestTextOnly_KeepsTheFieldsOfALinkedRow() {
	fest := s.festival("Field Fest", "field-fest", 2026)
	s.play(fest, s.artist("Opening Band"), friday, "")
	day, stage, setTime, position := friday, "Comedy Tent", "21:30:00", 7
	_, err := s.svc.AddFestivalArtist(fest, &contracts.AddFestivalArtistRequest{
		ActName: "Jane Doe", BillingTier: "headliner", Position: &position,
		DayDate: &day, Stage: &stage, SetTime: &setTime,
	})
	s.Require().NoError(err)

	lineup, err := s.svc.GetFestivalArtists(fest, &day)
	s.Require().NoError(err)
	s.Require().Len(lineup, 2)
	jane := lineup[0]
	s.Equal("Jane Doe", jane.ArtistName, "a stated headliner comes first")
	s.Equal("headliner", jane.BillingTier)
	s.Equal(7, jane.Position)
	s.Equal(&day, jane.DayDate)
	s.Equal(&stage, jane.Stage)
	s.Require().NotNil(jane.SetTime)
	s.Contains(*jane.SetTime, "21:30:00")
}

func (s *FestivalMultiDaySuite) TestTextOnly_OneRowPerNamePerDay() {
	fest := s.festival("Text Row Fest", "text-row-fest", 2026)
	s.playText(fest, "Jane Doe", "comedy", friday)
	_, err := s.tryPlayText(fest, "JANE DOE", "film", friday)
	s.requireAlreadyInLineup(err)
	_, err = s.tryPlayText(fest, "Jane Doe", "", "")
	s.requireAlreadyInLineup(err)
	sundayRow := s.playText(fest, "Jane Doe", "comedy", sunday)

	s.playText(fest, "John Roe", "", "")
	_, err = s.tryPlayText(fest, "john roe", "", friday)
	s.requireCode(err, apperrors.CodeFestivalArtistDayNotSet)

	fridayDay, saturdayDay := friday, saturday
	_, err = s.svc.UpdateLineupEntry(fest, sundayRow.ID, &contracts.UpdateLineupEntryRequest{DayDate: &fridayDay})
	s.requireAlreadyInLineup(err)
	moved, err := s.svc.UpdateLineupEntry(fest, sundayRow.ID, &contracts.UpdateLineupEntryRequest{DayDate: &saturdayDay})
	s.Require().NoError(err)
	s.Equal("Jane Doe", moved.ArtistName)
	s.True(moved.TextOnly)
	s.Equal(&saturdayDay, moved.DayDate)

	s.Require().NoError(s.svc.RemoveLineupEntry(fest, sundayRow.ID))
	s.Len(s.lineupNames(fest), 2)
}

func (s *FestivalMultiDaySuite) TestTextOnly_IsEitherAnArtistOrAName() {
	fest, act := s.festival("Either Fest", "either-fest", 2026), s.artist("Real Band")
	for _, req := range []contracts.AddFestivalArtistRequest{
		{},
		{ActName: "   "},
		{ActKind: "comedy"},
		{ArtistID: act, ActName: "Real Band"},
		{ArtistID: act, ActKind: "comedy"},
	} {
		_, err := s.svc.AddFestivalArtist(fest, &req)
		s.requireCode(err, apperrors.CodeFestivalInvalidLineupAct)
	}
	s.Empty(s.lineupNames(fest))
}

// The same names on two festivals as text share nothing: no act count, overlap,
// similar festival, series figure or graph node comes from them.
func (s *FestivalMultiDaySuite) TestTextOnly_LeftOutOfCountsScoringSeriesAndGraph() {
	old, now := s.festival("Score Fest 2025", "score-fest", 2025), s.festival("Score Fest 2026", "score-fest", 2026)
	bands := []uint{s.artist("Band A"), s.artist("Band B"), s.artist("Band C")}
	newcomer := s.artist("Band D")
	for _, fest := range []uint{old, now} {
		for _, band := range bands {
			s.play(fest, band, "", "")
		}
		s.playText(fest, "Jane Doe", "comedy", "")
		s.playText(fest, "John Roe", "", "")
	}
	s.play(now, newcomer, "", "")

	detail, err := s.svc.GetFestival(now)
	s.Require().NoError(err)
	s.Equal(4, detail.ArtistCount, "text-only acts are not counted as artists")
	found, err := s.svc.SearchFestivals("Score Fest 2026")
	s.Require().NoError(err)
	s.Require().Len(found, 1)
	s.Equal(4, found[0].ArtistCount)
	listed, _, err := s.svc.ListFestivals(map[string]interface{}{}, 0, 0)
	s.Require().NoError(err)
	counts := map[uint]int{}
	for _, f := range listed {
		counts[f.ID] = f.ArtistCount
	}
	s.Equal(map[uint]int{old: 3, now: 4}, counts)

	similar, err := s.intel.GetSimilarFestivals(now, 10)
	s.Require().NoError(err)
	s.Require().Len(similar, 1)
	s.Equal(3, similar[0].SharedArtistCount)
	s.Equal(0.75, similar[0].Jaccard, "3 shared of 4 artists")
	s.Equal(3.0, similar[0].WeightedScore)

	overlap, err := s.intel.GetFestivalOverlap(old, now)
	s.Require().NoError(err)
	s.Len(overlap.SharedArtists, 3)
	s.Equal(0, overlap.AOnlyCount)
	s.Equal(1, overlap.BOnlyCount)
	s.Equal(0.75, overlap.Jaccard)

	series, err := s.intel.GetSeriesComparison("score-fest", []int{2025, 2026})
	s.Require().NoError(err)
	s.Len(series.ReturningArtists, 3)
	s.Require().Len(series.Newcomers, 1)
	s.Equal("Band D", series.Newcomers[0].Artist.Name)
	s.Equal(0.33, series.LineupGrowth, "3 artists to 4")

	graph, err := s.svc.GetFestivalGraph(now, nil)
	s.Require().NoError(err)
	s.Len(graph.Nodes, 4)
	s.Equal(4, graph.Festival.ArtistCount)
}

// An artist page never picks up a text-only act that carries the artist's name,
// and deleting the artist leaves the text-only act.
func (s *FestivalMultiDaySuite) TestTextOnly_NotOnAnArtistPageOfThatName() {
	fest, act := s.festival("Namesake Fest", "namesake-fest", 2026), s.artist("Jane Doe")
	s.playText(fest, "Jane Doe", "comedy", "")

	festivals, err := s.svc.GetFestivalsForArtist(act)
	s.Require().NoError(err)
	s.Empty(festivals)
	trajectory, err := s.intel.GetArtistFestivalTrajectory(act)
	s.Require().NoError(err)
	s.Equal(0, trajectory.TotalAppearances)
	s.Equal(int64(0), int64(NewArtistService(s.db).buildArtistStats(act).FestivalAppearances))

	other := s.artist("Other Jane")
	s.play(fest, other, "", "")
	_, err = NewArtistService(s.db).MergeArtists(act, other)
	s.Require().NoError(err)
	s.Equal([]string{"Jane Doe", "Jane Doe"}, s.lineupNames(fest), "the merge moves the linked row only")

	s.Require().NoError(s.db.Delete(&catalogm.Artist{}, act).Error)
	s.Equal([]string{"Jane Doe"}, s.lineupNames(fest))
}

// The keys hold even for a writer that skips the service's check.
func (s *FestivalMultiDaySuite) TestTextOnly_DatabaseKeys() {
	fest := s.festival("Text Key Fest", "text-key-fest", 2026)
	day, name, upper := friday, "Jane Doe", "JANE DOE"
	s.Require().NoError(s.db.Create(&catalogm.FestivalArtist{FestivalID: fest, ActName: &name, DayDate: &day}).Error)
	s.Error(s.db.Create(&catalogm.FestivalArtist{FestivalID: fest, ActName: &upper, DayDate: &day}).Error)
	s.Error(s.db.Create(&catalogm.FestivalArtist{FestivalID: fest}).Error)
}
