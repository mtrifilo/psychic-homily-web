package shared

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

func TestDatabaseErrorClass(t *testing.T) {
	for want, err := range map[string]error{
		"22001":            &pgconn.PgError{Code: "22001"},
		"duplicated_key":   gorm.ErrDuplicatedKey,
		"foreign_key":      gorm.ErrForeignKeyViolated,
		"check_constraint": gorm.ErrCheckConstraintViolated,
		"none":             errors.New("venue with ID 9 not found"),
	} {
		if got := DatabaseErrorClass(fmt.Errorf("failed to create show: %w", err)); got != want {
			t.Errorf("DatabaseErrorClass(%v) = %q, want %q", err, got, want)
		}
	}
}
