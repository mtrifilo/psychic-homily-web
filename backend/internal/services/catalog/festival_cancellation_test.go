package catalog

import (
	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// Cancelled acts, days and editions: how each mark is written and kept, and
// that a cancelled appearance is listed and never counted.

const cancelSource = "https://example.com/news/cancelled"

func (s *FestivalMultiDaySuite) cancelAct(festivalID, rowID uint) {
	source := cancelSource
	row, err := s.svc.UpdateLineupEntry(festivalID, rowID, &contracts.UpdateLineupEntryRequest{CancelledSourceURL: &source})
	s.Require().NoError(err)
	s.True(row.Cancelled)
}

func (s *FestivalMultiDaySuite) cancelDay(festivalID uint, day string) {
	_, err := s.svc.CancelFestivalDay(festivalID, day, cancelSource)
	s.Require().NoError(err)
}

func (s *FestivalMultiDaySuite) cancelEdition(festivalID uint) {
	status, source := "cancelled", cancelSource
	_, err := s.svc.UpdateFestival(festivalID, &contracts.UpdateFestivalRequest{Status: &status, CancelledSourceURL: &source})
	s.Require().NoError(err)
}

// ── Writing the marks ──

func (s *FestivalMultiDaySuite) TestCancelAct() {
	fest := s.festival("Act Fest", "act-fest", 2026)
	act := s.artist("Rained Off")
	fri := s.play(fest, act, friday, "headliner")
	s.play(fest, act, sunday, "")
	s.False(fri.Cancelled)

	for _, bad := range []string{"javascript:alert(1)", "example.com/news", "ftp://example.com"} {
		_, err := s.svc.UpdateLineupEntry(fest, fri.ID, &contracts.UpdateLineupEntryRequest{CancelledSourceURL: &bad})
		s.requireCode(err, apperrors.CodeFestivalInvalidCancellation)
	}

	s.cancelAct(fest, fri.ID)
	lineup, err := s.svc.GetFestivalArtists(fest, nil)
	s.Require().NoError(err)
	s.Require().Len(lineup, 2, "a cancelled act stays on the lineup")
	s.True(lineup[0].Cancelled)
	s.Equal(cancelSource, *lineup[0].CancelledSourceURL)
	s.False(lineup[1].Cancelled, "the act's other day stands")

	// An edit that says nothing about the mark leaves it.
	stage, day := "Main", saturday
	row, err := s.svc.UpdateLineupEntry(fest, fri.ID, &contracts.UpdateLineupEntryRequest{Stage: &stage, DayDate: &day})
	s.Require().NoError(err)
	s.True(row.Cancelled)

	clear := ""
	row, err = s.svc.UpdateLineupEntry(fest, fri.ID, &contracts.UpdateLineupEntryRequest{CancelledSourceURL: &clear})
	s.Require().NoError(err)
	s.False(row.Cancelled)
	s.Nil(row.CancelledSourceURL)
}

func (s *FestivalMultiDaySuite) TestAddCancelledAct_LinkedAndTextOnly() {
	fest := s.festival("Add Fest", "add-fest", 2026)
	source := " " + cancelSource + " "
	linked, err := s.svc.AddFestivalArtist(fest, &contracts.AddFestivalArtistRequest{
		ArtistID: s.artist("Linked"), CancelledSourceURL: &source,
	})
	s.Require().NoError(err)
	s.True(linked.Cancelled)
	s.Equal(cancelSource, *linked.CancelledSourceURL)

	text, err := s.svc.AddFestivalArtist(fest, &contracts.AddFestivalArtistRequest{
		ActName: "Jane Doe", ActKind: "comedy", CancelledSourceURL: &source,
	})
	s.Require().NoError(err)
	s.True(text.Cancelled)

	bad := "news"
	_, err = s.svc.AddFestivalArtist(fest, &contracts.AddFestivalArtistRequest{ArtistID: s.artist("Bad"), CancelledSourceURL: &bad})
	s.requireCode(err, apperrors.CodeFestivalInvalidCancellation)
}

func (s *FestivalMultiDaySuite) TestCancelDay() {
	fest := s.festival("Day Fest", "day-fest", 2026)

	// A day can be cancelled before any act is dated to it.
	s.cancelDay(fest, saturday)
	act := s.artist("Announced Later")
	row := s.play(fest, act, saturday, "")
	s.True(row.Cancelled, "an act added to a cancelled day is cancelled")
	s.Nil(row.CancelledSourceURL, "the day's source is not the act's")

	// Marking another day, or the same one again, keeps the rest.
	s.cancelDay(fest, friday)
	other := "http://example.com/other"
	_, err := s.svc.CancelFestivalDay(fest, saturday, other)
	s.Require().NoError(err)
	detail, err := s.svc.GetFestival(fest)
	s.Require().NoError(err)
	s.Equal([]contracts.FestivalCancelledDayResponse{
		{DayDate: friday, SourceURL: cancelSource}, {DayDate: saturday, SourceURL: other},
	}, detail.CancelledDays)
	s.Equal(1, detail.ArtistCount)
	s.Equal(1, detail.CancelledArtistCount)

	// With every day off, the edition is what was cancelled.
	_, err = s.svc.CancelFestivalDay(fest, sunday, cancelSource)
	s.requireCode(err, apperrors.CodeFestivalInvalidCancellation)
	// New dates must leave a day standing and keep the marked days.
	for _, dates := range [][2]string{{friday, saturday}, {saturday, sunday}} {
		_, err = s.svc.UpdateFestival(fest, &contracts.UpdateFestivalRequest{StartDate: &dates[0], EndDate: &dates[1]})
		s.requireCode(err, apperrors.CodeFestivalInvalidCancellation)
	}
	// Dates sent back unchanged are not judged, even with a day outside them.
	s.Require().NoError(s.db.Create(&catalogm.FestivalCancelledDay{FestivalID: fest, DayDate: "2026-07-01", SourceURL: cancelSource}).Error)
	same, description := [2]string{friday, sunday}, "Corrected"
	_, err = s.svc.UpdateFestival(fest, &contracts.UpdateFestivalRequest{StartDate: &same[0], EndDate: &same[1], Description: &description})
	s.Require().NoError(err)
	s.Require().NoError(s.svc.RestoreFestivalDay(fest, "2026-07-01"))
	start, end := friday, "2026-06-15"
	_, err = s.svc.UpdateFestival(fest, &contracts.UpdateFestivalRequest{StartDate: &start, EndDate: &end})
	s.Require().NoError(err)

	// Removing and re-adding a lineup row does not touch the day.
	s.Require().NoError(s.svc.RemoveLineupEntry(fest, row.ID))
	s.True(s.play(fest, act, saturday, "").Cancelled)

	s.Require().NoError(s.svc.RestoreFestivalDay(fest, saturday))
	s.requireCode(s.svc.RestoreFestivalDay(fest, saturday), apperrors.CodeFestivalDayNotCancelled)
	detail, err = s.svc.GetFestival(fest)
	s.Require().NoError(err)
	s.Len(detail.CancelledDays, 1)
	s.Zero(detail.CancelledArtistCount)

	for _, tc := range []struct{ day, source, code string }{
		{"2026-06-11", cancelSource, apperrors.CodeFestivalInvalidCancellation},
		{"2026-06-16", cancelSource, apperrors.CodeFestivalInvalidCancellation},
		{friday, "", apperrors.CodeFestivalInvalidCancellation},
		{friday, "javascript:alert(1)", apperrors.CodeFestivalInvalidCancellation},
		{"Friday", cancelSource, apperrors.CodeFestivalInvalidDayDate},
	} {
		_, err := s.svc.CancelFestivalDay(fest, tc.day, tc.source)
		s.requireCode(err, tc.code)
	}
	_, err = s.svc.CancelFestivalDay(fest+1000, friday, cancelSource)
	s.requireCode(err, apperrors.CodeFestivalNotFound)
}

func (s *FestivalMultiDaySuite) TestCancelEdition_StatusAndSourceMoveTogether() {
	fest := s.festival("Edition Fest", "edition-fest", 2026)
	row := s.play(fest, s.artist("Announced"), "", "")
	cancelled, completed, source := "cancelled", "completed", cancelSource
	update := func(status, sourceURL *string) (*contracts.FestivalDetailResponse, error) {
		return s.svc.UpdateFestival(fest, &contracts.UpdateFestivalRequest{Status: status, CancelledSourceURL: sourceURL})
	}

	_, err := update(&cancelled, nil)
	s.requireCode(err, apperrors.CodeFestivalInvalidCancellation)
	_, err = update(nil, &source)
	s.requireCode(err, apperrors.CodeFestivalInvalidCancellation)

	detail, err := update(&cancelled, &source)
	s.Require().NoError(err)
	s.Equal(cancelSource, *detail.CancelledSourceURL)
	s.Equal(1, detail.CancelledArtistCount)
	lineup, err := s.svc.GetFestivalArtists(fest, nil)
	s.Require().NoError(err)
	s.True(lineup[0].Cancelled)
	s.Equal(row.ID, lineup[0].ID)

	// Another edit keeps the source; blanking it while cancelled is refused.
	detail, err = s.svc.UpdateFestival(fest, &contracts.UpdateFestivalRequest{Description: &source, Status: &cancelled})
	s.Require().NoError(err)
	s.NotNil(detail.CancelledSourceURL)
	blank := ""
	_, err = update(nil, &blank)
	s.requireCode(err, apperrors.CodeFestivalInvalidCancellation)

	detail, err = update(&completed, nil)
	s.Require().NoError(err)
	s.Nil(detail.CancelledSourceURL)
	s.Zero(detail.CancelledArtistCount)
}

func (s *FestivalMultiDaySuite) TestCancelEdition_StoredWithNoSourceStaysEditable() {
	fest := s.festival("Legacy Fest", "legacy-fest", 2026)
	s.Require().NoError(s.db.Exec("UPDATE festivals SET status = 'cancelled' WHERE id = ?", fest).Error)
	cancelled, name := "cancelled", "Legacy Fest 2026"
	detail, err := s.svc.UpdateFestival(fest, &contracts.UpdateFestivalRequest{Name: &name, Status: &cancelled})
	s.Require().NoError(err)
	s.Equal("cancelled", detail.Status)
	s.Nil(detail.CancelledSourceURL)
}

// Only the exact word cancels an edition, so a near spelling is refused.
func (s *FestivalMultiDaySuite) TestFestivalStatus_IsFromTheVocabulary() {
	fest := s.festival("Status Fest", "status-fest", 2026)
	s.cancelEdition(fest)
	for _, status := range []string{"canceled", "Cancelled", ""} {
		_, err := s.svc.UpdateFestival(fest, &contracts.UpdateFestivalRequest{Status: &status})
		s.requireCode(err, apperrors.CodeFestivalInvalidStatus)
	}
	_, err := s.svc.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "Bad Status", SeriesSlug: "bad-status", EditionYear: 2026, StartDate: friday, EndDate: sunday, Status: "Cancelled",
	})
	s.requireCode(err, apperrors.CodeFestivalInvalidStatus)

	// A value stored before the rule does not block another edit.
	s.Require().NoError(s.db.Exec("UPDATE festivals SET status = 'postponed', cancelled_source_url = NULL WHERE id = ?", fest).Error)
	postponed, name := "postponed", "Status Fest 2026"
	_, err = s.svc.UpdateFestival(fest, &contracts.UpdateFestivalRequest{Status: &postponed, Name: &name})
	s.Require().NoError(err)
}

func (s *FestivalMultiDaySuite) TestCreateCancelledEdition() {
	create := func(status string, source *string) (*contracts.FestivalDetailResponse, error) {
		return s.svc.CreateFestival(&contracts.CreateFestivalRequest{
			Name: "Created Off", SeriesSlug: "created-off", EditionYear: 2026,
			StartDate: friday, EndDate: sunday, Status: status, CancelledSourceURL: source,
		})
	}
	source := cancelSource
	_, err := create("cancelled", nil)
	s.requireCode(err, apperrors.CodeFestivalInvalidCancellation)
	_, err = create("completed", &source)
	s.requireCode(err, apperrors.CodeFestivalInvalidCancellation)
	detail, err := create("cancelled", &source)
	s.Require().NoError(err)
	s.Equal(cancelSource, *detail.CancelledSourceURL)
	s.NotNil(detail.CancelledDays)
	s.Empty(detail.CancelledDays)
}

// ── Reads ──

// One artist, one festival per way of cancelling, and one that stands.
func (s *FestivalMultiDaySuite) TestArtistReads_ListAndDoNotCountCancelled() {
	act := s.artist("Often Unlucky")
	byAct := s.festival("By Act", "by-act", 2022)
	s.cancelAct(byAct, s.play(byAct, act, friday, "headliner").ID)
	byDay := s.festival("By Day", "by-day", 2023)
	s.play(byDay, act, friday, "headliner")
	s.cancelDay(byDay, friday)
	byEdition := s.festival("By Edition", "by-edition", 2024)
	s.play(byEdition, act, "", "headliner")
	s.cancelEdition(byEdition)
	partly := s.festival("Partly", "partly", 2025)
	s.play(partly, act, friday, "headliner")
	s.play(partly, act, sunday, "not_stated")
	s.cancelDay(partly, friday)

	list, err := s.svc.GetFestivalsForArtist(act)
	s.Require().NoError(err)
	cancelled := map[string]bool{}
	for _, f := range list {
		cancelled[f.Name] = f.Cancelled
		if f.Name == "Partly" {
			s.Equal(sunday, *f.DayDate, "the day that took place")
			s.Equal("not_stated", f.BillingTier, "the level of the day that took place")
		}
	}
	want := map[string]bool{"By Act": true, "By Day": true, "By Edition": true, "Partly": false}
	s.Equal(want, cancelled)

	traj, err := s.intel.GetArtistFestivalTrajectory(act)
	s.Require().NoError(err)
	s.Equal(1, traj.TotalAppearances)
	s.Equal(3, traj.CancelledCount)
	s.Equal("not_stated", traj.BestTier)
	s.Require().Len(traj.Appearances, 4)
	for _, a := range traj.Appearances {
		s.Equal(want[a.FestivalName], a.Cancelled, a.FestivalName)
		if a.FestivalName == "Partly" {
			s.Equal("not_stated", a.Tier)
		}
	}

	s.Equal(1, (&ArtistService{db: s.db}).buildArtistStats(act).FestivalAppearances)
}

func (s *FestivalMultiDaySuite) TestTrajectory_OnlyCancelled() {
	act := s.artist("Never Played")
	fest := s.festival("Never", "never", 2026)
	s.cancelAct(fest, s.play(fest, act, "", "headliner").ID)
	traj, err := s.intel.GetArtistFestivalTrajectory(act)
	s.Require().NoError(err)
	s.Zero(traj.TotalAppearances)
	s.Equal(1, traj.CancelledCount)
	s.Empty(traj.BestTier)
	s.Len(traj.Appearances, 1)
}

// The announced lineup keeps its size; the cancelled part is stated beside it.
func (s *FestivalMultiDaySuite) TestFestivalReads_ArtistCountIsTheAnnouncedLineup() {
	fest := s.festival("Size Fest", "size-fest", 2026)
	off, partly := s.artist("Off"), s.artist("Partly Off")
	s.play(fest, off, friday, "")
	s.play(fest, partly, friday, "")
	s.play(fest, partly, sunday, "")
	s.cancelDay(fest, friday)

	detail, err := s.svc.GetFestival(fest)
	s.Require().NoError(err)
	s.Equal(2, detail.ArtistCount)
	s.Equal(1, detail.CancelledArtistCount)
	list, _, err := s.svc.ListFestivals(map[string]interface{}{}, 0, 0)
	s.Require().NoError(err)
	s.Equal(2, list[0].ArtistCount)
	tagged := (&TagService{db: s.db}).enrichFestivals([]uint{fest})
	s.Equal(2, *tagged[fest].ArtistCount)
}

// Two acts share a festival only when neither appearance there was cancelled,
// even when both were.
func (s *FestivalMultiDaySuite) TestConnections_CancelledFestivalIsNotShared() {
	a, b := s.artist("Bill A"), s.artist("Bill B")
	pair := func(name string, year int) (uint, uint) {
		fest := s.festival(name, "bills", year)
		rowA := s.play(fest, a, friday, "headliner")
		s.play(fest, b, friday, "")
		return fest, rowA.ID
	}
	oneAct, rowA := pair("One Act Off", 2021)
	s.cancelAct(oneAct, rowA)
	day, _ := pair("Day Off", 2022)
	s.cancelDay(day, friday)
	edition, _ := pair("Edition Off", 2023)
	s.cancelEdition(edition)
	pair("Stood 2024", 2024)
	current, _ := pair("Stood 2025", 2025)
	rel := NewArtistRelationshipService(s.db)

	graph, err := rel.GetArtistGraph(a, []string{"festival_cobill"}, 0)
	s.Require().NoError(err)
	s.Require().Len(graph.Links, 1)
	s.Equal("Stood 2025, Stood 2024", graph.Links[0].Detail.(map[string]interface{})["festival_names"])

	prov, err := rel.GetRelationshipProvenance(a, b)
	s.Require().NoError(err)
	s.Require().Len(prov.Connections, 1)
	s.Equal(2, prov.Connections[0].EntityTotal)
	s.Len(prov.Connections[0].Entities, 2)

	festGraph, err := s.svc.GetFestivalGraph(current, nil)
	s.Require().NoError(err)
	s.Len(festGraph.Nodes, 2)
	s.Require().Len(festGraph.Links, 1)
	detail := festGraph.Links[0].Detail.(map[string]interface{})
	s.Equal(1, detail["count"], "only the other festival both played")
	s.Equal("Stood 2024", detail["festival_names"])

	off, err := s.svc.GetFestivalGraph(day, nil)
	s.Require().NoError(err)
	s.Empty(off.Nodes, "nobody shared the cancelled bill")

	overlap, err := s.intel.GetFestivalOverlap(current, day)
	s.Require().NoError(err)
	s.Empty(overlap.SharedArtists)
	s.Equal(2, overlap.AOnlyCount)
	s.Zero(overlap.BOnlyCount)
}

// A cancelled act is neither shared nor part of the size a festival is measured
// by.
func (s *FestivalMultiDaySuite) TestSimilarFestivals_LeaveOutCancelledActs() {
	source, other := s.festival("Source", "source", 2026), s.festival("Other", "other", 2026)
	off := s.festival("Called Off", "called-off", 2026)
	for _, name := range []string{"A", "B", "C"} {
		act := s.artist(name)
		for _, fest := range []uint{source, other, off} {
			s.play(fest, act, friday, "")
		}
	}
	unlucky := s.artist("Unlucky")
	s.play(source, unlucky, friday, "")
	s.cancelAct(other, s.play(other, unlucky, friday, "headliner").ID)
	s.cancelAct(other, s.play(other, s.artist("Also Unlucky"), friday, "").ID)
	s.cancelEdition(off)

	similar, err := s.intel.GetSimilarFestivals(source, 10)
	s.Require().NoError(err)
	s.Require().Len(similar, 1, "a cancelled edition is like no other")
	s.Equal("Other", similar[0].Festival.Name)
	s.Equal(3, similar[0].SharedArtistCount)
	s.Equal(0.75, similar[0].Jaccard, "3 shared of the 4 not cancelled")
}

func (s *FestivalMultiDaySuite) TestSeriesComparison_SkipsCancelledEditions() {
	returning, newcomer, unlucky := s.artist("Returning"), s.artist("Newcomer"), s.artist("Unlucky")
	first := s.festival("Run 2023", "run", 2023)
	s.play(first, returning, friday, "")
	off := s.festival("Run 2024", "run", 2024)
	s.play(off, newcomer, friday, "headliner")
	s.cancelEdition(off)
	latest := s.festival("Run 2025", "run", 2025)
	s.play(latest, returning, friday, "")
	s.play(latest, newcomer, friday, "")
	s.cancelAct(latest, s.play(latest, unlucky, friday, "").ID)

	cmp, err := s.intel.GetSeriesComparison("run", []int{2023, 2024, 2025})
	s.Require().NoError(err)
	s.Require().Len(cmp.Editions, 3, "a cancelled edition is still listed")
	s.False(cmp.Editions[0].Cancelled)
	s.True(cmp.Editions[1].Cancelled)
	s.Require().Len(cmp.ReturningArtists, 1)
	s.Require().Len(cmp.Newcomers, 1, "announced for a cancelled edition is not a first year")
	s.Equal("Newcomer", cmp.Newcomers[0].Artist.Name)
	s.Equal(1.0, cmp.RetentionRate, "2025 against 2023")
	s.Equal(1.0, cmp.LineupGrowth)
	s.Require().NotNil(cmp.ComparedYear)
	s.Equal(2025, *cmp.ComparedYear)

	// With one edition left to compare there is nothing to say.
	s.cancelEdition(latest)
	cmp, err = s.intel.GetSeriesComparison("run", []int{2023, 2024, 2025})
	s.Require().NoError(err)
	s.Nil(cmp.ComparedYear)
	s.Empty(cmp.Newcomers)
	s.Zero(cmp.RetentionRate)
	s.Zero(cmp.LineupGrowth)
}

// ── Merges ──

func (s *FestivalMultiDaySuite) TestMergeArtists_KeepsCancelledMarks() {
	canonical, dupe := s.artist("Kept"), s.artist("Merged")
	collide := s.festival("Collide", "collide", 2026)
	s.play(collide, canonical, friday, "")
	s.cancelAct(collide, s.play(collide, dupe, friday, "").ID)
	undated := s.festival("Collide Undated", "collide-undated", 2026)
	s.play(undated, canonical, "", "")
	s.cancelAct(undated, s.play(undated, dupe, "", "").ID)
	moved := s.festival("Moved", "moved", 2026)
	s.cancelAct(moved, s.play(moved, dupe, friday, "").ID)
	s.play(moved, canonical, sunday, "")
	own := s.festival("Own Mark", "own-mark", 2026)
	ownRow := s.play(own, canonical, friday, "")
	ownSource := "https://example.com/own"
	_, err := s.svc.UpdateLineupEntry(own, ownRow.ID, &contracts.UpdateLineupEntryRequest{CancelledSourceURL: &ownSource})
	s.Require().NoError(err)
	s.cancelAct(own, s.play(own, dupe, friday, "").ID)

	_, err = (&ArtistService{db: s.db}).MergeArtists(canonical, dupe)
	s.Require().NoError(err)

	sources := func(fest uint) map[string]string {
		lineup, err := s.svc.GetFestivalArtists(fest, nil)
		s.Require().NoError(err)
		got := map[string]string{}
		for _, row := range lineup {
			day, source := "", ""
			if row.DayDate != nil {
				day = *row.DayDate
			}
			if row.CancelledSourceURL != nil {
				source = *row.CancelledSourceURL
			}
			got[day] = source
		}
		return got
	}
	s.Equal(map[string]string{friday: cancelSource}, sources(collide))
	s.Equal(map[string]string{"": cancelSource}, sources(undated))
	s.Equal(map[string]string{friday: cancelSource, sunday: ""}, sources(moved), "the mark stays on its own day")
	s.Equal(map[string]string{friday: ownSource}, sources(own))
}

func (s *FestivalMultiDaySuite) TestMergeVenues_KeepsCancelledMarks() {
	kept := &catalogm.Venue{Name: "Kept Park", City: "Phoenix", State: "AZ"}
	merged := &catalogm.Venue{Name: "Merged Park", City: "Phoenix", State: "AZ"}
	s.Require().NoError(s.db.Create(kept).Error)
	s.Require().NoError(s.db.Create(merged).Error)
	defer s.db.Exec("DELETE FROM venues")
	fest := s.festival("Venue Fest", "venue-fest", 2026)
	row := s.play(fest, s.artist("Placed"), friday, "")
	s.cancelAct(fest, row.ID)
	s.cancelDay(fest, saturday)
	_, err := s.svc.UpdateLineupEntry(fest, row.ID, &contracts.UpdateLineupEntryRequest{VenueID: &merged.ID})
	s.Require().NoError(err)

	_, err = NewVenueService(s.db).MergeVenues(kept.ID, merged.ID, 0)
	s.Require().NoError(err)
	lineup, err := s.svc.GetFestivalArtists(fest, nil)
	s.Require().NoError(err)
	s.Equal(kept.ID, *lineup[0].VenueID)
	s.Equal(cancelSource, *lineup[0].CancelledSourceURL)
	detail, err := s.svc.GetFestival(fest)
	s.Require().NoError(err)
	s.Len(detail.CancelledDays, 1)
}
