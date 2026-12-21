package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"psychic-homily-backend/internal/services/catalog"
)

// playlistFetcher returns the plays KEXP files under one broadcast.
// *catalog.KEXPProvider implements it; each of its requests waits on the
// provider's own rate limiter.
type playlistFetcher interface {
	FetchPlaylist(episodeExternalID string) ([]catalog.RadioPlayImport, error)
}

// fetchStats counts the playlist fetches the plan step made.
type fetchStats struct {
	// Fetched counts FetchPlaylist calls made, Failed those that returned an
	// error. Each call makes one broadcast detail request and one or more
	// plays page requests.
	Fetched int `json:"playlist_fetches_made"`
	Failed  int `json:"playlist_fetches_failed"`
	// FromCache counts broadcasts answered from the cache directory.
	FromCache int `json:"playlist_answers_from_cache"`
	// NotFetchable counts episodes with no numeric KEXP broadcast id.
	NotFetchable int `json:"episodes_without_kexp_broadcast_id"`
}

// kexpBroadcastIDPattern is the shape of a KEXP broadcast id: digits only, so
// it is safe both in the request path and as a cache file name.
var kexpBroadcastIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)

// cachedAnswer is one broadcast's successful answer as stored in the cache
// directory, one file per broadcast id.
type cachedAnswer struct {
	ExternalID string   `json:"external_id"`
	PlayIDs    []string `json:"play_ids"`
}

// answerCache stores answers that list at least one play. A re-run fetches
// again every broadcast whose fetch failed or answered empty (a 404, a
// broadcast with no start_time, or no plays), so a transient empty answer is
// not kept.
type answerCache struct {
	dir string
}

func newAnswerCache(dir string) (*answerCache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating cache directory %s: %w", dir, err)
	}
	return &answerCache{dir: dir}, nil
}

func (c *answerCache) path(externalID string) string {
	return filepath.Join(c.dir, externalID+".json")
}

// load returns the cached answer for externalID. ok is false when there is no
// usable entry; an unreadable or mismatched entry is reported in err and the
// broadcast is fetched again.
func (c *answerCache) load(externalID string) (ids map[string]bool, ok bool, err error) {
	raw, err := os.ReadFile(c.path(externalID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var entry cachedAnswer
	if err := json.Unmarshal(raw, &entry); err != nil {
		return nil, false, fmt.Errorf("parsing cache entry %s: %w", c.path(externalID), err)
	}
	if entry.ExternalID != externalID {
		return nil, false, fmt.Errorf("cache entry %s names broadcast %q", c.path(externalID), entry.ExternalID)
	}
	ids = make(map[string]bool, len(entry.PlayIDs))
	for _, id := range entry.PlayIDs {
		ids[id] = true
	}
	return ids, true, nil
}

// store writes the answer through a temporary file and a rename, so an
// interrupted run never leaves a partial entry under the final name.
func (c *answerCache) store(externalID string, ids map[string]bool) error {
	entry := cachedAnswer{ExternalID: externalID, PlayIDs: make([]string, 0, len(ids))}
	for id := range ids {
		entry.PlayIDs = append(entry.PlayIDs, id)
	}
	sort.Strings(entry.PlayIDs)
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.dir, externalID+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(raw)
	if werr == nil {
		werr = tmp.Sync()
	}
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), c.path(externalID))
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("writing cache entry for broadcast %s: %w", externalID, werr)
	}
	return nil
}

// fetchAnswers asks KEXP, one broadcast at a time, which plays it files under
// each episode in episodeIDs, reusing cached answers. An empty answer counts
// as an answer for this run. A failed fetch leaves
// the episode with no answer and the run goes on; a cache write failure stops
// the run, since a long plan must be resumable.
func fetchAnswers(episodeIDs []uint, episodes map[uint]episodeInfo, fetcher playlistFetcher, cache *answerCache, progress io.Writer) (map[uint]episodeAnswer, fetchStats, error) {
	var stats fetchStats
	answers := make(map[uint]episodeAnswer, len(episodeIDs))
	byBroadcast := map[string]episodeAnswer{}

	for i, id := range episodeIDs {
		ext := episodes[id].ExternalID
		prefix := fmt.Sprintf("[%d/%d] episode %d", i+1, len(episodeIDs), id)
		if !kexpBroadcastIDPattern.MatchString(ext) {
			stats.NotFetchable++
			answers[id] = episodeAnswer{NotFetchable: true}
			_, _ = fmt.Fprintf(progress, "%s: no KEXP broadcast id (%q), not fetched\n", prefix, ext)
			continue
		}
		if a, seen := byBroadcast[ext]; seen {
			answers[id] = a
			continue
		}

		ids, ok, err := cache.load(ext)
		if err != nil {
			_, _ = fmt.Fprintf(progress, "%s: ignoring cache entry: %v\n", prefix, err)
		}
		if ok {
			stats.FromCache++
			a := episodeAnswer{Answered: true, PlayIDs: ids}
			answers[id], byBroadcast[ext] = a, a
			_, _ = fmt.Fprintf(progress, "%s (KEXP %s): %d plays (cached)\n", prefix, ext, len(ids))
			continue
		}

		stats.Fetched++
		plays, err := fetcher.FetchPlaylist(ext)
		if err != nil {
			stats.Failed++
			a := episodeAnswer{}
			answers[id], byBroadcast[ext] = a, a
			_, _ = fmt.Fprintf(progress, "%s (KEXP %s): FETCH FAILED: %v\n", prefix, ext, err)
			continue
		}
		ids = make(map[string]bool, len(plays))
		for _, p := range plays {
			if p.ProviderPlayID != nil && *p.ProviderPlayID != "" {
				ids[*p.ProviderPlayID] = true
			}
		}
		if len(ids) > 0 {
			if err := cache.store(ext, ids); err != nil {
				return nil, stats, err
			}
		}
		a := episodeAnswer{Answered: true, PlayIDs: ids}
		answers[id], byBroadcast[ext] = a, a
		_, _ = fmt.Fprintf(progress, "%s (KEXP %s): %d plays\n", prefix, ext, len(ids))
	}
	return answers, stats, nil
}
