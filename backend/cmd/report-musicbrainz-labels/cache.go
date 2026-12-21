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

// errCacheUpdate marks a failure to save a page or to drop a browse's pages.
// It stops the run, since a long run must be resumable.
var errCacheUpdate = errors.New("updating the cache failed")

// pageCache keeps the bodies MusicBrainz answered with HTTP 200 on disk, one
// file per request: <dir>/<kind>/<mbid>/offset-<n>.json. A cached page is
// not requested again unless forget drops its browse's pages. Every page in
// one directory came from the API and the request shape its SOURCE file
// names; a run asking another API, or with another shape, refuses the
// directory, so a fake API's pages never stand in for MusicBrainz's and a
// page never stands in for a different request.
type pageCache struct {
	dir      string
	progress io.Writer
	// FromCache and Fetched count pages served from disk and pages sent for
	// and saved, including pages of a browse forget later drops.
	FromCache int
	Fetched   int
}

// openPageCache creates dir if needed and checks or records its source and
// request shape. A directory without a SOURCE file that holds anything but
// the temporary files SOURCE is written through was not made by this
// command and is refused. The SOURCE file is created only if absent, so of
// two runs opening a new directory at once, the second compares against the
// first's.
func openPageCache(dir, source string, progress io.Writer) (*pageCache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating cache directory %s: %w", dir, err)
	}
	want := source + "\n" + pipeline.ReleaseLabelRequestShape
	marker := filepath.Join(dir, cacheSourceFile)
	if _, err := os.Stat(marker); errors.Is(err, fs.ErrNotExist) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("reading cache directory %s: %w", dir, err)
		}
		for _, e := range entries {
			if isSourceTemp(e.Name()) {
				continue
			}
			return nil, fmt.Errorf("cache directory %s holds %q but no %s file, so this command did not make it; use a new or empty --cache-dir", dir, e.Name(), cacheSourceFile)
		}
	}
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

// isSourceTemp reports whether name is a temporary file writeThroughTemp
// makes for the SOURCE file, which a run killed while opening the cache, or
// one still opening it, leaves behind.
func isSourceTemp(name string) bool {
	ok, _ := filepath.Match(cacheSourceFile+".*.tmp", name)
	return ok
}

// browseDir is the directory holding one browse's pages. It refuses a kind
// that is not a browse kind and an mbid that is not a normalized MusicBrainz
// id, so the path never leaves the cache's own layout.
func (c *pageCache) browseDir(kind, mbid string) (string, error) {
	if kind != browseByArtist && kind != browseByReleaseGroup {
		return "", fmt.Errorf("%q is not a browse kind", kind)
	}
	if !pipeline.IsValidMBID(mbid) || mbid != normalizeMBID(mbid) {
		return "", fmt.Errorf("%q is not a normalized MusicBrainz id", mbid)
	}
	return filepath.Join(c.dir, kind, mbid), nil
}

func pagePath(browseDir string, offset int) string {
	return filepath.Join(browseDir, fmt.Sprintf("offset-%d.json", offset))
}

// forget removes every saved page of one browse, so the next walk of it
// sends for all its pages again.
func (c *pageCache) forget(kind, mbid string) error {
	dir, err := c.browseDir(kind, mbid)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// pageSender sends for one page of a browse.
type pageSender func(ctx context.Context, mbid string, offset int) ([]byte, error)

// pages returns the page fetch for one browse: a cached page is read from
// disk; any other page is sent for with send and saved when it decodes. A
// browse browseDir refuses gets a fetch that refuses every page.
func (c *pageCache) pages(kind, mbid string, send pageSender) pipeline.ReleaseLabelPageFetch {
	dir, err := c.browseDir(kind, mbid)
	if err != nil {
		return func(context.Context, int) ([]byte, error) { return nil, err }
	}
	return func(ctx context.Context, offset int) ([]byte, error) {
		path := pagePath(dir, offset)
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
			return nil, fmt.Errorf("%w: %s: %w", errCacheUpdate, path, err)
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

// linkFile makes a hard link; tests replace it to reach the fallback in
// createFileExclusive.
var linkFile = os.Link

// createFileExclusive writes data to path only if path does not exist, and
// fails with fs.ErrExist otherwise. It writes through a temporary file and a
// hard link, so path never holds a partial file; on a filesystem without hard
// links it creates path with O_EXCL and writes it directly, removing it if
// the write fails.
func createFileExclusive(path string, data []byte) error {
	err := writeThroughTemp(path, data, linkFile)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	var linkErr *os.LinkError
	if !errors.As(err, &linkErr) {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(path)
	}
	return werr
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
