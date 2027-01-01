package engagement

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/suite"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/services/contracts"
	engagementsvc "psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/utils"
)

type CommentAuditIntegrationSuite struct {
	suite.Suite
	deps    *testhelpers.IntegrationDeps
	handler *CommentHandler
}

func (s *CommentAuditIntegrationSuite) SetupSuite() {
	s.deps = testhelpers.SetupIntegrationDeps(s.T())
	comments := engagementsvc.NewCommentService(s.deps.DB, utils.NewMarkdownRenderer())
	s.handler = NewCommentHandler(comments, comments, nil, s.deps.AuditLogService, testhelpers.AllShowsVisible())
}

func (s *CommentAuditIntegrationSuite) TearDownTest() {
	s.Require().NoError(s.deps.DB.Exec("DELETE FROM comments").Error)
	testhelpers.CleanupTables(s.deps.DB)
}

func (s *CommentAuditIntegrationSuite) TearDownSuite() {
	s.deps.TestDB.Cleanup()
}

func TestCommentAuditIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(CommentAuditIntegrationSuite))
}

// The action a removal is logged under depends on who made it, and the admin
// audit log lists it either way.
func (s *CommentAuditIntegrationSuite) TestDeleteComment_AuditAction() {
	author := testhelpers.CreateTestUser(s.deps.DB)
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, author.ID, "Commented Show")

	for _, kind := range []engagementm.CommentKind{engagementm.CommentKindComment, engagementm.CommentKindFieldNote} {
		for _, tc := range []struct {
			name     string
			authorID *uint
			actor    *authm.User
			want     string
		}{
			{"author removes", &author.ID, author, "delete_comment"},
			{"admin removes their own", &admin.ID, admin, "delete_comment"},
			{"admin removes somebody else's", &author.ID, admin, "moderate_comment_removal"},
			{"admin removes one whose author closed the account", nil, admin, "moderate_comment_removal"},
		} {
			s.Run(fmt.Sprintf("%s/%s", kind, tc.name), func() {
				comment := &engagementm.Comment{
					EntityType: engagementm.CommentEntityShow,
					EntityID:   show.ID,
					Kind:       kind,
					UserID:     tc.authorID,
					Body:       "Audited",
					BodyHTML:   "<p>Audited</p>",
					Visibility: engagementm.CommentVisibilityVisible,
				}
				s.Require().NoError(s.deps.DB.Create(comment).Error)

				_, err := s.handler.DeleteCommentHandler(testhelpers.CtxWithUser(tc.actor),
					&DeleteCommentRequest{CommentID: fmt.Sprint(comment.ID)})
				s.Require().NoError(err)

				testhelpers.WaitForAuditWrites()
				logs, _, err := s.deps.AuditLogService.GetAuditLogs(50, 0,
					contracts.AuditLogFilters{EntityType: "comment", ActorID: &tc.actor.ID})
				s.Require().NoError(err)
				var logged []string
				for _, entry := range logs {
					if entry.EntityID == comment.ID {
						logged = append(logged, entry.Action)
					}
				}
				s.Equal([]string{tc.want}, logged)
			})
		}
	}
}
