package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbtool"
)

// albumLabel is one row of release_labels, with the names it was reviewed under. It
// is an entry of the list.
type albumLabel struct {
	ReleaseID uint   `json:"release_id"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	LabelID   uint   `json:"label_id"`
	Label     string `json:"label"`
}

type pair struct{ ReleaseID, LabelID uint }

func (a albumLabel) pair() pair { return pair{a.ReleaseID, a.LabelID} }

// change is one album label that a removal deletes and an undo puts back.
//
// It is the form of the record files too, and an undo refuses a file with a field
// that is not here. A field can be added, but not renamed or removed.
type change struct {
	albumLabel
	// Row is a full copy of its row in release_labels, and Sources are copies of its
	// rows in release_label_assertions.
	Row     json.RawMessage   `json:"release_labels"`
	Sources []json.RawMessage `json:"release_label_assertions"`
}

// skip is an album label the source names that is left as it is.
type skip struct {
	albumLabel
	Reason string
}

// plan is everything a confirmed run writes, and what it leaves out.
type plan struct {
	Kind    string
	Changes []change
	Skips   []skip
}

func (p plan) PlanKind() string      { return p.Kind }
func (p plan) PlanChanges() []change { return p.Changes }

func (p plan) Digest(target string) (string, error) {
	return mbtool.DigestOf(fmt.Sprintf("%s%d-skip%d", p.Kind, len(p.Changes), len(p.Skips)), target, p)
}

func checkList(list []albumLabel) error {
	if len(list) == 0 {
		return errors.New("it lists nothing")
	}
	seen := map[pair]bool{}
	for _, a := range list {
		if a.ReleaseID == 0 || a.LabelID == 0 || strings.TrimSpace(a.Slug) == "" || strings.TrimSpace(a.Title) == "" || strings.TrimSpace(a.Label) == "" {
			return fmt.Errorf(`release %d, label %d: it lacks "release_id", "slug", "title", "label_id" or "label"`, a.ReleaseID, a.LabelID)
		}
		if seen[a.pair()] {
			return fmt.Errorf("release %d, label %d: it is there twice", a.ReleaseID, a.LabelID)
		}
		seen[a.pair()] = true
	}
	return nil
}

type storedRelease struct {
	ID          uint
	Slug, Title string
}

type storedLabel struct {
	ReleaseID, LabelID uint
	// Copy is the row, and Copies are the rows of its sources in one list, as JSON.
	Copy, Copies string
	// Sources are Copies as single rows, and SourceNames their names.
	Sources     []json.RawMessage `gorm:"-"`
	SourceNames string
	// Original is set while its one source is that of a row from before sources were
	// kept.
	Original bool
}

// stored is what a plan is checked against.
type stored struct {
	releases map[uint]storedRelease
	// names are those of the labels, by id.
	names  map[uint]string
	labels map[pair]storedLabel
}

// originalSQL is true for a row of release_labels rl whose one source is that of a
// row from before sources were kept.
const originalSQL = `coalesce((SELECT bool_and(said.source = '` + catalogm.ConnectionFactSourceUnknown + `' AND said.asserted_by_user_id IS NULL AND said.created_at IS NULL)
	FROM release_label_assertions said WHERE said.release_id = rl.release_id AND said.label_id = rl.label_id), false)`

func loadStored(tx *gorm.DB, named []albumLabel) (stored, error) {
	s := stored{releases: map[uint]storedRelease{}, names: map[uint]string{}, labels: map[pair]storedLabel{}}
	var releases []storedRelease
	var labels []struct {
		ID   uint
		Name string
	}
	var rows []storedLabel
	var releaseIDs, labelIDs []uint
	for _, a := range named {
		releaseIDs, labelIDs = append(releaseIDs, a.ReleaseID), append(labelIDs, a.LabelID)
	}
	args := map[string]any{"releases": releaseIDs, "labels": labelIDs}
	for _, q := range []struct {
		sql  string
		into any
	}{
		{`SELECT id, title, coalesce(slug, '') AS slug FROM releases WHERE id IN @releases`, &releases},
		{`SELECT id, name FROM labels WHERE id IN @labels`, &labels},
		{`SELECT rl.release_id, rl.label_id, to_jsonb(rl)::text AS copy, said.copies, said.source_names, ` + originalSQL + ` AS original
FROM release_labels rl
CROSS JOIN LATERAL (SELECT coalesce(jsonb_agg(to_jsonb(a) ORDER BY a.source), '[]')::text AS copies, coalesce(string_agg(a.source, ', ' ORDER BY a.source), '') AS source_names
	FROM release_label_assertions a WHERE a.release_id = rl.release_id AND a.label_id = rl.label_id) said
WHERE rl.release_id IN @releases AND rl.label_id IN @labels`, &rows},
	} {
		if err := tx.Raw(q.sql, args).Scan(q.into).Error; err != nil {
			return stored{}, fmt.Errorf("reading albums and labels: %w", err)
		}
	}
	for _, r := range releases {
		s.releases[r.ID] = r
	}
	for _, l := range labels {
		s.names[l.ID] = l.Name
	}
	for _, l := range rows {
		if err := json.Unmarshal([]byte(l.Copies), &l.Sources); err != nil {
			return stored{}, fmt.Errorf("reading the sources of the album labels: %w", err)
		}
		s.labels[pair{l.ReleaseID, l.LabelID}] = l
	}
	return s, nil
}

// missing says which of the album and the label is gone.
func (s stored) missing(a albumLabel) string {
	if _, exists := s.releases[a.ReleaseID]; !exists {
		return "the album no longer exists"
	}
	if _, exists := s.names[a.LabelID]; !exists {
		return "the label no longer exists"
	}
	return ""
}

// planRemoval plans to remove each of the list that is still as it was reviewed.
func planRemoval(list []albumLabel, now stored) plan {
	p := plan{Kind: mbtool.KindRemoval}
	for _, a := range list {
		if reason := whyNotRemoved(a, now); reason != "" {
			p.Skips = append(p.Skips, skip{a, reason})
			continue
		}
		row := now.labels[a.pair()]
		p.Changes = append(p.Changes, change{a, json.RawMessage(row.Copy), row.Sources})
	}
	return p
}

func whyNotRemoved(a albumLabel, now stored) string {
	if reason := now.missing(a); reason != "" {
		return reason
	}
	release, name := now.releases[a.ReleaseID], now.names[a.LabelID]
	row, has := now.labels[a.pair()]
	switch {
	case !has:
		return "the album does not have the label now"
	case release.Title != a.Title:
		return fmt.Sprintf("the album is now named %q", release.Title)
	case release.Slug != a.Slug:
		return fmt.Sprintf("the album now has the address %q", release.Slug)
	case name != a.Label:
		return fmt.Sprintf("the label is now named %q", name)
	case !row.Original:
		return fmt.Sprintf("it was added again or confirmed since sources are kept: its sources are %q", row.SourceNames)
	}
	return ""
}

// planUndo plans to put back each removed album label that can be.
func planUndo(removed []change, now stored) plan {
	p := plan{Kind: mbtool.KindUndo}
	for _, c := range removed {
		// A person approves the names as they are now.
		if release, exists := now.releases[c.ReleaseID]; exists {
			c.Title, c.Slug = release.Title, release.Slug
		}
		if name, exists := now.names[c.LabelID]; exists {
			c.Label = name
		}
		reason := now.missing(c.albumLabel)
		if _, has := now.labels[c.pair()]; has {
			reason = "the album has the label again"
		}
		if reason != "" {
			p.Skips = append(p.Skips, skip{c.albumLabel, reason})
			continue
		}
		p.Changes = append(p.Changes, c)
	}
	return p
}

// Write makes exactly the plan's changes, or returns an error for the caller to
// roll back on. One statement for all rows of a table, so that the triggers on it
// note each page to refresh once.
func (p plan) Write(tx *gorm.DB) error {
	var rows, sources []json.RawMessage
	for _, c := range p.Changes {
		rows, sources = append(rows, c.Row), append(sources, c.Sources...)
	}
	switch p.Kind {
	case mbtool.KindRemoval:
		// The sources go with a row, by their foreign key.
		if err := mbtool.ExecOnAll(tx, rows, `
DELETE FROM release_labels rl USING jsonb_populate_recordset(NULL::release_labels, CAST(? AS jsonb)) v
WHERE rl.release_id = v.release_id AND rl.label_id = v.label_id AND `+originalSQL); err != nil {
			return fmt.Errorf("removing the album labels: %w", err)
		}
		return nil
	case mbtool.KindUndo:
		if err := mbtool.InsertCopies(tx, "release_labels", rows); err != nil {
			return err
		}
		return mbtool.InsertCopies(tx, "release_label_assertions", sources)
	}
	return fmt.Errorf("no such plan: %q", p.Kind)
}

// checkCopies refuses rows that a removal cannot have copied: they are written as they
// are, and the plan shows only the catalog number of them.
func (c change) checkCopies() error {
	var row struct {
		ReleaseID     uint    `json:"release_id"`
		LabelID       uint    `json:"label_id"`
		CatalogNumber *string `json:"catalog_number"`
	}
	if err := json.Unmarshal(c.Row, &row); err != nil {
		return fmt.Errorf("its copied row: %w", err)
	}
	if (pair{row.ReleaseID, row.LabelID}) != c.pair() {
		return errors.New("its copied row belongs to another album label")
	}
	// The key of the table has the source, so a row with one source has one entry.
	if len(c.Sources) != 1 {
		return fmt.Errorf("it has %d sources, not one", len(c.Sources))
	}
	var source struct {
		ReleaseID uint            `json:"release_id"`
		LabelID   uint            `json:"label_id"`
		Source    string          `json:"source"`
		By        json.RawMessage `json:"asserted_by_user_id"`
		At        json.RawMessage `json:"created_at"`
	}
	if err := json.Unmarshal(c.Sources[0], &source); err != nil {
		return fmt.Errorf("its copied source: %w", err)
	}
	if (pair{source.ReleaseID, source.LabelID}) != c.pair() {
		return errors.New("its copied source belongs to another album label")
	}
	if source.Source != catalogm.ConnectionFactSourceUnknown || string(source.By) != "null" || string(source.At) != "null" {
		return errors.New("its copied source is not that of a row from before sources were kept")
	}
	return nil
}

// checkSaved refuses a record that this command cannot have written.
func checkSaved(r mbtool.Record[change]) error {
	if r.Kind != mbtool.KindRemoval {
		return fmt.Errorf("it records %q, not a removal", r.Kind)
	}
	list := make([]albumLabel, len(r.Changes))
	for i, c := range r.Changes {
		list[i] = c.albumLabel
		if err := c.checkCopies(); err != nil {
			return fmt.Errorf("release %d, label %d: %w", c.ReleaseID, c.LabelID, err)
		}
	}
	return checkList(list)
}
