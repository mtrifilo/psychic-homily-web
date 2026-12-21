package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cacheTestBody = `{"release-count":0,"release-offset":0,"releases":[]}`

func countingSend(calls *int, body string, err error) func(context.Context, string, int) ([]byte, error) {
	return func(context.Context, string, int) ([]byte, error) {
		*calls++
		if err != nil {
			return nil, err
		}
		return []byte(body), nil
	}
}

// A page sent for is saved byte for byte under its request's key and never
// sent for again.
func TestPageCache_SavesAndServes(t *testing.T) {
	dir := t.TempDir()
	c := newTestCache(t, dir)
	calls := 0
	fetch := c.pages(browseByArtist, mbChelsea, countingSend(&calls, cacheTestBody, nil))

	for i := 0; i < 2; i++ {
		body, err := fetch(context.Background(), 100)
		require.NoError(t, err)
		assert.Equal(t, cacheTestBody, string(body))
	}
	assert.Equal(t, 1, calls)
	assert.Equal(t, 1, c.Fetched)
	assert.Equal(t, 1, c.FromCache)
	saved, err := os.ReadFile(filepath.Join(dir, browseByArtist, mbChelsea, "offset-100.json"))
	require.NoError(t, err)
	assert.Equal(t, cacheTestBody, string(saved))

	entries, err := os.ReadDir(filepath.Join(dir, browseByArtist, mbChelsea))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary file left behind")
}

// A failed request, or a body that does not decode, is not saved.
func TestPageCache_SavesOnlyDecodedSuccesses(t *testing.T) {
	dir := t.TempDir()
	c := newTestCache(t, dir)
	calls := 0
	_, err := c.pages(browseByReleaseGroup, rgChambers, countingSend(&calls, "", errors.New("unexpected status code: 500")))(context.Background(), 0)
	assert.Error(t, err)
	_, err = c.pages(browseByReleaseGroup, rgChambers, countingSend(&calls, "<html>busy</html>", nil))(context.Background(), 0)
	assert.Error(t, err)
	_, statErr := os.Stat(filepath.Join(dir, browseByReleaseGroup, rgChambers, "offset-0.json"))
	assert.True(t, os.IsNotExist(statErr))
	assert.Zero(t, c.Fetched)
}

// An undecodable cache entry is reported, sent for again and replaced.
func TestPageCache_ReplacesACorruptEntry(t *testing.T) {
	dir := t.TempDir()
	var progress bytes.Buffer
	c, err := openPageCache(dir, "http://127.0.0.1:1", &progress)
	require.NoError(t, err)
	path := filepath.Join(dir, browseByArtist, mbChelsea, "offset-0.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(`{"releases": [`), 0o644))
	calls := 0
	body, err := c.pages(browseByArtist, mbChelsea, countingSend(&calls, cacheTestBody, nil))(context.Background(), 0)
	require.NoError(t, err)
	assert.Equal(t, cacheTestBody, string(body))
	assert.Equal(t, 1, calls)
	assert.Contains(t, progress.String(), "ignoring cache entry")
	saved, _ := os.ReadFile(path)
	assert.Equal(t, cacheTestBody, string(saved))
}

// With sendNothing, a missing page is errNotCached and nothing is saved.
func TestPageCache_SendNothingReadsOnlyTheCache(t *testing.T) {
	dir := t.TempDir()
	c := newTestCache(t, dir)
	_, err := c.pages(browseByArtist, mbChelsea, sendNothing)(context.Background(), 0)
	assert.ErrorIs(t, err, errNotCached)
	assert.Zero(t, c.Fetched)
	assert.NoFileExists(t, filepath.Join(dir, browseByArtist, mbChelsea, "offset-0.json"))
}

// A cache directory filled from one API is refused by a run asking another,
// so a fake's pages never stand in for MusicBrainz's.
func TestPageCache_RefusesAnotherSource(t *testing.T) {
	dir := t.TempDir()
	_, err := openPageCache(dir, "http://127.0.0.1:9", io.Discard)
	require.NoError(t, err)
	_, err = openPageCache(dir, "http://127.0.0.1:9", io.Discard)
	require.NoError(t, err)
	_, err = openPageCache(dir, realMusicBrainzSource, io.Discard)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "use another --cache-dir")

	// Pages saved for another request shape are refused too.
	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, cacheSourceFile), []byte("http://127.0.0.1:9\nrelease browse with labels: artist inc=labels; limit=25\n"), 0o644))
	_, err = openPageCache(other, "http://127.0.0.1:9", io.Discard)
	assert.Error(t, err)
}

// A directory that holds anything but has no SOURCE file was not made by
// this command, and is refused before anything is written to it.
func TestPageCache_RefusesAForeignDirectory(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("mine"), 0o644))
	_, err := openPageCache(dir, "http://127.0.0.1:9", io.Discard)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "did not make it")
	assert.NoFileExists(t, filepath.Join(dir, cacheSourceFile))
}

// A SOURCE temporary file left by a run killed while opening the cache does
// not make the directory foreign.
func TestPageCache_AcceptsALeftoverSourceTemp(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, cacheSourceFile+".123456.tmp"), []byte("http://127.0.0.1:9\n"), 0o644))
	_, err := openPageCache(dir, "http://127.0.0.1:9", io.Discard)
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dir, cacheSourceFile))
}

// Where hard links fail, the SOURCE file is still created only once and
// whole.
func TestCreateFileExclusive_WithoutHardLinks(t *testing.T) {
	orig := linkFile
	t.Cleanup(func() { linkFile = orig })
	linkFile = func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: errors.ErrUnsupported}
	}
	path := filepath.Join(t.TempDir(), cacheSourceFile)
	require.NoError(t, createFileExclusive(path, []byte("first\n")))
	assert.ErrorIs(t, createFileExclusive(path, []byte("second\n")), os.ErrExist)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "first\n", string(raw))
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary file is left")
}

// forget drops one browse's pages and refuses anything outside the layout.
func TestPageCache_Forget(t *testing.T) {
	dir := t.TempDir()
	c := newTestCache(t, dir)
	calls := 0
	_, err := c.pages(browseByArtist, mbChelsea, countingSend(&calls, cacheTestBody, nil))(context.Background(), 0)
	require.NoError(t, err)
	require.NoError(t, c.forget(browseByArtist, mbChelsea))
	assert.NoDirExists(t, filepath.Join(dir, browseByArtist, mbChelsea))
	assert.FileExists(t, filepath.Join(dir, cacheSourceFile))
	assert.Error(t, c.forget("..", mbChelsea))
	assert.Error(t, c.forget(browseByArtist, "../.."))
}

// An id that is not a normalized MusicBrainz id never becomes a path.
func TestPageCache_RefusesIDsThatAreNotPathSafe(t *testing.T) {
	c := newTestCache(t, t.TempDir())
	calls := 0
	for _, id := range []string{"../../etc", strings.ToUpper(mbChelsea), "", mbChelsea + "/x"} {
		_, err := c.pages(browseByArtist, id, countingSend(&calls, cacheTestBody, nil))(context.Background(), 0)
		assert.Error(t, err, id)
	}
	assert.Zero(t, calls)
}

// A page that cannot be saved is errCacheUpdate, which stops the run.
func TestPageCache_WriteFailureIsErrCacheUpdate(t *testing.T) {
	dir := t.TempDir()
	c := newTestCache(t, dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, browseByArtist), []byte("a file where a directory goes"), 0o644))
	calls := 0
	_, err := c.pages(browseByArtist, mbChelsea, countingSend(&calls, cacheTestBody, nil))(context.Background(), 0)
	assert.ErrorIs(t, err, errCacheUpdate)
}
