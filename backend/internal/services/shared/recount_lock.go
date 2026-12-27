package shared

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LockForRecount locks the one row that row selects, whose stored totals the
// caller is about to recount from child rows, and reports whether it exists. It
// must run before the count: under READ COMMITTED a count sees only what had
// committed when it started, so two transactions that each counted first would
// each store a total without the other's vote.
//
// Lock order for a stored vote total: the vote rows first, then the row that
// holds the total, and more than one such row in ascending key order.
//
// NO KEY UPDATE and not UPDATE: inserting a child row already holds KEY SHARE
// on its parent, which UPDATE conflicts with, so two concurrent inserts that
// each then asked for UPDATE would deadlock.
func LockForRecount(row *gorm.DB) (bool, error) {
	var found []int
	err := row.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Select("1").Limit(1).Find(&found).Error
	return len(found) > 0, err
}
