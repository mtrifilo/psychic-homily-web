package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"psychic-homily-backend/internal/config"
)

var (
	DB *gorm.DB
)

// connectTimeout bounds opening the database. A healthy server answers a
// connection in milliseconds, so a connection still waiting at the bound is
// one that is not being answered (a server that accepted TCP and never writes,
// a dial or lookup that never completes), and boot reports it instead of
// waiting with it. It is the same bound as the boot reads that follow the
// connect.
const connectTimeout = bootSchemaReadTimeout

// Connect opens the database, pings it, and sets DB. The first ping is bounded
// by connectTimeout. Every pool connection's dial and startup is bounded, per
// address tried, by connect_timeout on the DSN, which is connectTimeout unless
// the DSN or PGCONNECT_TIMEOUT sets its own. A server that accepts TCP and
// never answers therefore refuses boot instead of stalling it. Every pool
// connection's session runs with jit off unless the DSN has a jit key
// (withJITOff).
func Connect(cfg *config.Config) error {
	return connectWithin(cfg, connectTimeout)
}

// ConnectReadOnly is Connect for a program that must not write: the server opens
// every transaction of every session read-only. It refuses a DSN that turns
// that off.
func ConnectReadOnly(cfg *config.Config) error {
	readOnly := *cfg
	readOnly.Database.URL = withDefaultSetting(cfg.Database.URL, "default_transaction_read_only", "on")
	if err := Connect(&readOnly); err != nil {
		return err
	}
	var on string
	err := DB.Raw(`SHOW default_transaction_read_only`).Scan(&on).Error
	if err == nil && on == "on" {
		return nil
	}
	if sqlDB, dbErr := DB.DB(); dbErr == nil {
		_ = sqlDB.Close()
	}
	DB = nil
	if err != nil {
		return fmt.Errorf("checking that the session is read-only: %w", err)
	}
	return errors.New("the database session is not read-only; does the address set default_transaction_read_only?")
}

func connectWithin(cfg *config.Config, bound time.Duration) error {
	// Connect to database.
	//
	// TranslateError maps driver errors to GORM sentinel errors (e.g. Postgres
	// 23505 unique violations → gorm.ErrDuplicatedKey, 23503 FK violations →
	// gorm.ErrForeignKeyViolated). This lets the service layer discriminate on
	// errors.Is(err, gorm.ErrDuplicatedKey) instead of fragile substring
	// matching on the raw driver message. See services/shared/db_errors.go for
	// the canonical helper.
	//
	// GORM's automatic ping is unbounded, so it is off and pingWithin runs a
	// bounded one instead.
	dsn := connectDSN(cfg.Database.URL, bound)
	gormDB, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger:               newGormLogger(os.Stdout, cfg.Server.LogLevel == "debug"),
		TranslateError:       true,
		DisableAutomaticPing: true,
		NowFunc: func() time.Time {
			return time.Now().UTC()
		},
	})
	if err != nil {
		// gorm.Open closes the pool itself when it fails to initialize.
		return fmt.Errorf("failed to connect to database: %w", err)
	}

	// DB fails only when GORM holds no *sql.DB, so that path has no pool to
	// close. Every failure after it closes the pool before returning.
	sqlDB, err := gormDB.DB()
	if err != nil {
		return fmt.Errorf("failed to reach the underlying sql.DB: %w", err)
	}
	applyPoolBounds(sqlDB, cfg.Database)

	dialBound := effectiveConnectTimeout(dsn)
	if err := pingWithin(sqlDB, bound, dialBound); err != nil {
		_ = sqlDB.Close()
		return err
	}
	DB = gormDB

	// The pool shape and connect bound are logged, not just configured. Both are
	// the kind of assumption that fails silently: a wrong number keeps serving
	// and simply does the wrong thing. So they have to be readable from a
	// deploy's logs rather than inferred from the code.
	log.Printf("✅ Database connected successfully (pool: max_open=%d max_idle=%d conn_max_lifetime=%s; connect_timeout=%s)",
		cfg.Database.MaxOpenConns, cfg.Database.MaxIdleConns, cfg.Database.ConnMaxLifetime, describeBound(dialBound))
	return nil
}

// connectDSN is the DSN Connect opens: the configured one with the
// connect_timeout and jit defaults added. The timeout default must see the
// configured DSN itself, since it leaves a blank one blank, and withJITOff
// never returns a blank one.
func connectDSN(configured string, bound time.Duration) string {
	return withJITOff(withDefaultConnectTimeout(configured, bound))
}

// withDefaultConnectTimeout returns dsn with connect_timeout set to bound,
// unless dsn or PGCONNECT_TIMEOUT already sets one, which is kept. A blank dsn
// is returned as it is, so pgx reads it as it would without the bound. The
// setting is whole seconds, rounded up, since connect_timeout=0 is no bound at
// all.
func withDefaultConnectTimeout(dsn string, bound time.Duration) string {
	if os.Getenv("PGCONNECT_TIMEOUT") != "" || strings.TrimSpace(dsn) == "" {
		return dsn
	}
	seconds := max(int(math.Ceil(bound.Seconds())), 1)
	return withDefaultSetting(dsn, "connect_timeout", strconv.Itoa(seconds))
}

// withJITOff returns dsn with jit=off, unless dsn has a jit key of its own,
// which is kept. Only that exact, lower-case key counts: jit set through
// options (-c jit=...), a service file, or a key in another case still gets
// jit=off added, and Postgres applies the added parameter over options.
//
// pgx sends a DSN key it does not consume as a startup parameter, so every
// connection of the pool begins its session with JIT off, at no extra round
// trip, and the setting holds on any database the backend reaches, whatever
// that database's own setting.
//
// JIT is off because the catalog listing queries plan far above
// jit_above_cost, and on production LLVM compilation was most of their run
// time (seconds per request against a few hundred milliseconds without it,
// same plan). A startup parameter needs a direct connection to Postgres or a
// pooler that forwards it: a pooler that rejects unknown startup parameters
// refuses every connection.
func withJITOff(dsn string) string {
	return withDefaultSetting(dsn, "jit", "off")
}

// withDefaultSetting returns dsn with key set to value, unless dsn already
// sets key, which is kept. It accepts both DSN forms pgx does: a postgres://
// or postgresql:// URL, and keyword/value; key and value must need no quoting
// or escaping in either form. pgx reads '#' in a URL as data, not as the start
// of a fragment, so the setting always goes at the end; a '?' in the user or
// password is data too, so the query is looked for after them.
func withDefaultSetting(dsn, key, value string) string {
	setting := key + "=" + value

	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		// pgx keeps the last value of a repeated keyword, so a leading setting
		// is the default an explicit one later in dsn replaces. Leading also
		// keeps it out of a trailing empty value ("dbname=" would read a
		// following setting as its value).
		return setting + " " + dsn
	}

	_, afterUserinfo, _ := strings.Cut(dsn, "://")
	if i := strings.IndexAny(afterUserinfo, "@/"); i >= 0 && afterUserinfo[i] == '@' {
		afterUserinfo = afterUserinfo[i+1:]
	}
	_, query, hasQuery := strings.Cut(afterUserinfo, "?")
	if values, _ := url.ParseQuery(query); values.Has(key) {
		return dsn
	}
	separator := "?"
	if hasQuery {
		separator = "&"
		if query == "" || strings.HasSuffix(query, "&") {
			separator = ""
		}
	}
	return dsn + separator + setting
}

// effectiveConnectTimeout is the connect timeout pgx applies to dsn, with
// PGCONNECT_TIMEOUT folded in. Zero means none.
func effectiveConnectTimeout(dsn string) time.Duration {
	parsed, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return 0
	}
	return parsed.ConnectTimeout
}

// pingWithin runs the first ping, which also opens the first connection, with
// a context that ends after bound. A ping that ran out of time says so and
// names the bound that ended it. That is dialBound when it is set and shorter,
// since the dial then gives up first; it applies per address, so a DSN with
// several addresses can wait a multiple of it before bound ends the ping.
func pingWithin(sqlDB *sql.DB, bound, dialBound time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	err := sqlDB.PingContext(ctx)
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		if dialBound > 0 && dialBound < bound {
			return fmt.Errorf("database did not answer within %s per address (connect_timeout): %w", dialBound, err)
		}
		return fmt.Errorf("database did not answer within %s: %w", bound, err)
	}
	return fmt.Errorf("failed to connect to database: %w", err)
}

func describeBound(bound time.Duration) string {
	if bound == 0 {
		return "none"
	}
	return bound.String()
}

// applyPoolBounds sizes the database/sql pool behind GORM.
//
// database/sql leaves max-open UNLIMITED by default, so any path that fans out
// (a batch's per-item background writes, alert fan-out, discovery import) can
// open a connection per unit of work until the SERVER refuses, which surfaces
// as "too many connections" on unrelated requests rather than as slowness here.
// A bounded pool queues instead. The numbers come from internal/config.
func applyPoolBounds(sqlDB *sql.DB, cfg config.DatabaseConfig) {
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
}

// newGormLogger is GORM's logger writing to w at Warn, or at Info with color
// when debug is set. ErrRecordNotFound is application-level branching
// (lookup-or-create, radio matching against unmatched plays), not an error
// worth surfacing, so it is not logged; neither is a statement canceled by
// its context (canceledStatementFilter).
func newGormLogger(w io.Writer, debug bool) logger.Interface {
	gormLogger := logger.New(canceledStatementFilter{log.New(w, "", log.LstdFlags)}, logger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
		Colorful:                  debug,
	})
	if debug {
		gormLogger = gormLogger.LogMode(logger.Info)
	}
	return gormLogger
}

// canceledStatementFilter writes every line GORM's logger formats except one
// whose arguments include an error wrapping context.Canceled, which it drops.
// GORM passes a failed statement's error as an argument of its trace line, so
// this drops the trace of a statement canceled by its context. A canceled
// context is the caller giving up (shutdown landing mid-query, a client that
// disconnected); the caller still receives the error, and it says nothing
// about the database. A statement that ran out its deadline is still logged,
// since a deadline cannot tell shutdown from a query that took too long.
//
// It filters at the writer rather than wrapping logger.Interface because GORM
// attributes each line to the first stack frame outside GORM, which a wrapper
// around Trace would become.
type canceledStatementFilter struct {
	logger.Writer
}

func (f canceledStatementFilter) Printf(format string, args ...any) {
	for _, arg := range args {
		if err, ok := arg.(error); ok && errors.Is(err, context.Canceled) {
			return
		}
	}
	f.Writer.Printf(format, args...)
}

// GetDB returns the database connection
func GetDB() *gorm.DB {
	return DB
}
