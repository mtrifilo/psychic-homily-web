package catalog

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// festivalDayStartHour is the hour a festival day starts. A set time before it
// is after midnight: it belongs to the end of the day the act is listed under,
// not to the start. The ingest guide and the extraction prompt name the same
// hour.
const festivalDayStartHour = 6

const secondsPerHour = 60 * 60

// lineupSlot is what decides a lineup row's place in a set-time edition.
type lineupSlot struct {
	ID          uint
	IsHeadliner bool
	Position    int
	Day         *string // YYYY-MM-DD; nil when the day is not known
	SetSeconds  *int    // seconds after 00:00 as stored; nil with no set time
}

// playsAt is the slot's start in seconds, with a set after midnight counted
// past the end of its day. Only for a slot with a set time.
func (s lineupSlot) playsAt() int {
	if *s.SetSeconds < festivalDayStartHour*secondsPerHour {
		return *s.SetSeconds + 24*secondsPerHour
	}
	return *s.SetSeconds
}

// compareLineupDays orders two days, a day that is not known after every known
// one, which is where the festival page lists it.
func compareLineupDays(a, b *string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return strings.Compare(*a, *b)
}

// setTimePlace is the index in rows that act, which has a set time, goes
// before; len(rows) is the end. rows are in position order.
//
// The act is compared with its own group, headliners or everyone else, because
// headliners read first whatever their position. With no act in its group yet
// it is compared with every row, so that it is in place if its level changes.
//
// On a day with timed acts it goes before the first that plays later, else
// after the last timed one. An untimed act never decides the place of a timed
// one there. On any other day it goes before that day's untimed acts or the
// next day's acts, whichever come first, else after the days before it.
func setTimePlace(rows []lineupSlot, act lineupSlot) int {
	hasGroup := false
	for _, row := range rows {
		if row.IsHeadliner == act.IsHeadliner {
			hasGroup = true
			break
		}
	}

	firstLaterSet, lastSet, firstAfter, lastEarlierDay := -1, -1, -1, -1
	for i, row := range rows {
		if hasGroup && row.IsHeadliner != act.IsHeadliner {
			continue
		}
		day := compareLineupDays(row.Day, act.Day)
		switch {
		case day < 0:
			lastEarlierDay = i
		case day == 0 && row.SetSeconds != nil:
			lastSet = i
			if firstLaterSet < 0 && row.playsAt() > act.playsAt() {
				firstLaterSet = i
			}
		case firstAfter < 0:
			firstAfter = i
		}
	}

	switch {
	case firstLaterSet >= 0:
		return firstLaterSet
	case lastSet >= 0:
		return lastSet + 1
	case firstAfter >= 0:
		return firstAfter
	}
	return lastEarlierDay + 1
}

// openPosition is the position for a row inserted before rows[index], and how
// far rows[index:] must move up to stay after it (0 when there is a gap).
// The position is strictly between its neighbours', since a shared one would
// leave the order to the names.
func openPosition(rows []lineupSlot, index int) (position, shift int) {
	switch {
	case index > 0:
		position = rows[index-1].Position + 1
	case len(rows) > 0:
		position = min(0, rows[0].Position)
	}
	if index < len(rows) {
		shift = max(0, position+1-rows[index].Position)
	}
	return position, shift
}

// makeRoomForLineupRow returns the position a new lineup row gets, moving later
// rows when its place is taken. tx must hold the festival's row lock.
//
// A given position is kept and moves nothing. Without one:
//   - an "unknown" edition uses 0, since its lineup reads A to Z whatever the
//     positions say;
//   - a "set_time" edition puts an act that has a set time where setTimePlace
//     says;
//   - otherwise the act goes after the current last position, so it never jumps
//     ahead of the known order.
//
// Rows already in the lineup keep their order among themselves.
func makeRoomForLineupRow(tx *gorm.DB, festival *catalogm.Festival, row *catalogm.FestivalArtist, given *int) (int, error) {
	if given != nil {
		return *given, nil
	}
	if festival.LineupOrder == catalogm.FestivalLineupOrderUnknown {
		return 0, nil
	}
	if festival.LineupOrder == catalogm.FestivalLineupOrderSetTime && row.SetTime != nil {
		return makeRoomBySetTime(tx, festival, row)
	}

	var next int
	err := tx.Model(&catalogm.FestivalArtist{}).
		Where("festival_id = ?", festival.ID).
		Select("COALESCE(MAX(position), -1) + 1").
		Scan(&next).Error
	if err != nil {
		return 0, fmt.Errorf("failed to read the lineup's last position: %w", err)
	}
	return next, nil
}

func makeRoomBySetTime(tx *gorm.DB, festival *catalogm.Festival, row *catalogm.FestivalArtist) (int, error) {
	// Edits, removals and artist merges do not take the festival lock. The rows
	// are locked in a statement of their own because a query that both sorts and
	// locks can return rows in the order they had before it waited.
	var locked []uint
	err := tx.Model(&catalogm.FestivalArtist{}).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("festival_id = ?", festival.ID).
		Order("id").
		Pluck("id", &locked).Error
	if err != nil {
		return 0, fmt.Errorf("failed to lock the lineup: %w", err)
	}

	var rows []lineupSlot
	err = tx.Raw(`
		SELECT fa.id, fa.billing_tier = 'headliner' AS is_headliner, fa.position,
			TO_CHAR(fa.day_date, 'YYYY-MM-DD') AS day,
			EXTRACT(EPOCH FROM fa.set_time)::int AS set_seconds
		FROM festival_artists fa
		LEFT JOIN artists a ON a.id = fa.artist_id
		WHERE fa.festival_id = ?
		ORDER BY fa.position ASC, `+festivalLineupTiebreakSQL, festival.ID).Scan(&rows).Error
	if err != nil {
		return 0, fmt.Errorf("failed to read the lineup's set times: %w", err)
	}

	// Postgres reads the time, so it means here what it will mean once stored.
	var seconds int
	if err := tx.Raw(`SELECT EXTRACT(EPOCH FROM CAST(? AS time))::int`, *row.SetTime).Scan(&seconds).Error; err != nil {
		return 0, fmt.Errorf("failed to read the set time: %w", err)
	}
	act := lineupSlot{
		IsHeadliner: row.BillingTier == catalogm.BillingTierHeadliner,
		Day:         row.DayDate,
		SetSeconds:  &seconds,
	}

	// A one-day festival has only one day an undated act can be on.
	if start := formatDateString(festival.StartDate); start == formatDateString(festival.EndDate) {
		if act.Day == nil {
			act.Day = &start
		}
		for i := range rows {
			if rows[i].Day == nil {
				rows[i].Day = &start
			}
		}
	}

	index := setTimePlace(rows, act)
	position, shift := openPosition(rows, index)
	if shift > 0 {
		later := make([]uint, 0, len(rows)-index)
		for _, r := range rows[index:] {
			later = append(later, r.ID)
		}
		err := tx.Model(&catalogm.FestivalArtist{}).
			Where("id IN ?", later).
			Update("position", gorm.Expr("position + ?", shift)).Error
		if err != nil {
			return 0, fmt.Errorf("failed to move later lineup rows: %w", err)
		}
	}
	return position, nil
}
