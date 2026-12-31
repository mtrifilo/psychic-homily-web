package catalog

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/testutil"
)

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type VenueServiceIntegrationTestSuite struct {
	suite.Suite
	testDB       *testutil.TestDatabase
	db           *gorm.DB
	venueService *VenueService
}

func (suite *VenueServiceIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB

	suite.venueService = &VenueService{db: suite.testDB.DB}
}

func (suite *VenueServiceIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

// TearDownTest cleans up data between tests for isolation
func (suite *VenueServiceIntegrationTestSuite) TearDownTest() {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	// Delete in FK-safe order
	_, _ = sqlDB.Exec("DELETE FROM entity_tags")
	_, _ = sqlDB.Exec("DELETE FROM tag_aliases")
	_, _ = sqlDB.Exec("DELETE FROM tag_votes")
	_, _ = sqlDB.Exec("DELETE FROM tags")
	_, _ = sqlDB.Exec("DELETE FROM show_artists")
	_, _ = sqlDB.Exec("DELETE FROM show_venues")
	_, _ = sqlDB.Exec("DELETE FROM shows")
	_, _ = sqlDB.Exec("DELETE FROM artists")
	// venue_confirmations cascades from venues, but pending_entity_edits has a
	// plain (non-cascading) FK to users — leaving rows behind would silently
	// fail the users delete below and leak identities across tests.
	_, _ = sqlDB.Exec("DELETE FROM venue_confirmations")
	_, _ = sqlDB.Exec("DELETE FROM pending_entity_edits")
	_, _ = sqlDB.Exec("DELETE FROM source_configs")
	_, _ = sqlDB.Exec("DELETE FROM venues")
	_, _ = sqlDB.Exec("DELETE FROM users")
}

func TestVenueServiceIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(VenueServiceIntegrationTestSuite))
}

// =============================================================================
// HELPERS
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) createTestUser() *authm.User {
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

func (suite *VenueServiceIntegrationTestSuite) createTestVenue(name, city, state string, verified bool) *catalogm.Venue {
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

func (suite *VenueServiceIntegrationTestSuite) createApprovedShow(venueID, userID uint) *catalogm.Show {
	show := &catalogm.Show{
		Title:       fmt.Sprintf("Show-%d", time.Now().UnixNano()),
		EventDate:   time.Now().UTC().AddDate(0, 0, 7),
		City:        stringPtr("Phoenix"),
		State:       stringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &userID,
	}
	err := suite.db.Create(show).Error
	suite.Require().NoError(err)

	// Link show to venue
	showVenue := &catalogm.ShowVenue{
		ShowID:  show.ID,
		VenueID: venueID,
	}
	err = suite.db.Create(showVenue).Error
	suite.Require().NoError(err)

	return show
}

// =============================================================================
// Group 1: CreateVenue
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_Success() {
	req := &contracts.CreateVenueRequest{
		Name:    "Valley Bar",
		City:    "Phoenix",
		State:   "AZ",
		Address: stringPtr("130 N Central Ave"),
		Zipcode: stringPtr("85004"),
	}

	resp, err := suite.venueService.CreateVenue(req, true)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal("Valley Bar", resp.Name)
	suite.Equal("Phoenix", resp.City)
	suite.Equal("AZ", resp.State)
	suite.NotEmpty(resp.Slug)
	suite.True(resp.Verified)
	suite.Equal("130 N Central Ave", *resp.Address)
	suite.Equal("85004", *resp.Zipcode)
}

// PSY-1038: description + image_url now round-trip from the create request onto
// the persisted venue (previously dropped at the contract).
func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_CarriesDescriptionAndImage() {
	req := &contracts.CreateVenueRequest{
		Name:        "The Rebel Lounge",
		City:        "Phoenix",
		State:       "AZ",
		Description: stringPtr("All-ages rock club on Indian School."),
		ImageURL:    stringPtr("https://example.com/rebel.jpg"),
	}

	resp, err := suite.venueService.CreateVenue(req, true)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.Description)
	suite.Equal("All-ages rock club on Indian School.", *resp.Description)
	suite.Require().NotNil(resp.ImageURL)
	suite.Equal("https://example.com/rebel.jpg", *resp.ImageURL)
}

func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_CarriesCapacity() {
	// PSY-1179: capacity round-trips through create.
	req := &contracts.CreateVenueRequest{
		Name:     "Capacity Club",
		City:     "Phoenix",
		State:    "AZ",
		Capacity: intPtr(550),
	}

	resp, err := suite.venueService.CreateVenue(req, true)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.Capacity)
	suite.Equal(550, *resp.Capacity)
}

func (suite *VenueServiceIntegrationTestSuite) TestUpdateVenue_SetsCapacity() {
	// PSY-1179: capacity can be set via update (the dedup-enrichment path).
	created, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name: "Enrich Me", City: "Tempe", State: "AZ",
	}, true)
	suite.Require().NoError(err)
	suite.Require().Nil(created.Capacity)

	updated, err := suite.venueService.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		Capacity: intPtr(800),
	})

	suite.Require().NoError(err)
	suite.Require().NotNil(updated.Capacity)
	suite.Equal(800, *updated.Capacity)
}

// VenueService applies no range policy of its own. It writes what it is given,
// and the venues_capacity_range CHECK constraint is what refuses the value.
//
// The range (contracts.MinVenueCapacity..MaxVenueCapacity) is also enforced at
// the two admin handlers and at the contributor suggest-edit gate, which is the
// boundary-of-trust convention this codebase follows. What this pins is WHERE
// the refusal comes from: a caller reaching the service directly gets a database
// error rather than a validation error, so a new write path still needs its own
// boundary guard to answer a caller properly.
func (suite *VenueServiceIntegrationTestSuite) TestUpdateVenue_OutOfRangeCapacityIsRefusedByTheColumn() {
	created, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name: "Unbounded Room", City: "Tempe", State: "AZ",
	}, true)
	suite.Require().NoError(err)

	_, err = suite.venueService.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		Capacity: intPtr(0),
	})
	suite.Require().Error(err, "the column bounds capacity even when the service does not")

	// The refused write left nothing behind.
	reloaded, err := suite.venueService.GetVenue(created.ID)
	suite.Require().NoError(err)
	suite.Nil(reloaded.Capacity, "a refused update must not partially land")
}

// PSY-1682: the venue's house-default age policy round-trips through create.
func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_CarriesAgePolicy() {
	resp, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:      "All Ages Room",
		City:      "Phoenix",
		State:     "AZ",
		AgePolicy: stringPtr("all ages"),
	}, true)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.AgePolicy)
	suite.Equal("all ages", *resp.AgePolicy)
}

// PSY-1682: an explicitly-empty age policy means "no house default", which must
// land as SQL NULL, otherwise a blank policy reads downstream as a known one.
func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_EmptyAgePolicyStoresNull() {
	resp, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:      "Blank Policy Room",
		City:      "Phoenix",
		State:     "AZ",
		AgePolicy: stringPtr(""),
	}, true)

	suite.Require().NoError(err)
	suite.Nil(resp.AgePolicy, "empty age policy must persist as NULL, not an empty string")

	var stored catalogm.Venue
	suite.Require().NoError(suite.db.First(&stored, resp.ID).Error)
	suite.Nil(stored.AgePolicy)
}

// Age policy is settable and clearable through update: the admin edit flow's
// clear gesture arrives as a pointer to the empty string.
func (suite *VenueServiceIntegrationTestSuite) TestUpdateVenue_SetsAndClearsAgePolicy() {
	created, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name: "Policy Churn", City: "Tempe", State: "AZ",
	}, true)
	suite.Require().NoError(err)
	suite.Require().Nil(created.AgePolicy)

	updated, err := suite.venueService.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		AgePolicy: stringPtr("21+"),
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(updated.AgePolicy)
	suite.Equal("21+", *updated.AgePolicy)

	// A nil AgePolicy means "leave unchanged", not "clear".
	untouched, err := suite.venueService.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		Name: stringPtr("Policy Churn"),
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(untouched.AgePolicy)
	suite.Equal("21+", *untouched.AgePolicy)

	cleared, err := suite.venueService.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		AgePolicy: stringPtr(""),
	})
	suite.Require().NoError(err)
	suite.Nil(cleared.AgePolicy, "empty string must clear the policy to NULL")
}

// A whitespace-only policy is blank, not a value. Storing "  " would produce a
// third state beside NULL and "", all three meaning "no policy" but only one
// of them reading that way to a consumer checking for null.
func (suite *VenueServiceIntegrationTestSuite) TestUpdateVenue_BlankAgePolicyClearsAndTrims() {
	created, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name: "Blank Policy Churn", City: "Tempe", State: "AZ",
		AgePolicy: stringPtr("  21+  "),
	}, true)
	suite.Require().NoError(err)
	suite.Require().NotNil(created.AgePolicy)
	suite.Equal("21+", *created.AgePolicy, "create must strip incidental padding")

	blanked, err := suite.venueService.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		AgePolicy: stringPtr("   "),
	})
	suite.Require().NoError(err)
	suite.Nil(blanked.AgePolicy, "whitespace-only policy must clear to NULL")

	padded, err := suite.venueService.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		AgePolicy: stringPtr(" all ages "),
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(padded.AgePolicy)
	suite.Equal("all ages", *padded.AgePolicy, "update must strip incidental padding")
}

func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_AdminAutoVerified() {
	req := &contracts.CreateVenueRequest{
		Name:  "Admin Venue",
		City:  "Tempe",
		State: "AZ",
	}

	resp, err := suite.venueService.CreateVenue(req, true)

	suite.Require().NoError(err)
	suite.True(resp.Verified)
}

func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_NonAdminUnverified() {
	req := &contracts.CreateVenueRequest{
		Name:  "User Venue",
		City:  "Mesa",
		State: "AZ",
	}

	resp, err := suite.venueService.CreateVenue(req, false)

	suite.Require().NoError(err)
	suite.False(resp.Verified)
}

func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_DuplicateNameCity_Fails() {
	req := &contracts.CreateVenueRequest{
		Name:  "The Rebel Lounge",
		City:  "Phoenix",
		State: "AZ",
	}
	_, err := suite.venueService.CreateVenue(req, true)
	suite.Require().NoError(err)

	// Same name, same city (case insensitive)
	req2 := &contracts.CreateVenueRequest{
		Name:  "the rebel lounge",
		City:  "phoenix",
		State: "AZ",
	}
	_, err = suite.venueService.CreateVenue(req2, true)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "already exists")
}

func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_SameNameDifferentCity_OK() {
	req := &contracts.CreateVenueRequest{
		Name:  "The Local",
		City:  "Phoenix",
		State: "AZ",
	}
	_, err := suite.venueService.CreateVenue(req, true)
	suite.Require().NoError(err)

	req2 := &contracts.CreateVenueRequest{
		Name:  "The Local",
		City:  "Tucson",
		State: "AZ",
	}
	resp, err := suite.venueService.CreateVenue(req2, true)

	suite.Require().NoError(err)
	suite.Equal("Tucson", resp.City)
}

// =============================================================================
// Group 2: GetVenue / GetVenueBySlug
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestGetVenue_Success() {
	req := &contracts.CreateVenueRequest{
		Name:  "Get Test Venue",
		City:  "Phoenix",
		State: "AZ",
	}
	created, err := suite.venueService.CreateVenue(req, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.GetVenue(created.ID)

	suite.Require().NoError(err)
	suite.Equal(created.ID, resp.ID)
	suite.Equal("Get Test Venue", resp.Name)
	suite.Equal(created.Slug, resp.Slug)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenue_NotFound() {
	resp, err := suite.venueService.GetVenue(99999)

	suite.Require().Error(err)
	suite.Nil(resp)
	var venueErr *apperrors.VenueError
	suite.ErrorAs(err, &venueErr)
	suite.Equal(apperrors.CodeVenueNotFound, venueErr.Code)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueBySlug_Success() {
	req := &contracts.CreateVenueRequest{
		Name:  "Slug Test Venue",
		City:  "Phoenix",
		State: "AZ",
	}
	created, err := suite.venueService.CreateVenue(req, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.GetVenueBySlug(created.Slug)

	suite.Require().NoError(err)
	suite.Equal(created.ID, resp.ID)
	suite.Equal(created.Slug, resp.Slug)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueBySlug_NotFound() {
	resp, err := suite.venueService.GetVenueBySlug("nonexistent-slug-xyz")

	suite.Require().Error(err)
	suite.Nil(resp)
	var venueErr *apperrors.VenueError
	suite.ErrorAs(err, &venueErr)
	suite.Equal(apperrors.CodeVenueNotFound, venueErr.Code)
}

// =============================================================================
// Group 3: GetVenues filtering
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestGetVenues_FilterByCity() {
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "PHX Venue", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)
	_, err = suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "TUC Venue", City: "Tucson", State: "AZ"}, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.GetVenues(map[string]interface{}{"city": "Phoenix"})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("PHX Venue", resp[0].Name)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenues_FilterByState() {
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "AZ Venue", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)
	_, err = suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "CA Venue", City: "Los Angeles", State: "CA"}, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.GetVenues(map[string]interface{}{"state": "CA"})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("CA Venue", resp[0].Name)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenues_FilterByName() {
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "Crescent Ballroom", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)
	_, err = suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "Valley Bar", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.GetVenues(map[string]interface{}{"name": "crescent"})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("Crescent Ballroom", resp[0].Name)
}

// =============================================================================
// Group 4: UpdateVenue
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestUpdateVenue_BasicFields() {
	created, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "Original Name",
		City:  "Phoenix",
		State: "AZ",
	}, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		Name:    stringPtr("Updated Name"),
		Address: stringPtr("123 Main St"),
	})

	suite.Require().NoError(err)
	suite.Equal("Updated Name", resp.Name)
	suite.Equal("123 Main St", *resp.Address)
}

// TestUpdateVenue_ReGeocodesAndClearsStaleOnMiss verifies PSY-985: a geocoder-enabled
// service populates timezone on a resolvable create, and a later location edit to an
// unresolvable city CLEARS timezone/lat/lng to NULL rather than leaving the previous
// location's stale value (adversarial-review HIGH finding).
func (suite *VenueServiceIntegrationTestSuite) TestUpdateVenue_ReGeocodesAndClearsStaleOnMiss() {
	svc := &VenueService{db: suite.db, geocoder: geo.Default()}

	created, err := svc.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "Timezone Test Venue",
		City:  "Phoenix",
		State: "AZ",
	}, true)
	suite.Require().NoError(err)
	suite.Require().NotNil(created.Timezone)
	suite.Equal("America/Phoenix", *created.Timezone)

	// Relocate to a city the offline dataset can't resolve. The previous
	// America/Phoenix value must be cleared, not retained.
	updated, err := svc.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		City: stringPtr("Nowherecityville"),
	})
	suite.Require().NoError(err)
	suite.Nil(updated.Timezone, "stale timezone must clear to NULL on a re-geocode miss")
	suite.Nil(updated.Latitude)
	suite.Nil(updated.Longitude)
}

func (suite *VenueServiceIntegrationTestSuite) TestUpdateVenue_NotFound() {
	resp, err := suite.venueService.UpdateVenue(99999, &contracts.UpdateVenueRequest{Name: stringPtr("x")})

	suite.Require().Error(err)
	suite.Nil(resp)
	var venueErr *apperrors.VenueError
	suite.ErrorAs(err, &venueErr)
	suite.Equal(apperrors.CodeVenueNotFound, venueErr.Code)
}

func (suite *VenueServiceIntegrationTestSuite) TestUpdateVenue_DuplicateNameCity_Fails() {
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "Existing Venue",
		City:  "Phoenix",
		State: "AZ",
	}, true)
	suite.Require().NoError(err)
	other, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "Other Venue",
		City:  "Phoenix",
		State: "AZ",
	}, true)
	suite.Require().NoError(err)

	// Try to rename "Other Venue" to "Existing Venue" in same city
	_, err = suite.venueService.UpdateVenue(other.ID, &contracts.UpdateVenueRequest{Name: stringPtr("Existing Venue")})

	suite.Require().Error(err)
	suite.Contains(err.Error(), "already exists")
}

func (suite *VenueServiceIntegrationTestSuite) TestUpdateVenue_SameNameSameVenue_OK() {
	created, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "Keep My Name",
		City:  "Phoenix",
		State: "AZ",
	}, true)
	suite.Require().NoError(err)

	// Update address while keeping the same name — should not conflict with self
	resp, err := suite.venueService.UpdateVenue(created.ID, &contracts.UpdateVenueRequest{
		Name:    stringPtr("Keep My Name"),
		Address: stringPtr("456 New St"),
	})

	suite.Require().NoError(err)
	suite.Equal("Keep My Name", resp.Name)
	suite.Equal("456 New St", *resp.Address)
}

// =============================================================================
// Group 5: DeleteVenue
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestDeleteVenue_Success() {
	created, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "Delete Me",
		City:  "Phoenix",
		State: "AZ",
	}, true)
	suite.Require().NoError(err)

	err = suite.venueService.DeleteVenue(created.ID)

	suite.Require().NoError(err)

	// Verify it's gone
	_, err = suite.venueService.GetVenue(created.ID)
	suite.Error(err)
}

func (suite *VenueServiceIntegrationTestSuite) TestDeleteVenue_NotFound() {
	err := suite.venueService.DeleteVenue(99999)

	suite.Require().Error(err)
	var venueErr *apperrors.VenueError
	suite.ErrorAs(err, &venueErr)
	suite.Equal(apperrors.CodeVenueNotFound, venueErr.Code)
}

func (suite *VenueServiceIntegrationTestSuite) TestDeleteVenue_HasShows_Fails() {
	venue := suite.createTestVenue("Show Venue", "Phoenix", "AZ", true)
	user := suite.createTestUser()
	suite.createApprovedShow(venue.ID, user.ID)

	err := suite.venueService.DeleteVenue(venue.ID)

	suite.Require().Error(err)
	var venueErr *apperrors.VenueError
	suite.ErrorAs(err, &venueErr)
	suite.Equal(apperrors.CodeVenueHasShows, venueErr.Code)
}

// =============================================================================
// Group 6: SearchVenues
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestSearchVenues_EmptyQuery() {
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "Some Venue", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.SearchVenues("")

	suite.Require().NoError(err)
	suite.Empty(resp)
}

func (suite *VenueServiceIntegrationTestSuite) TestSearchVenues_ShortQuery_PrefixMatch() {
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "Valley Bar", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)
	_, err = suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "Crescent Ballroom", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.SearchVenues("Va")

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("Valley Bar", resp[0].Name)
}

func (suite *VenueServiceIntegrationTestSuite) TestSearchVenues_LongQuery_TrigramMatch() {
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "Crescent Ballroom", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)
	_, err = suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "The Rebel Lounge", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.SearchVenues("Crescent")

	suite.Require().NoError(err)
	suite.Require().NotEmpty(resp)
	suite.Equal("Crescent Ballroom", resp[0].Name)
}

func (suite *VenueServiceIntegrationTestSuite) TestSearchVenues_NoMatch() {
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: "Real Venue", City: "Phoenix", State: "AZ"}, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.SearchVenues("zzzznonexistent")

	suite.Require().NoError(err)
	suite.Empty(resp)
}

// =============================================================================
// Group 7: FindOrCreateVenue
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestFindOrCreateVenue_CreatesNew() {
	venue, created, err := suite.venueService.FindOrCreateVenue("Brand New Place", "Phoenix", "AZ", nil, nil, nil, false)

	suite.Require().NoError(err)
	suite.True(created)
	suite.NotNil(venue)
	suite.Equal("Brand New Place", venue.Name)
	suite.NotNil(venue.Slug)
	suite.False(venue.Verified)
}

func (suite *VenueServiceIntegrationTestSuite) TestFindOrCreateVenue_FindsExisting() {
	// Create a venue first
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "Existing Place",
		City:  "Phoenix",
		State: "AZ",
	}, true)
	suite.Require().NoError(err)

	venue, created, err := suite.venueService.FindOrCreateVenue("Existing Place", "Phoenix", "AZ", nil, nil, nil, false)

	suite.Require().NoError(err)
	suite.False(created)
	suite.Equal("Existing Place", venue.Name)
}

func (suite *VenueServiceIntegrationTestSuite) TestFindOrCreateVenue_CaseInsensitive() {
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "The Venue",
		City:  "Phoenix",
		State: "AZ",
	}, true)
	suite.Require().NoError(err)

	venue, created, err := suite.venueService.FindOrCreateVenue("the venue", "phoenix", "AZ", nil, nil, nil, false)

	suite.Require().NoError(err)
	suite.False(created)
	suite.Equal("The Venue", venue.Name)
}

func (suite *VenueServiceIntegrationTestSuite) TestFindOrCreateVenue_AdminVerified() {
	venue, created, err := suite.venueService.FindOrCreateVenue("Admin New Place", "Phoenix", "AZ", nil, nil, nil, true)

	suite.Require().NoError(err)
	suite.True(created)
	suite.True(venue.Verified)
}

func (suite *VenueServiceIntegrationTestSuite) TestFindOrCreateVenue_BackfillsSlug() {
	// Create a venue directly in DB without a slug
	venue := &catalogm.Venue{
		Name:     "No Slug Venue",
		City:     "Phoenix",
		State:    "AZ",
		Verified: true,
	}
	suite.db.Create(venue)

	found, created, err := suite.venueService.FindOrCreateVenue("No Slug Venue", "Phoenix", "AZ", nil, nil, nil, false)

	suite.Require().NoError(err)
	suite.False(created)
	suite.NotNil(found.Slug, "slug should be backfilled")
	suite.NotEmpty(*found.Slug)
}

func (suite *VenueServiceIntegrationTestSuite) TestFindOrCreateVenue_ValidationErrors() {
	_, _, err := suite.venueService.FindOrCreateVenue("", "Phoenix", "AZ", nil, nil, nil, false)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "name is required")

	_, _, err = suite.venueService.FindOrCreateVenue("Venue", "", "AZ", nil, nil, nil, false)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "city is required")

	_, _, err = suite.venueService.FindOrCreateVenue("Venue", "Phoenix", "", nil, nil, nil, false)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "state is required")
}

// =============================================================================
// Group 8: VerifyVenue
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestVerifyVenue_Success() {
	created, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "Unverified Spot",
		City:  "Phoenix",
		State: "AZ",
	}, false) // non-admin = unverified
	suite.Require().NoError(err)
	suite.False(created.Verified)

	resp, err := suite.venueService.VerifyVenue(created.ID)

	suite.Require().NoError(err)
	suite.True(resp.Verified)
}

func (suite *VenueServiceIntegrationTestSuite) TestVerifyVenue_AlreadyVerified() {
	created, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:  "Already Verified",
		City:  "Phoenix",
		State: "AZ",
	}, true)
	suite.Require().NoError(err)

	resp, err := suite.venueService.VerifyVenue(created.ID)

	suite.Require().NoError(err)
	suite.True(resp.Verified)
}

func (suite *VenueServiceIntegrationTestSuite) TestVerifyVenue_NotFound() {
	resp, err := suite.venueService.VerifyVenue(99999)

	suite.Require().Error(err)
	suite.Nil(resp)
	var venueErr *apperrors.VenueError
	suite.ErrorAs(err, &venueErr)
	suite.Equal(apperrors.CodeVenueNotFound, venueErr.Code)
}

// =============================================================================
// Group 9: GetVenuesWithShowCounts
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestGetVenuesWithShowCounts_OnlyVerified() {
	suite.createTestVenue("Verified Venue", "Phoenix", "AZ", true)
	suite.createTestVenue("Unverified Venue", "Phoenix", "AZ", false)

	resp, totals, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 10, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(1), totals.Venues)
	suite.Require().Len(resp, 1)
	suite.Equal("Verified Venue", resp[0].Name)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenuesWithShowCounts_SortByCount() {
	venue1 := suite.createTestVenue("Few Shows", "Phoenix", "AZ", true)
	venue2 := suite.createTestVenue("Many Shows", "Phoenix", "AZ", true)
	user := suite.createTestUser()

	// Give venue2 more upcoming shows
	suite.createApprovedShow(venue2.ID, user.ID)
	suite.createApprovedShow(venue2.ID, user.ID)
	suite.createApprovedShow(venue1.ID, user.ID)

	resp, _, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 10, 0)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 2)
	// venue2 should come first (more shows)
	suite.Equal("Many Shows", resp[0].Name)
	suite.Equal(2, resp[0].UpcomingShowCount)
	suite.Equal("Few Shows", resp[1].Name)
	suite.Equal(1, resp[1].UpcomingShowCount)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenuesWithShowCounts_FilterByCity() {
	suite.createTestVenue("PHX Counted", "Phoenix", "AZ", true)
	suite.createTestVenue("TUC Counted", "Tucson", "AZ", true)

	resp, totals, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{City: "Phoenix"}, 10, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(1), totals.Venues)
	suite.Require().Len(resp, 1)
	suite.Equal("PHX Counted", resp[0].Name)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenuesWithShowCounts_Pagination() {
	for i := 0; i < 5; i++ {
		suite.createTestVenue(fmt.Sprintf("Paginated Venue %d", i), "Phoenix", "AZ", true)
	}

	// Page 1
	resp1, totals, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 2, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(5), totals.Venues)
	suite.Len(resp1, 2)

	// Page 2
	resp2, _, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 2, 2)
	suite.Require().NoError(err)
	suite.Len(resp2, 2)

	// Page 3 (last)
	resp3, _, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 2, 4)
	suite.Require().NoError(err)
	suite.Len(resp3, 1)

	// No overlap between pages
	suite.NotEqual(resp1[0].ID, resp2[0].ID)
	suite.NotEqual(resp2[0].ID, resp3[0].ID)
}

// =============================================================================
// Group 10: GetShowsForVenue
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestGetShowsForVenue_Upcoming() {
	venue := suite.createTestVenue("Upcoming Venue", "Phoenix", "AZ", true)
	user := suite.createTestUser()

	// Create a future show
	futureShow := &catalogm.Show{
		Title:       "Future Show",
		EventDate:   time.Now().UTC().AddDate(0, 0, 7),
		City:        stringPtr("Phoenix"),
		State:       stringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	suite.db.Create(futureShow)
	suite.db.Create(&catalogm.ShowVenue{ShowID: futureShow.ID, VenueID: venue.ID})

	// Create a past show
	pastShow := &catalogm.Show{
		Title:       "Past Show",
		EventDate:   time.Now().UTC().AddDate(0, 0, -7),
		City:        stringPtr("Phoenix"),
		State:       stringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	suite.db.Create(pastShow)
	suite.db.Create(&catalogm.ShowVenue{ShowID: pastShow.ID, VenueID: venue.ID})

	resp, total, err := suite.venueService.GetShowsForVenue(venue.ID, "UTC", contracts.VenueShowsQuery{TimeFilter: "upcoming", Limit: 10})

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal("Future Show", resp[0].Title)
}

// The venue archive renders the advance/door pair, so the contract has to carry
// both halves or the table quotes the advance price for a show whose door costs
// more (PSY-1962). Its twin is TestGetShowsForArtist_CarriesBothPrices.
//
// Asserted rather than assumed because the failure is quiet: a builder that
// drops the column serves door_price: null, which reads as "this show has no
// door price" instead of failing. That is exactly how PSY-1864 missed the
// saved-shows mapper.
func (suite *VenueServiceIntegrationTestSuite) TestGetShowsForVenue_CarriesBothPrices() {
	venue := suite.createTestVenue("Priced Venue", "Phoenix", "AZ", true)
	user := suite.createTestUser()

	show := &catalogm.Show{
		Title:       "Split Price Show",
		EventDate:   time.Now().UTC().AddDate(0, 0, 7),
		City:        stringPtr("Phoenix"),
		State:       stringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	suite.Require().NoError(suite.db.Create(show).Error)
	suite.Require().NoError(suite.db.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venue.ID}).Error)
	suite.Require().NoError(suite.db.Model(show).
		Updates(map[string]interface{}{"price": 35.0, "door_price": 40.0}).Error)

	resp, _, err := suite.venueService.GetShowsForVenue(venue.ID, "UTC", contracts.VenueShowsQuery{TimeFilter: "upcoming", Limit: 10})
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Require().NotNil(resp[0].Price, "venue shows must carry price")
	suite.Require().NotNil(resp[0].DoorPrice, "venue shows must carry door_price, not drop it")
	suite.InDelta(35.0, *resp[0].Price, 0.001)
	suite.InDelta(40.0, *resp[0].DoorPrice, 0.001)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetShowsForVenue_Past() {
	venue := suite.createTestVenue("Past Venue", "Phoenix", "AZ", true)
	user := suite.createTestUser()

	// Create a future show
	futureShow := &catalogm.Show{
		Title:       "Future Show",
		EventDate:   time.Now().UTC().AddDate(0, 0, 7),
		City:        stringPtr("Phoenix"),
		State:       stringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	suite.db.Create(futureShow)
	suite.db.Create(&catalogm.ShowVenue{ShowID: futureShow.ID, VenueID: venue.ID})

	// Create a past show
	pastShow := &catalogm.Show{
		Title:       "Past Show",
		EventDate:   time.Now().UTC().AddDate(0, 0, -7),
		City:        stringPtr("Phoenix"),
		State:       stringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	suite.db.Create(pastShow)
	suite.db.Create(&catalogm.ShowVenue{ShowID: pastShow.ID, VenueID: venue.ID})

	resp, total, err := suite.venueService.GetShowsForVenue(venue.ID, "UTC", contracts.VenueShowsQuery{TimeFilter: "past", Limit: 10})

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal("Past Show", resp[0].Title)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetShowsForVenue_All() {
	venue := suite.createTestVenue("All Shows Venue", "Phoenix", "AZ", true)
	user := suite.createTestUser()

	for _, offset := range []int{-7, 7} {
		show := &catalogm.Show{
			Title:       fmt.Sprintf("Show %+d days", offset),
			EventDate:   time.Now().UTC().AddDate(0, 0, offset),
			City:        stringPtr("Phoenix"),
			State:       stringPtr("AZ"),
			Status:      catalogm.ShowStatusApproved,
			SubmittedBy: &user.ID,
		}
		suite.db.Create(show)
		suite.db.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venue.ID})
	}

	resp, total, err := suite.venueService.GetShowsForVenue(venue.ID, "UTC", contracts.VenueShowsQuery{TimeFilter: "all", Limit: 10})

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetShowsForVenue_NotFound() {
	_, _, err := suite.venueService.GetShowsForVenue(99999, "UTC", contracts.VenueShowsQuery{TimeFilter: "upcoming", Limit: 10})

	suite.Require().Error(err)
	var venueErr *apperrors.VenueError
	suite.ErrorAs(err, &venueErr)
	suite.Equal(apperrors.CodeVenueNotFound, venueErr.Code)
}

// =============================================================================
// Group 11: GetVenueCities
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueCities_Success() {
	suite.createTestVenue("PHX Venue 1", "Phoenix", "AZ", true)
	suite.createTestVenue("PHX Venue 2", "Phoenix", "AZ", true)
	suite.createTestVenue("TUC Venue", "Tucson", "AZ", true)

	resp, err := suite.venueService.GetVenueCities(contracts.VenueListFilters{})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 2)
	// Sorted by count desc — Phoenix has 2, Tucson has 1
	suite.Equal("Phoenix", resp[0].City)
	suite.Equal(2, resp[0].VenueCount)
	suite.Equal("Tucson", resp[1].City)
	suite.Equal(1, resp[1].VenueCount)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueCities_OnlyVerified() {
	suite.createTestVenue("Verified City Venue", "Phoenix", "AZ", true)
	suite.createTestVenue("Unverified City Venue", "Tucson", "AZ", false)

	resp, err := suite.venueService.GetVenueCities(contracts.VenueListFilters{})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("Phoenix", resp[0].City)
}

// =============================================================================
// Group 14: buildVenueResponse behavior
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestBuildVenueResponse_UnverifiedHidesAddress() {
	resp, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:      "Hidden Address",
		City:      "Phoenix",
		State:     "AZ",
		Address:   stringPtr("Secret St"),
		Zipcode:   stringPtr("85001"),
		Capacity:  intPtr(300),
		AgePolicy: stringPtr("all ages"),
	}, false) // non-admin = unverified

	suite.Require().NoError(err)
	suite.Nil(resp.Address, "address should be hidden for unverified venues")
	suite.Nil(resp.Zipcode, "zipcode should be hidden for unverified venues")
	// PSY-1179: capacity is NOT sensitive, so it is NOT redacted for unverified
	// venues — the CLI dedup gating depends on this (it gates address/zipcode but
	// always compares capacity).
	suite.Require().NotNil(resp.Capacity, "capacity should NOT be hidden for unverified venues")
	suite.Equal(300, *resp.Capacity)
	// An age policy is a public-facing door rule, not a location detail, so it
	// follows capacity rather than address.
	suite.Require().NotNil(resp.AgePolicy, "age policy should NOT be hidden for unverified venues")
	suite.Equal("all ages", *resp.AgePolicy)
}

func (suite *VenueServiceIntegrationTestSuite) TestBuildVenueResponse_VerifiedShowsAddress() {
	resp, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name:    "Visible Address",
		City:    "Phoenix",
		State:   "AZ",
		Address: stringPtr("Public St"),
		Zipcode: stringPtr("85002"),
	}, true) // admin = verified

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.Address)
	suite.Equal("Public St", *resp.Address)
	suite.Require().NotNil(resp.Zipcode)
	suite.Equal("85002", *resp.Zipcode)
}

// =============================================================================
// Group 15: GetUnverifiedVenues / GetVenueModel
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestGetUnverifiedVenues_Success() {
	suite.createTestVenue("Unverified 1", "Phoenix", "AZ", false)
	suite.createTestVenue("Unverified 2", "Tucson", "AZ", false)
	suite.createTestVenue("Verified One", "Phoenix", "AZ", true)

	resp, total, err := suite.venueService.GetUnverifiedVenues(10, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
	// All returned venues should be unverified — names should not include "Verified One"
	for _, v := range resp {
		suite.NotEqual("Verified One", v.Name)
	}
}

func (suite *VenueServiceIntegrationTestSuite) TestGetUnverifiedVenues_WithShowCounts() {
	venue := suite.createTestVenue("Unverified With Shows", "Phoenix", "AZ", false)
	user := suite.createTestUser()
	suite.createApprovedShow(venue.ID, user.ID)
	suite.createApprovedShow(venue.ID, user.ID)

	resp, _, err := suite.venueService.GetUnverifiedVenues(10, 0)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(2, resp[0].ShowCount)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetUnverifiedVenues_Pagination() {
	for i := 0; i < 5; i++ {
		suite.createTestVenue(fmt.Sprintf("Unverified P%d", i), "Phoenix", "AZ", false)
	}

	resp, total, err := suite.venueService.GetUnverifiedVenues(2, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(5), total)
	suite.Len(resp, 2)

	resp2, _, err := suite.venueService.GetUnverifiedVenues(2, 2)
	suite.Require().NoError(err)
	suite.Len(resp2, 2)

	// No overlap
	suite.NotEqual(resp[0].ID, resp2[0].ID)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetUnverifiedVenues_TiedRowsPageByID() {
	var want []uint
	for i := 0; i < 5; i++ {
		want = append([]uint{suite.createTestVenue(fmt.Sprintf("Tied %d", i), "Phoenix", "AZ", false).ID}, want...)
	}
	suite.Require().NoError(suite.db.Model(&catalogm.Venue{}).Where("id IN ?", want).
		Update("created_at", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)).Error)

	var got []uint
	for offset := 0; offset < 6; offset += 2 {
		page, total, err := suite.venueService.GetUnverifiedVenues(2, offset)
		suite.Require().NoError(err)
		suite.Equal(int64(5), total)
		for _, v := range page {
			got = append(got, v.ID)
		}
	}
	suite.Equal(want, got)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueModel_Success() {
	created := suite.createTestVenue("Model Venue", "Phoenix", "AZ", true)

	model, err := suite.venueService.GetVenueModel(created.ID)

	suite.Require().NoError(err)
	suite.Equal(created.ID, model.ID)
	suite.Equal("Model Venue", model.Name)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueModel_NotFound() {
	model, err := suite.venueService.GetVenueModel(99999)

	suite.Require().Error(err)
	suite.Nil(model)
	var venueErr *apperrors.VenueError
	suite.ErrorAs(err, &venueErr)
	suite.Equal(apperrors.CodeVenueNotFound, venueErr.Code)
}

// =============================================================================
// Group: GetVenueGenreProfile
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) createArtist(name string) *catalogm.Artist {
	artist := &catalogm.Artist{Name: name}
	err := suite.db.Create(artist).Error
	suite.Require().NoError(err)
	return artist
}

func (suite *VenueServiceIntegrationTestSuite) createApprovedShowWithArtist(venueID, artistID, userID uint) *catalogm.Show {
	show := &catalogm.Show{
		Title:       fmt.Sprintf("Show-%d", time.Now().UnixNano()),
		EventDate:   time.Now().UTC().AddDate(0, 0, 7),
		City:        stringPtr("Phoenix"),
		State:       stringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &userID,
	}
	err := suite.db.Create(show).Error
	suite.Require().NoError(err)

	err = suite.db.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venueID}).Error
	suite.Require().NoError(err)

	err = suite.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: artistID, Position: 0}).Error
	suite.Require().NoError(err)

	return show
}

func (suite *VenueServiceIntegrationTestSuite) createGenreTag(name, slug string) uint {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	var tagID uint
	err = sqlDB.QueryRow(`
		INSERT INTO tags (name, slug, category, is_official, usage_count, created_at, updated_at)
		VALUES ($1, $2, 'genre', true, 0, NOW(), NOW())
		RETURNING id
	`, name, slug).Scan(&tagID)
	suite.Require().NoError(err)
	return tagID
}

func (suite *VenueServiceIntegrationTestSuite) tagArtist(artistID, tagID, userID uint) {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	_, err = sqlDB.Exec(`
		INSERT INTO entity_tags (entity_type, entity_id, tag_id, added_by_user_id, created_at)
		VALUES ('artist', $1, $2, $3, NOW())
	`, artistID, tagID, userID)
	suite.Require().NoError(err)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueGenreProfile_InsufficientShows() {
	venue := suite.createTestVenue("Genre Test Venue", "Phoenix", "AZ", true)
	user := suite.createTestUser()
	punkTag := suite.createGenreTag("vgp-punk", "vgp-punk")

	// Create only 5 shows (below 10 threshold)
	for i := 0; i < 5; i++ {
		a := suite.createArtist(fmt.Sprintf("VGP Artist %d", i))
		suite.createApprovedShowWithArtist(venue.ID, a.ID, user.ID)
		suite.tagArtist(a.ID, punkTag, user.ID)
	}

	genres, err := suite.venueService.GetVenueGenreProfile(venue.ID)
	suite.Require().NoError(err)
	suite.Empty(genres) // Below 10-show threshold
}

// =============================================================================
// Group 15: Pagination Boundary Conditions
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestGetVenuesWithShowCounts_ZeroLimitZeroOffset() {
	suite.createTestVenue("ZeroLimit Venue", "Phoenix", "AZ", true)
	resp, totals, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 0, 0)
	suite.Require().NoError(err)
	suite.GreaterOrEqual(totals.Venues, int64(1), "total should reflect venue count")
	suite.Empty(resp, "limit=0 should return no results")
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenuesWithShowCounts_LargeLimit() {
	suite.createTestVenue("LargeLimit Venue", "Phoenix", "AZ", true)
	resp, totals, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 1000, 0)
	suite.Require().NoError(err)
	suite.GreaterOrEqual(totals.Venues, int64(1))
	suite.NotEmpty(resp, "should return all venues with a large limit")
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenuesWithShowCounts_OffsetBeyondResults() {
	suite.createTestVenue("OffBeyond Venue", "Phoenix", "AZ", true)
	resp, totals, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 10, 10000)
	suite.Require().NoError(err)
	suite.GreaterOrEqual(totals.Venues, int64(1), "total should still reflect venue count")
	suite.Empty(resp, "offset beyond results should return empty slice")
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenuesWithShowCounts_EmptyResultSet() {
	resp, totals, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 10, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(0), totals.Venues)
	suite.Empty(resp)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenuesWithShowCounts_LimitOne() {
	suite.createTestVenue("L1 Venue A", "Phoenix", "AZ", true)
	suite.createTestVenue("L1 Venue B", "Phoenix", "AZ", true)
	suite.createTestVenue("L1 Venue C", "Phoenix", "AZ", true)
	resp, totals, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 1, 0)
	suite.Require().NoError(err)
	suite.GreaterOrEqual(totals.Venues, int64(3))
	suite.Len(resp, 1, "limit=1 should return exactly 1 result")
}

func (suite *VenueServiceIntegrationTestSuite) TestGetShowsForVenue_LimitZero() {
	venue := suite.createTestVenue("ZeroLimit ShowVenue", "Phoenix", "AZ", true)
	user := suite.createTestUser()
	futureShow := &catalogm.Show{Title: "ZL Future Show", EventDate: time.Now().UTC().AddDate(0, 0, 7), City: stringPtr("Phoenix"), State: stringPtr("AZ"), Status: catalogm.ShowStatusApproved, SubmittedBy: &user.ID}
	suite.db.Create(futureShow)
	suite.db.Create(&catalogm.ShowVenue{ShowID: futureShow.ID, VenueID: venue.ID})
	shows, total, err := suite.venueService.GetShowsForVenue(venue.ID, "UTC", contracts.VenueShowsQuery{TimeFilter: "upcoming", Limit: 0})
	suite.Require().NoError(err)
	suite.GreaterOrEqual(total, int64(1), "total should reflect shows")
	suite.Empty(shows, "limit=0 should return no results")
}

func (suite *VenueServiceIntegrationTestSuite) TestGetShowsForVenue_ShowAtExactMidnight() {
	venue := suite.createTestVenue("Midnight ShowVenue", "Phoenix", "AZ", true)
	user := suite.createTestUser()
	// Midnight on the VENUE's calendar -- see the artist twin for why a
	// UTC-anchored fixture fails 17 hours out of 24 (PSY-1695).
	midnight := venueLocalInstant(suite.T(), "America/Phoenix", 0, 0)
	midnightShow := &catalogm.Show{Title: "Venue Midnight Show", EventDate: midnight, City: stringPtr("Phoenix"), State: stringPtr("AZ"), Status: catalogm.ShowStatusApproved, SubmittedBy: &user.ID}
	suite.db.Create(midnightShow)
	suite.db.Create(&catalogm.ShowVenue{ShowID: midnightShow.ID, VenueID: venue.ID})
	shows, _, err := suite.venueService.GetShowsForVenue(venue.ID, "UTC", contracts.VenueShowsQuery{TimeFilter: "upcoming", Limit: 50})
	suite.Require().NoError(err)
	found := false
	for _, s := range shows {
		if s.Title == "Venue Midnight Show" {
			found = true
			break
		}
	}
	suite.True(found, "show at exact midnight today should appear in upcoming")
}

func (suite *VenueServiceIntegrationTestSuite) TestGetShowsForVenue_EmptyVenue() {
	venue := suite.createTestVenue("Empty ShowVenue", "Phoenix", "AZ", true)
	shows, total, err := suite.venueService.GetShowsForVenue(venue.ID, "UTC", contracts.VenueShowsQuery{TimeFilter: "upcoming", Limit: 10})
	suite.Require().NoError(err)
	suite.Equal(int64(0), total)
	suite.Empty(shows)
}

// =============================================================================
// Group 16: ID Boundary Conditions
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestGetVenue_ZeroID() {
	resp, err := suite.venueService.GetVenue(0)
	suite.Require().Error(err)
	suite.Nil(resp)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenue_VeryLargeID() {
	resp, err := suite.venueService.GetVenue(4294967295)
	suite.Require().Error(err)
	suite.Nil(resp)
}

func (suite *VenueServiceIntegrationTestSuite) TestDeleteVenue_ZeroID() {
	err := suite.venueService.DeleteVenue(0)
	suite.Require().Error(err)
}

// =============================================================================
// Group 17: String Boundary Conditions
// =============================================================================

func (suite *VenueServiceIntegrationTestSuite) TestCreateVenue_VeryLongName() {
	longName := strings.Repeat("V", 500)
	req := &contracts.CreateVenueRequest{Name: longName, City: "Phoenix", State: "AZ"}
	resp, err := suite.venueService.CreateVenue(req, true)
	if err == nil {
		suite.Equal(longName, resp.Name)
	}
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueBySlug_EmptySlug() {
	resp, err := suite.venueService.GetVenueBySlug("")
	suite.Require().Error(err, "empty slug should return an error")
	suite.Nil(resp)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueGenreProfile_NoTags() {
	venue := suite.createTestVenue("No Tag Venue", "Phoenix", "AZ", true)
	user := suite.createTestUser()

	// Create 15 shows with artists but no genre tags
	for i := 0; i < 15; i++ {
		a := suite.createArtist(fmt.Sprintf("NT Artist %d", i))
		suite.createApprovedShowWithArtist(venue.ID, a.ID, user.ID)
	}

	genres, err := suite.venueService.GetVenueGenreProfile(venue.ID)
	suite.Require().NoError(err)
	suite.Empty(genres) // No tags at all
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueGenreProfile_Success() {
	venue := suite.createTestVenue("Genre Profile Venue", "Phoenix", "AZ", true)
	user := suite.createTestUser()

	punkTag := suite.createGenreTag("vgps-punk", "vgps-punk")
	indieTag := suite.createGenreTag("vgps-indie", "vgps-indie")
	metalTag := suite.createGenreTag("vgps-metal", "vgps-metal")

	tags := []uint{punkTag, punkTag, indieTag, indieTag, indieTag, metalTag}

	// Create 12 shows with tagged artists
	for i := 0; i < 12; i++ {
		a := suite.createArtist(fmt.Sprintf("VGP-S Artist %d", i))
		suite.createApprovedShowWithArtist(venue.ID, a.ID, user.ID)
		suite.tagArtist(a.ID, tags[i%len(tags)], user.ID)
	}

	genres, err := suite.venueService.GetVenueGenreProfile(venue.ID)
	suite.Require().NoError(err)
	suite.NotEmpty(genres)
	suite.LessOrEqual(len(genres), 5) // Top 5 limit

	// Should be sorted by count DESC
	for i := 1; i < len(genres); i++ {
		suite.GreaterOrEqual(genres[i-1].Count, genres[i].Count)
	}

	// All should have valid fields
	for _, g := range genres {
		suite.NotZero(g.TagID)
		suite.NotEmpty(g.Name)
		suite.NotEmpty(g.Slug)
		suite.Greater(g.Count, 0)
	}
}
