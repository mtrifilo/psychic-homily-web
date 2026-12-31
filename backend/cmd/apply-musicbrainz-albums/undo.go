package main

import (
	"fmt"
	"strings"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbtool"
)

// saved is a release that a save created, as it is now.
type saved struct {
	ID             uint
	ReleaseGroupID string
	Title, Type    string
	ReleaseDate    *string
	ReleaseYear    *int
	DataSource     string
	// Edited is set when the row was written again, or has what a save leaves out.
	Edited bool
	// Credits and Labels are in the form of creditText and labelText.
	Credits, Labels string
}

const savedSQL = `
SELECT r.id, coalesce(r.musicbrainz_release_group_id, '') AS release_group_id, r.title, r.release_type AS type,
       to_char(r.release_date, 'YYYY-MM-DD') AS release_date, r.release_year, coalesce(r.data_source, '') AS data_source,
       (r.updated_at <> r.created_at OR r.cover_art_url IS NOT NULL OR r.description IS NOT NULL
        OR r.source_confidence IS NOT NULL OR r.last_verified_at IS NOT NULL) AS edited,
       coalesce((SELECT string_agg(format('%s %s', ar.artist_id, ar.role), ', ' ORDER BY ar.position, ar.artist_id, ar.role)
                 FROM artist_releases ar WHERE ar.release_id = r.id), '') AS credits,
       coalesce((SELECT string_agg(format('%s%s %s', rl.label_id, ' no. ' || rl.catalog_number,
                     (SELECT string_agg(said.source, '+' ORDER BY said.source) FROM release_label_assertions said
                      WHERE said.release_id = rl.release_id AND said.label_id = rl.label_id)), ', ' ORDER BY rl.label_id)
                 FROM release_labels rl WHERE rl.release_id = r.id), '') AS labels
FROM releases r WHERE r.id IN ?`

func (c change) creditText() string {
	var out []string
	for _, a := range c.Artists {
		out = append(out, fmt.Sprintf("%d %s", a.ArtistID, a.Role))
	}
	return strings.Join(out, ", ")
}

func (c change) labelText() string {
	if c.Label == nil {
		return ""
	}
	return fmt.Sprintf("%d %s", c.Label.LabelID, catalogm.ConnectionFactSourceMusicBrainz)
}

// lockSaved keeps other writers from changing the releases, and from linking or
// saving them, until the transaction ends.
func lockSaved(changes []change) func(tx *gorm.DB) error {
	return func(tx *gorm.DB) error {
		if err := tx.Exec(`SELECT id FROM releases WHERE id IN ? ORDER BY id FOR UPDATE`, plan{Changes: changes}.releaseIDs()).Error; err != nil {
			return fmt.Errorf("locking the saved releases: %w", err)
		}
		return nil
	}
}

// planUndo plans to delete each release that a save created and that nobody has
// touched since.
func planUndo(tx *gorm.DB, changes []change) (plan, error) {
	ids := plan{Changes: changes}.releaseIDs()
	var rows []saved
	if err := tx.Raw(savedSQL, ids).Scan(&rows).Error; err != nil {
		return plan{}, fmt.Errorf("reading the saved releases: %w", err)
	}
	now := map[uint]saved{}
	for _, r := range rows {
		now[r.ID] = r
	}
	refs, err := catalog.ReleaseReferences(tx, ids)
	if err != nil {
		return plan{}, err
	}
	p := plan{Kind: mbtool.KindUndo}
	for _, c := range changes {
		release, exists := now[c.ReleaseID]
		if reason := c.whyKept(release, exists, refs[c.ReleaseID]); reason != "" {
			p.Skips = append(p.Skips, skip{ReleaseGroupID: c.ReleaseGroupID, Title: c.Title, Reason: fmt.Sprintf("release %d %s", c.ReleaseID, reason)})
			continue
		}
		p.Changes = append(p.Changes, c)
	}
	return p, nil
}

func (c change) whyKept(now saved, exists bool, refs []string) string {
	switch {
	case !exists:
		return "is gone already"
	case now.ReleaseGroupID != c.ReleaseGroupID:
		return fmt.Sprintf("has another MusicBrainz id now, %q", now.ReleaseGroupID)
	case now.Edited || now.Title != c.Title || now.Type != c.Type || now.DataSource != catalogm.ConnectionFactSourceMusicBrainz ||
		!equal(now.ReleaseDate, c.ReleaseDate) || !equal(now.ReleaseYear, c.ReleaseYear):
		return "was changed since"
	case now.Credits != c.creditText():
		return fmt.Sprintf("has other credits now: %s", now.Credits)
	case now.Labels != c.labelText():
		return fmt.Sprintf("has other labels now: %q", now.Labels)
	case len(refs) > 0:
		return "is used in " + strings.Join(refs, ", ")
	}
	return ""
}

func equal[T comparable](a, b *T) bool {
	return a == b || a != nil && b != nil && *a == *b
}
