package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/services/mbtool"
)

// namesOnCard is how many credits the site's list of releases names on an album,
// an artist with two roles twice. With more, ReleaseCard.tsx says "Various
// Artists" in their place.
const namesOnCard = 3

// printEffects tells what people would see besides the credits themselves.
func printEffects(out *bytes.Buffer, tx *gorm.DB, p plan) error {
	if len(p.Changes) == 0 {
		return nil
	}
	doc, err := json.Marshal(p.Changes)
	if err != nil {
		return err
	}
	if p.Kind == mbtool.KindUndo {
		return printPlayersLeft(out, tx, string(doc))
	}
	fmt.Fprintln(out, "Release alerts: none. No credit is added to a roundup of new releases.")
	for _, print := range []func(*bytes.Buffer, *gorm.DB, string) error{printFeeds, printFilters, printPlays, printUnnamed} {
		if err := print(out, tx, string(doc)); err != nil {
			return err
		}
	}
	return nil
}

// printFeeds counts the albums that the credits bring into the private feeds of
// people who follow the artists. A feed goes by when an album was added to the
// site, so it needs no write to show one.
func printFeeds(out *bytes.Buffer, tx *gorm.DB, changes string) error {
	var n struct{ Albums, Artists int }
	if err := tx.Raw(`
SELECT count(DISTINCT v.release_id) AS albums, count(DISTINCT v.artist_id) AS artists
FROM `+rowsOfPlan+`
JOIN releases r ON r.id = v.release_id AND r.created_at >= ?
WHERE EXISTS (SELECT 1 FROM user_bookmarks b WHERE b.entity_id = v.artist_id AND b.entity_type = ? AND b.action = ?)`,
		changes, time.Now().UTC().Add(-engagement.FollowsActivityWindow), engagementm.BookmarkEntityArtist, engagementm.BookmarkActionFollow).Scan(&n).Error; err != nil {
		return fmt.Errorf("counting the feeds: %w", err)
	}
	fmt.Fprintf(out, `Private feeds of followed artists that a reader opens: %d of these albums were added to the site within
the feed's %d days and get a credit of an artist somebody follows (%d artists), so they can show there.
`, n.Albums, int(engagement.FollowsActivityWindow.Hours()/24), n.Artists)
	return nil
}

// printFilters counts the notification filters on labels that match an artist only
// with the credits. A filter takes the labels of an artist's albums and
// the labels the artist is signed to.
func printFilters(out *bytes.Buffer, tx *gorm.DB, changes string) error {
	var n struct{ Filters, Artists int }
	if err := tx.Raw(`
SELECT count(DISTINCT f.id) AS filters, count(DISTINCT v.artist_id) AS artists
FROM `+rowsOfPlan+`
JOIN release_labels rl ON rl.release_id = v.release_id
JOIN notification_filters f ON f.is_active AND rl.label_id = ANY(f.label_ids)
WHERE NOT EXISTS (SELECT 1 FROM artist_labels al WHERE al.artist_id = v.artist_id AND al.label_id = ANY(f.label_ids))
  AND NOT EXISTS (SELECT 1 FROM artist_releases ar JOIN release_labels had ON had.release_id = ar.release_id
      WHERE ar.artist_id = v.artist_id AND had.label_id = ANY(f.label_ids))`, changes).Scan(&n).Error; err != nil {
		return fmt.Errorf("counting the notification filters: %w", err)
	}
	fmt.Fprintf(out, "Notification filters on a label that match later shows of more artists: %d (%d artists)\n", n.Filters, n.Artists)
	return nil
}

// printPlays counts the radio plays that lose the ground for their link: see
// pickReleaseLink in the catalog package.
func printPlays(out *bytes.Buffer, tx *gorm.DB, changes string) error {
	var plays int
	if err := tx.Raw(`
SELECT count(*) FROM radio_plays p
WHERE p.artist_id IS NULL AND p.release_link_source IS DISTINCT FROM ?
  AND p.release_id IN (SELECT v.release_id FROM `+rowsOfPlan+`)
  AND (SELECT count(DISTINCT ar.artist_id) FROM artist_releases ar WHERE ar.release_id = p.release_id) = 1`,
		catalogm.RadioPlayReleaseLinkSourceAdmin, changes).Scan(&plays).Error; err != nil {
		return fmt.Errorf("counting the radio plays: %w", err)
	}
	fmt.Fprintf(out, "Radio plays without an artist of ours that a backfill of the links would take off these albums: %d\n", plays)
	return nil
}

// printUnnamed lists the albums whose artists the list of releases stops naming.
func printUnnamed(out *bytes.Buffer, tx *gorm.DB, changes string) error {
	var albums []struct {
		ID           uint
		Title        string
		Had, Credits int
	}
	if err := tx.Raw(`
SELECT r.id, r.title, had.n AS had, had.n + added.n AS credits
FROM (SELECT v.release_id, count(*) AS n FROM `+rowsOfPlan+` GROUP BY v.release_id) added
JOIN releases r ON r.id = added.release_id
CROSS JOIN LATERAL (SELECT count(*) AS n FROM artist_releases ar WHERE ar.release_id = r.id) had
WHERE had.n <= ? AND had.n + added.n > ?
ORDER BY r.id`, changes, namesOnCard, namesOnCard).Scan(&albums).Error; err != nil {
		return fmt.Errorf("counting the credits of the albums: %w", err)
	}
	fmt.Fprintf(out, "Albums that get more than %d credits, so the list of releases says \"Various Artists\" in place of their names: %d\n", namesOnCard, len(albums))
	for _, a := range albums {
		fmt.Fprintf(out, "  %d %q: %d credits, now %d\n", a.ID, a.Title, a.Credits, a.Had)
	}
	fmt.Fprintln(out)
	return nil
}

// printPlayersLeft lists the artists who got their Bandcamp player from an album
// that the undo takes from them. The player stays, and nothing else removes it.
func printPlayersLeft(out *bytes.Buffer, tx *gorm.DB, changes string) error {
	var artists []struct {
		ID, ReleaseID uint
		Name          string
	}
	if err := tx.Raw(`
SELECT DISTINCT a.id, a.name, v.release_id
FROM `+rowsOfPlan+`
JOIN artists a ON a.id = v.artist_id AND a.bandcamp_embed_source = ?
JOIN release_external_links l ON l.release_id = v.release_id AND btrim(l.url, E' \t\r\n') = a.bandcamp_embed_url
ORDER BY a.id, v.release_id`, changes, catalogm.BandcampEmbedSourceReleaseDerived).Scan(&artists).Error; err != nil {
		return fmt.Errorf("looking for players: %w", err)
	}
	fmt.Fprintf(out, "Artists whose Bandcamp player plays an album that this takes from them, to be corrected by hand: %d\n", len(artists))
	for _, a := range artists {
		fmt.Fprintf(out, "  %d %q: release %d\n", a.ID, a.Name, a.ReleaseID)
	}
	fmt.Fprintln(out)
	return nil
}
