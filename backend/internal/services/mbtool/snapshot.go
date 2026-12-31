package mbtool

import (
	"database/sql"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// ReadOnlySnapshot calls read in one read-only transaction, so the server
// refuses any write and every read sees the same state. It calls nothing when
// the server does not report the transaction read-only, as when the handle is
// already inside another one.
func ReadOnlySnapshot(database *gorm.DB, read func(tx *gorm.DB) error) error {
	return database.Transaction(func(tx *gorm.DB) error {
		var readOnly string
		if err := tx.Raw(`SHOW transaction_read_only`).Scan(&readOnly).Error; err != nil {
			return fmt.Errorf("checking the transaction is read-only: %w", err)
		}
		if readOnly != "on" {
			return errors.New("the transaction is not read-only; nothing was read")
		}
		return read(tx)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}
