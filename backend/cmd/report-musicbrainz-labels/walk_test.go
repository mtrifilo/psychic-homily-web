package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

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
		Artists: artists, Order: labelreport.OrderByID, Albums: map[uint]*labelreport.Album{}, AlbumsByArtist: map[uint][]uint{}, ReleaseGroups: map[string]bool{},
		Labels: []labelreport.LabelHere{{ID: 1, Name: "Sargent House"}},
	}
	for i := range albums {
		a := &albums[i]
		snap.Albums[a.ReleaseID] = a
		snap.ReleaseGroups[a.ReleaseGroupID] = true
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
	assert.Equal(t, labelreport.OrderByID, run.ArtistOrder)
	assert.Nil(t, run.ArtistsWithUpcomingShow, "the upcoming-show counts belong to the next-show order")
	assert.Nil(t, run.CoveredArtistsWithUpcomingShow)
	assert.Nil(t, run.NextShowRankedAt)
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

// --limit covers the first artists by id and only their albums. An album
// shared with an artist past the limit is taken from the artist browse that
// returned it, and counted as possibly missing that artist's pressings.
func TestCollect_LimitCoversTheFirstArtists(t *testing.T) {
	fake := &fakePages{answers: standardAnswers(t)}
	in := collect(context.Background(), testSnapshot(), 1, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)

	assert.Equal(t, []uint{1}, in.Run.CoveredArtistIDs)
	assert.Zero(t, in.Run.ArtistsRemaining)
	assert.Equal(t, 3, in.Run.ArtistsBeyondLimit)
	assert.Equal(t, 1, in.Run.ArtistLimit)
	require.Len(t, in.Albums, 2)
	assert.Equal(t, uint(10), in.Albums[0].ReleaseID)
	assert.Equal(t, uint(11), in.Albums[1].ReleaseID)
	assert.Equal(t, labelreport.LookupArtistBrowse, in.Lookups[10].Lookup)
	assert.Empty(t, in.Lookups[10].ArtistsNotBrowsedWhole)
	assert.Equal(t, labelreport.LookupArtistBrowse, in.Lookups[11].Lookup)
	assert.Equal(t, []uint{4}, in.Lookups[11].ArtistsNotBrowsedWhole, "Converge is past the limit")
	r := labelreport.Build(in)
	assert.True(t, r.Partial)
	assert.Equal(t, 1, r.Albums.FoundByArtistBrowseWithArtistNotBrowsedWhole)
	for _, l := range r.Labels {
		assert.Equal(t, []uint{1}, l.ArtistIDs, "label reach counts only the covered artist: %s", l.Name)
	}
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

// A partly walked artist keeps none of its pages' releases. An album no
// other browse returned is browsed on its own; one another artist's browse
// returned is taken from it and counted as possibly missing pressings.
func TestCollect_PartlyWalkedArtistKeepsNothing(t *testing.T) {
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbChelsea, 5)] = errors.New("unexpected status code: 500")
	answers[pageKey(browseByReleaseGroup, rgHissSpun, 0)] = pageBody(t, 5, 0, fixtureReleases(t, "hiss-spun", ""))
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[10].Lookup, "Hiss Spun is browsed on its own")
	assert.Equal(t, labelreport.LookupArtistBrowse, in.Lookups[11].Lookup, "Converge's browse returned Bloodmoon")
	assert.Equal(t, []uint{1}, in.Lookups[11].ArtistsNotBrowsedWhole)
	r := labelreport.Build(in)
	assert.True(t, r.LookupsFailed)
	assert.False(t, r.Partial)
	assert.Equal(t, 1, r.Albums.FoundByArtistBrowseWithArtistNotBrowsedWhole)
}

// A stop during the album browses sends nothing more; the albums still to
// browse are answered from the cache alone, and the counts add up.
func TestCollect_StopDuringAlbumBrowses(t *testing.T) {
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbEmma, 0)] = pageBody(t, 0, 0)
	answers[pageKey(browseByReleaseGroup, rgMarked, 0)] = &pipeline.DeclinedError{DeclineSample: pipeline.DeclineSample{StatusCode: 503}, RetriesSuspended: true}
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)

	assert.True(t, in.Run.Stopped)
	assert.Equal(t, []uint{1, 2, 3, 4}, in.Run.CoveredArtistIDs)
	assert.Equal(t, labelreport.LookupNotLookedUp, in.Lookups[20].Lookup)
	assert.Equal(t, labelreport.LookupNotLookedUp, in.Lookups[21].Lookup, "not sent after the stop")
	assert.NotContains(t, fake.asked, pageKey(browseByReleaseGroup, rgChambers, 0))
	run := in.Run
	assert.Equal(t, 2, run.AlbumBrowsesNeeded)
	assert.Zero(t, run.AlbumBrowsesDone+run.AlbumBrowsesFailed)
	r := labelreport.Build(in)
	assert.True(t, r.Partial)
	assert.Equal(t, 2, r.Albums.NotLookedUp)
}

// After a stop, a cached album browse whose pages disagree is left in place
// and not looked up; nothing is sent and nothing is counted as sent again.
func TestCollect_AfterAStopDisagreeingPagesAreLeftForLater(t *testing.T) {
	dir := t.TempDir()
	cache := newTestCache(t, dir)
	chambers := fixtureReleases(t, "may-our-chambers", "")
	for offset, body := range map[int][]byte{0: pageBody(t, 6, 0, chambers[:3]), 3: pageBody(t, 7, 3, chambers[3:])} {
		require.NoError(t, writeFileAtomic(filepath.Join(dir, browseByReleaseGroup, rgChambers, fmt.Sprintf("offset-%d.json", offset)), body))
	}
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbConverge, 0)] = &pipeline.DeclinedError{RetriesSuspended: true}
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), cache, io.Discard)

	assert.True(t, in.Run.Stopped)
	assert.Equal(t, labelreport.LookupNotLookedUp, in.Lookups[21].Lookup)
	assert.Zero(t, in.Run.BrowsesRefetched)
	assert.Zero(t, in.Run.AlbumBrowsesFailed)
	assert.FileExists(t, filepath.Join(dir, browseByReleaseGroup, rgChambers, "offset-0.json"))
}

// A release group browse whose pages disagree is fetched again, like an
// artist browse.
func TestCollect_ReleaseGroupPagesThatDisagreeAreFetchedAgain(t *testing.T) {
	chambers := fixtureReleases(t, "may-our-chambers", "")
	calls := 0
	answers := standardAnswers(t)
	answers[pageKey(browseByReleaseGroup, rgChambers, 0)] = func() ([]byte, error) {
		calls++
		if calls == 1 {
			return pageBody(t, 6, 0, chambers[:3]), nil
		}
		return pageBody(t, 6, 0, chambers), nil
	}
	answers[pageKey(browseByReleaseGroup, rgChambers, 3)] = pageBody(t, 6, 3)
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	assert.Equal(t, 1, in.Run.BrowsesRefetched)
	assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[21].Lookup)
	assert.Len(t, in.Lookups[21].Pressings, 6)
}

// A failure to drop disagreeing pages stops the run.
func TestCollect_FailureToDropPagesStops(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permission this test relies on")
	}
	dir := t.TempDir()
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbChelsea, 5)] = func() ([]byte, error) {
		require.NoError(t, os.Chmod(filepath.Join(dir, browseByArtist), 0o500))
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, browseByArtist), 0o755) })
		return pageBody(t, 8, 5, fixtureReleases(t, "bloodmoon", rgBloodmoon)[:1]), nil
	}
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, dir), io.Discard)
	assert.True(t, in.Run.Stopped)
	assert.Contains(t, in.Run.StopReason, "dropping the pages")
}

// An album whose release group id is not a MusicBrainz id is counted, not
// looked up, and sends nothing; a release group browse past the page bound
// is listed as truncated and keeps the pressings walked.
func TestCollect_InvalidAndTruncatedReleaseGroups(t *testing.T) {
	snap := testSnapshot()
	snap.Albums[30].ReleaseGroupID = "not-an-id"
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbMarissa, 0)] = pageBody(t, 0, 0)
	answers[pageKey(browseByReleaseGroup, rgChambers, 0)] = pageBody(t, 10_000, 0, fixtureReleases(t, "may-our-chambers", ""))
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), snap, 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)

	assert.Equal(t, 1, in.Run.AlbumsWithInvalidReleaseGroupID)
	assert.Equal(t, labelreport.LookupNotLookedUp, in.Lookups[30].Lookup)
	assert.Equal(t, 1, in.Run.AlbumBrowsesNeeded, "only the chambers browse")
	assert.Equal(t, []string{rgChambers}, in.Run.AlbumBrowsesTruncated)
	assert.Len(t, in.Lookups[21].Pressings, 6)
}

// toPressing keeps each label entry with a label and counts those without.
func TestToPressing(t *testing.T) {
	cat := "SH-001"
	p := toPressing(pipeline.MBLabelRelease{
		ID: "r", Status: "Official",
		LabelInfo: []pipeline.MBLabelInfo{
			{CatalogNumber: &cat, Label: &pipeline.MBLabel{ID: "l", Name: "Sargent House", Type: "Original Production"}},
			{CatalogNumber: &cat},
		},
	})
	assert.Equal(t, []labelreport.PressingLabel{{LabelID: "l", Name: "Sargent House", Type: "Original Production", CatalogNumber: "SH-001"}}, p.Labels)
	assert.Equal(t, 1, p.EntriesWithoutLabel)
	assert.Empty(t, p.Credits)
}

// A failed cache write stops the run.
func TestCollect_CacheWriteFailureStops(t *testing.T) {
	dir := t.TempDir()
	cache := newTestCache(t, dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, browseByArtist), []byte("not a directory"), 0o644))
	fake := &fakePages{answers: standardAnswers(t)}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), cache, io.Discard)
	assert.True(t, in.Run.Stopped)
	assert.Contains(t, in.Run.StopReason, "updating the cache failed")
	assert.Empty(t, in.Run.CoveredArtistIDs)
	assert.Equal(t, 4, in.Run.ArtistsRemaining)
	assert.Len(t, fake.asked, 1)
}

// Releases an artist browse returns with no release group are counted and
// matched to nothing.
func TestCollect_CountsReleasesWithoutAReleaseGroup(t *testing.T) {
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbEmma, 0)] = pageBody(t, 2, 0, fixtureReleases(t, "marked-for-death", ""))
	answers[pageKey(browseByReleaseGroup, rgMarked, 0)] = pageBody(t, 2, 0, fixtureReleases(t, "marked-for-death", ""))
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	assert.Equal(t, 2, in.Run.ReleasesWithoutReleaseGroup)
	assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[20].Lookup)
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

// Pages of one artist that keep disagreeing on the count are fetched again
// once, then fail that artist, and its albums are browsed by release group.
func TestCollect_CountChangeFailsTheArtist(t *testing.T) {
	answers := standardAnswers(t)
	answers[pageKey(browseByArtist, mbChelsea, 5)] = pageBody(t, 8, 5, fixtureReleases(t, "bloodmoon", rgBloodmoon)[:1])
	answers[pageKey(browseByReleaseGroup, rgHissSpun, 0)] = pageBody(t, 5, 0, fixtureReleases(t, "hiss-spun", ""))
	answers[pageKey(browseByReleaseGroup, rgBloodmoon, 0)] = pageBody(t, 2, 0, fixtureReleases(t, "bloodmoon", ""))
	fake := &fakePages{answers: answers}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	require.Len(t, in.Run.ArtistsFailed, 1)
	assert.Contains(t, in.Run.ArtistsFailed[0].Error, "disagree")
	assert.Equal(t, 1, in.Run.BrowsesRefetched)
	assert.Equal(t, labelreport.LookupAlbumBrowse, in.Lookups[10].Lookup)
}

// A page saved by an earlier run that disagrees with a page sent for now is
// dropped and fetched again, so a resumed run does not fail that browse for
// good.
func TestCollect_PagesSavedAtDifferentMomentsAreFetchedAgain(t *testing.T) {
	dir := t.TempDir()
	first := standardAnswers(t)
	first[pageKey(browseByArtist, mbChelsea, 5)] = &pipeline.DeclinedError{DeclineSample: pipeline.DeclineSample{StatusCode: 503}, RetriesSuspended: true}
	stopped := collect(context.Background(), testSnapshot(), 0, (&fakePages{answers: first}).pages(), newTestCache(t, dir), io.Discard)
	require.True(t, stopped.Run.Stopped, "page 0 is saved with a count of 7")

	bloodmoon := fixtureReleases(t, "bloodmoon", rgBloodmoon)
	notOurs := fixtureReleases(t, "marked-for-death", rgNotOurs)
	later := standardAnswers(t)
	later[pageKey(browseByArtist, mbChelsea, 0)] = pageBody(t, 8, 0, fixtureReleases(t, "hiss-spun", rgHissSpun))
	later[pageKey(browseByArtist, mbChelsea, 5)] = pageBody(t, 8, 5, bloodmoon[:1], notOurs[:2])
	fake := &fakePages{answers: later}
	in := collect(context.Background(), testSnapshot(), 0, fake.pages(), newTestCache(t, dir), io.Discard)

	assert.Empty(t, in.Run.ArtistsFailed)
	assert.Equal(t, 1, in.Run.BrowsesRefetched)
	assert.Equal(t, []string{
		"artist/" + mbChelsea + "/5", "artist/" + mbChelsea + "/0", "artist/" + mbChelsea + "/5",
	}, fake.asked[:3], "the disagreeing page, then the whole browse again")
	assert.Equal(t, labelreport.LookupArtistBrowse, in.Lookups[10].Lookup)

	again := &fakePages{answers: map[string]any{}}
	collect(context.Background(), testSnapshot(), 0, again.pages(), newTestCache(t, dir), io.Discard)
	assert.Zero(t, again.askedCount(), "the pages saved now agree")
}

// In next-show order the walk follows the snapshot's order, --limit takes
// the first artists in it, and the run counts the artists with an upcoming
// show among all and among those covered.
func TestCollect_NextShowOrderWalksInSnapshotOrder(t *testing.T) {
	snap := testSnapshot()
	snap.Order = labelreport.OrderByNextShow
	snap.Artists = []labelreport.Artist{snap.Artists[2], snap.Artists[0], snap.Artists[3], snap.Artists[1]}
	snap.Upcoming = map[uint]bool{3: true, 4: true}
	snap.RankedAt = time.Date(2026, 12, 21, 11, 20, 0, 0, time.UTC)
	fake := &fakePages{answers: standardAnswers(t)}
	var progress bytes.Buffer
	in := collect(context.Background(), snap, 2, fake.pages(), newTestCache(t, t.TempDir()), &progress)

	assert.Equal(t, []string{"artist/" + mbMarissa + "/0", "artist/" + mbChelsea + "/0", "artist/" + mbChelsea + "/5"}, fake.asked)
	assert.Contains(t, progress.String(), "[1/2] artist 3 ")
	assert.Contains(t, progress.String(), "[2/2] artist 1 ")
	run := in.Run
	assert.Equal(t, labelreport.OrderByNextShow, run.ArtistOrder)
	assert.Equal(t, []uint{3, 1}, run.CoveredArtistIDs)
	assert.Equal(t, 2, run.ArtistsBeyondLimit)
	assert.Equal(t, 4, run.ArtistsWithMBID)
	require.NotNil(t, run.ArtistsWithUpcomingShow)
	require.NotNil(t, run.CoveredArtistsWithUpcomingShow)
	assert.Equal(t, 2, *run.ArtistsWithUpcomingShow)
	assert.Equal(t, 1, *run.CoveredArtistsWithUpcomingShow, "Marissa is covered; Converge is past the limit")
	require.NotNil(t, run.NextShowRankedAt)
	assert.Equal(t, snap.RankedAt, *run.NextShowRankedAt)
	ids := []uint{}
	for _, a := range in.Albums {
		ids = append(ids, a.ReleaseID)
	}
	assert.Equal(t, []uint{10, 11, 30}, ids, "the covered albums stay by release id")
	assert.Equal(t, []uint{4}, in.Lookups[11].ArtistsNotBrowsedWhole, "Converge is past the limit")
}

// A run on an empty snapshot is complete, and every list in its JSON is an
// empty list, not null.
func TestCollect_EmptySnapshot(t *testing.T) {
	snap := &snapshot{Albums: map[uint]*labelreport.Album{}, AlbumsByArtist: map[uint][]uint{}, ReleaseGroups: map[string]bool{}}
	fake := &fakePages{answers: map[string]any{}}
	in := collect(context.Background(), snap, 0, fake.pages(), newTestCache(t, t.TempDir()), io.Discard)
	r := labelreport.Build(in)
	assert.False(t, r.Partial)
	assert.False(t, r.LookupsFailed)
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "null")
	assert.Zero(t, fake.askedCount())
}
