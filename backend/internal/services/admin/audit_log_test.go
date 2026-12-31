package admin

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	adminm "psychic-homily-backend/internal/models/admin"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type AuditLogServiceIntegrationTestSuite struct {
	suite.Suite
	testDB          *testutil.TestDatabase
	db              *gorm.DB
	auditLogService *AuditLogService
}

func (suite *AuditLogServiceIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB

	suite.auditLogService = &AuditLogService{db: suite.testDB.DB}
}

func (suite *AuditLogServiceIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

func (suite *AuditLogServiceIntegrationTestSuite) TearDownTest() {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	_, _ = sqlDB.Exec("DELETE FROM audit_logs")
	_, _ = sqlDB.Exec("DELETE FROM users")
}

func TestAuditLogServiceIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(AuditLogServiceIntegrationTestSuite))
}

// =============================================================================
// HELPERS
// =============================================================================

func (suite *AuditLogServiceIntegrationTestSuite) createTestUser() *authm.User {
	user := &authm.User{
		Email:         stringPtr(fmt.Sprintf("admin-%d@test.com", time.Now().UnixNano())),
		FirstName:     stringPtr("Admin"),
		LastName:      stringPtr("User"),
		IsActive:      true,
		EmailVerified: true,
	}
	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	return user
}

// =============================================================================
// Group 1: LogAction
// =============================================================================

func (suite *AuditLogServiceIntegrationTestSuite) TestLogAction_Success() {
	user := suite.createTestUser()

	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 42, nil)

	// Verify the log was created
	var log adminm.AuditLog
	err := suite.db.First(&log).Error
	suite.Require().NoError(err)
	suite.Equal(user.ID, *log.ActorID)
	suite.Equal("approve_show", log.Action)
	suite.Equal("show", log.EntityType)
	suite.Equal(uint(42), log.EntityID)
	suite.Nil(log.Metadata)
}

func (suite *AuditLogServiceIntegrationTestSuite) TestLogAction_WithMetadata() {
	user := suite.createTestUser()

	metadata := map[string]interface{}{
		"old_status": "pending",
		"new_status": "approved",
		"show_title": "Great Show",
	}

	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 42, metadata)

	var log adminm.AuditLog
	err := suite.db.First(&log).Error
	suite.Require().NoError(err)
	suite.Require().NotNil(log.Metadata)
	suite.Contains(string(*log.Metadata), "old_status")
	suite.Contains(string(*log.Metadata), "approved")
}

func (suite *AuditLogServiceIntegrationTestSuite) TestLogAction_NilMetadata() {
	user := suite.createTestUser()

	suite.auditLogService.LogAction(user.ID, "reject_show", "show", 10, nil)

	var log adminm.AuditLog
	err := suite.db.First(&log).Error
	suite.Require().NoError(err)
	suite.Nil(log.Metadata)
}

func (suite *AuditLogServiceIntegrationTestSuite) TestLogAction_AllInstrumentedActions() {
	user := suite.createTestUser()

	actions := []struct {
		action     string
		entityType string
	}{
		{"approve_show", "show"},
		{"reject_show", "show"},
		{"verify_venue", "venue"},
		{"approve_venue_edit", "venue_edit"},
		{"reject_venue_edit", "venue_edit"},
		{"dismiss_report", "show_report"},
		{"resolve_report", "show_report"},
		{"resolve_report_with_flag", "show_report"},
	}

	for i, a := range actions {
		suite.auditLogService.LogAction(user.ID, a.action, a.entityType, uint(i+1), nil)
	}

	// Verify all 8 were logged
	var count int64
	suite.db.Model(&adminm.AuditLog{}).Count(&count)
	suite.Equal(int64(8), count)
}

// =============================================================================
// Group 2: GetAuditLogs
// =============================================================================

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_Success() {
	user := suite.createTestUser()

	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 1, nil)
	suite.auditLogService.LogAction(user.ID, "reject_show", "show", 2, nil)

	resp, total, err := suite.auditLogService.GetAuditLogs(10, 0, contracts.AuditLogFilters{})

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
	// Should be ordered by created_at DESC (most recent first)
	suite.Equal("reject_show", resp[0].Action)
	suite.Equal("approve_show", resp[1].Action)
}

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_IncludesActorEmail() {
	user := suite.createTestUser()

	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 1, nil)

	resp, _, err := suite.auditLogService.GetAuditLogs(10, 0, contracts.AuditLogFilters{})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(*user.Email, resp[0].ActorEmail)
	suite.Equal(user.ID, *resp[0].ActorID)
}

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_IncludesMetadata() {
	user := suite.createTestUser()

	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 1, map[string]interface{}{
		"title": "Test Show",
	})

	resp, _, err := suite.auditLogService.GetAuditLogs(10, 0, contracts.AuditLogFilters{})

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Require().NotNil(resp[0].Metadata)
	suite.Equal("Test Show", resp[0].Metadata["title"])
}

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_FilterByEntityType() {
	user := suite.createTestUser()

	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 1, nil)
	suite.auditLogService.LogAction(user.ID, "verify_venue", "venue", 1, nil)

	resp, total, err := suite.auditLogService.GetAuditLogs(10, 0, contracts.AuditLogFilters{EntityType: "venue"})

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal("verify_venue", resp[0].Action)
}

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_FilterByAction() {
	user := suite.createTestUser()

	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 1, nil)
	suite.auditLogService.LogAction(user.ID, "reject_show", "show", 2, nil)
	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 3, nil)

	resp, total, err := suite.auditLogService.GetAuditLogs(10, 0, contracts.AuditLogFilters{Action: "approve_show"})

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
	for _, r := range resp {
		suite.Equal("approve_show", r.Action)
	}
}

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_FilterByActorID() {
	user1 := suite.createTestUser()
	user2 := suite.createTestUser()

	suite.auditLogService.LogAction(user1.ID, "approve_show", "show", 1, nil)
	suite.auditLogService.LogAction(user2.ID, "reject_show", "show", 2, nil)

	resp, total, err := suite.auditLogService.GetAuditLogs(10, 0, contracts.AuditLogFilters{ActorID: &user2.ID})

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal("reject_show", resp[0].Action)
}

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_CombinedFilters() {
	user := suite.createTestUser()

	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 1, nil)
	suite.auditLogService.LogAction(user.ID, "verify_venue", "venue", 1, nil)
	suite.auditLogService.LogAction(user.ID, "approve_show", "show", 2, nil)

	resp, total, err := suite.auditLogService.GetAuditLogs(10, 0, contracts.AuditLogFilters{
		EntityType: "show",
		Action:     "approve_show",
		ActorID:    &user.ID,
	})

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
}

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_Pagination() {
	user := suite.createTestUser()

	for i := 0; i < 5; i++ {
		suite.auditLogService.LogAction(user.ID, "approve_show", "show", uint(i+1), nil)
	}

	// Page 1
	resp1, total, err := suite.auditLogService.GetAuditLogs(2, 0, contracts.AuditLogFilters{})
	suite.Require().NoError(err)
	suite.Equal(int64(5), total)
	suite.Len(resp1, 2)

	// Page 2
	resp2, _, err := suite.auditLogService.GetAuditLogs(2, 2, contracts.AuditLogFilters{})
	suite.Require().NoError(err)
	suite.Len(resp2, 2)

	// Page 3
	resp3, _, err := suite.auditLogService.GetAuditLogs(2, 4, contracts.AuditLogFilters{})
	suite.Require().NoError(err)
	suite.Len(resp3, 1)

	// No overlap
	suite.NotEqual(resp1[0].ID, resp2[0].ID)
}

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_TiedRowsPageByID() {
	user := suite.createTestUser()
	for i := 0; i < 5; i++ {
		suite.auditLogService.LogAction(user.ID, "approve_show", "show", uint(i+1), nil)
	}
	suite.Require().NoError(suite.db.Model(&adminm.AuditLog{}).Where("actor_id = ?", user.ID).
		Update("created_at", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)).Error)
	var want []uint
	suite.Require().NoError(suite.db.Model(&adminm.AuditLog{}).Order("id DESC").Pluck("id", &want).Error)

	var got []uint
	for offset := 0; offset < 6; offset += 2 {
		page, total, err := suite.auditLogService.GetAuditLogs(2, offset, contracts.AuditLogFilters{})
		suite.Require().NoError(err)
		suite.Equal(int64(5), total)
		for _, l := range page {
			got = append(got, l.ID)
		}
	}
	suite.Equal(want, got)
}

func (suite *AuditLogServiceIntegrationTestSuite) TestGetAuditLogs_Empty() {
	resp, total, err := suite.auditLogService.GetAuditLogs(10, 0, contracts.AuditLogFilters{})

	suite.Require().NoError(err)
	suite.Equal(int64(0), total)
	suite.Empty(resp)
}
