package catalog

import (
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// createSibling seeds one same-day episode with an explicit air window,
// external id and stored play_count. play_count is a denormalized counter
// that can disagree with radio_plays, so fixtures set it independently of the
// plays they seed.
func (suite *RadioServiceIntegrationTestSuite) createSibling(showID uint, airDate, externalID string, starts, ends *time.Time, playCount int) *catalogm.RadioEpisode {
	ep := &catalogm.RadioEpisode{
		ShowID:     showID,
		AirDate:    airDate,
		ExternalID: &externalID,
		StartsAt:   starts,
		EndsAt:     ends,
		PlayCount:  playCount,
	}
	suite.Require().NoError(suite.db.Create(ep).Error)
	return ep
}

// pastSlot returns a closed air window hoursFromMidnight hours into the UTC
// day three days ago, plus that day's air_date, so the window has ended and
// is never live.
func pastSlot(hoursFromMidnight int) (airDate string, starts, ends *time.Time) {
	day := time.Now().UTC().AddDate(0, 0, -3)
	s := time.Date(day.Year(), day.Month(), day.Day(), hoursFromMidnight, 0, 0, 0, time.UTC)
	e := s.Add(time.Hour)
	return s.Format(airDateLayout), &s, &e
}

func (suite *RadioServiceIntegrationTestSuite) resolveByDate(showID uint, airDate string) uint {
	got, err := suite.radioService.GetEpisodeByShowAndDate(showID, airDate)
	suite.Require().NoError(err)
	return got.ID
}

// An empty sibling that is not on air loses to a sibling holding the
// playlist, even with a later start, a higher id and a stale non-zero
// play_count (the counter is not the test; radio_plays rows are).
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_EmptySiblingLosesToSiblingWithPlays() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	airDate, earlyStart, earlyEnd := pastSlot(10)
	_, lateStart, lateEnd := pastSlot(11)

	withPlays := suite.createSibling(show.ID, airDate, "holds-playlist", earlyStart, earlyEnd, 2)
	suite.createPlay(withPlays.ID, 1, "Low")
	suite.createPlay(withPlays.ID, 2, "Duster")
	suite.createSibling(show.ID, airDate, "empty", lateStart, lateEnd, 46)

	suite.Equal(withPlays.ID, suite.resolveByDate(show.ID, airDate),
		"the sibling holding the playlist must win over a later, higher-id empty sibling")
}

// When every sibling has plays the latest-first order decides.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_SiblingsAllWithPlaysKeepLatestFirst() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	airDate, earlyStart, earlyEnd := pastSlot(10)
	_, lateStart, lateEnd := pastSlot(11)

	// The later sibling gets the lower id, so id order alone would pick the
	// earlier one.
	late := suite.createSibling(show.ID, airDate, "late", lateStart, lateEnd, 1)
	early := suite.createSibling(show.ID, airDate, "early", earlyStart, earlyEnd, 1)
	suite.createPlay(late.ID, 1, "Low")
	suite.createPlay(early.ID, 1, "Duster")

	suite.Equal(late.ID, suite.resolveByDate(show.ID, airDate))
}

// A sibling on air right now with no plays yet still wins over an earlier
// sibling with plays.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_LiveEmptySiblingWins() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	now := time.Now().UTC()
	airDate := now.Format(airDateLayout)
	earlyStart, earlyEnd := now.Add(-3*time.Hour), now.Add(-2*time.Hour)
	liveStart, liveEnd := now.Add(-30*time.Minute), now.Add(30*time.Minute)

	withPlays := suite.createSibling(show.ID, airDate, "earlier", &earlyStart, &earlyEnd, 1)
	suite.createPlay(withPlays.ID, 1, "Low")
	live := suite.createSibling(show.ID, airDate, "on-air", &liveStart, &liveEnd, 0)

	suite.Equal(live.ID, suite.resolveByDate(show.ID, airDate),
		"an on-air sibling with no plays yet must keep the day URL")
}

// When no sibling has stored plays, an on-air row beats a later-starting row
// that is not on air, whether that row has no end or a window already closed.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_AllEmptyOnAirSiblingBeatsLaterOffAir() {
	station := suite.createStation("Sibling FM")
	now := time.Now().UTC()
	airDate := now.Format(airDateLayout)
	liveStart, liveEnd := now.Add(-30*time.Minute), now.Add(30*time.Minute)
	laterStart := now.Add(-10 * time.Minute)
	closedEnd := now.Add(-5 * time.Minute)

	cases := []struct {
		name     string
		laterEnd *time.Time
	}{
		{name: "Open Ended Later", laterEnd: nil},
		{name: "Closed Later", laterEnd: &closedEnd},
	}
	for _, tc := range cases {
		show := suite.createShow(station.ID, tc.name)
		live := suite.createSibling(show.ID, airDate, "on-air", &liveStart, &liveEnd, 0)
		suite.createSibling(show.ID, airDate, "later-off-air", &laterStart, tc.laterEnd, 0)

		suite.Equal(live.ID, suite.resolveByDate(show.ID, airDate), tc.name)
	}
}

// Two records for one slot, both on air with the same window: the one holding
// the playlist wins even with the lower id.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_SameStartOnAirSiblingWithPlaysWins() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	now := time.Now().UTC()
	airDate := now.Format(airDateLayout)
	start, end := now.Add(-30*time.Minute), now.Add(30*time.Minute)

	withPlays := suite.createSibling(show.ID, airDate, "record-a", &start, &end, 1)
	suite.createPlay(withPlays.ID, 1, "Low")
	suite.createSibling(show.ID, airDate, "record-b", &start, &end, 0)

	suite.Equal(withPlays.ID, suite.resolveByDate(show.ID, airDate))
}

// Two records for one slot with the same window and no plays on either: the
// higher id wins, as in the latest-first order.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_SameStartSiblingsWithoutPlaysKeepIDOrder() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	now := time.Now().UTC()
	airDate := now.Format(airDateLayout)
	start, end := now.Add(-30*time.Minute), now.Add(30*time.Minute)

	suite.createSibling(show.ID, airDate, "record-a", &start, &end, 0)
	higher := suite.createSibling(show.ID, airDate, "record-b", &start, &end, 0)

	suite.Equal(higher.ID, suite.resolveByDate(show.ID, airDate))
}

// Two windowless siblings, plays on the lower id: the empty one is not on air,
// so the empty-and-not-on-air key settles it before the start and the
// stored-plays tiebreak are reached.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_WindowlessSiblingsSettledBeforeTiebreak() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	airDate, _, _ := pastSlot(10)

	withPlays := suite.createSibling(show.ID, airDate, "popup-a", nil, nil, 1)
	suite.createPlay(withPlays.ID, 1, "Low")
	suite.createSibling(show.ID, airDate, "popup-b", nil, nil, 3)

	suite.Equal(withPlays.ID, suite.resolveByDate(show.ID, airDate))
}

// A sibling with a start and no end is never on air, so with no plays it
// loses to an earlier sibling with plays.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_OpenEndedEmptySiblingLoses() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	now := time.Now().UTC()
	airDate := now.Format(airDateLayout)
	earlyStart, earlyEnd := now.Add(-3*time.Hour), now.Add(-2*time.Hour)
	openStart := now.Add(-30 * time.Minute)

	withPlays := suite.createSibling(show.ID, airDate, "earlier", &earlyStart, &earlyEnd, 1)
	suite.createPlay(withPlays.ID, 1, "Low")
	suite.createSibling(show.ID, airDate, "open-ended", &openStart, nil, 0)

	suite.Equal(withPlays.ID, suite.resolveByDate(show.ID, airDate))
}

// A not-yet-started sibling sinks below aired siblings whether or not they
// have plays, even when it already carries plays itself.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_NotYetStartedSiblingStillSinks() {
	station := suite.createStation("Sibling FM")
	now := time.Now().UTC()
	airDate := now.Format(airDateLayout)
	airedStart, airedEnd := now.Add(-3*time.Hour), now.Add(-2*time.Hour)
	futureStart, futureEnd := now.Add(2*time.Hour), now.Add(3*time.Hour)

	emptyShow := suite.createShow(station.ID, "Aired Empty")
	airedEmpty := suite.createSibling(emptyShow.ID, airDate, "aired", &airedStart, &airedEnd, 0)
	future := suite.createSibling(emptyShow.ID, airDate, "future", &futureStart, &futureEnd, 1)
	suite.createPlay(future.ID, 1, "Low")
	suite.Equal(airedEmpty.ID, suite.resolveByDate(emptyShow.ID, airDate),
		"a not-yet-started sibling must sink below an aired empty one")

	playedShow := suite.createShow(station.ID, "Aired Played")
	airedPlayed := suite.createSibling(playedShow.ID, airDate, "aired", &airedStart, &airedEnd, 1)
	suite.createPlay(airedPlayed.ID, 1, "Duster")
	futurePlayed := suite.createSibling(playedShow.ID, airDate, "future", &futureStart, &futureEnd, 1)
	suite.createPlay(futurePlayed.ID, 1, "Low")
	suite.Equal(airedPlayed.ID, suite.resolveByDate(playedShow.ID, airDate),
		"a not-yet-started sibling must sink below an aired one with plays")
}

// A windowless sibling with stored plays beats an aired windowed sibling with
// none; the windowed row wins only while the plays key ties.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_WindowlessSiblingWithPlaysBeatsEmptyWindowed() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	airDate, starts, ends := pastSlot(10)

	suite.createSibling(show.ID, airDate, "windowed", starts, ends, 7)
	popup := suite.createSibling(show.ID, airDate, "popup", nil, nil, 1)
	suite.createPlay(popup.ID, 1, "Low")

	suite.Equal(popup.ID, suite.resolveByDate(show.ID, airDate))
}

// A lone episode with no plays still resolves.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_SingleEmptyEpisodeResolves() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	airDate, starts, ends := pastSlot(10)
	only := suite.createSibling(show.ID, airDate, "only", starts, ends, 0)

	suite.Equal(only.ID, suite.resolveByDate(show.ID, airDate))
}

// When no sibling has plays the latest-first order decides.
func (suite *RadioServiceIntegrationTestSuite) TestGetEpisodeByShowAndDate_SiblingsAllEmptyKeepLatestFirst() {
	station := suite.createStation("Sibling FM")
	show := suite.createShow(station.ID, "Midday")
	airDate, earlyStart, earlyEnd := pastSlot(10)
	_, lateStart, lateEnd := pastSlot(11)

	late := suite.createSibling(show.ID, airDate, "late", lateStart, lateEnd, 0)
	suite.createSibling(show.ID, airDate, "early", earlyStart, earlyEnd, 0)

	suite.Equal(late.ID, suite.resolveByDate(show.ID, airDate))
}

// A play on the sibling holding the playlist is listed when the later,
// higher-id sibling is empty and not on air: the day URL opens it.
func (suite *RadioServiceIntegrationTestSuite) TestGetAsHeardOnForArtist_ListsPlayOnSiblingHoldingThePlaylist() {
	station := suite.createStation("KEXP")
	show := suite.createShow(station.ID, "Morning Show")
	artist := suite.createArtist("Low")
	airDate, earlyStart, earlyEnd := pastSlot(10)
	_, lateStart, lateEnd := pastSlot(11)

	holder := suite.createSibling(show.ID, airDate, "holds-playlist", earlyStart, earlyEnd, 1)
	play := suite.createLinkedPlay(holder.ID, 9, "Early Set", &artist.ID, nil)
	suite.createSibling(show.ID, airDate, "empty", lateStart, lateEnd, 1)

	resp, err := suite.radioService.GetAsHeardOnForArtist(artist.ID)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(1, resp[0].PlayCount)
	suite.Equal(play.ID, resp[0].LatestPlayID)
	suite.Equal([]string{"Early Set"}, episodeTitles(resp[0].Episodes))
}

// A play on a winner that has plays stays listed when an earlier sibling
// also has plays.
func (suite *RadioServiceIntegrationTestSuite) TestGetAsHeardOnForArtist_WinnerWithPlaysStaysListed() {
	station := suite.createStation("KEXP")
	show := suite.createShow(station.ID, "Morning Show")
	artist := suite.createArtist("Low")
	airDate, earlyStart, earlyEnd := pastSlot(10)
	_, lateStart, lateEnd := pastSlot(11)

	early := suite.createSibling(show.ID, airDate, "early", earlyStart, earlyEnd, 1)
	suite.createPlay(early.ID, 1, "Someone Else")
	late := suite.createSibling(show.ID, airDate, "late", lateStart, lateEnd, 1)
	play := suite.createLinkedPlay(late.ID, 1, "Late Set", &artist.ID, nil)

	resp, err := suite.radioService.GetAsHeardOnForArtist(artist.ID)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(play.ID, resp[0].LatestPlayID)
	suite.Equal([]string{"Late Set"}, episodeTitles(resp[0].Episodes))
}

// While an empty sibling is on air the day URL opens it, so a play on the
// earlier sibling is counted but not listed.
func (suite *RadioServiceIntegrationTestSuite) TestGetAsHeardOnForArtist_LiveEmptySiblingKeepsEarlierPlayUnlisted() {
	station := suite.createStation("KEXP")
	show := suite.createShow(station.ID, "Morning Show")
	artist := suite.createArtist("Low")
	now := time.Now().UTC()
	airDate := now.Format(airDateLayout)
	earlyStart, earlyEnd := now.Add(-3*time.Hour), now.Add(-2*time.Hour)
	liveStart, liveEnd := now.Add(-30*time.Minute), now.Add(30*time.Minute)

	early := suite.createSibling(show.ID, airDate, "earlier", &earlyStart, &earlyEnd, 1)
	suite.createLinkedPlay(early.ID, 1, "Early Set", &artist.ID, nil)
	suite.createSibling(show.ID, airDate, "on-air", &liveStart, &liveEnd, 0)

	resp, err := suite.radioService.GetAsHeardOnForArtist(artist.ID)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(1, resp[0].PlayCount)
	suite.Empty(resp[0].Episodes)
	suite.Zero(resp[0].LatestPlayID)
}

// Every listed as-heard-on entry names a play on the episode its day URL
// opens, across the sibling shapes the by-date order distinguishes.
func (suite *RadioServiceIntegrationTestSuite) TestGetAsHeardOnForArtist_EveryListedEntryIsOnTheDayURLEpisode() {
	station := suite.createStation("KEXP")
	artist := suite.createArtist("Low")
	now := time.Now().UTC()
	today := now.Format(airDateLayout)
	pastDate, earlyStart, earlyEnd := pastSlot(10)
	_, lateStart, lateEnd := pastSlot(11)
	todayEarlyStart, todayEarlyEnd := now.Add(-3*time.Hour), now.Add(-2*time.Hour)
	liveStart, liveEnd := now.Add(-30*time.Minute), now.Add(30*time.Minute)
	openStart := now.Add(-20 * time.Minute)

	position := 0
	play := func(episodeID uint) {
		position++
		suite.createLinkedPlay(episodeID, position, "Set", &artist.ID, nil)
	}

	emptyLater := suite.createShow(station.ID, "Empty Later")
	play(suite.createSibling(emptyLater.ID, pastDate, "a", earlyStart, earlyEnd, 1).ID)
	suite.createSibling(emptyLater.ID, pastDate, "b", lateStart, lateEnd, 5)

	bothPlayed := suite.createShow(station.ID, "Both Played")
	play(suite.createSibling(bothPlayed.ID, pastDate, "a", earlyStart, earlyEnd, 1).ID)
	play(suite.createSibling(bothPlayed.ID, pastDate, "b", lateStart, lateEnd, 1).ID)

	liveEmpty := suite.createShow(station.ID, "Live Empty")
	play(suite.createSibling(liveEmpty.ID, today, "a", &todayEarlyStart, &todayEarlyEnd, 1).ID)
	suite.createSibling(liveEmpty.ID, today, "b", &liveStart, &liveEnd, 0)

	openEnded := suite.createShow(station.ID, "Open Ended")
	play(suite.createSibling(openEnded.ID, today, "a", &todayEarlyStart, &todayEarlyEnd, 1).ID)
	suite.createSibling(openEnded.ID, today, "b", &openStart, nil, 0)

	single := suite.createShow(station.ID, "Single")
	play(suite.createSibling(single.ID, pastDate, "a", earlyStart, earlyEnd, 1).ID)

	resp, err := suite.radioService.GetAsHeardOnForArtist(artist.ID)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 5)

	listed := 0
	for _, show := range resp {
		for _, entry := range show.Episodes {
			var p catalogm.RadioPlay
			suite.Require().NoError(suite.db.First(&p, entry.PlayID).Error)
			suite.Equal(p.EpisodeID, suite.resolveByDate(show.ShowID, entry.AirDate),
				"show %s %s: listed play %d is not on the episode its day URL opens", show.ShowName, entry.AirDate, entry.PlayID)
			listed++
		}
	}
	// Empty Later 1, Both Played 1, Live Empty 0, Open Ended 1, Single 1.
	suite.Equal(4, listed)
}
