package catalog

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm/clause"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

const (
	// RadioSearchMinQueryRunes is the shortest trimmed query that searches.
	// Counted in runes so a two-character query in a multibyte script searches
	// like a two-letter one. A shorter query answers two empty lists, and it
	// must never reach the LIKE patterns: an empty term would match every row.
	RadioSearchMinQueryRunes = 2
	// RadioSearchDefaultLimit and RadioSearchMaxLimit bound each list.
	RadioSearchDefaultLimit = 5
	RadioSearchMaxLimit     = 20
)

// radioSearchMatchRankSQL ranks how well a name column matches the query:
// 0 the name equals it, 1 the name starts with it, 2 the name contains it,
// 3 none of these (for a show, a match on the host name only). Case-insensitive.
// Binds three values, in order: the term, its prefix pattern, its substring
// pattern (see radioSearchTerms.matchRankArgs). column MUST be a compile-time
// literal; it is interpolated unparameterized.
func radioSearchMatchRankSQL(column string) string {
	return fmt.Sprintf(`CASE
		WHEN LOWER(%[1]s) = LOWER(?) THEN 0
		WHEN LOWER(%[1]s) LIKE LOWER(?) THEN 1
		WHEN LOWER(%[1]s) LIKE LOWER(?) THEN 2
		ELSE 3
	END`, column)
}

// The show ranking is these three rank expressions plus radioShowSearchOrderSQL,
// which sorts searchShows' columns by them: service state, then shows with a
// visible aired episode before shows without, then match quality
// (radioSearchMatchRankSQL), then the most recently aired, then name and id so
// the order is fully determined. The LIMIT applies to this order. Changing the
// ranking means editing only this block.
var radioShowLifecycleRankSQL = fmt.Sprintf(
	`CASE rsh.lifecycle_state WHEN '%s' THEN 0 WHEN '%s' THEN 1 WHEN '%s' THEN 2 ELSE 3 END`,
	catalogm.RadioLifecycleActive, catalogm.RadioLifecycleDormant, catalogm.RadioLifecycleRetired,
)

const (
	radioShowAiredRankSQL   = `CASE WHEN latest.air_date IS NULL THEN 1 ELSE 0 END`
	radioShowSearchOrderSQL = `lifecycle_rank, aired_rank, match_rank, latest_air_date DESC NULLS LAST, name ASC, id ASC`
)

// radioSearchTerms holds one trimmed query and the LIKE patterns built from
// it. Wildcards in the query are escaped, so % and _ match literally.
type radioSearchTerms struct {
	term      string
	prefix    string
	substring string
}

func newRadioSearchTerms(term string) radioSearchTerms {
	return radioSearchTerms{
		term:      term,
		prefix:    shared.LikePrefixPattern(term),
		substring: shared.LikePattern(term),
	}
}

// matchRankArgs are the binds for radioSearchMatchRankSQL, in its order.
func (t radioSearchTerms) matchRankArgs() []interface{} {
	return []interface{}{t.term, t.prefix, t.substring}
}

// normalizeRadioSearchQuery trims the query and reports whether it can search:
// long enough, and text Postgres accepts. A NUL byte or invalid UTF-8 would
// fail the query with an encoding error, and no name can hold one, so such a
// query is answered like a short one.
func normalizeRadioSearchQuery(query string) (string, bool) {
	term := strings.TrimSpace(query)
	if authm.PostgresRejectsText(term) {
		return term, false
	}
	return term, utf8.RuneCountInString(term) >= RadioSearchMinQueryRunes
}

// clampRadioSearchLimit maps a requested limit onto [1, RadioSearchMaxLimit],
// with a non-positive value meaning the default.
func clampRadioSearchLimit(limit int) int {
	if limit < 1 {
		return RadioSearchDefaultLimit
	}
	return min(limit, RadioSearchMaxLimit)
}

// SearchRadio finds stations by name, and shows by name or host name, for the
// site search. Every station and show is searchable: the public radio pages
// hide neither by state (the dial lists every station, a station page lists
// every show, retired ones included). Each list is ranked and cut to limit in
// SQL; both are non-nil.
func (s *RadioService) SearchRadio(query string, limit int) (*contracts.RadioSearchResponse, error) {
	resp := &contracts.RadioSearchResponse{
		Stations: []contracts.RadioSearchStation{},
		Shows:    []contracts.RadioSearchShow{},
	}
	term, ok := normalizeRadioSearchQuery(query)
	if !ok {
		return resp, nil
	}
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	terms := newRadioSearchTerms(term)
	limit = clampRadioSearchLimit(limit)

	stations, err := s.searchStations(terms, limit)
	if err != nil {
		return nil, err
	}
	shows, err := s.searchShows(terms, limit, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	resp.Stations = stations
	resp.Shows = shows
	return resp, nil
}

// searchStations returns stations whose name contains the term, ordered by
// match quality, then name, then id.
func (s *RadioService) searchStations(terms radioSearchTerms, limit int) ([]contracts.RadioSearchStation, error) {
	var stations []catalogm.RadioStation
	err := s.db.Preload("Network").
		Where("LOWER(name) LIKE LOWER(?)", terms.substring).
		Order(clause.OrderBy{Expression: clause.Expr{
			SQL:  radioSearchMatchRankSQL("name") + ", name ASC, id ASC",
			Vars: terms.matchRankArgs(),
		}}).
		Limit(limit).
		Find(&stations).Error
	if err != nil {
		return nil, fmt.Errorf("failed to search radio stations: %w", err)
	}

	results := make([]contracts.RadioSearchStation, len(stations))
	for i, st := range stations {
		var network *contracts.RadioNetworkInfo
		if st.Network != nil {
			network = &contracts.RadioNetworkInfo{
				Slug:       st.Network.Slug,
				Name:       st.Network.Name,
				IsFlagship: st.IsFlagship,
			}
		}
		results[i] = contracts.RadioSearchStation{
			ID:            st.ID,
			Slug:          st.Slug,
			Name:          st.Name,
			City:          st.City,
			State:         st.State,
			LogoURL:       st.LogoURL,
			BroadcastType: st.BroadcastType,
			FrequencyMHz:  st.FrequencyMHz,
			Network:       network,
		}
	}
	return results, nil
}

// searchShows returns shows whose name or host name contains the term, in
// radioShowSearchOrderSQL order.
//
// latest_air_date is the show's latest VISIBLE aired episode, chosen as
// ListShows chooses it: airedEpisodeVisibleSQL paired with the station-local
// aired-by-today bound, latest first by episodeLatestFirstOrderSQL. The bound
// resolves each row's own station zone (stationTimezoneJoinSQL), because the
// results span stations in different zones. episode_count is the full count,
// upcoming placeholders included, as on ListShows.
func (s *RadioService) searchShows(terms radioSearchTerms, limit int, now time.Time) ([]contracts.RadioSearchShow, error) {
	query := fmt.Sprintf(`
SELECT id, slug, name, host_name, image_url, lifecycle_state,
	station_id, station_slug, station_name, latest_air_date,
	(SELECT COUNT(*) FROM radio_episodes ec WHERE ec.show_id = ranked.id) AS episode_count
FROM (
	SELECT rsh.id, rsh.slug, rsh.name, rsh.host_name, rsh.image_url, rsh.lifecycle_state,
		rst.id AS station_id, rst.slug AS station_slug, rst.name AS station_name,
		latest.air_date AS latest_air_date,
		%s AS lifecycle_rank,
		%s AS aired_rank,
		%s AS match_rank
	FROM radio_shows rsh
	JOIN radio_stations rst ON rst.id = rsh.station_id
	%s
	LEFT JOIN LATERAL (
		SELECT re.air_date
		FROM radio_episodes re
		WHERE re.show_id = rsh.id AND %s AND %s
		ORDER BY %s
		LIMIT 1
	) latest ON TRUE
	WHERE LOWER(rsh.name) LIKE LOWER(?) OR LOWER(rsh.host_name) LIKE LOWER(?)
) ranked
ORDER BY %s
LIMIT ?`,
		radioShowLifecycleRankSQL, radioShowAiredRankSQL, radioSearchMatchRankSQL("rsh.name"),
		stationTimezoneJoinSQL,
		stationLocalAiredDateBoundSQL("re."), airedEpisodeVisibleSQL("re."),
		episodeLatestFirstOrderSQL("re."),
		radioShowSearchOrderSQL,
	)

	// Binds in placeholder order: the match rank, the date bound and the
	// visibility gate (one "now" each), the two WHERE patterns, the limit.
	args := terms.matchRankArgs()
	args = append(args, now, now, terms.substring, terms.substring, limit)

	type row struct {
		ID             uint    `gorm:"column:id"`
		Slug           string  `gorm:"column:slug"`
		Name           string  `gorm:"column:name"`
		HostName       *string `gorm:"column:host_name"`
		ImageURL       *string `gorm:"column:image_url"`
		LifecycleState string  `gorm:"column:lifecycle_state"`
		StationID      uint    `gorm:"column:station_id"`
		StationSlug    string  `gorm:"column:station_slug"`
		StationName    string  `gorm:"column:station_name"`
		LatestAirDate  *string `gorm:"column:latest_air_date"`
		EpisodeCount   int64   `gorm:"column:episode_count"`
	}
	var rows []row
	if err := s.db.Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to search radio shows: %w", err)
	}

	results := make([]contracts.RadioSearchShow, len(rows))
	for i, r := range rows {
		var latest *string
		if r.LatestAirDate != nil {
			d := normalizeDate(*r.LatestAirDate)
			latest = &d
		}
		results[i] = contracts.RadioSearchShow{
			ID:             r.ID,
			Slug:           r.Slug,
			Name:           r.Name,
			HostName:       r.HostName,
			StationID:      r.StationID,
			StationSlug:    r.StationSlug,
			StationName:    r.StationName,
			LifecycleState: r.LifecycleState,
			EpisodeCount:   r.EpisodeCount,
			LatestAirDate:  latest,
			ImageURL:       r.ImageURL,
		}
	}
	return results, nil
}
