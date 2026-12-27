package catalog

import (
	"fmt"

	"gorm.io/gorm"
)

// filterIDsHoldSQL is true when the bigint[] column holds the id bound as bind,
// and NULL when the column is NULL (the filter does not use that criterion).
//
// column and bind are literals in the calling code.
func filterIDsHoldSQL(column, bind string) string {
	return "nf." + column + " @> ARRAY[CAST(@" + bind + " AS bigint)]"
}

// repointedFilterIDsSQL is the bigint[] column with @merged replaced by @kept,
// each id held once and in its first position.
//
// A column without @merged is returned as it is. NULL must stay NULL: in the
// columns a filter includes by, NULL matches any show and an empty array
// matches none.
//
// column is a literal in the calling code.
func repointedFilterIDsSQL(column string) string {
	return "CASE WHEN " + filterIDsHoldSQL(column, "merged") + ` THEN ARRAY(
		SELECT id
		FROM unnest(array_replace(nf.` + column + `, CAST(@merged AS bigint), CAST(@kept AS bigint)))
		     WITH ORDINALITY AS held(id, position)
		GROUP BY id
		ORDER BY MIN(position)
	) ELSE nf.` + column + " END"
}

// repointFilterIDs replaces the merged entity's id with the kept one's in one
// column of every notification filter, and returns how many filters changed.
//
// column is a literal in the calling code.
func repointFilterIDs(tx *gorm.DB, column string, keptID, mergedID uint) (int64, error) {
	result := tx.Exec(`
		UPDATE notification_filters nf
		SET `+column+` = `+repointedFilterIDsSQL(column)+`,
		    updated_at = NOW()
		WHERE `+filterIDsHoldSQL(column, "merged"),
		map[string]any{"merged": mergedID, "kept": keptID})
	if result.Error != nil {
		return 0, fmt.Errorf("failed to update notification filters: %w", result.Error)
	}
	return result.RowsAffected, nil
}

// repointTagFilters replaces the merged tag's id with the kept tag's in both
// tag columns of every notification filter, and returns how many filters
// changed.
//
// unresolved names the filters it leaves alone: the ones that include one of the
// two tags and exclude the other. With one id for both, such a filter would
// include and exclude the same tag, and no rule here can tell which half its
// owner still means. It keeps the merged tag's id, so what it asked for can
// still be read from it.
//
// A filter's name is its owner's text and is not changed, so one made by "Notify
// me" on the merged tag keeps that tag's name.
//
// Both columns are written by one statement. Written one after the other, a
// filter with the merged tag on both sides would look unresolved to the second.
func repointTagFilters(tx *gorm.DB, keptID, mergedID uint) (updated int64, unresolved []uint, err error) {
	if keptID == 0 || mergedID == 0 || keptID == mergedID {
		return 0, nil, fmt.Errorf(
			"repoint tag filters: kept and merged must be two distinct tags (got %d, %d)", keptID, mergedID)
	}

	binds := map[string]any{"merged": mergedID, "kept": keptID}
	holdsMerged := "(" + filterIDsHoldSQL("tag_ids", "merged") +
		" OR " + filterIDsHoldSQL("exclude_tag_ids", "merged") + ")"
	// COALESCE, because negating a NULL is still NULL, which would skip filters with one
	// of the columns unset.
	opposed := "COALESCE((" + filterIDsHoldSQL("tag_ids", "merged") + " AND " + filterIDsHoldSQL("exclude_tag_ids", "kept") + ")" +
		" OR (" + filterIDsHoldSQL("tag_ids", "kept") + " AND " + filterIDsHoldSQL("exclude_tag_ids", "merged") + "), FALSE)"

	result := tx.Exec(`
		UPDATE notification_filters nf
		SET tag_ids = `+repointedFilterIDsSQL("tag_ids")+`,
		    exclude_tag_ids = `+repointedFilterIDsSQL("exclude_tag_ids")+`,
		    updated_at = NOW()
		WHERE `+holdsMerged+` AND NOT `+opposed, binds)
	if result.Error != nil {
		return 0, nil, fmt.Errorf("failed to update notification filters: %w", result.Error)
	}

	if err := tx.Raw(
		"SELECT nf.id FROM notification_filters nf WHERE "+holdsMerged+" ORDER BY nf.id", binds,
	).Scan(&unresolved).Error; err != nil {
		return 0, nil, fmt.Errorf("failed to list unresolved notification filters: %w", err)
	}
	return result.RowsAffected, unresolved, nil
}
