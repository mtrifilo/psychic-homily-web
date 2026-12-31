package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm/clause"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	adminm "psychic-homily-backend/internal/models/admin"
	catalogm "psychic-homily-backend/internal/models/catalog"
	servicesshared "psychic-homily-backend/internal/services/shared"
)

type showVisibilityAction struct {
	action   string
	from, to catalogm.ShowStatus
	call     func(ctx context.Context, showID string) error
}

func (s *ShowHandlerIntegrationSuite) showVisibilityActions() []showVisibilityAction {
	return []showVisibilityAction{
		{"unpublish_show", catalogm.ShowStatusApproved, catalogm.ShowStatusPrivate, func(ctx context.Context, id string) error {
			_, err := s.handler.UnpublishShowHandler(ctx, &UnpublishShowRequest{ShowID: id})
			return err
		}},
		{"make_show_private", catalogm.ShowStatusPending, catalogm.ShowStatusPrivate, func(ctx context.Context, id string) error {
			_, err := s.handler.MakePrivateShowHandler(ctx, &MakePrivateShowRequest{ShowID: id})
			return err
		}},
		{"publish_show", catalogm.ShowStatusPrivate, catalogm.ShowStatusApproved, func(ctx context.Context, id string) error {
			_, err := s.handler.PublishShowHandler(ctx, &PublishShowRequest{ShowID: id})
			return err
		}},
	}
}

// writtenAuditRows returns every audit row once all writes queued so far are
// done. The queue is first in, first out, so occupying every worker at the same
// moment proves no earlier write is still waiting or running.
func (s *ShowHandlerIntegrationSuite) writtenAuditRows() []adminm.AuditLog {
	s.T().Helper()
	var barrier sync.WaitGroup
	barrier.Add(servicesshared.AuditWriteWorkers)
	for range servicesshared.AuditWriteWorkers {
		servicesshared.SubmitAuditWrite("test_barrier", func() {
			barrier.Done()
			barrier.Wait()
		})
	}
	barrier.Wait()

	var rows []adminm.AuditLog
	s.Require().NoError(s.deps.DB.Find(&rows).Error)
	return rows
}

func (s *ShowHandlerIntegrationSuite) showWithStatus(ownerID uint, status catalogm.ShowStatus) string {
	show := testhelpers.CreateApprovedShow(s.deps.DB, ownerID, "Audited Show")
	s.Require().NoError(s.deps.DB.Model(show).Update("status", status).Error)
	return fmt.Sprintf("%d", show.ID)
}

func (s *ShowHandlerIntegrationSuite) TestShowVisibilityChange_WritesOneAuditRow() {
	for _, tc := range s.showVisibilityActions() {
		s.Run(tc.action, func() {
			defer testhelpers.CleanupTables(s.deps.DB)
			owner := testhelpers.CreateTestUser(s.deps.DB)
			admin := testhelpers.CreateAdminUser(s.deps.DB)
			showID := s.showWithStatus(owner.ID, tc.from)

			s.Require().NoError(tc.call(testhelpers.CtxWithUser(admin), showID))

			rows := s.writtenAuditRows()
			s.Require().Len(rows, 1)
			s.Equal(tc.action, rows[0].Action)
			s.Equal("show", rows[0].EntityType)
			s.Equal(showID, fmt.Sprintf("%d", rows[0].EntityID))
			s.Require().NotNil(rows[0].ActorID)
			s.Equal(admin.ID, *rows[0].ActorID)
			s.Require().NotNil(rows[0].Metadata)
			var metadata map[string]string
			s.Require().NoError(json.Unmarshal(*rows[0].Metadata, &metadata))
			s.Equal(map[string]string{"old_status": string(tc.from), "new_status": string(tc.to)}, metadata)
		})
	}
}

func (s *ShowHandlerIntegrationSuite) TestShowVisibilityChange_RefusedWritesNoAuditRow() {
	for _, tc := range s.showVisibilityActions() {
		s.Run(tc.action, func() {
			defer testhelpers.CleanupTables(s.deps.DB)
			owner := testhelpers.CreateTestUser(s.deps.DB)
			stranger := testhelpers.CreateTestUser(s.deps.DB)

			strangerRefusal := 404
			if tc.from == catalogm.ShowStatusApproved {
				strangerRefusal = 403
			}
			err := tc.call(testhelpers.CtxWithUser(stranger), s.showWithStatus(owner.ID, tc.from))
			testhelpers.AssertHumaError(s.T(), err, strangerRefusal)

			err = tc.call(testhelpers.CtxWithUser(owner), s.showWithStatus(owner.ID, catalogm.ShowStatusRejected))
			testhelpers.AssertHumaError(s.T(), err, 422)

			err = tc.call(testhelpers.CtxWithUser(owner), "99999999")
			testhelpers.AssertHumaError(s.T(), err, 404)

			s.Empty(s.writtenAuditRows())
		})
	}
}

// Two overlapping requests are one change: the second must see the first one's
// committed status and be refused.
func (s *ShowHandlerIntegrationSuite) TestShowVisibilityChange_OverlappingRequestsWriteOneAuditRow() {
	for _, tc := range s.showVisibilityActions() {
		s.Run(tc.action, func() {
			defer testhelpers.CleanupTables(s.deps.DB)
			admin := testhelpers.CreateAdminUser(s.deps.DB)
			showID := s.showWithStatus(admin.ID, tc.from)

			// Holding the row makes both requests wait on it at the same time.
			hold := s.deps.DB.Begin()
			s.Require().NoError(hold.Error)
			defer hold.Rollback()
			var held catalogm.Show
			s.Require().NoError(hold.Clauses(clause.Locking{Strength: "UPDATE"}).First(&held, showID).Error)

			results := make(chan error, 2)
			for range 2 {
				go func() { results <- tc.call(testhelpers.CtxWithUser(admin), showID) }()
			}
			s.Require().Eventually(func() bool {
				var waiting int64
				err := s.deps.DB.Raw("SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").
					Scan(&waiting).Error
				return err == nil && waiting == 2
			}, 10*time.Second, 10*time.Millisecond)
			s.Require().NoError(hold.Rollback().Error)

			succeeded := 0
			for range 2 {
				if err := <-results; err == nil {
					succeeded++
				} else {
					testhelpers.AssertHumaError(s.T(), err, 422)
				}
			}
			s.Equal(1, succeeded)
			s.Len(s.writtenAuditRows(), 1)
		})
	}
}
