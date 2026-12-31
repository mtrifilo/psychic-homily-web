package engagement

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/testutil"
)

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type BookmarkServiceIntegrationTestSuite struct {
	suite.Suite
	testDB          *testutil.TestDatabase
	db              *gorm.DB
	bookmarkService *BookmarkService
}

func (suite *BookmarkServiceIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB

	suite.bookmarkService = &BookmarkService{db: suite.testDB.DB}
}

func (suite *BookmarkServiceIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

func (suite *BookmarkServiceIntegrationTestSuite) TearDownTest() {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	_, _ = sqlDB.Exec("DELETE FROM user_bookmarks")
	_, _ = sqlDB.Exec("DELETE FROM shows")
	_, _ = sqlDB.Exec("DELETE FROM venues")
	_, _ = sqlDB.Exec("DELETE FROM users")
}

func TestBookmarkServiceIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(BookmarkServiceIntegrationTestSuite))
}

// =============================================================================
// HELPERS
// =============================================================================

func (suite *BookmarkServiceIntegrationTestSuite) createTestUser() *authm.User {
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

// =============================================================================
// Group 1: CreateBookmark
// =============================================================================

func (suite *BookmarkServiceIntegrationTestSuite) TestCreateBookmark_Success() {
	user := suite.createTestUser()

	err := suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave)

	suite.Require().NoError(err)

	var count int64
	suite.db.Model(&engagementm.UserBookmark{}).
		Where("user_id = ? AND entity_type = ? AND entity_id = ? AND action = ?",
			user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave).
		Count(&count)
	suite.Equal(int64(1), count)
}

func (suite *BookmarkServiceIntegrationTestSuite) TestCreateBookmark_Idempotent() {
	user := suite.createTestUser()

	err := suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave)
	suite.Require().NoError(err)

	// Create again - should not error
	err = suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave)
	suite.Require().NoError(err)

	var count int64
	suite.db.Model(&engagementm.UserBookmark{}).
		Where("user_id = ? AND entity_type = ? AND entity_id = ? AND action = ?",
			user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave).
		Count(&count)
	suite.Equal(int64(1), count)
}

func (suite *BookmarkServiceIntegrationTestSuite) TestCreateBookmark_DifferentActions() {
	user := suite.createTestUser()

	// Same entity, different actions should create separate records
	err := suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave)
	suite.Require().NoError(err)

	err = suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionBookmark)
	suite.Require().NoError(err)

	var count int64
	suite.db.Model(&engagementm.UserBookmark{}).
		Where("user_id = ? AND entity_type = ? AND entity_id = ?",
			user.ID, engagementm.BookmarkEntityShow, 1).
		Count(&count)
	suite.Equal(int64(2), count)
}

func (suite *BookmarkServiceIntegrationTestSuite) TestCreateBookmark_DifferentEntityTypes() {
	user := suite.createTestUser()

	err := suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave)
	suite.Require().NoError(err)

	err = suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityVenue, 1, engagementm.BookmarkActionFollow)
	suite.Require().NoError(err)

	var count int64
	suite.db.Model(&engagementm.UserBookmark{}).Where("user_id = ?", user.ID).Count(&count)
	suite.Equal(int64(2), count)
}

// =============================================================================
// Group 2: DeleteBookmark
// =============================================================================

func (suite *BookmarkServiceIntegrationTestSuite) TestDeleteBookmark_Success() {
	user := suite.createTestUser()

	suite.Require().NoError(suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave))

	err := suite.bookmarkService.DeleteBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave)

	suite.Require().NoError(err)

	var count int64
	suite.db.Model(&engagementm.UserBookmark{}).
		Where("user_id = ? AND entity_type = ? AND entity_id = ? AND action = ?",
			user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave).
		Count(&count)
	suite.Equal(int64(0), count)
}

func (suite *BookmarkServiceIntegrationTestSuite) TestDeleteBookmark_NotFound() {
	user := suite.createTestUser()

	err := suite.bookmarkService.DeleteBookmark(user.ID, engagementm.BookmarkEntityShow, 99999, engagementm.BookmarkActionSave)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "bookmark not found")
}

// =============================================================================
// Group 3: GetUserBookmarksByEntityType
// =============================================================================

func (suite *BookmarkServiceIntegrationTestSuite) TestGetUserBookmarksByEntityType_Success() {
	user := suite.createTestUser()

	suite.Require().NoError(suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityVenue, 1, engagementm.BookmarkActionFollow))
	suite.Require().NoError(suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityVenue, 2, engagementm.BookmarkActionFollow))
	suite.Require().NoError(suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave)) // Different type

	bookmarks, err := suite.bookmarkService.GetUserBookmarksByEntityType(user.ID, engagementm.BookmarkEntityVenue, engagementm.BookmarkActionFollow)

	suite.Require().NoError(err)
	suite.Len(bookmarks, 2)
}

// =============================================================================
// Group 4: CountUserBookmarks
// =============================================================================

func (suite *BookmarkServiceIntegrationTestSuite) TestCountUserBookmarks_Success() {
	user := suite.createTestUser()

	suite.Require().NoError(suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 1, engagementm.BookmarkActionSave))
	suite.Require().NoError(suite.bookmarkService.CreateBookmark(user.ID, engagementm.BookmarkEntityShow, 2, engagementm.BookmarkActionSave))

	count, err := suite.bookmarkService.CountUserBookmarks(user.ID, engagementm.BookmarkEntityShow, engagementm.BookmarkActionSave)

	suite.Require().NoError(err)
	suite.Equal(int64(2), count)
}

func (suite *BookmarkServiceIntegrationTestSuite) TestCountUserBookmarks_Zero() {
	user := suite.createTestUser()

	count, err := suite.bookmarkService.CountUserBookmarks(user.ID, engagementm.BookmarkEntityShow, engagementm.BookmarkActionSave)

	suite.Require().NoError(err)
	suite.Equal(int64(0), count)
}
