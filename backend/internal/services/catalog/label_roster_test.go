package catalog

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// Roster reads with upcoming figures, run as part of
// LabelServiceIntegrationTestSuite (real Postgres, all migrations).

// rosterZone is the zone the roster fixtures' venue stores. Honolulu is ten
// hours off UTC with no DST, so a venue-local day and a UTC day disagree for
// most of every day, and a boundary drawn on the wrong one shows.
const rosterZone = "Pacific/Honolulu"

func (suite *LabelServiceIntegrationTestSuite) rosterLoc() *time.Location {
	loc, err := time.LoadLocation(rosterZone)
	suite.Require().NoError(err)
	return loc
}

// rosterLocalMidnight is the first instant of `dayOffset` days from today on
// the venue's calendar. Offset 0 is already past as an instant.
func (suite *LabelServiceIntegrationTestSuite) rosterLocalMidnight(dayOffset int) time.Time {
	loc := suite.rosterLoc()
	now := time.Now().In(loc)
	return time.Date(now.Year(), now.Month(), now.Day()+dayOffset, 0, 0, 0, 0, loc)
}

// rosterEvening is 20:00 venue-local, `dayOffset` days from today.
func (suite *LabelServiceIntegrationTestSuite) rosterEvening(dayOffset int) time.Time {
	return suite.rosterLocalMidnight(dayOffset).Add(20 * time.Hour)
}

func (suite *LabelServiceIntegrationTestSuite) createRosterVenue(name, city, state string) *catalogm.Venue {
	tz := rosterZone
	slug := fmt.Sprintf("venue-%d", time.Now().UnixNano())
	venue := &catalogm.Venue{Name: name, Slug: &slug, City: city, State: state, Timezone: &tz}
	suite.Require().NoError(suite.db.Create(venue).Error)
	return venue
}

func (suite *LabelServiceIntegrationTestSuite) createRosterArtist(name string, labelID uint) *catalogm.Artist {
	artist := suite.createTestArtistForLabel(name)
	suite.Require().NoError(suite.db.Exec(
		"INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')",
		artist.ID, labelID).Error)
	return artist
}

func (suite *LabelServiceIntegrationTestSuite) createRosterShow(
	artistID, venueID uint, eventDate time.Time, status catalogm.ShowStatus,
) *catalogm.Show {
	show := &catalogm.Show{Title: "show", EventDate: eventDate, Status: status}
	suite.Require().NoError(suite.db.Create(show).Error)
	suite.Require().NoError(suite.db.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venueID}).Error)
	suite.Require().NoError(suite.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: artistID}).Error)
	return show
}

func rosterNames(page []*contracts.LabelArtistResponse) []string {
	names := make([]string, len(page))
	for i, a := range page {
		names[i] = a.Name
	}
	return names
}

func (suite *LabelServiceIntegrationTestSuite) rosterArtist(page []*contracts.LabelArtistResponse, name string) *contracts.LabelArtistResponse {
	for _, a := range page {
		if a.Name == name {
			return a
		}
	}
	suite.Require().Failf("artist missing from roster", "no artist named %q", name)
	return nil
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_SoonestShowFirstThenByName() {
	label := suite.createTestLabel("Order Label")
	venue := suite.createRosterVenue("Order Room", "Honolulu", "HI")

	later := suite.createRosterArtist("Zed Later", label.ID)
	sooner := suite.createRosterArtist("Yan Sooner", label.ID)
	tieB := suite.createRosterArtist("Tie Bravo", label.ID)
	tieA := suite.createRosterArtist("Tie Alpha", label.ID)
	pastOnly := suite.createRosterArtist("Carl Past Only", label.ID)
	suite.createRosterArtist("Baker Quiet", label.ID)
	suite.createRosterArtist("Able Quiet", label.ID)

	suite.createRosterShow(later.ID, venue.ID, suite.rosterEvening(9), catalogm.ShowStatusApproved)
	suite.createRosterShow(sooner.ID, venue.ID, suite.rosterEvening(2), catalogm.ShowStatusApproved)
	// Same start instant: name breaks the tie.
	suite.createRosterShow(tieB.ID, venue.ID, suite.rosterEvening(5), catalogm.ShowStatusApproved)
	suite.createRosterShow(tieA.ID, venue.ID, suite.rosterEvening(5), catalogm.ShowStatusApproved)
	suite.createRosterShow(pastOnly.ID, venue.ID, suite.rosterEvening(-30), catalogm.ShowStatusApproved)

	page, total, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 100, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(7), total)
	suite.Equal([]string{
		"Yan Sooner", "Tie Alpha", "Tie Bravo", "Zed Later",
		"Able Quiet", "Baker Quiet", "Carl Past Only",
	}, rosterNames(page))
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_PagesWithTotal() {
	label := suite.createTestLabel("Paging Label")
	venue := suite.createRosterVenue("Paging Room", "Honolulu", "HI")
	booked := suite.createRosterArtist("Echo Booked", label.ID)
	suite.createRosterShow(booked.ID, venue.ID, suite.rosterEvening(3), catalogm.ShowStatusApproved)
	for _, name := range []string{"Alpha", "Bravo", "Charlie", "Delta"} {
		suite.createRosterArtist(name, label.ID)
	}

	var walked []string
	for _, offset := range []int{0, 2, 4} {
		page, total, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 2, offset)
		suite.Require().NoError(err)
		suite.Equal(int64(5), total, "total is the whole roster on every page")
		walked = append(walked, rosterNames(page)...)
	}
	suite.Equal([]string{"Echo Booked", "Alpha", "Bravo", "Charlie", "Delta"}, walked,
		"pages tile the roster in order with no gap or repeat")

	page, total, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 2, 10)
	suite.Require().NoError(err)
	suite.Empty(page)
	suite.NotNil(page, "an empty page serializes as [] rather than null")
	suite.Equal(int64(5), total, "an offset past the end still reports the true total")
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_RowFields() {
	label := suite.createTestLabel("Fields Label")
	venue := suite.createRosterVenue("Fields Room", "Honolulu", "HI")
	other := suite.createRosterVenue("Second Room", "Hilo", "HI")
	city, state := "Olympia", "WA"

	booked := suite.createRosterArtist("Booked", label.ID)
	suite.Require().NoError(suite.db.Model(booked).Updates(map[string]any{"city": city, "state": state}).Error)
	suite.createRosterArtist("Quiet", label.ID)

	// Anchored once so the expected date cannot move if local midnight passes
	// mid-test.
	day2 := suite.rosterLocalMidnight(2)
	suite.createRosterShow(booked.ID, other.ID, suite.rosterEvening(8), catalogm.ShowStatusApproved)
	soonest := suite.createRosterShow(booked.ID, venue.ID, day2.Add(20*time.Hour), catalogm.ShowStatusApproved)
	suite.Require().NoError(suite.db.Model(soonest).Update("slug", "the-soonest-show").Error)

	page, _, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 10, 0)
	suite.Require().NoError(err)

	got := suite.rosterArtist(page, "Booked")
	suite.Require().NotNil(got.City)
	suite.Equal(city, *got.City)
	suite.Require().NotNil(got.State)
	suite.Equal(state, *got.State)
	suite.Equal(2, got.UpcomingShowCount)
	suite.Require().NotNil(got.NextShow)
	suite.Equal(contracts.LabelArtistNextShow{
		ID:         soonest.ID,
		Slug:       "the-soonest-show",
		EventDate:  day2.Format("2006-01-02"),
		VenueName:  "Fields Room",
		VenueSlug:  *venue.Slug,
		VenueCity:  "Honolulu",
		VenueState: "HI",
	}, *got.NextShow)

	silent := suite.rosterArtist(page, "Quiet")
	suite.Equal(0, silent.UpcomingShowCount)
	suite.Nil(silent.NextShow, "no upcoming show is a null next show")
	suite.Nil(silent.City)
	suite.Nil(silent.State)
}

// A show with no venue row still counts and is still named, with the venue
// fields empty; the date then falls back to the US state-map zone.
func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_VenuelessShow() {
	label := suite.createTestLabel("Venueless Label")
	band := suite.createRosterArtist("Band", label.ID)
	show := &catalogm.Show{Title: "show", EventDate: suite.rosterEvening(3), Status: catalogm.ShowStatusApproved}
	suite.Require().NoError(suite.db.Create(show).Error)
	suite.Require().NoError(suite.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: band.ID}).Error)

	page, _, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 10, 0)
	suite.Require().NoError(err)
	got := suite.rosterArtist(page, "Band")
	suite.Equal(1, got.UpcomingShowCount)
	suite.Require().NotNil(got.NextShow)
	suite.Equal(show.ID, got.NextShow.ID)
	suite.Empty(got.NextShow.Slug)
	suite.Empty(got.NextShow.VenueName)
	suite.Empty(got.NextShow.VenueSlug)
	suite.Empty(got.NextShow.VenueCity)
	suite.Empty(got.NextShow.VenueState)
	suite.NotEmpty(got.NextShow.EventDate)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_ExcludesCancelledAndUnapproved() {
	label := suite.createTestLabel("Exclusions Label")
	venue := suite.createRosterVenue("Exclusions Room", "Honolulu", "HI")
	band := suite.createRosterArtist("Band", label.ID)
	onlyRefused := suite.createRosterArtist("Only Refused", label.ID)

	cancelled := suite.createRosterShow(band.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)
	suite.Require().NoError(suite.db.Model(cancelled).Update("is_cancelled", true).Error)
	suite.createRosterShow(band.ID, venue.ID, suite.rosterEvening(2), catalogm.ShowStatusPending)
	suite.createRosterShow(band.ID, venue.ID, suite.rosterEvening(3), catalogm.ShowStatusRejected)
	suite.createRosterShow(band.ID, venue.ID, suite.rosterEvening(4), catalogm.ShowStatusPrivate)
	real := suite.createRosterShow(band.ID, venue.ID, suite.rosterEvening(6), catalogm.ShowStatusApproved)

	refused := suite.createRosterShow(onlyRefused.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)
	suite.Require().NoError(suite.db.Model(refused).Update("is_cancelled", true).Error)
	suite.createRosterShow(onlyRefused.ID, venue.ID, suite.rosterEvening(2), catalogm.ShowStatusPending)

	page, _, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 10, 0)
	suite.Require().NoError(err)

	got := suite.rosterArtist(page, "Band")
	suite.Equal(1, got.UpcomingShowCount)
	suite.Require().NotNil(got.NextShow)
	suite.Equal(real.ID, got.NextShow.ID, "a cancelled show is never the next one, even when nearest")

	none := suite.rosterArtist(page, "Only Refused")
	suite.Equal(0, none.UpcomingShowCount)
	suite.Nil(none.NextShow)
	suite.Equal([]string{"Band", "Only Refused"}, rosterNames(page),
		"an artist with only cancelled or unapproved shows sorts with the quiet ones")
}

// smallHoursZone returns a fixed-offset zone in which it is now between 03:00
// and 04:00. In those hours the midnight bound and the night bound
// (shared.VenueLocalNightDateCondition, which holds the previous date until
// shared.NightStartHour) disagree about last night's shows, so a test pinned in
// such a zone tells the two apart on every run, and the start of the local day
// is hours in the past.
func (suite *LabelServiceIntegrationTestSuite) smallHoursZone(now time.Time) (string, *time.Location) {
	offset := 3 - now.UTC().Hour() // hours east of UTC
	if offset < -12 {
		offset += 24
	}
	var name string
	switch {
	case offset > 0:
		name = fmt.Sprintf("Etc/GMT-%d", offset) // POSIX sign: GMT-N is N hours east
	case offset < 0:
		name = fmt.Sprintf("Etc/GMT+%d", -offset)
	default:
		name = "Etc/GMT"
	}
	loc, err := time.LoadLocation(name)
	suite.Require().NoError(err)
	return name, loc
}

// The boundary is the venue's calendar day from midnight: a show that started
// just after local midnight is still upcoming though its instant has passed,
// and one late yesterday evening is past though it is under a day old and the
// night it belongs to has not ended.
func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_UpcomingIsTheVenueLocalDay() {
	label := suite.createTestLabel("Boundary Label")
	zone, loc := suite.smallHoursZone(time.Now())
	slug := fmt.Sprintf("boundary-room-%d", time.Now().UnixNano())
	venue := &catalogm.Venue{Name: "Boundary Room", Slug: &slug, City: "Anywhere", State: "XX", Timezone: &zone}
	suite.Require().NoError(suite.db.Create(venue).Error)
	band := suite.createRosterArtist("Band", label.ID)

	now := time.Now().In(loc)
	localMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	suite.Require().GreaterOrEqual(now.Hour(), 3, "fixture zone must put now in the small hours")
	suite.Require().Less(now.Hour(), shared.NightStartHour, "fixture zone must put now before the night ends")

	today := suite.createRosterShow(band.ID, venue.ID, localMidnight.Add(30*time.Second), catalogm.ShowStatusApproved)
	suite.createRosterShow(band.ID, venue.ID, localMidnight.Add(-30*time.Minute), catalogm.ShowStatusApproved)

	page, _, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 10, 0)
	suite.Require().NoError(err)
	got := suite.rosterArtist(page, "Band")
	suite.Equal(1, got.UpcomingShowCount,
		"just after midnight counts; late last night does not, under the night bound or an instant bound alike")
	suite.Require().NotNil(got.NextShow)
	suite.Equal(today.ID, got.NextShow.ID)
	suite.Equal(localMidnight.Format("2006-01-02"), got.NextShow.EventDate,
		"the date printed is the venue-local day the filter selected on")
}

// The roster is artist_labels alone: an artist with a release on the label but
// no roster row stays off it, and another label's artist never appears.
func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_RosterIsArtistLabelsOnly() {
	label := suite.createTestLabel("Scope Label")
	elsewhere := suite.createTestLabel("Elsewhere Label")
	venue := suite.createRosterVenue("Scope Room", "Honolulu", "HI")

	suite.createRosterArtist("Signed", label.ID)
	other := suite.createRosterArtist("Other Label Act", elsewhere.ID)
	suite.createRosterShow(other.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)

	releaseOnly := suite.createTestArtistForLabel("Release Only")
	release := suite.createTestReleaseForLabel("release-only-record")
	suite.Require().NoError(suite.db.Exec(
		"INSERT INTO artist_releases (artist_id, release_id) VALUES (?, ?)", releaseOnly.ID, release.ID).Error)
	suite.Require().NoError(suite.db.Exec(
		"INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", release.ID, label.ID).Error)
	suite.createRosterShow(releaseOnly.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)

	page, total, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 10, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Equal([]string{"Signed"}, rosterNames(page))
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_LabelNotFound() {
	page, total, err := suite.labelService.GetLabelRosterPage(99999, contracts.LabelRosterSortSoonest, 10, 0)
	suite.Require().Error(err)
	suite.Nil(page)
	suite.Zero(total)
	var labelErr *apperrors.LabelError
	suite.ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_RejectsBadBounds() {
	label := suite.createTestLabel("Bounds Label")
	_, _, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 0, 0)
	suite.Error(err)
	_, _, err = suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortSoonest, 10, -1)
	suite.Error(err)
}

// The unpaged read keeps its name order even when some artists have shows, and
// carries the same per-artist fields.
func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRoster_WholeRosterByNameWithFields() {
	label := suite.createTestLabel("Unpaged Label")
	venue := suite.createRosterVenue("Unpaged Room", "Honolulu", "HI")
	zed := suite.createRosterArtist("Zed Booked", label.ID)
	suite.createRosterArtist("Able Quiet", label.ID)
	show := suite.createRosterShow(zed.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)

	roster, err := suite.labelService.GetLabelRoster(label.ID)
	suite.Require().NoError(err)
	suite.Equal([]string{"Able Quiet", "Zed Booked"}, rosterNames(roster))
	suite.Equal(1, roster[1].UpcomingShowCount)
	suite.Require().NotNil(roster[1].NextShow)
	suite.Equal(show.ID, roster[1].NextShow.ID)
	suite.Nil(roster[0].NextShow)
}

// One statement per batch: the number of queries a roster read issues does not
// grow with the roster or with how many of its artists have shows.
func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRoster_QueryCountIsIndependentOfRosterSize() {
	var n int
	countingDB := suite.db.Session(&gorm.Session{
		Logger: queryCounter{Interface: gormlogger.Default.LogMode(gormlogger.Silent), n: &n},
	})
	svc := &LabelService{db: countingDB}
	venue := suite.createRosterVenue("Count Room", "Honolulu", "HI")

	measure := func(labelID uint) (paged, unpaged int) {
		n = 0
		_, _, err := svc.GetLabelRosterPage(labelID, contracts.LabelRosterSortSoonest, 100, 0)
		suite.Require().NoError(err)
		paged = n
		n = 0
		_, err = svc.GetLabelRoster(labelID)
		suite.Require().NoError(err)
		return paged, n
	}

	small := suite.createTestLabel("Small Count Label")
	a := suite.createRosterArtist("Small One", small.ID)
	suite.createRosterShow(a.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)

	big := suite.createTestLabel("Big Count Label")
	for i := 0; i < 12; i++ {
		artist := suite.createRosterArtist(fmt.Sprintf("Big %02d", i), big.ID)
		suite.createRosterShow(artist.ID, venue.ID, suite.rosterEvening(1+i), catalogm.ShowStatusApproved)
		suite.createRosterShow(artist.ID, venue.ID, suite.rosterEvening(20+i), catalogm.ShowStatusApproved)
	}

	smallPaged, smallUnpaged := measure(small.ID)
	bigPaged, bigUnpaged := measure(big.ID)
	suite.Equal(3, smallPaged, "paged: label check, total, one roster statement")
	suite.Equal(2, smallUnpaged, "unpaged: label check, one roster statement")
	suite.Equal(smallPaged, bigPaged)
	suite.Equal(smallUnpaged, bigUnpaged)
}

func (suite *LabelServiceIntegrationTestSuite) setBandcampEmbed(artistID uint, url string) {
	suite.Require().NoError(suite.db.Exec(
		"UPDATE artists SET bandcamp_embed_url = ? WHERE id = ?", url, artistID).Error)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelPlayerArtist_SoonestBookedArtistWithAnEmbed() {
	label := suite.createTestLabel("Player Label")
	venue := suite.createRosterVenue("Player Room", "Honolulu", "HI")

	// Soonest of all, but nothing stored: skipped.
	bare := suite.createRosterArtist("Able Bare", label.ID)
	suite.createRosterShow(bare.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)
	// Next soonest, but the stored URL is not a page the resolver attempts.
	refused := suite.createRosterArtist("Baker Refused", label.ID)
	suite.setBandcampEmbed(refused.ID, "http://baker.bandcamp.com/album/x")
	suite.createRosterShow(refused.ID, venue.ID, suite.rosterEvening(2), catalogm.ShowStatusApproved)
	// Blank after trimming counts as nothing stored.
	blank := suite.createRosterArtist("Cole Blank", label.ID)
	suite.setBandcampEmbed(blank.ID, "   ")
	suite.createRosterShow(blank.ID, venue.ID, suite.rosterEvening(3), catalogm.ShowStatusApproved)
	booked := suite.createRosterArtist("Zed Booked", label.ID)
	suite.setBandcampEmbed(booked.ID, "https://zed.bandcamp.com/album/first")
	suite.createRosterShow(booked.ID, venue.ID, suite.rosterEvening(5), catalogm.ShowStatusApproved)
	later := suite.createRosterArtist("Yan Later", label.ID)
	suite.setBandcampEmbed(later.ID, "https://yan.bandcamp.com/album/second")
	suite.createRosterShow(later.ID, venue.ID, suite.rosterEvening(9), catalogm.ShowStatusApproved)
	// First by name, but unbooked: a booked artist wins over it.
	quiet := suite.createRosterArtist("Aaron Quiet", label.ID)
	suite.setBandcampEmbed(quiet.ID, "https://aaron.bandcamp.com/album/third")

	player, err := suite.labelService.GetLabelPlayerArtist(label.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(player)
	suite.Equal(booked.ID, player.ID)
	suite.Equal("Zed Booked", player.Name)
	suite.Equal(shared.DerefOrEmpty(booked.Slug), player.Slug)
	suite.Equal("https://zed.bandcamp.com/album/first", player.BandcampEmbedURL)
	suite.Require().NotNil(player.NextShow)
	suite.Equal(suite.rosterEvening(5).Format("2006-01-02"), player.NextShow.EventDate)
	suite.Equal("Player Room", player.NextShow.VenueName)
	suite.Equal("Honolulu", player.NextShow.VenueCity)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelPlayerArtist_UnbookedFallbackIsFirstByName() {
	label := suite.createTestLabel("Quiet Player Label")
	venue := suite.createRosterVenue("Quiet Room", "Honolulu", "HI")

	// Booked, but nothing stored.
	bare := suite.createRosterArtist("Able Bare", label.ID)
	suite.createRosterShow(bare.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)
	// A past show is not an upcoming one.
	past := suite.createRosterArtist("Mona Past", label.ID)
	suite.setBandcampEmbed(past.ID, "https://mona.bandcamp.com/album/old")
	suite.createRosterShow(past.ID, venue.ID, suite.rosterEvening(-10), catalogm.ShowStatusApproved)
	first := suite.createRosterArtist("Bea First", label.ID)
	suite.setBandcampEmbed(first.ID, "https://bea.bandcamp.com/track/one")

	player, err := suite.labelService.GetLabelPlayerArtist(label.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(player)
	suite.Equal("Bea First", player.Name)
	suite.Nil(player.NextShow, "an unbooked pick carries no show to name")
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelPlayerArtist_NoneWhenNoRosterArtistHasOne() {
	label := suite.createTestLabel("Silent Label")
	suite.createRosterArtist("Able Bare", label.ID)
	refused := suite.createRosterArtist("Baker Refused", label.ID)
	suite.setBandcampEmbed(refused.ID, "https://example.com/album/x")
	// An artist off the roster does not lend the label its player.
	offRoster := suite.createTestArtistForLabel("Off Roster")
	suite.setBandcampEmbed(offRoster.ID, "https://off.bandcamp.com/album/x")

	player, err := suite.labelService.GetLabelPlayerArtist(label.ID)
	suite.Require().NoError(err)
	suite.Nil(player)

	player, err = suite.labelService.GetLabelPlayerArtist(999999)
	suite.Require().NoError(err)
	suite.Nil(player, "an unknown label has no roster to pick from")
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelPlayerArtist_ReadsPastRefusedCandidates() {
	label := suite.createTestLabel("Crowded Label")
	// More refused URLs than the candidate window ahead of the good one would
	// silence the player; fewer must not.
	for i := 0; i < labelPlayerCandidates-1; i++ {
		artist := suite.createRosterArtist(fmt.Sprintf("A%02d Refused", i), label.ID)
		suite.setBandcampEmbed(artist.ID, "https://example.com/album/x")
	}
	good := suite.createRosterArtist("Zed Good", label.ID)
	suite.setBandcampEmbed(good.ID, "https://zed.bandcamp.com/album/x")

	player, err := suite.labelService.GetLabelPlayerArtist(label.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(player)
	suite.Equal(good.ID, player.ID)
}
