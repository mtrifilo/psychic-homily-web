package catalog

import (
	"encoding/json"
	"fmt"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// labelTouringOrderSQL is the row order of both groups: the named show's start,
// then the artist's name, so two artists of one show sit together. It ends on
// the artist id, so it is total.
const labelTouringOrderSQL = `event_date ASC, show_id ASC, name ASC, artist_id ASC`

// labelTouringArtistsSQL reads both groups and every total in one statement, so
// they share one snapshot and one clock, whatever the roster size.
//
// bills holds one row per (roster artist, upcoming show), so an artist's row
// count is their show count, while shows are counted DISTINCT because a show
// can bill two roster artists. totals always has its one row, so a label with
// nothing booked reads as zeros and no artist.
//
// Placeholders: the bills; the ids of the near shows; near rows; everywhere rows.
var labelTouringArtistsSQL = `
	WITH bills AS (?),
	near_shows AS (?),
	marked AS (
		SELECT bills.*, near_shows.id IS NOT NULL AS is_near
		FROM bills LEFT JOIN near_shows ON near_shows.id = bills.show_id
	),
	totals AS (
		SELECT COUNT(DISTINCT show_id) AS total_shows,
		       COUNT(DISTINCT artist_id) AS total_artists,
		       ` + distinctCitiesSQL("marked") + ` AS total_cities,
		       COUNT(DISTINCT show_id) FILTER (WHERE is_near) AS near_shows,
		       COUNT(DISTINCT artist_id) FILTER (WHERE is_near) AS near_artists
		FROM marked
	),
	ranked AS (
		SELECT marked.artist_id, marked.show_id, marked.show_slug, marked.event_date, marked.local_date, marked.is_near,
		       artists.name, artists.slug,
		       COUNT(*) OVER (PARTITION BY marked.artist_id) AS show_count,
		       ROW_NUMBER() OVER (PARTITION BY marked.artist_id ORDER BY marked.event_date, marked.show_id) AS place,
		       ROW_NUMBER() OVER (PARTITION BY marked.artist_id, marked.is_near ORDER BY marked.event_date, marked.show_id) AS place_in_group
		FROM marked JOIN artists ON artists.id = marked.artist_id
	),
	near_picks AS (
		SELECT * FROM ranked WHERE is_near AND place_in_group = 1
		ORDER BY ` + labelTouringOrderSQL + ` LIMIT ?
	),
	everywhere_picks AS (
		SELECT * FROM ranked WHERE place = 1 AND artist_id NOT IN (SELECT artist_id FROM near_picks)
		ORDER BY ` + labelTouringOrderSQL + ` LIMIT ?
	),
	picks AS (
		SELECT true AS in_near, near_picks.* FROM near_picks
		UNION ALL
		SELECT false AS in_near, everywhere_picks.* FROM everywhere_picks
	)
	SELECT totals.*, picks.in_near, picks.artist_id, picks.name, picks.slug, picks.show_count,
	       picks.show_id, picks.show_slug, picks.local_date,
	       pv.venue_name, pv.venue_slug, pv.venue_city, pv.venue_state,
	       billed.names AS billed_names, COALESCE(billed.billed_count, 0) AS billed_count
	FROM totals
	LEFT JOIN picks ON true
	LEFT JOIN LATERAL ` + shared.PrimaryVenueLateralSQL(labelRosterVenueCols, "picks.show_id") + ` pv ON true
	LEFT JOIN LATERAL (
		SELECT COUNT(*) AS billed_count,
		       to_json((array_agg(artists.name ORDER BY sa.position, artists.id))[1:2])::text AS names
		FROM bills
		JOIN show_artists sa ON sa.show_id = bills.show_id AND sa.artist_id = bills.artist_id
		JOIN artists ON artists.id = bills.artist_id
		WHERE bills.show_id = picks.show_id AND bills.artist_id <> picks.artist_id
	) billed ON true
	ORDER BY picks.in_near DESC, picks.event_date ASC, picks.show_id ASC, picks.name ASC, picks.artist_id ASC`

type labelTouringArtistRow struct {
	TotalShows   int64   `gorm:"column:total_shows"`
	TotalArtists int64   `gorm:"column:total_artists"`
	TotalCities  int64   `gorm:"column:total_cities"`
	NearShows    int64   `gorm:"column:near_shows"`
	NearArtists  int64   `gorm:"column:near_artists"`
	InNear       *bool   `gorm:"column:in_near"`
	ArtistID     *uint   `gorm:"column:artist_id"`
	Name         *string `gorm:"column:name"`
	Slug         *string `gorm:"column:slug"`
	ShowCount    int     `gorm:"column:show_count"`
	ShowID       uint    `gorm:"column:show_id"`
	ShowSlug     *string `gorm:"column:show_slug"`
	LocalDate    *string `gorm:"column:local_date"`
	VenueName    *string `gorm:"column:venue_name"`
	VenueSlug    *string `gorm:"column:venue_slug"`
	VenueCity    *string `gorm:"column:venue_city"`
	VenueState   *string `gorm:"column:venue_state"`
	BilledNames  *string `gorm:"column:billed_names"`
	BilledCount  int     `gorm:"column:billed_count"`
}

func (r labelTouringArtistRow) artist() (contracts.LabelTouringArtist, error) {
	billedWith := []string{}
	if r.BilledNames != nil {
		if err := json.Unmarshal([]byte(*r.BilledNames), &billedWith); err != nil {
			return contracts.LabelTouringArtist{}, fmt.Errorf("failed to read billed-with names: %w", err)
		}
	}
	return contracts.LabelTouringArtist{
		ID:   *r.ArtistID,
		Slug: shared.DerefOrEmpty(r.Slug),
		Name: shared.DerefOrEmpty(r.Name),
		Show: contracts.LabelArtistNextShow{
			ID:         r.ShowID,
			Slug:       shared.DerefOrEmpty(r.ShowSlug),
			EventDate:  shared.DerefOrEmpty(r.LocalDate),
			VenueName:  shared.DerefOrEmpty(r.VenueName),
			VenueSlug:  shared.DerefOrEmpty(r.VenueSlug),
			VenueCity:  shared.DerefOrEmpty(r.VenueCity),
			VenueState: shared.DerefOrEmpty(r.VenueState),
		},
		OtherShowCount:  r.ShowCount - 1,
		BilledWithNames: billedWith,
		BilledWithCount: r.BilledCount,
	}, nil
}

// GetLabelTouringArtists implements contracts.LabelTouringArtistsReader.
func (s *LabelService) GetLabelTouringArtists(labelID uint, q contracts.LabelTouringArtistsQuery) (*contracts.LabelTouringArtistsResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if err := s.requireLabel(labelID); err != nil {
		return nil, err
	}

	bills := labelUpcomingBills(s.db, nil).
		Select(`roster.artist_id, shows.id AS show_id, shows.slug AS show_slug, shows.event_date, shows.city, shows.state,
			to_char(`+shared.VenueLocalDateSQL+`, 'YYYY-MM-DD') AS local_date`).
		Where("roster.label_id = ?", labelID)
	// An empty city filter would call every show near.
	near := s.db.Model(&catalogm.Show{}).Select("shows.id").Where("false")
	if len(q.NearCities) > 0 {
		near = labelUpcomingShows(s.db, &contracts.UpcomingShowsFilter{Cities: q.NearCities})(s.db.Model(&catalogm.Show{})).
			Select("shows.id").
			Where(labelRosterShowSQL, labelID)
	}

	var rows []labelTouringArtistRow
	if err := s.db.
		Raw(labelTouringArtistsSQL, bills, near, q.NearLimit, q.Limit).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to get label touring artists: %w", err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("label touring artists: the totals row is missing")
	}

	result := &contracts.LabelTouringArtistsResult{
		Near:         []contracts.LabelTouringArtist{},
		Everywhere:   []contracts.LabelTouringArtist{},
		NearArtists:  rows[0].NearArtists,
		NearShows:    rows[0].NearShows,
		TotalArtists: rows[0].TotalArtists,
		TotalShows:   rows[0].TotalShows,
		TotalCities:  rows[0].TotalCities,
	}
	for _, row := range rows {
		if row.ArtistID == nil {
			continue
		}
		artist, err := row.artist()
		if err != nil {
			return nil, err
		}
		if row.InNear != nil && *row.InNear {
			result.Near = append(result.Near, artist)
		} else {
			result.Everywhere = append(result.Everywhere, artist)
		}
	}
	return result, nil
}
