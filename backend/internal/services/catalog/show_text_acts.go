package catalog

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// The parts of a show that need no artist: the text-only names on its bill, its
// kind of night, and the rules for a show with no artist at all, which is known
// by its title.

// maxShowTextLength is the width, in characters, of the text act and night kind
// columns.
const maxShowTextLength = 255

// NormalizeShowTextActs trims the acts and refuses what the table would: a blank
// or too long name, a too long kind, a negative position, and one name twice on
// a bill whatever its case.
func NormalizeShowTextActs(acts []contracts.CreateShowTextAct) ([]contracts.CreateShowTextAct, error) {
	normalized := make([]contracts.CreateShowTextAct, len(acts))
	seen := make(map[string]bool, len(acts))
	for i, act := range acts {
		act.Name = strings.TrimSpace(act.Name)
		act.Kind = strings.TrimSpace(act.Kind)
		if act.Name == "" {
			return nil, apperrors.ErrShowValidationFailed(fmt.Sprintf("text_acts[%d].name is required", i))
		}
		if utf8.RuneCountInString(act.Name) > maxShowTextLength {
			return nil, apperrors.ErrShowValidationFailed(
				fmt.Sprintf("text_acts[%d].name must be %d characters or fewer", i, maxShowTextLength))
		}
		if utf8.RuneCountInString(act.Kind) > maxShowTextLength {
			return nil, apperrors.ErrShowValidationFailed(
				fmt.Sprintf("text_acts[%d].kind must be %d characters or fewer", i, maxShowTextLength))
		}
		if act.Position != nil && *act.Position < 0 {
			return nil, apperrors.ErrShowValidationFailed(
				fmt.Sprintf("text_acts[%d].position cannot be negative", i))
		}
		key := strings.ToLower(act.Name)
		if seen[key] {
			return nil, apperrors.ErrShowValidationFailed(
				fmt.Sprintf("text act '%s' is billed more than once", act.Name))
		}
		seen[key] = true
		normalized[i] = act
	}
	return normalized, nil
}

// ValidateShowNightKind refuses a kind of night too long for its column.
func ValidateShowNightKind(kind string) error {
	if utf8.RuneCountInString(strings.TrimSpace(kind)) > maxShowTextLength {
		return apperrors.ErrShowValidationFailed(
			fmt.Sprintf("night_kind must be %d characters or fewer", maxShowTextLength))
	}
	return nil
}

// replaceShowTextActs makes acts, already normalized, the text-only names on the
// show's bill, beside artistCount artists.
func replaceShowTextActs(tx *gorm.DB, showID uint, acts []contracts.CreateShowTextAct, artistCount int) error {
	if err := tx.Where("show_id = ?", showID).Delete(&catalogm.ShowTextAct{}).Error; err != nil {
		return fmt.Errorf("failed to delete existing show text acts: %w", err)
	}
	if len(acts) == 0 {
		return nil
	}

	rows := make([]catalogm.ShowTextAct, len(acts))
	for i, act := range acts {
		// Past every place on the bill, which PlaceShowTextActs reads as last.
		position := math.MaxInt32
		if act.Position != nil {
			position = *act.Position
		}
		rows[i] = catalogm.ShowTextAct{
			ShowID:   showID,
			ActName:  act.Name,
			ActKind:  utils.NilIfEmpty(act.Kind),
			Position: position,
		}
	}
	// Stable, so acts that state the same place, or none, keep the order given.
	slices.SortStableFunc(rows, func(a, b catalogm.ShowTextAct) int { return a.Position - b.Position })
	rows = shared.PlaceShowTextActs(rows, artistCount)

	if err := tx.Create(&rows).Error; err != nil {
		return fmt.Errorf("failed to create show text acts: %w", err)
	}
	return nil
}

// loadShowTextActResponses reads one show's text acts for a response that lists
// artistCount artists.
func loadShowTextActResponses(db *gorm.DB, showID uint, artistCount int) ([]contracts.ShowTextActResponse, error) {
	byShow, err := shared.BatchLoadShowTextActs(db, []uint{showID})
	if err != nil {
		return nil, err
	}
	return shared.ShowTextActResponses(byShow[showID], artistCount), nil
}

// textActsForShows reads a page's text acts, and degrades as fetchBillsForShows
// does: a failed read logs and leaves the names out rather than failing the page.
func (s *ShowService) textActsForShows(showIDs []uint) map[uint][]catalogm.ShowTextAct {
	byShow, err := shared.BatchLoadShowTextActs(s.db, showIDs)
	if err != nil {
		log.Printf("WARN textActsForShows: show_ids=%v: %v", showIDs, err)
	}
	return byShow
}

// ShowSlugName is the name a show's slug opens with: its headliner, or its title
// when no artist is on the bill.
func ShowSlugName(headliner, title string) string {
	if headliner != "" {
		return headliner
	}
	if title = strings.TrimSpace(title); title != "" {
		return title
	}
	return "unknown"
}

// requireArtistOrTitle refuses a show that nothing would name. A text-only name
// does not count as an artist.
func requireArtistOrTitle(artistCount int, title string) error {
	if artistCount == 0 && strings.TrimSpace(title) == "" {
		return apperrors.ErrShowArtistOrTitleRequired()
	}
	return nil
}

// checkDuplicateTitleAtVenues refuses a show with no artist that repeats a night
// already listed: same venue, same venue-local date, same title whatever its
// case. The show it repeats can be of any status and can have artists, as the
// headliner guard's can.
//
// No constraint backs this rule, so the locks are what serialize two saves of
// one night. They are held to the end of the transaction, and the check runs
// after them, so the second save sees the first.
//
// It runs after the show's venues are written, because only then is every venue
// an id. showID is the show being saved, which is not a duplicate of itself.
func checkDuplicateTitleAtVenues(tx *gorm.DB, showID uint, title string, eventDate time.Time, venueIDs []uint) error {
	keys := make([]int64, 0, len(venueIDs))
	for _, venueID := range venueIDs {
		keys = append(keys, fnvHash(fmt.Sprintf("show-title|%d|%s", venueID, foldShowTitle(title))))
	}
	// One order for every save, so two saves at the same venues cannot deadlock.
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", key).Error; err != nil {
			return fmt.Errorf("failed to acquire advisory lock: %w", err)
		}
	}

	var venues []catalogm.Venue
	if err := tx.Where("id IN ?", venueIDs).Order("id").Find(&venues).Error; err != nil {
		return fmt.Errorf("failed to load venues for duplicate check: %w", err)
	}
	message, existingShowID, err := FindDuplicateTitle(tx, showID, title, eventDate, venues)
	if err != nil {
		return err
	}
	if message != "" {
		return apperrors.ErrShowDuplicate(existingShowID, errors.New(message))
	}
	return nil
}

// FindDuplicateTitle is checkDuplicateTitleAtVenues' predicate, from the show to
// a finished message and the id of the show it repeats ("" and 0 for none). The
// import preview and the data sync read it too, so they answer as a create does.
func FindDuplicateTitle(db *gorm.DB, showID uint, title string, eventDate time.Time, venues []catalogm.Venue) (string, uint, error) {
	for _, venue := range venues {
		var rows []struct {
			ID        uint
			EventDate time.Time
		}
		// Two instants on one local day are less than 26 hours apart. The date
		// itself is compared below, in the venue's own zone.
		if err := db.Table("shows").
			Select("shows.id, shows.event_date").
			Joins("JOIN show_venues ON show_venues.show_id = shows.id").
			Where("show_venues.venue_id = ? AND shows.id <> ?", venue.ID, showID).
			Where("shows.event_date > ? AND shows.event_date < ?",
				eventDate.Add(-26*time.Hour), eventDate.Add(26*time.Hour)).
			Where("LOWER(TRIM(shows.title)) = LOWER(?)", strings.TrimSpace(title)).
			Order("shows.id").
			Scan(&rows).Error; err != nil {
			return "", 0, fmt.Errorf("failed to check for a show with the same title: %w", err)
		}
		localDate := venueRowLocalDate(eventDate, venue.Timezone, venue.State)
		for _, row := range rows {
			if venueRowLocalDate(row.EventDate, venue.Timezone, venue.State) == localDate {
				return fmt.Sprintf("'%s' is already listed at venue '%s' on %s",
					strings.TrimSpace(title), venue.Name, localDate), row.ID, nil
			}
		}
	}
	return "", 0, nil
}

// showIdentityChange says which parts of what identifies a show a save changed.
type showIdentityChange struct {
	title, when, bill, venues bool
}

// checkShowIdentity applies to an updated show, inside the update's transaction
// and after its writes, the two rules a create applies to one with no artist: it
// needs a title, and that title is listed once per venue and night.
//
// Each rule runs only when the save changed what it reads. A stored show can
// break either (an import or a merge writes below this service), and a form that
// sends every field back with one edited must not be refused for it.
func checkShowIdentity(tx *gorm.DB, show *catalogm.Show, change showIdentityChange) error {
	if change == (showIdentityChange{}) {
		return nil
	}
	var artistCount int64
	if err := tx.Model(&catalogm.ShowArtist{}).Where("show_id = ?", show.ID).Count(&artistCount).Error; err != nil {
		return fmt.Errorf("failed to count show artists: %w", err)
	}
	if change.title || change.bill {
		if err := requireArtistOrTitle(int(artistCount), show.Title); err != nil {
			return err
		}
	}
	if artistCount > 0 || strings.TrimSpace(show.Title) == "" {
		return nil
	}
	var venueIDs []uint
	if err := tx.Model(&catalogm.ShowVenue{}).
		Where("show_id = ?", show.ID).Pluck("venue_id", &venueIDs).Error; err != nil {
		return fmt.Errorf("failed to read show venues: %w", err)
	}
	return checkDuplicateTitleAtVenues(tx, show.ID, show.Title, show.EventDate, venueIDs)
}

// venuesOfTargets reads the existing venues a create request names. A venue the
// create would add has no shows, so it is absent rather than an error.
func venuesOfTargets(db *gorm.DB, targets []venueDedupTarget) ([]catalogm.Venue, error) {
	var venues []catalogm.Venue
	for _, target := range targets {
		query := db.Where("LOWER(name) = LOWER(?) AND LOWER(city) = LOWER(?)", target.name, target.city)
		if target.id != nil {
			query = db.Where("id = ?", *target.id)
		}
		var found []catalogm.Venue
		if err := query.Find(&found).Error; err != nil {
			return nil, fmt.Errorf("failed to load venues for duplicate check: %w", err)
		}
		venues = append(venues, found...)
	}
	return venues, nil
}

func foldShowTitle(title string) string {
	return strings.ToLower(strings.TrimSpace(title))
}

// WriteShowTextActsTx puts the text-only names on the bill of a show written
// outside ShowService, under the same rules a create applies.
func WriteShowTextActsTx(tx *gorm.DB, showID uint, acts []contracts.CreateShowTextAct, artistCount int) error {
	normalized, err := NormalizeShowTextActs(acts)
	if err != nil {
		return err
	}
	return replaceShowTextActs(tx, showID, normalized, artistCount)
}

// moveShowTextActs moves the text-only names on one show's bill to the end of
// another's, for a merge that is about to delete the first. A name the winner
// already bills, as text or as an artist, is left to go with the loser.
func moveShowTextActs(tx *gorm.DB, winnerID, loserID uint) (moved, skipped int64, err error) {
	var onLoser int64
	if err := tx.Model(&catalogm.ShowTextAct{}).Where("show_id = ?", loserID).Count(&onLoser).Error; err != nil {
		return 0, 0, fmt.Errorf("show_text_acts: %w", err)
	}
	if onLoser == 0 {
		return 0, 0, nil
	}
	// The winner's bill holds this many acts, so the offset puts every moved name
	// after it; PlaceShowTextActs closes any gap on read.
	res := tx.Exec(`
		UPDATE show_text_acts l
		SET show_id = @winner,
		    position = l.position
		             + (SELECT COUNT(*) FROM show_artists WHERE show_id = @winner)
		             + (SELECT COALESCE(MAX(position) + 1, 0) FROM show_text_acts WHERE show_id = @winner)
		WHERE l.show_id = @loser
		  AND NOT EXISTS (
		        SELECT 1 FROM show_text_acts w
		        WHERE w.show_id = @winner AND LOWER(w.act_name) = LOWER(l.act_name))
		  AND NOT EXISTS (
		        SELECT 1 FROM show_artists sa
		        JOIN artists a ON a.id = sa.artist_id
		        WHERE sa.show_id = @winner AND LOWER(a.name) = LOWER(l.act_name))
	`, sql.Named("winner", winnerID), sql.Named("loser", loserID))
	if res.Error != nil {
		return 0, 0, fmt.Errorf("show_text_acts: %w", res.Error)
	}
	return res.RowsAffected, onLoser - res.RowsAffected, nil
}
