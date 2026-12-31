package mbtool

import (
	"fmt"
	"io"

	"gorm.io/gorm"
)

// CatalogMoves says which pages a plan on album labels refreshes, and how the
// catalogs of the labels change.
type CatalogMoves struct {
	albums map[uint]bool
	// byLabel is how many albums a label gets, below zero for one that loses them.
	byLabel map[uint]int
}

// Add counts one album label that is added, or removed.
func (m *CatalogMoves) Add(releaseID, labelID uint, removed bool) {
	if m.albums == nil {
		m.albums, m.byLabel = map[uint]bool{}, map[uint]int{}
	}
	m.albums[releaseID] = true
	if removed {
		m.byLabel[labelID]--
	} else {
		m.byLabel[labelID]++
	}
}

// Albums is the number of albums with a change.
func (m *CatalogMoves) Albums() int { return len(m.albums) }

// Say writes the number of albums on each label, now and afterwards.
func (m *CatalogMoves) Say(w io.Writer, tx *gorm.DB) error {
	var labels []struct {
		ID   uint
		Name string
		Now  int
	}
	if err := tx.Raw(`SELECT l.id, l.name, (SELECT count(*) FROM release_labels rl WHERE rl.label_id = l.id) AS now
FROM labels l WHERE l.id IN ? ORDER BY l.id`, SortedKeys(m.byLabel)).Scan(&labels).Error; err != nil {
		return fmt.Errorf("counting the albums of the labels: %w", err)
	}
	Say(w, "Pages that are refreshed: %d albums and %d labels\nAlbums on each label, now and afterwards:\n", m.Albums(), len(labels))
	for _, l := range labels {
		Say(w, "  %d %q: %d, then %d\n", l.ID, l.Name, l.Now, l.Now+m.byLabel[l.ID])
	}
	return nil
}

// LabelFiltersThrough counts the notification filters on labels that match an artist
// through the given album labels alone, stored or not, and those artists. A filter
// takes the labels of the albums of an artist and the labels the artist is signed to,
// as gatherShowRelations of the notification service reads them. albumLabels is a JSON
// list with a release_id and a label_id in each entry.
func LabelFiltersThrough(tx *gorm.DB, albumLabels string) (filters, artists int, err error) {
	var n struct{ Filters, Artists int }
	if err := tx.Raw(`
WITH v AS (SELECT * FROM jsonb_to_recordset(CAST(? AS jsonb)) AS v(release_id bigint, label_id bigint))
SELECT count(DISTINCT f.id) AS filters, count(DISTINCT ar.artist_id) AS artists
FROM v
JOIN artist_releases ar ON ar.release_id = v.release_id
JOIN notification_filters f ON f.is_active AND v.label_id = ANY(f.label_ids)
WHERE NOT EXISTS (SELECT 1 FROM artist_labels al WHERE al.artist_id = ar.artist_id AND al.label_id = ANY(f.label_ids))
  AND NOT EXISTS (SELECT 1 FROM artist_releases other JOIN release_labels had ON had.release_id = other.release_id
      WHERE other.artist_id = ar.artist_id AND had.label_id = ANY(f.label_ids)
        AND NOT EXISTS (SELECT 1 FROM v WHERE v.release_id = had.release_id AND v.label_id = had.label_id))`, albumLabels).Scan(&n).Error; err != nil {
		return 0, 0, fmt.Errorf("counting the notification filters: %w", err)
	}
	return n.Filters, n.Artists, nil
}
