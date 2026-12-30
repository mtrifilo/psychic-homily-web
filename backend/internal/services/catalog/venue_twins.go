package catalog

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/utils"
)

func venuePlace(v *catalogm.Venue) utils.VenuePlace {
	return utils.VenuePlace{City: v.City, State: v.State, Country: derefString(v.Country)}
}

// findSameVenue returns the stored venue that a venue about to be created
// already is, or nil. Every path that creates a venue from a name asks it
// first. The stated name itself wins over another spelling of it, that over a
// name that differs by its city, and the oldest row over a newer one.
//
// venues is unique on (LOWER(name), LOWER(city)) with no state, so a venue of
// this very name in a same-named city elsewhere (Portland, ME and Portland, OR)
// is refused with ErrVenueExists: it is not this room, and a second row cannot
// be stored.
func findSameVenue(db *gorm.DB, name string, place utils.VenuePlace) (*catalogm.Venue, error) {
	stored, err := venuesInCity(db, place.City)
	if err != nil {
		return nil, err
	}
	roomKey, spelling := utils.VenueRoomKey(name, place), utils.VenueSpellingKey(name)
	var best, elsewhere *catalogm.Venue
	bestRank := 0
	for i := range stored {
		v := &stored[i]
		sameName := strings.EqualFold(v.Name, name) && strings.EqualFold(v.City, place.City)
		if !utils.SameVenuePlace(venuePlace(v), place) {
			if sameName {
				elsewhere = v
			}
			continue
		}
		rank := 0
		switch {
		case sameName:
			rank = 3
		case roomKey == "" || utils.VenueRoomKey(v.Name, venuePlace(v)) != roomKey:
			continue
		case utils.VenueSpellingKey(v.Name) == spelling:
			rank = 2
		default:
			rank = 1
		}
		if rank > bestRank {
			best, bestRank = v, rank
		}
	}
	if best == nil && elsewhere != nil {
		return nil, apperrors.ErrVenueExists(elsewhere.Name, strings.TrimSuffix(elsewhere.City+", "+elsewhere.State, ", "))
	}
	return best, nil
}

// venuesInCity reads the venues of a city under every spelling of its name that
// is stored, oldest first.
func venuesInCity(db *gorm.DB, city string) ([]catalogm.Venue, error) {
	var cities []string
	if err := db.Model(&catalogm.Venue{}).Distinct().Pluck("city", &cities).Error; err != nil {
		return nil, fmt.Errorf("failed to read venue cities: %w", err)
	}
	key := utils.VenueCityKey(city)
	cities = slices.DeleteFunc(cities, func(c string) bool {
		return !strings.EqualFold(c, city) && (key == "" || utils.VenueCityKey(c) != key)
	})
	if len(cities) == 0 {
		return nil, nil
	}
	var venues []catalogm.Venue
	if err := db.Where("city IN ?", cities).Order("id").Find(&venues).Error; err != nil {
		return nil, fmt.Errorf("failed to read the venues of a city: %w", err)
	}
	return venues, nil
}

// asShowVenueError words a refused venue for the client that submitted a show.
func asShowVenueError(err error) error {
	var venueErr *apperrors.VenueError
	if errors.As(err, &venueErr) && venueErr.Code == apperrors.CodeVenueExists {
		return apperrors.ErrShowValidationFailed(venueErr.Message)
	}
	return fmt.Errorf("failed to find or create venue: %w", err)
}

// twinRow is a venue as the twin report reads it, with its comparison keys.
type twinRow struct {
	venue   contracts.PossibleTwinVenue
	place   utils.VenuePlace
	city    string
	words   []string
	roomKey string
	address string
}

// PossibleVenueTwins lists every pair of stored venues that may be one room, the
// surest reason first. It reports and changes nothing: whether to merge a pair
// is a person's decision, because most rooms at one address are different rooms.
func (s *VenueService) PossibleVenueTwins() ([]contracts.PossibleVenueTwins, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	rows, err := s.twinRows()
	if err != nil {
		return nil, err
	}

	pairs := []contracts.PossibleVenueTwins{}
	for i := range rows {
		for j := i + 1; j < len(rows); j++ {
			if reason := twinReason(&rows[i], &rows[j]); reason != "" {
				pairs = append(pairs, contracts.PossibleVenueTwins{Reason: reason, First: rows[i].venue, Second: rows[j].venue})
			}
		}
	}
	slices.SortStableFunc(pairs, func(a, b contracts.PossibleVenueTwins) int {
		return slices.Index(contracts.VenueTwinReasons, a.Reason) - slices.Index(contracts.VenueTwinReasons, b.Reason)
	})
	return pairs, nil
}

func twinReason(a, b *twinRow) string {
	sameRoom := a.roomKey != "" && a.roomKey == b.roomKey
	if a.city != b.city || !utils.SameVenuePlace(a.place, b.place) {
		if sameRoom && utils.SameVenueRegion(a.place, b.place) {
			return contracts.VenueTwinOtherCity
		}
		return ""
	}
	switch {
	case sameRoom:
		return contracts.VenueTwinSameName
	case a.address != "" && a.address == b.address:
		return contracts.VenueTwinSameAddress
	case containsEveryWord(a.words, b.words) || containsEveryWord(b.words, a.words):
		return contracts.VenueTwinSimilarName
	}
	return ""
}

func containsEveryWord(words, all []string) bool {
	words = utils.WithoutArticle(words)
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		if !slices.Contains(all, w) {
			return false
		}
	}
	return true
}

func (s *VenueService) twinRows() ([]twinRow, error) {
	var stored []struct {
		contracts.PossibleTwinVenue
		Country string
	}
	err := s.db.Raw(`
		SELECT v.id, v.name, v.city, v.state, COALESCE(v.country, '') AS country,
		       COALESCE(v.address, '') AS address, v.verified,
		       EXISTS (SELECT 1 FROM source_configs sc
		                WHERE sc.entity_type = 'venue' AND sc.entity_id = v.id) AS has_calendar_source,
		       (SELECT COUNT(*) FROM show_venues sv WHERE sv.venue_id = v.id) AS show_count
		  FROM venues v
		 ORDER BY v.id`).Scan(&stored).Error
	if err != nil {
		return nil, fmt.Errorf("failed to read venues for the twin report: %w", err)
	}
	rows := make([]twinRow, len(stored))
	for i, v := range stored {
		place := utils.VenuePlace{City: v.City, State: v.State, Country: v.Country}
		words := utils.VenueRoomWords(v.Name, place)
		rows[i] = twinRow{
			venue: v.PossibleTwinVenue, place: place, city: utils.VenueCityKey(v.City),
			words: words, roomKey: utils.VenueNameKey(words), address: utils.VenueSpellingKey(v.Address),
		}
	}
	return rows, nil
}
