package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSweepFailure(t *testing.T) {
	itemErr := errors.New("provider setup broken")
	cases := []struct {
		name      string
		attempted int
		failed    int
		lastErr   error
		wantErr   bool
	}{
		{"nothing attempted", 0, 0, nil, false},
		{"one of three failed", 3, 1, itemErr, false},
		{"none failed", 2, 0, nil, false},
		{"every attempted item failed", 3, 3, itemErr, true},
		{"every attempted item failed without an error value", 2, 2, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sweepFailure("station fetch", tc.attempted, tc.failed, tc.lastErr)
			if (err != nil) != tc.wantErr {
				t.Fatalf("sweepFailure(%d, %d) = %v, want error %v", tc.attempted, tc.failed, err, tc.wantErr)
			}
			if tc.wantErr && tc.lastErr != nil && !errors.Is(err, tc.lastErr) {
				t.Fatalf("the sweep error must wrap the last item's error, got %v", err)
			}
		})
	}
}

func TestBackfillSweepResultFailure(t *testing.T) {
	showErr := errors.New("backfill run failed")
	cases := []struct {
		name    string
		result  backfillSweepResult
		wantErr string
	}{
		{"empty sweep", backfillSweepResult{}, ""},
		{"listing failed", backfillSweepResult{listErr: errors.New("db down")}, "list backfill candidates: db down"},
		{"one of two attempted shows failed", backfillSweepResult{processed: 2, completed: 1, failed: 1, lastErr: showErr}, ""},
		{"every attempted show failed", backfillSweepResult{processed: 2, failed: 2, lastErr: showErr}, "every attempted show backfill failed (2 of 2)"},
		{
			"retired and skipped shows are not attempted",
			backfillSweepResult{processed: 3, retired: 1, skipped: 1, failed: 1, lastErr: showErr},
			"every attempted show backfill failed (1 of 1)",
		},
		{"only skipped shows", backfillSweepResult{processed: 2, skipped: 2}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.result.failure()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("failure() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("failure() = %v, want an error containing %q", err, tc.wantErr)
			}
		})
	}
}

// With no database every database-backed step fails, which is a whole-job
// failure for every loop whose cycle reads the database.
func TestRadioCycles_NoDatabase_FailTheWholeJob(t *testing.T) {
	svc := &RadioFetchService{
		radioService: &RadioService{db: nil},
		stopCh:       make(chan struct{}),
		logger:       testLogger(),
	}
	cases := []struct {
		loop    string
		run     func() cycleOutcome
		wantErr []string
	}{
		{"fetch", svc.runFetchCycle, []string{"list active stations"}},
		{"discover", svc.runDiscoverCycle, []string{"list active stations"}},
		{"backfill", svc.runBackfillCycle, []string{"list backfill candidates"}},
		{"janitor", svc.runJanitorCycle, []string{
			"lifecycle reconcile", "play_count reconcile", "backfill straggler sweep",
			"fetch-outage escalation", "show fetch-streak escalation",
		}},
		{"slot fetch", svc.runSlotFetchCycle, []string{"listing boundary-due shows", "listing live incomplete shows"}},
		{"affinity", func() cycleOutcome { return svc.runAffinityCycle(context.Background()) }, []string{"affinity computation"}},
		{"re-match", func() cycleOutcome { return svc.runReMatchCycle(context.Background()) }, []string{"database not initialized"}},
	}
	for _, tc := range cases {
		t.Run(tc.loop, func(t *testing.T) {
			out := tc.run()
			if out.err == nil {
				t.Fatalf("the %s cycle must report its whole-job failure", tc.loop)
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(out.err.Error(), want) {
					t.Errorf("the %s cycle's error %q must name %q", tc.loop, out.err, want)
				}
			}
			if out.rows != 0 {
				t.Errorf("the %s cycle did no work, rows = %d", tc.loop, out.rows)
			}
		})
	}
}
