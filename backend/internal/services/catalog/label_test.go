package catalog

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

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
	_, _ = sqlDB.Exec("DELETE FROM venues")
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

	resp, _, err := suite.labelService.ListLabels(map[string]interface{}{}, contracts.LabelListPage{})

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

	resp, _, err := suite.labelService.ListLabels(map[string]interface{}{}, contracts.LabelListPage{})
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

	resp, _, err := suite.labelService.ListLabels(map[string]interface{}{}, contracts.LabelListPage{})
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

	resp, _, err := suite.labelService.ListLabels(map[string]interface{}{"status": "defunct"}, contracts.LabelListPage{})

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

	resp, _, err := suite.labelService.ListLabels(map[string]interface{}{"city": "Seattle"}, contracts.LabelListPage{})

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

	resp, _, err := suite.labelService.ListLabels(map[string]interface{}{"state": "WA"}, contracts.LabelListPage{})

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

	resp, _, err := suite.labelService.ListLabels(map[string]interface{}{}, contracts.LabelListPage{})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(1, resp[0].ArtistCount)
	suite.Equal(1, resp[0].ReleaseCount)
}

// Two labels share a name, so only the id tie-break keeps the page boundary
// between them stable.
func (suite *LabelServiceIntegrationTestSuite) TestListLabels_Pages() {
	for _, req := range []contracts.CreateLabelRequest{
		{Name: "Charlie"}, {Name: "Same Name"}, {Name: "Same Name"}, {Name: "Alpha"},
		{Name: "Bravo", Status: "defunct"},
	} {
		_, err := suite.labelService.CreateLabel(&req)
		suite.Require().NoError(err)
	}
	ids := func(filters map[string]interface{}, limit, offset int) ([]uint, int64) {
		rows, total, err := suite.labelService.ListLabels(filters, contracts.LabelListPage{Limit: limit, Offset: offset})
		suite.Require().NoError(err)
		out := make([]uint, len(rows))
		for i, row := range rows {
			out[i] = row.ID
		}
		return out, total
	}

	none := map[string]interface{}{}
	all, total := ids(none, 0, 0)
	suite.Require().Len(all, 5)
	suite.EqualValues(5, total)
	suite.Less(all[3], all[4], "equal names order by id")

	paged := []uint{}
	for offset := 0; offset < 6; offset += 2 {
		page, total := ids(none, 2, offset)
		suite.EqualValues(5, total)
		paged = append(paged, page...)
	}
	suite.Equal(all, paged)

	past, total := ids(none, 2, 50)
	suite.Empty(past)
	suite.EqualValues(5, total, "a page past the end still reports the total")

	filtered, total := ids(map[string]interface{}{"status": "active"}, 3, 0)
	suite.Len(filtered, 3)
	suite.EqualValues(4, total, "the total counts the filtered set")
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

// The day on which the back catalogue was checked is ours: the answer to the update
// has it, no other read of the label does, and the page's date does not move.
func (suite *LabelServiceIntegrationTestSuite) TestUpdateLabel_BackCatalogueCheckedOn() {
	created := suite.createTestLabel("Checked Label")
	set := func(req contracts.UpdateLabelRequest) *string {
		resp, err := suite.labelService.UpdateLabel(created.ID, &req)
		suite.Require().NoError(err)
		return resp.BackCatalogueCheckedOn
	}
	before, err := suite.labelService.GetLabel(created.ID)
	suite.Require().NoError(err)
	day, none, city := "2026-12-31", "", "Omaha"
	suite.Nil(set(contracts.UpdateLabelRequest{}))
	suite.Equal(&day, set(contracts.UpdateLabelRequest{BackCatalogueCheckedOn: &day}))
	after, err := suite.labelService.GetLabel(created.ID)
	suite.Require().NoError(err)
	suite.Equal(before, after)
	bySlug, err := suite.labelService.GetLabelBySlug(created.Slug)
	suite.Require().NoError(err)
	suite.Nil(bySlug.BackCatalogueCheckedOn)

	suite.Equal(&day, set(contracts.UpdateLabelRequest{City: &city}), "another edit leaves it")
	edited, err := suite.labelService.GetLabel(created.ID)
	suite.Require().NoError(err)
	suite.True(edited.UpdatedAt.After(before.UpdatedAt), "and moves the date of the page")
	suite.Nil(set(contracts.UpdateLabelRequest{BackCatalogueCheckedOn: &none}))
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
	suite.NotNil(resp, "an empty roster serializes as [] rather than null")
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

	resp, _, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{})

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

	resp, total, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{})

	suite.Require().NoError(err)
	suite.NotNil(resp, "an empty catalog is [], not null")
	suite.Empty(resp)
	suite.Equal(int64(0), total)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_LabelNotFound() {
	resp, _, err := suite.labelService.GetLabelCatalog(99999, contracts.LabelCatalogPage{})

	suite.Require().Error(err)
	suite.Nil(resp)
	var labelErr *apperrors.LabelError
	suite.ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

// catalogRelease inserts a release with the given date and year and puts it on
// the label, so catalog tests state each row's sort inputs in one line.
func (suite *LabelServiceIntegrationTestSuite) catalogRelease(labelID uint, title string, date *string, year *int) *catalogm.Release {
	return suite.catalogReleaseWithSlug(labelID, title, title, date, year)
}

func (suite *LabelServiceIntegrationTestSuite) catalogReleaseWithSlug(labelID uint, title, slug string, date *string, year *int) *catalogm.Release {
	release := &catalogm.Release{Title: title, Slug: &slug}
	suite.Require().NoError(suite.db.Create(release).Error)
	suite.Require().NoError(suite.db.Model(release).Updates(map[string]interface{}{
		"release_date": date,
		"release_year": year,
	}).Error)
	suite.Require().NoError(suite.db.Exec(
		"INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", release.ID, labelID,
	).Error)
	return release
}

func (suite *LabelServiceIntegrationTestSuite) creditArtist(releaseID uint, name string, role catalogm.ArtistReleaseRole, position int) *catalogm.Artist {
	artist := suite.createTestArtistForLabel(name)
	suite.creditExistingArtist(releaseID, artist.ID, role, position)
	return artist
}

func (suite *LabelServiceIntegrationTestSuite) creditExistingArtist(releaseID, artistID uint, role catalogm.ArtistReleaseRole, position int) {
	suite.Require().NoError(suite.db.Create(&catalogm.ArtistRelease{
		ArtistID: artistID, ReleaseID: releaseID, Role: role, Position: position,
	}).Error)
}

func catalogTitles(releases []*contracts.LabelReleaseResponse) []string {
	titles := make([]string, len(releases))
	for i, r := range releases {
		titles[i] = r.Title
	}
	return titles
}

func creditedNames(artists []contracts.ReleaseListArtist) []string {
	names := make([]string, len(artists))
	for i, a := range artists {
		names[i] = a.Name
	}
	return names
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_NewestFirstYearOnlyWithinItsYearUndatedLast() {
	label := suite.createTestLabel("Order Label")
	day := func(s string) *string { return &s }
	year := func(y int) *int { return &y }

	// Inserted out of order so the result cannot be insertion order.
	suite.catalogRelease(label.ID, "Undated B", nil, nil)
	suite.catalogRelease(label.ID, "Dated 2010", day("2010-05-01"), year(2010))
	suite.catalogRelease(label.ID, "Year only 2024", nil, year(2024))
	suite.catalogRelease(label.ID, "Zero year", nil, year(0))
	suite.catalogRelease(label.ID, "Year past make_date", nil, year(6000000))
	suite.catalogRelease(label.ID, "Dated 2024 February", day("2024-02-10"), year(2024))
	suite.catalogRelease(label.ID, "Undated A", nil, nil)
	suite.catalogRelease(label.ID, "Year only 2023", nil, year(2023))
	suite.catalogRelease(label.ID, "Dated 2024 June", day("2024-06-01"), year(2024))
	suite.catalogRelease(label.ID, "Date without year", day("2022-03-03"), nil)

	resp, total, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{})

	suite.Require().NoError(err)
	suite.Equal(int64(10), total)
	suite.Equal([]string{
		"Dated 2024 June",
		"Dated 2024 February",
		"Year only 2024",
		"Year only 2023",
		"Date without year",
		"Dated 2010",
		"Undated A",
		"Undated B",
		"Year past make_date",
		"Zero year",
	}, catalogTitles(resp), "a year make_date cannot represent sorts as undated instead of failing the read")

	suite.Require().NotNil(resp[0].ReleaseDate)
	suite.Equal("2024-06-01", *resp[0].ReleaseDate, "release_date is a bare day")
	suite.Nil(resp[2].ReleaseDate, "a year-only release has no date")
	suite.Require().NotNil(resp[2].ReleaseYear)
	suite.Equal(2024, *resp[2].ReleaseYear)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_SameDayOrdersByTitleThenID() {
	label := suite.createTestLabel("Tie Label")
	jan1 := "2024-01-01"
	y2024 := 2024

	// A year-only 2024 release shares January 1 with a release dated that day.
	suite.catalogRelease(label.ID, "Beta", nil, &y2024)
	suite.catalogRelease(label.ID, "Alpha", &jan1, &y2024)
	first := suite.catalogReleaseWithSlug(label.ID, "Same", "same-1", nil, &y2024)
	second := suite.catalogReleaseWithSlug(label.ID, "Same", "same-2", nil, &y2024)

	resp, _, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{})

	suite.Require().NoError(err)
	suite.Equal([]string{"Alpha", "Beta", "Same", "Same"}, catalogTitles(resp))
	suite.Equal(first.ID, resp[2].ID)
	suite.Equal(second.ID, resp[3].ID)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_PagingAndTotal() {
	label := suite.createTestLabel("Paging Label")
	for y := 2020; y >= 2016; y-- {
		year := y
		suite.catalogRelease(label.ID, fmt.Sprintf("Release %d", y), nil, &year)
	}

	full, fullTotal, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{})
	suite.Require().NoError(err)
	suite.Equal(int64(5), fullTotal)

	var paged []string
	for _, offset := range []int{0, 2, 4} {
		page, total, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{Limit: 2, Offset: offset})
		suite.Require().NoError(err)
		suite.Equal(int64(5), total, "total counts the whole catalog on every page")
		paged = append(paged, catalogTitles(page)...)
	}
	suite.Equal(catalogTitles(full), paged, "pages join into the full list with no gap or overlap")
	suite.Equal([]string{"Release 2020", "Release 2019", "Release 2018", "Release 2017", "Release 2016"}, paged)

	rest, _, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{Offset: 3})
	suite.Require().NoError(err)
	suite.Equal([]string{"Release 2017", "Release 2016"}, catalogTitles(rest), "offset without limit returns every release from offset on")

	past, total, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{Limit: 2, Offset: 10})
	suite.Require().NoError(err)
	suite.Empty(past)
	suite.NotNil(past)
	suite.Equal(int64(5), total)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_NoLimitReturnsWholeCatalogWithExistingFields() {
	label := suite.createTestLabel("Whole Catalog Label")
	const size = 120 // above the paged maximum of 100
	for i := 0; i < size; i++ {
		year := 1900 + i
		suite.catalogRelease(label.ID, fmt.Sprintf("Release %03d", i), nil, &year)
	}
	cover := "https://example.com/cover.jpg"
	catNum := "WHOLE-001"
	newest := suite.catalogRelease(label.ID, "Newest", nil, nil)
	newestYear := 2100
	suite.Require().NoError(suite.db.Model(newest).Updates(map[string]interface{}{
		"release_year":  newestYear,
		"release_type":  string(catalogm.ReleaseTypeEP),
		"cover_art_url": cover,
	}).Error)
	suite.Require().NoError(suite.db.Exec(
		"UPDATE release_labels SET catalog_number = ? WHERE release_id = ?", catNum, newest.ID,
	).Error)

	resp, total, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{})

	suite.Require().NoError(err)
	suite.Equal(int64(size+1), total)
	suite.Len(resp, size+1, "no limit returns every release")
	got := resp[0]
	suite.Equal(newest.ID, got.ID)
	suite.Equal("Newest", got.Title)
	suite.Equal("Newest", got.Slug)
	suite.Equal("ep", got.ReleaseType)
	suite.Require().NotNil(got.ReleaseYear)
	suite.Equal(newestYear, *got.ReleaseYear)
	suite.Require().NotNil(got.CoverArtURL)
	suite.Equal(cover, *got.CoverArtURL)
	suite.Require().NotNil(got.CatalogNumber)
	suite.Equal(catNum, *got.CatalogNumber)
	suite.NotNil(got.Artists)
	suite.Empty(got.Artists)
	wantTitles := []string{"Newest"}
	for i := size - 1; i >= 0; i-- {
		wantTitles = append(wantTitles, fmt.Sprintf("Release %03d", i))
	}
	suite.Equal(wantTitles, catalogTitles(resp), "the whole catalog comes back newest first")
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_CreditedArtists() {
	label := suite.createTestLabel("Credits Label")

	split := suite.catalogRelease(label.ID, "Split", nil, nil)
	suite.creditArtist(split.ID, "Second Main", catalogm.ArtistReleaseRoleMain, 1)
	suite.creditArtist(split.ID, "Guest", catalogm.ArtistReleaseRoleFeatured, 2)
	first := suite.creditArtist(split.ID, "First Main", catalogm.ArtistReleaseRoleMain, 0)
	// A main credit is unique per artist, so a second role does not repeat it.
	suite.creditExistingArtist(split.ID, first.ID, catalogm.ArtistReleaseRoleProducer, 3)
	suite.creditArtist(split.ID, "   ", catalogm.ArtistReleaseRoleMain, 4)

	noMain := suite.catalogRelease(label.ID, "No Main", nil, nil)
	suite.creditArtist(noMain.ID, "Later Producer", catalogm.ArtistReleaseRoleProducer, 1)
	suite.creditArtist(noMain.ID, "Earliest Featured", catalogm.ArtistReleaseRoleFeatured, 0)

	blankFirst := suite.catalogRelease(label.ID, "Blank First", nil, nil)
	suite.creditArtist(blankFirst.ID, " ", catalogm.ArtistReleaseRoleMain, 0)
	suite.creditArtist(blankFirst.ID, "Named Featured", catalogm.ArtistReleaseRoleFeatured, 1)

	tied := suite.catalogRelease(label.ID, "Tied", nil, nil)
	tiedLowID := suite.createTestArtistForLabel("Tied Zed")
	tiedHighID := suite.createTestArtistForLabel("Tied Abe")
	// The higher id is credited first, so the result cannot be insertion order.
	suite.creditExistingArtist(tied.ID, tiedHighID.ID, catalogm.ArtistReleaseRoleMain, 0)
	suite.creditExistingArtist(tied.ID, tiedLowID.ID, catalogm.ArtistReleaseRoleMain, 0)

	suite.catalogRelease(label.ID, "Uncredited", nil, nil)

	firstSlug := "first-main"
	suite.Require().NoError(suite.db.Model(first).Update("slug", firstSlug).Error)

	resp, _, err := suite.labelService.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{})
	suite.Require().NoError(err)
	byTitle := map[string]*contracts.LabelReleaseResponse{}
	for _, r := range resp {
		byTitle[r.Title] = r
	}

	suite.Equal([]string{"First Main", "Second Main"}, creditedNames(byTitle["Split"].Artists),
		"main credits only, in position order, blank names skipped")
	suite.Equal(first.ID, byTitle["Split"].Artists[0].ID)
	suite.Equal(firstSlug, byTitle["Split"].Artists[0].Slug)
	suite.Equal("", byTitle["Split"].Artists[1].Slug, "an artist with no slug reads as an empty string")
	suite.Equal([]uint{tiedLowID.ID, tiedHighID.ID}, []uint{byTitle["Tied"].Artists[0].ID, byTitle["Tied"].Artists[1].ID},
		"credits tied on position break by artist id")
	suite.Equal([]string{"Earliest Featured"}, creditedNames(byTitle["No Main"].Artists),
		"no main credit falls back to the first credited artist")
	suite.Equal([]string{"Named Featured"}, creditedNames(byTitle["Blank First"].Artists),
		"a blank main credit is skipped and the first named credit is used")
	suite.NotNil(byTitle["Uncredited"].Artists)
	suite.Empty(byTitle["Uncredited"].Artists)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_CatalogNumberIsThisLabels() {
	ours := suite.createTestLabel("Our Label")
	theirs := suite.createTestLabel("Their Label")
	release := suite.createTestReleaseForLabel("Licensed Record")
	suite.Require().NoError(suite.db.Exec(
		"INSERT INTO release_labels (release_id, label_id, catalog_number) VALUES (?, ?, 'OUR-7'), (?, ?, 'THEIR-9')",
		release.ID, ours.ID, release.ID, theirs.ID,
	).Error)

	oursResp, _, err := suite.labelService.GetLabelCatalog(ours.ID, contracts.LabelCatalogPage{})
	suite.Require().NoError(err)
	suite.Require().Len(oursResp, 1)
	suite.Require().NotNil(oursResp[0].CatalogNumber)
	suite.Equal("OUR-7", *oursResp[0].CatalogNumber)

	theirsResp, _, err := suite.labelService.GetLabelCatalog(theirs.ID, contracts.LabelCatalogPage{})
	suite.Require().NoError(err)
	suite.Require().Len(theirsResp, 1)
	suite.Require().NotNil(theirsResp[0].CatalogNumber)
	suite.Equal("THEIR-9", *theirsResp[0].CatalogNumber)
}

// statementCounter counts the SQL statements a gorm session runs.
type statementCounter struct {
	gormlogger.Interface
	count int
}

func (c *statementCounter) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	c.count++
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelCatalog_StatementCountDoesNotGrowWithRows() {
	countFor := func(name string, releases int) int {
		label := suite.createTestLabel(name)
		for i := 0; i < releases; i++ {
			release := suite.catalogRelease(label.ID, fmt.Sprintf("%s %d", name, i), nil, nil)
			suite.creditArtist(release.ID, fmt.Sprintf("%s artist %d", name, i), catalogm.ArtistReleaseRoleMain, 0)
		}
		counter := &statementCounter{Interface: gormlogger.Discard}
		service := &LabelService{db: suite.db.Session(&gorm.Session{Logger: counter})}
		resp, _, err := service.GetLabelCatalog(label.ID, contracts.LabelCatalogPage{})
		suite.Require().NoError(err)
		suite.Require().Len(resp, releases)
		return counter.count
	}

	small := countFor("Small", 2)
	large := countFor("Large", 25)
	suite.Positive(small, "the counter sees the read's statements")
	suite.Equal(small, large, "statements per read must not depend on the number of rows")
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
