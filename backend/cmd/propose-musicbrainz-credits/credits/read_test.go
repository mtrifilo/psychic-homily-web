package credits

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	artistID = "abcdef00-0000-4000-8000-000000000001"
	albumID  = "fedcba00-0000-4000-8000-000000000001"
)

func report() *Report {
	show := time.Now()
	r := &Report{DryRun: true, GeneratedAt: time.Now(), Database: "test", Held: []Credit{}}
	r.Download.ExportedAt = time.Now()
	for n := uint(1); n <= 2; n++ {
		r.Proposed = append(r.Proposed, Credit{Album: Album{ReleaseID: n, Title: "Split", ReleaseGroupID: albumID}, Artist: Artist{ArtistID: 7, Name: "Moon", MBID: artistID, NextShow: &show},
			Role: "main", Word: "&", MusicBrainz: MusicBrainz{ReleaseGroupID: albumID, ArtistID: artistID, SecondaryTypes: []string{}},
			CreditedNow: []CreditedNow{{ArtistID: 8, Name: "Sun", Roles: []string{"main"}}}})
	}
	return r
}

func read(t *testing.T, r *Report, edit func(string) string) error {
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "report.json")
	require.NoError(t, os.WriteFile(path, []byte(edit(string(raw))), 0o600))
	_, err = Read(path)
	return err
}

func asIs(s string) string { return s }

func TestRead(t *testing.T) {
	finished := func(edit func(*Report)) *Report {
		r := report()
		edit(r)
		Count(r)
		r.Sample = DrawSample(r.Proposed, SampleSize)
		return r
	}
	first := func(edit func(*Credit)) *Report { return finished(func(r *Report) { edit(&r.Proposed[0]) }) }
	require.NoError(t, read(t, finished(func(*Report) {}), asIs))

	for want, r := range map[string]*Report{
		"it does not say when":      finished(func(r *Report) { r.Database = "" }),
		"it proposes nothing":       finished(func(r *Report) { r.Proposed = nil }),
		"it is proposed twice":      first(func(c *Credit) { c.Album.ReleaseID = 2 }),
		"names no album":            first(func(c *Credit) { c.Album.ReleaseID = 0 }),
		"reasons to be held back":   first(func(c *Credit) { c.Reasons = []Reason{NoID} }),
		`the role "" is never`:      first(func(c *Credit) { c.Role = "" }),
		"on a compilation":          first(func(c *Credit) { c.Album.Type = "compilation" }),
		"a compilation is never":    first(func(c *Credit) { c.MusicBrainz.SecondaryTypes = []string{"Compilation"} }),
		"back without a reason":     func() *Report { r := finished(func(*Report) {}); r.Held = []Credit{{}}; return r }(),
		"such a credit is never":    first(func(c *Credit) { c.MusicBrainz.ByNameOnly = true }),
		"the album has no artist":   first(func(c *Credit) { c.CreditedNow = nil }),
		"is no MusicBrainz id":      first(func(c *Credit) { c.Artist.MBID = strings.ToUpper(artistID) }),
		"has the artist already":    first(func(c *Credit) { c.CreditedNow[0].ArtistID = 7 }),
		"its sample has a verdict":  func() *Report { r := finished(func(*Report) {}); r.Sample.Credits[1].Verdict = "wrong"; return r }(),
		"its sample is not the one": func() *Report { r := finished(func(*Report) {}); r.Sample.Credits = r.Sample.Credits[:1]; return r }(),
		"its counts do not match":   func() *Report { r := finished(func(*Report) {}); r.Counts.Proposed.Credits++; return r }(),
	} {
		assert.ErrorContains(t, read(t, r, asIs), want)
	}
	assert.ErrorContains(t, read(t, finished(func(*Report) {}), func(s string) string { return strings.Replace(s, `"dry_run"`, `"extra":1,"dry_run"`, 1) }), "is not a report of propose-musicbrainz-credits")
}
