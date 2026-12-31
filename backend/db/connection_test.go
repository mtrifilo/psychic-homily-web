package db

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/testutil"
)

// connectReturnSlack is how far past its bound a refused connect may return:
// the bound ends the wait, and closing the pool and the dial follow it.
const connectReturnSlack = 3 * time.Second

// connectConfig returns a config for dsn and restores DB when the test ends,
// since Connect sets it.
func connectConfig(t *testing.T, dsn string) *config.Config {
	t.Helper()
	// An empty PGCONNECT_TIMEOUT is unset to pgx, so the DSN alone decides.
	t.Setenv("PGCONNECT_TIMEOUT", "")
	saved := DB
	t.Cleanup(func() { DB = saved })
	DB = nil
	return &config.Config{Database: config.DatabaseConfig{URL: dsn, MaxOpenConns: 2, MaxIdleConns: 1}}
}

// connectReturn runs connect and returns how long it took and its error,
// failing the test if it has not returned by limit.
func connectReturn(t *testing.T, limit time.Duration, connect func() error) (time.Duration, error) {
	t.Helper()
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- connect() }()
	select {
	case err := <-done:
		return time.Since(start), err
	case <-time.After(limit):
		t.Fatalf("connect still waiting after %s against a server that never answers", limit)
		return 0, nil
	}
}

// A server that accepts TCP and never answers is the case boot must refuse
// rather than wait on: nothing else in Connect ends that wait.
func TestConnectRefusesUnansweringDatabaseWithinBound(t *testing.T) {
	cfg := connectConfig(t, testutil.UnansweringDSN(t))

	took, err := connectReturn(t, connectTimeout+connectReturnSlack, func() error { return Connect(cfg) })

	require.Error(t, err)
	require.ErrorContains(t, err, "database did not answer within 10s")
	require.GreaterOrEqual(t, took, connectTimeout-time.Second,
		"a refusal well before the bound is some other failure than the bound")
	require.Nil(t, DB, "a refused connect must not leave a handle behind")
}

// The ping bound holds on its own when the DSN turns the dial bound off
// (connect_timeout=0 is libpq's "wait indefinitely").
func TestConnectWithinPingBoundCoversAnUnboundedDial(t *testing.T) {
	cfg := connectConfig(t, testutil.UnansweringDSN(t)+" connect_timeout=0")

	_, err := connectReturn(t, time.Second+connectReturnSlack, func() error { return connectWithin(cfg, time.Second) })

	require.ErrorContains(t, err, "database did not answer within 1s")
}

// An explicit connect_timeout on the DSN is kept and reaches pgx, in both DSN
// forms: a shorter one ends the wait before the ping bound does, and the
// refusal names it.
func TestConnectWithinNamesTheShorterDialBound(t *testing.T) {
	keyword := testutil.UnansweringDSN(t)
	parsed, err := pgconn.ParseConfig(keyword)
	require.NoError(t, err)
	urlForm := fmt.Sprintf("postgres://nobody@127.0.0.1:%d/nothing?sslmode=disable&connect_timeout=1", parsed.Port)

	for name, dsn := range map[string]string{"keyword/value": keyword + " connect_timeout=1", "url": urlForm} {
		t.Run(name, func(t *testing.T) {
			cfg := connectConfig(t, dsn)

			_, err := connectReturn(t, time.Second+connectReturnSlack, func() error { return connectWithin(cfg, 30*time.Second) })

			require.ErrorContains(t, err, "database did not answer within 1s per address (connect_timeout)")
		})
	}
}

func TestWithDefaultConnectTimeout(t *testing.T) {
	cases := []struct {
		name        string
		dsn         string
		want        string
		wantTimeout time.Duration
	}{
		{"keyword/value without one", "host=db port=5432 dbname=app", "connect_timeout=10 host=db port=5432 dbname=app", 10 * time.Second},
		{"keyword/value with one", "host=db connect_timeout=3 dbname=app", "connect_timeout=10 host=db connect_timeout=3 dbname=app", 3 * time.Second},
		{"keyword/value with spaced one", "host=db connect_timeout = 3", "connect_timeout=10 host=db connect_timeout = 3", 3 * time.Second},
		{"keyword/value ending in an empty value", "host=db dbname=", "connect_timeout=10 host=db dbname=", 10 * time.Second},
		{"keyword/value with the key inside a quoted value", "host=db password='a connect_timeout=1 b'", "connect_timeout=10 host=db password='a connect_timeout=1 b'", 10 * time.Second},
		{"url without a query", "postgres://u:p@db:5432/app", "postgres://u:p@db:5432/app?connect_timeout=10", 10 * time.Second},
		{"url with a query", "postgres://u:p@db:5432/app?sslmode=disable", "postgres://u:p@db:5432/app?sslmode=disable&connect_timeout=10", 10 * time.Second},
		{"url with an empty query", "postgres://u:p@db:5432/app?", "postgres://u:p@db:5432/app?connect_timeout=10", 10 * time.Second},
		{"url with a trailing ampersand", "postgres://u:p@db/app?sslmode=disable&", "postgres://u:p@db/app?sslmode=disable&connect_timeout=10", 10 * time.Second},
		{"url with one", "postgres://u:p@db/app?connect_timeout=3&sslmode=disable", "postgres://u:p@db/app?connect_timeout=3&sslmode=disable", 3 * time.Second},
		{"postgresql scheme", "postgresql://u:p@db/app", "postgresql://u:p@db/app?connect_timeout=10", 10 * time.Second},
		{"url with a hash in the password", "postgres://u:p#w@db/app", "postgres://u:p#w@db/app?connect_timeout=10", 10 * time.Second},
		{"url with a hash in a query value", "postgres://u:p@db/app?application_name=a#b", "postgres://u:p@db/app?application_name=a#b&connect_timeout=10", 10 * time.Second},
		{"url with a question mark in the password", "postgres://u:p?w@db/app", "postgres://u:p?w@db/app?connect_timeout=10", 10 * time.Second},
		{"url with a question mark in the password and a query", "postgres://u:p?w@db/app?sslmode=disable", "postgres://u:p?w@db/app?sslmode=disable&connect_timeout=10", 10 * time.Second},
		{"multi-host url", "postgres://u:p@a:5432,b:5432/app", "postgres://u:p@a:5432,b:5432/app?connect_timeout=10", 10 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PGCONNECT_TIMEOUT", "")
			got := withDefaultConnectTimeout(tc.dsn, connectTimeout)
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantTimeout, effectiveConnectTimeout(got), "the bound pgx reads from the rewritten DSN")
		})
	}

	t.Run("the rewrite leaves every other setting as pgx read it", func(t *testing.T) {
		t.Setenv("PGCONNECT_TIMEOUT", "")
		for _, dsn := range []string{"host=db dbname=", "host=db user=app password=", "host=db password='a connect_timeout=1 b'"} {
			before, err := pgconn.ParseConfig(dsn)
			require.NoError(t, err)
			after, err := pgconn.ParseConfig(withDefaultConnectTimeout(dsn, connectTimeout))
			require.NoError(t, err)
			require.Equal(t, before.Database, after.Database, dsn)
			require.Equal(t, before.User, after.User, dsn)
			require.Equal(t, before.Password, after.Password, dsn)
		}
	})

	t.Run("a blank DSN is left for pgx to read as it would", func(t *testing.T) {
		t.Setenv("PGCONNECT_TIMEOUT", "")
		for _, dsn := range []string{"", "   "} {
			require.Equal(t, dsn, withDefaultConnectTimeout(dsn, connectTimeout))
		}
	})

	t.Run("a sub-second bound rounds up rather than to no bound", func(t *testing.T) {
		t.Setenv("PGCONNECT_TIMEOUT", "")
		require.Equal(t, "connect_timeout=1 host=db", withDefaultConnectTimeout("host=db", 500*time.Millisecond))
	})

	t.Run("PGCONNECT_TIMEOUT is kept", func(t *testing.T) {
		t.Setenv("PGCONNECT_TIMEOUT", "4")
		dsn := "postgres://u:p@db/app"
		require.Equal(t, dsn, withDefaultConnectTimeout(dsn, connectTimeout))
		require.Equal(t, 4*time.Second, effectiveConnectTimeout(dsn))
	})
}

func TestWithJITOff(t *testing.T) {
	cases := []struct {
		name    string
		dsn     string
		want    string
		wantJIT string
	}{
		{"keyword/value without one", "host=db port=5432 dbname=app", "jit=off host=db port=5432 dbname=app", "off"},
		{"keyword/value with one", "host=db jit=on dbname=app", "jit=off host=db jit=on dbname=app", "on"},
		{"keyword/value ending in an empty value", "host=db dbname=", "jit=off host=db dbname=", "off"},
		{"blank", "", "jit=off ", "off"},
		{"url without a query", "postgres://u:p@db:5432/app", "postgres://u:p@db:5432/app?jit=off", "off"},
		{"url with a query", "postgres://u:p@db/app?sslmode=disable&application_name=api", "postgres://u:p@db/app?sslmode=disable&application_name=api&jit=off", "off"},
		{"url with an empty query", "postgres://u:p@db/app?", "postgres://u:p@db/app?jit=off", "off"},
		{"url with a trailing ampersand", "postgres://u:p@db/app?sslmode=disable&", "postgres://u:p@db/app?sslmode=disable&jit=off", "off"},
		{"url with one", "postgres://u:p@db/app?jit=on&sslmode=disable", "postgres://u:p@db/app?jit=on&sslmode=disable", "on"},
		{"postgresql scheme", "postgresql://u:p@db/app", "postgresql://u:p@db/app?jit=off", "off"},
		{"url with a hash in the password", "postgres://u:p#w@db/app", "postgres://u:p#w@db/app?jit=off", "off"},
		{"url with a hash in a query value", "postgres://u:p@db/app?application_name=a#b", "postgres://u:p@db/app?application_name=a#b&jit=off", "off"},
		{"url with a question mark in the password", "postgres://u:p?w@db/app", "postgres://u:p?w@db/app?jit=off", "off"},
		{"url with the key's text in the password", "postgres://u:p?jit=on@db/app", "postgres://u:p?jit=on@db/app?jit=off", "off"},
		{"multi-host url", "postgres://u:p@a:5432,b:5432/app", "postgres://u:p@a:5432,b:5432/app?jit=off", "off"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := withJITOff(tc.dsn)
			require.Equal(t, tc.want, got)
			parsed, err := pgconn.ParseConfig(got)
			require.NoError(t, err)
			require.Equal(t, tc.wantJIT, parsed.RuntimeParams["jit"], "the startup parameter pgx sends")
		})
	}

	// Every setting the configured DSN already carries reaches pgx from the
	// DSN Connect opens as it did before.
	t.Run("the DSN Connect opens leaves every other setting as pgx read it", func(t *testing.T) {
		t.Setenv("PGCONNECT_TIMEOUT", "")
		for _, dsn := range []string{
			"postgres://u:p@db:6543/app?sslmode=disable&application_name=api&connect_timeout=3&statement_timeout=5000",
			"postgres://u:p@db/app?sslmode=require&search_path=public",
			"postgres://u:p#w@db/app?application_name=a#b",
			"host=db port=6543 user=u password='a jit=on b' dbname=app sslmode=disable application_name=api connect_timeout=3",
			"host=db user=app dbname=",
			"",
		} {
			before, err := pgconn.ParseConfig(dsn)
			require.NoError(t, err)
			after, err := pgconn.ParseConfig(connectDSN(dsn, connectTimeout))
			require.NoError(t, err)

			require.Equal(t, before.Host, after.Host, dsn)
			require.Equal(t, before.Port, after.Port, dsn)
			require.Equal(t, before.Database, after.Database, dsn)
			require.Equal(t, before.User, after.User, dsn)
			require.Equal(t, before.Password, after.Password, dsn)
			require.Equal(t, before.TLSConfig == nil, after.TLSConfig == nil, dsn)
			require.Len(t, after.Fallbacks, len(before.Fallbacks), dsn)
			require.Equal(t, "off", after.RuntimeParams["jit"], dsn)
			delete(after.RuntimeParams, "jit")
			require.Equal(t, before.RuntimeParams, after.RuntimeParams, dsn)
			if before.ConnectTimeout != 0 || strings.TrimSpace(dsn) == "" {
				require.Equal(t, before.ConnectTimeout, after.ConnectTimeout, dsn)
			}
		}
	})
}

// A database that refuses the connection fails fast with the driver's error,
// not the bound, and leaves no handle behind.
func TestConnectReportsARefusedConnectionWithoutTheBound(t *testing.T) {
	cfg := connectConfig(t, refusingDSN(t))

	took, err := connectReturn(t, connectReturnSlack, func() error { return connectWithin(cfg, 30*time.Second) })

	require.ErrorContains(t, err, "failed to connect to database:")
	require.NotContains(t, err.Error(), "did not answer within")
	require.Less(t, took, connectReturnSlack)
	require.Nil(t, DB)
}

// A failed connect closes the pool it opened. Each open database/sql pool runs
// one connection-opener goroutine until it is closed, so an opener goroutine
// created after the test started belongs to a pool opened since then that
// nothing has closed. The test looks only at those because Close does not
// wait for an opener to exit: a pool an earlier test closed can still be
// running its opener at the start and stop at any point after.
func TestConnectClosesThePoolWhenItFails(t *testing.T) {
	dsn := refusingDSN(t)
	cfg := connectConfig(t, dsn)
	before := poolOpeners()

	// The check sees a pool left open, so finding no new opener after the
	// connect below means that pool was closed.
	leaked, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard, DisableAutomaticPing: true})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return poolOpenersSince(before) == 1 }, 2*time.Second, 10*time.Millisecond)
	leakedDB, err := leaked.DB()
	require.NoError(t, err)
	require.NoError(t, leakedDB.Close())
	require.Eventually(t, func() bool { return poolOpenersSince(before) == 0 }, 2*time.Second, 10*time.Millisecond)

	require.Error(t, connectWithin(cfg, 30*time.Second))
	require.Eventually(t, func() bool { return poolOpenersSince(before) == 0 }, 2*time.Second, 10*time.Millisecond,
		"a failed connect left its pool open")
}

// refusingDSN returns a DSN for a local port nothing listens on.
func refusingDSN(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	return fmt.Sprintf("host=127.0.0.1 port=%d user=nobody dbname=nothing sslmode=disable", port)
}

// poolOpenersSince counts the pool opener goroutines running now that were not
// in before.
func poolOpenersSince(before map[string]bool) int {
	count := 0
	for id := range poolOpeners() {
		if !before[id] {
			count++
		}
	}
	return count
}

// poolOpeners returns the IDs of the database/sql pool opener goroutines in
// this process, one per pool that is not closed or whose opener has not yet
// exited. Goroutine IDs are never reused, so an ID names one pool for the life
// of the process. An opener is found by the "created by database/sql.OpenDB"
// line of its trace rather than by its connectionOpener frame, which a
// goroutine that has not run yet does not show.
func poolOpeners() map[string]bool {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	openers := map[string]bool{}
	for _, trace := range bytes.Split(buf, []byte("\n\n")) {
		if !bytes.Contains(trace, []byte("\ncreated by database/sql.OpenDB")) {
			continue
		}
		id, _, _ := bytes.Cut(bytes.TrimPrefix(trace, []byte("goroutine ")), []byte(" "))
		openers[string(id)] = true
	}
	return openers
}

func TestDescribeBound(t *testing.T) {
	require.Equal(t, "none", describeBound(0))
	require.Equal(t, "10s", describeBound(connectTimeout))
}

// A healthy server connects through the URL form the deploy uses, with the
// bounded ping on and the default connect_timeout on the DSN.
func TestConnectHealthyDatabase(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	ctx := context.Background()
	host, err := td.Container.Host(ctx)
	require.NoError(t, err)
	port, err := td.Container.MappedPort(ctx, "5432")
	require.NoError(t, err)

	dsn := fmt.Sprintf("postgres://test_user:test_password@%s:%s/test_db?sslmode=disable", host, port.Port())
	cfg := connectConfig(t, dsn)

	require.NoError(t, Connect(cfg))
	require.NotNil(t, DB)
	sqlDB, err := DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, sqlDB.Ping())
	require.Equal(t, 2, sqlDB.Stats().MaxOpenConnections)

	var one int
	require.NoError(t, DB.Raw("SELECT 1").Scan(&one).Error)
	require.Equal(t, 1, one)
}

// Every connection Connect's pool opens runs with jit off, in both DSN forms,
// on a server whose own default is on.
func TestConnectSessionsRunWithJITOff(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	ctx := context.Background()
	host, err := td.Container.Host(ctx)
	require.NoError(t, err)
	port, err := td.Container.MappedPort(ctx, "5432")
	require.NoError(t, err)

	// A session opened without withJITOff shows the server's own default.
	bare, err := pgconn.Connect(ctx, fmt.Sprintf("host=%s port=%s user=test_user password=test_password dbname=test_db sslmode=disable", host, port.Port()))
	require.NoError(t, err)
	shown, err := bare.Exec(ctx, "SHOW jit").ReadAll()
	require.NoError(t, bare.Close(ctx))
	require.NoError(t, err)
	require.Len(t, shown, 1)
	require.Len(t, shown[0].Rows, 1)
	require.Equal(t, "on", string(shown[0].Rows[0][0]), "a server whose own default is jit off would prove nothing")

	// Integration tests run their sessions as production does.
	var testutilJIT string
	require.NoError(t, td.DB.Raw("SHOW jit").Scan(&testutilJIT).Error)
	require.Equal(t, "off", testutilJIT)

	for name, dsn := range map[string]string{
		"url":           fmt.Sprintf("postgres://test_user:test_password@%s:%s/test_db?sslmode=disable&application_name=jit-check", host, port.Port()),
		"keyword/value": fmt.Sprintf("host=%s port=%s user=test_user password=test_password dbname=test_db sslmode=disable application_name=jit-check", host, port.Port()),
	} {
		t.Run(name, func(t *testing.T) {
			cfg := connectConfig(t, dsn)
			require.NoError(t, Connect(cfg))
			sqlDB, err := DB.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })

			// Holding every connection the pool allows at once makes each a
			// distinct session, so none is a reused one checked twice.
			conns := make([]*sql.Conn, cfg.Database.MaxOpenConns)
			for i := range conns {
				conns[i], err = sqlDB.Conn(ctx)
				require.NoError(t, err)
				t.Cleanup(func() { _ = conns[i].Close() })
			}
			pids := map[int]bool{}
			for i, conn := range conns {
				var jit, appName string
				var pid int
				require.NoError(t, conn.QueryRowContext(ctx,
					"SELECT current_setting('jit'), current_setting('application_name'), pg_backend_pid()").Scan(&jit, &appName, &pid))
				t.Logf("pool connection %d (backend pid %d): jit=%s application_name=%s", i, pid, jit, appName)
				require.Equal(t, "off", jit)
				require.Equal(t, "jit-check", appName, "the DSN's other runtime parameters still reach the server")
				pids[pid] = true
			}
			require.Len(t, pids, len(conns))
		})
	}
}

func TestConnectReadOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	td := testutil.SetupTestPostgres(t)
	t.Cleanup(td.Cleanup)
	dsn := td.DB.Dialector.(*postgres.Dialector).DSN

	cfg := connectConfig(t, dsn)
	require.NoError(t, ConnectReadOnly(cfg))
	require.Equal(t, dsn, cfg.Database.URL, "the caller's config is left as it was")
	err := DB.Exec(`CREATE TABLE written (id int)`).Error
	require.ErrorContains(t, err, "read-only transaction")
	sqlDB, err := DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	DB = nil
	cfg.Database.URL = withDefaultSetting(dsn, "default_transaction_read_only", "off")
	require.ErrorContains(t, ConnectReadOnly(cfg), "not read-only")
	require.Nil(t, DB, "a refused session must not leave a handle behind")
}
