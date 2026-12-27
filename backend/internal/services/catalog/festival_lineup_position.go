package catalog

import (
	"fmt"
	"slices"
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

// misplaced counts the rows a place puts the act on the wrong side of, the
// rows that matter most first: timed acts of the same day, timed acts of other
// days, untimed acts.
type misplaced [3]int

func (s lineupSlot) misplacedRank(act lineupSlot) int {
	switch {
	case s.SetSeconds == nil:
		return 2
	case compareLineupDays(s.Day, act.Day) != 0:
		return 1
	}
	return 0
}

// playsAfter reports whether the row belongs after act, which has a set time.
// Equal times leave the row first; an untimed act is last in its day.
func (s lineupSlot) playsAfter(act lineupSlot) bool {
	if day := compareLineupDays(s.Day, act.Day); day != 0 {
		return day > 0
	}
	return s.SetSeconds == nil || s.playsAt() > act.playsAt()
}

// setTimePlace is the index in rows that act, which has a set time, goes
// before; len(rows) is the end. rows are in position order.
//
// The place is the last of those with the fewest misplaced rows, compared rank
// by rank. In an ordered lineup that is the act's exact place. The rows need
// not be in order (an edited set time does not move its act, and positions may
// restart each day): then the rows out of place are outvoted by the others.
//
// Only the act's own group counts, headliners or everyone else, because
// headliners read first whatever their position. With no act in its group yet
// every row counts, so that the act is in place if its level changes.
func setTimePlace(rows []lineupSlot, act lineupSlot) int {
	hasGroup := false
	for _, row := range rows {
		if row.IsHeadliner == act.IsHeadliner {
			hasGroup = true
			break
		}
	}
	counts := func(row lineupSlot) bool { return !hasGroup || row.IsHeadliner == act.IsHeadliner }

	// Before every row, the misplaced ones are those that belong before act.
	var current misplaced
	for _, row := range rows {
		if counts(row) && !row.playsAfter(act) {
			current[row.misplacedRank(act)]++
		}
	}
	place, fewest := 0, current
	for i, row := range rows {
		if counts(row) {
			if row.playsAfter(act) {
				current[row.misplacedRank(act)]++
			} else {
				current[row.misplacedRank(act)]--
			}
		}
		if slices.Compare(current[:], fewest[:]) <= 0 {
			place, fewest = i+1, current
		}
	}
	return place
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

// lockLineupRows locks the festival_artists rows whose column holds one of ids,
// in row id order. Every transaction that changes several lineup rows takes them this way
// first: an UPDATE or DELETE locks rows in whatever order it finds them, so two
// such transactions could each hold a row the other wants.
//
// The full order is festival, then artists and venues, then lineup rows. A
// merge takes no festival lock.
func lockLineupRows(tx *gorm.DB, column string, ids ...uint) error {
	var locked []uint
	err := tx.Model(&catalogm.FestivalArtist{}).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("? IN ?", clause.Column{Name: column}, ids).
		Order("id").
		Pluck("id", &locked).Error
	if err != nil {
		return fmt.Errorf("failed to lock the lineup rows: %w", err)
	}
	return nil
}

// lockLineupParents locks the artist and the venue a new lineup row will point
// at, 0 and nil when it has none. A merge locks its artists or venues and then
// their lineup rows. The insert locks its artist and venue too, for its foreign
// keys, so an add takes them before it locks or writes any lineup row: taken
// after, an add and a merge could each wait for the other. A missing parent
// locks nothing and is left for the caller to refuse.
func lockLineupParents(tx *gorm.DB, artistID uint, venueID *uint) error {
	if artistID != 0 {
		if err := tx.Exec("SELECT 1 FROM artists WHERE id = ? FOR KEY SHARE", artistID).Error; err != nil {
			return fmt.Errorf("failed to lock the act's artist: %w", err)
		}
	}
	if venueID != nil {
		if err := tx.Exec("SELECT 1 FROM venues WHERE id = ? FOR KEY SHARE", *venueID).Error; err != nil {
			return fmt.Errorf("failed to lock the act's venue: %w", err)
		}
	}
	return nil
}

// makeRoomBySetTime needs the act's artist and venue locked; see lockLineupParents.
func makeRoomBySetTime(tx *gorm.DB, festival *catalogm.Festival, row *catalogm.FestivalArtist) (int, error) {
	// Edits, removals and merges do not take the festival lock. The rows are
	// locked in a statement of their own because a query that both sorts by
	// position and locks can return rows in the order they had before it waited.
	if err := lockLineupRows(tx, "festival_id", festival.ID); err != nil {
		return 0, err
	}

	var rows []lineupSlot
	err := tx.Raw(`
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
