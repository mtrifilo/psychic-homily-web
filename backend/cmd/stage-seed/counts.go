package main

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// tableCount is one table's total rows and the rows in scope: the tool rows
// of the run's instance, or of every instance for clean --all.
type tableCount struct {
	table        string
	total, scope int64
}

// countTables counts every table the tool writes or deletes from, in one
// statement, so a reader can see a seed add exactly its scope's rows and a clean take exactly
// them away. The totals also move with anything else writing stage at the
// same moment, which the scope column does not.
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
		{"show_text_acts", "show_id = ANY(?)", []any{s}},
		{"show_dedup_keys", "show_id = ANY(?)", []any{s}},
		{"artist_relationships", "source_artist_id = ANY(?) OR target_artist_id = ANY(?)", []any{a, a}},
		{"artist_communities", "label_artist_id = ANY(?)", []any{a}},
		{"venue_show_alert_batch", "venue_id = ANY(?)", []any{v}},
		{"user_bookmarks", `user_id = ANY(?) AND ((entity_type = 'venue' AND entity_id = ANY(?))
			OR (entity_type = 'artist' AND entity_id = ANY(?)) OR (entity_type = 'show' AND entity_id = ANY(?)))`,
			[]any{u, v, a, s}},
		{"notification_log", "user_id = ANY(?) AND entity_type = ? AND entity_id = ANY(?)", []any{u, venueAlertType, v}},
	}
	cols := make([]string, 0, 2*len(specs))
	var args []any
	for _, spec := range specs {
		// #nosec G201 -- table and where are the literals above; values are bound.
		cols = append(cols,
			fmt.Sprintf("(SELECT count(*) FROM %s)", spec.table),
			fmt.Sprintf("(SELECT count(*) FROM %s WHERE %s)", spec.table, spec.where))
		args = append(args, spec.args...)
	}
	rows, err := tx.Raw("SELECT "+strings.Join(cols, ", "), args...).Rows()
	if err != nil {
		return nil, fmt.Errorf("count tables: %w", err)
	}
	defer func() { _ = rows.Close() }()
	values := make([]int64, len(cols))
	dest := make([]any, len(cols))
	for i := range values {
		dest[i] = &values[i]
	}
	if !rows.Next() {
		return nil, fmt.Errorf("count tables: no row")
	}
	if err := rows.Scan(dest...); err != nil {
		return nil, fmt.Errorf("count tables: %w", err)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count tables: %w", err)
	}
	out := make([]tableCount, len(specs))
	for i, spec := range specs {
		out[i] = tableCount{table: spec.table, total: values[2*i], scope: values[2*i+1]}
	}
	return out, nil
}

func (s *seeder) printCounts(label string, counts []tableCount) {
	s.printf("%s\n  %-24s %10s %8s\n", label, "table", "total", "in scope")
	for _, c := range counts {
		s.printf("  %-24s %10d %8d\n", c.table, c.total, c.scope)
	}
}
