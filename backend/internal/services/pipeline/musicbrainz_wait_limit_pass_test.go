package pipeline_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbadapter"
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
		assert.True(t, p.staleEdgeKept(t, mbids[0], mbids[len(mbids)-1]), "the link of an artist with no answer is kept")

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

	t.Run("during a Retry-After pause after the limit, the first lookup refused unsent ends the lookups", func(t *testing.T) {
		logs := captureSlog(t)
		mbids := []string{"mbid-ra1", "mbid-ra2", "mbid-ra3", "mbid-ra4", "mbid-ra5", "mbid-ra6"}
		p.seed(t, mbids)
		fake := newFakeMBRelsServer(t, nil, func(int) bool { return false })
		fake.set(func(n int) bool { return n == 1 || n == 3 }, "1")
		mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, 10*time.Millisecond, 2*time.Second, 11, 3)

		out := runPassWithWaitLimit(t, p, mb, 100*time.Millisecond)
		passEnd := time.Now()
		r := out.result
		arrivals := fake.requests()
		logResult(t, "result", out, len(arrivals))

		// Artist 1 waits out request 1's one-second pause and recovers, which
		// reaches the limit. Artist 2's single request 3 is declined with a
		// one-second pause, and artist 3 is refused unsent during it, which
		// ends the lookups.
		require.Len(t, arrivals, 3, "no request during the pause")
		afterLast := passEnd.Sub(arrivals[2])
		t.Logf("the pass ended %v after request 3, inside its one-second pause", afterLast.Round(time.Microsecond))
		assert.Less(t, afterLast, 500*time.Millisecond, "no lookup waited for the pause")
		assert.True(t, r.BackoffWaitLimitReached)
		assert.Equal(t, 3, r.RequestsSent, "counted where they are sent")
		assert.Equal(t, 1, r.LookupsAfterWaitLimit, "artist 2's lookup; artist 3's was refused unsent")
		assert.Equal(t, 1, r.LookupsFailed, "artist 2's declined request")
		assert.Equal(t, 1, r.LookupsGaveUp)
		assert.Equal(t, 4, r.LookupsNotAttempted, "artist 3, refused unsent, and the three after it")
		assert.Equal(t, 1, r.LookupRetries, "only artist 1 retried")
		assert.Less(t, r.BackoffWait, 1500*time.Millisecond, "only artist 1 waited")
		assert.True(t, p.staleEdgeKept(t, mbids[0], mbids[len(mbids)-1]), "the link of an artist with no answer is kept")

		warns := passWarns(logs)
		require.Len(t, warns, 1, "one WARN per pass, none per artist")
		t.Logf("log: %s", warns[0])
		assert.Contains(t, warns[0], "requests_sent=3 lookups_failed=1 lookups_gave_up=1")
		assert.Contains(t, warns[0], "stopped_early=true lookups_not_attempted=4")
		assert.Contains(t, warns[0], "last_retry_after=1")
	})

	t.Run("an adapter given a retrying view still never stops the pass after the limit", func(t *testing.T) {
		mbids := []string{"mbid-rv1", "mbid-rv2", "mbid-rv3", "mbid-rv4", "mbid-rv5"}
		p.seed(t, mbids)
		fake := newFakeMBRelsServer(t, nil, func(int) bool { return true })
		// One retry and a give-up limit of one: the lookups after the limit
		// suspend that view after their first give-up.
		mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, 100*time.Millisecond, 200*time.Millisecond, 1, 1)
		svc := catalog.NewArtistRelationshipService(p.db)
		svc.SetArtistRelsClient(mbadapter.NewArtistRelsAdapter(mb.WithDeclineRetry()))

		r, err := svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(),
			catalog.MusicBrainzArtistRelsOptions{BackoffWaitLimit: 5 * time.Millisecond})
		require.NoError(t, err)
		t.Logf("result: requests=%d lookups_failed=%d lookups_after_wait_limit=%d lookups_not_attempted=%d",
			len(fake.requests()), r.LookupsFailed, r.LookupsAfterWaitLimit, r.LookupsNotAttempted)

		assert.True(t, r.BackoffWaitLimitReached)
		assert.Equal(t, 4, r.LookupsAfterWaitLimit)
		assert.Equal(t, 5, r.LookupsFailed)
		assert.Equal(t, 0, r.LookupsNotAttempted, "a suspended view's decline after the limit does not end the pass")
	})
}
