package testutil

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/moby/moby/client"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	// adminDatabase is the database the server is created with. It holds no
	// schema; CREATE and DROP DATABASE run from it, and a test may connect to
	// it when any database will do.
	adminDatabase = "test_db"

	// templateDatabase holds the migrated schema every test database copies.
	templateDatabase = "test_template"

	// maxConnections leaves room for suites that never call Cleanup, whose
	// pools each keep up to two idle connections. Postgres defaults to 100.
	maxConnections = 300

	// processLabel names the process that started a container, by its pid.
	processLabel = "psychic-homily.test-process"

	// containerLogLimit is how many bytes of a failed server's log its error
	// quotes.
	containerLogLimit = 4096

	// serverCommandTimeout bounds one CREATE or DROP DATABASE.
	serverCommandTimeout = time.Minute
)

// sessionIDEnv names the testcontainers session a process belongs to.
const sessionIDEnv = "TESTCONTAINERS_SESSION_ID"

// init puts each test binary in a testcontainers session of its own, and so
// gives it a reaper of its own. By default all binaries of one `go test` run
// share a reaper, which exits ten seconds after its last client; a binary that
// starts while it is being removed attaches to it and cannot start any
// container. testcontainers reads the variable once, on its first use.
func init() {
	if os.Getenv(sessionIDEnv) != "" {
		return
	}
	if err := os.Setenv(sessionIDEnv, uuid.NewString()); err != nil {
		panic(fmt.Sprintf("set %s: %v", sessionIDEnv, err))
	}
}

// testServer is a running Postgres server with a migrated template database.
type testServer struct {
	container testcontainers.Container
	host      string
	port      string
	databases atomic.Int64

	// lifeline keeps the server running; see attachLifeline. It must stay
	// reachable, because a garbage-collected connection is closed.
	lifeline client.HijackedResponse
}

// sharedTestServer returns the test binary's one server, starting and
// migrating it on the first call. Concurrent first callers wait for the same
// start. A failed start is not retried: every caller gets its error.
var sharedTestServer = sync.OnceValues(func() (*testServer, error) {
	_, thisFile, _, _ := runtime.Caller(0)
	return startTestServer(filepath.Join(filepath.Dir(thisFile), "..", "..", "db", "migrations"))
})

// startTestServer starts a server and migrates its template database. On an
// error it leaves no container behind.
func startTestServer(migrationDir string) (_ *testServer, err error) {
	ctx := context.Background()

	ctr, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "postgres:18",
			Cmd:          []string{"postgres", "-c", fmt.Sprintf("max_connections=%d", maxConnections)},
			Labels:       map[string]string{processLabel: strconv.Itoa(os.Getpid())},
			ExposedPorts: []string{"5432/tcp"},
			Env: map[string]string{
				"POSTGRES_DB":       adminDatabase,
				"POSTGRES_USER":     "test_user",
				"POSTGRES_PASSWORD": "test_password",
			},
			WaitingFor: wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(120 * time.Second),
		},
		Started: true,
	})
	defer func() {
		if err != nil {
			err = errors.Join(err, testcontainers.TerminateContainer(ctr))
		}
	}()
	if err != nil {
		return nil, fmt.Errorf("start postgres container: %w%s", err, containerLogs(ctx, ctr))
	}

	s := &testServer{container: ctr}
	if s.lifeline, err = attachLifeline(ctx, ctr.GetContainerID()); err != nil {
		return nil, fmt.Errorf("attach the container's lifeline: %w", err)
	}
	if s.host, err = ctr.Host(ctx); err != nil {
		return nil, fmt.Errorf("get container host: %w", err)
	}
	port, err := ctr.MappedPort(ctx, "5432")
	if err != nil {
		return nil, fmt.Errorf("get container port: %w", err)
	}
	s.port = port.Port()

	if err := s.createTemplate(migrationDir); err != nil {
		return nil, err
	}
	return s, nil
}

// containerLogs returns the end of a container's log for an error message, or
// "" when there is none to read.
func containerLogs(ctx context.Context, ctr testcontainers.Container) string {
	if ctr == nil {
		return ""
	}
	reader, err := ctr.Logs(ctx)
	if err != nil {
		return ""
	}
	defer func() { _ = reader.Close() }()
	logs, err := io.ReadAll(reader)
	if err != nil || len(logs) == 0 {
		return ""
	}
	return "\ncontainer log:\n" + string(logs[max(0, len(logs)-containerLogLimit):])
}

// attachLifeline ties the server's life to this process: a shell in the
// container reads from the returned connection and, when it closes, deletes
// the data and stops Postgres. The kernel closes it however the process ends:
// an exit, a -timeout panic, a kill.
//
// The testcontainers reaper removes the stopped container but does not stop the
// server in time: it acts only ten seconds after the process has ended, while
// the next packages of a whole-suite run start servers of their own, and not at
// all where it is disabled. The container is not created with
// Docker's AutoRemove because a server that fails to start would then take its
// exit code and log with it.
func attachLifeline(ctx context.Context, containerID string) (client.HijackedResponse, error) {
	docker, err := testcontainers.NewDockerClientWithOpts(ctx)
	if err != nil {
		return client.HijackedResponse{}, err
	}
	// An attached connection outlives the client that opened it.
	defer func() { _ = docker.Close() }()

	exec, err := docker.ExecCreate(ctx, containerID, client.ExecCreateOptions{
		AttachStdin: true,
		Cmd:         []string{"sh", "-c", `cat >/dev/null; rm -rf "$PGDATA"; kill -QUIT 1`},
	})
	if err != nil {
		return client.HijackedResponse{}, err
	}
	attached, err := docker.ExecAttach(ctx, exec.ID, client.ExecAttachOptions{})
	return attached.HijackedResponse, err
}

// createTemplate builds the migrated template and closes it to connections:
// Postgres refuses to copy a database that has a session connected.
func (s *testServer) createTemplate(migrationDir string) error {
	if err := s.adminExec("CREATE DATABASE " + templateDatabase); err != nil {
		return fmt.Errorf("create the template database: %w", err)
	}
	db, err := sql.Open("pgx", s.dsn(templateDatabase))
	if err != nil {
		return fmt.Errorf("connect to the template database: %w", err)
	}
	if err := errors.Join(applyMigrations(db, migrationDir), db.Close()); err != nil {
		return err
	}
	if err := s.adminExec("ALTER DATABASE " + templateDatabase + " WITH IS_TEMPLATE true ALLOW_CONNECTIONS false"); err != nil {
		return fmt.Errorf("close the template database: %w", err)
	}
	return nil
}

// createDatabase copies the template into a new database and returns its name.
func (s *testServer) createDatabase() (string, error) {
	name := fmt.Sprintf("%s_%d", adminDatabase, s.databases.Add(1))
	return name, s.adminExec("CREATE DATABASE " + name + " TEMPLATE " + templateDatabase)
}

// dropDatabase drops the named database, terminating the sessions a test left
// connected to it.
func (s *testServer) dropDatabase(name string) error {
	return s.adminExec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
}

// adminExec runs one statement on a connection of its own, so nothing a test
// does to its sessions can break the next call.
func (s *testServer) adminExec(statement string) error {
	ctx, cancel := context.WithTimeout(context.Background(), serverCommandTimeout)
	defer cancel()

	conn, err := s.connect(ctx, adminDatabase)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, statement); err != nil {
		return fmt.Errorf("%s: %w", statement, err)
	}
	return nil
}

func (s *testServer) connect(ctx context.Context, database string) (*pgx.Conn, error) {
	return pgx.Connect(ctx, s.dsn(database))
}

// dsn addresses the named database. jit=off matches the session setting
// db.Connect gives every production connection, so integration tests run
// statements without JIT, as production does. db.Connect itself cannot be
// called here: package db's tests import testutil.
func (s *testServer) dsn(database string) string {
	return fmt.Sprintf("host=%s port=%s user=test_user password=test_password dbname=%s sslmode=disable jit=off",
		s.host, s.port, database)
}
