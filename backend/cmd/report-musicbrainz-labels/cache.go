package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"psychic-homily-backend/internal/services/pipeline"
)

// Browse kinds, which are also the cache's top-level directories.
const (
	browseByArtist       = "artist"
	browseByReleaseGroup = "release-group"
)

// cacheSourceFile names the file in the cache directory that records which
// MusicBrainz API its pages came from.
const cacheSourceFile = "SOURCE"

// errNotCached is returned for a page that is not in the cache when the run
// may send no more requests.
var errNotCached = errors.New("page not in the cache, and the run sends no more requests")

// errCacheWrite marks a failure to save a page. It stops the run, since a
// long run must be resumable.
var errCacheWrite = errors.New("saving a page to the cache failed")

// pageCache keeps the bodies MusicBrainz answered with HTTP 200 on disk, one
// file per request: <dir>/<kind>/<mbid>/offset-<n>.json. A cached page is
// never requested again. Every page in one directory came from the API and
// the request shape its SOURCE file names; a run asking another API, or with
// another shape, refuses the directory, so a fake API's pages never stand in
// for MusicBrainz's and a page never stands in for a different request.
type pageCache struct {
	dir      string
	progress io.Writer
	// FromCache and Fetched count pages served from disk and pages sent
	// for and saved.
	FromCache int
	Fetched   int
}

// openPageCache creates dir if needed and checks or records its source and
// request shape. The SOURCE file is created only if absent, so of two runs
// opening a new directory at once, the second compares against the first's.
func openPageCache(dir, source string, progress io.Writer) (*pageCache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating cache directory %s: %w", dir, err)
	}
	want := source + "\n" + pipeline.ReleaseLabelRequestShape
	marker := filepath.Join(dir, cacheSourceFile)
	err := createFileExclusive(marker, []byte(want+"\n"))
	if err == nil {
		return &pageCache{dir: dir, progress: progress}, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("recording the cache source: %w", err)
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", marker, err)
	}
	if got := strings.TrimSpace(string(raw)); got != want {
		return nil, fmt.Errorf("cache directory %s holds pages from %q, but this run asks %q; use another --cache-dir", dir, got, want)
	}
	return &pageCache{dir: dir, progress: progress}, nil
}

func (c *pageCache) path(kind, mbid string, offset int) string {
	return filepath.Join(c.dir, kind, mbid, fmt.Sprintf("offset-%d.json", offset))
}

// forget removes every saved page of one browse, so the next walk of it
// sends for all its pages again. mbid is a normalized MusicBrainz id, as
// pages requires before saving anything.
func (c *pageCache) forget(kind, mbid string) error {
	if !pipeline.IsValidMBID(mbid) || mbid != normalizeMBID(mbid) {
		return fmt.Errorf("%q is not a normalized MusicBrainz id", mbid)
	}
	return os.RemoveAll(filepath.Join(c.dir, kind, mbid))
}

// pageSender sends for one page of a browse.
type pageSender func(ctx context.Context, mbid string, offset int) ([]byte, error)

// pages returns the page fetch for one browse: a cached page is read from
// disk; any other page is sent for with send and saved when it decodes. An
// mbid that is not a normalized MusicBrainz id, and so not safe as a
// directory name, gets a fetch that refuses every page.
func (c *pageCache) pages(kind, mbid string, send pageSender) pipeline.ReleaseLabelPageFetch {
	if !pipeline.IsValidMBID(mbid) || mbid != normalizeMBID(mbid) {
		return func(context.Context, int) ([]byte, error) {
			return nil, fmt.Errorf("%q is not a normalized MusicBrainz id", mbid)
		}
	}
	return func(ctx context.Context, offset int) ([]byte, error) {
		path := c.path(kind, mbid, offset)
		if body, ok := c.load(path); ok {
			c.FromCache++
			return body, nil
		}
		body, err := send(ctx, mbid, offset)
		if err != nil {
			return nil, err
		}
		if _, err := pipeline.DecodeReleaseLabelPage(body); err != nil {
			return nil, err
		}
		if err := writeFileAtomic(path, body); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", errCacheWrite, path, err)
		}
		c.Fetched++
		return body, nil
	}
}

// load returns a cached page that decodes. A missing file is a miss; an
// unreadable or undecodable one is reported and treated as a miss, so the
// page is sent for again and replaced.
func (c *pageCache) load(path string) ([]byte, bool) {
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	if err == nil {
		_, err = pipeline.DecodeReleaseLabelPage(body)
	}
	if err != nil {
		_, _ = fmt.Fprintf(c.progress, "ignoring cache entry %s: %v\n", path, err)
		return nil, false
	}
	return body, true
}

// writeFileAtomic writes data through a temporary file in the same directory
// and a rename, so an interrupted run never leaves a partial file under the
// final name.
func writeFileAtomic(path string, data []byte) error {
	return writeThroughTemp(path, data, os.Rename)
}

// createFileExclusive writes data as writeFileAtomic does, but through a hard
// link, which fails with fs.ErrExist when path already exists.
func createFileExclusive(path string, data []byte) error {
	return writeThroughTemp(path, data, os.Link)
}

// writeThroughTemp writes data to a temporary file beside path, then puts it
// in place with place, and removes the temporary file if it remains.
func writeThroughTemp(path string, data []byte, place func(tmp, path string) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	return place(tmp.Name(), path)
}
