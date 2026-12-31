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
