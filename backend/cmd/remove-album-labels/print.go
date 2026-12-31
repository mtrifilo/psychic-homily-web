package main

import (
	"bytes"
	"encoding/json"
	"fmt"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/mbtool"
)

// printPlan lists the counts of each label, every change and every skip. Names are
// quoted, which also escapes characters that could rewrite or reorder the line.
func printPlan(out *bytes.Buffer, p plan) {
	verb := "remove"
	if p.Kind == mbtool.KindUndo {
		verb = "put back"
	}
	type counts struct {
		name           string
		moved, skipped int
	}
	albums, labels := map[uint]bool{}, map[uint]*counts{}
	of := func(a albumLabel) *counts {
		if labels[a.LabelID] == nil {
			labels[a.LabelID] = &counts{name: a.Label}
		}
		return labels[a.LabelID]
	}
	for _, c := range p.Changes {
		albums[c.ReleaseID] = true
		of(c.albumLabel).moved++
	}
	for _, s := range p.Skips {
		of(s.albumLabel).skipped++
	}
	fmt.Fprintf(out, "To %s: %d album labels, on %d albums. Skipped: %d\n", verb, len(p.Changes), len(albums), len(p.Skips))
	for _, id := range mbtool.SortedKeys(labels) {
		l := labels[id]
		fmt.Fprintf(out, "  label %d %q: %d to %s, %d skipped\n", id, l.name, l.moved, verb, l.skipped)
	}
	fmt.Fprintf(out, "\nTo %s:\n", verb)
	for _, c := range p.Changes {
		fmt.Fprintf(out, "  %s%s\n", c, c.catalogNumber())
	}
	fmt.Fprintln(out, "\nSkipped:")
	for _, s := range p.Skips {
		fmt.Fprintf(out, "  %s: %s\n", s.albumLabel, s.Reason)
	}
	fmt.Fprintln(out)
}

func (a albumLabel) String() string {
	return fmt.Sprintf("release %d %q (%q): label %d %q", a.ReleaseID, a.Title, a.Slug, a.LabelID, a.Label)
}

func (c change) catalogNumber() string {
	var of struct {
		CatalogNumber *string `json:"catalog_number"`
	}
	if err := json.Unmarshal(c.Row, &of); err != nil || of.CatalogNumber == nil {
		return ""
	}
	return fmt.Sprintf(", catalog number %q", *of.CatalogNumber)
}

// printEffects counts the albums on each label, now and afterwards, and lists the
// labels that the albums have besides those of the plan.
func printEffects(out *bytes.Buffer, tx *gorm.DB, p plan) error {
	if len(p.Changes) == 0 {
		return nil
	}
	rows := make([]json.RawMessage, len(p.Changes))
	albums := map[uint]bool{}
	for i, c := range p.Changes {
		rows[i] = c.Row
		albums[c.ReleaseID] = true
	}
	doc, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	const rowsOfPlan = `jsonb_populate_recordset(NULL::release_labels, CAST(? AS jsonb)) v`
	var labels []struct {
		ID         uint
		Name       string
		Now, Moved int
	}
	if err := tx.Raw(`
SELECT l.id, l.name, count(*) AS moved, (SELECT count(*) FROM release_labels rl WHERE rl.label_id = l.id) AS now
FROM `+rowsOfPlan+` JOIN labels l ON l.id = v.label_id
GROUP BY l.id, l.name ORDER BY l.id`, string(doc)).Scan(&labels).Error; err != nil {
		return fmt.Errorf("counting the albums of the labels: %w", err)
	}
	fmt.Fprintf(out, "Pages that are refreshed: %d albums and %d labels\nAlbums on each label, now and afterwards:\n", len(albums), len(labels))
	for _, l := range labels {
		after := l.Now - l.Moved
		if p.Kind == mbtool.KindUndo {
			after = l.Now + l.Moved
		}
		fmt.Fprintf(out, "  %d %q: %d, then %d\n", l.ID, l.Name, l.Now, after)
	}
	var others []struct {
		ID           uint
		Title, Names string
	}
	if err := tx.Raw(`
WITH v AS (SELECT * FROM `+rowsOfPlan+`)
SELECT r.id, r.title, string_agg(l.name, ', ' ORDER BY l.id) AS names
FROM releases r JOIN release_labels rl ON rl.release_id = r.id JOIN labels l ON l.id = rl.label_id
WHERE r.id IN (SELECT v.release_id FROM v) AND NOT EXISTS (SELECT 1 FROM v WHERE v.release_id = rl.release_id AND v.label_id = rl.label_id)
GROUP BY r.id, r.title ORDER BY r.id`, string(doc)).Scan(&others).Error; err != nil {
		return fmt.Errorf("looking for the other labels of the albums: %w", err)
	}
	fmt.Fprintf(out, "Albums without any other label: %d\nAlbums with other labels, which stay: %d\n", len(albums)-len(others), len(others))
	for _, a := range others {
		fmt.Fprintf(out, "  %d %q: %q\n", a.ID, a.Title, a.Names)
	}
	fmt.Fprintln(out)
	return nil
}
