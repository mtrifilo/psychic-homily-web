package catalog

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"psychic-homily-backend/internal/services/contracts"
)

func TestSweepFailure(t *testing.T) {
	cases := []struct {
		name      string
		attempted int
		failed    int
		detail    string
		wantErr   string
	}{
		{"nothing attempted", 0, 0, "", ""},
		{"one of three failed", 3, 1, "last error: x", ""},
		{"none failed", 2, 0, "", ""},
		{"every attempted item failed", 3, 3, "last error: x", "every attempted station fetch failed (3 of 3): last error: x"},
		{"every attempted item failed without detail", 2, 2, "", "every attempted station fetch failed (2 of 2)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sweepFailure("station fetch", tc.attempted, tc.failed, tc.detail)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("sweepFailure(%d, %d) = %v, want nil", tc.attempted, tc.failed, err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("sweepFailure(%d, %d) = %v, want %q", tc.attempted, tc.failed, err, tc.wantErr)
			}
		})
	}
}

func TestStationRunTally(t *testing.T) {
	noFetch := &contracts.RadioImportResult{ShowFetchesAttempted: 3}
	someFetch := &contracts.RadioImportResult{ShowFetchesAttempted: 3, ShowFetchesSucceeded: 1}
	noShows := &contracts.RadioImportResult{}
	t.Run("every station with no successful show fetch fails", func(t *testing.T) {
		var tally stationRunTally
		for range 2 {
			if !tally.fetchRunCompleted(noFetch) {
				t.Fatal("a run whose every show fetch failed counts as failed")
			}
		}
		err := tally.failure("station fetch")
		want := "every attempted station fetch failed (2 of 2): 2 with no successful show fetch; show fetches 0 of 6 succeeded"
		if err == nil || err.Error() != want {
			t.Fatalf("failure() = %v, want %q", err, want)
		}
	})
	t.Run("one healthy station keeps the sweep green", func(t *testing.T) {
		var tally stationRunTally
		tally.fetchRunCompleted(noFetch)
		if tally.fetchRunCompleted(someFetch) {
			t.Fatal("a run with one successful show fetch did not fail")
		}
		if err := tally.failure("station fetch"); err != nil {
			t.Fatalf("failure() = %v, want nil", err)
		}
	})
	t.Run("a station with no show tried is not attempted", func(t *testing.T) {
		var tally stationRunTally
		if tally.fetchRunCompleted(noShows) || tally.fetchRunCompleted(nil) {
			t.Fatal("a run that tried no show fetch is not a failure")
		}
		if err := tally.failure("station fetch"); err != nil || tally.attempted != 0 {
			t.Fatalf("failure() = %v with %d attempted, want nil with 0", err, tally.attempted)
		}
		tally.fetchRunCompleted(noFetch)
		err := tally.failure("station fetch")
		want := "every attempted station fetch failed (1 of 1): 1 with no successful show fetch; show fetches 0 of 3 succeeded"
		if err == nil || err.Error() != want {
			t.Fatalf("a no-try station must not hide an outage: failure() = %v, want %q", err, want)
		}
	})
	t.Run("a run that ended with its own error is attempted", func(t *testing.T) {
		var tally stationRunTally
		tally.runFailed(errors.New("listing shows: db down"))
		if err := tally.failure("station fetch"); err == nil || tally.attempted != 1 {
			t.Fatalf("failure() = %v with %d attempted, want an error with 1", err, tally.attempted)
		}
	})
	t.Run("a cancelled run is attempted and not failed", func(t *testing.T) {
		var tally stationRunTally
		tally.runFailed(errors.New("db down"))
		tally.runCancelled()
		if err := tally.failure("station fetch"); err != nil {
			t.Fatalf("failure() = %v, want nil", err)
		}
	})
	t.Run("a failed roster request fails a discover run", func(t *testing.T) {
		var tally stationRunTally
		if !tally.discoverRunCompleted(&contracts.RadioDiscoverResult{RosterFailed: true}) {
			t.Fatal("a discover run whose roster request failed counts as failed")
		}
		tally.runFailed(&RadioHTTPError{Provider: "NTS", StatusCode: 503, Body: "<html>down</html>"})
		err := tally.failure("station discover")
		want := "every attempted station discover failed (2 of 2): 1 with a run error; 1 with a failed roster request; last error: NTS returned status 503"
		if err == nil || err.Error() != want {
			t.Fatalf("failure() = %v, want %q", err, want)
		}
	})
}

func TestProviderErrorSummary(t *testing.T) {
	body := &RadioHTTPError{Provider: "KEXP API", StatusCode: 502, Body: "<html>secret page</html>"}
	query := fmt.Errorf("executing request: %w", &url.Error{
		Op: "Get", URL: "https://api.example.test/v2/plays/?show_id=9&key=abc", Err: errors.New("dial tcp: i/o timeout"),
	})
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"plain error", errors.New("db down"), "db down"},
		{"status error drops its body", fmt.Errorf("scrape: %w", body), "scrape: KEXP API returned status 502"},
		{"request error drops its query", query, `executing request: Get "https://api.example.test/v2/plays/": dial tcp: i/o timeout`},
		{"an unparsable URL printed escaped drops its query", &url.Error{
			Op: "Get", URL: "https://api.example.test/p?token=abc\x01", Err: errors.New("boom"),
		}, `Get "(unparsed URL)": boom`},
		{"a status error whose text prefixes another's leaves no body", errors.Join(
			&RadioHTTPError{Provider: "NTS", StatusCode: 503},
			&RadioHTTPError{Provider: "NTS", StatusCode: 503, Body: "<html>secret</html>"},
		), "NTS returned status 503\nNTS returned status 503"},
		{"joined errors are each summarized", errors.Join(fmt.Errorf("a: %w", body), query),
			"a: KEXP API returned status 502\n" + `executing request: Get "https://api.example.test/v2/plays/": dial tcp: i/o timeout`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := providerErrorSummary(tc.err); got != tc.want {
				t.Fatalf("providerErrorSummary() = %q, want %q", got, tc.want)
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
		{"every attempted show failed", backfillSweepResult{processed: 2, failed: 2, lastErr: showErr}, "every attempted show backfill failed (2 of 2): last error: backfill run failed"},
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
		run     func() radioCycleResult
		wantErr []string
	}{
		{"fetch", svc.runFetchCycle, []string{"list active stations"}},
		{"discover", svc.runDiscoverCycle, []string{"list active stations"}},
		{"backfill", svc.runBackfillCycle, []string{"list backfill candidates"}},
		{"janitor", svc.runJanitorCycle, []string{
			"lifecycle reconcile", "play_count reconcile", "sync run retention",
			"backfill straggler sweep", "fetch-outage escalation", "show fetch-streak escalation",
		}},
		{"slot fetch", svc.runSlotFetchCycle, []string{"listing boundary-due shows", "listing live incomplete shows"}},
		{"affinity", func() radioCycleResult { return svc.runAffinityCycle(context.Background()) }, []string{"affinity computation"}},
		{"re-match", func() radioCycleResult { return svc.runReMatchCycle(context.Background()) }, []string{"database not initialized"}},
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
