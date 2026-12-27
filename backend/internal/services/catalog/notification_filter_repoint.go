package catalog

import (
	"fmt"

	"gorm.io/gorm"
)

// filterIDsHoldSQL is true when the bigint[] column holds the id bound as bind.
// A NULL column (the filter does not use that criterion) holds nothing.
//
// column and bind are literals in the calling code.
func filterIDsHoldSQL(column, bind string) string {
	return "COALESCE(nf." + column + " @> ARRAY[CAST(@" + bind + " AS bigint)], FALSE)"
}

// repointedFilterIDsSQL is the bigint[] column with @merged replaced by @kept,
// each id held once and in its first position.
//
// A column without @merged is returned as it is. NULL must stay NULL: it means
// "any", while an empty array matches nothing.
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
	opposed := "((" + filterIDsHoldSQL("tag_ids", "merged") + " AND " + filterIDsHoldSQL("exclude_tag_ids", "kept") + ")" +
		" OR (" + filterIDsHoldSQL("tag_ids", "kept") + " AND " + filterIDsHoldSQL("exclude_tag_ids", "merged") + "))"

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
