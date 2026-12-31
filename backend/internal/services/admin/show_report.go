package admin

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/db"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// errReportedShowNotFound answers for a missing show and for one the reporter
// may not see, so the two cannot be told apart.
var errReportedShowNotFound = errors.New("show not found")

// ShowReportService handles show report business logic
type ShowReportService struct {
	db *gorm.DB
}

// NewShowReportService creates a new show report service
func NewShowReportService(database *gorm.DB) *ShowReportService {
	if database == nil {
		database = db.GetDB()
	}
	return &ShowReportService{
		db: database,
	}
}

// CreateReport creates a new show report. Whoever may see a show may report it;
// for anyone else it does not exist, also when they reported it before.
func (s *ShowReportService) CreateReport(userID, showID uint, reportType string, details *string) (*contracts.ShowReportResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Validate report type
	if reportType != string(communitym.ShowReportTypeCancelled) &&
		reportType != string(communitym.ShowReportTypeSoldOut) &&
		reportType != string(communitym.ShowReportTypeInaccurate) {
		return nil, fmt.Errorf("invalid report type: %s", reportType)
	}

	viewer, err := shared.ShowViewerByUserID(s.db, userID)
	if err != nil {
		return nil, err
	}

	// The response carries this row, so the rule decides on this row and not on
	// a second read of it.
	var show catalogm.Show
	if err := s.db.First(&show, showID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errReportedShowNotFound
		}
		return nil, fmt.Errorf("failed to verify show: %w", err)
	}
	if !shared.LoadedShowVisibleTo(show.Status, show.SubmittedBy, viewer) {
		return nil, errReportedShowNotFound
	}

	// Check for existing report from this user for this show
	var existingCount int64
	if err := s.db.Model(&communitym.ShowReport{}).
		Where("show_id = ? AND reported_by = ?", showID, userID).
		Count(&existingCount).Error; err != nil {
		return nil, fmt.Errorf("failed to check existing report: %w", err)
	}

	if existingCount > 0 {
		return nil, fmt.Errorf("you have already reported this show")
	}

	// Create the report
	report := communitym.ShowReport{
		ShowID:     showID,
		ReportedBy: userID,
		ReportType: communitym.ShowReportType(reportType),
		Details:    details,
		Status:     communitym.ShowReportStatusPending,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}

	if err := s.db.Create(&report).Error; err != nil {
		return nil, fmt.Errorf("failed to create report: %w", err)
	}

	return s.buildReportResponse(&report, &show), nil
}

// GetUserReportForShow returns the user's existing report for a show, if any.
// While they may not see the show it answers as for a missing show, with none.
func (s *ShowReportService) GetUserReportForShow(userID, showID uint) (*contracts.ShowReportResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var report communitym.ShowReport
	err := s.db.Where("show_id = ? AND reported_by = ?", showID, userID).
		First(&report).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil // No report found
		}
		return nil, fmt.Errorf("failed to get report: %w", err)
	}

	viewer, err := shared.ShowViewerByUserID(s.db, userID)
	if err != nil {
		return nil, err
	}
	visible, err := shared.ShowExistsAndVisible(s.db, showID, viewer)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, nil
	}

	// The reporter reads this, not an admin, so the notes are left out and the
	// id of a reviewer whose account is closed is withheld.
	resp := s.buildReportResponse(&report, nil)
	resp.AdminNotes = nil
	reviewerID := shared.UserIDOrZero(report.ReviewedBy)
	resp.ReviewedBy = shared.BatchPublicUserIDs(s.db, []uint{reviewerID})[reviewerID]
	return resp, nil
}

// GetPendingReports returns pending reports for admin review
func (s *ShowReportService) GetPendingReports(limit, offset int) ([]*contracts.ShowReportResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	// Get total count
	var total int64
	if err := s.db.Model(&communitym.ShowReport{}).
		Where("status = ?", communitym.ShowReportStatusPending).
		Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count pending reports: %w", err)
	}

	// Get reports with show info
	var reports []communitym.ShowReport
	err := s.db.Preload("Show").
		Where("status = ?", communitym.ShowReportStatusPending).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Offset(offset).
		Find(&reports).Error

	if err != nil {
		return nil, 0, fmt.Errorf("failed to get pending reports: %w", err)
	}

	// Build responses
	responses := make([]*contracts.ShowReportResponse, len(reports))
	for i, report := range reports {
		responses[i] = s.buildReportResponse(&report, &report.Show)
	}

	return responses, total, nil
}

// DismissReport marks a report as dismissed (spam/invalid)
func (s *ShowReportService) DismissReport(reportID, adminID uint, notes *string) (*contracts.ShowReportResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var report communitym.ShowReport
	if err := s.db.Preload("Show").First(&report, reportID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("report not found")
		}
		return nil, fmt.Errorf("failed to get report: %w", err)
	}

	if report.Status != communitym.ShowReportStatusPending {
		return nil, fmt.Errorf("report has already been reviewed")
	}

	now := time.Now().UTC()
	report.Status = communitym.ShowReportStatusDismissed
	report.ReviewedBy = &adminID
	report.ReviewedAt = &now
	report.AdminNotes = notes
	report.UpdatedAt = now

	if err := s.db.Save(&report).Error; err != nil {
		return nil, fmt.Errorf("failed to dismiss report: %w", err)
	}

	return s.buildReportResponse(&report, &report.Show), nil
}

// ResolveReport marks a report as resolved (action was taken)
func (s *ShowReportService) ResolveReport(reportID, adminID uint, notes *string) (*contracts.ShowReportResponse, error) {
	return s.ResolveReportWithFlag(reportID, adminID, notes, false)
}

// ResolveReportWithFlag marks a report as resolved and optionally sets the corresponding show flag.
// If setShowFlag is true and the report type is cancelled or sold_out, the show's corresponding
// flag (is_cancelled or is_sold_out) will be set to true.
func (s *ShowReportService) ResolveReportWithFlag(reportID, adminID uint, notes *string, setShowFlag bool) (*contracts.ShowReportResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var report communitym.ShowReport
	if err := s.db.Preload("Show").First(&report, reportID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("report not found")
		}
		return nil, fmt.Errorf("failed to get report: %w", err)
	}

	if report.Status != communitym.ShowReportStatusPending {
		return nil, fmt.Errorf("report has already been reviewed")
	}

	// Use transaction if we're updating show flag
	err := s.db.Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		report.Status = communitym.ShowReportStatusResolved
		report.ReviewedBy = &adminID
		report.ReviewedAt = &now
		report.AdminNotes = notes
		report.UpdatedAt = now

		if err := tx.Save(&report).Error; err != nil {
			return fmt.Errorf("failed to resolve report: %w", err)
		}

		// If setShowFlag is true, update the show's corresponding flag
		if setShowFlag {
			var updateField string
			switch report.ReportType {
			case communitym.ShowReportTypeCancelled:
				updateField = "is_cancelled"
			case communitym.ShowReportTypeSoldOut:
				updateField = "is_sold_out"
			}

			if updateField != "" {
				if err := tx.Model(&catalogm.Show{}).
					Where("id = ?", report.ShowID).
					Update(updateField, true).Error; err != nil {
					return fmt.Errorf("failed to update show flag: %w", err)
				}
			}
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	// Reload to get updated show data
	if err := s.db.Preload("Show").First(&report, reportID).Error; err != nil {
		return nil, fmt.Errorf("failed to reload report: %w", err)
	}

	return s.buildReportResponse(&report, &report.Show), nil
}

// GetReportByID returns a report by ID (used for Discord notifications)
func (s *ShowReportService) GetReportByID(reportID uint) (*communitym.ShowReport, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var report communitym.ShowReport
	if err := s.db.Preload("Show").First(&report, reportID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("report not found")
		}
		return nil, fmt.Errorf("failed to get report: %w", err)
	}

	return &report, nil
}

// buildReportResponse builds a contracts.ShowReportResponse from a model
func (s *ShowReportService) buildReportResponse(report *communitym.ShowReport, show *catalogm.Show) *contracts.ShowReportResponse {
	resp := &contracts.ShowReportResponse{
		ID:         report.ID,
		ShowID:     report.ShowID,
		ReportType: string(report.ReportType),
		Details:    report.Details,
		Status:     string(report.Status),
		AdminNotes: report.AdminNotes,
		ReviewedBy: report.ReviewedBy,
		CreatedAt:  report.CreatedAt,
		UpdatedAt:  report.UpdatedAt,
	}

	if report.ReviewedAt != nil {
		reviewedAtStr := report.ReviewedAt.Format(time.RFC3339)
		resp.ReviewedAt = &reviewedAtStr
	}

	if show != nil {
		slug := ""
		if show.Slug != nil {
			slug = *show.Slug
		}
		resp.Show = &contracts.ShowReportShowInfo{
			ID:        show.ID,
			Title:     show.Title,
			Slug:      slug,
			EventDate: show.EventDate,
			City:      show.City,
			State:     show.State,
		}
	}

	return resp
}
