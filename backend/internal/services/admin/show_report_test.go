package admin

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type ShowReportServiceIntegrationTestSuite struct {
	suite.Suite
	testDB        *testutil.TestDatabase
	db            *gorm.DB
	reportService *ShowReportService
}

func (suite *ShowReportServiceIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB

	suite.reportService = &ShowReportService{db: suite.testDB.DB}
}

func (suite *ShowReportServiceIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

func (suite *ShowReportServiceIntegrationTestSuite) TearDownTest() {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	_, _ = sqlDB.Exec("DELETE FROM show_reports")
	_, _ = sqlDB.Exec("DELETE FROM show_artists")
	_, _ = sqlDB.Exec("DELETE FROM show_venues")
	_, _ = sqlDB.Exec("DELETE FROM shows")
	_, _ = sqlDB.Exec("DELETE FROM artists")
	_, _ = sqlDB.Exec("DELETE FROM venues")
	_, _ = sqlDB.Exec("DELETE FROM users")
}

func TestShowReportServiceIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(ShowReportServiceIntegrationTestSuite))
}

// =============================================================================
// HELPERS
// =============================================================================

func (suite *ShowReportServiceIntegrationTestSuite) createTestUser() *authm.User {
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

func (suite *ShowReportServiceIntegrationTestSuite) createApprovedShow(title string) *catalogm.Show {
	user := suite.createTestUser()
	show := &catalogm.Show{
		Title:       title,
		EventDate:   time.Now().UTC().AddDate(0, 0, 7),
		City:        stringPtr("Phoenix"),
		State:       stringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	err := suite.db.Create(show).Error
	suite.Require().NoError(err)
	return show
}

func (suite *ShowReportServiceIntegrationTestSuite) createPendingReport(userID, showID uint, reportType string) *communitym.ShowReport {
	report := &communitym.ShowReport{
		ShowID:     showID,
		ReportedBy: userID,
		ReportType: communitym.ShowReportType(reportType),
		Status:     communitym.ShowReportStatusPending,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	err := suite.db.Create(report).Error
	suite.Require().NoError(err)
	return report
}

// =============================================================================
// Group 1: CreateReport
// =============================================================================

func (suite *ShowReportServiceIntegrationTestSuite) TestCreateReport_Success() {
	show := suite.createApprovedShow("Reported Show")
	user := suite.createTestUser()

	resp, err := suite.reportService.CreateReport(user.ID, show.ID, "cancelled", stringPtr("Band announced cancellation"))

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal(show.ID, resp.ShowID)
	suite.Equal("cancelled", resp.ReportType)
	suite.Equal("pending", resp.Status)
	suite.Equal("Band announced cancellation", *resp.Details)
	suite.Require().NotNil(resp.Show)
	suite.Equal(show.Title, resp.Show.Title)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestCreateReport_AllReportTypes() {
	for _, reportType := range []string{"cancelled", "sold_out", "inaccurate"} {
		show := suite.createApprovedShow(fmt.Sprintf("Show for %s", reportType))
		user := suite.createTestUser()

		resp, err := suite.reportService.CreateReport(user.ID, show.ID, reportType, nil)

		suite.Require().NoError(err, "report type %s should succeed", reportType)
		suite.Equal(reportType, resp.ReportType)
	}
}

func (suite *ShowReportServiceIntegrationTestSuite) TestCreateReport_InvalidType_Fails() {
	show := suite.createApprovedShow("Invalid Type Show")
	user := suite.createTestUser()

	resp, err := suite.reportService.CreateReport(user.ID, show.ID, "bogus_type", nil)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "invalid report type")
	suite.Nil(resp)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestCreateReport_ShowNotFound() {
	user := suite.createTestUser()

	resp, err := suite.reportService.CreateReport(user.ID, 99999, "cancelled", nil)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "show not found")
	suite.Nil(resp)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestCreateReport_DuplicateReport_Fails() {
	show := suite.createApprovedShow("Dup Report Show")
	user := suite.createTestUser()

	_, err := suite.reportService.CreateReport(user.ID, show.ID, "cancelled", nil)
	suite.Require().NoError(err)

	// Same user, same show — should fail
	resp, err := suite.reportService.CreateReport(user.ID, show.ID, "sold_out", nil)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "already reported")
	suite.Nil(resp)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestCreateReport_DifferentUsers_OK() {
	show := suite.createApprovedShow("Multi Report Show")
	user1 := suite.createTestUser()
	user2 := suite.createTestUser()

	_, err := suite.reportService.CreateReport(user1.ID, show.ID, "cancelled", nil)
	suite.Require().NoError(err)

	resp, err := suite.reportService.CreateReport(user2.ID, show.ID, "cancelled", nil)

	suite.Require().NoError(err)
	suite.NotNil(resp)
}

// Whoever may see a show may report it, and for anyone else it does not exist:
// also when they reported it while it was public.
func (suite *ShowReportServiceIntegrationTestSuite) TestReport_FollowsShowVisibility() {
	stranger, reporter, admin := suite.createTestUser(), suite.createTestUser(), suite.createTestUser()
	suite.Require().NoError(suite.db.Model(admin).Update("is_admin", true).Error)
	_, missing := suite.reportService.CreateReport(stranger.ID, 99999, "cancelled", nil)
	suite.Require().Error(missing)

	for _, status := range []catalogm.ShowStatus{
		catalogm.ShowStatusPending, catalogm.ShowStatusPrivate, catalogm.ShowStatusRejected,
	} {
		show := suite.createApprovedShow(fmt.Sprintf("Report Show %s", status))
		first, err := suite.reportService.CreateReport(reporter.ID, show.ID, "cancelled", nil)
		suite.Require().NoError(err, status)
		suite.Require().NoError(suite.db.Model(show).Update("status", status).Error)

		for who, userID := range map[string]uint{"stranger": stranger.ID, "earlier reporter": reporter.ID} {
			resp, err := suite.reportService.CreateReport(userID, show.ID, "cancelled", nil)
			suite.Nil(resp, "%s, %s", status, who)
			suite.Equal(missing, err, "%s, %s", status, who)

			mine, err := suite.reportService.GetUserReportForShow(userID, show.ID)
			suite.NoError(err, "%s, %s", status, who)
			suite.Nil(mine, "%s, %s", status, who)
		}

		for who, userID := range map[string]uint{"submitter": *show.SubmittedBy, "admin": admin.ID} {
			resp, err := suite.reportService.CreateReport(userID, show.ID, "cancelled", nil)
			suite.Require().NoError(err, "%s, %s", status, who)
			suite.Equal(show.Title, resp.Show.Title)

			mine, err := suite.reportService.GetUserReportForShow(userID, show.ID)
			suite.Require().NoError(err, "%s, %s", status, who)
			suite.Require().NotNil(mine, "%s, %s", status, who)
			suite.Equal(resp.ID, mine.ID)
		}

		// The report was withheld, not removed.
		suite.Require().NoError(suite.db.Model(show).Update("status", catalogm.ShowStatusApproved).Error)
		mine, err := suite.reportService.GetUserReportForShow(reporter.ID, show.ID)
		suite.Require().NoError(err)
		suite.Require().NotNil(mine)
		suite.Equal(first.ID, mine.ID)
	}
}

// =============================================================================
// Group 2: GetUserReportForShow
// =============================================================================

func (suite *ShowReportServiceIntegrationTestSuite) TestGetUserReportForShow_Found() {
	show := suite.createApprovedShow("User Report Show")
	user := suite.createTestUser()

	created, err := suite.reportService.CreateReport(user.ID, show.ID, "sold_out", nil)
	suite.Require().NoError(err)

	resp, err := suite.reportService.GetUserReportForShow(user.ID, show.ID)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Equal(created.ID, resp.ID)
	suite.Equal("sold_out", resp.ReportType)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestGetUserReportForShow_LeavesOutAnOpenOrClosedReviewer() {
	show := suite.createApprovedShow("Reviewed Then Closed")
	user, admin := suite.createTestUser(), suite.createTestUser()
	report := suite.createPendingReport(user.ID, show.ID, "cancelled")
	_, err := suite.reportService.DismissReport(report.ID, admin.ID, nil)
	suite.Require().NoError(err)

	resp, err := suite.reportService.GetUserReportForShow(user.ID, show.ID)
	suite.Require().NoError(err)
	suite.Nil(resp.ReviewedBy)

	testutil.SoftDeleteAccount(suite.T(), suite.db, admin.ID)
	resp, err = suite.reportService.GetUserReportForShow(user.ID, show.ID)
	suite.Require().NoError(err)
	suite.Nil(resp.ReviewedBy)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestGetUserReportForShow_LeavesOutNotesAndReviewer() {
	user, admin := suite.createTestUser(), suite.createTestUser()
	notes := stringPtr("For the review queue")

	for status, review := range map[string]func(reportID, adminID uint, notes *string) (*contracts.ShowReportResponse, error){
		"dismissed": suite.reportService.DismissReport,
		"resolved":  suite.reportService.ResolveReport,
	} {
		show := suite.createApprovedShow("Reviewed " + status)
		report := suite.createPendingReport(user.ID, show.ID, "cancelled")
		reviewed, err := review(report.ID, admin.ID, notes)
		suite.Require().NoError(err, status)
		suite.Equal(notes, reviewed.AdminNotes, status)
		suite.Equal(&admin.ID, reviewed.ReviewedBy, status)

		mine, err := suite.reportService.GetUserReportForShow(user.ID, show.ID)
		suite.Require().NoError(err, status)
		suite.Require().NotNil(mine, status)
		suite.Equal(status, mine.Status)
		suite.NotNil(mine.ReviewedAt, status)
		suite.Nil(mine.AdminNotes, status)
		suite.Nil(mine.ReviewedBy, status)

		stored, err := suite.reportService.GetReportByID(report.ID)
		suite.Require().NoError(err, status)
		suite.Equal(notes, stored.AdminNotes, status)
		suite.Equal(&admin.ID, stored.ReviewedBy, status)
	}
}

func (suite *ShowReportServiceIntegrationTestSuite) TestGetUserReportForShow_NotFound() {
	show := suite.createApprovedShow("No Report Show")
	user := suite.createTestUser()

	resp, err := suite.reportService.GetUserReportForShow(user.ID, show.ID)

	suite.Require().NoError(err)
	suite.Nil(resp) // Returns nil, nil — not an error
}

// =============================================================================
// Group 3: GetPendingReports
// =============================================================================

func (suite *ShowReportServiceIntegrationTestSuite) TestGetPendingReports_Success() {
	show := suite.createApprovedShow("Pending Report Show")
	user1 := suite.createTestUser()
	user2 := suite.createTestUser()

	_, err := suite.reportService.CreateReport(user1.ID, show.ID, "cancelled", nil)
	suite.Require().NoError(err)

	show2 := suite.createApprovedShow("Another Show")
	_, err = suite.reportService.CreateReport(user2.ID, show2.ID, "sold_out", nil)
	suite.Require().NoError(err)

	resp, total, err := suite.reportService.GetPendingReports(10, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
	// Should include show info
	suite.NotNil(resp[0].Show)
	suite.NotNil(resp[1].Show)
}

// Reviewing a report is what writes its notes and reviewer, so the row is given
// both directly: the admin list carries whatever a listed report has.
func (suite *ShowReportServiceIntegrationTestSuite) TestGetPendingReports_KeepsNotesAndReviewer() {
	user, admin := suite.createTestUser(), suite.createTestUser()
	show := suite.createApprovedShow("Listed With Notes")
	report := suite.createPendingReport(user.ID, show.ID, "cancelled")
	notes := stringPtr("For the review queue")
	suite.Require().NoError(suite.db.Model(report).
		Updates(map[string]any{"admin_notes": notes, "reviewed_by": admin.ID}).Error)

	listed, _, err := suite.reportService.GetPendingReports(10, 0)
	suite.Require().NoError(err)
	suite.Require().Len(listed, 1)
	suite.Equal(notes, listed[0].AdminNotes)
	suite.Equal(&admin.ID, listed[0].ReviewedBy)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestGetPendingReports_ExcludesReviewed() {
	show := suite.createApprovedShow("Reviewed Report Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "cancelled")

	// Dismiss the report
	_, err := suite.reportService.DismissReport(report.ID, admin.ID, nil)
	suite.Require().NoError(err)

	// Create another pending one
	show2 := suite.createApprovedShow("Still Pending Show")
	user2 := suite.createTestUser()
	_, err = suite.reportService.CreateReport(user2.ID, show2.ID, "inaccurate", nil)
	suite.Require().NoError(err)

	resp, total, err := suite.reportService.GetPendingReports(10, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(resp, 1)
	suite.Equal("inaccurate", resp[0].ReportType)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestGetPendingReports_TiedRowsPageByID() {
	var want []uint
	for i := 0; i < 5; i++ {
		show := suite.createApprovedShow(fmt.Sprintf("Tied Show %d", i))
		report, err := suite.reportService.CreateReport(suite.createTestUser().ID, show.ID, "cancelled", nil)
		suite.Require().NoError(err)
		want = append([]uint{report.ID}, want...)
	}
	suite.Require().NoError(suite.db.Model(&communitym.ShowReport{}).Where("id IN ?", want).
		Update("created_at", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)).Error)

	var got []uint
	for offset := 0; offset < 6; offset += 2 {
		page, total, err := suite.reportService.GetPendingReports(2, offset)
		suite.Require().NoError(err)
		suite.Equal(int64(5), total)
		for _, r := range page {
			got = append(got, r.ID)
		}
	}
	suite.Equal(want, got)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestGetPendingReports_Pagination() {
	// Create 5 pending reports
	for i := 0; i < 5; i++ {
		show := suite.createApprovedShow(fmt.Sprintf("Paginated Show %d", i))
		user := suite.createTestUser()
		_, err := suite.reportService.CreateReport(user.ID, show.ID, "cancelled", nil)
		suite.Require().NoError(err)
	}

	// Page 1
	resp1, total, err := suite.reportService.GetPendingReports(2, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(5), total)
	suite.Len(resp1, 2)

	// Page 2
	resp2, _, err := suite.reportService.GetPendingReports(2, 2)
	suite.Require().NoError(err)
	suite.Len(resp2, 2)

	// Page 3
	resp3, _, err := suite.reportService.GetPendingReports(2, 4)
	suite.Require().NoError(err)
	suite.Len(resp3, 1)

	// No overlap
	suite.NotEqual(resp1[0].ID, resp2[0].ID)
}

// =============================================================================
// Group 4: DismissReport
// =============================================================================

func (suite *ShowReportServiceIntegrationTestSuite) TestDismissReport_Success() {
	show := suite.createApprovedShow("Dismiss Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "inaccurate")

	resp, err := suite.reportService.DismissReport(report.ID, admin.ID, stringPtr("Not a real issue"))

	suite.Require().NoError(err)
	suite.Equal("dismissed", resp.Status)
	suite.Equal("Not a real issue", *resp.AdminNotes)
	suite.Require().NotNil(resp.ReviewedBy)
	suite.Equal(admin.ID, *resp.ReviewedBy)
	suite.NotNil(resp.ReviewedAt)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestDismissReport_NotFound() {
	resp, err := suite.reportService.DismissReport(99999, 1, nil)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "report not found")
	suite.Nil(resp)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestDismissReport_AlreadyReviewed_Fails() {
	show := suite.createApprovedShow("Already Dismissed Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "cancelled")
	_, err := suite.reportService.DismissReport(report.ID, admin.ID, nil)
	suite.Require().NoError(err)

	// Try to dismiss again
	resp, err := suite.reportService.DismissReport(report.ID, admin.ID, nil)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "already been reviewed")
	suite.Nil(resp)
}

// =============================================================================
// Group 5: ResolveReport / ResolveReportWithFlag
// =============================================================================

func (suite *ShowReportServiceIntegrationTestSuite) TestResolveReport_Success() {
	show := suite.createApprovedShow("Resolve Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "inaccurate")

	resp, err := suite.reportService.ResolveReport(report.ID, admin.ID, stringPtr("Fixed the info"))

	suite.Require().NoError(err)
	suite.Equal("resolved", resp.Status)
	suite.Equal("Fixed the info", *resp.AdminNotes)
	suite.Require().NotNil(resp.ReviewedBy)
	suite.Equal(admin.ID, *resp.ReviewedBy)
	suite.NotNil(resp.ReviewedAt)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestResolveReport_NotFound() {
	resp, err := suite.reportService.ResolveReport(99999, 1, nil)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "report not found")
	suite.Nil(resp)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestResolveReport_AlreadyReviewed_Fails() {
	show := suite.createApprovedShow("Already Resolved Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "cancelled")
	_, err := suite.reportService.ResolveReport(report.ID, admin.ID, nil)
	suite.Require().NoError(err)

	resp, err := suite.reportService.ResolveReport(report.ID, admin.ID, nil)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "already been reviewed")
	suite.Nil(resp)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestResolveReportWithFlag_Cancelled_SetsShowFlag() {
	show := suite.createApprovedShow("Cancelled Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "cancelled")

	resp, err := suite.reportService.ResolveReportWithFlag(report.ID, admin.ID, stringPtr("Confirmed cancelled"), true)

	suite.Require().NoError(err)
	suite.Equal("resolved", resp.Status)

	// Verify show flag was set
	var updatedShow catalogm.Show
	suite.db.First(&updatedShow, show.ID)
	suite.True(updatedShow.IsCancelled, "show should be marked as cancelled")
	suite.False(updatedShow.IsSoldOut, "sold_out should not be affected")
}

func (suite *ShowReportServiceIntegrationTestSuite) TestResolveReportWithFlag_SoldOut_SetsShowFlag() {
	show := suite.createApprovedShow("Sold Out Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "sold_out")

	resp, err := suite.reportService.ResolveReportWithFlag(report.ID, admin.ID, nil, true)

	suite.Require().NoError(err)
	suite.Equal("resolved", resp.Status)

	// Verify show flag was set
	var updatedShow catalogm.Show
	suite.db.First(&updatedShow, show.ID)
	suite.True(updatedShow.IsSoldOut, "show should be marked as sold out")
	suite.False(updatedShow.IsCancelled, "cancelled should not be affected")
}

func (suite *ShowReportServiceIntegrationTestSuite) TestResolveReportWithFlag_Inaccurate_NoShowFlag() {
	show := suite.createApprovedShow("Inaccurate Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "inaccurate")

	resp, err := suite.reportService.ResolveReportWithFlag(report.ID, admin.ID, nil, true)

	suite.Require().NoError(err)
	suite.Equal("resolved", resp.Status)

	// Inaccurate reports don't set any flag
	var updatedShow catalogm.Show
	suite.db.First(&updatedShow, show.ID)
	suite.False(updatedShow.IsCancelled)
	suite.False(updatedShow.IsSoldOut)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestResolveReportWithFlag_FlagFalse_NoShowUpdate() {
	show := suite.createApprovedShow("No Flag Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "cancelled")

	// setShowFlag = false — resolve without updating show
	resp, err := suite.reportService.ResolveReportWithFlag(report.ID, admin.ID, nil, false)

	suite.Require().NoError(err)
	suite.Equal("resolved", resp.Status)

	var updatedShow catalogm.Show
	suite.db.First(&updatedShow, show.ID)
	suite.False(updatedShow.IsCancelled, "flag should not be set when setShowFlag is false")
}

// =============================================================================
// Group 6: GetReportByID
// =============================================================================

func (suite *ShowReportServiceIntegrationTestSuite) TestGetReportByID_Success() {
	show := suite.createApprovedShow("Get By ID Show")
	user := suite.createTestUser()

	created := suite.createPendingReport(user.ID, show.ID, "sold_out")

	report, err := suite.reportService.GetReportByID(created.ID)

	suite.Require().NoError(err)
	suite.Require().NotNil(report)
	suite.Equal(created.ID, report.ID)
	suite.Equal(show.ID, report.ShowID)
	suite.Equal(communitym.ShowReportTypeSoldOut, report.ReportType)
	// Show should be preloaded
	suite.Equal(show.Title, report.Show.Title)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestGetReportByID_NotFound() {
	report, err := suite.reportService.GetReportByID(99999)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "report not found")
	suite.Nil(report)
}

// =============================================================================
// Group 7: buildReportResponse behavior
// =============================================================================

func (suite *ShowReportServiceIntegrationTestSuite) TestBuildReportResponse_IncludesShowInfo() {
	show := suite.createApprovedShow("Response Show")
	user := suite.createTestUser()

	resp, err := suite.reportService.CreateReport(user.ID, show.ID, "cancelled", nil)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.Show)
	suite.Equal(show.ID, resp.Show.ID)
	suite.Equal("Response Show", resp.Show.Title)
	suite.Equal("Phoenix", *resp.Show.City)
	suite.Equal("AZ", *resp.Show.State)
}

func (suite *ShowReportServiceIntegrationTestSuite) TestBuildReportResponse_ReviewedAtFormatted() {
	show := suite.createApprovedShow("Reviewed At Show")
	user := suite.createTestUser()
	admin := suite.createTestUser()

	report := suite.createPendingReport(user.ID, show.ID, "cancelled")
	resp, err := suite.reportService.DismissReport(report.ID, admin.ID, nil)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.ReviewedAt)
	// Should be RFC3339 formatted
	_, parseErr := time.Parse(time.RFC3339, *resp.ReviewedAt)
	suite.NoError(parseErr, "ReviewedAt should be RFC3339 formatted")
}
