package catalog

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/utils"
)

// A cancellation is recorded where the fact belongs: on a lineup row for one
// act, in festival_cancelled_days for a day, on the festival for an edition.
// Whether a row counts as cancelled is any of the three, and only the database
// view festival_artists_not_cancelled decides it: reads ask the view rather than
// repeat the rule.

// cancellationSource checks the URL that says something was cancelled and
// returns it trimmed.
func cancellationSource(sourceURL string) (string, error) {
	source := strings.TrimSpace(sourceURL)
	if source == "" {
		return "", apperrors.ErrFestivalInvalidCancellation("a cancellation needs the URL of the page that says so")
	}
	if err := utils.ValidateHTTPURL(source, "the cancellation source"); err != nil {
		return "", apperrors.ErrFestivalInvalidCancellation(err.Error())
	}
	return source, nil
}

// optionalCancellationSource is cancellationSource for a field that may be left
// out: nil and blank mean no cancellation.
func optionalCancellationSource(sourceURL *string) (*string, error) {
	if sourceURL == nil || strings.TrimSpace(*sourceURL) == "" {
		return nil, nil
	}
	source, err := cancellationSource(*sourceURL)
	if err != nil {
		return nil, err
	}
	return &source, nil
}

// editionCancellationUpdate is the cancelled_source_url change that goes with an
// edit of the festival's status or source, and whether there is one. Status and
// source move together: an edition becomes cancelled only with a source, and one
// that is no longer cancelled drops it. An edition already cancelled with no
// source may be edited without giving one.
func editionCancellationUpdate(festival *catalogm.Festival, req *contracts.UpdateFestivalRequest) (*string, bool, error) {
	status := festival.Status
	if req.Status != nil {
		status = catalogm.FestivalStatus(*req.Status)
	}
	given := req.CancelledSourceURL
	if status != catalogm.FestivalStatusCancelled {
		if given != nil && strings.TrimSpace(*given) != "" {
			return nil, false, apperrors.ErrFestivalInvalidCancellation("cancelled_source_url goes only with status cancelled")
		}
		return nil, festival.CancelledSourceURL != nil, nil
	}
	if given == nil && festival.Status == catalogm.FestivalStatusCancelled {
		return nil, false, nil
	}
	if given == nil {
		given = new(string)
	}
	source, err := cancellationSource(*given)
	if err != nil {
		return nil, false, err
	}
	return &source, true, nil
}

// CancelFestivalDay marks one day of a festival as cancelled, or replaces the
// source of a day already marked. No act needs to be dated to the day. The last
// day left standing is refused; see checkCancelledDays.
func (s *FestivalService) CancelFestivalDay(festivalID uint, dayDate, sourceURL string) (*contracts.FestivalCancelledDayResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	source, err := cancellationSource(sourceURL)
	if err != nil {
		return nil, err
	}
	if _, err := time.Parse(time.DateOnly, dayDate); err != nil {
		return nil, apperrors.ErrFestivalInvalidDayDate(dayDate)
	}

	err = s.db.Transaction(func(tx *gorm.DB) error {
		// The lock keeps two marks from each seeing the other's day as standing.
		var festival catalogm.Festival
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&festival, festivalID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrFestivalNotFound(festivalID)
			}
			return fmt.Errorf("failed to get festival: %w", err)
		}
		days, err := festivalCancelledDays(tx, festivalID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(days, func(d contracts.FestivalCancelledDayResponse) bool { return d.DayDate == dayDate }) {
			days = append(days, contracts.FestivalCancelledDayResponse{DayDate: dayDate})
		}
		if err := checkCancelledDays(festival.StartDate, festival.EndDate, days); err != nil {
			return err
		}

		day := &catalogm.FestivalCancelledDay{FestivalID: festivalID, DayDate: dayDate, SourceURL: source}
		err = tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "festival_id"}, {Name: "day_date"}},
			DoUpdates: clause.AssignmentColumns([]string{"source_url"}),
		}).Create(day).Error
		if err != nil {
			return fmt.Errorf("failed to mark the festival day cancelled: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &contracts.FestivalCancelledDayResponse{DayDate: dayDate, SourceURL: source}, nil
}

// checkCancelledDays checks a festival's cancelled days against its dates: each
// is one of its days, and at least one day is left. When none is, the edition
// did not take place, and only the edition's own mark reaches acts with no
// known day.
func checkCancelledDays(startDate, endDate string, cancelled []contracts.FestivalCancelledDayResponse) error {
	if len(cancelled) == 0 {
		return nil
	}
	start, end := formatDateString(startDate), formatDateString(endDate)
	for _, day := range cancelled {
		if day.DayDate < start || day.DayDate > end {
			return apperrors.ErrFestivalInvalidCancellation(
				fmt.Sprintf("cancelled day %s is outside the festival's dates, %s to %s", day.DayDate, start, end))
		}
	}
	first, err := time.Parse(time.DateOnly, start)
	if err != nil {
		return fmt.Errorf("failed to read the festival's start date: %w", err)
	}
	last, err := time.Parse(time.DateOnly, end)
	if err != nil {
		return fmt.Errorf("failed to read the festival's end date: %w", err)
	}
	if len(cancelled) >= int(last.Sub(first).Hours()/24)+1 {
		return apperrors.ErrFestivalInvalidCancellation(
			"that would cancel every day of the festival: set its status to cancelled instead")
	}
	return nil
}

// RestoreFestivalDay removes a day's cancelled mark. Marks on that day's acts
// are their own and stay.
func (s *FestivalService) RestoreFestivalDay(festivalID uint, dayDate string) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}
	if _, err := time.Parse(time.DateOnly, dayDate); err != nil {
		return apperrors.ErrFestivalInvalidDayDate(dayDate)
	}
	result := s.db.Where("festival_id = ? AND day_date = ?", festivalID, dayDate).Delete(&catalogm.FestivalCancelledDay{})
	if result.Error != nil {
		return fmt.Errorf("failed to remove the festival day's cancelled mark: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return apperrors.ErrFestivalDayNotCancelled(dayDate)
	}
	return nil
}

// festivalCancelledDays lists a festival's cancelled days, first day first.
func festivalCancelledDays(db *gorm.DB, festivalID uint) ([]contracts.FestivalCancelledDayResponse, error) {
	var days []catalogm.FestivalCancelledDay
	if err := db.Where("festival_id = ?", festivalID).Order("day_date").Find(&days).Error; err != nil {
		return nil, fmt.Errorf("failed to get cancelled festival days: %w", err)
	}
	responses := make([]contracts.FestivalCancelledDayResponse, len(days))
	for i, day := range days {
		responses[i] = contracts.FestivalCancelledDayResponse{
			DayDate:   formatDateString(day.DayDate),
			SourceURL: day.SourceURL,
		}
	}
	return responses, nil
}

// notCancelledRows returns which of the lineup rows matching column = id nothing
// cancels. column is a column of the view, never request input.
func notCancelledRows(db *gorm.DB, column string, id uint) (map[uint]bool, error) {
	var ids []uint
	if err := db.Table("festival_artists_not_cancelled").Where(column+" = ?", id).Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("failed to read cancelled lineup rows: %w", err)
	}
	rows := make(map[uint]bool, len(ids))
	for _, rowID := range ids {
		rows[rowID] = true
	}
	return rows, nil
}
