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

// sendNothing stands in for a sender once the run has stopped, so only
// cached pages are read.
func sendNothing(context.Context, string, int) ([]byte, error) { return nil, errNotCached }

// collector walks the artists, then the albums no artist browse returned,
// and gathers what the report is computed from.
type collector struct {
	snap     *snapshot
	pages    browsePages
	cache    *pageCache
	progress io.Writer
	run      labelreport.RunStats
	// found holds the pressings returned for each of our release group ids,
	// each pressing once, in the order first returned.
	found map[string]*pressingSet
}

type pressingSet struct {
	seen      map[string]bool
	pressings []labelreport.Pressing
}

func (s *pressingSet) add(r pipeline.MBLabelRelease) {
	if s.seen[r.ID] {
		return
	}
	s.seen[r.ID] = true
	s.pressings = append(s.pressings, toPressing(r))
}

func newPressingSet() *pressingSet { return &pressingSet{seen: map[string]bool{}} }

// collect walks the first limit artists by id (all when limit is 0), then
// browses each covered album no artist browse returned. A final decline after
// retries were suspended, a cancelled ctx or a failed cache write stops the
// walk: the artist being browsed is not covered, no further request is sent,
// and the albums still to look up are served from the cache alone.
func collect(ctx context.Context, snap *snapshot, limit int, pages browsePages, cache *pageCache, progress io.Writer) labelreport.Input {
	c := &collector{snap: snap, pages: pages, cache: cache, progress: progress, found: map[string]*pressingSet{}}
	c.run.ArtistLimit = limit
	c.run.ArtistsWithMBID = len(snap.Artists)
	c.run.AlbumsWithoutBrowsableArtist = snap.AlbumsWithoutBrowsableArtist
	c.run.ArtistsTruncated, c.run.ArtistsFailed, c.run.ArtistsBadMBID = []uint{}, []labelreport.ArtistFailure{}, []uint{}

	artists := snap.Artists
	if limit > 0 && limit < len(artists) {
		artists = artists[:limit]
	}
	var covered []labelreport.Artist
	for i, artist := range artists {
		if c.run.Stopped {
			break
		}
		if c.browseArtist(ctx, i, len(artists), artist) {
			covered = append(covered, artist)
		}
	}
	for _, a := range covered {
		c.run.CoveredArtistIDs = append(c.run.CoveredArtistIDs, a.ID)
	}
	c.run.ArtistsRemaining = len(snap.Artists) - len(covered)

	albums := c.coveredAlbums(covered)
	lookups := c.lookUpAlbums(ctx, albums)
	c.run.PagesFetched, c.run.PagesFromCache = cache.Fetched, cache.FromCache
	names := make(map[uint]string, len(snap.Artists))
	for _, a := range snap.Artists {
		names[a.ID] = a.Name
	}
	return labelreport.Input{Run: c.run, Artists: covered, ArtistNames: names, Albums: albums, Labels: snap.Labels, Lookups: lookups}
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
	var ours []pipeline.MBLabelRelease
	walk, err := pipeline.WalkReleaseLabelPages(ctx, c.cache.pages(browseByArtist, artist.MBID, c.pages.artist), func(rs []pipeline.MBLabelRelease) {
		for _, r := range rs {
			if r.ReleaseGroup == nil {
				continue
			}
			if c.snap.ReleaseGroups[normalizeMBID(r.ReleaseGroup.ID)] {
				ours = append(ours, r)
			}
		}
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
	if walk.Truncated {
		// The pages past the bound may hold more pressings of the same
		// albums, so none of this browse's pressings are kept and the
		// artist's albums are browsed by release group instead.
		c.run.ArtistsTruncated = append(c.run.ArtistsTruncated, artist.ID)
		_, _ = fmt.Fprintf(c.progress, "%s (%s): TRUNCATED at %d pages of %d releases; its albums are browsed one by one\n", prefix, artist.MBID, walk.Pages, walk.Count)
		return true
	}
	for _, r := range ours {
		rg := normalizeMBID(r.ReleaseGroup.ID)
		if c.found[rg] == nil {
			c.found[rg] = newPressingSet()
		}
		c.found[rg].add(r)
	}
	_, _ = fmt.Fprintf(c.progress, "%s (%s): %d pages, %d releases, %d of them pressings of our albums\n", prefix, artist.MBID, walk.Pages, walk.Releases, len(ours))
	return true
}

// coveredAlbums are the albums of the covered artists, by release id.
func (c *collector) coveredAlbums(covered []labelreport.Artist) []labelreport.Album {
	seen := map[uint]bool{}
	var albums []labelreport.Album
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

// lookUpAlbums gives each album what an artist browse returned for its
// release group, or else one browse of its release group, shared by every
// album carrying that id.
func (c *collector) lookUpAlbums(ctx context.Context, albums []labelreport.Album) map[uint]labelreport.AlbumLookup {
	byGroup := map[string]labelreport.AlbumLookup{}
	lookups := make(map[uint]labelreport.AlbumLookup, len(albums))
	for _, album := range albums {
		rg := album.ReleaseGroupID
		if set := c.found[rg]; set != nil {
			lookups[album.ReleaseID] = labelreport.AlbumLookup{Lookup: labelreport.LookupArtistBrowse, Pressings: set.pressings}
			continue
		}
		lookup, seen := byGroup[rg]
		if !seen {
			c.run.AlbumBrowsesNeeded++
			lookup = c.browseReleaseGroup(ctx, album)
			byGroup[rg] = lookup
		}
		lookups[album.ReleaseID] = lookup
	}
	return lookups
}

// browseReleaseGroup walks one release group's pages; every release returned
// belongs to it. After a stop only cached pages are read.
func (c *collector) browseReleaseGroup(ctx context.Context, album labelreport.Album) labelreport.AlbumLookup {
	rg := album.ReleaseGroupID
	prefix := fmt.Sprintf("album %d (release group %s)", album.ReleaseID, rg)
	if !pipeline.IsValidMBID(rg) {
		_, _ = fmt.Fprintf(c.progress, "%s: not a MusicBrainz id, not browsed\n", prefix)
		return labelreport.AlbumLookup{Lookup: labelreport.LookupNotLookedUp}
	}
	walkCtx, send := ctx, c.pages.releaseGroup
	if c.run.Stopped {
		walkCtx, send = context.WithoutCancel(ctx), sendNothing
	}
	set := newPressingSet()
	_, err := pipeline.WalkReleaseLabelPages(walkCtx, c.cache.pages(browseByReleaseGroup, rg, send), func(rs []pipeline.MBLabelRelease) {
		for _, r := range rs {
			set.add(r)
		}
	})
	switch {
	case err == nil:
		c.run.AlbumBrowsesDone++
		_, _ = fmt.Fprintf(c.progress, "%s: %d pressings\n", prefix, len(set.pressings))
		return labelreport.AlbumLookup{Lookup: labelreport.LookupAlbumBrowse, Pressings: set.pressings}
	case errors.Is(err, errNotCached):
		return labelreport.AlbumLookup{Lookup: labelreport.LookupNotLookedUp}
	case c.stopOn(ctx, err):
		_, _ = fmt.Fprintf(c.progress, "%s: STOPPED: %v\n", prefix, err)
		return labelreport.AlbumLookup{Lookup: labelreport.LookupNotLookedUp}
	default:
		c.run.AlbumBrowsesFailed++
		_, _ = fmt.Fprintf(c.progress, "%s: BROWSE FAILED: %v\n", prefix, err)
		return labelreport.AlbumLookup{Lookup: labelreport.LookupFailed}
	}
}

// stopOn reports whether err stops the run, and records why: ctx was
// cancelled, MusicBrainz declined after the view had suspended its retries,
// or a page could not be saved.
func (c *collector) stopOn(ctx context.Context, err error) bool {
	var declined *pipeline.DeclinedError
	switch {
	case ctx.Err() != nil:
		c.run.StopReason = "interrupted (Ctrl-C or SIGTERM)"
	case errors.As(err, &declined) && declined.RetriesSuspended:
		c.run.StopReason = fmt.Sprintf("MusicBrainz kept declining; several requests in a row gave up after their retries (%v)", err)
	case errors.Is(err, errCacheWrite):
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
