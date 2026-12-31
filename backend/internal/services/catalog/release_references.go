package catalog

import (
	"fmt"
	"strings"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// ReleaseReferences gives, for each of the releases that has any, the tables with a
// row about it that a person or a radio play made: crate items, saves, tags,
// comments, edits, reports, requests, links and plays. Credits, labels and the
// roundup's own rows are part of a release and not among them, nor are the queue
// rows of our jobs.
func ReleaseReferences(tx *gorm.DB, releaseIDs []uint) (map[uint][]string, error) {
	out := map[uint][]string{}
	if len(releaseIDs) == 0 {
		return out, nil
	}
	add := func(table, sql string, args ...any) error {
		var ids []uint
		if err := tx.Raw(sql, args...).Scan(&ids).Error; err != nil {
			return fmt.Errorf("reading %s: %w", table, err)
		}
		for _, id := range ids {
			out[id] = append(out[id], table)
		}
		return nil
	}
	for _, ref := range entityRefsWalkedOnDelete() {
		if goesWithTheEntity(ref.table) {
			continue
		}
		// #nosec G201 -- the table and column names come from the hardcoded inventory.
		if err := add(ref.table, fmt.Sprintf("SELECT DISTINCT %s FROM %s WHERE entity_type = ? AND %[1]s IN ?", ref.idCol, ref.table), string(entityTypeRelease), releaseIDs); err != nil {
			return nil, err
		}
	}
	for _, table := range []string{"release_external_links", "radio_plays"} {
		// #nosec G201 -- the table names are the two above.
		if err := add(table, fmt.Sprintf("SELECT DISTINCT release_id FROM %s WHERE release_id IN ?", table), releaseIDs); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// goesWithTheEntity reports whether a table has rows that our jobs write and that
// every delete drops.
func goesWithTheEntity(table string) bool {
	actor, ok := engagementActorCols[table]
	return ok && actor == systemWrittenRows && entityRefDeleteDispositions[table] == dropRefRows
}

// DeleteUnreferencedReleases deletes releases that ReleaseReferences has nothing
// about, in a few statements however many they are, and refuses all of them when it
// has. The caller holds a lock on their rows, which keeps new links, plays and
// saves away.
//
// The other tables have no foreign key, and most of their writers take no lock on
// the release. So it looks again after the delete, and the caller commits at once:
// what is written between the two stays behind without its release, as with every
// delete of an entity.
func DeleteUnreferencedReleases(tx *gorm.DB, releaseIDs []uint) error {
	if err := refuseReferences(tx, releaseIDs); err != nil {
		return err
	}
	for _, ref := range entityRefsWalkedOnDelete() {
		if !goesWithTheEntity(ref.table) {
			continue
		}
		// #nosec G201 -- the table and column names come from the hardcoded inventory.
		if err := tx.Exec(fmt.Sprintf("DELETE FROM %s WHERE entity_type = ? AND %s IN ?", ref.table, ref.idCol), string(entityTypeRelease), releaseIDs).Error; err != nil {
			return fmt.Errorf("deleting from %s: %w", ref.table, err)
		}
	}
	res := tx.Where("id IN ?", releaseIDs).Delete(&catalogm.Release{})
	if res.Error != nil {
		return fmt.Errorf("failed to delete the releases: %w", res.Error)
	}
	if res.RowsAffected != int64(len(releaseIDs)) {
		return fmt.Errorf("%d releases deleted, not %d", res.RowsAffected, len(releaseIDs))
	}
	return refuseReferences(tx, releaseIDs)
}

func refuseReferences(tx *gorm.DB, releaseIDs []uint) error {
	refs, err := ReleaseReferences(tx, releaseIDs)
	if err != nil {
		return err
	}
	for id, tables := range refs {
		return fmt.Errorf("release %d has rows in %s by now", id, strings.Join(tables, ", "))
	}
	return nil
}
