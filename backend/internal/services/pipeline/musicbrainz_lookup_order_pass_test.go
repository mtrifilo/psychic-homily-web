package pipeline_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbadapter"
	"psychic-homily-backend/internal/services/pipeline"
	"psychic-homily-backend/internal/testutil"
)

// answeredArtists returns the artist ids that have a last answer.
func (p *passFixture) answeredArtists(t *testing.T) []uint {
	t.Helper()
	var ids []uint
	require.NoError(t, p.db.Raw("SELECT artist_id FROM musicbrainz_artist_rels_last_answers ORDER BY artist_id").
		Scan(&ids).Error)
	return ids
}

// TestLookupOrder_NightlyPass drives the real MusicBrainz client, the real
// adapter and the real pass against a fake MusicBrainz that is busy.
func TestLookupOrder_NightlyPass(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	tdb := testutil.SetupTestPostgres(t)
	t.Cleanup(tdb.Cleanup)
	p := &passFixture{db: tdb.DB}

	t.Run("busy day: every request declined with Retry-After 1", func(t *testing.T) {
		logs := captureSlog(t)
		mbids := []string{"mbid-b1", "mbid-b2", "mbid-b3", "mbid-b4", "mbid-b5", "mbid-b6"}
		p.seed(t, mbids)
		fake := newFakeMBRelsServer(t, nil, func(int) bool { return true })
		fake.set(func(int) bool { return true }, "1")
		mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, 10*time.Millisecond, 2*time.Second, 1, 3)

		out := runPassWithWaitLimit(t, p, mb, 100*time.Millisecond)
		r := out.result
		arrivals := fake.requests()
		logResult(t, "result", out, len(arrivals))

		// Artist 1 sends two requests, waits out the one-second pause between
		// them and gives up, which reaches the limit. Artist 2 is refused
		// unsent during the second pause, which ends the lookups.
		require.Equal(t, []string{"mbid-b1", "mbid-b1"}, fake.requestedMBIDs())
		assert.Equal(t, len(arrivals), r.RequestsSent, "the summary counts every request sent")
		assert.True(t, r.BackoffWaitLimitReached)
		assert.Equal(t, 1, r.LookupsGaveUp, "only the lookup whose requests were sent and declined")
		assert.Equal(t, 1, r.LookupsFailed)
		assert.Equal(t, 5, r.LookupsNotAttempted, "the lookups never sent")
		assert.Equal(t, 0, r.LookupsAfterWaitLimit, "the loop ended at the first lookup after the limit, refused unsent")
		assert.Less(t, out.took, 1800*time.Millisecond, "no lookup waited for the second pause")
		assert.Empty(t, p.answeredArtists(t), "no definite answer, nothing recorded")
		assert.True(t, p.staleEdgeKept(t, mbids[0], mbids[len(mbids)-1]), "the link of an artist with no answer is kept")

		warns := passWarns(logs)
		require.Len(t, warns, 1)
		t.Logf("log: %s", warns[0])
		assert.Contains(t, warns[0], "requests_sent=2 lookups_failed=1 lookups_gave_up=1 lookups_not_found=0 stopped_early=true lookups_not_attempted=5")
	})

	t.Run("retries suspended before the wait limit: the first refused lookup ends the pass", func(t *testing.T) {
		logs := captureSlog(t)
		mbids := []string{"mbid-s1", "mbid-s2", "mbid-s3", "mbid-s4"}
		p.seed(t, mbids)
		fake := newFakeMBRelsServer(t, nil, nil)
		fake.set(func(int) bool { return true }, "1")
		// One retry and a give-up limit of one: artist 1 gives up, which
		// suspends the pass's retrying view for artist 2.
		mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, 10*time.Millisecond, 2*time.Second, 1, 1)

		out := runPassWithWaitLimit(t, p, mb, time.Hour)
		r := out.result
		logResult(t, "result", out, len(fake.requests()))

		assert.Equal(t, []string{"mbid-s1", "mbid-s1"}, fake.requestedMBIDs())
		assert.False(t, r.BackoffWaitLimitReached)
		assert.Equal(t, 2, r.RequestsSent)
		assert.Equal(t, 1, r.LookupsFailed)
		assert.Equal(t, 1, r.LookupsGaveUp)
		assert.Equal(t, 3, r.LookupsNotAttempted, "artist 2, refused unsent, and the two after it")
		assert.True(t, p.staleEdgeKept(t, mbids[0], mbids[len(mbids)-1]), "the link of an artist with no answer is kept")
		warns := passWarns(logs)
		require.Len(t, warns, 1)
		t.Logf("log: %s", warns[0])
		assert.Contains(t, warns[0], "stopped_early=true lookups_not_attempted=3")
	})

	t.Run("two early-stopped passes look up different artists", func(t *testing.T) {
		mbids := []string{"mbid-e1", "mbid-e2", "mbid-e3", "mbid-e4", "mbid-e5", "mbid-e6"}
		p.seed(t, mbids)
		// Each pass: two answers, then every request declined with Retry-After 1.
		fake := newFakeMBRelsServer(t, nil, nil)
		busyAfterTwo := func() {
			answered := 0
			fake.set(func(int) bool {
				answered++
				return answered > 2
			}, "1")
		}
		svc := newPassService(p.db, pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, 10*time.Millisecond, 2*time.Second, 1, 3))
		opts := catalog.MusicBrainzArtistRelsOptions{BackoffWaitLimit: 100 * time.Millisecond}

		busyAfterTwo()
		first, err := svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(), opts)
		require.NoError(t, err)
		firstAsked := fake.requestedMBIDs()
		firstAnswered := p.answeredArtists(t)
		t.Logf("first pass asked %v; not attempted %d", firstAsked, first.LookupsNotAttempted)

		time.Sleep(1100 * time.Millisecond) // let the first pass's Retry-After pause end
		busyAfterTwo()
		second, err := svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(), opts)
		require.NoError(t, err)
		secondAsked := fake.requestedMBIDs()
		t.Logf("second pass asked %v; not attempted %d", secondAsked, second.LookupsNotAttempted)

		assert.Equal(t, []string{"mbid-e1", "mbid-e2", "mbid-e3", "mbid-e3"}, firstAsked)
		assert.Equal(t, []uint{p.ids["mbid-e1"], p.ids["mbid-e2"]}, firstAnswered)
		assert.Equal(t, []string{"mbid-e3", "mbid-e4", "mbid-e5", "mbid-e5"}, secondAsked,
			"the second pass starts with the artists the first got no answer for")
		assert.Equal(t, []uint{p.ids["mbid-e1"], p.ids["mbid-e2"], p.ids["mbid-e3"], p.ids["mbid-e4"]}, p.answeredArtists(t))
		assert.Positive(t, first.LookupsNotAttempted)
		assert.Positive(t, second.LookupsNotAttempted)
	})

	t.Run("a full normal pass over a not-found artist records it and keeps its links", func(t *testing.T) {
		mbids := []string{"mbid-f1", "mbid-f2", "mbid-f3"}
		p.seed(t, mbids)
		fake := newFakeMBRelsServer(t, nil, func(int) bool { return false })
		fake.setNotFound("mbid-f3")
		r := runPass(t, p.db, pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, time.Millisecond, 4*time.Millisecond, 2, 3)).result

		assert.Equal(t, 3, r.RequestsSent)
		assert.Equal(t, 1, r.LookupsFailed)
		assert.Equal(t, 1, r.LookupsNotFound)
		assert.Equal(t, []uint{p.ids["mbid-f1"], p.ids["mbid-f2"], p.ids["mbid-f3"]}, p.answeredArtists(t))
		assert.True(t, p.staleEdgeKept(t, mbids[0], mbids[len(mbids)-1]), "a not-found answer does not show the link is gone")
	})
}

// TestArtistRelsAdapter_ErrorsThroughTheRealClient pins how the adapter maps
// the client's errors, and that the client's own error survives the wraps.
func TestArtistRelsAdapter_ErrorsThroughTheRealClient(t *testing.T) {
	// Requests 1 and 2 are the two 404 lookups; request 3 is declined.
	fake := newFakeMBRelsServer(t, nil, nil)
	fake.set(func(n int) bool { return n == 3 }, "1")
	fake.setNotFound("mbid-missing")
	mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, time.Millisecond, 2*time.Second, 1, 3)
	lookups := mbadapter.NewArtistRelsAdapter(mb).ForPass()
	ctx := context.Background()

	t.Run("404 is not found, with the client's text unchanged", func(t *testing.T) {
		_, err := mb.LookupArtistArtistRelations(ctx, "mbid-missing")
		require.Error(t, err)
		assert.Equal(t, "musicbrainz artist-rels lookup failed: unexpected status code: 404", err.Error())

		_, report, err := lookups.LookupArtistArtistRelationsOnce(ctx, "mbid-missing")
		require.Error(t, err)
		assert.ErrorIs(t, err, catalog.ErrMBArtistNotFound)
		assert.NotErrorIs(t, err, catalog.ErrMBLookupDeclined)
		var status *pipeline.MBStatusError
		require.True(t, errors.As(err, &status), "the client's error is still in the chain")
		assert.Equal(t, 404, status.StatusCode)
		assert.Contains(t, err.Error(), "musicbrainz artist-rels lookup failed: unexpected status code: 404")
		assert.Equal(t, 1, report.Requests)
	})

	t.Run("a sent decline is declined; a refused one is not sent", func(t *testing.T) {
		_, report, err := lookups.LookupArtistArtistRelationsOnce(ctx, "mbid-x")
		require.Error(t, err)
		assert.ErrorIs(t, err, catalog.ErrMBLookupDeclined)
		assert.NotErrorIs(t, err, catalog.ErrMBLookupNotSent)
		assert.Equal(t, 1, report.Requests)

		_, report, err = lookups.LookupArtistArtistRelationsOnce(ctx, "mbid-y")
		require.Error(t, err)
		assert.ErrorIs(t, err, catalog.ErrMBLookupNotSent)
		assert.NotErrorIs(t, err, catalog.ErrMBLookupDeclined)
		assert.NotErrorIs(t, err, catalog.ErrMBRetriesSuspended)
		assert.Equal(t, 0, report.Requests)
		var declined *pipeline.DeclinedError
		require.True(t, errors.As(err, &declined))
		assert.Equal(t, 0, declined.StatusCode)
	})
}

// A merged id's lookup answers with the artist's current id, and the pass gets
// that id through the real client and adapter.
func TestArtistRelsAdapter_ReportsTheCurrentID(t *testing.T) {
	fake := newFakeMBRelsServer(t, map[string]string{
		"mbid-old": `{"id":"mbid-current","relations":[]}`,
	}, func(int) bool { return false })
	mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, time.Millisecond, time.Millisecond, 1, 3)
	lookups := mbadapter.NewArtistRelsAdapter(mb).ForPass()

	_, report, err := lookups.LookupArtistArtistRelations(context.Background(), "mbid-old")
	require.NoError(t, err)
	assert.Equal(t, "mbid-current", report.CurrentMBID)
	_, report, err = lookups.LookupArtistArtistRelationsOnce(context.Background(), "mbid-old")
	require.NoError(t, err)
	assert.Equal(t, "mbid-current", report.CurrentMBID)
}
