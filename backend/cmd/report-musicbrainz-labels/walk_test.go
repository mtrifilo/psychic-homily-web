package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
	"psychic-homily-backend/internal/services/pipeline"
)

// testSnapshot is four artists by id and their five albums: Bloodmoon is
// credited to Chelsea Wolfe and Converge.
func testSnapshot() *snapshot {
	artists := []labelreport.Artist{
		{ID: 1, Name: "Chelsea Wolfe", MBID: mbChelsea},
		{ID: 2, Name: "Emma Ruth Rundle", MBID: mbEmma},
		{ID: 3, Name: "Marissa Nadler", MBID: mbMarissa},
		{ID: 4, Name: "Converge", MBID: mbConverge},
	}
	albums := []labelreport.Album{
		{ReleaseID: 10, Title: "Hiss Spun", ReleaseGroupID: rgHissSpun, ArtistIDs: []uint{1}},
		{ReleaseID: 11, Title: "Bloodmoon: I", ReleaseGroupID: rgBloodmoon, ArtistIDs: []uint{1, 4}},
		{ReleaseID: 20, Title: "Marked for Death", ReleaseGroupID: rgMarked, ArtistIDs: []uint{2}},
		{ReleaseID: 21, Title: "May Our Chambers Be Full", ReleaseGroupID: rgChambers, ArtistIDs: []uint{2}},
		{ReleaseID: 30, Title: "For My Crimes", ReleaseGroupID: rgCrimes, ArtistIDs: []uint{3}},
	}
	snap := &snapshot{
		Artists: artists, Albums: map[uint]*labelreport.Album{}, AlbumsByArtist: map[uint][]uint{}, AlbumsByReleaseGroup: map[string][]uint{},
		Labels: []labelreport.LabelHere{{ID: 1, Name: "Sargent House"}},
	}
	for i := range albums {
		a := &albums[i]
		snap.Albums[a.ReleaseID] = a
		snap.AlbumsByReleaseGroup[a.ReleaseGroupID] = append(snap.AlbumsByReleaseGroup[a.ReleaseGroupID], a.ReleaseID)
		for _, id := range a.ArtistIDs {
			snap.AlbumsByArtist[id] = append(snap.AlbumsByArtist[id], a.ReleaseID)
		}
	}
	return snap
}

func newTestCache(t *testing.T, dir string) *pageCache {
	t.Helper()
	c, err := openPageCache(dir, "http://127.0.0.1:1", io.Discard)
	require.NoError(t, err)
	return c
}

func pressingIDs(l labelreport.AlbumLookup) []string {
	var ids []string
	for _, p := range l.Pressings {
		ids = append(ids, p.ReleaseID)
	}
	return ids
}

// A full walk matches browsed releases to our albums by release group,
// ignores releases of groups not ours, unions the pressings two artists'
// browses return, and browses only the album no artist browse returned.
func TestCollect_MatchesByReleaseGroupAndFallsBackOnlyWhereNeeded(t *testing.T) {
	fake := &fakePages{answers: standardAnswers(t)}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)

	assert.Equal(t, []string{
		"artist/" + mbChelsea + "/0", "artist/" + mbChelsea + "/5", "artist/" + mbEmma + "/0",
		"artist/" + mbMarissa + "/0", "artist/" + mbConverge + "/0", "release-group/" + rgChambers + "/0",
	}, fake.asked)

	assert.Equal(t, labelreport.LookupArtistBrowse, in.Lookups[10].Lookup)
	assert.Len(t, in.Lookups[10].Pressings, 5)
	assert.Equal(t, []string{"8d10ed2f-a322-4076-956d-4567905cea8a", "ec7ee58e-671c-4705-97fb-ef25a75e9acb"}, pressingIDs(in.Lookups[11]),
		"the joint pressing from one browse and both from the other, each once")
	assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[21].Lookup)
	assert.Len(t, in.Lookups[21].Pressings, 6, "every release of the browsed group belongs to it")

	run := in.Run
	assert.Equal(t, 4, run.ArtistsDone)
	assert.Equal(t, []uint{1, 2, 3, 4}, run.CoveredArtistIDs)
	assert.Zero(t, run.ArtistsRemaining)
	assert.Equal(t, 1, run.AlbumBrowsesNeeded)
	assert.Equal(t, 1, run.AlbumBrowsesDone)
	assert.Equal(t, 6, run.PagesFetched)
	assert.Zero(t, run.PagesFromCache)
	assert.False(t, run.Stopped)

	r := labelreport.Build(in)
	assert.False(t, r.Partial)
	assert.Equal(t, 5, r.Albums.WithLabel)
	require.Len(t, r.LabelsHere.Matches, 1)
	assert.Equal(t, "Sargent House", r.LabelsHere.Matches[0].MusicBrainz[0].Name)
	assert.Equal(t, 2, r.PressingsDisagree.Albums, "Hiss Spun (Sargent House, Daymare) and For My Crimes (Sacred Bones, Bella Union)")
}

// A second run with the same cache directory sends nothing and reports the
// same.
func TestCollect_WarmCacheSendsNothing(t *testing.T) {
	dir := t.TempDir()
	fake := &fakePages{answers: standardAnswers(t)}
	cold := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, dir), io.Discard)

	again := &fakePages{answers: map[string]any{}}
	warm := collect(context.Background(), testSnapshot(), 0, again.pages(), newTestCache(t, dir), io.Discard)
	assert.Zero(t, again.askedCount())
	assert.Equal(t, 6, warm.Run.PagesFromCache)
	assert.Zero(t, warm.Run.PagesFetched)
	assert.Equal(t, labelreport.Build(cold).Albums, labelreport.Build(warm).Albums)
	assert.Equal(t, labelreport.Build(cold).Labels, labelreport.Build(warm).Labels)
}

// --limit covers the first artists by id and only their albums.
func TestCollect_LimitCoversTheFirstArtists(t *testing.T) {
	fake := &fakePages{answers: standardAnswers(t)}
	in := collect(context.Background(), testSnapshot(), 1, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)

	assert.Equal(t, []uint{1}, in.Run.CoveredArtistIDs)
	assert.Equal(t, 3, in.Run.ArtistsRemaining)
	assert.Equal(t, 1, in.Run.ArtistLimit)
	require.Len(t, in.Albums, 2)
	assert.Equal(t, uint(10), in.Albums[0].ReleaseID)
	assert.Equal(t, uint(11), in.Albums[1].ReleaseID)
	assert.True(t, labelreport.Build(in).Partial)
	assert.Len(t, fake.asked, 2)
}

// A final decline after retries were suspended stops the run: the artist
// being browsed is not covered, no further request is sent, the pages saved
// stay, and albums still to look up are served from the cache alone.
func TestCollect_StopsOnSuspendedDecline(t *testing.T) {
	dir := t.TempDir()
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbMarissa, 0)] = &pipeline.DeclinedError{DeclineSample: pipeline.DeclineSample{StatusCode: 503}, RetriesSuspended: true}
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, dir), io.Discard)

	assert.True(t, in.Run.Stopped)
	assert.Contains(t, in.Run.StopReason, "MusicBrainz kept declining")
	assert.Equal(t, []uint{1, 2}, in.Run.CoveredArtistIDs)
	assert.Equal(t, 2, in.Run.ArtistsDone)
	assert.Equal(t, 2, in.Run.ArtistsRemaining)
	assert.Len(t, fake.asked, 4, "Chelsea's two pages, Emma's page, Marissa's declined page; nothing after")
	assert.Equal(t, labelreport.LookupNotLookedUp, in.Lookups[21].Lookup, "the album browse is not sent after the stop")
	assert.NotContains(t, in.Lookups, uint(30), "Marissa's album is not covered")

	_, err := os.Stat(filepath.Join(dir, browseByArtist, mbEmma, "offset-0.json"))
	assert.NoError(t, err, "pages saved before the stop stay")

	// The resumed run reads the saved pages and sends only the rest.
	resumed := &fakePages{answers: standardAnswers(t)}
	again := collect(context.Background(), testSnapshot(), 0, resumed.pages(), newTestCache(t, dir), io.Discard)
	assert.False(t, again.Run.Stopped)
	assert.Equal(t, 3, again.Run.PagesFromCache)
	assert.Len(t, resumed.asked, 3, "Marissa, Converge and the album browse")
}

// After a stop, an album browse saved by an earlier run is still read.
func TestCollect_AfterAStopCachedAlbumBrowsesAreRead(t *testing.T) {
	dir := t.TempDir()
	collect(context.Background(), testSnapshot(), 0, (&fakePages{answers: standardAnswers(t)}).pages(), newTestCache(t, dir), io.Discard)
	require.NoError(t, os.RemoveAll(filepath.Join(dir, browseByArtist, mbConverge)))

	answers := map[string]any{pageKey(browseByArtist, mbConverge, 0): &pipeline.DeclinedError{RetriesSuspended: true}}
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, dir), io.Discard)
	assert.True(t, in.Run.Stopped)
	assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[21].Lookup)
	assert.Len(t, fake.asked, 1)
}

// A decline that gave up without suspending retries, or any other failure,
// fails that artist only; its albums get the per-album browse.
func TestCollect_FailedArtistBrowseFallsBackToAlbums(t *testing.T) {
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbMarissa, 0)] = &pipeline.DeclinedError{DeclineSample: pipeline.DeclineSample{StatusCode: 503}}
	answers[pageKey(browseByReleaseGroup, rgCrimes, 0)] = pageBody(t, 5, 0, fixtureReleases(t, "for-my-crimes", ""))
	answers[pageKey(browseByArtist, mbEmma, 0)] = errors.New("unexpected status code: 500")
	answers[pageKey(browseByReleaseGroup, rgMarked, 0)] = pageBody(t, 2, 0, fixtureReleases(t, "marked-for-death", ""))
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)

	assert.False(t, in.Run.Stopped)
	assert.Equal(t, 2, in.Run.ArtistsDone)
	require.Len(t, in.Run.ArtistsFailed, 2)
	assert.Equal(t, uint(2), in.Run.ArtistsFailed[0].ArtistID)
	assert.Equal(t, []uint{1, 2, 3, 4}, in.Run.CoveredArtistIDs)
	assert.Equal(t, 3, in.Run.AlbumBrowsesNeeded)
	for _, id := range []uint{20, 21, 30} {
		assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[id].Lookup, id)
	}
}

// A partly walked artist keeps none of its pages' releases.
func TestCollect_PartlyWalkedArtistKeepsNothing(t *testing.T) {
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbChelsea, 5)] = errors.New("unexpected status code: 500")
	answers[pageKey(browseByReleaseGroup, rgHissSpun, 0)] = pageBody(t, 5, 0, fixtureReleases(t, "hiss-spun", ""))
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[10].Lookup, "Hiss Spun is browsed on its own")
	assert.Equal(t, labelreport.LookupArtistBrowse, in.Lookups[11].Lookup, "Converge's browse returned Bloodmoon")
}

// A failed album browse is counted; an album MusicBrainz returns nothing for
// is not found.
func TestCollect_AlbumBrowseFailureAndNotFound(t *testing.T) {
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbMarissa, 0)] = pageBody(t, 0, 0)
	answers[pageKey(browseByReleaseGroup, rgCrimes, 0)] = pageBody(t, 0, 0)
	answers[pageKey(browseByReleaseGroup, rgChambers, 0)] = errors.New("unexpected status code: 404")
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	assert.Equal(t, labelreport.LookupFailed, in.Lookups[21].Lookup)
	assert.Equal(t, 1, in.Run.AlbumBrowsesFailed)
	r := labelreport.Build(in)
	assert.Equal(t, 1, r.Albums.NotFound)
	assert.Equal(t, 1, r.Albums.Failed)
}

// A cancelled context (Ctrl-C or SIGTERM) stops the run like a decline.
func TestCollect_CancelStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbEmma, 0)] = func() ([]byte, error) {
		cancel()
		return nil, context.Canceled
	}
	fake := &fakePages{answers: answers}
	in := collect(ctx, testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	assert.True(t, in.Run.Stopped)
	assert.Contains(t, in.Run.StopReason, "interrupted")
	assert.Equal(t, []uint{1}, in.Run.CoveredArtistIDs)
	assert.Equal(t, 3, in.Run.ArtistsRemaining)
	assert.Len(t, fake.asked, 3)
}

// An artist id that is not a MusicBrainz id is not browsed and its albums
// get the per-album browse; two albums sharing a release group are browsed
// once.
func TestCollect_BadArtistIDAndSharedReleaseGroup(t *testing.T) {
	snap := testSnapshot()
	snap.Artists[1].MBID = "not-an-id"
	twin := labelreport.Album{ReleaseID: 22, Title: "May Our Chambers Be Full (twin)", ReleaseGroupID: rgChambers, ArtistIDs: []uint{2}}
	snap.Albums[22] = &twin
	snap.AlbumsByArtist[2] = append(snap.AlbumsByArtist[2], 22)
	snap.AlbumsByReleaseGroup[rgChambers] = append(snap.AlbumsByReleaseGroup[rgChambers], 22)

	answers := standardAnswers(t)
	answers[pageKey(browseByReleaseGroup, rgMarked, 0)] = pageBody(t, 2, 0, fixtureReleases(t, "marked-for-death", ""))
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), snap, 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)

	assert.Equal(t, []uint{2}, in.Run.ArtistsBadMBID)
	assert.Equal(t, 2, in.Run.AlbumBrowsesNeeded, "Marked for Death, and May Our Chambers once for both albums")
	assert.Equal(t, in.Lookups[21], in.Lookups[22])
	assert.Len(t, in.Lookups[22].Pressings, 6)
}

// An artist with more pages than the bound is reported as truncated, and its
// albums are browsed by release group, since the pages past the bound may
// hold more of their pressings.
func TestCollect_TruncatedArtistIsReportedAndItsAlbumsBrowsed(t *testing.T) {
	answers := standardAnswers(t)
	one := fixtureReleases(t, "marked-for-death", rgMarked)[:1]
	for page := 0; page < pipeline.ReleaseLabelBrowseMaxPages; page++ {
		answers[pageKey(browseByArtist, mbEmma, page)] = pageBody(t, 10_000, page, one)
	}
	answers[pageKey(browseByReleaseGroup, rgMarked, 0)] = pageBody(t, 2, 0, fixtureReleases(t, "marked-for-death", ""))
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	assert.Equal(t, []uint{2}, in.Run.ArtistsTruncated)
	assert.Equal(t, 4, in.Run.ArtistsDone)
	assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[20].Lookup)
	assert.Len(t, in.Lookups[20].Pressings, 2, "both pressings, not the one the truncated browse saw")
}

// Pages of one artist that disagree on the count fail that artist, and its
// albums are browsed by release group.
func TestCollect_CountChangeFailsTheArtist(t *testing.T) {
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbChelsea, 5)] = pageBody(t, 8, 5, fixtureReleases(t, "bloodmoon", rgBloodmoon)[:1])
	answers[pageKey(browseByReleaseGroup, rgHissSpun, 0)] = pageBody(t, 5, 0, fixtureReleases(t, "hiss-spun", ""))
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	require.Len(t, in.Run.ArtistsFailed, 1)
	assert.Contains(t, in.Run.ArtistsFailed[0].Error, "release count changed")
	assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[10].Lookup)
}
