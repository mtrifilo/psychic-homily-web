package catalog

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// The labels list's upcoming figures and the near counts, run as part of
// LabelServiceIntegrationTestSuite and held to the label page's own shows read.

// listUpcoming reads label rows with their upcoming figures, by label id.
func (suite *LabelServiceIntegrationTestSuite) listUpcoming(page contracts.LabelListPage) map[uint]*contracts.LabelListResponse {
	page.IncludeUpcoming = true
	rows, _, err := suite.labelService.ListLabels(map[string]interface{}{}, page)
	suite.Require().NoError(err)
	out := map[uint]*contracts.LabelListResponse{}
	for _, row := range rows {
		suite.Require().NotNil(row.UpcomingShowCount, row.Name)
		suite.Require().NotNil(row.Artists, row.Name)
		out[row.ID] = row
	}
	return out
}

func listArtistNames(row *contracts.LabelListResponse) []string {
	names := make([]string, len(row.Artists))
	for i, a := range row.Artists {
		names[i] = a.Name
	}
	return names
}

// bill adds an artist to a show that already has one.
func (suite *LabelServiceIntegrationTestSuite) bill(show *catalogm.Show, artist *catalogm.Artist) {
	suite.Require().NoError(suite.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: artist.ID, Position: 1}).Error)
}

func (suite *LabelServiceIntegrationTestSuite) placeShow(show *catalogm.Show, city, state string) {
	suite.Require().NoError(suite.db.Model(show).Updates(map[string]any{"city": city, "state": state}).Error)
}

func (suite *LabelServiceIntegrationTestSuite) TestUpcomingCounts_AgreeWithTheLabelShowsRead() {
	busy := suite.createTestLabel("Busy")
	sibling := suite.createTestLabel("Sibling")
	pastOnly := suite.createTestLabel("Past Only")
	empty := suite.createTestLabel("Empty")
	credited := suite.createTestLabel("Credited Only")
	venue := suite.createRosterVenue("Agree Room", "Honolulu", "HI")

	one := suite.createRosterArtist("One", busy.ID)
	two := suite.createRosterArtist("Two", busy.ID)
	suite.Require().NoError(suite.db.Exec(
		"INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", two.ID, sibling.ID).Error)
	old := suite.createRosterArtist("Old", pastOnly.ID)
	stranger := suite.createTestArtistForLabel("Stranger")
	release := &catalogm.Release{Title: "Credited"}
	suite.Require().NoError(suite.db.Create(release).Error)
	suite.Require().NoError(suite.db.Create(&catalogm.ArtistRelease{ArtistID: stranger.ID, ReleaseID: release.ID, Role: "main"}).Error)
	suite.Require().NoError(suite.db.Create(&catalogm.ReleaseLabel{ReleaseID: release.ID, LabelID: credited.ID}).Error)

	approved := catalogm.ShowStatusApproved
	both := suite.createRosterShow(one.ID, venue.ID, suite.rosterEvening(3), approved)
	suite.bill(both, two)
	suite.placeShow(both, "Phoenix", "AZ")
	// Already past as an instant, still today at the venue.
	today := suite.createRosterShow(one.ID, venue.ID, suite.rosterLocalMidnight(0), approved)
	suite.placeShow(today, "Mesa", "AZ")
	otherState := suite.createRosterShow(two.ID, venue.ID, suite.rosterEvening(5), approved)
	suite.placeShow(otherState, "Phoenix", "NY")
	suite.createRosterShow(one.ID, venue.ID, suite.rosterEvening(6), approved)

	for i, status := range []catalogm.ShowStatus{
		catalogm.ShowStatusPending, catalogm.ShowStatusRejected, catalogm.ShowStatusPrivate,
	} {
		suite.placeShow(suite.createRosterShow(one.ID, venue.ID, suite.rosterEvening(7+i), status), "Phoenix", "AZ")
	}
	cancelled := suite.createRosterShow(two.ID, venue.ID, suite.rosterEvening(2), approved)
	suite.placeShow(cancelled, "Phoenix", "AZ")
	suite.Require().NoError(suite.db.Model(cancelled).Update("is_cancelled", true).Error)
	suite.placeShow(suite.createRosterShow(old.ID, venue.ID, suite.rosterLocalMidnight(0).Add(-1), approved), "Phoenix", "AZ")
	suite.placeShow(suite.createRosterShow(stranger.ID, venue.ID, suite.rosterEvening(2), approved), "Phoenix", "AZ")

	labels := []uint{busy.ID, sibling.ID, pastOnly.ID, empty.ID, credited.ID}
	cities := []contracts.CityStateFilter{{City: "Phoenix", State: "AZ"}, {City: "Mesa", State: "AZ"}}
	list := suite.listUpcoming(contracts.LabelListPage{})
	near, err := suite.labelService.GetLabelNearShowCounts(append([]uint{busy.ID + 1000}, labels...), cities)
	suite.Require().NoError(err)
	nearByID := map[uint]int64{}
	for _, n := range near {
		nearByID[n.LabelID] = n.ShowCount
	}

	want := map[uint][2]int64{busy.ID: {4, 2}, sibling.ID: {2, 1}, pastOnly.ID: {0, 0}, empty.ID: {0, 0}, credited.ID: {0, 0}}
	showService := NewShowService(suite.db)
	for _, id := range labels {
		page, err := showService.GetLabelUpcomingShows(id, contracts.LabelUpcomingShowsQuery{NearCities: cities})
		suite.Require().NoError(err)
		name := list[id].Name
		suite.Equal(want[id], [2]int64{page.TotalShows, page.Near.Total}, "%s: the shows read", name)
		suite.EqualValues(page.TotalShows, *list[id].UpcomingShowCount, "%s: the list's count", name)
		suite.Equal(page.Near.Total, nearByID[id], "%s: the near count", name)
	}
	suite.Equal([]contracts.LabelNearShowCount{{LabelID: busy.ID, ShowCount: 2}, {LabelID: sibling.ID, ShowCount: 1}}, near,
		"by label id, without the labels that have no near show or do not exist")
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelNearShowCounts_NothingAsked() {
	label := suite.createTestLabel("Near Nothing")
	venue := suite.createRosterVenue("Near Room", "Honolulu", "HI")
	artist := suite.createRosterArtist("Near Band", label.ID)
	suite.placeShow(suite.createRosterShow(artist.ID, venue.ID, suite.rosterEvening(3), catalogm.ShowStatusApproved), "Phoenix", "AZ")

	noCities, err := suite.labelService.GetLabelNearShowCounts([]uint{label.ID}, nil)
	suite.Require().NoError(err)
	suite.Equal([]contracts.LabelNearShowCount{}, noCities, "no cities is no near shows, not every show")
	noLabels, err := suite.labelService.GetLabelNearShowCounts(nil, []contracts.CityStateFilter{{City: "Phoenix", State: "AZ"}})
	suite.Require().NoError(err)
	suite.Equal([]contracts.LabelNearShowCount{}, noLabels)
	elsewhere, err := suite.labelService.GetLabelNearShowCounts([]uint{label.ID}, []contracts.CityStateFilter{{City: "Tucson", State: "AZ"}})
	suite.Require().NoError(err)
	suite.Equal([]contracts.LabelNearShowCount{}, elsewhere)
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_UpcomingArtists() {
	venue := suite.createRosterVenue("Artists Room", "Honolulu", "HI")
	approved := catalogm.ShowStatusApproved

	busy := suite.createTestLabel("Busy")
	suite.createRosterArtist("Aaa Quiet", busy.ID)
	last := suite.createRosterArtist("Bbb Last", busy.ID)
	tieB := suite.createRosterArtist("Tie Bravo", busy.ID)
	tieA := suite.createRosterArtist("Tie Alpha", busy.ID)
	first := suite.createRosterArtist("Zzz First", busy.ID)
	suite.createRosterShow(last.ID, venue.ID, suite.rosterEvening(9), approved)
	suite.bill(suite.createRosterShow(tieB.ID, venue.ID, suite.rosterEvening(5), approved), tieA)
	suite.createRosterShow(first.ID, venue.ID, suite.rosterEvening(1), approved)
	suite.createRosterShow(first.ID, venue.ID, suite.rosterEvening(2), approved)

	oneBooked := suite.createTestLabel("One Booked")
	suite.createRosterArtist("Aaa Idle", oneBooked.ID)
	booked := suite.createRosterArtist("Booked", oneBooked.ID)
	suite.createRosterShow(booked.ID, venue.ID, suite.rosterEvening(4), approved)

	quiet := suite.createTestLabel("Quiet")
	for _, name := range []string{"Delta", "Alpha", "Charlie", "Bravo"} {
		suite.createRosterArtist(name, quiet.ID)
	}
	pastArtist := suite.createRosterArtist("Echo Past", quiet.ID)
	suite.createRosterShow(pastArtist.ID, venue.ID, suite.rosterEvening(-9), approved)
	empty := suite.createTestLabel("Empty")

	rows := suite.listUpcoming(contracts.LabelListPage{})
	suite.Equal([]string{"Zzz First", "Tie Alpha", "Tie Bravo"}, listArtistNames(rows[busy.ID]),
		"soonest first, an artist with two shows once, at most three")
	suite.Equal([]string{"Booked"}, listArtistNames(rows[oneBooked.ID]), "only the playing artists when there are any")
	suite.Equal([]string{"Alpha", "Bravo", "Charlie"}, listArtistNames(rows[quiet.ID]), "the first by name when nobody plays")
	suite.Zero(*rows[quiet.ID].UpcomingShowCount)
	suite.Equal([]contracts.LabelListArtist{}, rows[empty.ID].Artists)
	suite.Equal(booked.ID, rows[oneBooked.ID].Artists[0].ID)

	head, _, err := suite.labelService.GetLabelRosterPage(busy.ID, contracts.LabelRosterSortSoonest, 3, 0)
	suite.Require().NoError(err)
	suite.Equal(rosterNames(head), listArtistNames(rows[busy.ID]), "the head of the label page's roster")
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_UpcomingIsOptIn() {
	label := suite.createTestLabel("Opt In")
	suite.createRosterArtist("Opt Band", label.ID)

	for _, sort := range []contracts.LabelListSort{"", contracts.LabelListSortName, contracts.LabelListSortUpcoming} {
		rows, _, err := suite.labelService.ListLabels(map[string]interface{}{}, contracts.LabelListPage{Sort: sort})
		suite.Require().NoError(err)
		suite.Nil(rows[0].UpcomingShowCount, "sort %q", sort)
		suite.Nil(rows[0].Artists, "sort %q", sort)
	}
	_, _, err := suite.labelService.ListLabels(map[string]interface{}{}, contracts.LabelListPage{Sort: "bogus"})
	suite.Error(err)
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_SortUpcomingIsTotalAcrossPages() {
	venue := suite.createRosterVenue("Sort Room", "Honolulu", "HI")
	label := func(name string, shows int) uint {
		l := suite.createTestLabel(name)
		artist := suite.createRosterArtist(fmt.Sprintf("Band of %d", l.ID), l.ID)
		for i := 0; i < shows; i++ {
			suite.createRosterShow(artist.ID, venue.ID, suite.rosterEvening(i+1), catalogm.ShowStatusApproved)
		}
		return l.ID
	}
	quietB, tieB, most := label("Bravo Quiet", 0), label("Tie Bravo", 1), label("Most", 3)
	quietA, tieA := label("Alpha Quiet", 0), label("Tie Alpha", 1)
	sameOne, sameTwo := label("Same", 1), label("Same", 1)

	ids := func(page contracts.LabelListPage) []uint {
		rows, total, err := suite.labelService.ListLabels(map[string]interface{}{}, page)
		suite.Require().NoError(err)
		suite.EqualValues(7, total)
		out := []uint{}
		for _, row := range rows {
			out = append(out, row.ID)
		}
		return out
	}
	walk := func(sort contracts.LabelListSort) []uint {
		out := []uint{}
		for offset := 0; offset < 8; offset += 2 {
			out = append(out, ids(contracts.LabelListPage{Sort: sort, IncludeUpcoming: true, Limit: 2, Offset: offset})...)
		}
		return out
	}

	byUpcoming := []uint{most, sameOne, sameTwo, tieA, tieB, quietA, quietB}
	suite.Equal(byUpcoming, ids(contracts.LabelListPage{Sort: contracts.LabelListSortUpcoming}))
	suite.Equal(byUpcoming, walk(contracts.LabelListSortUpcoming))

	byName := []uint{quietA, quietB, most, sameOne, sameTwo, tieA, tieB}
	suite.Equal(byName, ids(contracts.LabelListPage{}), "the default order")
	suite.Equal(byName, walk(contracts.LabelListSortName))

	filtered, total, err := suite.labelService.ListLabels(
		map[string]interface{}{"status": "active", "city": "Nowhere"},
		contracts.LabelListPage{Sort: contracts.LabelListSortUpcoming, IncludeUpcoming: true})
	suite.Require().NoError(err)
	suite.Empty(filtered)
	suite.Zero(total)
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_UpcomingStatementsDoNotGrowWithRows() {
	venue := suite.createRosterVenue("Count Room", "Honolulu", "HI")
	add := func(n int) {
		for i := 0; i < n; i++ {
			l := suite.createTestLabel(fmt.Sprintf("Label %d of %d", i, n))
			artist := suite.createRosterArtist(fmt.Sprintf("Band %d of %d", i, n), l.ID)
			suite.createRosterShow(artist.ID, venue.ID, suite.rosterEvening(i+1), catalogm.ShowStatusApproved)
		}
	}
	count := func(page contracts.LabelListPage) int {
		counter := &statementCounter{Interface: gormlogger.Discard}
		svc := NewLabelService(suite.db.Session(&gorm.Session{Logger: counter}))
		_, _, err := svc.ListLabels(map[string]interface{}{}, page)
		suite.Require().NoError(err)
		return counter.count
	}
	full := contracts.LabelListPage{Sort: contracts.LabelListSortUpcoming, IncludeUpcoming: true}

	add(1)
	small := count(full)
	add(12)
	suite.Equal(small, count(full), "statements for 1 label and for 13 must match")
	suite.Equal(count(contracts.LabelListPage{})+1, small, "the figures cost one statement")
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_SortUpcomingPagesAFilteredList() {
	venue := suite.createRosterVenue("Filter Room", "Honolulu", "HI")
	editor := suite.createTestEditor()
	tag := &catalogm.Tag{Name: "filter-noise", Slug: "filter-noise", Category: catalogm.TagCategoryGenre}
	suite.Require().NoError(suite.db.Create(tag).Error)
	defer func() {
		suite.NoError(suite.db.Exec("DELETE FROM entity_tags WHERE tag_id = ?", tag.ID).Error)
		suite.NoError(suite.db.Exec("DELETE FROM tags WHERE id = ?", tag.ID).Error)
	}()

	label := func(name, city string, tagged bool, shows int) uint {
		l, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: name, City: &city})
		suite.Require().NoError(err)
		artist := suite.createRosterArtist(name+" Band", l.ID)
		for i := 0; i < shows; i++ {
			suite.createRosterShow(artist.ID, venue.ID, suite.rosterEvening(i+1), catalogm.ShowStatusApproved)
		}
		if tagged {
			suite.Require().NoError(suite.db.Create(&catalogm.EntityTag{
				TagID: tag.ID, EntityType: catalogm.TagEntityLabel, EntityID: l.ID, AddedByUserID: &editor,
			}).Error)
		}
		return l.ID
	}
	quiet := label("Alpha", "Chicago", true, 0)
	one := label("Bravo", "Chicago", true, 1)
	three := label("Charlie", "Chicago", true, 3)
	label("Untagged", "Chicago", false, 4)
	label("Elsewhere", "Seattle", true, 5)

	filters := map[string]interface{}{"city": "Chicago", "tag_filter": TagFilter{TagSlugs: []string{tag.Slug}}}
	ids, counts := []uint{}, []int{}
	for offset := 0; offset < 4; offset++ {
		rows, total, err := suite.labelService.ListLabels(filters, contracts.LabelListPage{
			Sort: contracts.LabelListSortUpcoming, IncludeUpcoming: true, Limit: 1, Offset: offset,
		})
		suite.Require().NoError(err)
		suite.EqualValues(3, total, "offset %d", offset)
		for _, row := range rows {
			ids = append(ids, row.ID)
			counts = append(counts, *row.UpcomingShowCount)
		}
	}
	suite.Equal([]uint{three, one, quiet}, ids)
	suite.Equal([]int{3, 1, 0}, counts)
}

// afterStatement runs do once, right after the first statement containing match.
type afterStatement struct {
	gormlogger.Interface
	match string
	do    func()
	ran   bool
}

func (a *afterStatement) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	if query, _ := fc(); !a.ran && strings.Contains(query, a.match) {
		a.ran = true
		a.do()
	}
}

// A show approved between the statement that orders the labels and the one that
// counts their shows must not print a count that contradicts the row's place.
func (suite *LabelServiceIntegrationTestSuite) TestListLabels_SortUpcomingReadsOneSnapshot() {
	venue := suite.createRosterVenue("Snapshot Room", "Honolulu", "HI")
	leader, chaser := suite.createTestLabel("Leader"), suite.createTestLabel("Chaser")
	leading, chasing := suite.createRosterArtist("Leading", leader.ID), suite.createRosterArtist("Chasing", chaser.ID)
	suite.createRosterShow(leading.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)

	hook := &afterStatement{Interface: gormlogger.Discard, match: "ORDER BY COALESCE(upcoming.show_count", do: func() {
		// suite.db takes another connection from the pool, so these commit while
		// the read is open.
		for day := 2; day < 5; day++ {
			suite.createRosterShow(chasing.ID, venue.ID, suite.rosterEvening(day), catalogm.ShowStatusApproved)
		}
	}}
	svc := NewLabelService(suite.db.Session(&gorm.Session{Logger: hook}))
	rows, _, err := svc.ListLabels(map[string]interface{}{}, contracts.LabelListPage{
		Sort: contracts.LabelListSortUpcoming, IncludeUpcoming: true,
	})
	suite.Require().NoError(err)
	suite.Require().True(hook.ran, "the shows were added mid-read")
	suite.Require().Len(rows, 2)
	suite.Equal([]uint{leader.ID, chaser.ID}, []uint{rows[0].ID, rows[1].ID})
	suite.Equal([]int{1, 0}, []int{*rows[0].UpcomingShowCount, *rows[1].UpcomingShowCount})
}
