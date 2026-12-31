package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/utils"
)

// Shows whose bill holds text-only names, or nobody: what a save accepts, what
// it refuses, and where such a show is listed.
type ShowTextActsTestSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	shows  *ShowService
	venues *VenueService
}

func TestShowTextActsTestSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(ShowTextActsTestSuite))
}

func (s *ShowTextActsTestSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	s.shows = NewShowService(s.db)
	s.venues = NewVenueService(s.db)
}

func (s *ShowTextActsTestSuite) TearDownSuite() { s.testDB.Cleanup() }

func (s *ShowTextActsTestSuite) TearDownTest() {
	s.Require().NoError(s.db.Exec(
		"TRUNCATE user_bookmarks, shows, artists, venues, tags, users RESTART IDENTITY CASCADE").Error)
}

const textActsRoom = "Text Acts Room"

// party is a create marked as a party night, with a title and no artist, at
// 21:00 in Phoenix.
func (s *ShowTextActsTestSuite) party(title string, acts ...contracts.CreateShowTextAct) *contracts.CreateShowRequest {
	return &contracts.CreateShowRequest{
		Title: title, EventDate: s.phoenix(2027, 3, 6, 21), City: "Phoenix", State: "AZ",
		Venues:           []contracts.CreateShowVenue{{Name: textActsRoom, City: "Phoenix", State: "AZ"}},
		TextActs:         acts,
		IsPartyNight:     true,
		SubmitterIsAdmin: true, AllowFarFutureDate: true,
	}
}

func (s *ShowTextActsTestSuite) phoenix(year int, month time.Month, day, hour int) time.Time {
	loc, err := time.LoadLocation("America/Phoenix")
	s.Require().NoError(err)
	return time.Date(year, month, day, hour, 0, 0, 0, loc)
}

func (s *ShowTextActsTestSuite) create(req *contracts.CreateShowRequest) *contracts.ShowResponse {
	resp, err := s.shows.CreateShow(req)
	s.Require().NoError(err)
	return resp
}

func (s *ShowTextActsTestSuite) count(table string) int64 {
	var n int64
	s.Require().NoError(s.db.Table(table).Count(&n).Error)
	return n
}

func textAct(name, kind string, position int) contracts.CreateShowTextAct {
	return contracts.CreateShowTextAct{Name: name, Kind: kind, Position: &position}
}

func billedText(name, kind string, position int) contracts.ShowTextActResponse {
	act := contracts.ShowTextActResponse{Name: name, Position: position}
	if kind != "" {
		act.Kind = &kind
	}
	return act
}

// resolvedBill leaves out the stated places, for a test about where each act
// lands on the bill.
func resolvedBill(acts []contracts.ShowTextActResponse) []contracts.ShowTextActResponse {
	bill := slices.Clone(acts)
	for i := range bill {
		bill[i].StatedPosition = nil
	}
	return bill
}

// ── Create and read ─────────────────────────────────────────────────────────

func (s *ShowTextActsTestSuite) TestCreate_TitleAndNoArtist() {
	req := s.party("Emo Night")
	req.NightKind = "  dance party "
	created := s.create(req)

	read, err := s.shows.GetShow(created.ID)
	s.Require().NoError(err)
	for name, resp := range map[string]*contracts.ShowResponse{"created": created, "read": read} {
		s.Equal("Emo Night", resp.Title, name)
		s.Require().NotNil(resp.NightKind, name)
		s.Equal("dance party", *resp.NightKind, name)
		s.True(resp.IsPartyNight, name)
		body, err := json.Marshal(resp)
		s.Require().NoError(err)
		s.Contains(string(body), `"artists":[]`, name)
		s.Contains(string(body), `"text_acts":[]`, name)
	}
	s.Equal("emo-night-at-text-acts-room-2027-03-06", s.withoutDateOrder(created.Slug))
	s.Zero(s.count("artists"))
}

// withoutDateOrder moves a leading date of a slug to its end, so the assertion
// is about the words and not about the slug format.
func (s *ShowTextActsTestSuite) withoutDateOrder(slug string) string {
	const date = "2027-03-06"
	s.Contains(slug, date)
	if len(slug) > len(date) && slug[:len(date)] == date {
		return slug[len(date)+1:] + "-" + date
	}
	return slug
}

func (s *ShowTextActsTestSuite) TestCreate_NeitherArtistNorTitleIsRefused() {
	for name, req := range map[string]*contracts.CreateShowRequest{
		"no title":                 s.party(""),
		"blank title":              s.party("   "),
		"text-only name, no title": s.party("", textAct("DJ Example", "", 0)),
	} {
		_, err := s.shows.CreateShow(req)
		refusal, ok := apperrors.AsShowArtistOrTitleRequired(err)
		s.Require().True(ok, "%s: got %v", name, err)
		s.Equal("Add an artist or a show title.", refusal.Message, name)
	}
	s.Zero(s.count("shows"))
}

func (s *ShowTextActsTestSuite) TestCreate_TextNamesRoundTripInOrder() {
	req := s.party("Mixed Bill",
		contracts.CreateShowTextAct{Name: "Closing DJ", Kind: "DJ set"},
		textAct("  Go-Go Dancers ", " go-go ", 2),
		textAct("Opening DJ", "", 0),
	)
	req.Artists = []contracts.CreateShowArtist{{Name: "Band A"}, {Name: "Band B"}}
	want := []contracts.ShowTextActResponse{
		billedText("Opening DJ", "", 0),
		billedText("Go-Go Dancers", "go-go", 2),
		billedText("Closing DJ", "DJ set", 4),
	}

	created := s.create(req)
	s.Equal(want, resolvedBill(created.TextActs))

	read, err := s.shows.GetShow(created.ID)
	s.Require().NoError(err)
	s.Equal(want, resolvedBill(read.TextActs))
	s.Equal(0, *read.TextActs[0].StatedPosition)
	s.Equal(2, *read.TextActs[1].StatedPosition)
	s.Nil(read.TextActs[2].StatedPosition, "nobody placed the closing DJ")
	s.Equal([]int{0, 1}, []int{read.Artists[0].Position, read.Artists[1].Position},
		"an artist's position still counts artists only")

	onVenue, _, err := s.venues.GetShowsForVenue(created.Venues[0].ID, "", contracts.VenueShowsQuery{TimeFilter: "all", Limit: 10})
	s.Require().NoError(err)
	s.Require().Len(onVenue, 1)
	s.Equal(want, resolvedBill(onVenue[0].TextActs))

	s.EqualValues(2, s.count("artists"), "a text-only name creates no artist")
}

func (s *ShowTextActsTestSuite) TestCreate_AnArtistIsNotAlsoATextName() {
	req := s.party("", textAct("band a", "", 0), textAct("DJ Example", "DJ set", 1))
	req.Artists = []contracts.CreateShowArtist{{Name: "Band A"}}
	created := s.create(req)
	read, err := s.shows.GetShow(created.ID)
	s.Require().NoError(err)

	want := []contracts.ShowTextActResponse{billedText("DJ Example", "DJ set", 1)}
	s.Equal(want, resolvedBill(created.TextActs))
	s.Equal(want, resolvedBill(read.TextActs))
}

// A title has no length limit, and the slug column does.
func (s *ShowTextActsTestSuite) TestCreate_LongTitleFitsTheSlug() {
	created := s.create(s.party(strings.Repeat("Very Long Party Name ", 20)))
	s.Contains(created.Slug, "very-long-party-name")
	s.Less(len(created.Slug), 200)
}

func (s *ShowTextActsTestSuite) TestCreate_RefusesABadTextAct() {
	negative := -1
	for name, act := range map[string]contracts.CreateShowTextAct{
		"blank name":        {Name: "  "},
		"negative position": {Name: "DJ", Position: &negative},
		"billed twice":      {Name: "dj example"},
	} {
		_, err := s.shows.CreateShow(s.party("Bad Bill", contracts.CreateShowTextAct{Name: "DJ Example"}, act))
		s.Error(err, name)
	}
	s.Zero(s.count("shows"))
}

func TestPlaceShowTextActs(t *testing.T) {
	// Exercised through the service above; these are the clamps.
	for name, tc := range map[string]struct {
		positions   []int
		artistCount int
		want        []int
	}{
		"inside the bill":        {[]int{0, 2}, 3, []int{0, 2}},
		"past the end":           {[]int{9, 9}, 2, []int{2, 3}},
		"one place twice":        {[]int{1, 1}, 3, []int{1, 2}},
		"bill shrank under them": {[]int{4, 5}, 0, []int{0, 1}},
	} {
		acts := make([]catalogm.ShowTextAct, len(tc.positions))
		for i, p := range tc.positions {
			acts[i].Position = p
		}
		for i, act := range shared.PlaceShowTextActs(acts, tc.artistCount) {
			if act.Position != tc.want[i] {
				t.Errorf("%s: act %d at %d, want %d", name, i, act.Position, tc.want[i])
			}
		}
	}
}

// ── Duplicates ──────────────────────────────────────────────────────────────

func (s *ShowTextActsTestSuite) TestDuplicate_SameVenueNightAndTitle() {
	existing := s.create(s.party("Emo Night"))

	again := s.party(" EMO night ")
	// 01:00 UTC the next day is still the same evening in Phoenix.
	again.EventDate = s.phoenix(2027, 3, 6, 18)
	_, err := s.shows.CreateShow(again)
	dup, ok := apperrors.AsShowDuplicate(err)
	s.Require().True(ok, "got %v", err)
	s.Equal(existing.ID, dup.ShowID)

	nextNight := s.party("Emo Night")
	nextNight.EventDate = s.phoenix(2027, 3, 7, 1)
	s.create(nextNight)
	otherTitle := s.create(s.party("Goth Night"))
	otherRoom := s.party("Emo Night")
	otherRoom.Venues[0].Name = "Another Room"
	s.create(otherRoom)
	withArtist := s.party("Emo Night")
	withArtist.Artists = []contracts.CreateShowArtist{{Name: "Band A"}}
	s.create(withArtist)

	// A rename onto a listed night is refused; saving a show as it is, is not.
	_, _, err = s.shows.UpdateShowWithRelations(otherTitle.ID, &contracts.UpdateShowRequest{Title: strPtr("emo night")}, nil, nil, deleteAsAdmin())
	_, ok = apperrors.AsShowDuplicate(err)
	s.True(ok, "got %v", err)
	_, _, err = s.shows.UpdateShowWithRelations(existing.ID, &contracts.UpdateShowRequest{Title: strPtr("Emo Night"), Description: strPtr("Doors at nine")}, nil, nil, deleteAsAdmin())
	s.NoError(err)

	// Neither may a move to its night, or to its room.
	for _, move := range []func(*contracts.CreateShowRequest){
		func(r *contracts.CreateShowRequest) { r.EventDate = s.phoenix(2027, 3, 9, 21) },
		func(r *contracts.CreateShowRequest) { r.Venues[0].Name = "Third Room" },
	} {
		elsewhere := s.party("Emo Night")
		move(elsewhere)
		moved := s.create(elsewhere)
		_, _, err = s.shows.UpdateShowWithRelations(moved.ID, &contracts.UpdateShowRequest{EventDate: &existing.EventDate},
			[]contracts.CreateShowVenue{{ID: &existing.Venues[0].ID}}, nil, deleteAsAdmin())
		_, ok = apperrors.AsShowDuplicate(err)
		s.True(ok, "got %v", err)
	}
}

// Saves of one night at the same moment store one show.
func (s *ShowTextActsTestSuite) TestDuplicate_ConcurrentSavesStoreOne() {
	s.create(s.party("Goth Night")) // the room exists, so the saves meet only at the show
	const savers = 6
	errs := make([]error, savers)
	var wg sync.WaitGroup
	for i := range savers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.shows.CreateShow(s.party("Emo Night"))
		}()
	}
	wg.Wait()
	stored := 0
	for _, err := range errs {
		if err == nil {
			stored++
			continue
		}
		_, ok := apperrors.AsShowDuplicate(err)
		s.True(ok, "got %v", err)
	}
	s.Equal(1, stored)
}

// ── Update ──────────────────────────────────────────────────────────────────

// A private or rejected show blocks nobody, since nobody else can see it.
// Publishing the private one is what meets the rule.
func (s *ShowTextActsTestSuite) TestDuplicate_AHiddenShowDoesNotCount() {
	hidden := s.create(s.party("Emo Night"))
	setStatus := func(status catalogm.ShowStatus) {
		s.Require().NoError(s.db.Exec("UPDATE shows SET status = ? WHERE id = ?", status, hidden.ID).Error)
	}
	setStatus(catalogm.ShowStatusRejected)
	listed := s.create(s.party("Emo Night"))

	publish := func() (*contracts.ShowResponse, error) { return s.shows.PublishShow(hidden.ID, 0, true) }
	approve := func() (*contracts.ShowResponse, error) { return s.shows.ApproveShow(hidden.ID, false) }
	for status, goPublic := range map[catalogm.ShowStatus]func() (*contracts.ShowResponse, error){
		catalogm.ShowStatusPrivate: publish, catalogm.ShowStatusRejected: approve,
	} {
		s.Require().NoError(s.db.Exec("UPDATE shows SET title = 'Emo Night' WHERE id = ?", hidden.ID).Error)
		setStatus(status)
		_, err := goPublic()
		refusal, ok := apperrors.AsShowDuplicate(err)
		s.Require().True(ok, "%s: %v", status, err)
		s.Equal(listed.ID, refusal.ShowID)

		s.Require().NoError(s.db.Exec("UPDATE shows SET title = 'Goth Night' WHERE id = ?", hidden.ID).Error)
		public, err := goPublic()
		s.Require().NoError(err)
		s.Equal(string(catalogm.ShowStatusApproved), public.Status)
	}
}

// A person's own private copy does count, so sending one form twice stores one
// show.
func (s *ShowTextActsTestSuite) TestDuplicate_OwnPrivateShowCounts() {
	users := make([]uint, 2)
	for i := range users {
		email := fmt.Sprintf("owner-%d@test.com", i)
		user := authm.User{Email: &email, IsActive: true, EmailVerified: true}
		s.Require().NoError(s.db.Create(&user).Error)
		users[i] = user.ID
	}
	private := func(user uint) error {
		req := s.party("Emo Night")
		req.SubmittedByUserID, req.IsPrivate = &user, true
		_, err := s.shows.CreateShow(req)
		return err
	}
	rejected := s.create(func() *contracts.CreateShowRequest {
		req := s.party("Emo Night")
		req.SubmittedByUserID = &users[0]
		return req
	}())
	s.Require().NoError(s.db.Exec("UPDATE shows SET status = 'rejected' WHERE id = ?", rejected.ID).Error)
	s.Require().NoError(private(users[0]))
	_, repeated := apperrors.AsShowDuplicate(private(users[0]))
	s.True(repeated)
	s.NoError(private(users[1]))
	_, err := s.shows.ApproveShow(rejected.ID, false)
	s.NoError(err, "a private copy lists nothing, so it does not hold up an admin")
}

// Nor does it hold up an admin's edit, or its own submitter publishing another.
func (s *ShowTextActsTestSuite) TestDuplicate_PrivateCopyHoldsUpNothingPublic() {
	email := "owner@test.com"
	user := authm.User{Email: &email, IsActive: true, EmailVerified: true}
	s.Require().NoError(s.db.Create(&user).Error)
	stored := func(title string, private bool) uint {
		req := s.party(title)
		req.SubmittedByUserID, req.IsPrivate = &user.ID, private
		return s.create(req).ID
	}
	stored("Emo Night", true)
	rename := &contracts.UpdateShowRequest{Title: strPtr("Emo Night")}

	listed := stored("Goth Night", false)
	_, _, err := s.shows.UpdateShowWithRelations(listed, rename, nil, nil, deleteAsUser(1))
	_, repeated := apperrors.AsShowDuplicate(err)
	s.True(repeated, "the submitter's own edit meets their private copy: %v", err)
	_, _, err = s.shows.UpdateShowWithRelations(listed, rename, nil, nil, deleteAsAdmin())
	s.NoError(err)
	s.Require().NoError(s.db.Exec("DELETE FROM shows WHERE id = ?", listed).Error)

	second := stored("Synth Night", true)
	s.Require().NoError(s.db.Exec("UPDATE shows SET title = 'Emo Night' WHERE id = ?", second).Error)
	published, err := s.shows.PublishShow(second, user.ID, false)
	s.Require().NoError(err)
	s.Equal(string(catalogm.ShowStatusApproved), published.Status)
}

// The first artist is not first on a bill a text-only name opens, so no headliner
// is read from its place.
func (s *ShowTextActsTestSuite) TestBillRole_NoHeadlinerUnderATextAct() {
	role := func(resp *contracts.ShowResponse) string {
		s.Require().Len(resp.Artists, 1)
		return resp.Artists[0].SetType
	}
	band := []contracts.CreateShowArtist{{Name: "Band A"}}
	req := s.party("Mixed Bill", textAct("DJ Example", "", 0))
	req.Artists = band
	show := s.create(req)
	s.Equal(contracts.SetTypeDefault, role(show))

	save := func(acts *[]contracts.CreateShowTextAct) *contracts.ShowResponse {
		resp, _, err := s.shows.UpdateShowWithRelations(show.ID, &contracts.UpdateShowRequest{TextActs: acts}, nil, band, deleteAsAdmin())
		s.Require().NoError(err)
		return resp
	}
	s.Equal(contracts.SetTypeDefault, role(save(nil)), "the stored text act still opens the bill")
	s.Equal(contracts.SetTypeHeadliner, role(save(&[]contracts.CreateShowTextAct{textAct("DJ Example", "", 1)})))
	s.Equal(contracts.SetTypeDefault, role(save(&[]contracts.CreateShowTextAct{textAct("DJ Example", "", 0)})))
	band[0].SetType = utils.NilIfEmpty(contracts.SetTypeHeadliner)
	s.Equal(contracts.SetTypeHeadliner, role(save(nil)), "a stated role stands")
}

// An act nobody placed closes the bill, artists added later included.
func (s *ShowTextActsTestSuite) TestTextAct_UnplacedStaysLast() {
	show := s.create(s.party("Mixed Bill", contracts.CreateShowTextAct{Name: "DJ Example"}))
	s.Equal([]contracts.ShowTextActResponse{billedText("DJ Example", "", 0)}, resolvedBill(show.TextActs))
	for count := 1; count <= 3; count++ {
		bill := make([]contracts.CreateShowArtist, count)
		for i := range bill {
			bill[i].Name = fmt.Sprintf("Band %d", i)
		}
		saved, _, err := s.shows.UpdateShowWithRelations(show.ID, &contracts.UpdateShowRequest{}, nil, bill, deleteAsAdmin())
		s.Require().NoError(err)
		s.Equal([]contracts.ShowTextActResponse{billedText("DJ Example", "", count)}, resolvedBill(saved.TextActs))
		s.Equal(contracts.SetTypeHeadliner, saved.Artists[0].SetType)
	}
}

// A stated place past the end of the bill waits for the artists that reach it.
func (s *ShowTextActsTestSuite) TestTextAct_KeepsItsStatedPlace() {
	show := s.create(s.party("Mixed Bill", textAct("DJ Example", "", 2)))
	s.Equal([]contracts.ShowTextActResponse{billedText("DJ Example", "", 0)}, resolvedBill(show.TextActs))
	bill := []contracts.CreateShowArtist{{Name: "Band A"}, {Name: "Band B"}, {Name: "Band C"}}
	saved, _, err := s.shows.UpdateShowWithRelations(show.ID, &contracts.UpdateShowRequest{}, nil, bill, deleteAsAdmin())
	s.Require().NoError(err)
	s.Equal([]contracts.ShowTextActResponse{billedText("DJ Example", "", 2)}, resolvedBill(saved.TextActs))
	s.Equal(contracts.SetTypeHeadliner, saved.Artists[0].SetType)
}

// The role follows the name that stays on the bill, so the names are matched as
// the artist lookup and the drop match them: any case, spaces counted.
func (s *ShowTextActsTestSuite) TestBillRole_MatchesTheOpenerAsTheBillDoes() {
	for title, tc := range map[string]struct {
		artist string
		acts   []contracts.CreateShowTextAct
		role   string
		left   int
	}{
		"another case":        {"BÄND A", []contracts.CreateShowTextAct{textAct("bänd a", "", 0)}, contracts.SetTypeHeadliner, 0},
		"a spaced name":       {" Band B", []contracts.CreateShowTextAct{textAct("Band B", "", 0)}, contracts.SetTypeDefault, 1},
		"another opens after": {"Band C", []contracts.CreateShowTextAct{textAct("Band C", "", 0), textAct("DJ C", "", 0)}, contracts.SetTypeDefault, 1},
	} {
		req := s.party(title, tc.acts...)
		req.Artists = []contracts.CreateShowArtist{{Name: tc.artist}}
		created := s.create(req)
		s.Equal(tc.role, created.Artists[0].SetType, title)
		s.Len(created.TextActs, tc.left, title)

		stored := s.party(title+" later", tc.acts...)
		stored.EventDate = stored.EventDate.AddDate(0, 0, 1)
		show := s.create(stored)
		saved, _, err := s.shows.UpdateShowWithRelations(show.ID, &contracts.UpdateShowRequest{}, nil, req.Artists, deleteAsAdmin())
		s.Require().NoError(err)
		s.Equal(tc.role, saved.Artists[0].SetType, title)
		s.Len(saved.TextActs, tc.left, title)
	}
}

// A text-only opener that gets its artist page is first on the bill as an artist.
func (s *ShowTextActsTestSuite) TestBillRole_AnOpenerThatIsAnArtistHeadlines() {
	act := textAct("Band A", "", 0)
	headliners := func(resp *contracts.ShowResponse) (out []string) {
		for _, artist := range resp.Artists {
			if artist.SetType == contracts.SetTypeHeadliner {
				out = append(out, artist.Name)
			}
		}
		s.Empty(resp.TextActs)
		return out
	}
	req := s.party("Created", act)
	req.Artists = []contracts.CreateShowArtist{{Name: "band a"}, {Name: "Band B"}}
	created := s.create(req)
	s.Equal([]string{"band a"}, headliners(created))

	for title, first := range map[string]contracts.CreateShowArtist{
		"By name": {Name: "BAND A"}, "By id": {ID: &created.Artists[0].ID},
	} {
		show := s.create(s.party(title, act))
		bill := []contracts.CreateShowArtist{first, {Name: "Band C " + title}}
		when := show.EventDate.AddDate(0, 0, len(title))
		saved, _, err := s.shows.UpdateShowWithRelations(show.ID, &contracts.UpdateShowRequest{EventDate: &when}, nil, bill, deleteAsAdmin())
		s.Require().NoError(err)
		s.Equal([]string{"band a"}, headliners(saved), title)
	}
}

func (s *ShowTextActsTestSuite) TestMergeArtists_TheArtistReplacesItsTextName() {
	req := s.party("Mixed Bill", textAct("Band Two", "", 1), textAct("DJ Example", "", 2))
	req.Artists = []contracts.CreateShowArtist{{Name: "Band 2"}}
	show := s.create(req)
	canonical := catalogm.Artist{Name: "band two"}
	s.Require().NoError(s.db.Create(&canonical).Error)

	_, err := NewArtistService(s.db).MergeArtists(canonical.ID, show.Artists[0].ID)
	s.Require().NoError(err)
	merged, err := s.shows.GetShow(show.ID)
	s.Require().NoError(err)
	s.Equal(canonical.ID, merged.Artists[0].ID)
	s.Equal([]contracts.ShowTextActResponse{billedText("DJ Example", "", 1)}, resolvedBill(merged.TextActs))
}

// A merge that turns the text-only opener into the first artist leaves the bill
// as if the artist had been on it: the first act headlines, unless the bill says
// who does.
func (s *ShowTextActsTestSuite) TestMergeArtists_TheOpenersArtistHeadlines() {
	role := func(setType string) *string { return &setType }
	canonical := catalogm.Artist{Name: "Band Two"}
	s.Require().NoError(s.db.Create(&canonical).Error)
	duplicate := catalogm.Artist{Name: "Band 2"}
	s.Require().NoError(s.db.Create(&duplicate).Error)
	opener := textAct("band two", "", 0)

	cases := map[string]struct {
		acts    []contracts.CreateShowTextAct
		artists []contracts.CreateShowArtist
		want    string
	}{
		"first":                    {[]contracts.CreateShowTextAct{opener}, []contracts.CreateShowArtist{{ID: &duplicate.ID}, {Name: "Band B"}}, contracts.SetTypeHeadliner},
		"another artist is first":  {[]contracts.CreateShowTextAct{opener}, []contracts.CreateShowArtist{{Name: "Band B"}, {ID: &duplicate.ID}}, contracts.SetTypeDefault},
		"a headliner is named":     {[]contracts.CreateShowTextAct{opener}, []contracts.CreateShowArtist{{ID: &duplicate.ID}, {Name: "Band B", SetType: role(contracts.SetTypeHeadliner)}}, contracts.SetTypeDefault},
		"a support role is stated": {[]contracts.CreateShowTextAct{opener}, []contracts.CreateShowArtist{{ID: &duplicate.ID, SetType: role(contracts.SetTypeOpener)}, {Name: "Band B"}}, contracts.SetTypeOpener},
		"a text act still opens":   {[]contracts.CreateShowTextAct{opener, textAct("DJ Example", "", 0)}, []contracts.CreateShowArtist{{ID: &duplicate.ID}}, contracts.SetTypeDefault},
		"the text act was not first": {[]contracts.CreateShowTextAct{textAct("band two", "", 1)},
			[]contracts.CreateShowArtist{{ID: &duplicate.ID, SetType: role(contracts.SetTypeDefault)}}, contracts.SetTypeDefault},
	}
	shows, day := map[string]uint{}, 0
	for name, tc := range cases {
		req := s.party(name, tc.acts...)
		req.Artists = tc.artists
		day++
		req.EventDate = req.EventDate.AddDate(0, 0, day)
		shows[name] = s.create(req).ID
	}

	_, err := NewArtistService(s.db).MergeArtists(canonical.ID, duplicate.ID)
	s.Require().NoError(err)
	for name, tc := range cases {
		merged, err := s.shows.GetShow(shows[name])
		s.Require().NoError(err)
		for _, artist := range merged.Artists {
			if artist.ID == canonical.ID {
				s.Equal(tc.want, artist.SetType, name)
				s.Equal(tc.want == contracts.SetTypeHeadliner, *artist.IsHeadliner, name)
			}
		}
	}
}

func (s *ShowTextActsTestSuite) TestUpdate_TextActsChangeOnlyWhenNamed() {
	req := s.party("Mixed Bill", textAct("DJ Example", "DJ set", 1))
	req.Artists = []contracts.CreateShowArtist{{Name: "Band A"}}
	req.NightKind = "dance party"
	show := s.create(req)
	stored := show.TextActs

	update := func(req *contracts.UpdateShowRequest, artists []contracts.CreateShowArtist) *contracts.ShowResponse {
		resp, _, err := s.shows.UpdateShowWithRelations(show.ID, req, nil, artists, deleteAsAdmin())
		s.Require().NoError(err)
		return resp
	}

	resp := update(&contracts.UpdateShowRequest{Title: strPtr("Renamed")},
		[]contracts.CreateShowArtist{{Name: "Band B"}, {Name: "Band C"}})
	s.Equal(stored, resp.TextActs, "a client that sends only artists keeps the text-only names")
	s.Equal("dance party", *resp.NightKind)
	s.True(resp.IsPartyNight, "a client that does not send the mark keeps it")
	s.Len(resp.Artists, 2)

	resp = update(&contracts.UpdateShowRequest{}, []contracts.CreateShowArtist{{Name: "Band B"}, {Name: "dj example"}})
	s.Empty(resp.TextActs, "a text-only name that is now an artist is billed once")

	resp = update(&contracts.UpdateShowRequest{
		NightKind: strPtr(""), IsPartyNight: new(bool), TextActs: &[]contracts.CreateShowTextAct{textAct("New DJ", "", 0)}}, nil)
	s.Equal([]contracts.ShowTextActResponse{billedText("New DJ", "", 0)}, resolvedBill(resp.TextActs))
	s.Nil(resp.NightKind, "a blank kind of night clears it")
	s.False(resp.IsPartyNight)
	s.Len(resp.Artists, 2, "artists are untouched")

	resp = update(&contracts.UpdateShowRequest{TextActs: &[]contracts.CreateShowTextAct{}}, []contracts.CreateShowArtist{})
	s.Empty(resp.TextActs)
	s.Empty(resp.Artists)
}

func (s *ShowTextActsTestSuite) TestUpdate_MustLeaveAnArtistOrATitle() {
	party := s.create(s.party("Emo Night"))
	untitled := s.party("")
	untitled.Artists = []contracts.CreateShowArtist{{Name: "Band A"}}
	band := s.create(untitled)

	for name, save := range map[string]func() error{
		"clearing a party's title": func() error {
			_, _, err := s.shows.UpdateShowWithRelations(party.ID, &contracts.UpdateShowRequest{Title: strPtr(" ")}, nil, nil, deleteAsAdmin())
			return err
		},
		"clearing it on its own": func() error {
			_, err := s.shows.UpdateShow(party.ID, &contracts.UpdateShowRequest{Title: strPtr("")})
			return err
		},
		"taking the last artist off an untitled show": func() error {
			_, _, err := s.shows.UpdateShowWithRelations(band.ID, &contracts.UpdateShowRequest{}, nil, []contracts.CreateShowArtist{}, deleteAsAdmin())
			return err
		},
	} {
		_, ok := apperrors.AsShowArtistOrTitleRequired(save())
		s.True(ok, name)
	}

	// A stored show that already breaks the rule stays editable.
	s.Require().NoError(s.db.Exec("UPDATE shows SET title = '' WHERE id = ?", party.ID).Error)
	_, _, err := s.shows.UpdateShowWithRelations(party.ID, &contracts.UpdateShowRequest{
		Title: strPtr(""), Description: strPtr("Free entry")}, nil, nil, deleteAsAdmin())
	s.NoError(err)
}

func (s *ShowTextActsTestSuite) TestUpdate_ATextActChangeMovesUpdatedAt() {
	show := s.create(s.party("Emo Night", textAct("DJ Example", "", 0)))
	s.Require().NoError(s.db.Exec("UPDATE shows SET updated_at = '2020-06-01' WHERE id = ?", show.ID).Error)
	save := func(name string) time.Time {
		resp, _, err := s.shows.UpdateShowWithRelations(show.ID, &contracts.UpdateShowRequest{
			TextActs: &[]contracts.CreateShowTextAct{textAct(name, "", 0)}}, nil, nil, deleteAsAdmin())
		s.Require().NoError(err)
		return resp.UpdatedAt
	}
	s.Equal(2020, save("DJ Example").Year(), "restating the bill changes nothing")
	s.NotEqual(2020, save("DJ Other").Year())
}

// ── Where a party night is listed ───────────────────────────────────────────

// hiddenFrom reads every surface a party night must not change, by name.
func (s *ShowTextActsTestSuite) hiddenFrom(rooms []uint, bandShow uint) map[string]any {
	scenes := NewSceneService(s.db)
	charts := NewChartsService(s.db)
	sitemap := NewSitemapService(s.db)
	now := time.Now().UTC()
	window := contracts.ChartWindowAllTime

	out := map[string]any{}
	add := func(name string, value any, err error) {
		s.Require().NoError(err, name)
		body, err := json.Marshal(value)
		s.Require().NoError(err, name)
		out[name] = string(body)
	}

	sceneList, err := scenes.ListScenes()
	add("scene list", sceneList, err)
	detail, err := scenes.GetSceneDetail("Phoenix", "AZ")
	add("scene page", detail, err)
	inRange, err := scenes.GetSceneShowsInRange("Phoenix", "AZ", now.AddDate(0, 0, -7), now.AddDate(0, 0, 14), time.UTC, 50)
	add("scene shows, feed and digest", inRange, err)
	crews, err := scenes.GetSceneCrews("Phoenix", "AZ")
	add("scene crews", crews, err)
	tonight, err := scenes.GetShowAlsoTonight(fmt.Sprint(bandShow))
	add("also tonight", tonight, err)

	trending, err := charts.GetTrendingShows(50)
	add("trending shows", trending, err)
	anticipated, err := charts.GetMostAnticipatedShows(window, "", 50, 0)
	add("most anticipated", anticipated, err)
	busiest, _, err := charts.GetBusiestVenues(window, "", 50, 0)
	add("busiest venues", busiest, err)
	active, err := charts.GetActiveVenues(50)
	add("active venues", active, err)
	summary, err := charts.GetChartsSummary(window, "")
	add("charts summary", summary, err)
	pulse, err := charts.GetCommunityPulse()
	add("community pulse", pulse, err)
	chartScenes, err := charts.GetChartScenes(window)
	add("chart scenes", chartScenes, err)

	directory, totals, err := s.venues.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 50, 0)
	add("venue directory", []any{directory, totals}, err)
	week, err := s.venues.venueUpcomingWeekCounts(rooms, now)
	add("venue week counts", week, err)

	groups, err := sitemap.listQualifyingScenes(context.Background())
	s.Require().NoError(err)
	weeks, err := sitemap.sceneWeekEntries(context.Background(), groups)
	add("scene weeks in the sitemap", weeks, err)

	home, _, total, err := s.shows.GetUpcomingShows("", "", 50, false, &contracts.UpcomingShowsFilter{ExcludePartyNights: true})
	add("home list", []any{home, total}, err)
	cities, err := s.shows.GetShowCities("", &contracts.UpcomingShowsFilter{ExcludePartyNights: true}, contracts.ShowCalendarWindow{})
	add("home city counts", cities, err)
	return out
}

// tagged is how many tagged shows the public pages of a tag count and list, and
// how many upcoming shows its listing of a venue adds to the concerts there.
func (s *ShowTextActsTestSuite) tagged(tagID, room uint) map[string]int64 {
	tags := NewTagService(s.db)
	rows, total, err := tags.GetTagEntities(tagID, catalogm.TagEntityShow, 50, 0)
	s.Require().NoError(err)
	detail, err := tags.GetTagDetail(tagID)
	s.Require().NoError(err)
	venue := tags.enrichVenues([]uint{room})[room]
	s.Require().NotNil(venue.UpcomingShowCount)
	const concerts = 3
	return map[string]int64{
		"tagged shows listed":  int64(len(rows)),
		"tagged shows counted": total,
		"tag page breakdown":   detail.UsageBreakdown[catalogm.TagEntityShow],
		"venue's shows":        int64(*venue.UpcomingShowCount) - concerts,
	}
}

func (s *ShowTextActsTestSuite) TestPartyNight_ListedOnTheShowsListAndItsVenueOnly() {
	metro := "38060"
	rooms := make([]uint, 2)
	for i := range rooms {
		slug := fmt.Sprintf("room-%d", i)
		room := catalogm.Venue{Name: slug, Slug: &slug, City: "Phoenix", State: "AZ", Verified: true, Metro: &metro}
		s.Require().NoError(s.db.Create(&room).Error)
		rooms[i] = room.ID
	}
	users := make([]uint, 3)
	for i := range users {
		email := fmt.Sprintf("fan-%d@test.com", i)
		user := authm.User{Email: &email, IsActive: true, EmailVerified: true}
		s.Require().NoError(s.db.Create(&user).Error)
		users[i] = user.ID
	}

	now := time.Now().UTC().Truncate(time.Hour)
	upcoming, past := now.Add(50*time.Hour), now.Add(-50*time.Hour)
	at := func(req *contracts.CreateShowRequest, room uint, when time.Time) *contracts.ShowResponse {
		req.EventDate = when
		req.Venues = []contracts.CreateShowVenue{{ID: &room}}
		resp := s.create(req)
		for _, user := range users {
			s.Require().NoError(s.db.Create(&engagementm.UserBookmark{
				UserID: user, EntityType: engagementm.BookmarkEntityShow, EntityID: resp.ID, Action: engagementm.BookmarkActionSave,
			}).Error)
		}
		return resp
	}
	var bandShow uint
	for i := range 6 {
		req := s.party(fmt.Sprintf("Concert %d", i))
		req.Artists = []contracts.CreateShowArtist{{Name: fmt.Sprintf("Band %d", i)}}
		resp := at(req, rooms[i%2], upcoming.Add(time.Duration(i)*time.Minute))
		if i == 0 {
			bandShow = resp.ID
		}
	}

	// Enough past concerts for the chart scene list to have a row to count in.
	s.Require().NoError(s.db.Exec(`
		WITH past AS (
			INSERT INTO shows (title, event_date, status)
			SELECT 'Past ' || n, NOW() - INTERVAL '30 days' + n * INTERVAL '1 minute', 'approved' FROM generate_series(1, ?) n
			RETURNING id
		), billed AS (
			INSERT INTO show_artists (show_id, artist_id, position)
			SELECT past.id, (SELECT MIN(id) FROM artists), 0 FROM past
		)
		INSERT INTO show_venues (show_id, venue_id) SELECT id, ? FROM past`, chartSceneFloor, rooms[1]).Error)

	before := s.hiddenFrom(rooms, bandShow)
	partyAhead := at(s.party("Emo Night", textAct("DJ Example", "DJ set", 0)), rooms[0], upcoming.Add(10*time.Minute))
	partyPast := at(s.party("Goth Night"), rooms[0], past)
	crew := catalogm.Tag{Name: "Night Crew", Slug: "night-crew", Category: "crew"}
	s.Require().NoError(s.db.Create(&crew).Error)
	s.Require().NoError(s.db.Create(&catalogm.EntityTag{
		TagID: crew.ID, EntityType: "show", EntityID: partyAhead.ID, AddedByUserID: &users[0]}).Error)

	after := s.hiddenFrom(rooms, bandShow)
	for name := range before {
		s.Equal(before[name], after[name], "%s must not list or count a party night", name)
	}
	for _, term := range []string{"Emo Night", "DJ Example"} {
		found, err := s.shows.SearchShows(term)
		s.Require().NoError(err)
		s.Empty(found, "search")
	}
	for name, count := range s.tagged(crew.ID, rooms[0]) {
		s.Zero(count, name)
	}
	tonight, err := NewSceneService(s.db).GetShowAlsoTonight(fmt.Sprint(partyAhead.ID))
	s.Require().NoError(err)
	s.Empty(tonight.SceneSlug, "a party's own page links to no scene page")

	s.assertListed(rooms[0], partyAhead, partyPast)

	// Without the mark the same two nights are concerts known by their titles,
	// and with the mark and an artist they are concerts too: both change every
	// surface above, so no comparison passed by looking at nothing.
	save := func(marked bool, artists ...string) {
		for _, id := range []uint{partyAhead.ID, partyPast.ID} {
			var bill []contracts.CreateShowArtist
			for _, name := range artists {
				bill = append(bill, contracts.CreateShowArtist{Name: fmt.Sprintf("%s %d", name, id)})
			}
			_, _, err := s.shows.UpdateShowWithRelations(id, &contracts.UpdateShowRequest{IsPartyNight: &marked}, nil, bill, deleteAsAdmin())
			s.Require().NoError(err)
		}
	}
	assertConcerts := func(what string) {
		seen := s.hiddenFrom(rooms, bandShow)
		for name := range before {
			s.NotEqual(before[name], seen[name], "%s must list or count %s", name, what)
		}
		for _, term := range []string{"Emo Night", "dj example"} {
			found, err := s.shows.SearchShows(term)
			s.Require().NoError(err)
			s.Len(found, 1, "%s, searched as %s", what, term)
		}
		for name, count := range s.tagged(crew.ID, rooms[0]) {
			s.EqualValues(1, count, "%s, %s", what, name)
		}
	}
	save(false)
	assertConcerts("a concert with no artist")
	anticipated, err := NewChartsService(s.db).GetMostAnticipatedShows(contracts.ChartWindowAllTime, "", 50, 0)
	s.Require().NoError(err)
	charted := map[uint][]string{}
	for _, show := range anticipated.Shows {
		charted[show.ShowID] = show.ArtistNames
	}
	s.Equal([]string{"DJ Example"}, charted[partyAhead.ID], "a chart row prints the text-only names")
	rail, err := s.venues.venueNextShowBills([]uint{partyAhead.ID, bandShow})
	s.Require().NoError(err)
	s.Equal(map[uint][]string{partyAhead.ID: {"DJ Example"}, bandShow: {"Band 0"}}, rail)
	save(true, "Late Addition")
	assertConcerts("a marked show with an artist")
}

// A search by a text-only name finds approved shows only, as one by a title or an
// artist does.
func (s *ShowTextActsTestSuite) TestSearch_ATextNameFindsApprovedShowsOnly() {
	req := s.party("Tribute Night", textAct("Tribute Band", "", 0))
	req.IsPartyNight = false
	show := s.create(req)
	for status, want := range map[catalogm.ShowStatus]int{
		catalogm.ShowStatusApproved: 1, catalogm.ShowStatusPrivate: 0,
		catalogm.ShowStatusPending: 0, catalogm.ShowStatusRejected: 0,
	} {
		s.Require().NoError(s.db.Exec("UPDATE shows SET status = ? WHERE id = ?", status, show.ID).Error)
		found, err := s.shows.SearchShows("tribute band")
		s.Require().NoError(err)
		s.Len(found, want, "%s", status)
	}
}

// A concert with no artist is named by its title on a scene page, and by its
// text-only names when it has no title.
func (s *ShowTextActsTestSuite) TestSceneShows_NameAConcertWithNoArtist() {
	metro := "38060"
	var room catalogm.Venue
	for i := range sceneMinVenues {
		room = catalogm.Venue{Name: fmt.Sprintf("Scene Room %d", i), City: "Phoenix", State: "AZ", Verified: true, Metro: &metro}
		s.Require().NoError(s.db.Create(&room).Error)
	}
	at := time.Now().UTC().Add(50 * time.Hour)
	concert := func(title string, when time.Time) uint {
		req := s.party(title, textAct("Tribute Band", "tribute", 0))
		req.IsPartyNight, req.EventDate = false, when
		req.Venues = []contracts.CreateShowVenue{{ID: &room.ID}}
		return s.create(req).ID
	}
	titled := concert("Film Music Live", at)
	untitled := concert("To Be Cleared", at.Add(time.Hour))
	s.Require().NoError(s.db.Exec("UPDATE shows SET title = '' WHERE id = ?", untitled).Error)

	shows, err := NewSceneService(s.db).GetSceneShowsInRange("Phoenix", "AZ", at.AddDate(0, 0, -1), at.AddDate(0, 0, 2), time.UTC, 50)
	s.Require().NoError(err)
	s.Require().Len(shows, 2)
	s.Equal(titled, shows[0].ID)
	s.Equal("Film Music Live", shows[0].Title)
	s.Empty(shows[0].ArtistNames, "a scene page prints these before the title")
	s.Equal([]string{"Tribute Band"}, shows[1].ArtistNames)
	s.Empty(shows[1].Artists, "a text-only name has no link")
}

// assertListed checks the surfaces that do list a party night: the shows list
// with its strips, the venue's page and the show's own page.
func (s *ShowTextActsTestSuite) assertListed(room uint, ahead, past *contracts.ShowResponse) {
	ids := func(shows []*contracts.ShowResponse) (out []uint) {
		for _, show := range shows {
			out = append(out, show.ID)
		}
		return out
	}
	list, _, total, err := s.shows.GetUpcomingShows("", "", 50, false, nil)
	s.Require().NoError(err)
	s.Contains(ids(list), ahead.ID)
	s.EqualValues(7, total)
	page, total, err := s.shows.GetUpcomingShowsPage(contracts.ShowCalendarQuery{Limit: 50}, false, nil)
	s.Require().NoError(err)
	s.Contains(ids(page), ahead.ID)
	s.EqualValues(7, total)
	cities, err := s.shows.GetShowCities("", nil, contracts.ShowCalendarWindow{})
	s.Require().NoError(err)
	s.Require().Len(cities, 1)
	s.EqualValues(7, cities[0].ShowCount)

	onVenue := map[uint]*contracts.VenueShowResponse{}
	shows, _, err := s.venues.GetShowsForVenue(room, "", contracts.VenueShowsQuery{TimeFilter: "all", Limit: 50})
	s.Require().NoError(err)
	for _, show := range shows {
		onVenue[show.ID] = show
	}
	s.Require().Contains(onVenue, ahead.ID)
	s.Contains(onVenue, past.ID)
	s.Equal(ahead.TextActs, onVenue[ahead.ID].TextActs)
	elsewhere, total, err := s.venues.GetShowsForVenue(room, "", contracts.VenueShowsQuery{TimeFilter: "all", Limit: 50, ExcludePartyNights: true})
	s.Require().NoError(err)
	s.Len(elsewhere, len(shows)-2, "a list of the venue's shows on another page")
	s.EqualValues(len(shows)-2, total)

	own, err := s.shows.GetShowBySlug(ahead.Slug)
	s.Require().NoError(err)
	s.Equal(ahead.ID, own.ID)
}

// ── Copies and merges ───────────────────────────────────────────────────────

func (s *ShowTextActsTestSuite) TestMarkdown_RoundTrip() {
	req := s.party("Emo Night", textAct("DJ Example", "DJ set", 0), textAct("Second DJ", "", 1))
	req.NightKind = "dance party"
	show := s.create(req)

	content, _, err := s.shows.ExportShowToMarkdown(show.ID)
	s.Require().NoError(err)

	preview, err := s.shows.PreviewShowImport(content)
	s.Require().NoError(err)
	s.False(preview.CanImport, "the preview finds the night that is already listed")

	s.Require().NoError(s.db.Exec("DELETE FROM shows").Error)
	preview, err = s.shows.PreviewShowImport(content)
	s.Require().NoError(err)
	s.True(preview.CanImport, "%v", preview.Warnings)
	imported, err := s.shows.ConfirmShowImport(content, true)
	s.Require().NoError(err)
	s.Equal(show.TextActs, imported.TextActs)
	s.Equal(show.NightKind, imported.NightKind)
	s.True(imported.IsPartyNight)
	s.Empty(imported.Artists)
}

// A file carries the stated places, not the resolved ones: an act nobody placed is
// still last after the copy, and a stated place still waits.
func (s *ShowTextActsTestSuite) TestMarkdown_CarriesTheStatedPlaces() {
	show := s.create(s.party("Emo Night", contracts.CreateShowTextAct{Name: "Closer"}, textAct("Second", "", 1), textAct("Opener", "", 0)))
	content, _, err := s.shows.ExportShowToMarkdown(show.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.db.Exec("DELETE FROM shows").Error)
	copied, err := s.shows.ConfirmShowImport(content, true)
	s.Require().NoError(err)
	saved, _, err := s.shows.UpdateShowWithRelations(copied.ID, &contracts.UpdateShowRequest{}, nil,
		[]contracts.CreateShowArtist{{Name: "Band A"}, {Name: "Band B"}}, deleteAsAdmin())
	s.Require().NoError(err)
	s.Equal([]contracts.ShowTextActResponse{billedText("Opener", "", 0), billedText("Second", "", 1), billedText("Closer", "", 4)}, resolvedBill(saved.TextActs))
}

func (s *ShowTextActsTestSuite) TestMergeDuplicateShow_KeepsTheLosersTextNames() {
	bill := func(title string, acts ...contracts.CreateShowTextAct) *contracts.ShowResponse {
		req := s.party(title, acts...)
		req.Artists = []contracts.CreateShowArtist{{Name: title + " Band"}}
		return s.create(req)
	}
	winner := bill("Winner", textAct("DJ Shared", "", 1))
	loser := bill("Loser", textAct("dj shared", "", 0), textAct("winner band", "", 1), textAct("DJ Extra", "DJ set", 2))

	summary := &ShowDedupSummary{}
	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		return MergeDuplicateShow(tx, winner.ID, loser.ID, summary)
	}))
	s.EqualValues(1, summary.TextActsMoved)
	s.EqualValues(2, summary.TextActsSkipped)

	merged, err := s.shows.GetShow(winner.ID)
	s.Require().NoError(err)
	s.Len(merged.Artists, 2)
	s.Equal([]contracts.ShowTextActResponse{
		billedText("DJ Shared", "", 1), billedText("DJ Extra", "DJ set", 3),
	}, resolvedBill(merged.TextActs))
}

// The loser's artist reaches the winner's bill, which names the same performer
// as text.
func (s *ShowTextActsTestSuite) TestMergeDuplicateShow_TheLosersArtistReplacesATextName() {
	withArtist := func(title, artist string, acts ...contracts.CreateShowTextAct) *contracts.ShowResponse {
		req := s.party(title, acts...)
		req.Artists = []contracts.CreateShowArtist{{Name: artist}}
		return s.create(req)
	}
	winner := withArtist("Winner", "Band A", textAct("DJ Example", "DJ set", 1))
	loser := withArtist("Loser", "DJ EXAMPLE")

	summary := &ShowDedupSummary{}
	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		return MergeDuplicateShow(tx, winner.ID, loser.ID, summary)
	}))
	s.EqualValues(1, summary.TextActsSkipped)

	merged, err := s.shows.GetShow(winner.ID)
	s.Require().NoError(err)
	s.Len(merged.Artists, 2)
	s.Empty(merged.TextActs)
}

// A winner that loses to another show passes on the names it was given.
func (s *ShowTextActsTestSuite) TestRescueTextActs_FollowsAChainOfWinners() {
	first := s.create(s.party("First", textAct("DJ First", "", 0)))
	second := s.create(s.party("Second", textAct("DJ Second", "", 0)))
	last := s.create(s.party("Last"))

	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`CREATE TEMP TABLE venue_merge_dup ON COMMIT DROP AS
			SELECT l.id AS loser_show, w.id AS winner_show FROM shows l, shows w
			WHERE (l.id, w.id) IN ((?, ?), (?, ?))`,
			first.ID, second.ID, second.ID, last.ID).Error; err != nil {
			return err
		}
		return rescueTextActs(tx, &contracts.MergeVenueResult{})
	}))

	kept, err := s.shows.GetShow(last.ID)
	s.Require().NoError(err)
	s.Equal([]contracts.ShowTextActResponse{billedText("DJ First", "", 0), billedText("DJ Second", "", 1)}, resolvedBill(kept.TextActs))
}

func (s *ShowTextActsTestSuite) TestMergeVenues_KeepsTheTextNamesOfADeletedDuplicate() {
	req := s.party("Same Night", textAct("DJ Kept", "", 1))
	req.Artists = []contracts.CreateShowArtist{{Name: "Band A"}}
	kept := s.create(req)
	req = s.party("Same Night", textAct("DJ Rescued", "DJ set", 1))
	req.Artists = []contracts.CreateShowArtist{{Name: "Band A"}}
	req.Venues[0].Name = "Text Acts Rm"
	dropped := s.create(req)
	req = s.party("Emo Night", textAct("DJ Moves", "", 0))
	req.Venues[0].Name = "Text Acts Rm"
	party := s.create(req)
	atKept := s.create(s.party("Emo Night"))

	email := "admin@test.com"
	admin := authm.User{Email: &email, IsActive: true, IsAdmin: true}
	s.Require().NoError(s.db.Create(&admin).Error)
	_, err := s.venues.MergeVenues(kept.Venues[0].ID, dropped.Venues[0].ID, admin.ID)
	s.Require().NoError(err)

	merged, err := s.shows.GetShow(kept.ID)
	s.Require().NoError(err)
	s.Equal([]contracts.ShowTextActResponse{
		billedText("DJ Kept", "", 1), billedText("DJ Rescued", "DJ set", 2),
	}, resolvedBill(merged.TextActs))
	moved, err := s.shows.GetShow(party.ID)
	s.Require().NoError(err)
	s.Equal(kept.Venues[0].ID, moved.Venues[0].ID)
	s.Equal(party.TextActs, moved.TextActs)
	_, err = s.shows.GetShow(atKept.ID)
	s.NoError(err, "a night both venues list by title stays twice")
}

func (s *ShowTextActsTestSuite) TestPreview_RefusesAKindOfNightTooLong() {
	req := s.party("Emo Night")
	req.NightKind = "dance party"
	show := s.create(req)
	file, _, err := s.shows.ExportShowToMarkdown(show.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.db.Exec("DELETE FROM shows").Error)

	preview, err := s.shows.PreviewShowImport(file)
	s.Require().NoError(err)
	s.True(preview.CanImport, "%v", preview.Warnings)
	long := strings.Replace(string(file), "dance party", strings.Repeat("x", maxShowTextLength+1), 1)
	preview, err = s.shows.PreviewShowImport([]byte(long))
	s.Require().NoError(err)
	s.False(preview.CanImport)
	s.Contains(strings.Join(preview.Warnings, "\n"), "Invalid kind of night")
}
