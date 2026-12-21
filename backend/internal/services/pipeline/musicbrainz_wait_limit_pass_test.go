package pipeline_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/pipeline"
	"psychic-homily-backend/internal/testutil"
)

// runPassWithWaitLimit derives artist-rels through the real client, adapter
// and pass, with waitLimit as the pass's back-off wait limit.
func runPassWithWaitLimit(t *testing.T, p *passFixture, mb *pipeline.MusicBrainzClient, waitLimit time.Duration) passOutcome {
	t.Helper()
	svc := newPassService(p.db, mb)
	start := time.Now()
	result, err := svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(),
		catalog.MusicBrainzArtistRelsOptions{BackoffWaitLimit: waitLimit})
	require.NoError(t, err)
	return passOutcome{result: result, took: time.Since(start)}
}

func logResult(t *testing.T, label string, out passOutcome, requests int) {
	t.Helper()
	r := out.result
	t.Logf("%s: requests=%d artists_scanned=%d lookups_failed=%d lookups_gave_up=%d lookups_declined_recovered=%d lookup_retries=%d backoff_wait=%v backoff_wait_limit_reached=%t lookups_after_wait_limit=%d lookups_not_attempted=%d took=%v",
		label, requests, r.ArtistsScanned, r.LookupsFailed, r.LookupsGaveUp, r.LookupsDeclinedRecovered, r.LookupRetries,
		r.BackoffWait.Round(time.Millisecond), r.BackoffWaitLimitReached, r.LookupsAfterWaitLimit, r.LookupsNotAttempted,
		out.took.Round(time.Millisecond))
}

// TestBackoffWaitLimit_NightlyPass drives the real MusicBrainz client, the
// real adapter and the real pass against a fake MusicBrainz with a small
// back-off wait limit.
func TestBackoffWaitLimit_NightlyPass(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	tdb := testutil.SetupTestPostgres(t)
	t.Cleanup(tdb.Cleanup)
	p := &passFixture{db: tdb.DB}

	t.Run("declines in runs of four and five: retries until the limit, then sends each lookup once to the end", func(t *testing.T) {
		logs := captureSlog(t)
		mbids := make([]string, 10)
		for i := range mbids {
			mbids[i] = fmt.Sprintf("mbid-w%02d", i+1)
		}
		p.seed(t, mbids)
		// Requests repeat four declines, one success, five declines, one success.
		fake := newFakeMBRelsServer(t, nil, func(n int) bool {
			pos := (n - 1) % 11
			return pos != 4 && pos != 10
		})
		base := 10 * time.Millisecond
		limit := 400 * time.Millisecond
		mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, base, 300*time.Millisecond, 11, 3)

		out := runPassWithWaitLimit(t, p, mb, limit)
		r := out.result
		arrivals := fake.requests()
		logResult(t, "result", out, len(arrivals))

		require.Len(t, arrivals, 11+8, "eleven requests for artists 1 and 2, then one per artist for the eight left")
		// Artist 1 takes requests 1-5 (waits 10+20+40+80 ms) and artist 2
		// requests 6-11 (waits 10+20+40+80+160 ms), which crosses the limit.
		for i, want := range map[int]time.Duration{1: base, 2: 2 * base, 3: 4 * base, 4: 8 * base, 6: base, 7: 2 * base, 8: 4 * base, 9: 8 * base, 10: 16 * base} {
			assert.GreaterOrEqual(t, arrivals[i].Sub(arrivals[i-1]), want, "request %d waited out the back-off", i+1)
		}
		assert.True(t, r.BackoffWaitLimitReached)
		assert.GreaterOrEqual(t, r.BackoffWait, limit)
		assert.Equal(t, 8, r.LookupsAfterWaitLimit)
		assert.Equal(t, 9, r.LookupRetries, "only artists 1 and 2 were retried")
		assert.Equal(t, 2, r.LookupsDeclinedRecovered)
		assert.Equal(t, 7, r.LookupsFailed, "requests 12-19 decline all but request 16")
		assert.Equal(t, 7, r.LookupsGaveUp)
		assert.Equal(t, 0, r.LookupsNotAttempted, "the pass visits every artist")
		assert.True(t, p.staleEdgeKept(t, mbids[0], mbids[len(mbids)-1]), "no stale reconcile after failed lookups")

		reached := logs.lines("reached its back-off wait limit")
		require.Len(t, reached, 1, "one line when the limit is reached")
		t.Logf("log: %s", reached[0])
		assert.Contains(t, reached[0], "lookups_done=2 lookups_left=8")
		assert.Contains(t, reached[0], "backoff_wait_limit_ms=400")
		warns := passWarns(logs)
		require.Len(t, warns, 1, "one WARN per pass, none per artist")
		t.Logf("log: %s", warns[0])
		assert.Contains(t, warns[0], "backoff_wait_limit_reached=true lookups_after_wait_limit=8")
		assert.Contains(t, warns[0], "stopped_early=false")
	})

	t.Run("after the limit, a lookup refused during a Retry-After pause waits for it and is sent", func(t *testing.T) {
		logs := captureSlog(t)
		mbids := []string{"mbid-ra1", "mbid-ra2", "mbid-ra3", "mbid-ra4"}
		p.seed(t, mbids)
		fake := newFakeMBRelsServer(t, nil, func(int) bool { return false })
		fake.set(func(n int) bool { return n == 1 || n == 3 }, "1")
		mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, 10*time.Millisecond, 2*time.Second, 11, 3)

		out := runPassWithWaitLimit(t, p, mb, 100*time.Millisecond)
		r := out.result
		arrivals := fake.requests()
		logResult(t, "result", out, len(arrivals))

		// Artist 1 waits out request 1's one-second pause and recovers, which
		// reaches the limit. Artist 2's single request 3 is declined with a
		// one-second pause; artist 3 is refused unsent, waits for that pause
		// to end and is sent as request 4.
		require.Len(t, arrivals, 5)
		gap := arrivals[3].Sub(arrivals[2])
		t.Logf("request 4 left %v after request 3", gap.Round(time.Millisecond))
		assert.GreaterOrEqual(t, gap, time.Second, "artist 3 waited for the Retry-After pause")
		assert.True(t, r.BackoffWaitLimitReached)
		assert.Equal(t, 3, r.LookupsAfterWaitLimit)
		assert.Equal(t, 1, r.LookupsFailed, "only artist 2's declined request failed")
		assert.Equal(t, 1, r.LookupsGaveUp)
		assert.Equal(t, 2, r.LookupRetries, "artist 1's retry and artist 3's send after the pause")
		assert.GreaterOrEqual(t, r.BackoffWait, 2*time.Second-50*time.Millisecond)

		warns := passWarns(logs)
		require.Len(t, warns, 1)
		t.Logf("log: %s", warns[0])
		assert.Contains(t, warns[0], "last_retry_after=1")
	})

	t.Run("a cancel during that Retry-After wait ends the pass without another request", func(t *testing.T) {
		mbids := []string{"mbid-rc1", "mbid-rc2", "mbid-rc3", "mbid-rc4"}
		p.seed(t, mbids)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		fake := newFakeMBRelsServer(t, nil, func(int) bool { return false })
		// Request 3 is artist 2's, so the cancel lands while artist 3 waits
		// for the one-second pause it started.
		fake.set(func(n int) bool {
			if n == 3 {
				time.AfterFunc(300*time.Millisecond, cancel)
			}
			return n == 1 || n == 3
		}, "1")
		svc := newPassService(p.db, pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, 10*time.Millisecond, 2*time.Second, 11, 3))

		start := time.Now()
		_, err := svc.DeriveMusicBrainzArtistRelsWithOptions(ctx,
			catalog.MusicBrainzArtistRelsOptions{BackoffWaitLimit: 100 * time.Millisecond})
		took := time.Since(start)
		t.Logf("pass returned %v after %v with %d requests", err, took.Round(time.Millisecond), len(fake.requests()))

		require.ErrorIs(t, err, context.Canceled)
		assert.Len(t, fake.requests(), 3, "no request after the cancel")
		assert.Less(t, took, 1900*time.Millisecond, "the wait ended at the cancel, not at the end of the pause")
		assert.True(t, p.staleEdgeKept(t, mbids[0], mbids[len(mbids)-1]), "a cancelled pass writes nothing")
	})
}
