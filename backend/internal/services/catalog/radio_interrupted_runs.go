package catalog

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// interruptedStationRunAge is how long a fetch, discover or backfill run may
// stay at 'running' before a server start closes it as interrupted. Sized
// from production's finished runs over the 90 days to 2026-12-20: the longest
// fetch took 809 s (p99 443 s), the longest discover 711 s and the longest
// backfill 31 s, so an hour is about 4.4 times the longest fetch.
const interruptedStationRunAge = time.Hour

// interruptedRematchRunAge is how long a re-match run may stay at 'running'
// before a server start closes it as interrupted. No re-match run had ever
// finished on production when this was set, so there is no duration to size
// it from; 6 hours leaves a re-match still running on the previous server
// during a deploy overlap alone.
const interruptedRematchRunAge = 6 * time.Hour

// interruptedRunDefaultAge applies to a run type interruptedRunAges does not
// list. It is the longest age, so an unlisted type is never closed early.
const interruptedRunDefaultAge = interruptedRematchRunAge

// interruptedRunAges is the age, per run type, past which a run still at
// 'running' is closed as interrupted. Every type in
// catalogm.RadioSyncRunTypes() has an entry.
var interruptedRunAges = map[string]time.Duration{
	catalogm.RadioSyncRunTypeFetch:    interruptedStationRunAge,
	catalogm.RadioSyncRunTypeDiscover: interruptedStationRunAge,
	catalogm.RadioSyncRunTypeBackfill: interruptedStationRunAge,
	catalogm.RadioSyncRunTypeRematch:  interruptedRematchRunAge,
}

// interruptedRunDetail is the detail of the error row recorded against a run
// closed as interrupted.
const interruptedRunDetail = "the server stopped before the run finished"

// CloseInterruptedSyncRuns closes the radio_sync_runs rows still at 'running'
// whose started_at is more than their run type's age (interruptedRunAges)
// before now: runs older than any run of their type is expected to last, so
// runs whose server stopped before finishing them. Each becomes
// 'failed' with finished_at = now and gains exactly one 'interrupted' error
// row. It returns the number of runs closed per run type; a type with none is
// absent.
//
// One statement does the close and the error rows, in one transaction, and
// only a row it moved off 'running' gets an error row. Two calls at once close
// each run once: the second waits on the first's row locks, then finds the
// rows no longer 'running'. A wait for any one lock longer than
// interruptedRunLockTimeout fails the call and closes nothing; ctx bounds the
// call as a whole.
//
// It writes nothing to radio_station_health, so the circuit breaker and the
// health row are as they were.
func (s *RadioService) CloseInterruptedSyncRuns(ctx context.Context, now time.Time) (map[string]int, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	var closed map[string]int
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '" + interruptedRunLockTimeout + "'").Error; err != nil {
			return fmt.Errorf("setting lock timeout: %w", err)
		}
		var err error
		closed, err = closeInterruptedSyncRuns(tx, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return closed, nil
}

// interruptedRunLockTimeout bounds how long CloseInterruptedSyncRuns waits for
// each lock another process holds, in Postgres interval syntax. A call that
// times out closes nothing, and its runs stay 'running' for a later call.
const interruptedRunLockTimeout = "5s"

// closeInterruptedSyncRuns is CloseInterruptedSyncRuns on db, which may be a
// transaction.
func closeInterruptedSyncRuns(db *gorm.DB, now time.Time) (map[string]int, error) {
	cutoffSQL, cutoffArgs := interruptedRunCutoffSQL(now)

	args := []any{catalogm.RadioSyncRunStatusFailed, now, now, catalogm.RadioSyncRunStatusRunning}
	args = append(args, cutoffArgs...)
	args = append(args, catalogm.RadioSyncRunErrorInterrupted, interruptedRunDetail, now)

	var rows []struct {
		RunType string
		Closed  int
	}
	err := db.Raw(`
		WITH closed AS (
			UPDATE radio_sync_runs
			SET status = ?, finished_at = ?, updated_at = ?
			WHERE status = ? AND started_at < `+cutoffSQL+`
			RETURNING id, run_type
		), recorded AS (
			INSERT INTO radio_sync_run_errors (sync_run_id, category, detail, created_at)
			SELECT id, ?, ?, ? FROM closed
		)
		SELECT run_type, COUNT(*) AS closed FROM closed GROUP BY run_type
	`, args...).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("closing interrupted radio sync runs: %w", err)
	}

	closed := make(map[string]int, len(rows))
	for _, r := range rows {
		closed[r.RunType] = r.Closed
	}
	return closed, nil
}

// interruptedRunCutoffSQL returns a CASE expression on run_type that yields
// each run type's cutoff (now minus its age), with the default age's cutoff
// for any other type, and the expression's arguments in order. The types are
// sorted so the statement text is the same on every call.
func interruptedRunCutoffSQL(now time.Time) (string, []any) {
	runTypes := make([]string, 0, len(interruptedRunAges))
	for runType := range interruptedRunAges {
		runTypes = append(runTypes, runType)
	}
	sort.Strings(runTypes)

	var b strings.Builder
	args := make([]any, 0, 2*len(runTypes)+1)
	b.WriteString("CASE run_type")
	for _, runType := range runTypes {
		b.WriteString(" WHEN ? THEN CAST(? AS timestamptz)")
		args = append(args, runType, now.Add(-interruptedRunAges[runType]))
	}
	b.WriteString(" ELSE CAST(? AS timestamptz) END")
	args = append(args, now.Add(-interruptedRunDefaultAge))
	return b.String(), args
}
