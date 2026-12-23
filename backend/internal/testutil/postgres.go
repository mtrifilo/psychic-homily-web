package testutil

import (
	"fmt"
	"os"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// TestDatabase is one caller's private, fully migrated database.
type TestDatabase struct {
	DB *gorm.DB
	// Container is the server this test binary's databases all live on.
	// Terminating it or changing a server setting reaches every other suite
	// in the package.
	Container testcontainers.Container

	drop func() error
}

// Cleanup closes DB's pool and drops the database, ending any session still
// connected to it. The server keeps running for the package's other suites.
func (td *TestDatabase) Cleanup() {
	if td.drop == nil {
		return
	}
	if err := td.drop(); err != nil {
		// Database names are never reused, so a database left behind cannot
		// reach another suite.
		fmt.Fprintf(os.Stderr, "testutil: test database not dropped: %v\n", err)
	}
}

// SetupTestPostgres returns a connection to a new database holding the
// migrated schema and nothing another caller wrote. Call Cleanup() in
// TearDownSuite to drop it.
//
// The databases of one test binary share one server, so state Postgres keeps
// per server is shared too: settings, roles, max_connections, and the rows of
// pg_stat_activity and pg_locks, which a test must filter by database. It is
// safe for concurrent callers.
func SetupTestPostgres(t *testing.T) *TestDatabase {
	t.Helper()

	server, err := sharedTestServer()
	if err != nil {
		t.Fatalf("failed to set up the package's test postgres server: %v", err)
	}
	name, err := server.createDatabase()
	if err != nil {
		t.Fatalf("failed to create a test database: %v", err)
	}

	// Match production db.Connect: TranslateError so integration tests see the
	// same wrapped sentinels (gorm.ErrDuplicatedKey, etc.).
	db, err := gorm.Open(postgres.Open(server.dsn(name)), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("failed to connect to test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}

	return &TestDatabase{
		DB:        db,
		Container: server.container,
		drop: func() error {
			closeErr := sqlDB.Close()
			if err := server.dropDatabase(name); err != nil {
				return err
			}
			return closeErr
		},
	}
}
