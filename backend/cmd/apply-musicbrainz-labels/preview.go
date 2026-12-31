package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbtool"
)

// printEffects tells what people would see besides the labels themselves.
func printEffects(out *bytes.Buffer, tx *gorm.DB, p plan, newFromYear int) error {
	if len(p.Changes) == 0 {
		return nil
	}
	doc, err := json.Marshal(p.Changes)
	if err != nil {
		return err
	}
	if err := printCatalogs(out, tx, p, string(doc)); err != nil {
		return err
	}
	if p.Kind == mbtool.KindUndo {
		fmt.Fprint(out, "Not listed for an undo: the notification filters that match fewer artists again, and the albums where the one label that lists show changes or goes.\n\n")
		return nil
	}
	fresh := map[uint]bool{}
	for _, c := range p.Changes {
		if albumlabels.IsNew(c.Year, newFromYear) {
			fresh[c.ReleaseID] = true
		}
	}
	fmt.Fprintf(out, "Alerts about an album: none, also not for the %d albums from %d or later. No album is added to a roundup of new releases, neither that of followed artists nor that of followed labels.\n", len(fresh), newFromYear)
	if err := printFilters(out, tx, string(doc)); err != nil {
		return err
	}
	return printFirstLabels(out, tx, string(doc))
}

// printCatalogs counts the albums on each label, now and afterwards.
func printCatalogs(out *bytes.Buffer, tx *gorm.DB, p plan, changes string) error {
	var labels []struct {
		ID         uint
		Name       string
		Now, Moved int
	}
	if err := tx.Raw(`
SELECT l.id, l.name, count(*) AS moved, (SELECT count(*) FROM release_labels rl WHERE rl.label_id = l.id) AS now
FROM `+rowsOfPlan+`
JOIN labels l ON l.id = v.label_id
GROUP BY l.id, l.name ORDER BY l.id`, changes).Scan(&labels).Error; err != nil {
		return fmt.Errorf("counting the albums of the labels: %w", err)
	}
	albums := map[uint]bool{}
	for _, c := range p.Changes {
		albums[c.ReleaseID] = true
	}
	fmt.Fprintf(out, "Pages that are refreshed: %d albums and %d labels\nAlbums on each label, now and afterwards:\n", len(albums), len(labels))
	for _, l := range labels {
		after := l.Now + l.Moved
		if p.Kind == mbtool.KindUndo {
			after = l.Now - l.Moved
		}
		fmt.Fprintf(out, "  %d %q: %d, then %d\n", l.ID, l.Name, l.Now, after)
	}
	return nil
}

// printFilters counts the notification filters on labels that match an artist only
// with the new labels on their albums. A filter takes the labels of the albums of
// an artist and the labels the artist is signed to, as gatherShowRelations of the
// notification service reads them.
func printFilters(out *bytes.Buffer, tx *gorm.DB, changes string) error {
	var n struct{ Filters, Artists int }
	if err := tx.Raw(`
SELECT count(DISTINCT f.id) AS filters, count(DISTINCT ar.artist_id) AS artists
FROM `+rowsOfPlan+`
JOIN artist_releases ar ON ar.release_id = v.release_id
JOIN notification_filters f ON f.is_active AND v.label_id = ANY(f.label_ids)
WHERE NOT EXISTS (SELECT 1 FROM artist_labels al WHERE al.artist_id = ar.artist_id AND al.label_id = ANY(f.label_ids))
  AND NOT EXISTS (SELECT 1 FROM artist_releases other JOIN release_labels had ON had.release_id = other.release_id
      WHERE other.artist_id = ar.artist_id AND had.label_id = ANY(f.label_ids))`, changes).Scan(&n).Error; err != nil {
		return fmt.Errorf("counting the notification filters: %w", err)
	}
	fmt.Fprintf(out, "Notification filters on a label that match later shows of more artists: %d (%d artists)\n", n.Filters, n.Artists)
	return nil
}

// printFirstLabels lists the albums that would have several labels. Lists show one of
// them, and no order says which.
func printFirstLabels(out *bytes.Buffer, tx *gorm.DB, changes string) error {
	var albums []struct {
		ID         uint
		Title      string
		Has, Added string
	}
	if err := tx.Raw(`
SELECT r.id, r.title, coalesce(had.names, '') AS has, added.names AS added
FROM (SELECT v.release_id, count(*) AS n, string_agg(l.name, ', ' ORDER BY l.id) AS names
      FROM `+rowsOfPlan+` JOIN labels l ON l.id = v.label_id GROUP BY v.release_id) added
JOIN releases r ON r.id = added.release_id
CROSS JOIN LATERAL (SELECT string_agg(l.name, ', ' ORDER BY l.id) AS names
      FROM release_labels rl JOIN labels l ON l.id = rl.label_id WHERE rl.release_id = r.id) had
WHERE had.names IS NOT NULL OR added.n > 1
ORDER BY had.names IS NULL, r.id`, changes).Scan(&albums).Error; err != nil {
		return fmt.Errorf("looking for albums with several labels: %w", err)
	}
	var had, several strings.Builder
	hadCount := 0
	for _, a := range albums {
		if a.Has != "" {
			hadCount++
			fmt.Fprintf(&had, "  %d %q: has %q, gets %q\n", a.ID, a.Title, a.Has, a.Added)
		} else {
			fmt.Fprintf(&several, "  %d %q: gets %q\n", a.ID, a.Title, a.Added)
		}
	}
	fmt.Fprintf(out, "Albums that have another label, so that the one that lists, artist pages and search descriptions show can change: %d\n%s", hadCount, had.String())
	fmt.Fprintf(out, "Albums without a label that get several, of which those show one: %d\n%s\n", len(albums)-hadCount, several.String())
	return nil
}
