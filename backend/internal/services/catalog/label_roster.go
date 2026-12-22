package catalog

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// Roster orderings. Both end on artists.id so a page boundary never splits or
// repeats a row between two calls.
const (
	// labelRosterOrderByName is the whole-roster order the unpaged read has
	// always returned.
	labelRosterOrderByName = `artists.name ASC, artists.id ASC`
	// labelRosterOrderBySoonest puts artists with an upcoming show first, the
	// soonest start instant first, then everyone else by name.
	labelRosterOrderBySoonest = `u.next_show_at ASC NULLS LAST, artists.name ASC, artists.id ASC`
)

// labelRosterVenueCols is the venue a next show names, projected from
// shared.PrimaryVenueLateralSQL: the same pick shared.VenueTZJoin dates the
// show by, so the room printed is the room whose zone decided the date.
const labelRosterVenueCols = `iv.name AS venue_name, COALESCE(iv.slug, '') AS venue_slug, iv.city AS venue_city, iv.state AS venue_state`

// labelRosterSQL reads roster rows with each artist's upcoming figures in ONE
// statement, whatever the roster size: no per-artist query.
//
// The upcoming CTE is the artist page's boundary (shared.VenueLocalDateCondition
// "upcoming", on approved shows) plus shared.UncancelledShowPredicateSQL, the
// opt-in that keeps a cancelled night from being named as the next show. With
// show_artists keyed (show_id, artist_id) and artist_labels keyed
// (artist_id, label_id), the inner rows are one per (artist, upcoming show),
// so COUNT(*) OVER the artist is that artist's distinct upcoming show count,
// computed before DISTINCT ON keeps the soonest row.
//
// Soonest is by start instant, then shows.id, so the pick is stable. The date
// is projected through shared.VenueLocalDateSQL, the expression the filter
// tested.
//
// It carries no ORDER BY: queryRoster appends one of the labelRosterOrder*
// constants. Placeholders: label id, approved status, label id.
var labelRosterSQL = `
	WITH u AS (
		SELECT DISTINCT ON (show_artists.artist_id)
		       show_artists.artist_id,
		       shows.id AS show_id,
		       COALESCE(shows.slug, '') AS show_slug,
		       shows.event_date AS next_show_at,
		       to_char(` + shared.VenueLocalDateSQL + `, 'YYYY-MM-DD') AS next_show_date,
		       COUNT(*) OVER (PARTITION BY show_artists.artist_id) AS upcoming_count
		FROM artist_labels roster
		JOIN show_artists ON show_artists.artist_id = roster.artist_id
		JOIN shows ON shows.id = show_artists.show_id
		` + shared.VenueTZJoin + `
		WHERE roster.label_id = ?
		  AND shows.status = ?
		  AND ` + shared.UncancelledShowPredicateSQL("shows") + `
		  AND ` + shared.VenueLocalDateCondition("upcoming") + `
		ORDER BY show_artists.artist_id, shows.event_date ASC, shows.id ASC
	)
	SELECT artists.id, artists.slug, artists.name, artists.city, artists.state,
	       COALESCE(u.upcoming_count, 0) AS upcoming_count,
	       u.show_id, u.show_slug, u.next_show_date,
	       pv.venue_name, pv.venue_slug, pv.venue_city, pv.venue_state
	FROM artist_labels al
	JOIN artists ON artists.id = al.artist_id
	LEFT JOIN u ON u.artist_id = artists.id
	LEFT JOIN LATERAL ` + shared.PrimaryVenueLateralSQL(labelRosterVenueCols, "u.show_id") + ` pv ON true
	WHERE al.label_id = ?`

type labelRosterArtistRow struct {
	ID            uint    `gorm:"column:id"`
	Slug          *string `gorm:"column:slug"`
	Name          string  `gorm:"column:name"`
	City          *string `gorm:"column:city"`
	State         *string `gorm:"column:state"`
	UpcomingCount int     `gorm:"column:upcoming_count"`
	ShowID        *uint   `gorm:"column:show_id"`
	ShowSlug      *string `gorm:"column:show_slug"`
	NextShowDate  *string `gorm:"column:next_show_date"`
	VenueName     *string `gorm:"column:venue_name"`
	VenueSlug     *string `gorm:"column:venue_slug"`
	VenueCity     *string `gorm:"column:venue_city"`
	VenueState    *string `gorm:"column:venue_state"`
}

// GetLabelRoster returns the label's WHOLE roster in name order, each artist
// with its upcoming figures.
//
// Unbounded by design: it is the read callers that render the full list make
// with no paging parameters. A roster grows only by hand (artist_labels), but a
// caller that pages should use GetLabelRosterPage, and this path stays only
// until no caller needs the whole list.
func (s *LabelService) GetLabelRoster(labelID uint) ([]*contracts.LabelArtistResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if err := s.requireLabel(labelID); err != nil {
		return nil, err
	}
	return s.queryRoster(labelID, labelRosterOrderByName, 0, 0)
}

// GetLabelRosterPage returns one page of the label's roster, artists with an
// upcoming show first (soonest first), then the rest by name, plus the roster's
// total size. limit must be positive; an offset past the end yields an empty
// page with the true total.
func (s *LabelService) GetLabelRosterPage(labelID uint, limit, offset int) ([]*contracts.LabelArtistResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}
	if limit <= 0 {
		return nil, 0, fmt.Errorf("roster page limit must be positive, got %d", limit)
	}
	if offset < 0 {
		return nil, 0, fmt.Errorf("roster page offset must not be negative, got %d", offset)
	}
	if err := s.requireLabel(labelID); err != nil {
		return nil, 0, err
	}

	var total int64
	if err := s.db.Table("artist_labels").Where("label_id = ?", labelID).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count label roster: %w", err)
	}

	page, err := s.queryRoster(labelID, labelRosterOrderBySoonest, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	return page, total, nil
}

func (s *LabelService) requireLabel(labelID uint) error {
	var label catalogm.Label
	if err := s.db.Select("id").First(&label, labelID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrLabelNotFound(labelID)
		}
		return fmt.Errorf("failed to get label: %w", err)
	}
	return nil
}

// queryRoster runs labelRosterSQL under orderBy, one of the labelRosterOrder*
// constants. limit 0 reads every row.
func (s *LabelService) queryRoster(labelID uint, orderBy string, limit, offset int) ([]*contracts.LabelArtistResponse, error) {
	query := labelRosterSQL + ` ORDER BY ` + orderBy
	args := []any{labelID, catalogm.ShowStatusApproved, labelID}
	if limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}

	var rows []labelRosterArtistRow
	if err := s.db.Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to get label roster: %w", err)
	}

	out := make([]*contracts.LabelArtistResponse, len(rows))
	for i, r := range rows {
		artist := &contracts.LabelArtistResponse{
			ID:                r.ID,
			Slug:              shared.DerefOrEmpty(r.Slug),
			Name:              r.Name,
			City:              r.City,
			State:             r.State,
			UpcomingShowCount: r.UpcomingCount,
		}
		if r.ShowID != nil {
			artist.NextShow = &contracts.LabelArtistNextShow{
				ID:         *r.ShowID,
				Slug:       shared.DerefOrEmpty(r.ShowSlug),
				EventDate:  shared.DerefOrEmpty(r.NextShowDate),
				VenueName:  shared.DerefOrEmpty(r.VenueName),
				VenueSlug:  shared.DerefOrEmpty(r.VenueSlug),
				VenueCity:  shared.DerefOrEmpty(r.VenueCity),
				VenueState: shared.DerefOrEmpty(r.VenueState),
			}
		}
		out[i] = artist
	}
	return out, nil
}
