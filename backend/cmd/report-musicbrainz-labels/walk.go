package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
	"psychic-homily-backend/internal/services/pipeline"
	"psychic-homily-backend/internal/services/shared"
)

// browsePages sends one page request of each browse kind. The command wires
// both to one WithDeclineRetry view of the MusicBrainz client.
type browsePages struct {
	artist       pageSender
	releaseGroup pageSender
}

// sendNothing is the sender walkBrowse uses when it is given none, so only
// cached pages are read.
func sendNothing(context.Context, string, int) ([]byte, error) { return nil, errNotCached }

// collector walks the artists, then browses each album no artist browse
// returned, and gathers what the report is computed from.
type collector struct {
	snap     *snapshot
	pages    browsePages
	cache    *pageCache
	progress io.Writer
	run      labelreport.RunStats
	// found holds the pressings returned for each of our release group ids,
	// each pressing once, in the order first returned.
	found map[string]*pressingSet
	// browsedWhole holds the artists whose browse returned every one of
	// their releases: not failed, not truncated, not skipped for an invalid
	// id.
	browsedWhole map[uint]bool
}

type pressingSet struct {
	seen      map[string]bool
	pressings []labelreport.Pressing
}

func (s *pressingSet) add(p labelreport.Pressing) {
	if s.seen[p.ReleaseID] {
		return
	}
	s.seen[p.ReleaseID] = true
	s.pressings = append(s.pressings, p)
}

func newPressingSet() *pressingSet { return &pressingSet{seen: map[string]bool{}} }

// newCollector starts a run over the first limit artists in snapshot order
// (all when limit is 0).
func newCollector(snap *snapshot, limit int, progress io.Writer) *collector {
	c := &collector{snap: snap, progress: progress, found: map[string]*pressingSet{}, browsedWhole: map[uint]bool{}}
	c.run.ArtistOrder = snap.Order
	c.run.ArtistLimit = limit
	c.run.ArtistsWithMBID = len(snap.Artists) + snap.ArtistsLeftOut
	c.run.ArtistsNotInEarlierReport = snap.ArtistsLeftOut
	c.run.ArtistsWithUpcomingShow, c.run.CoveredArtistsWithUpcomingShow = snap.ArtistsWithUpcomingShow, snap.CoveredArtistsWithUpcomingShow
	c.run.AlbumsWithoutBrowsableArtist = snap.AlbumsWithoutBrowsableArtist
	c.run.CoveredArtistIDs, c.run.ArtistsTruncated, c.run.ArtistsBadMBID = []uint{}, []uint{}, []uint{}
	c.run.ArtistsFailed, c.run.AlbumBrowsesTruncated = []labelreport.ArtistFailure{}, []string{}
	return c
}

// collect browses MusicBrainz's API through the cache. A final decline after
// retries were suspended, a cancelled ctx or a failed cache update stops the
// walk: the artist being browsed is not covered, no further request is sent,
// and the albums still to look up are served from the cache alone.
func collect(ctx context.Context, snap *snapshot, limit int, pages browsePages, cache *pageCache, progress io.Writer) labelreport.Input {
	c := newCollector(snap, limit, progress)
	c.pages, c.cache = pages, cache
	in := c.collectFrom(source{
		artist:       func(i, n int, artist labelreport.Artist) bool { return c.browseArtist(ctx, i, n, artist) },
		releaseGroup: func(album labelreport.Album) labelreport.AlbumLookup { return c.browseReleaseGroup(ctx, album) },
	})
	in.Run.PagesFetched, in.Run.PagesFromCache = cache.Fetched, cache.FromCache
	return in
}

// source is where a collector gets pressings from.
type source struct {
	// artist adds the pressings of our albums that credit the artist, the
	// i-th of n, to found. It reports whether the artist is covered.
	artist func(i, n int, artist labelreport.Artist) bool
	// releaseGroup looks up an album no artist's pressings held.
	releaseGroup func(labelreport.Album) labelreport.AlbumLookup
}

// collectFrom walks the artists, then looks up each covered album none of them
// returned.
func (c *collector) collectFrom(src source) labelreport.Input {
	snap := c.snap
	artists := snap.firstArtists(c.run.ArtistLimit)
	covered := []labelreport.Artist{}
	for i, artist := range artists {
		if c.run.Stopped {
			break
		}
		if src.artist(i, len(artists), artist) {
			covered = append(covered, artist)
		}
	}
	for _, a := range covered {
		c.run.CoveredArtistIDs = append(c.run.CoveredArtistIDs, a.ID)
	}
	c.run.ArtistsRemaining = len(artists) - len(covered)
	if snap.Upcoming != nil {
		total, coveredUpcoming := len(snap.Upcoming), 0
		for _, a := range covered {
			if snap.Upcoming[a.ID] {
				coveredUpcoming++
			}
		}
		c.run.ArtistsWithUpcomingShow, c.run.CoveredArtistsWithUpcomingShow = &total, &coveredUpcoming
	}
	if !snap.RankedAt.IsZero() {
		rankedAt := snap.RankedAt
		c.run.NextShowRankedAt = &rankedAt
	}
	c.run.ArtistsBeyondLimit = len(snap.Artists) - len(artists)

	albums := c.coveredAlbums(covered)
	lookups := c.lookUpAlbums(albums, src.releaseGroup)
	names := make(map[uint]string, len(snap.Artists))
	for _, a := range snap.Artists {
		names[a.ID] = a.Name
	}
	return labelreport.Input{Run: c.run, Artists: covered, ArtistNames: names, Albums: albums, Labels: snap.Labels, Lookups: lookups}
}

// walkBrowse walks one browse through the cache and returns the releases
// keep accepts. Pages missing from the cache are sent for with send; a nil
// send reads the cache alone and sends nothing. When the pages disagree, as
// pages saved at different moments can, and send is not nil, the browse's
// saved pages are dropped and it is walked once more, sending for every
// page. With a nil send the pages are left as they are and the browse is
// reported as not cached, for a later run to send for.
func (c *collector) walkBrowse(ctx context.Context, kind, mbid string, send pageSender, keep func(pipeline.MBLabelRelease) bool) (pipeline.ReleaseLabelWalk, []pipeline.MBLabelRelease, error) {
	fetch := send
	if fetch == nil {
		fetch = sendNothing
	}
	walkOnce := func() (pipeline.ReleaseLabelWalk, []pipeline.MBLabelRelease, error) {
		var kept []pipeline.MBLabelRelease
		walk, err := pipeline.WalkReleaseLabelPages(ctx, c.cache.pages(kind, mbid, fetch), func(rs []pipeline.MBLabelRelease) {
			for _, r := range rs {
				if keep(r) {
					kept = append(kept, r)
				}
			}
		})
		return walk, kept, err
	}
	walk, kept, err := walkOnce()
	if !errors.Is(err, pipeline.ErrReleasePagesDisagree) {
		return walk, kept, err
	}
	if send == nil {
		return walk, nil, fmt.Errorf("%w: %w", errNotCached, err)
	}
	if ferr := c.cache.forget(kind, mbid); ferr != nil {
		return walk, nil, fmt.Errorf("%w: dropping the pages of %s %s: %w", errCacheUpdate, kind, mbid, ferr)
	}
	c.run.BrowsesRefetched++
	_, _ = fmt.Fprintf(c.progress, "%s %s: %v; its saved pages are dropped and it is browsed again\n", kind, mbid, err)
	return walkOnce()
}

// browseArtist walks one artist's pages and keeps the releases of our
// release groups. It reports whether the artist is covered: false only when
// the walk stopped the run.
func (c *collector) browseArtist(ctx context.Context, i, n int, artist labelreport.Artist) bool {
	prefix := fmt.Sprintf("[%d/%d] artist %d", i+1, n, artist.ID)
	if !pipeline.IsValidMBID(artist.MBID) {
		c.run.ArtistsBadMBID = append(c.run.ArtistsBadMBID, artist.ID)
		_, _ = fmt.Fprintf(c.progress, "%s: MusicBrainz id %q is not a MusicBrainz id, not browsed\n", prefix, artist.MBID)
		return true
	}
	walk, kept, err := c.walkBrowse(ctx, browseByArtist, artist.MBID, c.pages.artist, func(r pipeline.MBLabelRelease) bool {
		return r.ReleaseGroup == nil || c.snap.ReleaseGroups[normalizeMBID(r.ReleaseGroup.ID)]
	})
	if err != nil {
		if c.stopOn(ctx, err) {
			_, _ = fmt.Fprintf(c.progress, "%s (%s): STOPPED: %v\n", prefix, artist.MBID, err)
			return false
		}
		c.run.ArtistsFailed = append(c.run.ArtistsFailed, labelreport.ArtistFailure{ArtistID: artist.ID, Error: err.Error()})
		_, _ = fmt.Fprintf(c.progress, "%s (%s): BROWSE FAILED: %v\n", prefix, artist.MBID, err)
		return true
	}
	c.run.ArtistsDone++
	var ours []pipeline.MBLabelRelease
	for _, r := range kept {
		if r.ReleaseGroup == nil {
			c.run.ReleasesWithoutReleaseGroup++
			continue
		}
		ours = append(ours, r)
	}
	if walk.Truncated {
		// The pages past the bound may hold more pressings of the same
		// albums, so none of this browse's pressings are kept and the
		// artist's albums are browsed by release group instead.
		c.run.ArtistsTruncated = append(c.run.ArtistsTruncated, artist.ID)
		_, _ = fmt.Fprintf(c.progress, "%s (%s): TRUNCATED at %d pages of %d releases; its albums are browsed one by one\n", prefix, artist.MBID, walk.Pages, walk.Count)
		return true
	}
	c.browsedWhole[artist.ID] = true
	for _, r := range ours {
		c.addFound(normalizeMBID(r.ReleaseGroup.ID), toPressing(r))
	}
	_, _ = fmt.Fprintf(c.progress, "%s (%s): %d pages, %d releases, %d of them pressings of our albums\n", prefix, artist.MBID, walk.Pages, walk.Releases, len(ours))
	return true
}

// addFound keeps a pressing an artist returned for one of our release groups.
func (c *collector) addFound(releaseGroup string, p labelreport.Pressing) {
	if c.found[releaseGroup] == nil {
		c.found[releaseGroup] = newPressingSet()
	}
	c.found[releaseGroup].add(p)
}

// coveredAlbums are the albums of the covered artists, by release id.
func (c *collector) coveredAlbums(covered []labelreport.Artist) []labelreport.Album {
	seen := map[uint]bool{}
	albums := []labelreport.Album{}
	for _, a := range covered {
		for _, id := range c.snap.AlbumsByArtist[a.ID] {
			if !seen[id] {
				seen[id] = true
				albums = append(albums, *c.snap.Albums[id])
			}
		}
	}
	sort.Slice(albums, func(i, j int) bool { return albums[i].ReleaseID < albums[j].ReleaseID })
	return albums
}

// artistsNotBrowsedWhole lists the album's artists whose browse failed, was
// truncated, was skipped for an invalid id or was never reached: a pressing
// crediting only them is missing from what the artist browses returned.
func (c *collector) artistsNotBrowsedWhole(album labelreport.Album) []uint {
	ids := []uint{}
	for _, id := range album.ArtistIDs {
		if !c.browsedWhole[id] {
			ids = append(ids, id)
		}
	}
	return ids
}

// lookUpAlbums gives each album what the artist browses returned for its
// release group, or, when they returned none of its pressings, one lookUp of
// its release group, shared by every album carrying that id.
func (c *collector) lookUpAlbums(albums []labelreport.Album, lookUp func(labelreport.Album) labelreport.AlbumLookup) map[uint]labelreport.AlbumLookup {
	byGroup := map[string]labelreport.AlbumLookup{}
	lookups := make(map[uint]labelreport.AlbumLookup, len(albums))
	for _, album := range albums {
		rg := album.ReleaseGroupID
		if set := c.found[rg]; set != nil {
			lookups[album.ReleaseID] = labelreport.AlbumLookup{
				Lookup: labelreport.LookupArtistBrowse, Pressings: set.pressings,
				ArtistsNotBrowsedWhole: c.artistsNotBrowsedWhole(album),
			}
			continue
		}
		if !pipeline.IsValidMBID(rg) {
			c.run.AlbumsWithInvalidReleaseGroupID++
			_, _ = fmt.Fprintf(c.progress, "album %d (release group %q): not a MusicBrainz id, not browsed\n", album.ReleaseID, rg)
			lookups[album.ReleaseID] = labelreport.AlbumLookup{Lookup: labelreport.LookupNotLookedUp, Pressings: []labelreport.Pressing{}}
			continue
		}
		lookup, seen := byGroup[rg]
		if !seen {
			c.run.AlbumBrowsesNeeded++
			lookup = lookUp(album)
			byGroup[rg] = lookup
		}
		lookups[album.ReleaseID] = lookup
	}
	return lookups
}

// browseReleaseGroup walks one release group's pages; every release returned
// belongs to it. After a stop only cached pages are read, and an error is a
// failed lookup, not another stop.
func (c *collector) browseReleaseGroup(ctx context.Context, album labelreport.Album) labelreport.AlbumLookup {
	rg := album.ReleaseGroupID
	prefix := fmt.Sprintf("album %d (release group %s)", album.ReleaseID, rg)
	stoppedBefore := c.run.Stopped
	walkCtx, send := ctx, c.pages.releaseGroup
	if stoppedBefore {
		walkCtx, send = context.WithoutCancel(ctx), nil
	}
	set := newPressingSet()
	walk, kept, err := c.walkBrowse(walkCtx, browseByReleaseGroup, rg, send, func(pipeline.MBLabelRelease) bool { return true })
	for _, r := range kept {
		set.add(toPressing(r))
	}
	pressings := set.pressings
	if pressings == nil {
		pressings = []labelreport.Pressing{}
	}
	switch {
	case err == nil:
		c.run.AlbumBrowsesDone++
		if walk.Truncated {
			c.run.AlbumBrowsesTruncated = append(c.run.AlbumBrowsesTruncated, rg)
			_, _ = fmt.Fprintf(c.progress, "%s: TRUNCATED at %d pages of %d releases; %d pressings kept\n", prefix, walk.Pages, walk.Count, len(pressings))
		} else {
			_, _ = fmt.Fprintf(c.progress, "%s: %d pressings\n", prefix, len(pressings))
		}
		return labelreport.AlbumLookup{Lookup: labelreport.LookupAlbumBrowse, Pressings: pressings}
	case errors.Is(err, errNotCached):
		return labelreport.AlbumLookup{Lookup: labelreport.LookupNotLookedUp, Pressings: []labelreport.Pressing{}}
	case !stoppedBefore && c.stopOn(ctx, err):
		_, _ = fmt.Fprintf(c.progress, "%s: STOPPED: %v\n", prefix, err)
		return labelreport.AlbumLookup{Lookup: labelreport.LookupNotLookedUp, Pressings: []labelreport.Pressing{}}
	default:
		c.run.AlbumBrowsesFailed++
		_, _ = fmt.Fprintf(c.progress, "%s: BROWSE FAILED: %v\n", prefix, err)
		return labelreport.AlbumLookup{Lookup: labelreport.LookupFailed, Pressings: []labelreport.Pressing{}}
	}
}

// stopOn reports whether err stops the run, and records why: ctx was
// cancelled, MusicBrainz declined after the view had suspended its retries,
// or a page could not be saved or dropped.
func (c *collector) stopOn(ctx context.Context, err error) bool {
	var declined *pipeline.DeclinedError
	switch {
	case ctx.Err() != nil:
		c.run.StopReason = "interrupted (Ctrl-C or SIGTERM)"
	case errors.As(err, &declined) && declined.RetriesSuspended:
		c.run.StopReason = fmt.Sprintf("MusicBrainz kept declining; several requests in a row gave up after their retries (%v)", err)
	case errors.Is(err, errCacheUpdate):
		c.run.StopReason = err.Error()
	default:
		return false
	}
	c.run.Stopped = true
	return true
}

// toPressing keeps what the report reads from one release.
func toPressing(r pipeline.MBLabelRelease) labelreport.Pressing {
	p := labelreport.Pressing{
		ReleaseID: r.ID, Title: r.Title, Status: r.Status, Country: r.Country, Date: r.Date,
		Labels: []labelreport.PressingLabel{}, Credits: []labelreport.Credit{},
	}
	for _, li := range r.LabelInfo {
		if li.Label == nil {
			p.EntriesWithoutLabel++
			continue
		}
		p.Labels = append(p.Labels, labelreport.PressingLabel{
			LabelID: li.Label.ID, Name: li.Label.Name, Type: li.Label.Type, Disambiguation: li.Label.Disambiguation,
			CatalogNumber: shared.DerefOrEmpty(li.CatalogNumber),
		})
	}
	for _, ac := range r.ArtistCredit {
		p.Credits = append(p.Credits, labelreport.Credit{Name: ac.Name, ArtistID: ac.Artist.ID, ArtistName: ac.Artist.Name})
	}
	return p
}
