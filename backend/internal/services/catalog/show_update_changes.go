package catalog

import (
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
)

// changedShowColumns returns the entries of updates that would change the
// stored row. An entry whose value the row already holds is dropped, so a save
// that restates the row reaches GORM with an empty map, writes nothing, and
// leaves updated_at where it was. updated_at is the sitemap's lastmod for a
// show, so it moves only when a column actually changes.
//
// The comparison is against the stored value exactly, not against how the page
// renders it: writing "" over NULL is a change, because it changes the row.
// Any column showColumnHolds does not recognise is kept, so a column added to
// showUpdatesToMap and forgotten here still writes; the cost of forgetting is a
// spurious updated_at move, never a lost edit.
func changedShowColumns(show *catalogm.Show, updates map[string]interface{}) map[string]interface{} {
	changed := make(map[string]interface{}, len(updates))
	for column, value := range updates {
		if !showColumnHolds(show, column, value) {
			changed[column] = value
		}
	}
	return changed
}

// showColumnHolds reports whether writing value to column would leave the
// stored row as it is. The value types are the ones showUpdatesToMap puts in
// the map; a value of any other type reports false. A typed nil pointer is a
// clear and holds only over NULL. A price with more precision than the
// DECIMAL(10,2) column keeps reports false and writes; the column rounds it.
func showColumnHolds(show *catalogm.Show, column string, value interface{}) bool {
	switch column {
	case "title":
		v, ok := value.(string)
		return ok && v == show.Title
	case "event_date":
		v, ok := value.(time.Time)
		return ok && sameStoredInstant(v, show.EventDate)
	case "doors_at":
		return timePtrHolds(value, show.DoorsAt)
	case "music_at":
		return timePtrHolds(value, show.MusicAt)
	case "city":
		return stringHolds(value, show.City)
	case "state":
		return stringHolds(value, show.State)
	case "age_requirement":
		return stringHolds(value, show.AgeRequirement)
	case "description":
		return stringHolds(value, show.Description)
	case "ticket_url":
		return stringHolds(value, show.TicketURL)
	case "price":
		v, ok := value.(*float64)
		return ok && floatPtrEq(v, show.Price)
	case "door_price":
		v, ok := value.(*float64)
		return ok && floatPtrEq(v, show.DoorPrice)
	case "image_url":
		v, ok := value.(*string)
		return ok && strPtrEq(v, show.ImageURL)
	case "night_kind":
		v, ok := value.(*string)
		return ok && strPtrEq(v, show.NightKind)
	case "is_party_night":
		v, ok := value.(bool)
		return ok && v == show.IsPartyNight
	}
	return false
}

// sameStoredInstant compares an incoming instant with one read back from a
// TIMESTAMPTZ column, which keeps microseconds. Anything finer in the incoming
// value is lost on write, so instants less than a microsecond apart are the
// same stored value.
func sameStoredInstant(incoming, stored time.Time) bool {
	d := incoming.Sub(stored)
	return d > -time.Microsecond && d < time.Microsecond
}

// timePtrHolds compares a nullable time entry (a typed nil means clear) with
// the stored nullable column.
func timePtrHolds(value interface{}, stored *time.Time) bool {
	v, ok := value.(*time.Time)
	if !ok {
		return false
	}
	if v == nil || stored == nil {
		return v == nil && stored == nil
	}
	return sameStoredInstant(*v, *stored)
}

// stringHolds compares a plain string entry with a nullable text column. The
// entry always writes a non-NULL value, so it holds only when the column is
// non-NULL and equal.
func stringHolds(value interface{}, stored *string) bool {
	v, ok := value.(string)
	return ok && stored != nil && *stored == v
}

// showRelations is the part of a show's bill and venue rows its page renders:
// which artists play, in what order, in what role, which text-only names are
// beside them, and at which venues. A side the caller did not ask to read stays
// nil on both snapshots and so compares equal.
type showRelations struct {
	bill     []showBillRow
	textActs []showTextActRow
	venueIDs []uint
}

type showTextActRow struct {
	ActName  string
	ActKind  string
	Position int
}

type showBillRow struct {
	ArtistID uint
	Position int
	SetType  string
}

// loadShowRelations reads the bill and/or venue rows of a show in a canonical
// order, so two reads of the same rows compare equal.
func loadShowRelations(tx *gorm.DB, showID uint, readVenues, readBill, readTextActs bool) (showRelations, error) {
	var rel showRelations
	if readBill {
		rel.bill = []showBillRow{}
		if err := tx.Model(&catalogm.ShowArtist{}).
			Select("artist_id", "position", "COALESCE(set_type, '') AS set_type").
			Where("show_id = ?", showID).
			Order("position, artist_id").
			Scan(&rel.bill).Error; err != nil {
			return rel, fmt.Errorf("failed to read show bill: %w", err)
		}
	}
	if readTextActs {
		var artistCount int64
		if err := tx.Model(&catalogm.ShowArtist{}).Where("show_id = ?", showID).Count(&artistCount).Error; err != nil {
			return rel, fmt.Errorf("failed to count show artists: %w", err)
		}
		byShow, err := shared.BatchLoadShowTextActs(tx, []uint{showID})
		if err != nil {
			return rel, err
		}
		// The places a reader sees: a stored one can differ and mean the same.
		for _, act := range shared.PlaceShowTextActs(byShow[showID], int(artistCount)) {
			rel.textActs = append(rel.textActs, showTextActRow{
				ActName: act.ActName, ActKind: shared.DerefOrEmpty(act.ActKind), Position: act.Position,
			})
		}
	}
	if readVenues {
		rel.venueIDs = []uint{}
		if err := tx.Model(&catalogm.ShowVenue{}).
			Where("show_id = ?", showID).
			Order("venue_id").
			Pluck("venue_id", &rel.venueIDs).Error; err != nil {
			return rel, fmt.Errorf("failed to read show venues: %w", err)
		}
	}
	return rel, nil
}

func (r showRelations) equal(other showRelations) bool {
	return slices.Equal(r.bill, other.bill) &&
		slices.Equal(r.textActs, other.textActs) &&
		slices.Equal(r.venueIDs, other.venueIDs)
}

// stampShowUpdatedAt moves the show's updated_at to now. Bill and venue rows
// carry no timestamp, so this stamp is the only record that they changed.
func stampShowUpdatedAt(tx *gorm.DB, show *catalogm.Show) error {
	now := time.Now()
	if err := tx.Model(&catalogm.Show{}).Where("id = ?", show.ID).Update("updated_at", now).Error; err != nil {
		return fmt.Errorf("failed to stamp show updated_at: %w", err)
	}
	show.UpdatedAt = now
	return nil
}
