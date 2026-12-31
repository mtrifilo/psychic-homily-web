package catalog

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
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

// NormalizeShowNightKind trims a kind of night to what its column holds, nil for
// a blank one, and refuses one too long for it.
func NormalizeShowNightKind(kind string) (*string, error) {
	kind = strings.TrimSpace(kind)
	if utf8.RuneCountInString(kind) > maxShowTextLength {
		return nil, apperrors.ErrShowValidationFailed(
			fmt.Sprintf("night_kind must be %d characters or fewer", maxShowTextLength))
	}
	return utils.NilIfEmpty(kind), nil
}

// replaceShowTextActs makes acts, already normalized, the text-only names on the
// show's bill.
func replaceShowTextActs(tx *gorm.DB, showID uint, acts []contracts.CreateShowTextAct) error {
	if err := tx.Where("show_id = ?", showID).Delete(&catalogm.ShowTextAct{}).Error; err != nil {
		return fmt.Errorf("failed to delete existing show text acts: %w", err)
	}
	_, err := insertShowTextActs(tx, showID, acts)
	return err
}

// insertShowTextActs puts acts, already normalized, on the bill of a show that
// has no text-only names yet. A name the show bills as an artist is not kept. A
// stated place is stored as stated, also past the end of the bill, so it holds
// when artists are added. It returns the stored rows in bill order.
func insertShowTextActs(tx *gorm.DB, showID uint, acts []contracts.CreateShowTextAct) ([]catalogm.ShowTextAct, error) {
	if len(acts) == 0 {
		return nil, nil
	}

	rows := make([]catalogm.ShowTextAct, len(acts))
	for i, act := range acts {
		position := catalogm.ShowTextActLast
		if act.Position != nil {
			position = min(*act.Position, catalogm.ShowTextActLast-1)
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

	if err := tx.Create(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to create show text acts: %w", err)
	}
	dropped, err := dropTextActsBilledAsArtists(tx, showID)
	if err != nil || dropped == 0 {
		return rows, err
	}
	byShow, err := shared.BatchLoadShowTextActs(tx, []uint{showID})
	return byShow[showID], err
}

// openingTextActs are the names among acts, normalized, whose place is first on
// the bill. More than one can state it: when the first of them leaves the bill as
// an artist, the next one opens it.
func openingTextActs(acts []contracts.CreateShowTextAct) []string {
	var names []string
	for _, act := range acts {
		if act.Position != nil && *act.Position == 0 {
			names = append(names, act.Name)
		}
	}
	return names
}

// storedOpeningTextActs is openingTextActs for the names a show has stored.
func storedOpeningTextActs(tx *gorm.DB, showID uint) ([]string, error) {
	var names []string
	if err := tx.Model(&catalogm.ShowTextAct{}).Where("show_id = ? AND position = 0", showID).
		Pluck("act_name", &names).Error; err != nil {
		return nil, fmt.Errorf("failed to read the opening text acts: %w", err)
	}
	return names, nil
}

// billUnderTextActs returns artists as a bill that one of openers, text-only
// names, opens: no headliner is inferred, since the first artist is not first on
// it. An opener that is one of the artists leaves the bill
// (dropTextActsBilledAsArtists), so it does not count.
//
// The database compares the names, as it does where an artist is found by name
// and where the text-only name is dropped, so the three agree.
func billUnderTextActs(tx *gorm.DB, artists []contracts.CreateShowArtist, openers []string) ([]contracts.CreateShowArtist, error) {
	if len(openers) == 0 || len(artists) == 0 {
		return artists, nil
	}
	ids, names := []int64{}, []string{}
	for _, artist := range artists {
		if artist.ID != nil {
			ids = append(ids, int64(*artist.ID))
		} else {
			names = append(names, artist.Name)
		}
	}
	var opens bool
	if err := tx.Raw(`
		SELECT EXISTS (
			SELECT 1 FROM unnest(?::text[]) AS opener(name)
			WHERE NOT EXISTS (SELECT 1 FROM artists a WHERE a.id = ANY(?::bigint[]) AND LOWER(a.name) = LOWER(opener.name))
			  AND NOT EXISTS (SELECT 1 FROM unnest(?::text[]) AS billed(name) WHERE LOWER(billed.name) = LOWER(opener.name))
		)
	`, pq.Array(openers), pq.Array(ids), pq.Array(names)).Scan(&opens).Error; err != nil {
		return nil, fmt.Errorf("failed to match the opening text acts to artists: %w", err)
	}
	if !opens {
		return artists, nil
	}
	return suppressPositionInference(artists), nil
}

// dropTextActsBilledAsArtists removes the text-only names a show also bills as
// artists, whatever their case. The artist wins: one performer is on the bill
// once, and as the entry that links.
//
// A create, an update, an import and a show merge run it. An artist merge runs
// dropTextActsNamingArtist.
func dropTextActsBilledAsArtists(tx *gorm.DB, showID uint) (int64, error) {
	dropped, err := deleteTextActsWhere(tx, "t.show_id = ?", showID)
	return int64(len(dropped)), err
}

// dropTextActsNamingArtist is dropTextActsBilledAsArtists for every show that
// bills one artist, for an artist merge. Where the dropped name opened the bill,
// the bill was stored without a headliner (billUnderTextActs). If the artist is
// now first on it, and it still names no headliner, the artist becomes the
// headliner. A support role somebody stated for the artist stands.
func dropTextActsNamingArtist(tx *gorm.DB, artistID uint) error {
	dropped, err := deleteTextActsWhere(tx, "sa.artist_id = ?", artistID)
	if err != nil {
		return err
	}
	var opened []uint
	for _, act := range dropped {
		if act.Position == 0 {
			opened = append(opened, act.ShowID)
		}
	}
	if len(opened) == 0 {
		return nil
	}
	if err := tx.Exec(`
		UPDATE show_artists sa
		SET set_type = ?
		WHERE sa.artist_id = ? AND sa.show_id IN ? AND sa.set_type = ?
		  AND NOT EXISTS (
		        SELECT 1 FROM show_artists o
		        WHERE o.show_id = sa.show_id
		          AND (o.set_type = ? OR (o.position, o.artist_id) < (sa.position, sa.artist_id)))
		  AND NOT EXISTS (
		        SELECT 1 FROM show_text_acts t WHERE t.show_id = sa.show_id AND t.position = 0)
	`, contracts.SetTypeHeadliner, artistID, opened, contracts.SetTypeDefault, contracts.SetTypeHeadliner).Error; err != nil {
		return fmt.Errorf("failed to bill the merged artist as headliner: %w", err)
	}
	return nil
}

// deleteTextActsWhere removes the text-only names that match an artist on the same
// bill and returns them. It takes a condition the calling code writes as a literal.
func deleteTextActsWhere(tx *gorm.DB, condition string, id uint) ([]catalogm.ShowTextAct, error) {
	var dropped []catalogm.ShowTextAct
	if err := tx.Raw(`
		DELETE FROM show_text_acts t
		USING show_artists sa
		JOIN artists a ON a.id = sa.artist_id
		WHERE sa.show_id = t.show_id AND `+condition+`
		  AND LOWER(a.name) = LOWER(t.act_name)
		RETURNING t.show_id, t.position
	`, id).Scan(&dropped).Error; err != nil {
		return nil, fmt.Errorf("failed to drop text acts billed as artists: %w", err)
	}
	return dropped, nil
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

// maxSlugTitleLength bounds the title in a slug, in characters. shows.slug holds
// 255 bytes, and the date, the venue's name and a counter share them, while a
// title has no limit of its own.
const maxSlugTitleLength = 100

// ShowSlugName is the name a show's slug opens with: its headliner, or its title
// when no artist is on the bill.
func ShowSlugName(headliner, title string) string {
	if headliner != "" {
		return headliner
	}
	if title = strings.TrimSpace(title); title != "" {
		runes := []rune(title)
		return string(runes[:min(len(runes), maxSlugTitleLength)])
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

// CheckDuplicateTitleAtVenues refuses a show with no artist that repeats a night
// already listed: same venue, same venue-local date, same title whatever its
// case. The show it repeats can have artists. A rejected one is not listed, so it
// does not count, and a private one counts only against show.SubmittedBy: nobody
// else can see what blocks them. A caller acting for somebody else than the
// submitter leaves that field nil.
//
// No constraint backs this rule, so the locks are what serialize two saves of
// one night. They are held to the end of the transaction, and the check runs
// after them, so the second save sees the first.
//
// It runs after the show's venues are written, because only then is every venue
// an id. Of show it reads the id, the title, the date and the submitter, which a
// caller may set to values not stored yet.
func CheckDuplicateTitleAtVenues(tx *gorm.DB, show *catalogm.Show) error {
	venues, err := showRooms(tx, show.ID)
	if err != nil {
		return err
	}
	keys := make([]int64, 0, len(venues))
	for _, venue := range venues {
		keys = append(keys, fnvHash(fmt.Sprintf("show-title|%d|%s", venue.ID, foldShowTitle(show.Title))))
	}
	if err := takeAdvisoryLocks(tx, keys); err != nil {
		return err
	}
	message, existingShowID, err := duplicateTitleAtVenues(tx, show, venues)
	if err != nil {
		return err
	}
	if message != "" {
		return apperrors.ErrShowTitleDuplicate(existingShowID, errors.New(message))
	}
	return nil
}

// FindDuplicateTitle asks what CheckDuplicateTitleAtVenues does for a show with
// no artist that is not stored yet, at the venues a create request names. The
// import preview and the data sync read it, so they answer as a create does, but
// for a private copy of the person asking, which they do not know of. It returns a finished message and the id of the show the title repeats, "" and 0
// for none.
func FindDuplicateTitle(db *gorm.DB, title string, eventDate time.Time, requested []contracts.CreateShowVenue) (string, uint, error) {
	var venues []catalogm.Venue
	for _, target := range venueDedupTargets(requested) {
		query := db.Where("LOWER(name) = LOWER(?)", target.name)
		switch {
		case target.id != nil:
			query = db.Where("id = ?", *target.id)
		case target.city != "":
			// An imported venue can lack a city, which would match no venue.
			query = query.Where("LOWER(city) = LOWER(?)", target.city)
		}
		// A venue the create would add has no shows, so finding none is no error.
		var found []catalogm.Venue
		if err := query.Find(&found).Error; err != nil {
			return "", 0, fmt.Errorf("failed to load venues for duplicate check: %w", err)
		}
		venues = append(venues, found...)
	}
	return duplicateTitleAtVenues(db, &catalogm.Show{Title: title, EventDate: eventDate}, venues)
}

// duplicateTitleAtVenues is the predicate behind both. show is the one being
// saved, which is not a duplicate of itself. Its id is 0 before it is stored.
func duplicateTitleAtVenues(db *gorm.DB, show *catalogm.Show, venues []catalogm.Venue) (string, uint, error) {
	title, eventDate := strings.TrimSpace(show.Title), show.EventDate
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
			Where("show_venues.venue_id = ? AND shows.id <> ?", venue.ID, show.ID).
			Where("shows.event_date > ? AND shows.event_date < ?",
				eventDate.Add(-26*time.Hour), eventDate.Add(26*time.Hour)).
			Where("LOWER(TRIM(shows.title)) = LOWER(?)", title).
			Where("(shows.status NOT IN ? OR (shows.status = ? AND shows.submitted_by = ?))",
				[]catalogm.ShowStatus{catalogm.ShowStatusPrivate, catalogm.ShowStatusRejected},
				catalogm.ShowStatusPrivate, show.SubmittedBy).
			Order("shows.id").
			Scan(&rows).Error; err != nil {
			return "", 0, fmt.Errorf("failed to check for a show with the same title: %w", err)
		}
		localDate := venueRowLocalDate(eventDate, venue.Timezone, venue.State)
		for _, row := range rows {
			if venueRowLocalDate(row.EventDate, venue.Timezone, venue.State) == localDate {
				return fmt.Sprintf("'%s' is already listed at venue '%s' on %s",
					title, venue.Name, localDate), row.ID, nil
			}
		}
	}
	return "", 0, nil
}

// checkShowIdentity applies to an updated show, inside the update's transaction
// and after its writes, the two rules a create applies to one with no artist: it
// needs a title, and that title is listed once per venue and night.
//
// Each rule runs only when the save changed what it reads. A stored show can
// break either (an import or a merge writes below this service), and a form that
// sends every field back with one edited must not be refused for it.
//
// nameChanged is a change of the title or the bill, nightChanged one of the date
// or the venues.
func checkShowIdentity(tx *gorm.DB, show *catalogm.Show, nameChanged, nightChanged bool) error {
	untitled := strings.TrimSpace(show.Title) == ""
	if !nameChanged && (!nightChanged || untitled) {
		return nil
	}
	var artistCount int64
	if err := tx.Model(&catalogm.ShowArtist{}).Where("show_id = ?", show.ID).Count(&artistCount).Error; err != nil {
		return fmt.Errorf("failed to count show artists: %w", err)
	}
	if artistCount > 0 {
		return nil
	}
	if untitled {
		return apperrors.ErrShowArtistOrTitleRequired()
	}
	return CheckDuplicateTitleAtVenues(tx, show)
}

// checkGoingPublic refuses a hidden show with no artist whose night is listed. No
// private copy counts, its submitter's included.
func checkGoingPublic(tx *gorm.DB, show catalogm.Show) error {
	show.SubmittedBy = nil
	return checkShowIdentity(tx, &show, false, true)
}

func foldShowTitle(title string) string {
	return strings.ToLower(strings.TrimSpace(title))
}

// WriteShowTextActsTx puts the text-only names on the bill of a show just
// inserted outside ShowService, under the same rules a create applies.
func WriteShowTextActsTx(tx *gorm.DB, showID uint, acts []contracts.CreateShowTextAct) error {
	normalized, err := NormalizeShowTextActs(acts)
	if err != nil {
		return err
	}
	_, err = insertShowTextActs(tx, showID, normalized)
	return err
}

// moveShowTextActs moves the text-only names on one show's bill to the end of
// another's, for a merge that is about to delete the first and has moved its
// artists. A name the winner already bills, as text or as an artist, is left to
// go with the loser. A name of the winner's that arrived as one of the loser's
// artists goes too, and counts as skipped.
func moveShowTextActs(tx *gorm.DB, winnerID, loserID uint) (moved, skipped int64, err error) {
	replaced, err := dropTextActsBilledAsArtists(tx, winnerID)
	if err != nil {
		return 0, 0, err
	}
	var onLoser int64
	if err := tx.Model(&catalogm.ShowTextAct{}).Where("show_id = ?", loserID).Count(&onLoser).Error; err != nil {
		return 0, 0, fmt.Errorf("show_text_acts: %w", err)
	}
	if onLoser == 0 {
		return 0, replaced, nil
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
	return res.RowsAffected, onLoser - res.RowsAffected + replaced, nil
}
