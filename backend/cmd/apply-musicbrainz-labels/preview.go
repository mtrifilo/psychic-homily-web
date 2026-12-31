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
	var moves mbtool.CatalogMoves
	for _, c := range p.Changes {
		moves.Add(c.ReleaseID, c.LabelID, p.Kind == mbtool.KindUndo)
	}
	if err := moves.Say(out, tx); err != nil {
		return err
	}
	if p.Kind == mbtool.KindUndo {
		if err := printTold(out, tx, string(doc)); err != nil {
			return err
		}
		fmt.Fprint(out, "Not listed for an undo: the notification filters that match fewer artists again, and the albums where the one label that lists show changes or goes.\n\n")
		return nil
	}
	fresh := map[uint]bool{}
	for _, c := range p.Changes {
		if albumlabels.IsNew(c.Year, newFromYear) {
			fresh[c.ReleaseID] = true
		}
	}
	fmt.Fprintf(out, "Albums from %d or later: %d. None goes in the weekly roundup of followed artists.\n", newFromYear, len(fresh))
	labelOf := []uint{}
	for _, c := range p.news() {
		labelOf = append(labelOf, c.LabelID)
	}
	if err := mbtool.PrintLabelReach(out, tx, labelOf); err != nil {
		return err
	}
	if err := printFilters(out, tx, string(doc)); err != nil {
		return err
	}
	return printFirstLabels(out, tx, string(doc))
}

// printTold says how many of the album labels to remove the roundup of followed
// labels has.
func printTold(out *bytes.Buffer, tx *gorm.DB, changes string) error {
	var n struct{ Waiting, Told int }
	if err := tx.Raw(`
SELECT count(*) FILTER (WHERE b.dispatched_at IS NULL) AS waiting, count(*) FILTER (WHERE b.dispatched_at IS NOT NULL) AS told
FROM `+rowsOfPlan+` JOIN label_release_alert_batch b ON b.release_id = v.release_id AND b.label_id = v.label_id`, changes).Scan(&n).Error; err != nil {
		return fmt.Errorf("reading the roundup of followed labels: %w", err)
	}
	fmt.Fprintf(out, "In a weekly roundup of followed labels that was not sent yet, and leave it: %d. In one that was sent, and disappear from it: %d.\n", n.Waiting, n.Told)
	return nil
}

// printFilters counts the notification filters on labels that match an artist only
// with the new labels on their albums.
func printFilters(out *bytes.Buffer, tx *gorm.DB, changes string) error {
	filters, artists, err := mbtool.LabelFiltersThrough(tx, changes)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Notification filters on a label that match later shows of more artists: %d (%d artists)\n", filters, artists)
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
