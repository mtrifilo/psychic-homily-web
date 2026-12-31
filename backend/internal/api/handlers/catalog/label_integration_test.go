package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

type LabelHandlerIntegrationSuite struct {
	suite.Suite
	deps    *testhelpers.IntegrationDeps
	handler *LabelHandler
}

func (s *LabelHandlerIntegrationSuite) SetupSuite() {
	s.deps = testhelpers.SetupIntegrationDeps(s.T())
	s.handler = NewLabelHandler(s.deps.LabelService, s.deps.AuditLogService, nil)
}

func (s *LabelHandlerIntegrationSuite) TearDownTest() {
	testhelpers.CleanupTables(s.deps.DB)
}

func (s *LabelHandlerIntegrationSuite) TearDownSuite() {
	s.deps.TestDB.Cleanup()
}

func TestLabelHandlerIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(LabelHandlerIntegrationSuite))
}

// --- Helpers ---

func (s *LabelHandlerIntegrationSuite) createLabelViaService(name string) *contracts.LabelDetailResponse {
	resp, err := s.deps.LabelService.CreateLabel(&contracts.CreateLabelRequest{Name: name})
	s.Require().NoError(err)
	return resp
}

func (s *LabelHandlerIntegrationSuite) createArtistForLabel(name string) *catalogm.Artist {
	artist := &catalogm.Artist{Name: name}
	s.deps.DB.Create(artist)
	return artist
}

func (s *LabelHandlerIntegrationSuite) createReleaseForLabel(title string) *catalogm.Release {
	slug := title
	release := &catalogm.Release{Title: title, Slug: &slug}
	s.deps.DB.Create(release)
	return release
}

// --- ListLabelsHandler ---

func (s *LabelHandlerIntegrationSuite) TestListLabels_Empty() {
	req := &ListLabelsRequest{}
	resp, err := s.handler.ListLabelsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
}

func (s *LabelHandlerIntegrationSuite) TestListLabels_FilterByStatus() {
	_, err := s.deps.LabelService.CreateLabel(&contracts.CreateLabelRequest{Name: "Active Label", Status: "active"})
	s.Require().NoError(err)
	_, err = s.deps.LabelService.CreateLabel(&contracts.CreateLabelRequest{Name: "Defunct Label", Status: "defunct"})
	s.Require().NoError(err)

	req := &ListLabelsRequest{Status: "defunct"}
	resp, err := s.handler.ListLabelsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
	s.Equal("Defunct Label", resp.Body.Labels[0].Name)
}

// No limit is the whole list, which the ph CLI and the filter menus read.
func (s *LabelHandlerIntegrationSuite) TestListLabels_LimitIsOptional() {
	for _, name := range []string{"Label A", "Label B", "Label C"} {
		s.createLabelViaService(name)
	}

	whole, err := s.handler.ListLabelsHandler(s.deps.Ctx, &ListLabelsRequest{})
	s.Require().NoError(err)
	s.Equal(3, whole.Body.Count)
	s.EqualValues(3, whole.Body.Total)

	page, err := s.handler.ListLabelsHandler(s.deps.Ctx, &ListLabelsRequest{Limit: 2, Offset: 2})
	s.Require().NoError(err)
	s.Require().Len(page.Body.Labels, 1)
	s.Equal("Label C", page.Body.Labels[0].Name)
	s.Equal(1, page.Body.Count)
	s.EqualValues(3, page.Body.Total)
}

// --- GetLabelHandler ---

func (s *LabelHandlerIntegrationSuite) TestGetLabel_ByID() {
	label := s.createLabelViaService("Test Label")

	req := &GetLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	resp, err := s.handler.GetLabelHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Test Label", resp.Body.Name)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabel_BySlug() {
	s.createLabelViaService("Slug Label")

	req := &GetLabelRequest{LabelID: "slug-label"}
	resp, err := s.handler.GetLabelHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Slug Label", resp.Body.Name)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabel_NotFound() {
	req := &GetLabelRequest{LabelID: "99999"}
	_, err := s.handler.GetLabelHandler(s.deps.Ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- CreateLabelHandler ---

func (s *LabelHandlerIntegrationSuite) TestCreateLabel_AdminSuccess() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)

	year := 1988
	req := &CreateLabelRequest{}
	req.Body.Name = "New Label"
	req.Body.FoundedYear = &year
	req.Body.Status = "active"

	resp, err := s.handler.CreateLabelHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("New Label", resp.Body.Name)
	s.Equal(1988, *resp.Body.FoundedYear)
	s.Equal("active", resp.Body.Status)
}

func (s *LabelHandlerIntegrationSuite) TestCreateLabel_EmptyName() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)

	req := &CreateLabelRequest{}
	req.Body.Name = ""

	_, err := s.handler.CreateLabelHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 422)
}

// --- UpdateLabelHandler ---

func (s *LabelHandlerIntegrationSuite) TestUpdateLabel_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	label := s.createLabelViaService("Original Label")

	ctx := testhelpers.CtxWithUser(admin)
	newName := "Updated Label"
	req := &UpdateLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	req.Body.Name = &newName

	resp, err := s.handler.UpdateLabelHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Updated Label", resp.Body.Name)
}

func (s *LabelHandlerIntegrationSuite) TestUpdateLabel_BySlug() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	s.createLabelViaService("Slug Update Label")

	ctx := testhelpers.CtxWithUser(admin)
	newStatus := "inactive"
	req := &UpdateLabelRequest{LabelID: "slug-update-label"}
	req.Body.Status = &newStatus

	resp, err := s.handler.UpdateLabelHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("inactive", resp.Body.Status)
}

func (s *LabelHandlerIntegrationSuite) TestUpdateLabel_BackCatalogueCheckedOn() {
	ctx := testhelpers.CtxWithUser(testhelpers.CreateAdminUser(s.deps.DB))
	label := s.createLabelViaService("Checked Label")
	put := func(day string) (*UpdateLabelResponse, error) {
		req := &UpdateLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
		req.Body.BackCatalogueCheckedOn = &day
		return s.handler.UpdateLabelHandler(ctx, req)
	}
	today := time.Now().UTC()
	for _, bad := range []string{today.AddDate(0, 0, 1).Format(time.DateOnly), "2026-02-30", "2026-12", "yesterday", "0000-01-01", "2026-12-01T00:00:00Z"} {
		_, err := put(bad)
		testhelpers.AssertHumaError(s.T(), err, 422)
	}
	day := today.Format(time.DateOnly)
	resp, err := put(day)
	s.Require().NoError(err)
	s.Equal(&day, resp.Body.BackCatalogueCheckedOn)

	public, err := s.handler.GetLabelHandler(context.Background(), &GetLabelRequest{LabelID: "checked-label"})
	s.Require().NoError(err)
	raw, err := json.Marshal(public.Body)
	s.Require().NoError(err)
	s.NotContains(string(raw), "back_catalogue")

	resp, err = put("")
	s.Require().NoError(err)
	s.Nil(resp.Body.BackCatalogueCheckedOn)
}

func (s *LabelHandlerIntegrationSuite) TestUpdateLabel_NotFound() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)
	newName := "New Name"
	req := &UpdateLabelRequest{LabelID: "99999"}
	req.Body.Name = &newName

	_, err := s.handler.UpdateLabelHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- DeleteLabelHandler ---

func (s *LabelHandlerIntegrationSuite) TestDeleteLabel_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	label := s.createLabelViaService("Deletable Label")

	ctx := testhelpers.CtxWithUser(admin)
	req := &DeleteLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	_, err := s.handler.DeleteLabelHandler(ctx, req)
	s.NoError(err)

	// Verify label is gone
	getReq := &GetLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	_, err = s.handler.GetLabelHandler(s.deps.Ctx, getReq)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

func (s *LabelHandlerIntegrationSuite) TestDeleteLabel_NotFound() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)
	req := &DeleteLabelRequest{LabelID: "99999"}

	_, err := s.handler.DeleteLabelHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- GetLabelRosterHandler ---

func (s *LabelHandlerIntegrationSuite) TestGetLabelRoster_Success() {
	label := s.createLabelViaService("Roster Label")
	artist := s.createArtistForLabel("Roster Artist")
	s.deps.DB.Exec("INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", artist.ID, label.ID)

	req := &GetLabelRosterRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	resp, err := s.handler.GetLabelRosterHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
	s.Equal("Roster Artist", resp.Body.Artists[0].Name)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabelRoster_BySlug() {
	label := s.createLabelViaService("Slug Roster Label")
	artist := s.createArtistForLabel("Slug Roster Artist")
	s.deps.DB.Exec("INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", artist.ID, label.ID)

	req := &GetLabelRosterRequest{LabelID: "slug-roster-label"}
	resp, err := s.handler.GetLabelRosterHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabelRoster_Empty() {
	label := s.createLabelViaService("Empty Roster")

	req := &GetLabelRosterRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	resp, err := s.handler.GetLabelRosterHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabelRoster_PlayerArtistFromTheWholeRoster() {
	label := s.createLabelViaService("Player Roster Label")
	// Ahead of the player by name, so a page of one holds no embed: the pick
	// must come from the whole roster, not the page.
	first := s.createArtistForLabel("Aaron Plain")
	player := s.createArtistForLabel("Zed Player")
	for _, artist := range []uint{first.ID, player.ID} {
		s.Require().NoError(s.deps.DB.Exec(
			"INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", artist, label.ID).Error)
	}
	s.Require().NoError(s.deps.DB.Exec(
		"UPDATE artists SET bandcamp_embed_url = ? WHERE id = ?", "https://zed.bandcamp.com/album/x", player.ID).Error)

	req := &GetLabelRosterRequest{LabelID: fmt.Sprintf("%d", label.ID), Limit: 1}
	resp, err := s.handler.GetLabelRosterHandler(s.deps.Ctx, req)
	s.Require().NoError(err)
	s.Require().Len(resp.Body.Artists, 1)
	s.Equal("Aaron Plain", resp.Body.Artists[0].Name)
	s.Require().NotNil(resp.Body.PlayerArtist)
	s.Equal(player.ID, resp.Body.PlayerArtist.ID)
	s.Equal("https://zed.bandcamp.com/album/x", resp.Body.PlayerArtist.BandcampEmbedURL)
	s.Nil(resp.Body.PlayerArtist.NextShow)

	later := &GetLabelRosterRequest{LabelID: fmt.Sprintf("%d", label.ID), Limit: 1, Offset: 1}
	resp, err = s.handler.GetLabelRosterHandler(s.deps.Ctx, later)
	s.Require().NoError(err)
	s.Nil(resp.Body.PlayerArtist, "a later page carries no pick")
}

func (s *LabelHandlerIntegrationSuite) TestGetLabelRoster_LabelNotFound() {
	req := &GetLabelRosterRequest{LabelID: "99999"}
	_, err := s.handler.GetLabelRosterHandler(s.deps.Ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)

	paged := &GetLabelRosterRequest{LabelID: "99999", Limit: 10}
	_, err = s.handler.GetLabelRosterHandler(s.deps.Ctx, paged)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabelRoster_PagedCountAndTotal() {
	label := s.createLabelViaService("Paged Roster Label")
	for _, name := range []string{"Paged A", "Paged B", "Paged C"} {
		artist := s.createArtistForLabel(name)
		s.Require().NoError(s.deps.DB.Exec(
			"INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')",
			artist.ID, label.ID).Error)
	}

	req := &GetLabelRosterRequest{LabelID: "paged-roster-label", Limit: 2, Offset: 2}
	resp, err := s.handler.GetLabelRosterHandler(s.deps.Ctx, req)
	s.Require().NoError(err)
	s.Equal(1, resp.Body.Count, "count is the rows in this response")
	s.Equal(int64(3), resp.Body.Total, "total is the whole roster")
	s.Require().Len(resp.Body.Artists, 1)
	s.Equal("Paged C", resp.Body.Artists[0].Name)

	whole, err := s.handler.GetLabelRosterHandler(s.deps.Ctx, &GetLabelRosterRequest{LabelID: "paged-roster-label"})
	s.Require().NoError(err)
	s.Equal(3, whole.Body.Count)
	s.Equal(int64(3), whole.Body.Total)
}

// --- GetLabelCatalogHandler ---

func (s *LabelHandlerIntegrationSuite) TestGetLabelCatalog_Success() {
	label := s.createLabelViaService("Catalog Label")
	release := s.createReleaseForLabel("Catalog Release")
	s.deps.DB.Exec("INSERT INTO release_labels (release_id, label_id, catalog_number) VALUES (?, ?, 'CAT-001')", release.ID, label.ID)

	req := &GetLabelCatalogRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	resp, err := s.handler.GetLabelCatalogHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
	s.Equal(int64(1), resp.Body.Total)
	s.Equal("Catalog Release", resp.Body.Releases[0].Title)
	s.Equal("CAT-001", *resp.Body.Releases[0].CatalogNumber)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabelCatalog_BySlug() {
	label := s.createLabelViaService("Slug Catalog Label")
	release := s.createReleaseForLabel("Slug Catalog Release")
	s.deps.DB.Exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", release.ID, label.ID)

	req := &GetLabelCatalogRequest{LabelID: "slug-catalog-label"}
	resp, err := s.handler.GetLabelCatalogHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabelCatalog_Empty() {
	label := s.createLabelViaService("Empty Catalog")

	req := &GetLabelCatalogRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	resp, err := s.handler.GetLabelCatalogHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabelCatalog_LimitPagesAndTotalCountsAll() {
	label := s.createLabelViaService("Paged Catalog Label")
	artist := s.createArtistForLabel("Paged Artist")
	for i, date := range []string{"2021-03-01", "2023-09-15", "2022-01-20"} {
		release := s.createReleaseForLabel(fmt.Sprintf("Paged Release %d", i))
		s.Require().NoError(s.deps.DB.Exec("UPDATE releases SET release_date = ? WHERE id = ?", date, release.ID).Error)
		s.Require().NoError(s.deps.DB.Exec("INSERT INTO release_labels (release_id, label_id, catalog_number) VALUES (?, ?, ?)",
			release.ID, label.ID, fmt.Sprintf("PG-%d", i)).Error)
		s.Require().NoError(s.deps.DB.Exec("INSERT INTO artist_releases (artist_id, release_id, role, position) VALUES (?, ?, 'main', 0)",
			artist.ID, release.ID).Error)
	}

	req := &GetLabelCatalogRequest{LabelID: "paged-catalog-label", Limit: 2}
	resp, err := s.handler.GetLabelCatalogHandler(s.deps.Ctx, req)
	s.Require().NoError(err)
	s.Equal(2, resp.Body.Count)
	s.Equal(int64(3), resp.Body.Total)
	s.Require().Len(resp.Body.Releases, 2)
	newest := resp.Body.Releases[0]
	s.Equal("Paged Release 1", newest.Title)
	s.Require().NotNil(newest.ReleaseDate)
	s.Equal("2023-09-15", *newest.ReleaseDate)
	s.Require().NotNil(newest.CatalogNumber)
	s.Equal("PG-1", *newest.CatalogNumber)
	s.Require().Len(newest.Artists, 1)
	s.Equal("Paged Artist", newest.Artists[0].Name)
	s.Equal("Paged Release 2", resp.Body.Releases[1].Title)

	req.Offset = 2
	resp, err = s.handler.GetLabelCatalogHandler(s.deps.Ctx, req)
	s.Require().NoError(err)
	s.Equal(int64(3), resp.Body.Total)
	s.Require().Len(resp.Body.Releases, 1)
	s.Equal("Paged Release 0", resp.Body.Releases[0].Title)
}

func (s *LabelHandlerIntegrationSuite) TestGetLabelCatalog_LabelNotFound() {
	req := &GetLabelCatalogRequest{LabelID: "99999"}
	_, err := s.handler.GetLabelCatalogHandler(s.deps.Ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- AddArtistToLabelHandler ---

func (s *LabelHandlerIntegrationSuite) TestAddArtistToLabel_Success() {
	label := s.createLabelViaService("Link Label")
	artist := s.createArtistForLabel("Link Artist")
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddArtistToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	req.Body.ArtistID = artist.ID

	resp, err := s.handler.AddArtistToLabelHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.True(resp.Body.Success)

	// Verify the link was created via roster
	rosterReq := &GetLabelRosterRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	rosterResp, err := s.handler.GetLabelRosterHandler(s.deps.Ctx, rosterReq)
	s.NoError(err)
	s.Equal(1, rosterResp.Body.Count)
	s.Equal("Link Artist", rosterResp.Body.Artists[0].Name)

	// The roster row records the acting admin as an editor.
	var row catalogm.ArtistLabel
	s.Require().NoError(s.deps.DB.Where("artist_id = ? AND label_id = ?", artist.ID, label.ID).Take(&row).Error)
	s.Equal(catalogm.ConnectionFactSourceEditor, row.Source)
	s.Require().NotNil(row.AssertedByUserID)
	s.Equal(admin.ID, *row.AssertedByUserID)
}

func (s *LabelHandlerIntegrationSuite) TestAddArtistToLabel_Idempotent() {
	label := s.createLabelViaService("Idempotent Label")
	artist := s.createArtistForLabel("Idempotent Artist")
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddArtistToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	req.Body.ArtistID = artist.ID

	// First call
	resp, err := s.handler.AddArtistToLabelHandler(ctx, req)
	s.NoError(err)
	s.True(resp.Body.Success)

	// Second call should succeed without error (idempotent)
	resp2, err := s.handler.AddArtistToLabelHandler(ctx, req)
	s.NoError(err)
	s.True(resp2.Body.Success)

	// Verify only one link exists
	rosterReq := &GetLabelRosterRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	rosterResp, err := s.handler.GetLabelRosterHandler(s.deps.Ctx, rosterReq)
	s.NoError(err)
	s.Equal(1, rosterResp.Body.Count)
}

func (s *LabelHandlerIntegrationSuite) TestAddArtistToLabel_LabelNotFound() {
	artist := s.createArtistForLabel("Orphan Artist")
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddArtistToLabelRequest{LabelID: "99999"}
	req.Body.ArtistID = artist.ID

	_, err := s.handler.AddArtistToLabelHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

func (s *LabelHandlerIntegrationSuite) TestAddArtistToLabel_MissingArtistID() {
	label := s.createLabelViaService("No Artist Label")
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddArtistToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	// Body.ArtistID is 0 (zero value)

	_, err := s.handler.AddArtistToLabelHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 422)
}

// --- AddReleaseToLabelHandler ---

func (s *LabelHandlerIntegrationSuite) TestAddReleaseToLabel_Success() {
	label := s.createLabelViaService("Release Link Label")
	release := s.createReleaseForLabel("Release Link Release")
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddReleaseToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	req.Body.ReleaseID = release.ID

	resp, err := s.handler.AddReleaseToLabelHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.True(resp.Body.Success)

	// Verify the link was created via catalog
	catalogReq := &GetLabelCatalogRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	catalogResp, err := s.handler.GetLabelCatalogHandler(s.deps.Ctx, catalogReq)
	s.NoError(err)
	s.Equal(1, catalogResp.Body.Count)
	s.Equal("Release Link Release", catalogResp.Body.Releases[0].Title)

	// The album label carries one editor row naming the acting admin.
	var rows []catalogm.ReleaseLabelAssertion
	s.Require().NoError(s.deps.DB.Where("release_id = ? AND label_id = ?", release.ID, label.ID).Find(&rows).Error)
	s.Require().Len(rows, 1)
	s.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
	s.Require().NotNil(rows[0].AssertedByUserID)
	s.Equal(admin.ID, *rows[0].AssertedByUserID)
}

func (s *LabelHandlerIntegrationSuite) TestAddReleaseToLabel_WithCatalogNumber() {
	label := s.createLabelViaService("Catalog Number Label")
	release := s.createReleaseForLabel("Catalog Number Release")
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	ctx := testhelpers.CtxWithUser(admin)
	catalogNum := "CAT-042"
	req := &AddReleaseToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	req.Body.ReleaseID = release.ID
	req.Body.CatalogNumber = &catalogNum

	resp, err := s.handler.AddReleaseToLabelHandler(ctx, req)
	s.NoError(err)
	s.True(resp.Body.Success)

	// Verify the catalog number is set
	catalogReq := &GetLabelCatalogRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	catalogResp, err := s.handler.GetLabelCatalogHandler(s.deps.Ctx, catalogReq)
	s.NoError(err)
	s.Equal(1, catalogResp.Body.Count)
	s.NotNil(catalogResp.Body.Releases[0].CatalogNumber)
	s.Equal("CAT-042", *catalogResp.Body.Releases[0].CatalogNumber)
}

func (s *LabelHandlerIntegrationSuite) TestAddReleaseToLabel_OverwriteCatalogNumber() {
	label := s.createLabelViaService("Overwrite Catalog Label")
	release := s.createReleaseForLabel("Overwrite Catalog Release")
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)

	catalogReq := &GetLabelCatalogRequest{LabelID: fmt.Sprintf("%d", label.ID)}

	// First link sets the number (write-once).
	first := "CAT-A"
	link := &AddReleaseToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	link.Body.ReleaseID = release.ID
	link.Body.CatalogNumber = &first
	_, err := s.handler.AddReleaseToLabelHandler(ctx, link)
	s.NoError(err)

	// Re-link with a new number but WITHOUT overwrite → existing preserved.
	second := "CAT-B"
	noOverwrite := &AddReleaseToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	noOverwrite.Body.ReleaseID = release.ID
	noOverwrite.Body.CatalogNumber = &second
	_, err = s.handler.AddReleaseToLabelHandler(ctx, noOverwrite)
	s.NoError(err)

	catalogResp, err := s.handler.GetLabelCatalogHandler(s.deps.Ctx, catalogReq)
	s.NoError(err)
	s.Require().Equal(1, catalogResp.Body.Count)
	s.Require().NotNil(catalogResp.Body.Releases[0].CatalogNumber)
	s.Equal("CAT-A", *catalogResp.Body.Releases[0].CatalogNumber)

	// Re-link WITH overwrite → the body flag must reach the service and update.
	overwrite := &AddReleaseToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	overwrite.Body.ReleaseID = release.ID
	overwrite.Body.CatalogNumber = &second
	overwrite.Body.OverwriteCatalogNumber = true
	_, err = s.handler.AddReleaseToLabelHandler(ctx, overwrite)
	s.NoError(err)

	catalogResp, err = s.handler.GetLabelCatalogHandler(s.deps.Ctx, catalogReq)
	s.NoError(err)
	s.Require().Equal(1, catalogResp.Body.Count)
	s.Require().NotNil(catalogResp.Body.Releases[0].CatalogNumber)
	s.Equal("CAT-B", *catalogResp.Body.Releases[0].CatalogNumber)
}

func (s *LabelHandlerIntegrationSuite) TestAddReleaseToLabel_Idempotent() {
	label := s.createLabelViaService("Idempotent Release Label")
	release := s.createReleaseForLabel("Idempotent Release")
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddReleaseToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	req.Body.ReleaseID = release.ID

	// First call
	resp, err := s.handler.AddReleaseToLabelHandler(ctx, req)
	s.NoError(err)
	s.True(resp.Body.Success)

	// Second call should succeed (idempotent)
	resp2, err := s.handler.AddReleaseToLabelHandler(ctx, req)
	s.NoError(err)
	s.True(resp2.Body.Success)

	// Verify only one link exists
	catalogReq := &GetLabelCatalogRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	catalogResp, err := s.handler.GetLabelCatalogHandler(s.deps.Ctx, catalogReq)
	s.NoError(err)
	s.Equal(1, catalogResp.Body.Count)
}

func (s *LabelHandlerIntegrationSuite) TestAddReleaseToLabel_LabelNotFound() {
	release := s.createReleaseForLabel("Orphan Release")
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddReleaseToLabelRequest{LabelID: "99999"}
	req.Body.ReleaseID = release.ID

	_, err := s.handler.AddReleaseToLabelHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

func (s *LabelHandlerIntegrationSuite) TestAddReleaseToLabel_MissingReleaseID() {
	label := s.createLabelViaService("No Release Label")
	admin := testhelpers.CreateAdminUser(s.deps.DB)

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddReleaseToLabelRequest{LabelID: fmt.Sprintf("%d", label.ID)}
	// Body.ReleaseID is 0 (zero value)

	_, err := s.handler.AddReleaseToLabelHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 422)
}
