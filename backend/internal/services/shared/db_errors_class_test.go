package shared

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

func TestDatabaseErrorClass(t *testing.T) {
	for want, err := range map[string]error{
		"connection":       context.DeadlineExceeded,
		"22001":            &pgconn.PgError{Code: "22001"},
		"duplicated_key":   gorm.ErrDuplicatedKey,
		"foreign_key":      gorm.ErrForeignKeyViolated,
		"check_constraint": gorm.ErrCheckConstraintViolated,
		"none":             errors.New("something else"),
	} {
		if got := DatabaseErrorClass(fmt.Errorf("failed to create show: %w", err)); got != want {
			t.Errorf("DatabaseErrorClass(%v) = %q, want %q", err, got, want)
		}
	}
	for _, err := range []error{driver.ErrBadConn, io.ErrUnexpectedEOF} {
		if got := DatabaseErrorClass(err); got != "connection" {
			t.Errorf("DatabaseErrorClass(%v) = %q, want connection", err, got)
		}
	}
}
