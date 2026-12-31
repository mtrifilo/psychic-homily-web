package catalog

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// labelRosterOrder is one of the two roster orderings. Both end on artists.id,
// so a page boundary never splits or repeats a row between two calls on
// unchanged data.
type labelRosterOrder string

const (
	// labelRosterOrderByName is the whole-roster order the no-parameter read
	// returns; its callers take the first names from it.
	labelRosterOrderByName labelRosterOrder = `artists.name ASC, artists.id ASC`
	// labelRosterOrderBySoonest puts artists with an upcoming show first, the
	// soonest start instant first, then everyone else by name. Ordering on the
	// instant matches the artist page's show list; across zones two adjacent
	// rows can therefore print venue-local dates one day out of order.
	// The query must expose u.next_show_at, the artist's soonest upcoming start,
	// NULL when it has none.
	labelRosterOrderBySoonest labelRosterOrder = `u.next_show_at ASC NULLS LAST, artists.name ASC, artists.id ASC`
)

// labelRosterFromSQL and labelRosterWhereSQL together select one label's
// roster: its artist_labels rows. The page rows, the upcoming CTE's artist set
// and the total all build from the pair, so total always counts exactly the
// rows a caller can page through. They are split only so the page query can put
// its LEFT JOINs between them. The WHERE binds the label id.
//
// Two reads in label_upcoming.go cannot take the pair whole and restate the
// rule: labelListUpcomingSQL has this FROM with a WHERE over many labels, and
// labelRosterBillSQL starts from a show's bill. The artist counts in listLabels,
// SearchLabels and buildDetailResponse read artist_labels directly. A change to
// who is on a roster changes all of them.
const (
	labelRosterFromSQL  = `FROM artist_labels al JOIN artists ON artists.id = al.artist_id`
	labelRosterWhereSQL = `WHERE al.label_id = ?`
)

// labelRosterVenueCols is the venue a next show names, projected from
// shared.PrimaryVenueLateralSQL: the same pick shared.VenueTZJoin dates the
// show by, so the room printed is the room whose zone decided the date.
const labelRosterVenueCols = `iv.name AS venue_name, COALESCE(iv.slug, '') AS venue_slug, iv.city AS venue_city, iv.state AS venue_state`

// labelRosterSQL reads roster rows with each artist's upcoming figures in ONE
// statement, whatever the roster size: no per-artist query.
//
// The upcoming CTE is the artist page's boundary (shared.VenueLocalDateCondition
// "upcoming" over publicly visible shows) plus shared.UncancelledShowPredicateSQL,
// the opt-in that keeps a cancelled night from being named as the next show.
// With show_artists keyed (show_id, artist_id), the inner rows are one per
// (artist, upcoming show), so COUNT(*) OVER the artist is that artist's
// distinct upcoming show count, computed before DISTINCT ON keeps the soonest
// row.
//
// Soonest is by start instant, then shows.id, so the pick is stable. The date
// is projected through shared.VenueLocalDateSQL, the expression the filter
// tested.
//
// It ends on the roster WHERE, so a caller may append further AND conditions
// before readRosterRows appends a labelRosterOrder.
// Placeholders: label id, label id.
var labelRosterSQL = `
	WITH u AS (
		SELECT DISTINCT ON (show_artists.artist_id)
		       show_artists.artist_id,
		       shows.id AS show_id,
		       COALESCE(shows.slug, '') AS show_slug,
		       shows.event_date AS next_show_at,
		       to_char(` + shared.VenueLocalDateSQL + `, 'YYYY-MM-DD') AS next_show_date,
		       COUNT(*) OVER (PARTITION BY show_artists.artist_id) AS upcoming_count
		FROM show_artists
		JOIN shows ON shows.id = show_artists.show_id
		` + shared.VenueTZJoin + `
		WHERE show_artists.artist_id IN (SELECT artists.id ` + labelRosterFromSQL + ` ` + labelRosterWhereSQL + `)
		  AND ` + shared.PublicShowPredicateSQL("shows") + `
		  AND ` + shared.UncancelledShowPredicateSQL("shows") + `
		  AND ` + shared.VenueLocalDateCondition("upcoming") + `
		ORDER BY show_artists.artist_id, shows.event_date ASC, shows.id ASC
	)
	SELECT artists.id, artists.slug, artists.name, artists.city, artists.state,
	       artists.bandcamp_embed_url,
	       COALESCE(u.upcoming_count, 0) AS upcoming_count,
	       u.show_id, u.show_slug, u.next_show_date,
	       pv.venue_name, pv.venue_slug, pv.venue_city, pv.venue_state
	` + labelRosterFromSQL + `
	LEFT JOIN u ON u.artist_id = artists.id
	LEFT JOIN LATERAL ` + shared.PrimaryVenueLateralSQL(labelRosterVenueCols, "u.show_id") + ` pv ON true
	` + labelRosterWhereSQL

type labelRosterArtistRow struct {
	ID            uint    `gorm:"column:id"`
	Slug          *string `gorm:"column:slug"`
	Name          string  `gorm:"column:name"`
	City          *string `gorm:"column:city"`
	State         *string `gorm:"column:state"`
	BandcampEmbed *string `gorm:"column:bandcamp_embed_url"`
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
// Unbounded by design: it is the no-parameter read, and its callers depend on
// the whole list in name order: the artist page's "Also on" section takes the
// first five names after dropping the current artist. It does not print the
// upcoming figures; they ride along because the folded query costs one statement
// bounded by the roster, and a separate slim read would be a second definition
// of the roster. Remove this path only once no caller sends an unpaged read.
func (s *LabelService) GetLabelRoster(labelID uint) ([]*contracts.LabelArtistResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if err := s.requireLabel(labelID); err != nil {
		return nil, err
	}
	return s.queryRoster(labelID, labelRosterOrderByName, 0, 0)
}

// GetLabelRosterPage returns one page of the label's roster in the given order
// (empty is LabelRosterSortSoonest), plus the roster's total size. limit must be positive; an offset past the end yields an empty
// page with the true total.
func (s *LabelService) GetLabelRosterPage(labelID uint, sort contracts.LabelRosterSort, limit, offset int) ([]*contracts.LabelArtistResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}
	var order labelRosterOrder
	switch sort {
	case contracts.LabelRosterSortSoonest, "":
		order = labelRosterOrderBySoonest
	case contracts.LabelRosterSortName:
		order = labelRosterOrderByName
	default:
		return nil, 0, fmt.Errorf("unknown roster sort %q", sort)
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
	if err := s.db.Raw(`SELECT COUNT(*) `+labelRosterFromSQL+` `+labelRosterWhereSQL, labelID).Scan(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count label roster: %w", err)
	}

	page, err := s.queryRoster(labelID, order, limit, offset)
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

// labelPlayerCandidates is how many embed-holding roster artists the player
// pick reads before the shape check in Go. More than one, so a few stored URLs
// the resolver would refuse cannot silence a label's player; bounded, so the
// pick never reads a whole large roster.
const labelPlayerCandidates = 10

// labelRosterHasEmbedSQL narrows labelRosterSQL to artists with a non-blank
// stored Bandcamp URL. Whether the URL can render is decided in Go by
// utils.IsResolvableBandcampURL, the mirror of the browser-side check, so the
// rule is not restated in SQL.
const labelRosterHasEmbedSQL = ` AND NULLIF(TRIM(artists.bandcamp_embed_url), '') IS NOT NULL`

// GetLabelPlayerArtist returns the roster artist whose Bandcamp page the label
// page plays: the first roster artist in labelRosterOrderBySoonest holding a
// URL the embed resolver will attempt. An artist with an upcoming show beats
// one without; among those without, the first by name wins. nil when none of the
// first labelPlayerCandidates artists with a stored URL qualifies, including for
// an unknown label, which has no roster.
func (s *LabelService) GetLabelPlayerArtist(labelID uint) (*contracts.LabelPlayerArtist, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	rows, err := s.readRosterRows(labelID, labelRosterHasEmbedSQL, labelRosterOrderBySoonest, labelPlayerCandidates, 0)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		embedURL := shared.DerefOrEmpty(r.BandcampEmbed)
		if !utils.IsResolvableBandcampURL(embedURL) {
			continue
		}
		return &contracts.LabelPlayerArtist{
			ID:               r.ID,
			Slug:             shared.DerefOrEmpty(r.Slug),
			Name:             r.Name,
			BandcampEmbedURL: embedURL,
			NextShow:         r.nextShow(),
		}, nil
	}
	return nil, nil
}

// queryRoster runs labelRosterSQL under order. limit 0 reads every row.
func (s *LabelService) queryRoster(labelID uint, order labelRosterOrder, limit, offset int) ([]*contracts.LabelArtistResponse, error) {
	rows, err := s.readRosterRows(labelID, "", order, limit, offset)
	if err != nil {
		return nil, err
	}

	out := make([]*contracts.LabelArtistResponse, len(rows))
	for i, r := range rows {
		out[i] = &contracts.LabelArtistResponse{
			ID:                r.ID,
			Slug:              shared.DerefOrEmpty(r.Slug),
			Name:              r.Name,
			City:              r.City,
			State:             r.State,
			UpcomingShowCount: r.UpcomingCount,
			NextShow:          r.nextShow(),
		}
	}
	return out, nil
}

// readRosterRows runs labelRosterSQL, narrowed by extraWhere (a constant
// " AND ..." fragment with no placeholders, or ""), under order. limit 0 reads
// every row.
func (s *LabelService) readRosterRows(labelID uint, extraWhere string, order labelRosterOrder, limit, offset int) ([]labelRosterArtistRow, error) {
	query := labelRosterSQL + extraWhere + ` ORDER BY ` + string(order)
	args := []any{labelID, labelID}
	if limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}

	var rows []labelRosterArtistRow
	if err := s.db.Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to get label roster: %w", err)
	}
	return rows, nil
}

// nextShow is the row's soonest upcoming show, or nil when it has none.
func (r labelRosterArtistRow) nextShow() *contracts.LabelArtistNextShow {
	if r.ShowID == nil {
		return nil
	}
	return &contracts.LabelArtistNextShow{
		ID:         *r.ShowID,
		Slug:       shared.DerefOrEmpty(r.ShowSlug),
		EventDate:  shared.DerefOrEmpty(r.NextShowDate),
		VenueName:  shared.DerefOrEmpty(r.VenueName),
		VenueSlug:  shared.DerefOrEmpty(r.VenueSlug),
		VenueCity:  shared.DerefOrEmpty(r.VenueCity),
		VenueState: shared.DerefOrEmpty(r.VenueState),
	}
}
