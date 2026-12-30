package catalog

import (
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/utils"
)

func identifyVenue(v *catalogm.Venue) utils.VenueIdentity {
	return utils.IdentifyVenue(v.Name, utils.VenuePlace{City: v.City, State: v.State, Country: derefString(v.Country)})
}

// findSameVenue returns the stored venue that a venue about to be created
// already is, or nil. CreateVenue and FindOrCreateVenue both ask it first; the
// data sync import does not, and looks up the exact name and city only. The
// stated name itself wins over another spelling of it, that over a name that
// differs by its city, and the oldest row over a newer one.
//
// venues is unique on (LOWER(name), LOWER(city)) with no state, so a venue of
// this very name in a same-named city elsewhere (Portland, ME and Portland, OR)
// is refused with ErrVenueExists: it is not this room, and a second row cannot
// be stored. An exact name whose region cannot be compared with the stored one
// is the stored venue.
func findSameVenue(db *gorm.DB, name string, place utils.VenuePlace) (*catalogm.Venue, error) {
	wanted := utils.IdentifyVenue(name, place)

	var exact []catalogm.Venue
	if err := db.Where("LOWER(name) = LOWER(?) AND LOWER(city) = LOWER(?)", name, place.City).Limit(1).Find(&exact).Error; err != nil {
		return nil, fmt.Errorf("failed to check existing venue: %w", err)
	}
	if len(exact) > 0 && wanted.SamePlace(identifyVenue(&exact[0])) {
		return &exact[0], nil
	}

	stored, err := venuesInCity(db, place.City)
	if err != nil {
		return nil, err
	}
	var otherSpelling *catalogm.Venue
	for i := range stored {
		id := identifyVenue(&stored[i])
		if !wanted.SameRoom(id) {
			continue
		}
		if wanted.SameSpelling(id) {
			return &stored[i], nil
		}
		if otherSpelling == nil {
			otherSpelling = &stored[i]
		}
	}
	if otherSpelling == nil && len(exact) > 0 {
		// "Mass." beside MA is not known to be another region, and the person who
		// names the show cannot settle it.
		if !wanted.InAnotherRegion(identifyVenue(&exact[0])) {
			return &exact[0], nil
		}
		return nil, apperrors.ErrVenueExists(exact[0].Name, strings.TrimSuffix(exact[0].City+", "+exact[0].State, ", "))
	}
	return otherSpelling, nil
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

// twinRow is a venue as the twin report reads it, with what it is compared by.
type twinRow struct {
	venue   contracts.PossibleTwinVenue
	id      utils.VenueIdentity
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
	// Two regions that cannot be compared are the pairs only a person can decide.
	oneCity := a.id.SamePlace(b.id) || a.id.SameCity(b.id) && !a.id.InAnotherRegion(b.id)
	oneAddress := a.address != "" && a.address == b.address
	switch {
	case a.id.SameName(b.id) && oneCity:
		return contracts.VenueTwinSameName
	case oneAddress && oneCity:
		return contracts.VenueTwinSameAddress
	case a.id.SimilarName(b.id) && oneCity:
		return contracts.VenueTwinSimilarName
	case !a.id.SameRegion(b.id):
		return ""
	case a.id.SameName(b.id):
		return contracts.VenueTwinOtherCity
	case oneAddress && strings.ContainsAny(a.address, "0123456789"):
		// Listed under a district and under its city. A street name alone, with
		// no number, is found in many towns.
		return contracts.VenueTwinAddressOtherCity
	}
	return ""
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
		rows[i] = twinRow{
			venue:   v.PossibleTwinVenue,
			id:      utils.IdentifyVenue(v.Name, utils.VenuePlace{City: v.City, State: v.State, Country: v.Country}),
			address: utils.VenueAddressKey(v.Address),
		}
	}
	return rows, nil
}
