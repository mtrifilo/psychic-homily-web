package testutil

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// applyMigrations reads all *.up.sql files from migrationDir, sorts them
// by filename (which gives numeric order), and executes them against db.
// It strips CONCURRENTLY from index builds: a migration file runs as one
// multi-statement query, which Postgres treats as a transaction, and a
// concurrent build is not allowed inside one.
func applyMigrations(db *sql.DB, migrationDir string) error {
	pattern := filepath.Join(migrationDir, "*.up.sql")
	files, err := filepath.Glob(pattern)
	if err != nil {
		return fmt.Errorf("failed to glob migration files: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("no migration files found in %s", migrationDir)
	}

	sort.Strings(files)

	for _, f := range files {
		content, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("failed to read migration %s: %w", filepath.Base(f), err)
		}

		migrationSQL := strings.ReplaceAll(string(content), "CONCURRENTLY ", "")

		if _, err := db.Exec(migrationSQL); err != nil {
			return fmt.Errorf("failed to run migration %s: %w", filepath.Base(f), err)
		}
	}
	return nil
}
