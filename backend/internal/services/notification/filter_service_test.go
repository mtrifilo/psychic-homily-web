package notification

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	engagementm "psychic-homily-backend/internal/models/engagement"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// inboxViewer is the ordinary non-admin recipient reading their own inbox — the
// caller every notification-log test below has always meant.
//
// The four log methods take a viewer rather than a user id (PSY-1983), because
// the row's owner and the tier it is read at are the same fact. Tests that care
// about the gate build their own viewer; these do not, and say so by using this.
func inboxViewer(userID uint) contracts.ShowViewer {
	return contracts.ShowViewer{UserID: userID}
}

// =============================================================================
// UNIT TESTS (No Database Required)
// =============================================================================

func TestHasAnyCriteria(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		assert.False(t, hasAnyCriteria(contracts.CreateFilterInput{}))
	})
	t.Run("artist_ids", func(t *testing.T) {
		assert.True(t, hasAnyCriteria(contracts.CreateFilterInput{ArtistIDs: []int64{1}}))
	})
	t.Run("venue_ids", func(t *testing.T) {
		assert.True(t, hasAnyCriteria(contracts.CreateFilterInput{VenueIDs: []int64{1}}))
	})
	t.Run("label_ids", func(t *testing.T) {
		assert.True(t, hasAnyCriteria(contracts.CreateFilterInput{LabelIDs: []int64{1}}))
	})
	t.Run("tag_ids", func(t *testing.T) {
		assert.True(t, hasAnyCriteria(contracts.CreateFilterInput{TagIDs: []int64{1}}))
	})
	t.Run("exclude_tag_ids", func(t *testing.T) {
		assert.True(t, hasAnyCriteria(contracts.CreateFilterInput{ExcludeTagIDs: []int64{1}}))
	})
	t.Run("cities", func(t *testing.T) {
		assert.True(t, hasAnyCriteria(contracts.CreateFilterInput{
			Cities: json.RawMessage(`[{"city":"Phoenix","state":"AZ"}]`),
		}))
	})
	t.Run("price_max_cents", func(t *testing.T) {
		cents := 2500
		assert.True(t, hasAnyCriteria(contracts.CreateFilterInput{PriceMaxCents: &cents}))
	})
}

// PSY-1864: a price_max_cents filter judges a show by ONE price. A door-only
// show must not read as "price unknown", because the matching predicate treats
// unknown as "cannot exclude" and would alert every user regardless of ceiling.
func TestEffectiveShowPriceCents(t *testing.T) {
	fl := func(f float64) *float64 { return &f }

	t.Run("no price recorded is genuinely unknown", func(t *testing.T) {
		assert.Nil(t, effectiveShowPriceCents(&catalogm.Show{}))
	})

	t.Run("advance price only", func(t *testing.T) {
		got := effectiveShowPriceCents(&catalogm.Show{Price: fl(12.5)})
		assert.Equal(t, 1250, *got)
	})

	t.Run("door price only falls back rather than reading as unknown", func(t *testing.T) {
		got := effectiveShowPriceCents(&catalogm.Show{DoorPrice: fl(40)})
		if assert.NotNil(t, got, "a door-only show has a KNOWN price") {
			assert.Equal(t, 4000, *got)
		}
	})

	t.Run("both known keeps the advance price", func(t *testing.T) {
		got := effectiveShowPriceCents(&catalogm.Show{Price: fl(35), DoorPrice: fl(40)})
		assert.Equal(t, 3500, *got, "pre-existing behavior; changing it is a product decision")
	})

	t.Run("a free show is a known zero, not silence", func(t *testing.T) {
		got := effectiveShowPriceCents(&catalogm.Show{Price: fl(0)})
		if assert.NotNil(t, got) {
			assert.Equal(t, 0, *got)
		}
	})

	t.Run("a free door is a known zero too", func(t *testing.T) {
		got := effectiveShowPriceCents(&catalogm.Show{DoorPrice: fl(0)})
		if assert.NotNil(t, got) {
			assert.Equal(t, 0, *got)
		}
	})
}

func TestToInt64Array(t *testing.T) {
	assert.Nil(t, toInt64Array(nil))
	assert.Nil(t, toInt64Array([]int64{}))
	assert.Equal(t, pq.Int64Array{1, 2, 3}, toInt64Array([]int64{1, 2, 3}))
}

func TestFilterUnsubscribeSignature(t *testing.T) {
	secret := "test-secret"
	filterID := uint(42)

	sig := ComputeFilterUnsubscribeSignature(filterID, secret)
	assert.NotEmpty(t, sig)

	assert.True(t, VerifyFilterUnsubscribeSignature(filterID, sig, secret))
	assert.False(t, VerifyFilterUnsubscribeSignature(filterID, "wrong-sig", secret))
	assert.False(t, VerifyFilterUnsubscribeSignature(99, sig, secret))
}

func TestPickDeliveryMatch(t *testing.T) {
	const managed, user = notificationm.FilterSourceManaged, notificationm.FilterSourceUser
	for name, tc := range map[string]struct {
		matches []filterMatch
		want    uint
	}{
		"managed with email beats an earlier custom one with email": {
			[]filterMatch{{FilterID: 1, Source: user, NotifyEmail: true}, {FilterID: 2, Source: managed, NotifyEmail: true}}, 2},
		"custom with email beats an earlier managed one without": {
			[]filterMatch{{FilterID: 1, Source: managed}, {FilterID: 2, Source: user, NotifyEmail: true}}, 2},
		"managed wins when none has email": {
			[]filterMatch{{FilterID: 1, Source: user}, {FilterID: 2, Source: managed}}, 2},
		"first of the custom ones otherwise": {
			[]filterMatch{{FilterID: 1, Source: user}, {FilterID: 2, Source: user}}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			if got := pickDeliveryMatch(tc.matches).FilterID; got != tc.want {
				t.Errorf("picked filter %d, want %d", got, tc.want)
			}
		})
	}
}

func TestGenerateFilterUnsubscribeURL(t *testing.T) {
	url := GenerateFilterUnsubscribeURL("https://example.com", 42, "secret")
	assert.Contains(t, url, "https://example.com/unsubscribe/filter/42")
	assert.Contains(t, url, "sig=")
}

// PSY-595: comment-driven notification helpers (pure-go, no DB needed)

func TestCommentEntityPathAndTable(t *testing.T) {
	cases := []struct {
		in          string
		wantPath    string
		wantTable   string
		wantNameCol string
		wantOK      bool
	}{
		{"artist", "artists", "artists", "name", true},
		{"venue", "venues", "venues", "name", true},
		{"show", "shows", "shows", "title", true},
		{"release", "releases", "releases", "title", true},
		{"label", "labels", "labels", "name", true},
		{"festival", "festivals", "festivals", "name", true},
		{"collection", "collections", "collections", "title", true},
		{"", "", "", "", false},
		{"bogus_type", "", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			p, table, col, ok := commentEntityPathAndTable(c.in)
			assert.Equal(t, c.wantOK, ok)
			assert.Equal(t, c.wantPath, p)
			assert.Equal(t, c.wantTable, table)
			assert.Equal(t, c.wantNameCol, col)
		})
	}
}

func TestUniqueCommentIDs(t *testing.T) {
	entries := []contracts.NotificationLogEntry{
		{EntityType: "comment_reply", EntityID: 1},
		{EntityType: "comment_mention", EntityID: 2},
		{EntityType: "comment_reply", EntityID: 1}, // dup
		{EntityType: "show", EntityID: 999},        // non-comment
		{EntityType: "comment_reply", EntityID: 3},
	}
	ids := uniqueCommentIDs(entries)
	assert.ElementsMatch(t, []uint{1, 2, 3}, ids)
}

func TestBuildFilterEmailHTML(t *testing.T) {
	html, err := buildFilterEmailHTML("PHX punk shows", "Deafheaven at Rebel Lounge", "Monday, March 15, 2026", "The Rebel Lounge", "Deafheaven, Touche Amore", "$25", "https://example.com/shows/1", "https://example.com/unsubscribe/filter/1")
	require.NoError(t, err)
	assert.Contains(t, html, "PHX punk shows")
	assert.Contains(t, html, "Deafheaven at Rebel Lounge")
	assert.Contains(t, html, "Monday, March 15, 2026")
	assert.Contains(t, html, "The Rebel Lounge")
	assert.Contains(t, html, "Deafheaven, Touche Amore")
	assert.Contains(t, html, "$25")
	assert.Contains(t, html, "https://example.com/shows/1")
	assert.Contains(t, html, "https://example.com/unsubscribe/filter/1")
}

func TestMatchAndNotify_NilShow(t *testing.T) {
	svc := &NotificationFilterService{db: &gorm.DB{}}
	err := svc.MatchAndNotify(nil)
	assert.NoError(t, err)
}

// =============================================================================
// INTEGRATION TESTS (Testcontainer PostgreSQL)
// =============================================================================

type NotificationFilterSuite struct {
	suite.Suite
	db     *gorm.DB
	testDB *testutil.TestDatabase
	svc    *NotificationFilterService
}

// testBackendURL is the backend origin the suites' services are built with,
// so a minted unsubscribe URL can be checked for its host.
const testBackendURL = "https://api.example.test"

func TestNotificationFilterSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	suite.Run(t, new(NotificationFilterSuite))
}

func (s *NotificationFilterSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB

	// Use a mock email service
	s.svc = NewNotificationFilterService(s.testDB.DB, &mockEmailService{}, "test-secret", "http://localhost:3000", testBackendURL)
}

func (s *NotificationFilterSuite) TearDownTest() {
	// Clean up test data between tests
	s.db.Exec("DELETE FROM notification_log")
	s.db.Exec("DELETE FROM notification_filters")
	// Cascades from the shows/venues deletes below, but named explicitly: a
	// batch membership surviving into the next test would silently change what
	// its flush finds, and "cleaned by someone else's cascade" is not a property
	// worth depending on.
	s.db.Exec("DELETE FROM venue_show_alert_batch")
	s.db.Exec("DELETE FROM artist_release_alert_batch")
	s.db.Exec("DELETE FROM label_release_alert_batch")
	s.db.Exec("DELETE FROM labels")
	s.db.Exec("DELETE FROM artist_releases")
	s.db.Exec("DELETE FROM release_external_links")
	s.db.Exec("DELETE FROM releases")
	s.db.Exec("DELETE FROM user_bookmarks")
	s.db.Exec("DELETE FROM scenes")
	s.db.Exec("DELETE FROM show_artists")
	s.db.Exec("DELETE FROM show_venues")
	s.db.Exec("DELETE FROM shows")
	s.db.Exec("DELETE FROM artists")
	s.db.Exec("DELETE FROM venues")
	s.db.Exec("DELETE FROM users")
}

func (s *NotificationFilterSuite) TearDownSuite() {
	s.testDB.Cleanup()
}

// createTestUser creates a user for testing.
func (s *NotificationFilterSuite) createTestUser() uint {
	email := fmt.Sprintf("test-%d@example.com", time.Now().UnixNano())
	firstName := "Test"
	lastName := "User"
	user := authm.User{
		Email:     &email,
		FirstName: &firstName,
		LastName:  &lastName,
	}
	s.Require().NoError(s.db.Create(&user).Error)
	return user.ID
}

// createTestArtist creates an artist for testing.
func (s *NotificationFilterSuite) createTestArtist(name string) uint {
	slug := name
	artist := catalogm.Artist{Name: name, Slug: &slug}
	s.Require().NoError(s.db.Create(&artist).Error)
	return artist.ID
}

// createTestVenue creates a venue for testing.
func (s *NotificationFilterSuite) createTestVenue(name string) uint {
	slug := name
	venue := catalogm.Venue{Name: name, Slug: &slug, City: "Phoenix", State: "AZ"}
	s.Require().NoError(s.db.Create(&venue).Error)
	return venue.ID
}

func (s *NotificationFilterSuite) createTestLabel(name string) uint {
	slug := name
	label := catalogm.Label{Name: name, Slug: &slug}
	s.Require().NoError(s.db.Create(&label).Error)
	return label.ID
}

// createEmailFilter creates a custom alert for one artist with email on.
func (s *NotificationFilterSuite) createEmailFilter(userID uint, name string, artistID uint) uint {
	filter, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:        name,
		ArtistIDs:   []int64{int64(artistID)},
		NotifyEmail: true,
		NotifyInApp: true,
	})
	s.Require().NoError(err)
	return filter.ID
}

func (s *NotificationFilterSuite) createTestTag(name string) uint {
	tag := catalogm.Tag{Name: name, Slug: name}
	s.Require().NoError(s.db.Create(&tag).Error)
	return tag.ID
}

// createTestShow creates a show for testing.
func (s *NotificationFilterSuite) createTestShow(title string, artistIDs []uint, venueIDs []uint) uint {
	city := "Phoenix"
	state := "AZ"
	slug := title
	price := 25.0
	show := catalogm.Show{
		Title:     title,
		Slug:      &slug,
		EventDate: time.Now().Add(24 * time.Hour),
		City:      &city,
		State:     &state,
		Price:     &price,
		Status:    catalogm.ShowStatusApproved,
	}
	s.Require().NoError(s.db.Create(&show).Error)

	for _, id := range artistIDs {
		s.Require().NoError(s.db.Exec("INSERT INTO show_artists (show_id, artist_id, position) VALUES (?, ?, 0)", show.ID, id).Error)
	}
	for _, id := range venueIDs {
		s.Require().NoError(s.db.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", show.ID, id).Error)
	}

	return show.ID
}

func (s *NotificationFilterSuite) TestShowEmailContent_NamesTheTextOnlyBill() {
	showID := s.createTestShow("Film Music Live", nil, []uint{s.createTestVenue("Valley Bar")})
	s.Require().NoError(s.db.Create(&catalogm.ShowTextAct{ShowID: showID, ActName: "Tribute Band"}).Error)
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)
	s.Equal("Tribute Band", s.svc.showEmailContent(&show).artistText)
}

// An inbox row links by path alone; a mail client needs the site in front.
func (s *NotificationFilterSuite) TestShowEmailContent_LinksWithTheSiteAddress() {
	showID := s.createTestShow("Film Music Live", nil, nil)
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)
	slug := "film-music-live"
	show.Slug = &slug
	s.Equal("http://localhost:3000/shows/film-music-live", s.svc.showEmailContent(&show).showURL)
	show.Slug = nil
	s.Equal(fmt.Sprintf("http://localhost:3000/shows/%d", showID), s.svc.showEmailContent(&show).showURL)
}

// The price line in an ALERT EMAIL, which one function feeds to two of them:
// the filter alert and the artist-follow alert.
//
// It used to render show.Price alone with "$%.0f", so a $35/$40 show emailed
// "$35", a door-only show emailed no price at all, and a FREE show emailed "$0".
// An email is the ICS feed's twin for the reason that made this urgent: it lands
// in an inbox and stays there, so its number outlives the page view and is what
// the reader budgets against.
//
// This is price DATA formatting, not alert promise copy: the surrounding
// sentences the alerts-program tests pin are untouched.
func (s *NotificationFilterSuite) TestShowEmailContent_RendersTheAdvanceDoorSplit() {
	price := func(v float64) *float64 { return &v }

	cases := []struct {
		name          string
		advance, door *float64
		want          string
	}{
		{name: "a split price shows both halves", advance: price(35), door: price(40), want: "$35/$40"},
		{name: "a door-only show is not priceless", door: price(15), want: "$15"},
		{name: "a free show says Free, not $0", advance: price(0), want: "Free"},
		{name: "no recorded price claims nothing", want: ""},
	}

	for _, tc := range cases {
		s.Run(tc.name, func() {
			showID := s.createTestShow("Email Price "+tc.name, nil, nil)
			s.Require().NoError(s.db.Model(&catalogm.Show{}).Where("id = ?", showID).
				Updates(map[string]interface{}{"price": tc.advance, "door_price": tc.door}).Error)

			var show catalogm.Show
			s.Require().NoError(s.db.First(&show, showID).Error)

			s.Equal(tc.want, s.svc.showEmailContent(&show).priceText)
		})
	}
}

// --- CRUD Tests ---

func (s *NotificationFilterSuite) TestCreateFilter() {
	userID := s.createTestUser()

	filter, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:        "PHX punk shows",
		ArtistIDs:   []int64{1, 2},
		VenueIDs:    []int64{3},
		NotifyEmail: true,
		NotifyInApp: true,
	})
	s.Require().NoError(err)
	s.Assert().NotZero(filter.ID)
	s.Assert().Equal("PHX punk shows", filter.Name)
	s.Assert().True(filter.IsActive)
	s.Assert().Equal(pq.Int64Array{1, 2}, filter.ArtistIDs)
	s.Assert().Equal(pq.Int64Array{3}, filter.VenueIDs)
	s.Assert().True(filter.NotifyEmail)
	s.Assert().True(filter.NotifyInApp)
	s.Assert().False(filter.NotifyPush)
}

// Reads the row back: Create can rewrite a false boolean on its way in.
func (s *NotificationFilterSuite) TestCreateFilter_StoresEmailSwitchAsGiven() {
	userID := s.createTestUser()

	for _, notifyEmail := range []bool{false, true} {
		created, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
			Name:        fmt.Sprintf("email %t", notifyEmail),
			ArtistIDs:   []int64{1},
			NotifyEmail: notifyEmail,
			NotifyInApp: true,
		})
		s.Require().NoError(err)

		stored, err := s.svc.GetFilter(userID, created.ID)
		s.Require().NoError(err)
		s.Assert().Equal(notifyEmail, stored.NotifyEmail)
		s.Assert().True(stored.NotifyInApp)
	}
}

func (s *NotificationFilterSuite) TestCreateFilter_NoCriteria() {
	userID := s.createTestUser()

	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name: "Empty filter",
	})
	s.Assert().Error(err)
	s.Assert().Contains(err.Error(), "at least one filter criteria")
}

func (s *NotificationFilterSuite) TestCreateFilter_WithCities() {
	userID := s.createTestUser()

	cities := json.RawMessage(`[{"city":"Phoenix","state":"AZ"}]`)
	filter, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:   "PHX filter",
		Cities: cities,
	})
	s.Require().NoError(err)
	s.Assert().NotNil(filter.Cities)
}

func (s *NotificationFilterSuite) TestCreateFilter_WithPriceMax() {
	userID := s.createTestUser()

	cents := 2500
	filter, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:          "Cheap shows",
		PriceMaxCents: &cents,
	})
	s.Require().NoError(err)
	s.Assert().NotNil(filter.PriceMaxCents)
	s.Assert().Equal(2500, *filter.PriceMaxCents)
}

func (s *NotificationFilterSuite) TestCreateFilter_MaxLimit() {
	userID := s.createTestUser()

	// Create max filters
	for i := 0; i < maxFiltersPerUser; i++ {
		_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
			Name:      fmt.Sprintf("Filter %d", i),
			ArtistIDs: []int64{int64(i + 1)},
		})
		s.Require().NoError(err)
	}

	// One more should fail
	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "One too many",
		ArtistIDs: []int64{99},
	})
	s.Assert().Error(err)
	s.Assert().Contains(err.Error(), "maximum of")
}

func (s *NotificationFilterSuite) TestGetUserFilters() {
	userID := s.createTestUser()

	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Filter 1",
		ArtistIDs: []int64{1},
	})
	s.Require().NoError(err)

	_, err = s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:     "Filter 2",
		VenueIDs: []int64{2},
	})
	s.Require().NoError(err)

	filters, err := s.svc.GetUserFilters(userID)
	s.Require().NoError(err)
	s.Assert().Len(filters, 2)
}

func (s *NotificationFilterSuite) TestGetFilter() {
	userID := s.createTestUser()

	created, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "My filter",
		ArtistIDs: []int64{1},
	})
	s.Require().NoError(err)

	filter, err := s.svc.GetFilter(userID, created.ID)
	s.Require().NoError(err)
	s.Assert().Equal(created.ID, filter.ID)
	s.Assert().Equal("My filter", filter.Name)
}

func (s *NotificationFilterSuite) TestGetFilter_WrongUser() {
	userID1 := s.createTestUser()
	userID2 := s.createTestUser()

	created, err := s.svc.CreateFilter(userID1, contracts.CreateFilterInput{
		Name:      "Private filter",
		ArtistIDs: []int64{1},
	})
	s.Require().NoError(err)

	_, err = s.svc.GetFilter(userID2, created.ID)
	s.Assert().Error(err)
	s.Assert().Contains(err.Error(), "filter not found")
}

func (s *NotificationFilterSuite) TestUpdateFilter() {
	userID := s.createTestUser()

	created, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Original",
		ArtistIDs: []int64{1},
	})
	s.Require().NoError(err)

	newName := "Updated"
	isActive := false
	updated, err := s.svc.UpdateFilter(userID, created.ID, contracts.UpdateFilterInput{
		Name:     &newName,
		IsActive: &isActive,
	})
	s.Require().NoError(err)
	s.Assert().Equal("Updated", updated.Name)
	s.Assert().False(updated.IsActive)
}

func (s *NotificationFilterSuite) TestUpdateFilter_WrongUser() {
	userID1 := s.createTestUser()
	userID2 := s.createTestUser()

	created, err := s.svc.CreateFilter(userID1, contracts.CreateFilterInput{
		Name:      "Private filter",
		ArtistIDs: []int64{1},
	})
	s.Require().NoError(err)

	newName := "Stolen"
	_, err = s.svc.UpdateFilter(userID2, created.ID, contracts.UpdateFilterInput{
		Name: &newName,
	})
	s.Assert().Error(err)
	s.Assert().Contains(err.Error(), "filter not found")
}

func (s *NotificationFilterSuite) TestDeleteFilter() {
	userID := s.createTestUser()

	created, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "To delete",
		ArtistIDs: []int64{1},
	})
	s.Require().NoError(err)

	err = s.svc.DeleteFilter(userID, created.ID)
	s.Require().NoError(err)

	_, err = s.svc.GetFilter(userID, created.ID)
	s.Assert().Error(err)
}

func (s *NotificationFilterSuite) TestDeleteFilter_WrongUser() {
	userID1 := s.createTestUser()
	userID2 := s.createTestUser()

	created, err := s.svc.CreateFilter(userID1, contracts.CreateFilterInput{
		Name:      "Not yours",
		ArtistIDs: []int64{1},
	})
	s.Require().NoError(err)

	err = s.svc.DeleteFilter(userID2, created.ID)
	s.Assert().Error(err)
	s.Assert().Contains(err.Error(), "filter not found")
}

func (s *NotificationFilterSuite) TestDeleteFilter_NotFound() {
	userID := s.createTestUser()
	err := s.svc.DeleteFilter(userID, 99999)
	s.Assert().Error(err)
	s.Assert().Contains(err.Error(), "filter not found")
}

// --- Quick Create Tests ---

func (s *NotificationFilterSuite) TestQuickCreateFilter_Artist() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Deafheaven")

	filter, err := s.svc.QuickCreateFilter(userID, "artist", artistID)
	s.Require().NoError(err)
	s.Assert().Equal("Deafheaven shows", filter.Name)
	s.Assert().Equal(pq.Int64Array{int64(artistID)}, filter.ArtistIDs)
	s.Assert().Equal(notificationm.FilterSourceManaged, filter.Source)
}

func (s *NotificationFilterSuite) TestQuickCreateFilter_Venue() {
	userID := s.createTestUser()
	venueID := s.createTestVenue("rebel-lounge")

	filter, err := s.svc.QuickCreateFilter(userID, "venue", venueID)
	s.Require().NoError(err)
	s.Assert().Contains(filter.Name, "Shows at")
	s.Assert().Equal(pq.Int64Array{int64(venueID)}, filter.VenueIDs)
	s.Assert().Equal(notificationm.FilterSourceManaged, filter.Source)
}

func (s *NotificationFilterSuite) TestQuickCreateFilter_StartsWithEmailOffAndInAppOn() {
	userID := s.createTestUser()
	entities := map[string]uint{
		"artist": s.createTestArtist("Quiet Band"),
		"venue":  s.createTestVenue("quiet-room"),
		"label":  s.createTestLabel("Quiet Records"),
		"tag":    s.createTestTag("quiet"),
	}

	for entityType, entityID := range entities {
		created, err := s.svc.QuickCreateFilter(userID, entityType, entityID)
		s.Require().NoError(err, entityType)

		stored, err := s.svc.GetFilter(userID, created.ID)
		s.Require().NoError(err, entityType)
		s.Assert().False(stored.NotifyEmail, entityType)
		s.Assert().True(stored.NotifyInApp, entityType)
	}
}

func (s *NotificationFilterSuite) TestQuickCreateFilter_Idempotent() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Idempotent Band")

	first, err := s.svc.QuickCreateFilter(userID, "artist", artistID)
	s.Require().NoError(err)
	second, err := s.svc.QuickCreateFilter(userID, "artist", artistID)
	s.Require().NoError(err)
	s.Assert().Equal(first.ID, second.ID)

	var count int64
	s.db.Model(&notificationm.NotificationFilter{}).Where("user_id = ?", userID).Count(&count)
	s.Assert().Equal(int64(1), count)
}

func (s *NotificationFilterSuite) TestQuickCreateFilter_DoesNotCollideWithUserFilter() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Shared Band")

	userFilter, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Advanced with artist",
		ArtistIDs: []int64{int64(artistID)},
		VenueIDs:  []int64{99},
	})
	s.Require().NoError(err)
	s.Assert().Equal(notificationm.FilterSourceUser, userFilter.Source)

	managed, err := s.svc.QuickCreateFilter(userID, "artist", artistID)
	s.Require().NoError(err)
	s.Assert().Equal(notificationm.FilterSourceManaged, managed.Source)
	s.Assert().NotEqual(userFilter.ID, managed.ID)

	var count int64
	s.db.Model(&notificationm.NotificationFilter{}).Where("user_id = ?", userID).Count(&count)
	s.Assert().Equal(int64(2), count)
}

func (s *NotificationFilterSuite) TestUpdateFilter_PromotesManagedToUser() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Promote Me")

	managed, err := s.svc.QuickCreateFilter(userID, "artist", artistID)
	s.Require().NoError(err)
	s.Assert().Equal(notificationm.FilterSourceManaged, managed.Source)

	name := "Edited in settings"
	updated, err := s.svc.UpdateFilter(userID, managed.ID, contracts.UpdateFilterInput{
		Name: &name,
	})
	s.Require().NoError(err)
	s.Assert().Equal(notificationm.FilterSourceUser, updated.Source)
}

func (s *NotificationFilterSuite) TestMatchAndNotify_ManagedAndUserOverlapOneNotification() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Overlap Band")
	venueID := s.createTestVenue("overlap-venue")

	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "User advanced",
		ArtistIDs: []int64{int64(artistID)},
	})
	s.Require().NoError(err)

	managed, err := s.svc.QuickCreateFilter(userID, "artist", artistID)
	s.Require().NoError(err)

	showID := s.createTestShow("Overlap show", []uint{artistID}, []uint{venueID})
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)

	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	var logs []notificationm.NotificationLog
	s.Require().NoError(s.db.Where("user_id = ? AND entity_id = ?", userID, showID).Find(&logs).Error)
	s.Require().Len(logs, 1)
	s.Require().NotNil(logs[0].FilterID)
	s.Assert().Equal(managed.ID, *logs[0].FilterID)
}

func (s *NotificationFilterSuite) TestQuickCreateFilter_InvalidType() {
	userID := s.createTestUser()
	_, err := s.svc.QuickCreateFilter(userID, "show", 1)
	s.Assert().Error(err)
	s.Assert().Contains(err.Error(), "invalid entity type")
}

// --- Matching Tests ---

func (s *NotificationFilterSuite) TestMatchAndNotify_ArtistMatch() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Deafheaven")
	venueID := s.createTestVenue("rebel-lounge")

	// Create a filter matching this artist
	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:        "Deafheaven shows",
		ArtistIDs:   []int64{int64(artistID)},
		NotifyEmail: true,
	})
	s.Require().NoError(err)

	// Create a show with the artist
	showID := s.createTestShow("Deafheaven live", []uint{artistID}, []uint{venueID})

	// Get the show model
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)

	// Run matching
	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	// Verify notification log entry was created
	var count int64
	s.db.Model(&notificationm.NotificationLog{}).
		Where("user_id = ? AND entity_type = ? AND entity_id = ?", userID, "show", showID).
		Count(&count)
	s.Assert().Equal(int64(1), count)
}

// A quick alert still writes the inbox row, and sends no email until its
// switch is on.
func (s *NotificationFilterSuite) TestMatchAndNotify_QuickAlertReachesInboxWithoutEmail() {
	email := s.withCapturedEmail()
	userID := s.createTestUser()
	artistID := s.createTestArtist("Inbox Band")
	venueID := s.createTestVenue("inbox-room")
	_, err := s.svc.QuickCreateFilter(userID, "artist", artistID)
	s.Require().NoError(err)

	showID := s.createTestShow("Inbox show", []uint{artistID}, []uint{venueID})
	s.announce(showID)

	unread, err := s.svc.GetUnreadCount(inboxViewer(userID))
	s.Require().NoError(err)
	s.Assert().Equal(int64(1), unread)
	s.Assert().Empty(email.sent)
}

// The stored in-app flag is not read: an alert whose row has it off reaches the
// inbox like any other.
func (s *NotificationFilterSuite) TestMatchAndNotify_StoredInAppOffStillReachesInbox() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("In-app Off Band")
	venueID := s.createTestVenue("in-app-off-room")
	filterID := s.createEmailFilter(userID, "In-app off", artistID)
	off := false
	stored, err := s.svc.UpdateFilter(userID, filterID, contracts.UpdateFilterInput{NotifyInApp: &off})
	s.Require().NoError(err)
	s.Require().False(stored.NotifyInApp)

	s.announce(s.createTestShow("In-app off show", []uint{artistID}, []uint{venueID}))

	unread, err := s.svc.GetUnreadCount(inboxViewer(userID))
	s.Require().NoError(err)
	s.Assert().Equal(int64(1), unread)
}

// The API host serves the unsubscribe address; the site only forwards it.
func (s *NotificationFilterSuite) TestFilterEmail_UnsubscribeAddressIsOnTheAPIHost() {
	email := s.withCapturedEmail()
	userID := s.createTestUser()
	artistID := s.createTestArtist("Unsub Host Band")
	venueID := s.createTestVenue("unsub-host-room")
	filterID := s.createEmailFilter(userID, "Unsub host", artistID)

	s.announce(s.createTestShow("Unsub host show", []uint{artistID}, []uint{venueID}))

	s.Require().Len(email.sent, 1)
	want := GenerateFilterUnsubscribeURL(testBackendURL, filterID, "test-secret")
	s.Assert().Equal(want, email.sent[0].unsubscribeURL)
	s.Assert().Contains(email.sent[0].html, `href="`+want+`"`)
}

// Both alerts match one show and only one notification goes out, so the quick
// alert must not swallow the email the custom alert was set to send.
func (s *NotificationFilterSuite) TestMatchAndNotify_QuickAlertDoesNotSwallowCustomAlertEmail() {
	email := s.withCapturedEmail()
	userID := s.createTestUser()
	artistID := s.createTestArtist("Overlap Band")
	venueID := s.createTestVenue("overlap-room")
	_, err := s.svc.QuickCreateFilter(userID, "artist", artistID)
	s.Require().NoError(err)
	_, err = s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:        "Overlap custom",
		ArtistIDs:   []int64{int64(artistID)},
		NotifyEmail: true,
		NotifyInApp: true,
	})
	s.Require().NoError(err)

	showID := s.createTestShow("Overlap show", []uint{artistID}, []uint{venueID})
	s.announce(showID)

	s.Require().Len(email.sent, 1)
	s.Assert().Contains(email.sent[0].subject, "Overlap custom")
}

// The daily limit is on emails, so shows that only reached the inbox leave room
// for the alert whose email is on.
func (s *NotificationFilterSuite) TestDailyEmailCap_InboxOnlyMatchesDoNotSpendIt() {
	email := s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("cap-room")
	quiet := s.createTestArtist("Quiet Cap Band")
	loud := s.createTestArtist("Loud Cap Band")
	_, err := s.svc.QuickCreateFilter(userID, "artist", quiet)
	s.Require().NoError(err)
	s.createEmailFilter(userID, "Loud", loud)

	for i := 0; i < maxFilterEmailsPerDay+1; i++ {
		s.announce(s.createTestShow(fmt.Sprintf("Quiet %d", i), []uint{quiet}, []uint{venueID}))
	}
	s.Require().Empty(email.sent)

	s.announce(s.createTestShow("Loud show", []uint{loud}, []uint{venueID}))
	s.Require().Len(email.sent, 1)
}

func (s *NotificationFilterSuite) TestDailyEmailCap_StopsAfterTheLimitAndAfterSwitchingOneOff() {
	email := s.withCapturedEmail()
	userID := s.createTestUser()
	venueID := s.createTestVenue("limit-room")
	first := s.createTestArtist("First Limit Band")
	second := s.createTestArtist("Second Limit Band")
	firstFilter := s.createEmailFilter(userID, "First", first)
	s.createEmailFilter(userID, "Second", second)

	announceMany := func(name string, artistID uint) {
		for i := 0; i < maxFilterEmailsPerDay+2; i++ {
			s.announce(s.createTestShow(fmt.Sprintf("%s %d", name, i), []uint{artistID}, []uint{venueID}))
		}
	}

	announceMany("First", first)
	s.Require().Len(email.sent, maxFilterEmailsPerDay)

	// Another alert shares the limit and is stopped too.
	s.announce(s.createTestShow("Second over limit", []uint{second}, []uint{venueID}))
	s.Require().Len(email.sent, maxFilterEmailsPerDay)

	// Switching the first alert's email off does not take back what it sent today.
	off := false
	_, err := s.svc.UpdateFilter(userID, firstFilter, contracts.UpdateFilterInput{NotifyEmail: &off})
	s.Require().NoError(err)
	announceMany("Second", second)
	s.Assert().Len(email.sent, maxFilterEmailsPerDay)
}

func (s *NotificationFilterSuite) TestMatchAndNotify_VenueMatch() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Some Band")
	venueID := s.createTestVenue("the-rebel-lounge")

	// Create a filter matching this venue
	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:     "Rebel Lounge shows",
		VenueIDs: []int64{int64(venueID)},
	})
	s.Require().NoError(err)

	showID := s.createTestShow("Some Band live", []uint{artistID}, []uint{venueID})

	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)

	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	var count int64
	s.db.Model(&notificationm.NotificationLog{}).
		Where("user_id = ? AND entity_id = ?", userID, showID).
		Count(&count)
	s.Assert().Equal(int64(1), count)
}

func (s *NotificationFilterSuite) TestMatchAndNotify_NoMatch() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Other Band")
	venueID := s.createTestVenue("other-venue")

	// Create a filter for a different artist
	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Wrong artist",
		ArtistIDs: []int64{99999},
	})
	s.Require().NoError(err)

	showID := s.createTestShow("Other show", []uint{artistID}, []uint{venueID})

	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)

	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	var count int64
	s.db.Model(&notificationm.NotificationLog{}).
		Where("user_id = ?", userID).
		Count(&count)
	s.Assert().Zero(count)
}

func (s *NotificationFilterSuite) TestMatchAndNotify_InactiveFilterIgnored() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Band")
	venueID := s.createTestVenue("venue")

	// Create a filter then pause it
	filter, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Paused filter",
		ArtistIDs: []int64{int64(artistID)},
	})
	s.Require().NoError(err)

	// Pause (set is_active = false) — use GORM directly since PauseFilter doesn't check user
	s.db.Model(&notificationm.NotificationFilter{}).Where("id = ?", filter.ID).Update("is_active", false)

	showID := s.createTestShow("Show", []uint{artistID}, []uint{venueID})
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)

	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	var count int64
	s.db.Model(&notificationm.NotificationLog{}).Where("user_id = ?", userID).Count(&count)
	s.Assert().Zero(count)
}

func (s *NotificationFilterSuite) TestMatchAndNotify_Deduplication() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Band2")
	venueID := s.createTestVenue("venue2")

	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Dedup test",
		ArtistIDs: []int64{int64(artistID)},
	})
	s.Require().NoError(err)

	showID := s.createTestShow("Show2", []uint{artistID}, []uint{venueID})
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)

	// First match — should create notification
	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	// Second match — should NOT create duplicate notification
	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	var count int64
	s.db.Model(&notificationm.NotificationLog{}).Where("user_id = ? AND entity_id = ?", userID, showID).Count(&count)
	s.Assert().Equal(int64(1), count, "should not create duplicate notification")
}

func (s *NotificationFilterSuite) TestMatchAndNotify_MultipleFiltersOneShow() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Band3")
	venueID := s.createTestVenue("venue3")

	// Two filters that both match the same show
	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Artist filter",
		ArtistIDs: []int64{int64(artistID)},
	})
	s.Require().NoError(err)

	_, err = s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:     "Venue filter",
		VenueIDs: []int64{int64(venueID)},
	})
	s.Require().NoError(err)

	showID := s.createTestShow("Show3", []uint{artistID}, []uint{venueID})
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)

	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	// Both filters match, but the user gets one notification (PSY-1467)
	var count int64
	s.db.Model(&notificationm.NotificationLog{}).Where("user_id = ? AND entity_id = ?", userID, showID).Count(&count)
	s.Assert().Equal(int64(1), count)

	// Both filters still get their match metadata bumped
	var filters []notificationm.NotificationFilter
	s.Require().NoError(s.db.Where("user_id = ?", userID).Find(&filters).Error)
	s.Require().Len(filters, 2)
	for _, f := range filters {
		s.Assert().Equal(1, f.MatchCount)
		s.Assert().NotNil(f.LastMatchedAt)
	}
}

func (s *NotificationFilterSuite) TestMatchAndNotify_UpdatesMatchCount() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Band4")
	venueID := s.createTestVenue("venue4")

	filter, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Count test",
		ArtistIDs: []int64{int64(artistID)},
	})
	s.Require().NoError(err)
	s.Assert().Equal(0, filter.MatchCount)

	showID := s.createTestShow("Show4", []uint{artistID}, []uint{venueID})
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)

	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	// Reload filter and check match count
	updated, err := s.svc.GetFilter(userID, filter.ID)
	s.Require().NoError(err)
	s.Assert().Equal(1, updated.MatchCount)
	s.Assert().NotNil(updated.LastMatchedAt)
}

func (s *NotificationFilterSuite) TestMatchAndNotify_ANDLogicAcrossCriteria() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("Band5")
	venueID1 := s.createTestVenue("venue5a")
	venueID2 := s.createTestVenue("venue5b")

	// Filter requires BOTH this artist AND this venue
	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Specific combo",
		ArtistIDs: []int64{int64(artistID)},
		VenueIDs:  []int64{int64(venueID1)},
	})
	s.Require().NoError(err)

	// Show at wrong venue — should NOT match
	showID := s.createTestShow("Show5", []uint{artistID}, []uint{venueID2})
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)

	err = s.svc.MatchAndNotify(&show)
	s.Require().NoError(err)

	var count int64
	s.db.Model(&notificationm.NotificationLog{}).Where("user_id = ?", userID).Count(&count)
	s.Assert().Zero(count, "should not match when venue doesn't overlap")
}

// --- Batch Matching ---

func (s *NotificationFilterSuite) TestMatchAndNotifyBatch() {
	userID := s.createTestUser()
	artistID := s.createTestArtist("BatchBand")
	venueID := s.createTestVenue("batch-venue")

	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "Batch test",
		ArtistIDs: []int64{int64(artistID)},
	})
	s.Require().NoError(err)

	showID1 := s.createTestShow("Batch1", []uint{artistID}, []uint{venueID})
	showID2 := s.createTestShow("Batch2", []uint{artistID}, []uint{venueID})

	var show1, show2 catalogm.Show
	s.Require().NoError(s.db.First(&show1, showID1).Error)
	s.Require().NoError(s.db.First(&show2, showID2).Error)

	err = s.svc.MatchAndNotifyBatch([]catalogm.Show{show1, show2})
	s.Require().NoError(err)

	var count int64
	s.db.Model(&notificationm.NotificationLog{}).Where("user_id = ?", userID).Count(&count)
	s.Assert().Equal(int64(2), count)
}

// --- Notification Log ---

func (s *NotificationFilterSuite) TestGetUserNotifications() {
	userID := s.createTestUser()

	// Insert some notification log entries directly, against REAL approved
	// shows: a show-typed row whose entity_id names no visible show is
	// suppressed at read time now (PSY-1983), so bare ids would read back empty.
	for i := 0; i < 3; i++ {
		s.db.Create(&notificationm.NotificationLog{
			UserID:     userID,
			EntityType: "show",
			EntityID:   s.createTestShow(fmt.Sprintf("Inbox Show %d", i), nil, nil),
			Channel:    "email",
			SentAt:     time.Now().UTC(),
		})
	}

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 10, 0)
	s.Require().NoError(err)
	s.Assert().Len(entries, 3)
}

// TestShowFilterRow_PulledShowLeavesTheInbox covers the third and last
// show-carrying row family: entity_type='show', written by the show-filter
// matcher and the scene-follow fan-out with the SHOW id in entity_id (PSY-1983).
//
// The API sends no title for these rows, which is why they are easy to dismiss.
// They still carry the withdrawn show's id, and for a scene-follow row
// filter_name is re-derived AT READ TIME from the show's current venues — so an
// ungated row keeps publishing which metro a private show is in, and follows it
// if the venue changes. GET /shows/{id} 404s the same caller, so leaving this
// open makes the two surfaces disagree about whether the show exists.
func (s *NotificationFilterSuite) TestShowFilterRow_PulledShowLeavesTheInbox() {
	userID := s.createTestUser()
	keep := s.createTestShow("Filter Still On", nil, nil)
	pulled := s.createTestShow("Filter Withdrawn", nil, nil)

	now := time.Now().UTC()
	s.Require().NoError(s.db.Create(&notificationm.NotificationLog{
		UserID: userID, EntityType: notificationm.NotificationEntityShow,
		EntityID: keep, Channel: "email", SentAt: now,
	}).Error)
	s.Require().NoError(s.db.Create(&notificationm.NotificationLog{
		UserID: userID, EntityType: notificationm.NotificationEntityShow,
		EntityID: pulled, Channel: "email", SentAt: now,
	}).Error)

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 2, "both rows are legitimate while the shows are approved")

	s.Require().NoError(s.db.Exec(
		`UPDATE shows SET status = 'private' WHERE id = ?`, pulled).Error)

	entries, err = s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 1, "the withdrawn show's row must drop out of the inbox")
	s.Equal(keep, entries[0].EntityID, "and it must be the withdrawn one that went")

	// The badge and mark-all are the other read sites; all three must agree or
	// the difference between them is a count of what was withheld.
	unread, err := s.svc.GetUnreadCount(inboxViewer(userID))
	s.Require().NoError(err)
	s.Equal(int64(1), unread)

	cleared, err := s.svc.MarkAllNotificationsRead(inboxViewer(userID))
	s.Require().NoError(err)
	s.Equal(int64(1), cleared)

	// MarkNotificationsRead(ids) is a DIFFERENT statement shape from mark-all —
	// an UPDATE whose WHERE carries the correlated EXISTS — so it can break on
	// its own. Naming the suppressed row's id explicitly must still be refused:
	// otherwise updated_count becomes an integer oracle for how many gated rows
	// the account holds, and the row is marked read, defeating the "republish
	// restores them UNREAD" promise this ticket chose as its disposition.
	var pulledRow notificationm.NotificationLog
	s.Require().NoError(s.db.Where("user_id = ? AND entity_id = ?", userID, pulled).
		First(&pulledRow).Error)
	updated, err := s.svc.MarkNotificationsRead(inboxViewer(userID), []uint{pulledRow.ID})
	s.Require().NoError(err)
	s.Equal(int64(0), updated, "naming a suppressed row by id must not flip it or count it")

	var stillUnread int64
	s.Require().NoError(s.db.Model(&notificationm.NotificationLog{}).
		Where("id = ? AND read_at IS NULL", pulledRow.ID).Count(&stillUnread).Error)
	s.Equal(int64(1), stillUnread, "the suppressed row must still be unread when the show returns")

	// The submitter still reads their own withdrawn show, matching the detail
	// route, and republishing restores the row for everyone.
	s.Require().NoError(s.db.Exec(
		`UPDATE shows SET submitted_by = ? WHERE id = ?`, userID, pulled).Error)
	entries, err = s.svc.GetUserNotifications(inboxViewer(userID), 20, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 2, "the submitter reads their own withdrawn show")
}

// TestGetUserNotifications_EnrichesRequestFulfillment verifies request-driven
// rows (entity_type=request_fulfillment_proposed, entity_id=request_id) get
// their request_title + request_url populated for the bell/inbox UI. PSY-890.
func (s *NotificationFilterSuite) TestGetUserNotifications_EnrichesRequestFulfillment() {
	userID := s.createTestUser()

	req := communitym.Request{
		Title:       "Add Local Band XYZ",
		EntityType:  "artist",
		Status:      communitym.RequestStatusPendingFulfillment,
		RequesterID: &userID,
	}
	s.Require().NoError(s.db.Create(&req).Error)

	s.Require().NoError(s.db.Create(&notificationm.NotificationLog{
		UserID:     userID,
		EntityType: notificationm.NotificationEntityRequestFulfillmentProposed,
		EntityID:   req.ID,
		Channel:    notificationm.NotificationChannelInApp,
		SentAt:     time.Now().UTC(),
	}).Error)

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 10, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)

	e := entries[0]
	s.Assert().Equal(notificationm.NotificationEntityRequestFulfillmentProposed, e.EntityType)
	s.Assert().Equal("Add Local Band XYZ", e.RequestTitle)
	s.Assert().Equal(fmt.Sprintf("/requests/%d", req.ID), e.RequestURL)
}

// TestGetUserNotifications_RequestFulfillment_DeletedRequest verifies a
// request_fulfillment_proposed row whose underlying request no longer exists
// enriches to empty fields with NO error — the inbox degrades to a plain line
// rather than crashing the request. PSY-890.
func (s *NotificationFilterSuite) TestGetUserNotifications_RequestFulfillment_DeletedRequest() {
	userID := s.createTestUser()

	// notification_log row pointing at a request_id that does not exist.
	s.Require().NoError(s.db.Create(&notificationm.NotificationLog{
		UserID:     userID,
		EntityType: notificationm.NotificationEntityRequestFulfillmentProposed,
		EntityID:   999999, // no such request
		Channel:    notificationm.NotificationChannelInApp,
		SentAt:     time.Now().UTC(),
	}).Error)

	entries, err := s.svc.GetUserNotifications(inboxViewer(userID), 10, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)

	e := entries[0]
	s.Assert().Equal(notificationm.NotificationEntityRequestFulfillmentProposed, e.EntityType)
	s.Assert().Empty(e.RequestTitle, "deleted request leaves title empty")
	s.Assert().Empty(e.RequestURL, "deleted request leaves url empty")
}

func (s *NotificationFilterSuite) TestGetUnreadCount() {
	userID := s.createTestUser()
	// Real APPROVED shows, because a show-typed row whose entity_id names no
	// visible show is suppressed at read time now (PSY-1983). Bare ids used to
	// work only because nothing checked.
	showA := s.createTestShow("Unread A", nil, nil)
	showB := s.createTestShow("Unread B", nil, nil)
	showC := s.createTestShow("Unread C", nil, nil)

	// 2 unread, 1 read
	s.db.Create(&notificationm.NotificationLog{UserID: userID, EntityType: "show", EntityID: showA, Channel: "email", SentAt: time.Now().UTC()})
	s.db.Create(&notificationm.NotificationLog{UserID: userID, EntityType: "show", EntityID: showB, Channel: "email", SentAt: time.Now().UTC()})
	now := time.Now().UTC()
	s.db.Create(&notificationm.NotificationLog{UserID: userID, EntityType: "show", EntityID: showC, Channel: "email", SentAt: time.Now().UTC(), ReadAt: &now})

	count, err := s.svc.GetUnreadCount(inboxViewer(userID))
	s.Require().NoError(err)
	s.Assert().Equal(int64(2), count)
}

// --- MarkNotificationsRead (PSY-595) ---

func (s *NotificationFilterSuite) TestMarkNotificationsRead_All() {
	userID := s.createTestUser()
	now := time.Now().UTC()
	showA := s.createTestShow("Mark All A", nil, nil)
	showB := s.createTestShow("Mark All B", nil, nil)
	showC := s.createTestShow("Mark All C", nil, nil)
	s.db.Create(&notificationm.NotificationLog{UserID: userID, EntityType: "show", EntityID: showA, Channel: "email", SentAt: now})
	s.db.Create(&notificationm.NotificationLog{UserID: userID, EntityType: "show", EntityID: showB, Channel: "email", SentAt: now})
	s.db.Create(&notificationm.NotificationLog{UserID: userID, EntityType: "show", EntityID: showC, Channel: "email", SentAt: now, ReadAt: &now})

	updated, err := s.svc.MarkAllNotificationsRead(inboxViewer(userID))
	s.Require().NoError(err)
	s.Assert().Equal(int64(2), updated, "only 2 unread should flip")

	count, err := s.svc.GetUnreadCount(inboxViewer(userID))
	s.Require().NoError(err)
	s.Assert().Equal(int64(0), count, "no unread should remain")
}

func (s *NotificationFilterSuite) TestMarkNotificationsRead_Specific() {
	userID := s.createTestUser()
	now := time.Now().UTC()
	row1 := notificationm.NotificationLog{UserID: userID, EntityType: "show", EntityID: s.createTestShow("Specific A", nil, nil), Channel: "email", SentAt: now}
	row2 := notificationm.NotificationLog{UserID: userID, EntityType: "show", EntityID: s.createTestShow("Specific B", nil, nil), Channel: "email", SentAt: now}
	row3 := notificationm.NotificationLog{UserID: userID, EntityType: "show", EntityID: s.createTestShow("Specific C", nil, nil), Channel: "email", SentAt: now}
	s.db.Create(&row1)
	s.db.Create(&row2)
	s.db.Create(&row3)

	updated, err := s.svc.MarkNotificationsRead(inboxViewer(userID), []uint{row1.ID, row2.ID})
	s.Require().NoError(err)
	s.Assert().Equal(int64(2), updated)

	count, err := s.svc.GetUnreadCount(inboxViewer(userID))
	s.Require().NoError(err)
	s.Assert().Equal(int64(1), count, "third row should still be unread")
}

func (s *NotificationFilterSuite) TestMarkNotificationsRead_Empty() {
	userID := s.createTestUser()
	updated, err := s.svc.MarkNotificationsRead(inboxViewer(userID), nil)
	s.Require().NoError(err)
	s.Assert().Equal(int64(0), updated)
}

func (s *NotificationFilterSuite) TestMarkNotificationsRead_OtherUserSkipped() {
	a := s.createTestUser()
	b := s.createTestUser()
	now := time.Now().UTC()

	rowA := notificationm.NotificationLog{UserID: a, EntityType: "show", EntityID: s.createTestShow("Other A", nil, nil), Channel: "email", SentAt: now}
	rowB := notificationm.NotificationLog{UserID: b, EntityType: "show", EntityID: s.createTestShow("Other B", nil, nil), Channel: "email", SentAt: now}
	s.db.Create(&rowA)
	s.db.Create(&rowB)

	// Try to mark B's row from A's user context — must be a no-op.
	updated, err := s.svc.MarkNotificationsRead(inboxViewer(a), []uint{rowB.ID})
	s.Require().NoError(err)
	s.Assert().Equal(int64(0), updated)

	// B's unread count untouched.
	count, err := s.svc.GetUnreadCount(inboxViewer(b))
	s.Require().NoError(err)
	s.Assert().Equal(int64(1), count)
}

// --- PauseFilter ---

func (s *NotificationFilterSuite) TestPauseFilter() {
	userID := s.createTestUser()

	filter, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:      "To pause",
		ArtistIDs: []int64{1},
	})
	s.Require().NoError(err)
	s.Assert().True(filter.IsActive)

	err = s.svc.PauseFilter(filter.ID)
	s.Require().NoError(err)

	paused, err := s.svc.GetFilter(userID, filter.ID)
	s.Require().NoError(err)
	s.Assert().False(paused.IsActive)
}

func (s *NotificationFilterSuite) TestPauseFilter_NotFound() {
	var filterErr *apperrors.NotificationFilterError
	s.Require().ErrorAs(s.svc.PauseFilter(99999), &filterErr)
	s.Assert().Equal(apperrors.CodeFilterNotFound, filterErr.Code)
}

// =============================================================================
// Mock Email Service
// =============================================================================

type mockEmailService struct {
	sendCalls int
}

func (m *mockEmailService) IsConfigured() bool                      { return true }
func (m *mockEmailService) SendVerificationEmail(_, _ string) error { return nil }
func (m *mockEmailService) SendMagicLinkEmail(_, _ string) error    { return nil }
func (m *mockEmailService) SendAccountRecoveryEmail(_ string, _ string, _ int) error {
	return nil
}
func (m *mockEmailService) SendPasswordResetEmail(_, _ string) error {
	return nil
}
func (m *mockEmailService) SendCalendarStepsEmail(_ string) error {
	return nil
}
func (m *mockEmailService) SendShowReminderEmail(_ string, _ string, _ string, _ string, _ contracts.LocalizedEventTime, _ []string) error {
	return nil
}
func (m *mockEmailService) SendFilterNotificationEmail(_, _, _, _ string) error {
	m.sendCalls++
	return nil
}
func (m *mockEmailService) SendTierPromotionEmail(_, _, _, _, _, _ string, _ []string) error {
	return nil
}
func (m *mockEmailService) SendTierDemotionEmail(_, _, _, _, _, _ string) error { return nil }
func (m *mockEmailService) SendTierDemotionWarningEmail(_, _, _ string, _, _ float64, _ string) error {
	return nil
}
func (m *mockEmailService) SendEditApprovedEmail(_, _, _, _, _, _ string) error { return nil }
func (m *mockEmailService) SendEditRejectedEmail(_, _, _, _, _, _ string) error { return nil }
func (m *mockEmailService) SendCommentNotification(_, _, _, _, _, _, _ string) error {
	return nil
}
func (m *mockEmailService) SendMentionNotification(_, _, _, _, _, _, _ string) error {
	return nil
}
func (m *mockEmailService) SendSceneDigestEmail(_ string, _ []contracts.SceneDigestGroup, _ string) error {
	return nil
}

func (m *mockEmailService) SendCollectionDigestEmail(_ string, _ []contracts.CollectionDigestGroup, _ string) error {
	return nil
}

// A comment notification names the commenter by the comment's own byline, so a
// purged commenter is "[deleted]" and unlinked.
func (s *NotificationFilterSuite) TestGetUserNotifications_PurgedCommenter() {
	readerID := s.createTestUser()
	commenterID := s.createTestUser()
	artist := catalogm.Artist{Name: "Purged Commenter Band"}
	s.Require().NoError(s.db.Create(&artist).Error)
	comment := engagementm.Comment{
		EntityType: engagementm.CommentEntityArtist, EntityID: artist.ID, Kind: engagementm.CommentKindComment,
		UserID: &commenterID, Body: "hello", BodyHTML: "<p>hello</p>", Visibility: engagementm.CommentVisibilityVisible,
	}
	s.Require().NoError(s.db.Create(&comment).Error)
	s.Require().NoError(s.db.Create(&notificationm.NotificationLog{
		UserID: readerID, EntityType: "comment_reply", EntityID: comment.ID,
		Channel: notificationm.NotificationChannelInApp, SentAt: time.Now().UTC(),
	}).Error)
	s.Require().NoError(s.db.Exec(`DELETE FROM users WHERE id = ?`, commenterID).Error)

	entries, err := s.svc.GetUserNotifications(inboxViewer(readerID), 10, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)
	s.Equal("[deleted]", entries[0].CommenterName)
	s.Empty(entries[0].CommenterUsername)
	s.Equal("hello", entries[0].CommentExcerpt)
	s.Equal(fmt.Sprintf("/artists/%d#comment-%d", artist.ID, comment.ID), entries[0].CommentURL)
}
