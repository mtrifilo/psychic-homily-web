package main

import (
	"fmt"

	"gorm.io/gorm"
)

// tableCount is one table's total rows and the rows in scope: the tool rows
// of the run's instance, or of every instance for clean --all.
type tableCount struct {
	table        string
	total, scope int64
}

// countTables counts every table the tool writes, so a reader can see a seed
// add exactly its scope's rows and a clean take exactly them away. The totals
// also move with anything else writing stage at the same moment, which the
// scope column does not.
func countTables(tx *gorm.DB, scope rowSet, testUsers []int64) ([]tableCount, error) {
	v, a, s, u := idArray(scope.venues), idArray(scope.artists), idArray(scope.shows), idArray(testUsers)
	specs := []struct {
		table string
		where string
		args  []any
	}{
		{"venues", "id = ANY(?)", []any{v}},
		{"artists", "id = ANY(?)", []any{a}},
		{"shows", "id = ANY(?)", []any{s}},
		{"show_venues", "show_id = ANY(?)", []any{s}},
		{"show_artists", "show_id = ANY(?)", []any{s}},
		{"show_dedup_keys", "show_id = ANY(?)", []any{s}},
		{"venue_show_alert_batch", "venue_id = ANY(?)", []any{v}},
		{"user_bookmarks", `user_id = ANY(?) AND ((entity_type = 'venue' AND entity_id = ANY(?))
			OR (entity_type = 'artist' AND entity_id = ANY(?)) OR (entity_type = 'show' AND entity_id = ANY(?)))`,
			[]any{u, v, a, s}},
		{"notification_log", "user_id = ANY(?) AND entity_type = ? AND entity_id = ANY(?)", []any{u, venueAlertType, v}},
	}
	out := make([]tableCount, 0, len(specs))
	for _, spec := range specs {
		var row struct {
			Total int64 `gorm:"column:total"`
			Scope int64 `gorm:"column:scope"`
		}
		// #nosec G201 -- table and where are the literals above; values are bound.
		q := fmt.Sprintf("SELECT (SELECT count(*) FROM %[1]s) AS total, (SELECT count(*) FROM %[1]s WHERE %[2]s) AS scope", spec.table, spec.where)
		if err := tx.Raw(q, spec.args...).Scan(&row).Error; err != nil {
			return nil, fmt.Errorf("count %s: %w", spec.table, err)
		}
		out = append(out, tableCount{table: spec.table, total: row.Total, scope: row.Scope})
	}
	return out, nil
}

func (s *seeder) printCounts(label string, counts []tableCount) {
	s.printf("%s\n  %-24s %10s %8s\n", label, "table", "total", "in scope")
	for _, c := range counts {
		s.printf("  %-24s %10d %8d\n", c.table, c.total, c.scope)
	}
}
