package catalog

import (
	"fmt"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// A label's upcoming shows are defined here once: labelUpcomingShows picks the
// shows and labelRosterBillSQL ties a show to the labels whose roster it bills.
// The label page's list and every count printed beside a label build from the
// pair, so a count cannot disagree with the list it announces.

// labelRosterBillSQL is a show's bill narrowed to rostered artists, one row per
// (artist, label). Roster means artist_labels: a release on the label does not
// put its artist on the roster. It ends on a WHERE, so a caller may append AND
// conditions.
const labelRosterBillSQL = `FROM show_artists label_sa
	JOIN artist_labels label_al ON label_al.artist_id = label_sa.artist_id
	WHERE label_sa.show_id = shows.id`

// labelRosterShowSQL keeps a show when any billed artist is on the label's
// roster. Binds the label id.
const labelRosterShowSQL = `EXISTS (SELECT 1 ` + labelRosterBillSQL + ` AND label_al.label_id = ?)`

// labelRosterArtistShowSQL is labelRosterShowSQL for one named roster artist.
// Binds the label id, then the artist id.
const labelRosterArtistShowSQL = `EXISTS (SELECT 1 ` + labelRosterBillSQL + ` AND label_al.label_id = ? AND label_al.artist_id = ?)`

// distinctCitiesSQL counts the places among a relation's city and state columns.
// A row with no city names no place and is not counted. A NULL state and an
// empty one are the same place, which COALESCE makes one pair.
func distinctCitiesSQL(relation string) string {
	return `COUNT(DISTINCT (` + relation + `.city, COALESCE(` + relation + `.state, ''))) FILTER (WHERE COALESCE(` + relation + `.city, '') <> '')`
}

// labelUpcomingShows narrows a shows query to the shows that count as upcoming
// for a label, before any label is named: the upcoming list's own predicates
// (approved, venue-local day not yet passed, the optional city filter), and not
// cancelled.
func labelUpcomingShows(db *gorm.DB, filters *contracts.UpcomingShowsFilter) func(*gorm.DB) *gorm.DB {
	upcoming := upcomingShowPredicates(db, false, filters, contracts.ShowCalendarWindow{})
	return func(query *gorm.DB) *gorm.DB {
		return upcoming(query).Where(shared.UncancelledShowPredicateSQL("shows"))
	}
}

// labelUpcomingBills is the upcoming shows of every label at once, one row per
// (label, roster artist, show), as roster.label_id, roster.artist_id and shows.
// A show billing two artists of one label has two rows for it, so a show count
// over this must be COUNT(DISTINCT shows.id).
func labelUpcomingBills(db *gorm.DB, filters *contracts.UpcomingShowsFilter) *gorm.DB {
	return labelUpcomingShows(db, filters)(db.Model(&catalogm.Show{})).
		Joins(`JOIN LATERAL (SELECT label_al.label_id, label_sa.artist_id ` + labelRosterBillSQL + `) roster ON true`)
}

// labelUpcomingCounts selects label_id and show_count for every label with an
// upcoming show.
func labelUpcomingCounts(db *gorm.DB, filters *contracts.UpcomingShowsFilter) *gorm.DB {
	return labelUpcomingBills(db, filters).
		Select("roster.label_id, COUNT(DISTINCT shows.id) AS show_count").
		Group("roster.label_id")
}

// labelListArtistLimit is how many artists a label list row names.
const labelListArtistLimit = 3

// labelListUpcomingSQL reads the upcoming show count and the named artists of a
// set of labels in one statement, whatever the size of the set or its rosters.
//
// The artists are the head of the label page's own roster order
// (labelRosterOrderBySoonest), which puts the playing ones first. A label with
// upcoming shows names only the ones playing; one without names its first by
// name. A label with an empty roster has no row.
// Placeholders: labelUpcomingBills projected as label_id, artist_id, show_id and
// event_date; label ids; artists per label.
const labelListUpcomingSQL = `
	WITH bills AS (?),
	counts AS (
		SELECT label_id, COUNT(DISTINCT show_id) AS show_count FROM bills GROUP BY label_id
	),
	u AS (
		SELECT label_id, artist_id, MIN(event_date) AS next_show_at FROM bills GROUP BY label_id, artist_id
	),
	ranked AS (
		SELECT al.label_id, artists.id, artists.slug, artists.name, u.next_show_at,
		       ROW_NUMBER() OVER (PARTITION BY al.label_id ORDER BY ` + string(labelRosterOrderBySoonest) + `) AS place
		` + labelRosterFromSQL + `
		LEFT JOIN u ON u.label_id = al.label_id AND u.artist_id = al.artist_id
		WHERE al.label_id IN ?
	)
	SELECT ranked.label_id, COALESCE(counts.show_count, 0) AS show_count,
	       ranked.id, ranked.slug, ranked.name
	FROM ranked
	LEFT JOIN counts ON counts.label_id = ranked.label_id
	WHERE ranked.place <= ? AND (ranked.next_show_at IS NOT NULL OR counts.label_id IS NULL)
	ORDER BY ranked.label_id, ranked.place`

// fillLabelListUpcoming sets UpcomingShowCount and Artists on every row.
func fillLabelListUpcoming(db *gorm.DB, rows []*contracts.LabelListResponse) error {
	if len(rows) == 0 {
		return nil
	}
	labelIDs := make([]uint, len(rows))
	byID := make(map[uint]*contracts.LabelListResponse, len(rows))
	for i, row := range rows {
		row.UpcomingShowCount = new(int)
		row.Artists = []contracts.LabelListArtist{}
		labelIDs[i] = row.ID
		byID[row.ID] = row
	}

	bills := labelUpcomingBills(db, nil).
		Select("roster.label_id, roster.artist_id, shows.id AS show_id, shows.event_date").
		Where("roster.label_id IN ?", labelIDs)
	var picks []struct {
		LabelID   uint    `gorm:"column:label_id"`
		ShowCount int     `gorm:"column:show_count"`
		ID        uint    `gorm:"column:id"`
		Slug      *string `gorm:"column:slug"`
		Name      string  `gorm:"column:name"`
	}
	if err := db.Raw(labelListUpcomingSQL, bills, labelIDs, labelListArtistLimit).Scan(&picks).Error; err != nil {
		return fmt.Errorf("failed to read label upcoming figures: %w", err)
	}
	for _, p := range picks {
		row := byID[p.LabelID]
		*row.UpcomingShowCount = p.ShowCount
		row.Artists = append(row.Artists, contracts.LabelListArtist{
			ID: p.ID, Slug: shared.DerefOrEmpty(p.Slug), Name: p.Name,
		})
	}
	return nil
}

// GetLabelNearShowCounts implements contracts.LabelNearShowCountsReader.
func (s *LabelService) GetLabelNearShowCounts(labelIDs []uint, cities []contracts.CityStateFilter) ([]contracts.LabelNearShowCount, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	counts := []contracts.LabelNearShowCount{}
	// An empty city filter would count shows everywhere.
	if len(labelIDs) == 0 || len(cities) == 0 {
		return counts, nil
	}
	if err := labelUpcomingCounts(s.db, &contracts.UpcomingShowsFilter{Cities: cities}).
		Where("roster.label_id IN ?", labelIDs).
		Order("roster.label_id ASC").
		Scan(&counts).Error; err != nil {
		return nil, fmt.Errorf("failed to count label near shows: %w", err)
	}
	return counts, nil
}
