package catalog

import (
	"database/sql"
	"fmt"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// labelRosterShowSQL keeps a show when any billed artist is on the label's
// roster (artist_labels). Release credits do not count: a release on the label
// does not put its artist on the roster. Binds the label id.
const labelRosterShowSQL = `EXISTS (
	SELECT 1
	FROM show_artists label_sa
	JOIN artist_labels label_al ON label_al.artist_id = label_sa.artist_id
	WHERE label_sa.show_id = shows.id AND label_al.label_id = ?
)`

// labelUpcomingOrderSQL is the upcoming list's order: start instant, then id,
// so paging is stable.
const labelUpcomingOrderSQL = "shows.event_date ASC, shows.id ASC"

// labelUpcomingScope narrows a shows query to the label's roster-artist shows
// that are upcoming by the upcoming list's own predicates (approved, venue-local
// day not yet passed, the optional city filter), not cancelled, and billing a
// roster artist. Any other label-page figure about upcoming shows must be built
// through this scope, or it will disagree with this list.
func (s *ShowService) labelUpcomingScope(labelID uint, filters *contracts.UpcomingShowsFilter) func(*gorm.DB) *gorm.DB {
	upcoming := upcomingShowPredicates(s.db, false, filters, contracts.ShowCalendarWindow{})
	return func(query *gorm.DB) *gorm.DB {
		return upcoming(query).
			Where(shared.UncancelledShowPredicateSQL("shows")).
			Where(labelRosterShowSQL, labelID)
	}
}

// GetLabelUpcomingShows implements contracts.LabelUpcomingShowsReader.
//
// Every statement, the bill read included, runs in one read-only
// repeatable-read transaction, for the reasons GetUpcomingShows gives: one clock
// for the venue-local boundary and one snapshot, so the totals, both groups and
// each row's bill describe the same set. A row is listed because a roster artist
// is on its bill, so a bill read from a later snapshot could print a listed row
// with no roster artist on it.
//
// The number of statements does not grow with the roster or the page: each read
// covers all of its rows at once.
func (s *ShowService) GetLabelUpcomingShows(labelID uint, q contracts.LabelUpcomingShowsQuery) (*contracts.LabelUpcomingShowsResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	result := &contracts.LabelUpcomingShowsResult{}
	var near, everywhere []catalogm.Show

	all := s.labelUpcomingScope(labelID, nil)

	err := s.db.Transaction(func(tx *gorm.DB) error {
		var labelCount int64
		if err := tx.Model(&catalogm.Label{}).Where("id = ?", labelID).Count(&labelCount).Error; err != nil {
			return fmt.Errorf("failed to get label: %w", err)
		}
		if labelCount == 0 {
			return apperrors.ErrLabelNotFound(labelID)
		}

		// A show with no city names no place, so it adds to the show count and
		// not to the city count. A NULL state and an empty one are the same
		// place, which COALESCE makes one pair.
		var totals struct {
			TotalShows  int64 `gorm:"column:total_shows"`
			TotalCities int64 `gorm:"column:total_cities"`
		}
		if err := all(tx.Model(&catalogm.Show{})).
			Select(`COUNT(*) AS total_shows,
				COUNT(DISTINCT (shows.city, COALESCE(shows.state, ''))) FILTER (WHERE COALESCE(shows.city, '') <> '') AS total_cities`).
			Scan(&totals).Error; err != nil {
			return fmt.Errorf("failed to count label upcoming shows: %w", err)
		}
		result.TotalShows = totals.TotalShows
		result.TotalCities = totals.TotalCities

		if len(q.NearCities) > 0 {
			inNear := s.labelUpcomingScope(labelID, &contracts.UpcomingShowsFilter{Cities: q.NearCities})
			if err := inNear(tx.Model(&catalogm.Show{})).Count(&result.Near.Total).Error; err != nil {
				return fmt.Errorf("failed to count label near shows: %w", err)
			}
			if q.NearLimit > 0 && result.Near.Total > 0 {
				if err := inNear(tx.Preload("Venues").Select("shows.*")).
					Order(labelUpcomingOrderSQL).
					Limit(q.NearLimit).
					Find(&near).Error; err != nil {
					return fmt.Errorf("failed to get label near shows: %w", err)
				}
			}
		}

		result.Everywhere.Total = result.TotalShows - int64(len(near))
		if q.Limit > 0 && int64(q.Offset) < result.Everywhere.Total {
			query := all(tx.Preload("Venues").Select("shows.*"))
			if len(near) > 0 {
				nearIDs := make([]uint, len(near))
				for i := range near {
					nearIDs[i] = near[i].ID
				}
				query = query.Where("shows.id NOT IN ?", nearIDs)
			}
			if err := query.
				Order(labelUpcomingOrderSQL).
				Offset(q.Offset).
				Limit(q.Limit).
				Find(&everywhere).Error; err != nil {
				return fmt.Errorf("failed to get label everywhere shows: %w", err)
			}
		}

		// One bill read for both groups, on tx. fetchBillsForShows logs and
		// swallows its own errors, but a failed statement aborts this
		// transaction, so the commit below fails and the request answers 500
		// rather than listing rows with blank bills. That is deliberate here:
		// a row is listed only because of its bill.
		inTx := ShowService{db: tx, geocoder: s.geocoder}
		responses := inTx.buildShowResponses(append(near, everywhere...))
		result.Near.Shows = responses[:len(near)]
		result.Everywhere.Shows = responses[len(near):]
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("label upcoming shows: %w", err)
	}
	return result, nil
}
