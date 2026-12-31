package mbtool

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// ErrChanged is in the error of a write that found other rows than its plan has.
var ErrChanged = errors.New("something changed while this ran; make a new dry run")

// InsertCopies puts rows back with every value they had, ids and times included.
// A column that the table got since takes its default. One that it lost since is left
// out while it is null in every copy, and refused when one has a value for it.
func InsertCopies(tx *gorm.DB, table string, copies []json.RawMessage) error {
	if len(copies) == 0 {
		return nil
	}
	var live []string
	if err := tx.Raw(`SELECT attname FROM pg_attribute WHERE attrelid = CAST(? AS regclass) AND attnum > 0 AND NOT attisdropped`, table).Scan(&live).Error; err != nil {
		return fmt.Errorf("reading the columns of %s: %w", table, err)
	}
	var columns, lost []string
	for i, row := range copies {
		var of map[string]json.RawMessage
		if err := json.Unmarshal(row, &of); err != nil {
			return fmt.Errorf("a copied row of %s: %w", table, err)
		}
		// These names go into the statement as they are.
		names := SortedKeys(of)
		for _, name := range names {
			if slices.Contains(live, name) {
				continue
			}
			if string(of[name]) == "null" {
				lost = append(lost, name)
			} else {
				return fmt.Errorf("%s has no column %q any more, and the record has values for it", table, name)
			}
		}
		if i > 0 && !slices.Equal(names, columns) {
			return fmt.Errorf("the copied rows of %s have different columns", table)
		}
		columns = names
	}
	columns = slices.DeleteFunc(columns, func(name string) bool { return slices.Contains(lost, name) })
	list := `"` + strings.Join(columns, `", "`) + `"`
	if err := ExecOnAll(tx, copies, fmt.Sprintf(`INSERT INTO %[1]s (%[2]s) SELECT %[2]s FROM jsonb_populate_recordset(NULL::%[1]s, CAST(? AS jsonb))`, table, list)); err != nil {
		return fmt.Errorf("putting back the rows of %s: %w", table, err)
	}
	return nil
}

// ExecOnAll runs a statement over rows, given to it as one JSON document, and
// wants it to change as many.
func ExecOnAll[T any](tx *gorm.DB, rows []T, statement string) error {
	doc, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return Expect(tx.Exec(statement, string(doc)), len(rows))
}

// Expect refuses a statement that changed another number of rows than the plan has.
func Expect(res *gorm.DB, want int) error {
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != int64(want) {
		return fmt.Errorf("%d rows changed, the plan has %d: %w", res.RowsAffected, want, ErrChanged)
	}
	return nil
}
