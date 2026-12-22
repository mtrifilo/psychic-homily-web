package catalog

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type LabelServiceIntegrationTestSuite struct {
	suite.Suite
	testDB         *testutil.TestDatabase
	db             *gorm.DB
	labelService   *LabelService
	artistService  *ArtistService
	releaseService *ReleaseService
}

func (suite *LabelServiceIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB

	suite.labelService = &LabelService{db: suite.testDB.DB}
	suite.artistService = &ArtistService{db: suite.testDB.DB}
	suite.releaseService = &ReleaseService{db: suite.testDB.DB}
}

func (suite *LabelServiceIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

// TearDownTest cleans up data between tests for isolation
func (suite *LabelServiceIntegrationTestSuite) TearDownTest() {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	// Delete in FK-safe order
	_, _ = sqlDB.Exec("DELETE FROM release_labels")
	_, _ = sqlDB.Exec("DELETE FROM artist_labels")
	_, _ = sqlDB.Exec("DELETE FROM labels")
	_, _ = sqlDB.Exec("DELETE FROM release_external_links")
	_, _ = sqlDB.Exec("DELETE FROM artist_releases")
	_, _ = sqlDB.Exec("DELETE FROM releases")
	_, _ = sqlDB.Exec("DELETE FROM show_artists")
	_, _ = sqlDB.Exec("DELETE FROM show_venues")
	_, _ = sqlDB.Exec("DELETE FROM shows")
	_, _ = sqlDB.Exec("DELETE FROM artists")
	_, _ = sqlDB.Exec("DELETE FROM users")
}

func TestLabelServiceIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(LabelServiceIntegrationTestSuite))
}

// =============================================================================
// HELPERS
// =============================================================================

func (suite *LabelServiceIntegrationTestSuite) createTestLabel(name string) *contracts.LabelDetailResponse {
	resp, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: name})
	suite.Require().NoError(err)
	return resp
}

func (suite *LabelServiceIntegrationTestSuite) createTestArtistForLabel(name string) *catalogm.Artist {
	artist := &catalogm.Artist{
		Name: name,
	}
	err := suite.db.Create(artist).Error
	suite.Require().NoError(err)
	return artist
}

// createTestEditor returns the id of a new user, the person behind a
// hand-made label link.
func (suite *LabelServiceIntegrationTestSuite) createTestEditor() uint {
	email := fmt.Sprintf("label-editor-%d@test.com", time.Now().UnixNano())
	user := &authm.User{Email: &email, IsActive: true, EmailVerified: true}
	suite.Require().NoError(suite.db.Create(user).Error)
	return user.ID
}

func (suite *LabelServiceIntegrationTestSuite) createTestReleaseForLabel(title string) *catalogm.Release {
	slug := title
	release := &catalogm.Release{
		Title: title,
		Slug:  &slug,
	}
	err := suite.db.Create(release).Error
	suite.Require().NoError(err)
	return release
}

// =============================================================================
// Group 1: CreateLabel
// =============================================================================

func (suite *LabelServiceIntegrationTestSuite) TestCreateLabel_Success() {
	city := "Seattle"
	state := "WA"
	year := 1988
	req := &contracts.CreateLabelRequest{
		Name:        "Sub Pop",
		City:        &city,
		State:       &state,
		FoundedYear: &year,
	}

	resp, err := suite.labelService.CreateLabel(req)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal("Sub Pop", resp.Name)
	suite.Equal("sub-pop", resp.Slug)
	suite.Equal("Seattle", *resp.City)
	suite.Equal("WA", *resp.State)
	suite.Equal(1988, *resp.FoundedYear)
	suite.Equal("active", resp.Status)
	suite.Equal(0, resp.ArtistCount)
	suite.Equal(0, resp.ReleaseCount)
}

// PSY-1038: image_url now round-trips from the create request onto the
// persisted label (previously dropped at the contract).
func (suite *LabelServiceIntegrationTestSuite) TestCreateLabel_CarriesImage() {
	logo := "https://example.com/hydrahead.png"
	resp, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{
		Name:     "Hydra Head",
		ImageURL: &logo,
	})

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.ImageURL)
	suite.Equal(logo, *resp.ImageURL)
}

func (suite *LabelServiceIntegrationTestSuite) TestCreateLabel_DefaultStatus() {
	req := &contracts.CreateLabelRequest{
		Name: "Mystery Label",
	}

	resp, err := suite.labelService.CreateLabel(req)

	suite.Require().NoError(err)
	suite.Equal("active", resp.Status)
}

func (suite *LabelServiceIntegrationTestSuite) TestCreateLabel_CustomStatus() {
	req := &contracts.CreateLabelRequest{
		Name:   "Old Label",
		Status: "defunct",
	}

	resp, err := suite.labelService.CreateLabel(req)

	suite.Require().NoError(err)
	suite.Equal("defunct", resp.Status)
}

func (suite *LabelServiceIntegrationTestSuite) TestCreateLabel_WithSocial() {
	website := "https://subpop.com"
	instagram := "subpop"
	req := &contracts.CreateLabelRequest{
		Name:      "Social Label",
		Website:   &website,
		Instagram: &instagram,
	}

	resp, err := suite.labelService.CreateLabel(req)

	suite.Require().NoError(err)
	suite.Equal("https://subpop.com", *resp.Social.Website)
	suite.Equal("subpop", *resp.Social.Instagram)
}

func (suite *LabelServiceIntegrationTestSuite) TestCreateLabel_UniqueSlug() {
	req1 := &contracts.CreateLabelRequest{Name: "Merge Records"}
	resp1, err := suite.labelService.CreateLabel(req1)
	suite.Require().NoError(err)

	req2 := &contracts.CreateLabelRequest{Name: "Merge Records"}
	resp2, err := suite.labelService.CreateLabel(req2)
	suite.Require().NoError(err)

	suite.NotEqual(resp1.Slug, resp2.Slug)
	suite.Equal("merge-records", resp1.Slug)
	suite.Equal("merge-records-2", resp2.Slug)
}

// =============================================================================
// Group 2: GetLabel / GetLabelBySlug
// =============================================================================

func (suite *LabelServiceIntegrationTestSuite) TestGetLabel_Success() {
	created := suite.createTestLabel("Get Test Label")

	resp, err := suite.labelService.GetLabel(created.ID)

	suite.Require().NoError(err)
	suite.Equal(created.ID, resp.ID)
	suite.Equal("Get Test Label", resp.Name)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabel_NotFound() {
	resp, err := suite.labelService.GetLabel(99999)

	suite.Require().Error(err)
	suite.Nil(resp)
	var labelErr *apperrors.LabelError
	suite.ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelBySlug_Success() {
	created := suite.createTestLabel("Slug Test Label")

	resp, err := suite.labelService.GetLabelBySlug(created.Slug)

	suite.Require().NoError(err)
	suite.Equal(created.ID, resp.ID)
	suite.Equal(created.Slug, resp.Slug)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelBySlug_NotFound() {
	resp, err := suite.labelService.GetLabelBySlug("nonexistent-slug-xyz")

	suite.Require().Error(err)
	suite.Nil(resp)
	var labelErr *apperrors.LabelError
	suite.ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

// =============================================================================
// Group 3: ListLabels
// =============================================================================

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_All() {
	_, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: "Alpha Records"})
	suite.Require().NoError(err)
	_, err = suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: "Beta Records"})
	suite.Require().NoError(err)
	_, err = suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: "Charlie Records"})
	suite.Require().NoError(err)

	resp, err := suite.labelService.ListLabels(map[string]interface{}{})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 3)
	// Ordered by name ASC
	suite.Equal("Alpha Records", resp[0].Name)
	suite.Equal("Beta Records", resp[1].Name)
	suite.Equal("Charlie Records", resp[2].Name)
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_IncludesDedupFields() {
	country := "US"
	website := "https://sacredbonesrecords.com"
	bandcamp := "https://sacredbones.bandcamp.com"
	desc := "Brooklyn label"
	_, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{
		Name:        "Sacred Bones",
		Country:     &country,
		Website:     &website,
		Bandcamp:    &bandcamp,
		Description: &desc,
	})
	suite.Require().NoError(err)

	resp, err := suite.labelService.ListLabels(map[string]interface{}{})
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	// PSY-1157: the dedup-relevant fields must round-trip through the list
	// response so the CLI doesn't read them as always-empty (which previously
	// forced a spurious UPDATE on every re-ingest).
	suite.Require().NotNil(resp[0].Country)
	suite.Equal("US", *resp[0].Country)
	suite.Require().NotNil(resp[0].Website)
	suite.Equal(website, *resp[0].Website)
	suite.Require().NotNil(resp[0].Bandcamp)
	suite.Equal(bandcamp, *resp[0].Bandcamp)
	suite.Require().NotNil(resp[0].Description)
	suite.Equal(desc, *resp[0].Description)
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_IncludesWidenedSocials() {
	// PSY-1179: the list response must carry the FULL social set + founded_year
	// (previously only website/bandcamp) so the CLI dedup compares them against
	// real existing values instead of reading always-empty (which forced a
	// spurious UPDATE on every re-ingest). Guards the shared buildLabelListResponse
	// mapping for both ListLabels and SearchLabels.
	insta := "https://instagram.com/subpop"
	spotify := "https://open.spotify.com/subpop"
	_, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{
		Name:        "Sub Pop",
		FoundedYear: intPtr(1986),
		Instagram:   &insta,
		Spotify:     &spotify,
	})
	suite.Require().NoError(err)

	resp, err := suite.labelService.ListLabels(map[string]interface{}{})
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Require().NotNil(resp[0].FoundedYear)
	suite.Equal(1986, *resp[0].FoundedYear)
	suite.Require().NotNil(resp[0].Instagram)
	suite.Equal(insta, *resp[0].Instagram)
	suite.Require().NotNil(resp[0].Spotify)
	suite.Equal(spotify, *resp[0].Spotify)
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_FilterByStatus() {
	_, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: "Active Label", Status: "active"})
	suite.Require().NoError(err)
	_, err = suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: "Defunct Label", Status: "defunct"})
	suite.Require().NoError(err)

	resp, err := suite.labelService.ListLabels(map[string]interface{}{"status": "defunct"})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("Defunct Label", resp[0].Name)
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_FilterByCity() {
	city1 := "Seattle"
	city2 := "Portland"
	_, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: "Seattle Label", City: &city1})
	suite.Require().NoError(err)
	_, err = suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: "Portland Label", City: &city2})
	suite.Require().NoError(err)

	resp, err := suite.labelService.ListLabels(map[string]interface{}{"city": "Seattle"})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("Seattle Label", resp[0].Name)
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_FilterByState() {
	state1 := "WA"
	state2 := "OR"
	_, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: "WA Label", State: &state1})
	suite.Require().NoError(err)
	_, err = suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: "OR Label", State: &state2})
	suite.Require().NoError(err)

	resp, err := suite.labelService.ListLabels(map[string]interface{}{"state": "WA"})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("WA Label", resp[0].Name)
}

func (suite *LabelServiceIntegrationTestSuite) TestListLabels_ArtistAndReleaseCounts() {
	label := suite.createTestLabel("Counted Label")

	artist := suite.createTestArtistForLabel("Label Artist")
	suite.db.Exec("INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", artist.ID, label.ID)

	release := suite.createTestReleaseForLabel("Label Release")
	suite.db.Exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", release.ID, label.ID)

	resp, err := suite.labelService.ListLabels(map[string]interface{}{})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(1, resp[0].ArtistCount)
	suite.Equal(1, resp[0].ReleaseCount)
}

// =============================================================================
// Group 4: UpdateLabel
// =============================================================================

func (suite *LabelServiceIntegrationTestSuite) TestUpdateLabel_BasicFields() {
	created := suite.createTestLabel("Original Label")

	newName := "Updated Label"
	newCity := "Portland"
	resp, err := suite.labelService.UpdateLabel(created.ID, &contracts.UpdateLabelRequest{
		Name: &newName,
		City: &newCity,
	})

	suite.Require().NoError(err)
	suite.Equal("Updated Label", resp.Name)
	suite.Equal("Portland", *resp.City)
}

func (suite *LabelServiceIntegrationTestSuite) TestUpdateLabel_NameChangeRegeneratesSlug() {
	created := suite.createTestLabel("Old Label Name")
	oldSlug := created.Slug

	newName := "New Label Name"
	resp, err := suite.labelService.UpdateLabel(created.ID, &contracts.UpdateLabelRequest{
		Name: &newName,
	})

	suite.Require().NoError(err)
	suite.Equal("New Label Name", resp.Name)
	suite.NotEqual(oldSlug, resp.Slug)
	suite.Equal("new-label-name", resp.Slug)
}

func (suite *LabelServiceIntegrationTestSuite) TestUpdateLabel_NotFound() {
	newName := "Anything"
	resp, err := suite.labelService.UpdateLabel(99999, &contracts.UpdateLabelRequest{Name: &newName})

	suite.Require().Error(err)
	suite.Nil(resp)
	var labelErr *apperrors.LabelError
	suite.ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

func (suite *LabelServiceIntegrationTestSuite) TestUpdateLabel_NoChanges() {
	created := suite.createTestLabel("Stable Label")

	resp, err := suite.labelService.UpdateLabel(created.ID, &contracts.UpdateLabelRequest{})

	suite.Require().NoError(err)
	suite.Equal("Stable Label", resp.Name)
}

func (suite *LabelServiceIntegrationTestSuite) TestUpdateLabel_SocialFields() {
	created := suite.createTestLabel("Social Update Label")

	instagram := "newhandle"
	website := "https://newsite.com"
	resp, err := suite.labelService.UpdateLabel(created.ID, &contracts.UpdateLabelRequest{
		Instagram: &instagram,
		Website:   &website,
	})

	suite.Require().NoError(err)
	suite.Equal("newhandle", *resp.Social.Instagram)
	suite.Equal("https://newsite.com", *resp.Social.Website)
}

// TestUpdateLabel_EmptyStringClearsToNull verifies that PSY-523's
// utils.NilIfEmpty normalization is applied for every optional string
// column on the label: an explicit empty string from the caller (e.g. a
// curator clearing a stale Instagram handle) must land as SQL NULL, not
// the literal "". The table covers a non-empty seed value, the
// empty-string clear, and a whitespace-only value (preserved verbatim —
// trimming policy is the caller's responsibility, not this helper's).
func (suite *LabelServiceIntegrationTestSuite) TestUpdateLabel_EmptyStringClearsToNull() {
	type fieldCase struct {
		name      string
		setReq    func(req *contracts.UpdateLabelRequest, value string)
		readField func(resp *contracts.LabelDetailResponse) *string
	}

	cases := []fieldCase{
		{
			name: "city",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.City = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.City },
		},
		{
			name: "state",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.State = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.State },
		},
		{
			name: "country",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.Country = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Country },
		},
		{
			name: "description",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.Description = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Description },
		},
		{
			name: "image_url",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.ImageURL = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.ImageURL },
		},
		{
			name: "instagram",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.Instagram = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Social.Instagram },
		},
		{
			name: "facebook",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.Facebook = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Social.Facebook },
		},
		{
			name: "twitter",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.Twitter = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Social.Twitter },
		},
		{
			name: "youtube",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.YouTube = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Social.YouTube },
		},
		{
			name: "spotify",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.Spotify = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Social.Spotify },
		},
		{
			name: "soundcloud",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.SoundCloud = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Social.SoundCloud },
		},
		{
			name: "bandcamp",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.Bandcamp = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Social.Bandcamp },
		},
		{
			name: "website",
			setReq: func(req *contracts.UpdateLabelRequest, v string) {
				req.Website = &v
			},
			readField: func(r *contracts.LabelDetailResponse) *string { return r.Social.Website },
		},
	}

	for _, tc := range cases {
		suite.Run(tc.name, func() {
			label := suite.createTestLabel("Clear " + tc.name + " Label")

			// 1. Seed a non-empty value and confirm it persists.
			seedReq := &contracts.UpdateLabelRequest{}
			tc.setReq(seedReq, "seeded-value")
			seeded, err := suite.labelService.UpdateLabel(label.ID, seedReq)
			suite.Require().NoError(err)
			suite.Require().NotNil(tc.readField(seeded), "seed write should produce non-nil pointer")
			suite.Equal("seeded-value", *tc.readField(seeded))

			// 2. Submit an explicit empty string — column should become NULL.
			clearReq := &contracts.UpdateLabelRequest{}
			tc.setReq(clearReq, "")
			cleared, err := suite.labelService.UpdateLabel(label.ID, clearReq)
			suite.Require().NoError(err)
			suite.Nil(tc.readField(cleared), "empty-string write should normalize to NULL (nil pointer)")

			// 3. A whitespace-only value is preserved verbatim — caller
			//    decides trimming policy, this helper does not.
			wsReq := &contracts.UpdateLabelRequest{}
			tc.setReq(wsReq, "  ")
			ws, err := suite.labelService.UpdateLabel(label.ID, wsReq)
			suite.Require().NoError(err)
			suite.Require().NotNil(tc.readField(ws), "whitespace-only write should not normalize to NULL")
			suite.Equal("  ", *tc.readField(ws))
		})
	}
}

// =============================================================================
// Group 5: DeleteLabel
// =============================================================================

func (suite *LabelServiceIntegrationTestSuite) TestDeleteLabel_Success() {
	created := suite.createTestLabel("Delete Me Label")

	err := suite.labelService.DeleteLabel(created.ID)

	suite.Require().NoError(err)

	// Verify it's gone
	_, err = suite.labelService.GetLabel(created.ID)
	suite.Error(err)
}

func (suite *LabelServiceIntegrationTestSuite) TestDeleteLabel_NotFound() {
	err := suite.labelService.DeleteLabel(99999)

	suite.Require().Error(err)
	var labelErr *apperrors.LabelError
	suite.ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

func (suite *LabelServiceIntegrationTestSuite) TestDeleteLabel_CascadesJunctions() {
	created := suite.createTestLabel("Cascade Label")
	artist := suite.createTestArtistForLabel("Cascade Artist")
	release := suite.createTestReleaseForLabel("Cascade Release")

	suite.db.Exec("INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", artist.ID, created.ID)
	suite.db.Exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", release.ID, created.ID)

	err := suite.labelService.DeleteLabel(created.ID)
	suite.Require().NoError(err)

	// Verify artist_labels cleaned up
	var alCount int64
	suite.db.Table("artist_labels").Where("label_id = ?", created.ID).Count(&alCount)
	suite.Equal(int64(0), alCount)

	// Verify release_labels cleaned up
	var rlCount int64
	suite.db.Table("release_labels").Where("label_id = ?", created.ID).Count(&rlCount)
	suite.Equal(int64(0), rlCount)
}

// =============================================================================
// Group 6: GetLabelRoster
// =============================================================================

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRoster_Success() {
	label := suite.createTestLabel("Roster Label")
	artist1 := suite.createTestArtistForLabel("Artist Alpha")
	artist2 := suite.createTestArtistForLabel("Artist Beta")

	suite.db.Exec("INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", artist1.ID, label.ID)
	suite.db.Exec("INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", artist2.ID, label.ID)

	resp, err := suite.labelService.GetLabelRoster(label.ID)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 2)
	// Ordered by name ASC
	suite.Equal("Artist Alpha", resp[0].Name)
	suite.Equal("Artist Beta", resp[1].Name)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRoster_Empty() {
	label := suite.createTestLabel("Empty Roster Label")

	resp, err := suite.labelService.GetLabelRoster(label.ID)

	suite.Require().NoError(err)
	suite.Empty(resp)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRoster_LabelNotFound() {
	resp, err := suite.labelService.GetLabelRoster(99999)

	suite.Require().Error(err)
	suite.Nil(resp)
	var labelErr *apperrors.LabelError
	suite.ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

// =============================================================================
// Group 7: GetLabelCatalog
// =============================================================================

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_Success() {
	label := suite.createTestLabel("Catalog Label")
	release1 := suite.createTestReleaseForLabel("Release Alpha")
	release2 := suite.createTestReleaseForLabel("Release Beta")

	catNum := "CAT-001"
	suite.db.Exec("INSERT INTO release_labels (release_id, label_id, catalog_number) VALUES (?, ?, ?)", release1.ID, label.ID, catNum)
	suite.db.Exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", release2.ID, label.ID)

	resp, err := suite.labelService.GetLabelCatalog(label.ID)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 2)

	// Check catalog number is returned for the one that has it
	var withCatalog *contracts.LabelReleaseResponse
	for _, r := range resp {
		if r.CatalogNumber != nil {
			withCatalog = r
		}
	}
	suite.Require().NotNil(withCatalog)
	suite.Equal("CAT-001", *withCatalog.CatalogNumber)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_Empty() {
	label := suite.createTestLabel("Empty Catalog Label")

	resp, err := suite.labelService.GetLabelCatalog(label.ID)

	suite.Require().NoError(err)
	suite.Empty(resp)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_LabelNotFound() {
	resp, err := suite.labelService.GetLabelCatalog(99999)

	suite.Require().Error(err)
	suite.Nil(resp)
	var labelErr *apperrors.LabelError
	suite.ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

// =============================================================================
// Group 8: DetailResponse counts
// =============================================================================

func (suite *LabelServiceIntegrationTestSuite) TestGetLabel_WithCounts() {
	label := suite.createTestLabel("Counts Label")
	artist1 := suite.createTestArtistForLabel("Count Artist 1")
	artist2 := suite.createTestArtistForLabel("Count Artist 2")
	release1 := suite.createTestReleaseForLabel("Count Release 1")

	suite.db.Exec("INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", artist1.ID, label.ID)
	suite.db.Exec("INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", artist2.ID, label.ID)
	suite.db.Exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", release1.ID, label.ID)

	resp, err := suite.labelService.GetLabel(label.ID)

	suite.Require().NoError(err)
	suite.Equal(2, resp.ArtistCount)
	suite.Equal(1, resp.ReleaseCount)
}

// =============================================================================
// Group 9: AddReleaseToLabel — catalog_number write-once + explicit overwrite
// (PSY-1194)
// =============================================================================

// storedCatalogNumber reads the persisted catalog_number for a release↔label
// link straight from the join table (GORM maps a SQL NULL to a nil *string).
func (suite *LabelServiceIntegrationTestSuite) storedCatalogNumber(releaseID, labelID uint) *string {
	var rl catalogm.ReleaseLabel
	suite.Require().NoError(
		suite.db.Where("release_id = ? AND label_id = ?", releaseID, labelID).First(&rl).Error,
	)
	return rl.CatalogNumber
}

func (suite *LabelServiceIntegrationTestSuite) TestAddReleaseToLabel_SetsCatalogNumberOnFirstLink() {
	label := suite.createTestLabel("CN First Label")
	release := suite.createTestReleaseForLabel("CN First Release")

	cat := "CRE001"
	err := suite.labelService.AddReleaseToLabel(label.ID, release.ID, &cat, false, suite.createTestEditor())

	suite.Require().NoError(err)
	stored := suite.storedCatalogNumber(release.ID, label.ID)
	suite.Require().NotNil(stored)
	suite.Equal("CRE001", *stored)
}

func (suite *LabelServiceIntegrationTestSuite) TestAddReleaseToLabel_WriteOncePreservesExisting() {
	label := suite.createTestLabel("Write-Once Label")
	release := suite.createTestReleaseForLabel("Write-Once Release")

	first := "CRE001"
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, &first, false, suite.createTestEditor()))

	// Re-link with a different number but no overwrite → existing is preserved
	// (the default write-once behavior the discography backfill relies on).
	second := "CRE999"
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, &second, false, suite.createTestEditor()))

	stored := suite.storedCatalogNumber(release.ID, label.ID)
	suite.Require().NotNil(stored)
	suite.Equal("CRE001", *stored)
}

func (suite *LabelServiceIntegrationTestSuite) TestAddReleaseToLabel_OverwriteUpdatesExisting() {
	label := suite.createTestLabel("Overwrite Label")
	release := suite.createTestReleaseForLabel("Overwrite Release")

	first := "CRE001"
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, &first, false, suite.createTestEditor()))

	// Explicit opt-in correction path: overwrite the existing number.
	corrected := "CRE042"
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, &corrected, true, suite.createTestEditor()))

	stored := suite.storedCatalogNumber(release.ID, label.ID)
	suite.Require().NotNil(stored)
	suite.Equal("CRE042", *stored)
}

func (suite *LabelServiceIntegrationTestSuite) TestAddReleaseToLabel_OverwriteWithNilDoesNotClobber() {
	label := suite.createTestLabel("Overwrite Nil Label")
	release := suite.createTestReleaseForLabel("Overwrite Nil Release")

	first := "CRE001"
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, &first, false, suite.createTestEditor()))

	// overwrite=true with a nil number must NOT null out the existing number.
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, nil, true, suite.createTestEditor()))

	stored := suite.storedCatalogNumber(release.ID, label.ID)
	suite.Require().NotNil(stored)
	suite.Equal("CRE001", *stored)
}
