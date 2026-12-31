package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/testutil"
)

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type ShowServiceIntegrationTestSuite struct {
	suite.Suite
	testDB      *testutil.TestDatabase
	db          *gorm.DB
	showService *ShowService
}

func (suite *ShowServiceIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB

	suite.showService = NewShowService(suite.testDB.DB)
}

func (suite *ShowServiceIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

// TearDownTest cleans up data between tests for isolation
func (suite *ShowServiceIntegrationTestSuite) TearDownTest() {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	// Delete in FK-safe order
	_, _ = sqlDB.Exec("DELETE FROM user_bookmarks")
	_, _ = sqlDB.Exec("DELETE FROM show_artists")
	_, _ = sqlDB.Exec("DELETE FROM show_venues")
	_, _ = sqlDB.Exec("DELETE FROM shows")
	// artist_labels cascades off artists; labels must go afterwards on its own.
	_, _ = sqlDB.Exec("DELETE FROM artists")
	_, _ = sqlDB.Exec("DELETE FROM labels")
	_, _ = sqlDB.Exec("DELETE FROM venues")
	// entity_tags BEFORE users: its added_by_user_id carries a foreign key, so a
	// leftover tag row makes the users delete fail rather than the tag delete.
	// tags afterwards, because entity_tags points at it too.
	_, _ = sqlDB.Exec("DELETE FROM entity_tags")
	_, _ = sqlDB.Exec("DELETE FROM tags")
	// Loud, unlike its siblings above. A users delete that fails silently leaves
	// rows carrying the fixed usernames the attribution fixtures stamp, and the
	// next test to stamp one fails on a unique index several tests away from the
	// row that actually leaked. The error belongs to the test that leaked it.
	_, err = sqlDB.Exec("DELETE FROM users")
	suite.Require().NoError(err, "teardown: DELETE FROM users")
}

func TestShowServiceIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(ShowServiceIntegrationTestSuite))
}

// TestShowUpdatesToMap_NormalizesShowTimesToUTC pins the normalization at the
// only place it can be asserted deterministically: the map handed to GORM.
// Reading the columns back instead would assert the driver's session timezone,
// not the write path, because TIMESTAMPTZ round-trips an instant.
func TestShowUpdatesToMap_NormalizesShowTimesToUTC(t *testing.T) {
	eastern, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	doors := time.Date(2026, 6, 15, 19, 0, 0, 0, eastern)
	music := time.Date(2026, 6, 15, 20, 0, 0, 0, eastern)

	updates := showUpdatesToMap(&contracts.UpdateShowRequest{DoorsAt: contracts.NullableSet(doors), MusicAt: contracts.NullableSet(music)})

	for _, tc := range []struct {
		column string
		want   time.Time
	}{
		{"doors_at", doors},
		{"music_at", music},
	} {
		// Accept either a time.Time or a *time.Time: which one the map holds
		// is an implementation detail, the UTC normalization is the behavior.
		var got time.Time
		switch v := updates[tc.column].(type) {
		case time.Time:
			got = v
		case *time.Time:
			got = *v
		default:
			t.Fatalf("%s: expected a time in updates map, got %T", tc.column, updates[tc.column])
		}
		if got.Location() != time.UTC {
			t.Errorf("%s: expected UTC, got %s", tc.column, got.Location())
		}
		if !got.Equal(tc.want) {
			t.Errorf("%s: instant changed: got %s, want %s", tc.column, got, tc.want)
		}
	}
}

// TestShowUpdatesToMap_OmitsUnsetShowTimes guards the partial-update contract:
// an omitted time must not appear in the map at all, since a present key would
// write NULL and silently clear a stored value.
func TestShowUpdatesToMap_OmitsUnsetShowTimes(t *testing.T) {
	updates := showUpdatesToMap(&contracts.UpdateShowRequest{Title: stringPtr("x")})

	if _, ok := updates["doors_at"]; ok {
		t.Error("doors_at must be absent when not supplied")
	}
	if _, ok := updates["music_at"]; ok {
		t.Error("music_at must be absent when not supplied")
	}
	if _, ok := updates["price"]; ok {
		t.Error("price must be absent when not supplied")
	}
	if _, ok := updates["door_price"]; ok {
		t.Error("door_price must be absent when not supplied")
	}
}

// TestShowUpdatesToMap_ClearsReachTheMap is the other half of the tri-state
// contract: a field the caller explicitly CLEARED must reach the map (PSY-1961).
//
// PRESENCE is the assertion that matters — an omitted key is the one state that
// means "leave the column alone", so a clear that never reached the map would
// compile, look right at every layer above, and still be the exact no-op the
// tri-state signal was added to remove.
//
// The nil is asserted as a TYPED pointer because that is what ValueOrNil
// produces, not because GORM requires it: an untyped nil in a map writes SQL
// NULL too (see putNullableFloat). Whether the column really goes NULL is
// pinned against the database by TestUpdateShow_ClearsNullableFields; this test
// pins the shape one layer up.
func TestShowUpdatesToMap_ClearsReachTheMap(t *testing.T) {
	updates := showUpdatesToMap(&contracts.UpdateShowRequest{
		Price:     contracts.NullableClear[float64](),
		DoorPrice: contracts.NullableClear[float64](),
		DoorsAt:   contracts.NullableClear[time.Time](),
		MusicAt:   contracts.NullableClear[time.Time](),
	})

	for _, column := range []string{"price", "door_price"} {
		raw, ok := updates[column]
		if !ok {
			t.Fatalf("%s must be present in the map when cleared", column)
		}
		typed, isTyped := raw.(*float64)
		if !isTyped || typed != nil {
			t.Errorf("%s: expected a typed nil *float64, got %#v", column, raw)
		}
	}
	for _, column := range []string{"doors_at", "music_at"} {
		raw, ok := updates[column]
		if !ok {
			t.Fatalf("%s must be present in the map when cleared", column)
		}
		typed, isTyped := raw.(*time.Time)
		if !isTyped || typed != nil {
			t.Errorf("%s: expected a typed nil *time.Time, got %#v", column, raw)
		}
	}
}

// Zero is a price the site renders as "Free", so it must be written as zero and
// never be mistaken for the clear gesture. The distinction is the reason
// contracts.Nullable exists rather than a truthiness check.
//
// The assertion is that the map carries a NON-NIL zero, not that it carries any
// particular Go type: whether the value arrives as float64 or *float64 is
// showUpdatesToMap's business and GORM writes either as 0. This test asserted
// the concrete float64 until ValueOrNil changed the shape, and failed for a
// reason with no behavioural meaning — the kind of test that makes a correct
// refactor look like a regression.
func TestShowUpdatesToMap_ZeroPriceIsAValue(t *testing.T) {
	updates := showUpdatesToMap(&contracts.UpdateShowRequest{
		Price: contracts.NullableSet(0.0),
	})

	raw, ok := updates["price"]
	if !ok {
		t.Fatal("a zero price must be written, not skipped")
	}
	switch v := raw.(type) {
	case float64:
		if v != 0 {
			t.Errorf("expected zero, got %v", v)
		}
	case *float64:
		if v == nil {
			t.Fatal("a zero price must not be written as a clear")
		}
		if *v != 0 {
			t.Errorf("expected zero, got %v", *v)
		}
	default:
		t.Errorf("expected a numeric zero, got %#v", raw)
	}
}

// =============================================================================
// HELPERS
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) createTestUser() *authm.User {
	user := &authm.User{
		Email:         stringPtr(fmt.Sprintf("user-%d@test.com", time.Now().UnixNano())),
		FirstName:     stringPtr("Test"),
		LastName:      stringPtr("User"),
		IsActive:      true,
		EmailVerified: true,
	}
	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	return user
}

func (suite *ShowServiceIntegrationTestSuite) createTestVenue(name, city, state string, verified bool) *catalogm.Venue {
	venue := &catalogm.Venue{
		Name:     name,
		City:     city,
		State:    state,
		Verified: verified,
	}
	err := suite.db.Create(venue).Error
	suite.Require().NoError(err)
	return venue
}

func (suite *ShowServiceIntegrationTestSuite) createTestShow(opts ...func(*contracts.CreateShowRequest)) *contracts.ShowResponse {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:     "Test Show",
		EventDate: time.Date(2026, 6, 15, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "The Venue", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Test Artist", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	for _, opt := range opts {
		opt(req)
	}
	resp, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	return resp
}

func boolPtr(b bool) *bool {
	return &b
}

func uintPtr(u uint) *uint {
	return &u
}

// =============================================================================
// Group 1: CRUD Basics
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_Success() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:     "Rock Night",
		EventDate: time.Date(2026, 7, 10, 21, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "Valley Bar", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "The Rockers", IsHeadliner: boolPtr(true)},
			{Name: "Opening Act", IsHeadliner: boolPtr(false)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal("Rock Night", resp.Title)
	suite.Equal("approved", resp.Status)
	suite.NotEmpty(resp.Slug)
	suite.Len(resp.Venues, 1)
	suite.Len(resp.Artists, 2)
	suite.Equal("The Rockers", resp.Artists[0].Name)
	suite.True(*resp.Artists[0].IsHeadliner)
	suite.Equal("Opening Act", resp.Artists[1].Name)
	suite.False(*resp.Artists[1].IsHeadliner)
}

// PSY-1037: image_url round-trips from the create request onto the persisted
// show (the entity_request fulfiller carries the payload's flyer through it).
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_CarriesImageURL() {
	user := suite.createTestUser()
	flyer := "https://example.com/flyer.jpg"
	req := &contracts.CreateShowRequest{
		Title:     "Flyer Night",
		EventDate: time.Date(2026, 9, 10, 21, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		ImageURL:  &flyer,
		Venues: []contracts.CreateShowVenue{
			{Name: "Valley Bar", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Flyer Band", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.ImageURL)
	suite.Equal(flyer, *resp.ImageURL)

	// Reload from the DB to prove the value landed in the column.
	var reloaded catalogm.Show
	suite.Require().NoError(suite.db.First(&reloaded, resp.ID).Error)
	suite.Require().NotNil(reloaded.ImageURL)
	suite.Equal(flyer, *reloaded.ImageURL)
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_Private() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:     "Private Gig",
		EventDate: time.Date(2026, 8, 1, 19, 0, 0, 0, time.UTC),
		City:      "Tempe",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "Small Club", City: "Tempe", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Solo Artist", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		IsPrivate:         true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().NoError(err)
	suite.Equal("private", resp.Status)
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_ExistingVenue() {
	existing := suite.createTestVenue("Existing Hall", "Phoenix", "AZ", true)
	user := suite.createTestUser()

	req := &contracts.CreateShowRequest{
		Title:     "Show at Existing",
		EventDate: time.Date(2026, 9, 5, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "Existing Hall", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Band One", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().NoError(err)
	suite.Require().Len(resp.Venues, 1)
	suite.Equal(existing.ID, resp.Venues[0].ID)

	// Verify no duplicate venue was created
	var venueCount int64
	suite.db.Model(&catalogm.Venue{}).Where("LOWER(name) = LOWER(?) AND LOWER(city) = LOWER(?)", "Existing Hall", "Phoenix").Count(&venueCount)
	suite.Equal(int64(1), venueCount)
}

// PSY-1873: the slug carries the show's VENUE-LOCAL calendar date, and for a
// venue outside the US only venues.timezone can supply it. The state map
// answers America/Phoenix for "England" and dates the slug a day early.
//
// The instant here is the one production actually holds for show #1430 at Boom
// Leeds. In Europe/London it reads 04:00 on Oct 24, which is what the show page
// prints; the slug shipped as "2026-10-23-...", contradicting the page.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_SlugUsesNonUSVenueTimezone() {
	venue := suite.createTestVenue("Boom Leeds", "Leeds", "England", true)
	london := "Europe/London"
	suite.Require().NoError(
		suite.db.Model(venue).Update("timezone", london).Error,
	)
	user := suite.createTestUser()

	resp, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:     "Leeds Show",
		EventDate: time.Date(2026, 10, 24, 3, 0, 0, 0, time.UTC),
		City:      "Leeds",
		State:     "England",
		Venues: []contracts.CreateShowVenue{
			{Name: "Boom Leeds", City: "Leeds", State: "England"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Din of Celestial Birds", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})

	suite.Require().NoError(err)
	suite.Equal("2026-10-24-din-of-celestial-birds-at-boom-leeds", resp.Slug)
}

// A venue with no resolved zone keeps the state-map fallback, so no US row
// moves and a pre-geocoding row behaves exactly as it did.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_SlugFallsBackToStateWithoutVenueTimezone() {
	suite.createTestVenue("Zoneless Hall", "Phoenix", "AZ", true)
	user := suite.createTestUser()

	resp, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:     "Phoenix Show",
		EventDate: time.Date(2026, 10, 24, 3, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "Zoneless Hall", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Desert Band", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})

	suite.Require().NoError(err)
	suite.Equal("2026-10-23-desert-band-at-zoneless-hall", resp.Slug)
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_NewArtistAndVenue() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:     "Brand New Show",
		EventDate: time.Date(2026, 10, 1, 20, 0, 0, 0, time.UTC),
		City:      "Tucson",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "New Place", City: "Tucson", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Brand New Band", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().NoError(err)
	suite.Len(resp.Venues, 1)
	suite.True(*resp.Venues[0].IsNewVenue)
	suite.Len(resp.Artists, 1)
	suite.True(*resp.Artists[0].IsNewArtist)

	// Verify records exist in DB
	var artist catalogm.Artist
	suite.NoError(suite.db.Where("name = ?", "Brand New Band").First(&artist).Error)
	suite.NotNil(artist.Slug)

	var venue catalogm.Venue
	suite.NoError(suite.db.Where("name = ?", "New Place").First(&venue).Error)
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_NewArtistWithInstagram() {
	user := suite.createTestUser()
	igHandle := "@ig_artist"
	req := &contracts.CreateShowRequest{
		Title:     "IG Show",
		EventDate: time.Date(2026, 10, 2, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "IG Venue", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "IG Artist", IsHeadliner: boolPtr(true), InstagramHandle: &igHandle},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Len(resp.Artists, 1)

	// Verify DB artist has instagram set. PSY-1118: the bare "@ig_artist"
	// handle is normalized to the canonical instagram.com URL form (same as
	// the artist/venue/label edit paths), so it can't escape the platform host.
	var artist catalogm.Artist
	suite.NoError(suite.db.Where("name = ?", "IG Artist").First(&artist).Error)
	suite.Require().NotNil(artist.Social.Instagram)
	suite.Equal("https://instagram.com/ig_artist", *artist.Social.Instagram)

	// Verify response socials
	suite.Require().NotNil(resp.Artists[0].Socials.Instagram)
	suite.Equal("https://instagram.com/ig_artist", *resp.Artists[0].Socials.Instagram)
}

// PSY-1118: a URL-shaped instagram_handle must be rejected at the service
// chokepoint (associateArtists) — it previously stored an attacker host into
// social.instagram, bypassing the PSY-1113 host anchor. No artist is created.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_RejectsURLShapedInstagram() {
	user := suite.createTestUser()
	igHandle := "https://evil.test"
	req := &contracts.CreateShowRequest{
		Title:     "Evil IG Show",
		EventDate: time.Date(2026, 10, 2, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "Evil IG Venue", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Evil IG Artist", IsHeadliner: boolPtr(true), InstagramHandle: &igHandle},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().Error(err)
	suite.Nil(resp)

	// The transaction must roll back — no artist with the attacker host persists.
	var count int64
	suite.db.Model(&catalogm.Artist{}).Where("name = ?", "Evil IG Artist").Count(&count)
	suite.Equal(int64(0), count)
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_NewArtistWithoutInstagram() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:     "No IG Show",
		EventDate: time.Date(2026, 10, 3, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "No IG Venue", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "No IG Artist", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)

	// Verify DB artist has no instagram
	var artist catalogm.Artist
	suite.NoError(suite.db.Where("name = ?", "No IG Artist").First(&artist).Error)
	suite.Nil(artist.Social.Instagram)
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_ExistingArtistIgnoresInstagram() {
	// Pre-create artist with no Instagram
	preExisting := catalogm.Artist{Name: "Pre-existing Artist"}
	suite.Require().NoError(suite.db.Create(&preExisting).Error)

	user := suite.createTestUser()
	igHandle := "@should_ignore"
	req := &contracts.CreateShowRequest{
		Title:     "Existing Artist IG Show",
		EventDate: time.Date(2026, 10, 4, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "Some Venue", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Pre-existing Artist", IsHeadliner: boolPtr(true), InstagramHandle: &igHandle},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Len(resp.Artists, 1)
	// Artist should be reused, not duplicated
	suite.Equal(preExisting.ID, resp.Artists[0].ID)

	// Verify DB artist still has no instagram (existing artist socials unchanged)
	var artist catalogm.Artist
	suite.NoError(suite.db.First(&artist, preExisting.ID).Error)
	suite.Nil(artist.Social.Instagram, "Existing artist's Instagram should not be modified")
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_NewArtistEmptyInstagramIgnored() {
	user := suite.createTestUser()
	emptyIG := ""
	req := &contracts.CreateShowRequest{
		Title:     "Empty IG Show",
		EventDate: time.Date(2026, 10, 5, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "Empty IG Venue", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Empty IG Artist", IsHeadliner: boolPtr(true), InstagramHandle: &emptyIG},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	resp, err := suite.showService.CreateShow(req)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)

	// Verify DB artist has no instagram (empty string should be treated as nil)
	var artist catalogm.Artist
	suite.NoError(suite.db.Where("name = ?", "Empty IG Artist").First(&artist).Error)
	suite.Nil(artist.Social.Instagram, "Empty instagram handle should not be stored")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetShow_Success() {
	created := suite.createTestShow()

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Equal(created.ID, resp.ID)
	suite.Equal(created.Title, resp.Title)
	suite.Equal(created.Slug, resp.Slug)
	suite.Len(resp.Venues, 1)
	suite.Len(resp.Artists, 1)
}

// Show detail must carry capacity and the venue's house-default age policy on
// its embedded venue, so a consumer does not need a second fetch of the venue
// endpoint for two scalars.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_EmbeddedVenueCarriesCapacityAndAgePolicy() {
	created := suite.createTestShow()
	suite.Require().Len(created.Venues, 1)

	// The drawer/admin write path is exercised elsewhere; here we only need the
	// columns populated so the read path has something to surface.
	suite.Require().NoError(suite.db.Model(&catalogm.Venue{}).
		Where("id = ?", created.Venues[0].ID).
		Updates(map[string]interface{}{"capacity": 3600, "age_policy": "all ages"}).Error)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().Len(resp.Venues, 1)
	suite.Require().NotNil(resp.Venues[0].Capacity)
	suite.Equal(3600, *resp.Venues[0].Capacity)
	suite.Require().NotNil(resp.Venues[0].AgePolicy)
	suite.Equal("all ages", *resp.Venues[0].AgePolicy)
}

// Neither field is sensitive, so unlike Address they are served for unverified
// venues too. Asserting this explicitly stops a future redaction sweep from
// quietly folding them into the address gate.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_UnverifiedVenueStillCarriesCapacityAndAgePolicy() {
	created := suite.createTestShow()
	suite.Require().Len(created.Venues, 1)

	suite.Require().NoError(suite.db.Model(&catalogm.Venue{}).
		Where("id = ?", created.Venues[0].ID).
		Updates(map[string]interface{}{
			"verified":   false,
			"address":    "123 Secret St",
			"capacity":   250,
			"age_policy": "21+",
		}).Error)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().Len(resp.Venues, 1)
	suite.Nil(resp.Venues[0].Address, "address stays redacted for unverified venues")
	suite.Require().NotNil(resp.Venues[0].Capacity)
	suite.Equal(250, *resp.Venues[0].Capacity)
	suite.Require().NotNil(resp.Venues[0].AgePolicy)
	suite.Equal("21+", *resp.Venues[0].AgePolicy)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetShow_NotFound() {
	resp, err := suite.showService.GetShow(99999)

	suite.Require().Error(err)
	suite.Nil(resp)
	var showErr *apperrors.ShowError
	suite.ErrorAs(err, &showErr)
	suite.Equal(apperrors.CodeShowNotFound, showErr.Code)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetShowBySlug_Success() {
	created := suite.createTestShow()

	resp, err := suite.showService.GetShowBySlug(created.Slug)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Equal(created.ID, resp.ID)
	suite.Equal(created.Slug, resp.Slug)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetShowBySlug_NotFound() {
	resp, err := suite.showService.GetShowBySlug("nonexistent-slug-2026")

	suite.Require().Error(err)
	suite.Nil(resp)
	var showErr *apperrors.ShowError
	suite.ErrorAs(err, &showErr)
	suite.Equal(apperrors.CodeShowNotFound, showErr.Code)
}

// createTestLabel persists a label and returns it. Test helper.
func (suite *ShowServiceIntegrationTestSuite) createTestLabel(name, slug string) *catalogm.Label {
	label := &catalogm.Label{
		Name:   name,
		Slug:   stringPtr(slug),
		Status: catalogm.LabelStatusActive,
	}
	suite.Require().NoError(suite.db.Create(label).Error)
	return label
}

// setArtistCountryAndLabels stamps the artist's country and writes its
// artist_labels rows. Test helper.
func (suite *ShowServiceIntegrationTestSuite) setArtistCountryAndLabels(artistID uint, country string, labels ...*catalogm.Label) {
	suite.Require().NoError(
		suite.db.Model(&catalogm.Artist{}).Where("id = ?", artistID).Update("country", country).Error,
	)
	for _, label := range labels {
		suite.Require().NoError(
			suite.db.Create(&catalogm.ArtistLabel{ArtistID: artistID, LabelID: label.ID, Source: catalogm.ConnectionFactSourceUnknown}).Error,
		)
	}
}

// billLabels asserts the artist's labels were actually looked up (non-nil
// pointer) and returns them. Test helper.
func (suite *ShowServiceIntegrationTestSuite) billLabels(artist *contracts.ArtistResponse) []contracts.ShowArtistLabel {
	suite.Require().NotNil(artist.Labels, "labels must be looked up, not omitted, on a detail response")
	return *artist.Labels
}

// artistInBill returns the bill entry with the given name. Test helper.
func artistInBill(artists []contracts.ArtistResponse, name string) *contracts.ArtistResponse {
	for i := range artists {
		if artists[i].Name == name {
			return &artists[i]
		}
	}
	return nil
}

// The show-detail bill renders "Artist [Label · Label] City, ST", so the
// payload has to carry each artist's labels (name ASC) and country.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_BillCarriesLabelsAndCountry() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Artists = []contracts.CreateShowArtist{
			{Name: "Two Label Band", IsHeadliner: boolPtr(true)},
			{Name: "One Label Band", IsHeadliner: boolPtr(false)},
			{Name: "No Label Band", IsHeadliner: boolPtr(false)},
		}
	})
	suite.Require().Len(created.Artists, 3)

	// Inserted out of alphabetical order on purpose: "Jealous Butcher" gets the
	// lower ID, so a name-ASC result proves the ordering is not insertion order.
	jealousButcher := suite.createTestLabel("Jealous Butcher", "jealous-butcher")
	deadOceans := suite.createTestLabel("Dead Oceans", "dead-oceans")
	epic := suite.createTestLabel("Epic", "epic")

	two := artistInBill(created.Artists, "Two Label Band")
	one := artistInBill(created.Artists, "One Label Band")
	none := artistInBill(created.Artists, "No Label Band")
	suite.Require().NotNil(two)
	suite.Require().NotNil(one)
	suite.Require().NotNil(none)

	suite.setArtistCountryAndLabels(two.ID, "US", jealousButcher, deadOceans)
	suite.setArtistCountryAndLabels(one.ID, "AU", epic)
	suite.setArtistCountryAndLabels(none.ID, "GB")

	resp, err := suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(resp)

	gotTwo := artistInBill(resp.Artists, "Two Label Band")
	suite.Require().NotNil(gotTwo)
	twoLabels := suite.billLabels(gotTwo)
	suite.Require().Len(twoLabels, 2)
	suite.Equal("Dead Oceans", twoLabels[0].Name)
	suite.Equal("dead-oceans", twoLabels[0].Slug)
	suite.Equal(deadOceans.ID, twoLabels[0].ID)
	suite.Equal("Jealous Butcher", twoLabels[1].Name)
	suite.Require().NotNil(gotTwo.Country)
	suite.Equal("US", *gotTwo.Country)

	gotOne := artistInBill(resp.Artists, "One Label Band")
	suite.Require().NotNil(gotOne)
	oneLabels := suite.billLabels(gotOne)
	suite.Require().Len(oneLabels, 1)
	suite.Equal("Epic", oneLabels[0].Name)
	suite.Equal(epic.ID, oneLabels[0].ID)
	suite.Require().NotNil(gotOne.Country)
	suite.Equal("AU", *gotOne.Country)

	gotNone := artistInBill(resp.Artists, "No Label Band")
	suite.Require().NotNil(gotNone)
	suite.Empty(suite.billLabels(gotNone))
	suite.Require().NotNil(gotNone.Country)
	suite.Equal("GB", *gotNone.Country)

	// A looked-up artist with no labels must reach the wire as [], never null
	// and never an absent key: absent is reserved for "not looked up".
	encoded, err := json.Marshal(gotNone)
	suite.Require().NoError(err)
	suite.Contains(string(encoded), `"labels":[]`)

	// The show page fetches by SLUG, so the slug lookup must carry labels too.
	// GetShow and GetShowBySlug are separate bodies and can drift apart.
	bySlug, err := suite.showService.GetShowBySlug(created.Slug)
	suite.Require().NoError(err)
	slugTwo := artistInBill(bySlug.Artists, "Two Label Band")
	suite.Require().NotNil(slugTwo)
	slugLabels := suite.billLabels(slugTwo)
	suite.Require().Len(slugLabels, 2)
	suite.Equal("Dead Oceans", slugLabels[0].Name)
	suite.Equal("Jealous Butcher", slugLabels[1].Name)
}

// labels.name has no unique constraint, so two labels can share a name. Without
// a tiebreaker Postgres gives no ordering guarantee between them.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_BillLabelOrderIsDeterministicForDuplicateNames() {
	created := suite.createTestShow()
	lower := suite.createTestLabel("Epic", "epic-major")
	higher := suite.createTestLabel("Epic", "epic-indie")
	suite.Require().Less(lower.ID, higher.ID)

	// Rewrite the lower-ID row so its live tuple lands at the end of the heap.
	// A seq scan now yields higher-then-lower, so ORDER BY name alone would
	// return them in ID-descending order and this test would catch the missing
	// tiebreaker rather than passing on Postgres's incidental ordering.
	suite.Require().NoError(
		suite.db.Model(&catalogm.Label{}).Where("id = ?", lower.ID).
			Update("city", "Santa Monica").Error,
	)
	suite.setArtistCountryAndLabels(created.Artists[0].ID, "US", lower, higher)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	labels := suite.billLabels(&resp.Artists[0])
	suite.Require().Len(labels, 2)
	suite.Equal(lower.ID, labels[0].ID, "equal names must break the tie on id ASC")
	suite.Equal(higher.ID, labels[1].ID)
}

// A failed label lookup must omit the key. Degrading to [] would publish
// "nobody on this bill is signed" as fact, and the show page caches for an hour.
func (suite *ShowServiceIntegrationTestSuite) TestAttachBillLabels_OmitsKeyWhenLookupFails() {
	created := suite.createTestShow()
	label := suite.createTestLabel("Real Records", "real-records")
	suite.setArtistCountryAndLabels(created.Artists[0].ID, "US", label)

	// A cancelled context fails the query without disturbing the shared pool.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	brokenService := NewShowService(suite.db.WithContext(ctx))

	resp, err := suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Require().Len(resp.Artists, 1)
	suite.Require().NotNil(resp.Artists[0].Labels, "precondition: healthy lookup populates")

	// Re-run the attach against the broken handle.
	resp.Artists[0].Labels = nil
	brokenService.attachBillLabels(resp)

	suite.Nil(resp.Artists[0].Labels, "a failed lookup must omit the key, not claim []")
	encoded, err := json.Marshal(resp.Artists[0])
	suite.Require().NoError(err)
	suite.NotContains(string(encoded), `"labels"`)
}

// The failure must be distinguishable from "this artist has no labels".
func (suite *ShowServiceIntegrationTestSuite) TestFetchLabelsForArtists_ReturnsErrorRatherThanEmptyMap() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	byArtist, err := fetchLabelsForArtists(suite.db.WithContext(ctx), []uint{1, 2, 3})

	suite.Require().Error(err)
	suite.Nil(byArtist)
}

// =============================================================================
// Submitter attribution on the detail reads (PSY-1866)
//
// The show page's provenance byline credits the submitter by NAME. Before this,
// ShowResponse carried only the numeric submitted_by, which no frontend surface
// can turn into a display name, so the byline rendered "added Jul 12" and
// stopped. These pin the decoration to the detail reads and keep it off the
// list paths.
// =============================================================================

// setUserIdentity stamps the resolver-chain columns on a user row. Test helper:
// createTestUser makes a first/last-only account, and most of these cases turn
// on which chain tier the row lands in.
func (suite *ShowServiceIntegrationTestSuite) setUserIdentity(userID uint, updates map[string]interface{}) {
	suite.Require().NoError(
		suite.db.Model(&authm.User{}).Where("id = ?", userID).Updates(updates).Error,
	)
}

// showSubmittedBy creates an approved show whose submitter is the given user,
// and returns the created response. Test helper.
func (suite *ShowServiceIntegrationTestSuite) showSubmittedBy(user *authm.User) *contracts.ShowResponse {
	return suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.SubmittedByUserID = &user.ID
	})
}

// The whole point of the ticket: a username-bearing submitter reaches the wire
// as a name AND a profile slug, so the byline can render a link.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_CarriesResolvedSubmitterAttribution() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{"username": "mtrifilo"})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.SubmittedByName)
	suite.Equal("mtrifilo", *resp.SubmittedByName)
	suite.Require().NotNil(resp.SubmittedByUsername)
	suite.Equal("mtrifilo", *resp.SubmittedByUsername)
}

// GetShow and GetShowBySlug are separate bodies and can drift apart, and the
// show PAGE fetches by slug — so the slug read is the one that actually feeds
// the byline. Same guard the bill-labels test makes for the same reason.
func (suite *ShowServiceIntegrationTestSuite) TestGetShowBySlug_CarriesResolvedSubmitterAttribution() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{"username": "mtrifilo"})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShowBySlug(created.Slug)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.SubmittedByName)
	suite.Equal("mtrifilo", *resp.SubmittedByName)
	suite.Require().NotNil(resp.SubmittedByUsername)
	suite.Equal("mtrifilo", *resp.SubmittedByUsername)
}

// display_name wins the chain (PSY-1063) and is NOT a URL slug: an account with
// both must be credited by the chosen display name while the link still points
// at the username. Also the column that silently disables itself if the Select
// stops listing it.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_SubmitterDisplayNameOutranksUsername() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{
		"username":     "mtrifilo",
		"display_name": "Matt T",
	})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.SubmittedByName)
	suite.Equal("Matt T", *resp.SubmittedByName)
	suite.Require().NotNil(resp.SubmittedByUsername)
	suite.Equal("mtrifilo", *resp.SubmittedByUsername, "the link target stays the slug, not the display name")
}

// No username means no profile to link to. The name still renders; the username
// must be nil so the client emits plain text rather than a dead /users/ href.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_SubmitterWithoutUsernameIsNamedButUnlinked() {
	user := suite.createTestUser() // first/last only, no username
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.SubmittedByName)
	suite.Equal("Test User", *resp.SubmittedByName, "falls to the first+last tier")
	suite.Nil(resp.SubmittedByUsername)

	encoded, err := json.Marshal(resp)
	suite.Require().NoError(err)
	suite.NotContains(string(encoded), `"submitted_by_username"`,
		"an unlinkable submitter drops the key rather than sending null")
}

// A closed submitter is not credited, as on the revisions byline beside it, and
// is credited again once the account is recovered.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_ClosedSubmitterLosesCreditUntilRecovered() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{"username": "retired"})
	created := suite.showSubmittedBy(user)
	suite.setUserIdentity(user.ID, map[string]interface{}{
		"is_active":  false,
		"deleted_at": time.Now(),
	})

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Nil(resp.SubmittedByName)
	suite.Nil(resp.SubmittedByUsername)

	suite.setUserIdentity(user.ID, map[string]interface{}{"is_active": true, "deleted_at": nil})
	resp, err = suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(resp.SubmittedByName)
	suite.Equal("retired", *resp.SubmittedByName)
}

// A scraped listing has nobody to credit. Absent keys, not "Anonymous": the
// byline must read "added Jul 12" and make no claim about a submitter.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_NoSubmitterOmitsAttribution() {
	created := suite.createTestShow()
	suite.Require().NoError(suite.db.Model(&catalogm.Show{}).
		Where("id = ?", created.ID).
		Update("submitted_by", nil).Error)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Nil(resp.SubmittedByName)
	suite.Nil(resp.SubmittedByUsername)

	encoded, err := json.Marshal(resp)
	suite.Require().NoError(err)
	suite.NotContains(string(encoded), `"submitted_by_name"`)
	suite.NotContains(string(encoded), `"submitted_by_username"`)
}

// A failed lookup must omit the credit, not degrade to "Anonymous". "added
// Jul 12 by Anonymous" asserts something about a person; the absent key asserts
// nothing, which is the only honest reading of a lookup that did not happen.
func (suite *ShowServiceIntegrationTestSuite) TestAttachSubmitterAttribution_OmitsKeysWhenLookupFails() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{"username": "mtrifilo"})
	created := suite.showSubmittedBy(user)

	// A cancelled context fails the query without disturbing the shared pool.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	brokenService := NewShowService(suite.db.WithContext(ctx))

	resp, err := suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(resp.SubmittedByName, "precondition: healthy lookup populates")

	// Re-run the attach against the broken handle.
	resp.SubmittedByName = nil
	resp.SubmittedByUsername = nil
	brokenService.attachSubmitterAttribution(resp)

	suite.Nil(resp.SubmittedByName)
	suite.Nil(resp.SubmittedByUsername)
}

// A HARD-deleted account reaches this code as the no-submitter case, not as a
// dangling id: shows.submitted_by is `REFERENCES users(id) ON DELETE SET NULL`
// (migration 000005), so the row nulls itself when the account goes. Pinned
// because it is what makes the resolver's not-found branch defensive rather than
// load-bearing — if a later migration swapped this for ON DELETE RESTRICT or
// dropped the FK, that branch would become the live path for real traffic.
//
// Contrast TestGetShow_DeactivatedSubmitterKeepsCredit: a SOFT-deleted account
// keeps its row, so it keeps its credit. Only the hard delete erases the link.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_HardDeletedSubmitterNullsTheLinkAndDropsCredit() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{"username": "vanishing"})
	created := suite.showSubmittedBy(user)

	before, err := suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(before.SubmittedByName, "precondition: credited while the account exists")

	suite.Require().NoError(suite.db.Delete(&authm.User{}, user.ID).Error)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err, "a vanished submitter must not fail the read")
	suite.Nil(resp.SubmittedBy, "the FK nulls the column rather than dangling")
	suite.Nil(resp.SubmittedByName)
	suite.Nil(resp.SubmittedByUsername)
}

// =============================================================================
// Privacy gates on the submitter credit (PSY-1866)
//
// This byline is a public contribution-attribution surface, and a wider one
// than the revisions byline beside it: a revision credit needs an edit to
// exist, this one appears on every user-submitted show. User decision
// 2026-08-29 is to fail closed on the app's own privacy model rather than to
// copy the revisions endpoint, which honours none of it (its
// applyPrivacyRedaction masks edit CONTENT, never author identity).
// =============================================================================

// Gate 1. The setting the contributor leaderboard, the activity heatmap and the
// profile's contribution stats already honour. Omission, not "Anonymous": the
// byline must claim nothing about who rather than claim a placeholder.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_ContributionsHiddenOmitsCredit() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{
		"username":         "shy",
		"privacy_settings": `{"contributions":"hidden"}`,
	})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Nil(resp.SubmittedByName, "a contributor who hid contributions must not be named")
	suite.Nil(resp.SubmittedByUsername)

	encoded, err := json.Marshal(resp)
	suite.Require().NoError(err)
	suite.NotContains(string(encoded), "shy", "the username must not survive anywhere in the payload")
}

// The gate must key on "hidden" specifically, not on "the setting was touched".
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_ContributionsVisibleKeepsCredit() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{
		"username":         "loud",
		"privacy_settings": `{"contributions":"visible"}`,
	})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.SubmittedByName)
	suite.Equal("loud", *resp.SubmittedByName)
}

// Gate 2. The canonical chain's last resort derives a name from the local-part
// of the account's email. A public byline may not publish an email fragment, so
// an account with no chosen public identity loses the credit entirely.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_EmailOnlySubmitterOmitsCredit() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{
		"display_name": nil,
		"username":     nil,
		"first_name":   nil,
		"last_name":    nil,
		"email":        "secret.person@example.com",
	})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Nil(resp.SubmittedByName, "an email-derived name must never reach the byline")
	suite.Nil(resp.SubmittedByUsername)

	encoded, err := json.Marshal(resp)
	suite.Require().NoError(err)
	suite.NotContains(string(encoded), "secret.person", "no local-part may leak")
	suite.NotContains(string(encoded), "example.com")
}

// The chain's terminal "Anonymous" carries no information worth a byline, and
// falls out of the same gate rather than needing a rule of its own.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_NamelessSubmitterOmitsCreditRatherThanSayingAnonymous() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{
		"display_name": nil,
		"username":     nil,
		"first_name":   nil,
		"last_name":    nil,
		"email":        nil,
	})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Nil(resp.SubmittedByName)
	suite.Nil(resp.SubmittedByUsername)

	encoded, err := json.Marshal(resp)
	suite.Require().NoError(err)
	suite.NotContains(string(encoded), "Anonymous")
}

// users.privacy_settings is NOT NULL with a column default, so the nil-blob
// branch in attachSubmitterAttribution is DEFENSIVE and not a live path — no
// account can reach it, including accounts predating the column. Pinned because
// that is exactly what makes "unset falls back to visible" safe to leave
// non-fail-closed: there is no unset. If a migration ever drops this
// constraint, the fallback becomes reachable and needs re-deciding.
//
// The leaderboard's `privacy_settings IS NULL OR ...` clause is defensive for
// the same reason; the two agree.
func (suite *ShowServiceIntegrationTestSuite) TestUsersPrivacySettingsIsNotNullable() {
	err := suite.db.Model(&authm.User{}).
		Where("id = ?", suite.createTestUser().ID).
		Update("privacy_settings", nil).Error

	suite.Require().Error(err, "the schema must keep forbidding a null privacy blob")
	suite.Contains(err.Error(), "not-null constraint")
}

// Gate 3. A private profile 404s, so linking to it would be a dead link — but
// the person is still credited. Only gate 1 suppresses the name.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_PrivateProfileIsNamedButUnlinked() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{
		"username":           "recluse",
		"profile_visibility": "private",
	})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.SubmittedByName)
	suite.Equal("recluse", *resp.SubmittedByName, "a private profile is still credited")
	suite.Nil(resp.SubmittedByUsername, "but must not be linked — the profile route 404s")
}

// The two gates are independent: hiding contributions wins over a public
// profile, so a public-profile account that hid contributions still loses the
// credit outright.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_HiddenContributionsBeatsPublicProfile() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{
		"username":           "conflicted",
		"profile_visibility": "public",
		"privacy_settings":   `{"contributions":"hidden"}`,
	})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Nil(resp.SubmittedByName)
	suite.Nil(resp.SubmittedByUsername)
}

// An unmarshalable privacy blob falls back to DefaultPrivacySettings, matching
// every other reader of this column. That default has Contributions visible, so
// this is deliberately not fail-closed on its own — a divergent local rule would
// be the surprise. Pinned so the fallback is a decision, not an accident.
//
// The blob is WELL-FORMED JSON of the wrong shape, not truncated text: the
// column is jsonb, so Postgres rejects syntactically invalid JSON at write time
// (SQLSTATE 22P02) and a truncated blob can never reach a reader. A type
// mismatch inside valid JSON is the only unmarshal failure this code can
// actually meet.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_UnmarshalablePrivacyBlobFallsBackToDefaults() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{
		"username":         "garbled",
		"privacy_settings": `{"contributions":123}`, // valid JSON, wrong type
	})
	created := suite.showSubmittedBy(user)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.SubmittedByName)
	suite.Equal("garbled", *resp.SubmittedByName)
}

// The N+1 guard, and the acceptance criterion "list payloads unchanged". This
// is a DETAIL-read decoration; the list paths must not resolve a submitter per
// row, and must omit the keys rather than send nulls that change the shape.
func (suite *ShowServiceIntegrationTestSuite) TestGetShows_OmitsSubmitterAttribution() {
	user := suite.createTestUser()
	suite.setUserIdentity(user.ID, map[string]interface{}{"username": "mtrifilo"})
	suite.showSubmittedBy(user)

	resp, _, err := suite.showService.GetShows(
		map[string]interface{}{},
		contracts.ShowsQuery{Limit: 50},
	)

	suite.Require().NoError(err)
	suite.Require().NotEmpty(resp)
	for _, show := range resp {
		suite.Nil(show.SubmittedByName, "list rows must not resolve a submitter name")
		suite.Nil(show.SubmittedByUsername)

		encoded, err := json.Marshal(show)
		suite.Require().NoError(err)
		suite.NotContains(string(encoded), `"submitted_by_name"`)
		suite.NotContains(string(encoded), `"submitted_by_username"`)
	}
}

// Guards the N+1: the list endpoints must not run a per-show label join, and
// while they skip it they must omit the key rather than claim every artist is
// unsigned. This pins the per-show join, NOT the wire shape. If someone later
// batches labels across the whole page in two queries total, populating labels
// here is an improvement and this test should be updated deliberately.
func (suite *ShowServiceIntegrationTestSuite) TestGetUpcomingShows_OmitsBillLabels() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.EventDate = time.Now().AddDate(0, 0, 14)
	})
	label := suite.createTestLabel("Omitted Records", "omitted-records")
	suite.setArtistCountryAndLabels(created.Artists[0].ID, "US", label)

	shows, _, _, err := suite.showService.GetUpcomingShows("UTC", "", 50, true, nil)

	suite.Require().NoError(err)
	suite.Require().NotEmpty(shows)
	listed := shows[0]
	suite.Require().NotEmpty(listed.Artists)
	suite.Nil(listed.Artists[0].Labels, "list responses must not fetch labels")
	// Country is free (it rides the artist row already loaded), so lists keep it.
	suite.Require().NotNil(listed.Artists[0].Country)
	suite.Equal("US", *listed.Artists[0].Country)

	encoded, err := json.Marshal(listed.Artists[0])
	suite.Require().NoError(err)
	suite.NotContains(string(encoded), `"labels"`)

	// Same artist, same data, via the detail lookup: the labels ARE there.
	detail, err := suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Require().Len(suite.billLabels(&detail.Artists[0]), 1)
}

// An artist with no labels and no country still yields a well-formed bill entry.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_BillLabelsEmptyWhenNoLabelsExist() {
	created := suite.createTestShow()

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().Len(resp.Artists, 1)
	suite.Empty(suite.billLabels(&resp.Artists[0]))
	suite.Nil(resp.Artists[0].Country)
}

// Two artists on the same label both get the entry; the shared label is fetched
// once.
func (suite *ShowServiceIntegrationTestSuite) TestGetShow_BillSharedLabelFansOutToBothArtists() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Artists = []contracts.CreateShowArtist{
			{Name: "Label Mate A", IsHeadliner: boolPtr(true)},
			{Name: "Label Mate B", IsHeadliner: boolPtr(false)},
		}
	})
	suite.Require().Len(created.Artists, 2)

	shared := suite.createTestLabel("Shared Records", "shared-records")
	suite.setArtistCountryAndLabels(created.Artists[0].ID, "US", shared)
	suite.setArtistCountryAndLabels(created.Artists[1].ID, "US", shared)

	resp, err := suite.showService.GetShow(created.ID)

	suite.Require().NoError(err)
	suite.Require().Len(resp.Artists, 2)
	for i := range resp.Artists {
		labels := suite.billLabels(&resp.Artists[i])
		suite.Require().Len(labels, 1, "artist %s", resp.Artists[i].Name)
		suite.Equal("Shared Records", labels[0].Name)
	}
}

func (suite *ShowServiceIntegrationTestSuite) TestDeleteShow_Success() {
	created := suite.createTestShow()

	err := suite.showService.DeleteShow(created.ID)

	suite.Require().NoError(err)

	// Verify show is gone
	_, err = suite.showService.GetShow(created.ID)
	suite.Error(err)
}

func (suite *ShowServiceIntegrationTestSuite) TestDeleteShow_AssociationsCleanedUp() {
	created := suite.createTestShow()
	showID := created.ID

	err := suite.showService.DeleteShow(showID)
	suite.Require().NoError(err)

	// Verify junction table rows are gone
	var svCount int64
	suite.db.Model(&catalogm.ShowVenue{}).Where("show_id = ?", showID).Count(&svCount)
	suite.Zero(svCount)

	var saCount int64
	suite.db.Model(&catalogm.ShowArtist{}).Where("show_id = ?", showID).Count(&saCount)
	suite.Zero(saCount)
}

func (suite *ShowServiceIntegrationTestSuite) TestDeleteShow_RemovesSavedShowFromBookmarkBackedTotals() {
	user := suite.createTestUser()
	created := suite.createTestShow()
	savedShows := engagement.NewSavedShowService(suite.db)
	charts := NewChartsService(suite.db)

	suite.Require().NoError(savedShows.SaveShow(user.ID, created.ID))
	shows, total, err := savedShows.GetUserSavedShows(user.ID, 10, 0, "")
	suite.Require().NoError(err)
	suite.Require().Len(shows, 1)
	suite.Equal(int64(1), total)
	stats, err := charts.GetPersonalChartsStats(user.ID)
	suite.Require().NoError(err)
	suite.Equal(1, stats.SavedShows)

	suite.Require().NoError(suite.showService.DeleteShow(created.ID))

	shows, total, err = savedShows.GetUserSavedShows(user.ID, 10, 0, "")
	suite.Require().NoError(err)
	suite.Empty(shows)
	suite.Zero(total)
	stats, err = charts.GetPersonalChartsStats(user.ID)
	suite.Require().NoError(err)
	suite.Zero(stats.SavedShows)
}

// =============================================================================
// Group 2: Updates
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestUpdateShow_BasicFields() {
	created := suite.createTestShow()

	resp, err := suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		Title:       stringPtr("Updated Title"),
		Description: stringPtr("New description"),
	})

	suite.Require().NoError(err)
	suite.Equal("Updated Title", resp.Title)
	suite.Equal("New description", *resp.Description)
}

// The show update response lazy-loads its venue associations through a
// SECOND hand-maintained VenueResponse literal (loadShowVenueResponses), so a
// contract field can be live on show detail and silently nil here. Pinning the
// copy that a create/update response actually returns.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShow_ResponseVenueCarriesCapacityAndAgePolicy() {
	created := suite.createTestShow()
	suite.Require().Len(created.Venues, 1)

	suite.Require().NoError(suite.db.Model(&catalogm.Venue{}).
		Where("id = ?", created.Venues[0].ID).
		Updates(map[string]interface{}{"capacity": 1200, "age_policy": "all ages"}).Error)

	// Venues intentionally omitted from the request, which is what routes the
	// response through the lazy-load builder rather than associateVenues.
	resp, err := suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		Title: stringPtr("Updated Title"),
	})

	suite.Require().NoError(err)
	suite.Require().Len(resp.Venues, 1)
	suite.Require().NotNil(resp.Venues[0].Capacity)
	suite.Equal(1200, *resp.Venues[0].Capacity)
	suite.Require().NotNil(resp.Venues[0].AgePolicy)
	suite.Equal("all ages", *resp.Venues[0].AgePolicy)
}

func (suite *ShowServiceIntegrationTestSuite) TestUpdateShow_EventDate_UTC() {
	created := suite.createTestShow()

	// Pass a non-UTC time
	eastern, _ := time.LoadLocation("America/New_York")
	newDate := time.Date(2026, 12, 25, 20, 0, 0, 0, eastern)

	resp, err := suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		EventDate: &newDate,
	})

	suite.Require().NoError(err)
	// Verify the stored time represents the same instant (service converts to UTC before storing)
	suite.Equal(newDate.UTC().Unix(), resp.EventDate.Unix(),
		"event_date should represent the same instant after UTC conversion")
}

// TestCreateShow_ShowTimesDefaultToNull pins the common case: most shows have
// no announced doors/music time, and the response must say "unknown" rather
// than fall back to event_date.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_ShowTimesDefaultToNull() {
	created := suite.createTestShow()

	suite.Nil(created.DoorsAt, "doors_at should be null when not supplied")
	suite.Nil(created.MusicAt, "music_at should be null when not supplied")

	fetched, err := suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Nil(fetched.DoorsAt)
	suite.Nil(fetched.MusicAt)
}

// TestCreateShow_PersistsShowTimes covers the create path end to end: supplied
// in a non-UTC zone, normalized to UTC like event_date, and readable back
// through GetShow (not just the create response, which is built
// in-transaction). The Location assertions cover the normalization step; the
// read-back compares instants, since TIMESTAMPTZ stores an instant and the
// offset a driver hands back depends on the session timezone.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_PersistsShowTimes() {
	eastern, err := time.LoadLocation("America/New_York")
	suite.Require().NoError(err)
	doors := time.Date(2026, 6, 15, 19, 0, 0, 0, eastern)
	music := time.Date(2026, 6, 15, 20, 0, 0, 0, eastern)

	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.DoorsAt = &doors
		req.MusicAt = &music
	})

	suite.Require().NotNil(created.DoorsAt)
	suite.Require().NotNil(created.MusicAt)
	suite.Equal(time.UTC, created.DoorsAt.Location(), "doors_at should be stored UTC-normalized")
	suite.Equal(time.UTC, created.MusicAt.Location(), "music_at should be stored UTC-normalized")

	fetched, err := suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(fetched.DoorsAt)
	suite.Require().NotNil(fetched.MusicAt)
	suite.Equal(doors.Unix(), fetched.DoorsAt.Unix())
	suite.Equal(music.Unix(), fetched.MusicAt.Unix())
}

// TestUpdateShow_ShowTimes covers the edit path, including the partial-update
// contract: an omitted field must leave the stored value alone rather than
// clearing it.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShow_ShowTimes() {
	created := suite.createTestShow()

	// Non-UTC inputs, so dropping the update path's UTC normalization fails
	// here rather than passing on instant-only assertions.
	eastern, err := time.LoadLocation("America/New_York")
	suite.Require().NoError(err)
	doors := time.Date(2026, 6, 15, 19, 0, 0, 0, eastern)
	music := time.Date(2026, 6, 15, 20, 0, 0, 0, eastern)

	resp, err := suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		DoorsAt: contracts.NullableSet(doors),
		MusicAt: contracts.NullableSet(music),
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(resp.DoorsAt)
	suite.Require().NotNil(resp.MusicAt)
	suite.Equal(doors.Unix(), resp.DoorsAt.Unix())
	suite.Equal(music.Unix(), resp.MusicAt.Unix())

	// Editing an unrelated field must not disturb the times.
	resp, err = suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		Title: stringPtr("Retitled"),
	})
	suite.Require().NoError(err)
	suite.Equal("Retitled", resp.Title)
	suite.Require().NotNil(resp.DoorsAt)
	suite.Require().NotNil(resp.MusicAt)
	suite.Equal(doors.Unix(), resp.DoorsAt.Unix())
	suite.Equal(music.Unix(), resp.MusicAt.Unix())
}

// =============================================================================
// Advance / door price split (PSY-1864)
// =============================================================================

func float64Ptr(f float64) *float64 { return &f }

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_PersistsBothPrices() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Price = float64Ptr(35)
		req.DoorPrice = float64Ptr(40)
	})

	suite.Require().NotNil(created.Price)
	suite.Require().NotNil(created.DoorPrice)
	suite.InDelta(35.0, *created.Price, 0.001)
	suite.InDelta(40.0, *created.DoorPrice, 0.001)

	// Read the column back, not just the in-memory response the create path
	// built: a missing gorm column tag writes nothing and this is the only
	// assertion that would catch it.
	var stored catalogm.Show
	suite.Require().NoError(suite.db.First(&stored, created.ID).Error)
	suite.Require().NotNil(stored.DoorPrice)
	suite.InDelta(40.0, *stored.DoorPrice, 0.001)
}

// A zero door price means FREE AT THE DOOR, which is a fact. It has to survive
// the write, so the create path must not treat it as an absent value.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_PersistsAZeroDoorPrice() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Price = float64Ptr(15)
		req.DoorPrice = float64Ptr(0)
	})

	var stored catalogm.Show
	suite.Require().NoError(suite.db.First(&stored, created.ID).Error)
	suite.Require().NotNil(stored.DoorPrice, "a zero door price is free, not absent")
	suite.InDelta(0.0, *stored.DoorPrice, 0.001)
}

// A show with no door price recorded is the overwhelmingly common case, and it
// must stay NULL rather than defaulting to the advance price.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_LeavesDoorPriceNullWhenUnstated() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Price = float64Ptr(35)
	})

	suite.Nil(created.DoorPrice)

	var stored catalogm.Show
	suite.Require().NoError(suite.db.First(&stored, created.ID).Error)
	suite.Nil(stored.DoorPrice)
}

// The two prices are independent facts: writing one must leave the other
// exactly where it was. Both directions, because a shared update map makes it
// easy to get one right and the other wrong.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShow_PricesAreIndependent() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Price = float64Ptr(35)
		req.DoorPrice = float64Ptr(40)
	})

	resp, err := suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		DoorPrice: contracts.NullableSet(45.0),
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(resp.Price)
	suite.Require().NotNil(resp.DoorPrice)
	suite.InDelta(35.0, *resp.Price, 0.001, "editing the door price must not disturb the advance price")
	suite.InDelta(45.0, *resp.DoorPrice, 0.001)

	resp, err = suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		Price: contracts.NullableSet(30.0),
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(resp.Price)
	suite.Require().NotNil(resp.DoorPrice)
	suite.InDelta(30.0, *resp.Price, 0.001)
	suite.InDelta(45.0, *resp.DoorPrice, 0.001, "editing the advance price must not disturb the door price")

	// An edit that touches neither leaves both alone.
	resp, err = suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		Title: stringPtr("Retitled"),
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(resp.Price)
	suite.Require().NotNil(resp.DoorPrice)
	suite.InDelta(30.0, *resp.Price, 0.001)
	suite.InDelta(45.0, *resp.DoorPrice, 0.001)
}

// TestUpdateShow_ClearsNullableFields is the round trip PSY-1961 exists for:
// a recorded value can be RETRACTED, not merely overwritten.
//
// Against the real COLUMN rather than the update map, because the map assertion
// above only proves the key was set — whether the write-through then lands as
// SQL NULL is a question about GORM and Postgres that no shape assertion can
// answer. This is also the test that keeps Rollback honest: it passes an UNTYPED
// nil for these same unregistered columns, so if that ever stopped writing NULL,
// undo would break here first.
//
// All four fields together, because the mechanism is shared: covering only
// door_price would leave the twin it was designed to keep symmetrical unpinned.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShow_ClearsNullableFields() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Price = float64Ptr(35)
		req.DoorPrice = float64Ptr(40)
	})
	doors := created.EventDate.Add(-time.Hour)
	music := created.EventDate
	_, err := suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		DoorsAt: contracts.NullableSet(doors),
		MusicAt: contracts.NullableSet(music),
	})
	suite.Require().NoError(err)

	resp, err := suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		Price:     contracts.NullableClear[float64](),
		DoorPrice: contracts.NullableClear[float64](),
		DoorsAt:   contracts.NullableClear[time.Time](),
		MusicAt:   contracts.NullableClear[time.Time](),
	})
	suite.Require().NoError(err)
	suite.Nil(resp.Price, "an explicit clear must write SQL NULL, not leave the stored price")
	suite.Nil(resp.DoorPrice)
	suite.Nil(resp.DoorsAt)
	suite.Nil(resp.MusicAt)

	// Re-read, so this covers the column rather than the builder's echo.
	fetched, err := suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Nil(fetched.Price)
	suite.Nil(fetched.DoorPrice)
	suite.Nil(fetched.DoorsAt)
	suite.Nil(fetched.MusicAt)
}

// Clearing one price must not disturb the other, exactly as SETTING one does
// not. The clear branch is new code on a shared update map, which is where that
// independence is easiest to lose.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShow_ClearingOnePriceLeavesTheOther() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Price = float64Ptr(35)
		req.DoorPrice = float64Ptr(40)
	})

	resp, err := suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		DoorPrice: contracts.NullableClear[float64](),
	})
	suite.Require().NoError(err)
	suite.Nil(resp.DoorPrice, "the cleared price must be NULL")
	suite.Require().NotNil(resp.Price, "clearing the door price must not clear the advance price")
	suite.InDelta(35.0, *resp.Price, 0.001)
}

// A show can be marked FREE, which is a different fact from having no recorded
// price and is spelled differently on the page ("Free" against silence). Zero
// therefore has to survive the write path as a number.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShow_ZeroPriceIsStoredNotCleared() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Price = float64Ptr(35)
	})

	resp, err := suite.showService.UpdateShow(created.ID, &contracts.UpdateShowRequest{
		Price: contracts.NullableSet(0.0),
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(resp.Price, "a free show stores 0, it does not store NULL")
	suite.InDelta(0.0, *resp.Price, 0.001)
}

// UpdateShow has no non-test callers; the PUT handler runs through
// UpdateShowWithRelations, so the write-through is pinned there too.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShowWithRelations_WritesDoorPrice() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Price = float64Ptr(20)
	})

	resp, _, err := suite.showService.UpdateShowWithRelations(
		created.ID,
		&contracts.UpdateShowRequest{DoorPrice: contracts.NullableSet(25.0)},
		nil,
		nil,
		deleteAsAdmin(),
	)
	suite.Require().NoError(err)
	suite.Require().NotNil(resp.DoorPrice)
	suite.InDelta(25.0, *resp.DoorPrice, 0.001)
	suite.Require().NotNil(resp.Price)
	suite.InDelta(20.0, *resp.Price, 0.001)
}

// A venue named by ID is resolved by primary key, so its State on the payload
// is never validated and never written.
//
// The show edit form depends on this: it seeds the venue.state field from the
// venue's own value so the submitted event_date is composed in the same zone
// the stored instant was read in, and venues.state is NOT NULL, so a venue
// with no state on file supplies "". Without the ID branch that payload takes
// the (name, city, state) fallback, which rejects an empty state outright.
// Nothing on the frontend can fail if that contract moves, so it is pinned
// here.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShowWithRelations_VenueByIDAcceptsEmptyState() {
	created := suite.createTestShow()
	venue := suite.createTestVenue("Hall Ohne Zone", "Berlin", "", true)

	resp, _, err := suite.showService.UpdateShowWithRelations(
		created.ID,
		&contracts.UpdateShowRequest{},
		[]contracts.CreateShowVenue{{ID: &venue.ID, Name: "Hall Ohne Zone", City: "Berlin", State: ""}},
		nil,
		deleteAsAdmin(),
	)

	suite.Require().NoError(err)
	suite.Require().Len(resp.Venues, 1)
	suite.Equal(venue.ID, resp.Venues[0].ID, "the ID names the venue, so no lookup by name can substitute another")
	suite.False(*resp.Venues[0].IsNewVenue, "the ID branch resolves an existing row rather than creating one")

	// Same payload without the ID. FindOrCreateVenue checks the state BEFORE
	// it looks the venue up by (name, city), so the fallback rejects this even
	// though the row exists. That ordering is what makes the ID branch the only
	// way to name a state-less venue.
	_, _, err = suite.showService.UpdateShowWithRelations(
		created.ID,
		&contracts.UpdateShowRequest{},
		[]contracts.CreateShowVenue{{Name: "Hall Ohne Zone", City: "Berlin", State: ""}},
		nil,
		deleteAsAdmin(),
	)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "venue state is required")
}

// TestCreateShow_RejectsMusicBeforeDoors covers the storage chokepoint, which
// is what protects the create callers that never run the handler's Resolve.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_RejectsMusicBeforeDoors() {
	user := suite.createTestUser()
	doors := time.Date(2026, 6, 15, 20, 0, 0, 0, time.UTC)
	music := doors.Add(-time.Hour)

	resp, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:     "Bad Order",
		EventDate: doors,
		DoorsAt:   &doors,
		MusicAt:   &music,
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "The Venue", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Test Artist", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})

	suite.Require().Error(err, "the service must reject music before doors, not only the handler")
	suite.Nil(resp)
}

// TestUpdateShowWithRelations_SetsShowTimes covers the path the PUT handler
// actually calls. UpdateShow above has no non-test callers, so without this the
// production edit path's write-through and response rebuild are unpinned.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShowWithRelations_SetsShowTimes() {
	created := suite.createTestShow()

	doors := time.Date(2026, 6, 15, 19, 0, 0, 0, time.UTC)
	music := time.Date(2026, 6, 15, 20, 0, 0, 0, time.UTC)

	resp, _, err := suite.showService.UpdateShowWithRelations(created.ID,
		&contracts.UpdateShowRequest{DoorsAt: contracts.NullableSet(doors), MusicAt: contracts.NullableSet(music)}, nil, nil, deleteAsAdmin())

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.DoorsAt)
	suite.Require().NotNil(resp.MusicAt)
	suite.Equal(doors.Unix(), resp.DoorsAt.Unix())
	suite.Equal(music.Unix(), resp.MusicAt.Unix())

	// Re-read, so the assertion covers what was written, not just what the
	// in-transaction builder echoed back.
	fetched, err := suite.showService.GetShow(created.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(fetched.DoorsAt)
	suite.Require().NotNil(fetched.MusicAt)
	suite.Equal(doors.Unix(), fetched.DoorsAt.Unix())
	suite.Equal(music.Unix(), fetched.MusicAt.Unix())
}

// TestUpdateShowWithRelations_PreservesShowTimes guards the relations path,
// which rebuilds the response from a separate builder than UpdateShow's.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShowWithRelations_PreservesShowTimes() {
	doors := time.Date(2026, 6, 15, 19, 0, 0, 0, time.UTC)
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.DoorsAt = &doors
	})

	newArtists := []contracts.CreateShowArtist{
		{Name: "Replacement Headliner", IsHeadliner: boolPtr(true)},
	}
	resp, _, err := suite.showService.UpdateShowWithRelations(created.ID, nil, nil, newArtists, deleteAsAdmin())

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.DoorsAt)
	suite.Equal(doors.Unix(), resp.DoorsAt.Unix())
	suite.Nil(resp.MusicAt)
}

func (suite *ShowServiceIntegrationTestSuite) TestUpdateShowWithRelations_ReplaceArtists() {
	created := suite.createTestShow()

	newArtists := []contracts.CreateShowArtist{
		{Name: "Replacement Headliner", IsHeadliner: boolPtr(true)},
		{Name: "Replacement Opener", IsHeadliner: boolPtr(false)},
	}

	resp, _, err := suite.showService.UpdateShowWithRelations(created.ID, nil, nil, newArtists, deleteAsAdmin())

	suite.Require().NoError(err)
	suite.Require().Len(resp.Artists, 2)
	suite.Equal("Replacement Headliner", resp.Artists[0].Name)
	suite.True(*resp.Artists[0].IsHeadliner)
	suite.Equal("Replacement Opener", resp.Artists[1].Name)
}

func (suite *ShowServiceIntegrationTestSuite) TestUpdateShowWithRelations_ReplaceVenues() {
	created := suite.createTestShow()

	newVenues := []contracts.CreateShowVenue{
		{Name: "Replacement Venue", City: "Tempe", State: "AZ"},
	}

	resp, _, err := suite.showService.UpdateShowWithRelations(created.ID, nil, newVenues, nil, deleteAsAdmin())

	suite.Require().NoError(err)
	suite.Require().Len(resp.Venues, 1)
	suite.Equal("Replacement Venue", resp.Venues[0].Name)
}

func (suite *ShowServiceIntegrationTestSuite) TestUpdateShowWithRelations_OrphanedArtist() {
	// Create a show with a unique artist
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Artists = []contracts.CreateShowArtist{
			{Name: "Soon Orphaned", IsHeadliner: boolPtr(true)},
		}
	})

	// Replace artists with a different one
	newArtists := []contracts.CreateShowArtist{
		{Name: "Brand New Star", IsHeadliner: boolPtr(true)},
	}

	_, orphans, err := suite.showService.UpdateShowWithRelations(created.ID, nil, nil, newArtists, deleteAsAdmin())

	suite.Require().NoError(err)
	suite.Require().Len(orphans, 1)
	suite.Equal("Soon Orphaned", orphans[0].Name)
}

func (suite *ShowServiceIntegrationTestSuite) TestUpdateShowWithRelations_NoOrphanIfStillAssociated() {
	// Create two shows sharing the same artist
	user := suite.createTestUser()
	req1 := &contracts.CreateShowRequest{
		Title:     "Show A",
		EventDate: time.Date(2026, 6, 10, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{Name: "Venue A", City: "Phoenix", State: "AZ"}},
		Artists: []contracts.CreateShowArtist{
			{Name: "Shared Artist", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	showA, err := suite.showService.CreateShow(req1)
	suite.Require().NoError(err)

	req2 := &contracts.CreateShowRequest{
		Title:     "Show B",
		EventDate: time.Date(2026, 6, 11, 20, 0, 0, 0, time.UTC),
		City:      "Tempe",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{Name: "Venue B", City: "Tempe", State: "AZ"}},
		Artists: []contracts.CreateShowArtist{
			{Name: "Shared Artist", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err = suite.showService.CreateShow(req2)
	suite.Require().NoError(err)

	// Remove the shared artist from Show A
	newArtists := []contracts.CreateShowArtist{
		{Name: "Different Artist", IsHeadliner: boolPtr(true)},
	}

	_, orphans, err := suite.showService.UpdateShowWithRelations(showA.ID, nil, nil, newArtists, deleteAsAdmin())

	suite.Require().NoError(err)
	// "Shared Artist" is still on Show B, so it should NOT be orphaned
	for _, o := range orphans {
		suite.NotEqual("Shared Artist", o.Name)
	}
}

// =============================================================================
// Group 3: Status Transitions
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestApproveShow_FromPending() {
	// Create a pending show by setting status to pending directly
	created := suite.createTestShow()
	suite.db.Model(&catalogm.Show{}).Where("id = ?", created.ID).Update("status", catalogm.ShowStatusPending)

	resp, err := suite.showService.ApproveShow(created.ID, false)

	suite.Require().NoError(err)
	suite.Equal("approved", resp.Status)
}

func (suite *ShowServiceIntegrationTestSuite) TestApproveShow_FromRejected() {
	created := suite.createTestShow()
	suite.db.Model(&catalogm.Show{}).Where("id = ?", created.ID).Updates(map[string]interface{}{
		"status":           catalogm.ShowStatusRejected,
		"rejection_reason": "Bad info",
	})

	resp, err := suite.showService.ApproveShow(created.ID, false)

	suite.Require().NoError(err)
	suite.Equal("approved", resp.Status)
	// Rejection reason should be cleared
	suite.True(resp.RejectionReason == nil || *resp.RejectionReason == "")
}

func (suite *ShowServiceIntegrationTestSuite) TestApproveShow_WithVenueVerification() {
	// Create show with an unverified venue
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:     "Verify Venue Show",
		EventDate: time.Date(2026, 7, 20, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: "Unverified Place", City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: "Verify Artist", IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  false, // non-admin creates unverified venue
	}
	created, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	// Set show to pending so we can approve it
	suite.db.Model(&catalogm.Show{}).Where("id = ?", created.ID).Update("status", catalogm.ShowStatusPending)

	resp, err := suite.showService.ApproveShow(created.ID, true)

	suite.Require().NoError(err)
	suite.Equal("approved", resp.Status)

	// Venue should now be verified
	var venue catalogm.Venue
	suite.db.First(&venue, resp.Venues[0].ID)
	suite.True(venue.Verified)
}

func (suite *ShowServiceIntegrationTestSuite) TestApproveShow_AlreadyApproved_Fails() {
	created := suite.createTestShow() // created as approved

	_, err := suite.showService.ApproveShow(created.ID, false)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "cannot be approved")
}

func (suite *ShowServiceIntegrationTestSuite) TestRejectShow_Success() {
	created := suite.createTestShow()
	suite.db.Model(&catalogm.Show{}).Where("id = ?", created.ID).Update("status", catalogm.ShowStatusPending)

	resp, err := suite.showService.RejectShow(created.ID, "Duplicate listing")

	suite.Require().NoError(err)
	suite.Equal("rejected", resp.Status)
	suite.Require().NotNil(resp.RejectionReason)
	suite.Equal("Duplicate listing", *resp.RejectionReason)
}

func (suite *ShowServiceIntegrationTestSuite) TestRejectShow_NotPending_Fails() {
	created := suite.createTestShow() // approved

	_, err := suite.showService.RejectShow(created.ID, "reason")

	suite.Require().Error(err)
	suite.Contains(err.Error(), "not pending")
}

func (suite *ShowServiceIntegrationTestSuite) TestUnpublishShow_AsSubmitter() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "Submitter Unpublish",
		EventDate:         time.Date(2026, 8, 10, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Unpub Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Unpub Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	created, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	resp, err := suite.showService.UnpublishShow(created.ID, user.ID, false)

	suite.Require().NoError(err)
	suite.Equal("private", resp.Status)
}

func (suite *ShowServiceIntegrationTestSuite) TestUnpublishShow_AsAdmin() {
	created := suite.createTestShow()
	adminID := uint(9999)

	resp, err := suite.showService.UnpublishShow(created.ID, adminID, true)

	suite.Require().NoError(err)
	suite.Equal("private", resp.Status)
}

func (suite *ShowServiceIntegrationTestSuite) TestMakePrivateShow_Success() {
	created := suite.createTestShow()
	suite.db.Model(&catalogm.Show{}).Where("id = ?", created.ID).Update("status", catalogm.ShowStatusPending)

	// Get the submitter ID
	var show catalogm.Show
	suite.db.First(&show, created.ID)

	resp, err := suite.showService.MakePrivateShow(created.ID, *show.SubmittedBy, false)

	suite.Require().NoError(err)
	suite.Equal("private", resp.Status)
}

func (suite *ShowServiceIntegrationTestSuite) TestMakePrivateShow_NotPending_Fails() {
	created := suite.createTestShow() // approved
	var show catalogm.Show
	suite.db.First(&show, created.ID)

	_, err := suite.showService.MakePrivateShow(created.ID, *show.SubmittedBy, false)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "can only make pending shows private")
}

func (suite *ShowServiceIntegrationTestSuite) TestPublishShow_Success() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "To Publish",
		EventDate:         time.Date(2026, 9, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Pub Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Pub Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		IsPrivate:         true,
	}
	created, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.Equal("private", created.Status)

	resp, err := suite.showService.PublishShow(created.ID, user.ID, false)

	suite.Require().NoError(err)
	suite.Equal("approved", resp.Status)
}

// Whether a user may see the show comes before whether they may change it, and
// both come before the status the change starts from.
func (suite *ShowServiceIntegrationTestSuite) TestStatusChange_RefusesAStranger() {
	stranger := suite.createTestUser()
	changes := map[string]struct {
		call         func(showID, userID uint, isAdmin bool) (*contracts.ShowResponse, error)
		unauthorized string
	}{
		"unpublish":    {suite.showService.UnpublishShow, apperrors.CodeShowUnpublishUnauthorized},
		"make private": {suite.showService.MakePrivateShow, apperrors.CodeShowMakePrivateUnauthorized},
		"publish":      {suite.showService.PublishShow, apperrors.CodeShowPublishUnauthorized},
	}
	show := suite.createTestShow()
	var submitted catalogm.Show
	suite.Require().NoError(suite.db.First(&submitted, show.ID).Error)
	suite.Require().NotNil(submitted.SubmittedBy)

	type start struct {
		status      catalogm.ShowStatus
		submittedBy *uint
	}
	var starts []start
	for _, status := range []catalogm.ShowStatus{
		catalogm.ShowStatusApproved, catalogm.ShowStatusPending, catalogm.ShowStatusPrivate, catalogm.ShowStatusRejected,
	} {
		starts = append(starts, start{status, submitted.SubmittedBy}, start{status, nil})
	}

	for name, change := range changes {
		for _, from := range starts {
			status := from.status
			msg := fmt.Sprintf("%s, %s, has a submitter: %t", name, status, from.submittedBy != nil)
			suite.Require().NoError(suite.db.Model(&catalogm.Show{}).Where("id = ?", show.ID).
				Updates(map[string]any{"status": status, "submitted_by": from.submittedBy}).Error)

			_, err := change.call(show.ID, stranger.ID, false)

			want := apperrors.CodeShowNotFound
			if status == catalogm.ShowStatusApproved {
				want = change.unauthorized
			}
			var showErr *apperrors.ShowError
			suite.Require().ErrorAs(err, &showErr, msg)
			suite.Equal(want, showErr.Code, msg)

			var stored catalogm.Show
			suite.Require().NoError(suite.db.First(&stored, show.ID).Error)
			suite.Equal(status, stored.Status, msg)
		}
	}
}

// =============================================================================
// Group 4: Duplicate Detection
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_DuplicateHeadliner_SameVenueSameDay_Fails() {
	user := suite.createTestUser()
	eventDate := time.Date(2026, 11, 1, 20, 0, 0, 0, time.UTC)

	req := &contracts.CreateShowRequest{
		Title:             "First Show",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Dup Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Dup Headliner", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	// Try creating duplicate
	req2 := &contracts.CreateShowRequest{
		Title:             "Second Show (duplicate)",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Dup Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Dup Headliner", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err = suite.showService.CreateShow(req2)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "already performing")
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_DuplicateHeadliner_CaseInsensitive() {
	user := suite.createTestUser()
	eventDate := time.Date(2026, 11, 2, 20, 0, 0, 0, time.UTC)

	req := &contracts.CreateShowRequest{
		Title:             "Original Case Show",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Case Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "The Band", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	// Try with different case
	req2 := &contracts.CreateShowRequest{
		Title:             "Case Insensitive Dup",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "case venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "the band", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err = suite.showService.CreateShow(req2)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "already performing")
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_DuplicateHeadliner_DifferentDay_OK() {
	user := suite.createTestUser()

	req := &contracts.CreateShowRequest{
		Title:             "Day 1",
		EventDate:         time.Date(2026, 11, 3, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Multi Day Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Day Headliner", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	// Same headliner, same venue, DIFFERENT day
	req2 := &contracts.CreateShowRequest{
		Title:             "Day 2",
		EventDate:         time.Date(2026, 11, 4, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Multi Day Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Day Headliner", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	resp, err := suite.showService.CreateShow(req2)

	suite.Require().NoError(err)
	suite.NotNil(resp)
}

// TestCreateShow_SameDayDifferentTime_OK is the PSY-752 regression guard:
// a matinee (15:00) and an evening (21:00) show with the SAME headliner at the
// SAME venue on the SAME calendar day are distinct shows, not duplicates. The
// dedup key is the full event_date TIMESTAMPTZ (PSY-559), so the second create
// must succeed. The prior same-day RANGE check threw away the time component
// and false-flagged the evening show as a duplicate.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_SameDayDifferentTime_OK() {
	user := suite.createTestUser()

	matinee := &contracts.CreateShowRequest{
		Title:             "Matinee Set",
		EventDate:         time.Date(2026, 6, 1, 15, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Two-Set Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Two-Set Headliner", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	matineeResp, err := suite.showService.CreateShow(matinee)
	suite.Require().NoError(err)
	suite.Require().NotNil(matineeResp)

	// Same headliner, same venue, same DAY but a different time-of-day.
	evening := &contracts.CreateShowRequest{
		Title:             "Evening Set",
		EventDate:         time.Date(2026, 6, 1, 21, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Two-Set Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Two-Set Headliner", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	eveningResp, err := suite.showService.CreateShow(evening)

	suite.Require().NoError(err, "matinee + evening at same venue/headliner are distinct shows (PSY-559), not duplicates")
	suite.Require().NotNil(eveningResp)
	suite.NotEqual(matineeResp.ID, eveningResp.ID, "both shows should persist as distinct rows")
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_DuplicateHeadliner_DifferentVenue_OK() {
	user := suite.createTestUser()
	eventDate := time.Date(2026, 11, 5, 20, 0, 0, 0, time.UTC)

	req := &contracts.CreateShowRequest{
		Title:             "Venue 1",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Venue Alpha", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Venue Hopper", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	// Same headliner, same day, DIFFERENT venue
	req2 := &contracts.CreateShowRequest{
		Title:             "Venue 2",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Venue Beta", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Venue Hopper", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	resp, err := suite.showService.CreateShow(req2)

	suite.Require().NoError(err)
	suite.NotNil(resp)
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_NoHeadliner_DifferentFirstArtist_OK() {
	user := suite.createTestUser()
	eventDate := time.Date(2026, 11, 6, 20, 0, 0, 0, time.UTC)

	// First show with no explicit headliner — first artist used for dedup
	req := &contracts.CreateShowRequest{
		Title:     "No Headliner 1",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{Name: "NH Venue", City: "Phoenix", State: "AZ"}},
		Artists: []contracts.CreateShowArtist{
			{Name: "Opener Only", IsHeadliner: boolPtr(false)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	// Different first artist, same venue and date — should succeed
	req2 := &contracts.CreateShowRequest{
		Title:     "No Headliner 2",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{Name: "NH Venue", City: "Phoenix", State: "AZ"}},
		Artists: []contracts.CreateShowArtist{
			{Name: "Opener Only 2", IsHeadliner: boolPtr(false)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	resp, err := suite.showService.CreateShow(req2)

	suite.Require().NoError(err)
	suite.NotNil(resp)
}

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_NoHeadliner_SameFirstArtist_SameVenue_Fails() {
	user := suite.createTestUser()
	eventDate := time.Date(2026, 11, 7, 20, 0, 0, 0, time.UTC)

	// First show — no headliner flag, first artist is "The Growlers"
	req := &contracts.CreateShowRequest{
		Title:     "Growlers Show 1",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{Name: "Fallback Dedup Venue", City: "Phoenix", State: "AZ"}},
		Artists: []contracts.CreateShowArtist{
			{Name: "The Growlers"},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	// Duplicate — same first artist, same venue, same day, no headliner
	req2 := &contracts.CreateShowRequest{
		Title:     "Growlers Show 2 (duplicate)",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{Name: "Fallback Dedup Venue", City: "Phoenix", State: "AZ"}},
		Artists: []contracts.CreateShowArtist{
			{Name: "The Growlers"},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err = suite.showService.CreateShow(req2)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "already performing")
}

// TestCreateShow_DuplicateErrorClaimsNoRoleForTheMatchedArtist pins the guard's
// copy on the bill that used to make it lie. The existing bill is CURATED and
// the probed artist is stored as its OPENER at position 0, so the row the guard
// reaches through its position arm is not a headliner and the message must not
// call it one.
//
// The guard still fires here on purpose; see checkDuplicateHeadlinerConflicts.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_DuplicateErrorClaimsNoRoleForTheMatchedArtist() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()
	venue := []contracts.CreateShowVenue{{Name: "Role Claim Venue", City: "Phoenix", State: "AZ"}}

	_, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:     "Curated Bill",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    venue,
		Artists: []contracts.CreateShowArtist{
			{Name: "Role Claim Opener", SetType: strPtr(contracts.SetTypeOpener)},
			{Name: "Role Claim Headliner", SetType: strPtr(contracts.SetTypeHeadliner)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)

	_, err = suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Rebilled Show",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            venue,
		Artists:           []contracts.CreateShowArtist{{Name: "Role Claim Opener", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})

	suite.Require().Error(err)
	suite.Contains(err.Error(), "'Role Claim Opener' is already performing",
		"the guard produced this, not the index, and it names the artist without a role")
	suite.NotContains(err.Error(), "headliner",
		"the matched row is a curated opener, so the copy must claim no role")

	// The stored row really is a curated opener at position 0, so the guard
	// reached it through its position arm and not its set_type arm.
	var stored catalogm.ShowArtist
	suite.Require().NoError(suite.db.
		Joins("JOIN artists ON artists.id = show_artists.artist_id").
		Where("artists.name = ? AND show_artists.position = 0", "Role Claim Opener").
		First(&stored).Error)
	suite.Equal(contracts.SetTypeOpener, stored.SetType)
}

// TestCreateShow_PartiallyCuratedTopActIsStillDuplicateChecked covers a
// PARTIALLY CURATED bill: one act states 'opener', the top act is pinned
// is_headliner=false by its caller and is stored 'performer' at position 0.
//
// Because some act is curated, headlineSlotSQL takes its CURATED arm and finds
// no 'headliner' row, so it reads this bill as having no headline slot. That is
// the shape where the two predicates diverge: on a fully uncurated bill
// headlineSlotSQL falls back to position 0 and agrees with the guard.
//
// Reachability, since it decides how much the divergence matters. The REQUEST
// shape built here needs a caller that pins the flag false on an act it has not
// otherwise described, which the community fulfiller and ConfirmShowImport both
// do; an act that simply omits both fields keeps the headline slot instead. The
// STORED bill is not caller-specific: the form offers every act, including the
// first, the full role list with "slot unknown" among them, and flyer extraction
// resolves an act the extractor said nothing about to 'performer'. So a curated
// bill with no 'headliner' row arrives from ordinary form use too.
//
// The position arm is the only reason it is duplicate-checked at all.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_PartiallyCuratedTopActIsStillDuplicateChecked() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()
	venue := []contracts.CreateShowVenue{{Name: "Partial Curation Venue", City: "Phoenix", State: "AZ"}}

	existing, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:     "Partially Curated Bill",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    venue,
		Artists: []contracts.CreateShowArtist{
			// Top act pinned out of the headline slot by its caller.
			{Name: "Partial Top Act", IsHeadliner: boolPtr(false)},
			{Name: "Partial Support Act", SetType: strPtr(contracts.SetTypeOpener)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)

	// Precondition, scoped to this show so an unrelated fixture cannot decide
	// it: the bill really has no headliner row, so headlineSlotSQL takes its
	// curated arm and finds no headline slot.
	var headlinerRows int64
	suite.Require().NoError(suite.db.Model(&catalogm.ShowArtist{}).
		Where("show_id = ? AND set_type = ?", existing.ID, contracts.SetTypeHeadliner).
		Count(&headlinerRows).Error)
	suite.Require().Equal(int64(0), headlinerRows, "no row on this bill states 'headliner'")

	_, err = suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Partial Rebill",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            venue,
		Artists:           []contracts.CreateShowArtist{{Name: "Partial Top Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})

	suite.Require().Error(err)
	suite.Contains(err.Error(), "'Partial Top Act' is already performing",
		"the position arm must still catch a bill whose top act states nothing")
	suite.NotContains(strings.ToLower(err.Error()), "duplicate key",
		"the guard refuses this, so the index never has to")
}

// =============================================================================
// Group 4b: Denormalised dedup columns + partial unique index (PSY-576)
// =============================================================================

// TestCreateShow_PopulatesShowArtistDedupColumns verifies that
// CreateShow stamps the denormalized (event_date, venue_id) columns on
// every show_artists row it inserts so the partial unique index
// `shows_artist_venue_eventdate_uniq` covers the new rows.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_PopulatesShowArtistDedupColumns() {
	user := suite.createTestUser()
	eventDate := time.Date(2027, 1, 15, 21, 0, 0, 0, time.UTC)

	req := &contracts.CreateShowRequest{
		Title:     "Denorm Cols Show",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{Name: "Denorm Venue", City: "Phoenix", State: "AZ"}},
		Artists: []contracts.CreateShowArtist{
			{Name: "Denorm Headliner", IsHeadliner: boolPtr(true)},
			{Name: "Denorm Opener", IsHeadliner: boolPtr(false)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	resp, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Require().Len(resp.Venues, 1)

	expectedVenueID := resp.Venues[0].ID

	var rows []catalogm.ShowArtist
	err = suite.db.Where("show_id = ?", resp.ID).Order("position ASC").Find(&rows).Error
	suite.Require().NoError(err)
	suite.Require().Len(rows, 2, "expected 2 show_artists rows")

	for _, row := range rows {
		suite.Require().NotNilf(row.EventDate, "show_artists row %d should have event_date populated", row.ArtistID)
		suite.Require().NotNilf(row.VenueID, "show_artists row %d should have venue_id populated", row.ArtistID)
		suite.True(row.EventDate.UTC().Equal(eventDate.UTC()),
			"event_date should match show.event_date (got %v, want %v)", row.EventDate.UTC(), eventDate.UTC())
		suite.Equal(expectedVenueID, *row.VenueID, "venue_id should match the show's primary venue")
	}
}

// TestUpdateShow_CascadesEventDateToShowArtists verifies that updating
// shows.event_date cascades through to show_artists.event_date so the
// partial unique index stays aligned with the canonical truth.
func (suite *ShowServiceIntegrationTestSuite) TestUpdateShow_CascadesEventDateToShowArtists() {
	user := suite.createTestUser()
	originalDate := time.Date(2027, 2, 1, 20, 0, 0, 0, time.UTC)
	newDate := time.Date(2027, 2, 8, 20, 0, 0, 0, time.UTC)

	req := &contracts.CreateShowRequest{
		Title:             "Cascade Date Show",
		EventDate:         originalDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Cascade Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Cascade Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	resp, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	_, err = suite.showService.UpdateShow(resp.ID, &contracts.UpdateShowRequest{
		EventDate: &newDate,
	})
	suite.Require().NoError(err)

	var row catalogm.ShowArtist
	err = suite.db.Where("show_id = ?", resp.ID).First(&row).Error
	suite.Require().NoError(err)
	suite.Require().NotNil(row.EventDate)
	suite.True(row.EventDate.UTC().Equal(newDate.UTC()),
		"show_artists.event_date should follow shows.event_date after UpdateShow (got %v, want %v)",
		row.EventDate.UTC(), newDate.UTC())
}

// TestCreateShow_DuplicateHeadliner_SurfacesAsCleanError verifies that
// the second of two identical-dedup-key shows is rejected with the
// human-readable "already performing" error (from the advisory-lock
// pre-check) rather than a raw Postgres unique-violation. The new
// partial index is a backstop, but users should never see the raw DB
// error string.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_DuplicateDedupKey_SurfacesAsCleanError() {
	user := suite.createTestUser()
	eventDate := time.Date(2027, 3, 1, 20, 0, 0, 0, time.UTC)

	req := &contracts.CreateShowRequest{
		Title:             "Clean Error 1",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Clean Error Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Clean Error Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	req2 := &contracts.CreateShowRequest{
		Title:             "Clean Error 2",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Clean Error Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Clean Error Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err = suite.showService.CreateShow(req2)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "already performing",
		"duplicate insert should be caught by the advisory-lock pre-check, not the partial unique index (raw pg error)")
	suite.NotContains(strings.ToLower(err.Error()), "duplicate key",
		"user-facing error should not leak the raw Postgres unique-violation string")
}

// TestCreateShow_DirectInsertHitsPartialUniqueIndex verifies the
// partial unique index `shows_artist_venue_eventdate_uniq` actually
// fires when the application-layer pre-check is bypassed (e.g. a bulk
// import script writing directly to show_artists). This is the
// structural backstop the ticket adds.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_DirectInsertHitsPartialUniqueIndex() {
	user := suite.createTestUser()
	eventDate := time.Date(2027, 4, 1, 20, 0, 0, 0, time.UTC)

	req := &contracts.CreateShowRequest{
		Title:             "Index Backstop Show",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Index Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Index Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	resp, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.Require().Len(resp.Venues, 1)
	suite.Require().Len(resp.Artists, 1)

	// Create a sibling show (different show ID, same dedup key) so we
	// have a second row to attempt the conflicting insert from.
	siblingShow := &catalogm.Show{
		Title:     "Index Backstop Sibling",
		EventDate: eventDate.UTC(),
		Status:    catalogm.ShowStatusApproved,
	}
	err = suite.db.Create(siblingShow).Error
	suite.Require().NoError(err)

	venueID := resp.Venues[0].ID
	artistID := resp.Artists[0].ID
	conflicting := catalogm.ShowArtist{
		ShowID:    siblingShow.ID,
		ArtistID:  artistID,
		Position:  0,
		SetType:   "headliner",
		EventDate: &eventDate,
		VenueID:   &venueID,
	}
	err = suite.db.Create(&conflicting).Error
	suite.Require().Error(err, "direct insert with duplicate (artist_id, venue_id, event_date) should be blocked by the partial unique index")
}

// =============================================================================
// Group 5: Listing & Filtering
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestGetShows_FilterByCity() {
	user := suite.createTestUser()

	// Phoenix show
	req1 := &contracts.CreateShowRequest{
		Title:             "Phoenix Show",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "PHX Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "PHX Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req1)
	suite.Require().NoError(err)

	// Tucson show
	req2 := &contracts.CreateShowRequest{
		Title:             "Tucson Show",
		EventDate:         time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC),
		City:              "Tucson",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "TUC Venue", City: "Tucson", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "TUC Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err = suite.showService.CreateShow(req2)
	suite.Require().NoError(err)

	resp, total, err := suite.showService.GetShows(
		map[string]interface{}{"city": "Phoenix"},
		contracts.ShowsQuery{Limit: 50},
	)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(int64(1), total)
	suite.Equal("Phoenix Show", resp[0].Title)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetShows_FilterByDateRange() {
	user := suite.createTestUser()

	dates := []time.Time{
		time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 20, 20, 0, 0, 0, time.UTC),
	}

	for i, d := range dates {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("Date Show %d", i),
			EventDate:         d,
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("Date Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("Date Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	resp, total, err := suite.showService.GetShows(map[string]interface{}{
		"from_date": time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
		"to_date":   time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
	}, contracts.ShowsQuery{Limit: 50})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(int64(1), total)
	suite.Equal("Date Show 1", resp[0].Title)
}

// A negative page window must not reopen the unbounded read PSY-1748 closed.
//
// This is the guard that matters most here, because GORM's two failure modes
// differ: a negative OFFSET produces `OFFSET -1` and Postgres rejects the
// statement, which is loud; a negative LIMIT silently CANCELS the limit clause
// and hands back the entire approved catalog hydrated with every bill, a 200
// indistinguishable from a working response. The huma `minimum:` tags only
// cover the HTTP path, so the clamp lives in the service and is pinned here.
func (suite *ShowServiceIntegrationTestSuite) TestGetShows_NegativePageWindowIsClamped() {
	user := suite.createTestUser()

	for i := 0; i < 3; i++ {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("Clamp Show %d", i),
			EventDate:         time.Date(2026, 12, 1+i, 20, 0, 0, 0, time.UTC),
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("Clamp Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("Clamp Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	// Negative limit: clamped to 0 (no rows), NOT passed through as "unlimited".
	resp, total, err := suite.showService.GetShows(
		map[string]interface{}{},
		contracts.ShowsQuery{Limit: -1},
	)
	suite.Require().NoError(err)
	suite.Empty(resp, "a negative limit must not return the whole table")
	suite.Equal(int64(3), total, "clamping the window must not change the reported total")

	// Negative offset: clamped to 0 rather than reaching Postgres as OFFSET -1.
	resp, total, err = suite.showService.GetShows(
		map[string]interface{}{},
		contracts.ShowsQuery{Limit: 2, Offset: -5},
	)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 2)
	suite.Equal("Clamp Show 0", resp[0].Title)
	suite.Equal(int64(3), total)
}

// The page window bounds the rows while the total keeps describing the whole
// matching set, so a caller can page a filtered list.
func (suite *ShowServiceIntegrationTestSuite) TestGetShows_PagesWithFilterAwareTotal() {
	user := suite.createTestUser()

	for i := 0; i < 4; i++ {
		city := "Phoenix"
		if i == 3 {
			city = "Tucson"
		}
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("Page Show %d", i),
			EventDate:         time.Date(2026, 11, 1+i, 20, 0, 0, 0, time.UTC),
			City:              city,
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("Page Venue %d", i), City: city, State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("Page Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	first, total, err := suite.showService.GetShows(
		map[string]interface{}{"city": "Phoenix"},
		contracts.ShowsQuery{Limit: 2},
	)
	suite.Require().NoError(err)
	suite.Require().Len(first, 2)
	suite.Equal(int64(3), total, "total counts the filtered set, not the page and not the table")
	suite.Equal("Page Show 0", first[0].Title)
	suite.Equal("Page Show 1", first[1].Title)

	second, total, err := suite.showService.GetShows(
		map[string]interface{}{"city": "Phoenix"},
		contracts.ShowsQuery{Limit: 2, Offset: 2},
	)
	suite.Require().NoError(err)
	suite.Require().Len(second, 1)
	suite.Equal(int64(3), total)
	suite.Equal("Page Show 2", second[0].Title)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetUserSubmissions_Success() {
	user := suite.createTestUser()
	otherUser := suite.createTestUser()

	// Create 2 shows for user
	for i := 0; i < 2; i++ {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("User Show %d", i),
			EventDate:         time.Date(2026, 12, 1+i, 20, 0, 0, 0, time.UTC),
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("Sub Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("Sub Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	// Create 1 show for other user
	req := &contracts.CreateShowRequest{
		Title:             "Other User Show",
		EventDate:         time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Other Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Other Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &otherUser.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	shows, total, err := suite.showService.GetUserSubmissions(user.ID, 10, 0)

	suite.Require().NoError(err)
	suite.Equal(2, total)
	suite.Len(shows, 2)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetPendingShows_Success() {
	user := suite.createTestUser()

	// Create 2 shows, set one to pending
	req1 := &contracts.CreateShowRequest{
		Title:             "Pending Show",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Pending Venue 1", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Pending Artist 1", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	show1, err := suite.showService.CreateShow(req1)
	suite.Require().NoError(err)
	suite.db.Model(&catalogm.Show{}).Where("id = ?", show1.ID).Update("status", catalogm.ShowStatusPending)

	req2 := &contracts.CreateShowRequest{
		Title:             "Approved Show",
		EventDate:         time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Pending Venue 2", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Pending Artist 2", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err = suite.showService.CreateShow(req2)
	suite.Require().NoError(err)

	shows, total, err := suite.showService.GetPendingShows(10, 0, nil)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(shows, 1)
	suite.Equal("Pending Show", shows[0].Title)
}

// seedQueueShows writes n shows that tie on every column the admin queues sort
// by, each at venue, and returns their IDs in insertion order.
func (suite *ShowServiceIntegrationTestSuite) seedQueueShows(n int, status catalogm.ShowStatus, source catalogm.ShowSource, venue catalogm.Venue) []uint {
	at := time.Date(2027, 1, 9, 20, 0, 0, 0, time.UTC)
	ids := make([]uint, 0, n)
	for i := 0; i < n; i++ {
		show := catalogm.Show{
			Title: fmt.Sprintf("Queue %d", i), EventDate: at, Status: status, Source: source,
			CreatedAt: at, UpdatedAt: at,
		}
		suite.Require().NoError(suite.db.Create(&show).Error)
		suite.Require().NoError(suite.db.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venue.ID}).Error)
		ids = append(ids, show.ID)
	}
	return ids
}

func (suite *ShowServiceIntegrationTestSuite) seedQueueVenue(name, city string) catalogm.Venue {
	venue := catalogm.Venue{Name: name, City: city, State: "AZ"}
	suite.Require().NoError(suite.db.Create(&venue).Error)
	return venue
}

func (suite *ShowServiceIntegrationTestSuite) TestAdminShowQueues_TiedRowsPageByID() {
	venue := suite.seedQueueVenue("Queue Hall", "Phoenix")
	pending := suite.seedQueueShows(5, catalogm.ShowStatusPending, catalogm.ShowSourceUser, venue)
	rejected := suite.seedQueueShows(5, catalogm.ShowStatusRejected, catalogm.ShowSourceUser, venue)
	slices.Reverse(rejected)

	venueFilter := &contracts.PendingShowsFilter{VenueID: &venue.ID}
	for name, queue := range map[string]struct {
		want []uint
		list func(offset int) ([]*contracts.ShowResponse, int64, error)
	}{
		"pending": {pending, func(o int) ([]*contracts.ShowResponse, int64, error) {
			return suite.showService.GetPendingShows(2, o, nil)
		}},
		"pending at venue": {pending, func(o int) ([]*contracts.ShowResponse, int64, error) {
			return suite.showService.GetPendingShows(2, o, venueFilter)
		}},
		"rejected": {rejected, func(o int) ([]*contracts.ShowResponse, int64, error) {
			return suite.showService.GetRejectedShows(2, o, "")
		}},
	} {
		var got []uint
		for offset := 0; offset < 6; offset += 2 {
			page, total, err := queue.list(offset)
			suite.Require().NoError(err, name)
			suite.Equal(int64(5), total, name)
			for _, show := range page {
				got = append(got, show.ID)
			}
		}
		suite.Equal(queue.want, got, name)
	}
}

func (suite *ShowServiceIntegrationTestSuite) TestGetPendingShows_FiltersNarrowRowsAndTotal() {
	here := suite.seedQueueVenue("Here Hall", "Phoenix")
	there := suite.seedQueueVenue("There Hall", "Phoenix")
	const user, discovery = catalogm.ShowSourceUser, catalogm.ShowSourceDiscovery
	userHere := suite.seedQueueShows(1, catalogm.ShowStatusPending, user, here)
	foundHere := suite.seedQueueShows(2, catalogm.ShowStatusPending, discovery, here)
	foundThere := suite.seedQueueShows(3, catalogm.ShowStatusPending, discovery, there)

	source := string(discovery)
	for name, tc := range map[string]struct {
		filter contracts.PendingShowsFilter
		want   []uint
	}{
		"venue":            {contracts.PendingShowsFilter{VenueID: &here.ID}, slices.Concat(userHere, foundHere)},
		"source":           {contracts.PendingShowsFilter{Source: &source}, slices.Concat(foundHere, foundThere)},
		"venue and source": {contracts.PendingShowsFilter{VenueID: &here.ID, Source: &source}, foundHere},
	} {
		shows, total, err := suite.showService.GetPendingShows(50, 0, &tc.filter)
		suite.Require().NoError(err, name)
		var got []uint
		for _, show := range shows {
			got = append(got, show.ID)
		}
		suite.ElementsMatch(tc.want, got, name)
		suite.Equal(int64(len(tc.want)), total, name)
	}
}

func (suite *ShowServiceIntegrationTestSuite) TestGetPendingShowFilterOptions() {
	empty, err := suite.showService.GetPendingShowFilterOptions()
	suite.Require().NoError(err)
	suite.Equal([]string{}, empty.Sources)
	suite.Equal([]contracts.PendingShowFilterVenue{}, empty.Venues)

	tin := suite.seedQueueVenue("tin roof hall", "Phoenix")
	lampTempe := suite.seedQueueVenue("The Lamp Room", "Tempe")
	lampMesa := suite.seedQueueVenue("The Lamp Room", "Mesa")
	valley := suite.seedQueueVenue("Valley Bar", "Phoenix")
	elsewhere := suite.seedQueueVenue("Approved Only", "Phoenix")
	suite.seedQueueShows(3, catalogm.ShowStatusPending, catalogm.ShowSourceDiscovery, valley)
	suite.seedQueueShows(1, catalogm.ShowStatusPending, catalogm.ShowSourceDiscovery, lampTempe)
	suite.seedQueueShows(1, catalogm.ShowStatusPending, catalogm.ShowSourceDiscovery, lampMesa)
	suite.seedQueueShows(1, catalogm.ShowStatusPending, catalogm.ShowSourceDiscovery, tin)
	suite.seedQueueShows(1, catalogm.ShowStatusApproved, catalogm.ShowSourceUser, elsewhere)

	options, err := suite.showService.GetPendingShowFilterOptions()
	suite.Require().NoError(err)
	suite.Equal([]string{"discovery"}, options.Sources)
	suite.Equal([]contracts.PendingShowFilterVenue{
		{ID: lampTempe.ID, Name: "The Lamp Room", City: "Tempe", State: "AZ"},
		{ID: lampMesa.ID, Name: "The Lamp Room", City: "Mesa", State: "AZ"},
		{ID: tin.ID, Name: "tin roof hall", City: "Phoenix", State: "AZ"},
		{ID: valley.ID, Name: "Valley Bar", City: "Phoenix", State: "AZ"},
	}, options.Venues)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetRejectedShows_Success() {
	user := suite.createTestUser()

	req := &contracts.CreateShowRequest{
		Title:             "Rejected Show",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Reject Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Reject Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	show, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.db.Model(&catalogm.Show{}).Where("id = ?", show.ID).Updates(map[string]interface{}{
		"status":           catalogm.ShowStatusRejected,
		"rejection_reason": "Spam",
	})

	shows, total, err := suite.showService.GetRejectedShows(10, 0, "")

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(shows, 1)
	suite.Equal("Rejected Show", shows[0].Title)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetRejectedShows_WithSearch() {
	user := suite.createTestUser()

	// Create 2 rejected shows
	for i, reason := range []string{"Duplicate entry", "Spam content"} {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("Rejected %d", i),
			EventDate:         time.Date(2026, 12, 1+i, 20, 0, 0, 0, time.UTC),
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("Search Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("Search Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		show, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
		suite.db.Model(&catalogm.Show{}).Where("id = ?", show.ID).Updates(map[string]interface{}{
			"status":           catalogm.ShowStatusRejected,
			"rejection_reason": reason,
		})
	}

	shows, total, err := suite.showService.GetRejectedShows(10, 0, "Spam")

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(shows, 1)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetUpcomingShows_Pagination() {
	user := suite.createTestUser()

	// Create 5 future shows with distinct dates (no sub-second precision issues)
	baseDate := time.Date(2027, 6, 1, 20, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("Upcoming %d", i),
			EventDate:         baseDate.AddDate(0, 0, i),
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("Up Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("Up Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	// Page 1: get 3
	page1, cursor1, total1, err := suite.showService.GetUpcomingShows("UTC", "", 3, false, nil)
	suite.Require().NoError(err)
	suite.Require().Len(page1, 3)
	suite.Require().NotNil(cursor1, "should have a next cursor when more results exist")
	suite.Equal(int64(5), total1, "total is the full matching set, not the page length")

	// Page 2: use cursor, expect remaining 2
	page2, cursor2, total2, err := suite.showService.GetUpcomingShows("UTC", *cursor1, 3, false, nil)
	suite.Require().NoError(err)
	suite.Require().Len(page2, 2, "page 2 should have exactly the remaining 2 shows")
	suite.Nil(cursor2, "should be no more pages after page 2")
	suite.Equal(int64(5), total2, "total must not shrink as the cursor advances")

	// Verify no overlap: page 2 IDs must not appear in page 1
	page1IDs := map[uint]bool{}
	for _, s := range page1 {
		page1IDs[s.ID] = true
	}
	for _, s := range page2 {
		suite.False(page1IDs[s.ID], "show ID %d appeared on both pages", s.ID)
	}

	// Verify chronological ordering across pages
	suite.True(page2[0].EventDate.After(page1[len(page1)-1].EventDate) ||
		(page2[0].EventDate.Equal(page1[len(page1)-1].EventDate) && page2[0].ID > page1[len(page1)-1].ID),
		"page 2 first show should come strictly after page 1 last show")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetShowCities_Success() {
	user := suite.createTestUser()

	// Create shows in different cities
	cities := []struct{ city, state string }{
		{"Phoenix", "AZ"},
		{"Phoenix", "AZ"},
		{"Tucson", "AZ"},
	}
	for i, c := range cities {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("City Show %d", i),
			EventDate:         time.Now().UTC().AddDate(0, 0, i+1),
			City:              c.city,
			State:             c.state,
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("City Venue %d", i), City: c.city, State: c.state}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("City Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	results, err := suite.showService.GetShowCities("UTC", nil, contracts.ShowCalendarWindow{})

	suite.Require().NoError(err)
	suite.GreaterOrEqual(len(results), 2)

	// Phoenix should have more shows
	cityMap := make(map[string]int)
	rowByCity := make(map[string]contracts.ShowCityResponse)
	for _, r := range results {
		cityMap[r.City] = r.ShowCount
		rowByCity[r.City] = r
	}
	suite.Equal(2, cityMap["Phoenix"])
	suite.Equal(1, cityMap["Tucson"])

	// PSY-981: each city carries its geocoded centroid (same offline GeoNames
	// source as PSY-985 venue coords). Phoenix/Tucson are populous enough to be
	// in the cities15000 dataset, so both coords are non-nil and near the known
	// centroids. The frontend uses these to pick the NEAREST has-shows city for
	// a visitor whose exact city has no shows (Paradise Valley -> Phoenix).
	phx := rowByCity["Phoenix"]
	suite.Require().NotNil(phx.Latitude, "Phoenix latitude should be populated from the geocoder")
	suite.Require().NotNil(phx.Longitude, "Phoenix longitude should be populated from the geocoder")
	suite.InDelta(33.4484, *phx.Latitude, 0.5, "Phoenix latitude near the known centroid")
	suite.InDelta(-112.0740, *phx.Longitude, 0.5, "Phoenix longitude near the known centroid")

	tuc := rowByCity["Tucson"]
	suite.Require().NotNil(tuc.Latitude, "Tucson latitude should be populated from the geocoder")
	suite.Require().NotNil(tuc.Longitude, "Tucson longitude should be populated from the geocoder")
	suite.InDelta(32.2217, *tuc.Latitude, 0.5, "Tucson latitude near the known centroid")
}

// =============================================================================
// Group 6: Status Flags
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestSetShowSoldOut() {
	created := suite.createTestShow()

	// Set sold out
	resp, err := suite.showService.SetShowSoldOut(created.ID, true)
	suite.Require().NoError(err)
	suite.True(resp.IsSoldOut)

	// Clear sold out
	resp, err = suite.showService.SetShowSoldOut(created.ID, false)
	suite.Require().NoError(err)
	suite.False(resp.IsSoldOut)
}

func (suite *ShowServiceIntegrationTestSuite) TestSetShowCancelled() {
	created := suite.createTestShow()

	// Set cancelled
	resp, err := suite.showService.SetShowCancelled(created.ID, true)
	suite.Require().NoError(err)
	suite.True(resp.IsCancelled)

	// Clear cancelled
	resp, err = suite.showService.SetShowCancelled(created.ID, false)
	suite.Require().NoError(err)
	suite.False(resp.IsCancelled)
}

// =============================================================================
// Group 7: ParseShowMarkdown (Pure Logic -- no DB needed)
// =============================================================================

func TestParseShowMarkdown_Valid(t *testing.T) {
	svc := &ShowService{} // nil db is fine -- ParseShowMarkdown doesn't use it
	content := []byte(`---
version: "1.0"
exported_at: "2026-01-15T12:00:00Z"
show:
  title: "Rock Night"
  event_date: "2026-07-15T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "approved"
venues:
  - name: "Valley Bar"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "The Band"
    position: 0
    set_type: "headliner"
  - name: "Opener"
    position: 1
    set_type: "opener"
---

## Description

A great rock show with two bands.
`)

	parsed, err := svc.ParseShowMarkdown(content)

	assert.NoError(t, err)
	assert.NotNil(t, parsed)
	assert.Equal(t, "Rock Night", parsed.Frontmatter.Show.Title)
	assert.Equal(t, "2026-07-15T20:00:00Z", parsed.Frontmatter.Show.EventDate)
	assert.Equal(t, "Phoenix", parsed.Frontmatter.Show.City)
	assert.Equal(t, "AZ", parsed.Frontmatter.Show.State)
	assert.Equal(t, "approved", parsed.Frontmatter.Show.Status)
	assert.Len(t, parsed.Frontmatter.Venues, 1)
	assert.Equal(t, "Valley Bar", parsed.Frontmatter.Venues[0].Name)
	assert.Len(t, parsed.Frontmatter.Artists, 2)
	assert.Equal(t, "The Band", parsed.Frontmatter.Artists[0].Name)
	assert.Equal(t, "headliner", parsed.Frontmatter.Artists[0].SetType)
	assert.Equal(t, "Opener", parsed.Frontmatter.Artists[1].Name)
	assert.Equal(t, "opener", parsed.Frontmatter.Artists[1].SetType)
	assert.Equal(t, "A great rock show with two bands.", parsed.Description)
}

func TestParseShowMarkdown_MinimalFrontmatter(t *testing.T) {
	svc := &ShowService{}
	content := []byte(`---
show:
  title: "Minimal"
  event_date: "2026-01-01T00:00:00Z"
  status: "pending"
---
`)

	parsed, err := svc.ParseShowMarkdown(content)

	assert.NoError(t, err)
	assert.NotNil(t, parsed)
	assert.Equal(t, "Minimal", parsed.Frontmatter.Show.Title)
	assert.Empty(t, parsed.Frontmatter.Venues)
	assert.Empty(t, parsed.Frontmatter.Artists)
	assert.Empty(t, parsed.Description)
}

func TestParseShowMarkdown_NoDescription(t *testing.T) {
	svc := &ShowService{}
	content := []byte(`---
show:
  title: "No Desc"
  event_date: "2026-01-01T00:00:00Z"
  status: "approved"
---

Some other content without a Description heading.
`)

	parsed, err := svc.ParseShowMarkdown(content)

	assert.NoError(t, err)
	assert.Empty(t, parsed.Description)
}

func TestParseShowMarkdown_MultilineDescription(t *testing.T) {
	svc := &ShowService{}
	content := []byte(`---
show:
  title: "Multi Desc"
  event_date: "2026-01-01T00:00:00Z"
  status: "approved"
---

## Description

First paragraph.

Second paragraph with more details.

Third paragraph.
`)

	parsed, err := svc.ParseShowMarkdown(content)

	assert.NoError(t, err)
	assert.Contains(t, parsed.Description, "First paragraph.")
	assert.Contains(t, parsed.Description, "Second paragraph with more details.")
	assert.Contains(t, parsed.Description, "Third paragraph.")
}

func TestParseShowMarkdown_InvalidYAML(t *testing.T) {
	svc := &ShowService{}
	content := []byte(`---
show:
  title: [invalid yaml
---
`)

	_, err := svc.ParseShowMarkdown(content)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse frontmatter")
}

func TestParseShowMarkdown_NoFrontmatter(t *testing.T) {
	svc := &ShowService{}
	content := []byte(`No frontmatter at all here.`)

	_, err := svc.ParseShowMarkdown(content)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "missing frontmatter delimiter")
}

func TestParseShowMarkdown_EmptyContent(t *testing.T) {
	svc := &ShowService{}

	_, err := svc.ParseShowMarkdown([]byte{})

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "missing frontmatter delimiter")
}

func TestParseShowMarkdown_MultipleArtistsAndVenues(t *testing.T) {
	svc := &ShowService{}
	content := []byte(`---
show:
  title: "Big Festival"
  event_date: "2026-08-01T18:00:00Z"
  status: "approved"
venues:
  - name: "Main Stage"
    city: "Phoenix"
    state: "AZ"
  - name: "Side Stage"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Headliner A"
    position: 0
    set_type: "headliner"
  - name: "Support B"
    position: 1
    set_type: "opener"
  - name: "Support C"
    position: 2
    set_type: "opener"
---

## Description

Festival description.
`)

	parsed, err := svc.ParseShowMarkdown(content)

	assert.NoError(t, err)
	assert.Len(t, parsed.Frontmatter.Venues, 2)
	assert.Equal(t, "Main Stage", parsed.Frontmatter.Venues[0].Name)
	assert.Equal(t, "Side Stage", parsed.Frontmatter.Venues[1].Name)
	assert.Len(t, parsed.Frontmatter.Artists, 3)
	assert.Equal(t, 0, parsed.Frontmatter.Artists[0].Position)
	assert.Equal(t, 1, parsed.Frontmatter.Artists[1].Position)
	assert.Equal(t, 2, parsed.Frontmatter.Artists[2].Position)
}

func TestParseShowMarkdown_DescriptionStopsAtNextHeading(t *testing.T) {
	svc := &ShowService{}
	content := []byte(`---
show:
  title: "Heading Test"
  event_date: "2026-01-01T00:00:00Z"
  status: "approved"
---

## Description

Only this part.

## Other Section

This should not be included.
`)

	parsed, err := svc.ParseShowMarkdown(content)

	assert.NoError(t, err)
	assert.Equal(t, "Only this part.", parsed.Description)
	assert.NotContains(t, parsed.Description, "This should not be included")
}

// =============================================================================
// Group 8: ExportShowToMarkdown (DB required)
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestExportShowToMarkdown_Success() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Title = "Export Test Show"
		req.Description = "A great test show"
		price := 25.0
		req.Price = &price
	})

	data, filename, err := suite.showService.ExportShowToMarkdown(created.ID)

	suite.Require().NoError(err)
	suite.NotEmpty(data)
	suite.NotEmpty(filename)

	// Verify markdown structure
	content := string(data)
	suite.True(strings.HasPrefix(content, "---\n"), "should start with frontmatter delimiter")
	suite.Contains(content, "Export Test Show")
	suite.Contains(content, "## Description")
	suite.Contains(content, "A great test show")
}

func (suite *ShowServiceIntegrationTestSuite) TestExportShowToMarkdown_NotFound() {
	_, _, err := suite.showService.ExportShowToMarkdown(99999)

	suite.Require().Error(err)
	var showErr *apperrors.ShowError
	suite.ErrorAs(err, &showErr)
	suite.Equal(apperrors.CodeShowNotFound, showErr.Code)
}

func (suite *ShowServiceIntegrationTestSuite) TestExportShowToMarkdown_RoundTrip() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Title = "Round Trip Show"
		req.Description = "Round trip description"
		req.City = "Tempe"
		req.State = "AZ"
	})

	// Export
	data, _, err := suite.showService.ExportShowToMarkdown(created.ID)
	suite.Require().NoError(err)

	// Parse back
	parsed, err := suite.showService.ParseShowMarkdown(data)
	suite.Require().NoError(err)

	suite.Equal("Round Trip Show", parsed.Frontmatter.Show.Title)
	suite.Equal("Tempe", parsed.Frontmatter.Show.City)
	suite.Equal("AZ", parsed.Frontmatter.Show.State)
	suite.Equal("approved", parsed.Frontmatter.Show.Status)
	suite.Equal("Round trip description", parsed.Description)
	suite.Len(parsed.Frontmatter.Venues, 1)
	suite.Len(parsed.Frontmatter.Artists, 1)
}

func (suite *ShowServiceIntegrationTestSuite) TestExportShowToMarkdown_FilenameFormat() {
	created := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Title = "Cool Show 2026"
		req.EventDate = time.Date(2026, 3, 15, 20, 0, 0, 0, time.UTC)
	})

	_, filename, err := suite.showService.ExportShowToMarkdown(created.ID)

	suite.Require().NoError(err)
	suite.True(strings.HasPrefix(filename, "show-2026-03-15-"), "filename should start with show-date prefix")
	suite.True(strings.HasSuffix(filename, ".md"), "filename should end with .md")
	suite.Contains(filename, "cool-show-2026")
}

// =============================================================================
// Group 9: GetAdminShows (DB required)
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestGetAdminShows_NoFilters() {
	user := suite.createTestUser()
	for i := 0; i < 3; i++ {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("Admin Show %d", i),
			EventDate:         time.Date(2026, 12, 1+i, 20, 0, 0, 0, time.UTC),
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("Admin Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("Admin Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	shows, total, err := suite.showService.GetAdminShows(10, 0, contracts.AdminShowFilters{})

	suite.Require().NoError(err)
	suite.Equal(int64(3), total)
	suite.Len(shows, 3)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetAdminShows_StatusFilter() {
	user := suite.createTestUser()

	// Create 2 approved shows
	for i := 0; i < 2; i++ {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("Approved Admin %d", i),
			EventDate:         time.Date(2026, 12, 10+i, 20, 0, 0, 0, time.UTC),
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("StatusF Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("StatusF Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	// Create 1 pending show
	req := &contracts.CreateShowRequest{
		Title:             "Pending Admin Show",
		EventDate:         time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "StatusF Venue P", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "StatusF Artist P", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	pendingShow, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.db.Model(&catalogm.Show{}).Where("id = ?", pendingShow.ID).Update("status", catalogm.ShowStatusPending)

	// Filter by pending
	shows, total, err := suite.showService.GetAdminShows(10, 0, contracts.AdminShowFilters{Status: "pending"})

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(shows, 1)
	suite.Equal("Pending Admin Show", shows[0].Title)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetAdminShows_Pagination() {
	user := suite.createTestUser()
	for i := 0; i < 5; i++ {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("Page Show %d", i),
			EventDate:         time.Date(2026, 12, 20+i, 20, 0, 0, 0, time.UTC),
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("Page Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("Page Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	// Get page with limit=2, offset=2
	shows, total, err := suite.showService.GetAdminShows(2, 2, contracts.AdminShowFilters{})

	suite.Require().NoError(err)
	suite.Equal(int64(5), total)
	suite.Len(shows, 2)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetAdminShows_CityFilter() {
	user := suite.createTestUser()

	// Phoenix show
	req1 := &contracts.CreateShowRequest{
		Title:             "PHX Admin Show",
		EventDate:         time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "PHX Admin Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "PHX Admin Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req1)
	suite.Require().NoError(err)

	// Tucson show
	req2 := &contracts.CreateShowRequest{
		Title:             "TUC Admin Show",
		EventDate:         time.Date(2027, 1, 2, 20, 0, 0, 0, time.UTC),
		City:              "Tucson",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "TUC Admin Venue", City: "Tucson", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "TUC Admin Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err = suite.showService.CreateShow(req2)
	suite.Require().NoError(err)

	shows, total, err := suite.showService.GetAdminShows(10, 0, contracts.AdminShowFilters{City: "Tucson"})

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(shows, 1)
	suite.Equal("TUC Admin Show", shows[0].Title)
}

// =============================================================================
// Group 10: Batch Approve / Reject
// =============================================================================

// createPendingShow creates a show and sets it to pending status, returning the show ID.
func (suite *ShowServiceIntegrationTestSuite) createPendingShow(title string, dayOffset int) uint {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:     title,
		EventDate: time.Date(2026, 6, 15+dayOffset, 20, 0, 0, 0, time.UTC),
		City:      "Phoenix",
		State:     "AZ",
		Venues: []contracts.CreateShowVenue{
			{Name: fmt.Sprintf("Batch Venue %s", title), City: "Phoenix", State: "AZ"},
		},
		Artists: []contracts.CreateShowArtist{
			{Name: fmt.Sprintf("Batch Artist %s", title), IsHeadliner: boolPtr(true)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	resp, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	// Force status to pending so BatchApprove/Reject can operate on it
	suite.db.Model(&catalogm.Show{}).Where("id = ?", resp.ID).Update("status", catalogm.ShowStatusPending)
	return resp.ID
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchApproveShows_Success() {
	id1 := suite.createPendingShow("Batch Approve 1", 0)
	id2 := suite.createPendingShow("Batch Approve 2", 1)
	id3 := suite.createPendingShow("Batch Approve 3", 2)

	result, err := suite.showService.BatchApproveShows([]uint{id1, id2, id3})

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Len(result.Succeeded, 3)
	suite.Empty(result.Errors)
	suite.ElementsMatch([]uint{id1, id2, id3}, result.Succeeded)

	// Verify all shows are now approved in the DB
	for _, id := range []uint{id1, id2, id3} {
		var show catalogm.Show
		suite.Require().NoError(suite.db.First(&show, id).Error)
		suite.Equal(catalogm.ShowStatusApproved, show.Status, "show %d should be approved", id)
	}
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchApproveShows_AlreadyApproved_GracefulError() {
	// Create a show that is already approved (default via admin submission)
	approvedShow := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Title = "Already Approved Batch"
		req.EventDate = time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC)
	})
	// Also create a pending show
	pendingID := suite.createPendingShow("Pending For Batch", 10)

	result, err := suite.showService.BatchApproveShows([]uint{approvedShow.ID, pendingID})

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	// The pending show should succeed
	suite.Contains(result.Succeeded, pendingID)
	// The already-approved show should produce an error entry
	suite.Require().Len(result.Errors, 1)
	suite.Equal(approvedShow.ID, result.Errors[0].ShowID)
	suite.Contains(result.Errors[0].Error, "cannot be approved")
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchApproveShows_InvalidIDs() {
	result, err := suite.showService.BatchApproveShows([]uint{999990, 999991})

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Empty(result.Succeeded)
	suite.Len(result.Errors, 2)
	for _, e := range result.Errors {
		suite.Contains(e.Error, "not found")
	}
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchApproveShows_EmptyList() {
	result, err := suite.showService.BatchApproveShows([]uint{})

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Empty(result.Succeeded)
	suite.Empty(result.Errors)
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchApproveShows_MixedValidAndInvalid() {
	pendingID := suite.createPendingShow("Mixed Valid", 20)

	result, err := suite.showService.BatchApproveShows([]uint{pendingID, 999992})

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Len(result.Succeeded, 1)
	suite.Equal(pendingID, result.Succeeded[0])
	suite.Len(result.Errors, 1)
	suite.Equal(uint(999992), result.Errors[0].ShowID)
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchRejectShows_Success() {
	id1 := suite.createPendingShow("Batch Reject 1", 0)
	id2 := suite.createPendingShow("Batch Reject 2", 1)

	result, err := suite.showService.BatchRejectShows([]uint{id1, id2}, "Duplicate listing", "duplicate")

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Len(result.Succeeded, 2)
	suite.Empty(result.Errors)
	suite.ElementsMatch([]uint{id1, id2}, result.Succeeded)

	// Verify statuses and rejection reasons in DB
	for _, id := range []uint{id1, id2} {
		var show catalogm.Show
		suite.Require().NoError(suite.db.First(&show, id).Error)
		suite.Equal(catalogm.ShowStatusRejected, show.Status, "show %d should be rejected", id)
		suite.Require().NotNil(show.RejectionReason)
		suite.Equal("Duplicate listing", *show.RejectionReason)
		suite.Require().NotNil(show.RejectionCategory)
		suite.Equal("duplicate", *show.RejectionCategory)
	}
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchRejectShows_WithReason_NoCategory() {
	id := suite.createPendingShow("Reject No Cat", 0)

	result, err := suite.showService.BatchRejectShows([]uint{id}, "Some reason", "")

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Len(result.Succeeded, 1)
	suite.Empty(result.Errors)

	// Verify status and reason in DB, but category should be nil/empty
	var show catalogm.Show
	suite.Require().NoError(suite.db.First(&show, id).Error)
	suite.Equal(catalogm.ShowStatusRejected, show.Status)
	suite.Require().NotNil(show.RejectionReason)
	suite.Equal("Some reason", *show.RejectionReason)
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchRejectShows_NotPending_Fails() {
	// Create an already-approved show
	approvedShow := suite.createTestShow(func(req *contracts.CreateShowRequest) {
		req.Title = "Approved For Reject Batch"
		req.EventDate = time.Date(2026, 7, 5, 20, 0, 0, 0, time.UTC)
	})

	result, err := suite.showService.BatchRejectShows([]uint{approvedShow.ID}, "reason", "non_music")

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Empty(result.Succeeded)
	suite.Len(result.Errors, 1)
	suite.Equal(approvedShow.ID, result.Errors[0].ShowID)
	suite.Contains(result.Errors[0].Error, "not pending")
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchRejectShows_InvalidIDs() {
	result, err := suite.showService.BatchRejectShows([]uint{999993, 999994}, "reason", "bad_data")

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Empty(result.Succeeded)
	suite.Len(result.Errors, 2)
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchRejectShows_EmptyList() {
	result, err := suite.showService.BatchRejectShows([]uint{}, "reason", "non_music")

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Empty(result.Succeeded)
	suite.Empty(result.Errors)
}

func (suite *ShowServiceIntegrationTestSuite) TestBatchRejectShows_MixedValidAndInvalid() {
	pendingID := suite.createPendingShow("Mixed Reject", 25)

	result, err := suite.showService.BatchRejectShows([]uint{pendingID, 999995}, "bad data", "bad_data")

	suite.Require().NoError(err)
	suite.Require().NotNil(result)
	suite.Len(result.Succeeded, 1)
	suite.Equal(pendingID, result.Succeeded[0])
	suite.Len(result.Errors, 1)
	suite.Equal(uint(999995), result.Errors[0].ShowID)
}

// =============================================================================
// Group 11: PreviewShowImport (DB required for venue/artist matching)
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_NewEntities() {
	content := []byte(`---
show:
  title: "Preview New Show"
  event_date: "2026-08-15T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Brand New Preview Venue"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Brand New Preview Artist"
    position: 0
    set_type: "headliner"
---

## Description

Preview test description.
`)

	resp, err := suite.showService.PreviewShowImport(content)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.True(resp.CanImport)
	suite.Equal("Preview New Show", resp.Show.Title)
	suite.Equal("2026-08-15T20:00:00Z", resp.Show.EventDate)

	// Venue should be new (will create)
	suite.Require().Len(resp.Venues, 1)
	suite.True(resp.Venues[0].WillCreate)
	suite.Nil(resp.Venues[0].ExistingID)
	suite.Equal("Brand New Preview Venue", resp.Venues[0].Name)

	// Artist should be new (will create)
	suite.Require().Len(resp.Artists, 1)
	suite.True(resp.Artists[0].WillCreate)
	suite.Nil(resp.Artists[0].ExistingID)
	suite.Equal("Brand New Preview Artist", resp.Artists[0].Name)
	suite.Equal("headliner", resp.Artists[0].SetType)

	suite.Empty(resp.Warnings)
}

func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_ExistingEntities() {
	// Pre-create a venue and artist
	venue := suite.createTestVenue("Existing Preview Venue", "Phoenix", "AZ", true)
	artist := &catalogm.Artist{Name: "Existing Preview Artist"}
	suite.Require().NoError(suite.db.Create(artist).Error)

	content := []byte(`---
show:
  title: "Preview Existing Show"
  event_date: "2026-09-15T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Existing Preview Venue"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Existing Preview Artist"
    position: 0
    set_type: "headliner"
---
`)

	resp, err := suite.showService.PreviewShowImport(content)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.True(resp.CanImport)

	// Venue should match existing
	suite.Require().Len(resp.Venues, 1)
	suite.False(resp.Venues[0].WillCreate)
	suite.Require().NotNil(resp.Venues[0].ExistingID)
	suite.Equal(venue.ID, *resp.Venues[0].ExistingID)

	// Artist should match existing
	suite.Require().Len(resp.Artists, 1)
	suite.False(resp.Artists[0].WillCreate)
	suite.Require().NotNil(resp.Artists[0].ExistingID)
	suite.Equal(artist.ID, *resp.Artists[0].ExistingID)
}

func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_MixedNewAndExisting() {
	// Pre-create one artist but not the other
	existingArtist := &catalogm.Artist{Name: "Known Artist"}
	suite.Require().NoError(suite.db.Create(existingArtist).Error)

	content := []byte(`---
show:
  title: "Mixed Preview Show"
  event_date: "2026-10-01T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Mixed Preview Venue"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Known Artist"
    position: 0
    set_type: "headliner"
  - name: "Unknown Artist"
    position: 1
    set_type: "opener"
---
`)

	resp, err := suite.showService.PreviewShowImport(content)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.True(resp.CanImport)

	suite.Require().Len(resp.Artists, 2)
	// First artist matches existing
	suite.False(resp.Artists[0].WillCreate)
	suite.Require().NotNil(resp.Artists[0].ExistingID)
	suite.Equal(existingArtist.ID, *resp.Artists[0].ExistingID)
	// Second artist is new
	suite.True(resp.Artists[1].WillCreate)
	suite.Nil(resp.Artists[1].ExistingID)
}

func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_DuplicateWarning() {
	// Create an existing show at a venue with a headliner
	user := suite.createTestUser()
	eventDate := time.Date(2026, 11, 20, 20, 0, 0, 0, time.UTC)
	req := &contracts.CreateShowRequest{
		Title:             "Original Show",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Dup Preview Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Dup Preview Headliner", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	// Preview an import with the same headliner at the same venue on the same date
	content := []byte(`---
show:
  title: "Duplicate Import"
  event_date: "2026-11-20T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Dup Preview Venue"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Dup Preview Headliner"
    position: 0
    set_type: "headliner"
---
`)

	resp, err := suite.showService.PreviewShowImport(content)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	// The confirm path refuses this, so the preview must not offer it.
	suite.False(resp.CanImport, "a preview must not promise an import the confirm path refuses")
	suite.Require().NotEmpty(resp.Warnings)
	found := false
	for _, w := range resp.Warnings {
		if strings.Contains(w, "'Dup Preview Headliner' is already performing") {
			found = true
			break
		}
	}
	suite.True(found, "expected duplicate warning, got: %v", resp.Warnings)

	// The other half of "one predicate": the outcome the warning predicted.
	_, err = suite.showService.ConfirmShowImport(content, true)
	suite.Require().Error(err, "confirm must refuse exactly what preview refused")
	suite.Contains(err.Error(), "'Dup Preview Headliner' is already performing")
}

// PSY-1982: the preview's predicate used to be NARROWER than the confirm
// guard's on two counts, and this file trips both. Nothing states 'headliner',
// so the confirm guard falls back to the first-billed act, which the preview
// never probed; and the stored row it collides with is a curated opener the
// preview's `set_type='headliner'` filter could not see.
func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_RefusesWhatTheConfirmGuardRefuses() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()
	_, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:     "Narrower Predicate Original",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{Name: "Narrower Predicate Venue", City: "Phoenix", State: "AZ"}},
		Artists: []contracts.CreateShowArtist{
			{Name: "Narrower Predicate Act", SetType: strPtr(contracts.SetTypeOpener)},
			{Name: "Narrower Predicate Top", SetType: strPtr(contracts.SetTypeHeadliner)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)

	content := []byte(fmt.Sprintf(`---
show:
  title: "Narrower Predicate Import"
  event_date: "%s"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Narrower Predicate Venue"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Narrower Predicate Act"
    position: 0
---
`, eventDate.Format(time.RFC3339)))

	resp, err := suite.showService.PreviewShowImport(content)
	suite.Require().NoError(err)
	suite.False(resp.CanImport, "the file states no headliner, so the guard probes the first-billed act")

	_, err = suite.showService.ConfirmShowImport(content, true)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "'Narrower Predicate Act' is already performing")
}

// ConfirmShowImport pins is_headliner=false on EVERY frontmatter entry, so an
// unlabelled import file stores a bill with no headliner row at all. That is a
// deliberate carry-over rather than something PSY-1943 changed: what an
// unlabelled export means is the export format's decision, not the create
// path's. Pinned so it is asserted rather than assumed.
func (suite *ShowServiceIntegrationTestSuite) TestConfirmShowImport_UnlabelledFileStoresNoHeadliner() {
	eventDate := suite.uniqueEventDate()
	content := []byte(fmt.Sprintf(`---
show:
  title: "Unlabelled Import"
  event_date: "%s"
  city: "Phoenix"
  state: "AZ"
  status: "approved"
venues:
  - name: "Unlabelled Import Room"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Unlabelled Top Act"
    position: 0
  - name: "Unlabelled Second Act"
    position: 1
---
`, eventDate.Format(time.RFC3339)))

	created, err := suite.showService.ConfirmShowImport(content, true)
	suite.Require().NoError(err)
	suite.Equal([]string{contracts.SetTypePerformer, contracts.SetTypePerformer}, suite.storedSetTypes(created.ID))
	suite.Equal(0, suite.storedHeadlinerCount(created.ID))
}

// The preview and the confirm path decide by one lookup whether a venue is new.
func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_FindsAVenueStoredUnderAnotherSpelling() {
	oregon := "crystal-ballroom-portland-or"
	stored := catalogm.Venue{Name: "Crystal Ballroom", City: "Portland", State: "OR", Slug: &oregon}
	suite.Require().NoError(suite.db.Create(&stored).Error)
	preview := func(name, state string) *contracts.ImportPreviewResponse {
		content := "---\nversion: \"1.0\"\nshow:\n  title: \"T\"\n  event_date: \"2027-03-06T20:00:00Z\"\n" +
			"venues:\n  - name: \"" + name + "\"\n    city: \"Portland\"\n    state: \"" + state + "\"\n" +
			"artists:\n  - name: \"Act\"\n    position: 0\n---\n"
		resp, err := suite.showService.PreviewShowImport([]byte(content))
		suite.Require().NoError(err)
		suite.Require().Len(resp.Venues, 1)
		return resp
	}

	same := preview("The Crystal Ballroom Portland", "OR")
	suite.False(same.Venues[0].WillCreate)
	suite.Require().NotNil(same.Venues[0].ExistingID)
	suite.Equal(stored.ID, *same.Venues[0].ExistingID)

	elsewhere := preview("Crystal Ballroom", "ME")
	suite.False(elsewhere.CanImport)
	suite.Contains(elsewhere.Warnings, "venue with name 'Crystal Ballroom' already exists in Portland, OR")
}

// A file the confirm path cannot accept must not preview as importable.
// FindOrCreateVenue requires name, city and state, so a venue missing any of
// them 422s on confirm however the duplicate predicate answers.
func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_VenueMissingCityCannotImport() {
	content := []byte(`---
show:
  title: "No Venue City Import"
  event_date: "2027-12-01T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "approved"
venues:
  - name: "No City Room"
    state: "AZ"
artists:
  - name: "No City Act"
    position: 0
    set_type: "headliner"
---
`)

	resp, err := suite.showService.PreviewShowImport(content)
	suite.Require().NoError(err)
	suite.False(resp.CanImport, "the confirm path refuses this, so the preview must not offer it")
	suite.Contains(resp.Warnings, "Venue 'No City Room' is missing city")

	_, err = suite.showService.ConfirmShowImport(content, true)
	suite.Require().Error(err, "confirm must refuse exactly what preview refused")
}

// The city half of PSY-1982, through both surfaces: a same-named venue in
// ANOTHER city is a different room, so neither the preview nor the confirm may
// treat it as a duplicate.
func (suite *ShowServiceIntegrationTestSuite) TestShowImport_SameNamedVenueInAnotherCityIsNotADuplicate() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()
	_, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Touring Act In Phoenix",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "The Rebel Lounge", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Same Name Venue Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)

	content := []byte(fmt.Sprintf(`---
show:
  title: "Touring Act In Tucson"
  event_date: "%s"
  city: "Tucson"
  state: "AZ"
  status: "pending"
venues:
  - name: "The Rebel Lounge"
    city: "Tucson"
    state: "AZ"
artists:
  - name: "Same Name Venue Act"
    position: 0
    set_type: "headliner"
---
`, eventDate.Format(time.RFC3339)))

	resp, err := suite.showService.PreviewShowImport(content)
	suite.Require().NoError(err)
	suite.True(resp.CanImport, "a same-named room in another city is not a collision")
	suite.Empty(resp.Warnings)

	created, err := suite.showService.ConfirmShowImport(content, true)
	suite.Require().NoError(err, "the confirm path must accept what the preview offered")
	suite.Require().NotNil(created)
}

// The venue-ID branch of the guard, which is what the show form sends. Before
// this branch existed the guard built its venue predicate from an empty name and
// matched nothing, so an id-identified create skipped it entirely.
//
// The request carries NO venue name, so it also exercises the id fallback in the
// refusal message.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_VenueIdentifiedByIDIsDuplicateChecked() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()

	seeded, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Venue By ID Original",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Venue By ID Room", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Venue By ID Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)
	suite.Require().Len(seeded.Venues, 1)
	venueID := seeded.Venues[0].ID

	_, err = suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Venue By ID Rebill",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{ID: &venueID}},
		Artists:           []contracts.CreateShowArtist{{Name: "Venue By ID Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().Error(err)
	suite.Contains(err.Error(), "'Venue By ID Act' is already performing",
		"an id-identified venue must be duplicate-checked, not skipped")
	suite.Contains(err.Error(), fmt.Sprintf("venue '#%d'", venueID),
		"a request that names no venue is labelled by the id it gave")
	suite.NotContains(strings.ToLower(err.Error()), "duplicate key",
		"the guard refuses this, so the index never has to")

	// A DIFFERENT room, also given by id, on the same night. This is the half
	// that catches an over-broad id branch: a scope that forgot its venue term
	// would refuse this too.
	other, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Venue By ID Other Night",
		EventDate:         suite.uniqueEventDate(),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Venue By ID Other Room", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Venue By ID Other Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)
	suite.Require().Len(other.Venues, 1)
	otherVenueID := other.Venues[0].ID

	_, err = suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Venue By ID Elsewhere",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{ID: &otherVenueID}},
		Artists:           []contracts.CreateShowArtist{{Name: "Venue By ID Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err, "a different room, also given by id, is not a collision")
}

// An act given by ID alone carries no name, and the guard probes names. The ph
// CLI sends exactly that shape for every act it resolved, so a bill it submits
// twice has to be refused by the resolved name of the artist row the id
// addresses.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_ArtistIdentifiedByIDIsDuplicateChecked() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()

	seeded, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Artist By ID Original",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Artist By ID Room", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Artist By ID Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)
	suite.Require().Len(seeded.Artists, 1)
	suite.Require().Len(seeded.Venues, 1)
	artistID := seeded.Artists[0].ID
	venueID := seeded.Venues[0].ID

	_, err = suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Artist By ID Rebill",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{ID: &venueID}},
		Artists:           []contracts.CreateShowArtist{{ID: &artistID, SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().Error(err)
	suite.Contains(err.Error(), "'Artist By ID Act' is already performing",
		"an id-only act must be probed under the name that artist row stores")
	suite.NotContains(strings.ToLower(err.Error()), "duplicate key",
		"the guard refuses this, so the index never has to")

	// A DIFFERENT act, also given by id, at the same room and instant. This is the
	// half that catches an over-broad resolver: one that probed every id-addressed
	// bill under one name would refuse this too.
	other, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Artist By ID Other Band",
		EventDate:         suite.uniqueEventDate(),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{ID: &venueID}},
		Artists:           []contracts.CreateShowArtist{{Name: "Artist By ID Other Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)
	suite.Require().Len(other.Artists, 1)
	otherArtistID := other.Artists[0].ID

	_, err = suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Artist By ID Different Band Same Night",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{ID: &venueID}},
		Artists:           []contracts.CreateShowArtist{{ID: &otherArtistID, SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err, "a different act, also given by id, is not a collision")
}

// An id beside a name is the id's artist: associateArtists resolves the id and
// never reads the name next to it, so the probe has to read the same row. Both
// directions are asserted, because the two disagree on exactly the bills where
// the request's spelling is not what the write stores.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_IdBesideANameProbesTheStoredArtist() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()

	seeded, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Id Beside Name Original",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Id Beside Name Room", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Id Beside Name Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)
	suite.Require().Len(seeded.Artists, 1)
	suite.Require().Len(seeded.Venues, 1)
	artistID := seeded.Artists[0].ID
	venueID := seeded.Venues[0].ID

	_, err = suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:     "Id Beside Name Rebill",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{ID: &venueID}},
		Artists: []contracts.CreateShowArtist{
			{ID: &artistID, Name: "A Spelling Nothing Is Filed Under", SetType: strPtr(contracts.SetTypeHeadliner)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().Error(err)
	suite.Contains(err.Error(), "'Id Beside Name Act' is already performing",
		"the id decides which artist this writes, so the id decides what is probed")

	// The other direction: a name that matches the seeded show beside an id that
	// does not. The write stores the id's artist, so this collides with nothing.
	fresh, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Id Beside Name Fresh Band",
		EventDate:         suite.uniqueEventDate(),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{ID: &venueID}},
		Artists:           []contracts.CreateShowArtist{{Name: "Id Beside Name Fresh Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)
	suite.Require().Len(fresh.Artists, 1)
	freshArtistID := fresh.Artists[0].ID

	_, err = suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:     "Id Beside Name Decoy",
		EventDate: eventDate,
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []contracts.CreateShowVenue{{ID: &venueID}},
		Artists: []contracts.CreateShowArtist{
			{ID: &freshArtistID, Name: "Id Beside Name Act", SetType: strPtr(contracts.SetTypeHeadliner)},
		},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err,
		"a name the write does not store must not refuse a save the write would not collide with")
}

// An id addressing no artist contributes no probe name at all. The create still
// fails, at the resolver rather than the guard, and the guard must not have
// probed an empty name on the way there.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_UnknownArtistIDIsNotProbed() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()

	missingID := uint(2147483000)
	req := &contracts.CreateShowRequest{
		Title:             "Unknown Artist Id",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Unknown Artist Id Room", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{ID: &missingID}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}

	// The probe itself, because the error below is the resolver's either way: a
	// probe that kept the empty name would query LOWER(artists.name) = '' and take
	// a lock on it without changing what the caller sees.
	probe, err := newShowDedupProbe(suite.db, req)
	suite.Require().NoError(err)
	suite.Empty(probe.names, "an id that addresses no artist contributes no probe name")
	suite.Empty(probe.lockKeys(), "and no lock is taken on the empty name")

	nameless, err := newShowDedupProbe(suite.db, &contracts.CreateShowRequest{
		EventDate: eventDate,
		Venues:    req.Venues,
		Artists:   []contracts.CreateShowArtist{{}},
	})
	suite.Require().NoError(err)
	suite.Empty(nameless.names, "an act with neither id nor name contributes none either")

	_, err = suite.showService.CreateShow(req)
	suite.Require().Error(err)
	suite.Contains(err.Error(), fmt.Sprintf("artist with ID %d not found", missingID),
		"an unresolvable id fails at the resolver, not as a duplicate")
}

// Two entries for ONE artist -- an id and, further down the bill, that artist's
// own name -- collapse to a single probe. This is the live path the probe's
// resolve-then-deduplicate order exists for: dedup on the request's spelling
// would leave two entries that resolve to one name taking two locks and running
// the same query twice.
func (suite *ShowServiceIntegrationTestSuite) TestShowDedupProbe_TwoEntriesForOneArtistProbeOnce() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()

	seeded, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "One Artist Twice Seed",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "One Artist Twice Room", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "One Artist Twice Act"}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)
	suite.Require().Len(seeded.Artists, 1)
	suite.Require().Len(seeded.Venues, 1)
	artistID := seeded.Artists[0].ID
	venueID := seeded.Venues[0].ID

	probe, err := newShowDedupProbe(suite.db, &contracts.CreateShowRequest{
		EventDate: suite.uniqueEventDate(),
		Venues:    []contracts.CreateShowVenue{{ID: &venueID}},
		Artists: []contracts.CreateShowArtist{
			{ID: &artistID},
			{Name: "one artist twice act", SetType: strPtr(contracts.SetTypeHeadliner)},
		},
	})
	suite.Require().NoError(err)
	suite.Equal([]string{"One Artist Twice Act"}, probe.names,
		"an id and that artist's own name are one act, probed once, under the stored spelling")
	suite.Len(probe.lockKeys(), 1, "and one act at one venue is one lock")
}

// The predicate PreviewShowImport runs is the one the create guard runs, and it
// has to answer the same on an id-only bill. Called directly, because the import
// surface builds its bills from frontmatter names and cannot express an id.
func (suite *ShowServiceIntegrationTestSuite) TestShowDedupProbe_ProbesAnIdOnlyBill() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()

	seeded, err := suite.showService.CreateShow(&contracts.CreateShowRequest{
		Title:             "Predicate Id Only Original",
		EventDate:         eventDate,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Predicate Id Only Room", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Predicate Id Only Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	})
	suite.Require().NoError(err)
	suite.Require().Len(seeded.Artists, 1)
	suite.Require().Len(seeded.Venues, 1)
	artistID := seeded.Artists[0].ID
	venueID := seeded.Venues[0].ID

	req := &contracts.CreateShowRequest{
		Title:     "Predicate Id Only Rebill",
		EventDate: eventDate,
		Venues:    []contracts.CreateShowVenue{{ID: &venueID}},
		Artists:   []contracts.CreateShowArtist{{ID: &artistID}},
	}
	probe, err := newShowDedupProbe(suite.db, req)
	suite.Require().NoError(err)
	suite.Equal([]string{"Predicate Id Only Act"}, probe.names,
		"the probe set is the names the bill will store")

	message, existingShowID, err := probe.findDuplicate(suite.db)
	suite.Require().NoError(err)
	suite.Equal(seeded.ID, existingShowID)
	suite.Contains(message, "'Predicate Id Only Act' is already performing",
		"preview must refuse what confirm refuses")
}

// The same city scoping at the guard itself, without the import surface: the
// venue join is scoped to (name, city), the pair venues are unique on and the
// pair associateVenues resolves.
func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_SameNamedVenueInAnotherCityIsNotADuplicate() {
	user := suite.createTestUser()
	eventDate := suite.uniqueEventDate()

	build := func(title, city string) *contracts.CreateShowRequest {
		return &contracts.CreateShowRequest{
			Title:             title,
			EventDate:         eventDate,
			City:              city,
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: "Crescent Ballroom", City: city, State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: "Cross City Act", SetType: strPtr(contracts.SetTypeHeadliner)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
	}

	_, err := suite.showService.CreateShow(build("Cross City Phoenix", "Phoenix"))
	suite.Require().NoError(err)

	_, err = suite.showService.CreateShow(build("Cross City Tucson", "Tucson"))
	suite.Require().NoError(err, "a same-named room in another city must not be refused as a duplicate")

	// The same room on the same night still is one.
	_, err = suite.showService.CreateShow(build("Cross City Phoenix Again", "Phoenix"))
	suite.Require().Error(err)
	suite.Contains(err.Error(), "'Cross City Act' is already performing")
}

func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_MissingEventDate() {
	content := []byte(`---
show:
  title: "No Date Show"
  status: "pending"
venues:
  - name: "Some Venue"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Some Artist"
    position: 0
    set_type: "headliner"
---
`)

	resp, err := suite.showService.PreviewShowImport(content)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.False(resp.CanImport)
	suite.Contains(resp.Warnings, "Missing event date")
}

func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_MissingVenues() {
	content := []byte(`---
show:
  title: "No Venues Show"
  event_date: "2026-08-01T20:00:00Z"
  status: "pending"
artists:
  - name: "Some Artist"
    position: 0
    set_type: "headliner"
---
`)

	resp, err := suite.showService.PreviewShowImport(content)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.False(resp.CanImport)
	suite.Contains(resp.Warnings, "No venues specified")
}

func (suite *ShowServiceIntegrationTestSuite) TestPreviewShowImport_MissingArtistsAndTitle() {
	content := []byte(`---
show:
  event_date: "2026-08-01T20:00:00Z"
  status: "pending"
venues:
  - name: "Some Venue"
    city: "Phoenix"
    state: "AZ"
---
`)

	resp, err := suite.showService.PreviewShowImport(content)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.False(resp.CanImport)
	suite.Contains(resp.Warnings, "Add an artist or a show title.")
}

// =============================================================================
// Group 12: ConfirmShowImport (DB required)
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestConfirmShowImport_Success_AsAdmin() {
	content := []byte(`---
show:
  title: "Import Admin Show"
  event_date: "2026-09-20T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Import Venue Admin"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Import Artist Admin"
    position: 0
    set_type: "headliner"
  - name: "Import Opener Admin"
    position: 1
    set_type: "opener"
---

## Description

An imported show description.
`)

	resp, err := suite.showService.ConfirmShowImport(content, true)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal("Import Admin Show", resp.Title)
	suite.Equal("approved", resp.Status) // admin import auto-approves
	suite.NotEmpty(resp.Slug)
	suite.Require().Len(resp.Venues, 1)
	suite.Equal("Import Venue Admin", resp.Venues[0].Name)
	suite.Require().Len(resp.Artists, 2)
	suite.Equal("Import Artist Admin", resp.Artists[0].Name)
	suite.True(*resp.Artists[0].IsHeadliner)
	suite.Equal("Import Opener Admin", resp.Artists[1].Name)
	suite.False(*resp.Artists[1].IsHeadliner)

	// Verify the show exists in the database
	var show catalogm.Show
	suite.Require().NoError(suite.db.First(&show, resp.ID).Error)
	suite.Equal("Import Admin Show", show.Title)
}

func (suite *ShowServiceIntegrationTestSuite) TestConfirmShowImport_Success_AsNonAdmin() {
	content := []byte(`---
show:
  title: "Import User Show"
  event_date: "2026-10-20T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Import Venue User"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Import Artist User"
    position: 0
    set_type: "headliner"
---
`)

	resp, err := suite.showService.ConfirmShowImport(content, false)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal("Import User Show", resp.Title)
	// All non-private shows are approved (unverified venues show city-only on frontend)
	suite.Equal("approved", resp.Status)
}

func (suite *ShowServiceIntegrationTestSuite) TestConfirmShowImport_LinksExistingVenue() {
	// Pre-create a venue
	existing := suite.createTestVenue("Pre-existing Import Venue", "Phoenix", "AZ", true)

	content := []byte(`---
show:
  title: "Import Existing Venue Show"
  event_date: "2026-11-05T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Pre-existing Import Venue"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Import Link Artist"
    position: 0
    set_type: "headliner"
---
`)

	resp, err := suite.showService.ConfirmShowImport(content, true)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Require().Len(resp.Venues, 1)
	suite.Equal(existing.ID, resp.Venues[0].ID, "should link to existing venue, not create a new one")

	// Verify no duplicate venue was created
	var venueCount int64
	suite.db.Model(&catalogm.Venue{}).Where("LOWER(name) = ? AND LOWER(city) = ?", "pre-existing import venue", "phoenix").Count(&venueCount)
	suite.Equal(int64(1), venueCount)
}

func (suite *ShowServiceIntegrationTestSuite) TestConfirmShowImport_LinksExistingArtist() {
	// Pre-create an artist
	existingArtist := &catalogm.Artist{Name: "Pre-existing Import Artist"}
	suite.Require().NoError(suite.db.Create(existingArtist).Error)

	content := []byte(`---
show:
  title: "Import Existing Artist Show"
  event_date: "2026-11-10T20:00:00Z"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Import Artist Link Venue"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Pre-existing Import Artist"
    position: 0
    set_type: "headliner"
---
`)

	resp, err := suite.showService.ConfirmShowImport(content, true)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Require().Len(resp.Artists, 1)
	suite.Equal(existingArtist.ID, resp.Artists[0].ID, "should link to existing artist, not create a new one")
}

func (suite *ShowServiceIntegrationTestSuite) TestConfirmShowImport_InvalidEventDate() {
	content := []byte(`---
show:
  title: "Bad Date Show"
  event_date: "not-a-date"
  city: "Phoenix"
  state: "AZ"
  status: "pending"
venues:
  - name: "Bad Date Venue"
    city: "Phoenix"
    state: "AZ"
artists:
  - name: "Bad Date Artist"
    position: 0
    set_type: "headliner"
---
`)

	resp, err := suite.showService.ConfirmShowImport(content, true)

	suite.Require().Error(err)
	suite.Nil(resp)
	suite.Contains(err.Error(), "invalid event date")
}

func (suite *ShowServiceIntegrationTestSuite) TestConfirmShowImport_InvalidMarkdown() {
	content := []byte(`not valid markdown frontmatter at all`)

	resp, err := suite.showService.ConfirmShowImport(content, true)

	suite.Require().Error(err)
	suite.Nil(resp)
}

// =============================================================================
// Group 12: Pagination Boundary Conditions
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestGetPendingShows_ZeroLimitZeroOffset() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "Pending Boundary",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "PB Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "PB Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	show, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.db.Model(&catalogm.Show{}).Where("id = ?", show.ID).Update("status", catalogm.ShowStatusPending)

	shows, total, err := suite.showService.GetPendingShows(0, 0, nil)
	suite.Require().NoError(err)
	suite.Equal(int64(1), total, "total count should reflect all pending shows regardless of limit")
	suite.Empty(shows)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetPendingShows_LargeLimit() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "Large Limit Pending",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "LLP Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "LLP Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	show, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.db.Model(&catalogm.Show{}).Where("id = ?", show.ID).Update("status", catalogm.ShowStatusPending)

	shows, total, err := suite.showService.GetPendingShows(1000, 0, nil)
	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(shows, 1)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetPendingShows_OffsetBeyondResults() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "Offset Beyond Pending",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "OBP Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "OBP Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	show, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.db.Model(&catalogm.Show{}).Where("id = ?", show.ID).Update("status", catalogm.ShowStatusPending)

	shows, total, err := suite.showService.GetPendingShows(10, 100, nil)
	suite.Require().NoError(err)
	suite.Equal(int64(1), total, "total should still be 1")
	suite.Empty(shows, "should return no shows when offset exceeds total")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetPendingShows_EmptyResultSet() {
	shows, total, err := suite.showService.GetPendingShows(10, 0, nil)
	suite.Require().NoError(err)
	suite.Equal(int64(0), total)
	suite.Empty(shows)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetPendingShows_LimitOne() {
	user := suite.createTestUser()
	for i := 0; i < 3; i++ {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("Limit1 Pending %d", i),
			EventDate:         time.Date(2026, 12, 1+i, 20, 0, 0, 0, time.UTC),
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("L1P Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("L1P Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		show, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
		suite.db.Model(&catalogm.Show{}).Where("id = ?", show.ID).Update("status", catalogm.ShowStatusPending)
	}

	shows, total, err := suite.showService.GetPendingShows(1, 0, nil)
	suite.Require().NoError(err)
	suite.Equal(int64(3), total)
	suite.Len(shows, 1, "limit=1 should return exactly 1 result")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetUserSubmissions_ZeroLimitZeroOffset() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "UserSub Boundary",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "USB Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "USB Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	shows, total, err := suite.showService.GetUserSubmissions(user.ID, 0, 0)
	suite.Require().NoError(err)
	suite.Equal(1, total, "total should reflect all submissions")
	suite.Empty(shows, "limit=0 should return no results")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetUserSubmissions_OffsetBeyondResults() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "UserSub Offset",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "USO Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "USO Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	shows, total, err := suite.showService.GetUserSubmissions(user.ID, 10, 500)
	suite.Require().NoError(err)
	suite.Equal(1, total)
	suite.Empty(shows, "offset beyond results should return empty slice")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetUserSubmissions_NonExistentUser() {
	shows, total, err := suite.showService.GetUserSubmissions(999999, 10, 0)
	suite.Require().NoError(err)
	suite.Equal(0, total)
	suite.Empty(shows)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetAdminShows_ZeroLimitZeroOffset() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "AdminBoundary Show",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "AB Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "AB Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	shows, total, err := suite.showService.GetAdminShows(0, 0, contracts.AdminShowFilters{})
	suite.Require().NoError(err)
	suite.Equal(int64(1), total, "total should reflect all shows")
	suite.Empty(shows, "limit=0 should return no results")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetAdminShows_OffsetBeyondResults() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "AdminOffset Show",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "AO Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "AO Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	shows, total, err := suite.showService.GetAdminShows(10, 1000, contracts.AdminShowFilters{})
	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Empty(shows, "offset beyond results should return empty slice")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetAdminShows_LargeLimit() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "AdminLargeLimit Show",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "ALL Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "ALL Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	shows, total, err := suite.showService.GetAdminShows(1000, 0, contracts.AdminShowFilters{})
	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(shows, 1, "large limit should return all available without error")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetUpcomingShows_LimitOne() {
	user := suite.createTestUser()
	baseDate := time.Date(2027, 7, 1, 20, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("UpLim1 %d", i),
			EventDate:         baseDate.AddDate(0, 0, i),
			City:              "Phoenix",
			State:             "AZ",
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("UL1 Venue %d", i), City: "Phoenix", State: "AZ"}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("UL1 Artist %d", i), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	shows, cursor, _, err := suite.showService.GetUpcomingShows("UTC", "", 1, false, nil)
	suite.Require().NoError(err)
	suite.Len(shows, 1, "limit=1 should return exactly 1 show")
	suite.NotNil(cursor, "should have cursor when more results exist")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetUpcomingShows_EmptyResult() {
	shows, cursor, total, err := suite.showService.GetUpcomingShows("UTC", "", 10, false, nil)
	suite.Require().NoError(err)
	suite.Empty(shows)
	suite.Nil(cursor, "no cursor when no results")
	suite.Equal(int64(0), total)
}

// The count must carry the same filter predicates as the page query, otherwise
// the UI reports the whole catalog as the size of a filtered view.
func (suite *ShowServiceIntegrationTestSuite) TestGetUpcomingShows_TotalIsCityFiltered() {
	user := suite.createTestUser()
	baseDate := time.Date(2027, 8, 1, 20, 0, 0, 0, time.UTC)

	create := func(label, city, state string, offset int) {
		req := &contracts.CreateShowRequest{
			Title:             fmt.Sprintf("UpCity %s %d", label, offset),
			EventDate:         baseDate.AddDate(0, 0, offset),
			City:              city,
			State:             state,
			Venues:            []contracts.CreateShowVenue{{Name: fmt.Sprintf("UC Venue %s %d", label, offset), City: city, State: state}},
			Artists:           []contracts.CreateShowArtist{{Name: fmt.Sprintf("UC Artist %s %d", label, offset), IsHeadliner: boolPtr(true)}},
			SubmittedByUserID: &user.ID,
			SubmitterIsAdmin:  true,
		}
		_, err := suite.showService.CreateShow(req)
		suite.Require().NoError(err)
	}

	for i := 0; i < 4; i++ {
		create("chi", "Chicago", "IL", i)
	}
	for i := 0; i < 2; i++ {
		create("phx", "Phoenix", "AZ", i)
	}

	// Unfiltered: the whole upcoming set.
	_, _, allTotal, err := suite.showService.GetUpcomingShows("UTC", "", 50, false, nil)
	suite.Require().NoError(err)
	suite.Equal(int64(6), allTotal)

	// City-filtered, page smaller than the matching set.
	shows, cursor, cityTotal, err := suite.showService.GetUpcomingShows("UTC", "", 2, false, &contracts.UpcomingShowsFilter{
		Cities: []contracts.CityStateFilter{{City: "Chicago", State: "IL"}},
	})
	suite.Require().NoError(err)
	suite.Len(shows, 2, "page respects the limit")
	suite.NotNil(cursor, "more Chicago shows remain")
	suite.Equal(int64(4), cityTotal, "total counts only the filtered city, not the full catalog")
}

// The inclusive edge of the boundary: a show at the FIRST instant of its
// venue's today is still upcoming.
//
// The fixture is anchored on the venue's calendar rather than UTC's (PSY-1678).
// It used to read midnight UTC, and asserted that as "today" — but midnight UTC
// is 17:00 the PREVIOUS DAY in Phoenix, so the old assertion was pinning the
// defect the ticket removed: for most of the day a UTC-anchored boundary
// re-admits the previous evening's finished shows. The boundary being tested is
// the same one; only the calendar it is read on has changed.
func (suite *ShowServiceIntegrationTestSuite) TestGetUpcomingShows_ShowAtExactVenueLocalMidnight() {
	user := suite.createTestUser()
	// The venue is created by CreateShow with no geocoded zone, so it resolves
	// through the state map's AZ arm — America/Phoenix, exactly as its own show
	// page renders it.
	midnight := venueLocalInstant(suite.T(), "America/Phoenix", 0, 0)

	req := &contracts.CreateShowRequest{
		Title:             "Midnight Show",
		EventDate:         midnight,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Midnight Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Midnight Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	shows, _, _, err := suite.showService.GetUpcomingShows("UTC", "", 50, false, nil)
	suite.Require().NoError(err)

	found := false
	for _, s := range shows {
		if s.Title == "Midnight Show" {
			found = true
			break
		}
	}
	suite.True(found, "a show at the first instant of its venue's today is still upcoming")
}

// The exclusive edge: the last instant of the venue's yesterday is out.
//
// Also anchored on the venue's calendar. Reading it on UTC's still passed after
// PSY-1678 (23:59 yesterday UTC is 16:59 yesterday in Phoenix, past either way),
// which is precisely why it had to move: a fixture that passes under both
// boundaries pins neither.
func (suite *ShowServiceIntegrationTestSuite) TestGetUpcomingShows_ShowAtExactBoundary_Yesterday() {
	user := suite.createTestUser()
	yesterdayEnd := venueLocalInstant(suite.T(), "America/Phoenix", -1, 23)

	req := &contracts.CreateShowRequest{
		Title:             "Yesterday Late Show",
		EventDate:         yesterdayEnd,
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "YLS Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "YLS Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	_, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)

	shows, _, _, err := suite.showService.GetUpcomingShows("UTC", "", 50, false, nil)
	suite.Require().NoError(err)

	for _, s := range shows {
		suite.NotEqual("Yesterday Late Show", s.Title, "the venue's yesterday must not appear in upcoming")
	}
}

func (suite *ShowServiceIntegrationTestSuite) TestGetRejectedShows_EmptyResult() {
	shows, total, err := suite.showService.GetRejectedShows(10, 0, "")
	suite.Require().NoError(err)
	suite.Equal(int64(0), total)
	suite.Empty(shows)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetRejectedShows_ZeroLimit() {
	user := suite.createTestUser()
	req := &contracts.CreateShowRequest{
		Title:             "RejZeroLimit",
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "RZL Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "RZL Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	show, err := suite.showService.CreateShow(req)
	suite.Require().NoError(err)
	suite.db.Model(&catalogm.Show{}).Where("id = ?", show.ID).Update("status", catalogm.ShowStatusPending)
	_, err = suite.showService.RejectShow(show.ID, "test reason")
	suite.Require().NoError(err)

	shows, total, err := suite.showService.GetRejectedShows(0, 0, "")
	suite.Require().NoError(err)
	suite.Equal(int64(1), total, "total should be 1")
	suite.Empty(shows, "limit=0 should return no results")
}

// =============================================================================
// Group 13: ID Boundary Conditions
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestGetShow_ZeroID() {
	resp, err := suite.showService.GetShow(0)
	suite.Require().Error(err)
	suite.Nil(resp)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetShow_VeryLargeID() {
	resp, err := suite.showService.GetShow(4294967295)
	suite.Require().Error(err)
	suite.Nil(resp)
}

func (suite *ShowServiceIntegrationTestSuite) TestDeleteShow_ZeroID() {
	err := suite.showService.DeleteShow(0)
	// Before PSY-1868 this returned nil: GORM reports no error for a DELETE that
	// matches zero rows, so the method reported success for an id that never
	// existed. With a reference sweep in front of the delete, "success" for a
	// show that is not there is a sweep that ran against nothing, so the method
	// now loads the show first and reports it missing.
	suite.Require().Error(err)
}

// =============================================================================
// Group 14: String Boundary Conditions
// =============================================================================

func (suite *ShowServiceIntegrationTestSuite) TestCreateShow_VeryLongTitle() {
	user := suite.createTestUser()
	longTitle := strings.Repeat("A", 500)
	req := &contracts.CreateShowRequest{
		Title:             longTitle,
		EventDate:         time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
		City:              "Phoenix",
		State:             "AZ",
		Venues:            []contracts.CreateShowVenue{{Name: "Long Title Venue", City: "Phoenix", State: "AZ"}},
		Artists:           []contracts.CreateShowArtist{{Name: "Long Title Artist", IsHeadliner: boolPtr(true)}},
		SubmittedByUserID: &user.ID,
		SubmitterIsAdmin:  true,
	}
	resp, err := suite.showService.CreateShow(req)
	if err == nil {
		suite.Equal(longTitle, resp.Title)
	}
}

func (suite *ShowServiceIntegrationTestSuite) TestGetShowBySlug_EmptySlug() {
	resp, err := suite.showService.GetShowBySlug("")
	suite.Require().Error(err, "empty slug should return an error")
	suite.Nil(resp)
}

func (suite *ShowServiceIntegrationTestSuite) TestConfirmShowImport_CreatesVenueAndArtist() {
	content := []byte(`---
show:
  title: "Full Create Import"
  event_date: "2026-12-01T20:00:00Z"
  city: "Tempe"
  state: "AZ"
  status: "pending"
venues:
  - name: "Freshly Created Venue"
    city: "Tempe"
    state: "AZ"
    address: "123 Main St"
artists:
  - name: "Freshly Created Headliner"
    position: 0
    set_type: "headliner"
  - name: "Freshly Created Opener"
    position: 1
    set_type: "opener"
---

## Description

A show with all new entities.
`)

	resp, err := suite.showService.ConfirmShowImport(content, true)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Equal("Full Create Import", resp.Title)
	suite.Equal("approved", resp.Status)

	// Verify venue was created in DB
	var venue catalogm.Venue
	suite.Require().NoError(suite.db.Where("name = ?", "Freshly Created Venue").First(&venue).Error)
	suite.Equal("Tempe", venue.City)

	// Verify artists were created in DB
	var headliner catalogm.Artist
	suite.Require().NoError(suite.db.Where("name = ?", "Freshly Created Headliner").First(&headliner).Error)
	suite.NotZero(headliner.ID)

	var opener catalogm.Artist
	suite.Require().NoError(suite.db.Where("name = ?", "Freshly Created Opener").First(&opener).Error)
	suite.NotZero(opener.ID)
}
