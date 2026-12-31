package fills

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
	firstID  = "abcdef00-0000-4000-8000-000000000001"
	secondID = "abcdef00-0000-4000-8000-000000000002"
	thirdID  = "abcdef00-0000-4000-8000-000000000003"
)

func entryOf(artist uint, mbid string) Entry {
	return Entry{ArtistID: artist, Name: "Name", MusicBrainz: MusicBrainz{ID: mbid}, Contradictions: []Contradiction{}, Agrees: []string{}, NotCompared: []string{},
		Links: []Link{}, Place: Place{Status: Set}}
}

func link(field, value string) Link { return Link{Field: field, Status: Proposed, Value: value} }

// valid has a proposed link, a proposed place, and a contradicted artist.
func valid() *Report {
	r := &Report{DryRun: true, GeneratedAt: time.Now(), Database: "a database"}
	r.Download.ExportedAt = time.Now()
	withLink, withPlace, contradicted := entryOf(1, firstID), entryOf(2, secondID), entryOf(3, thirdID)
	withLink.Links = []Link{link("instagram", "https://instagram.com/one"), {Field: "twitter", Status: None}}
	withPlace.Place = Place{Status: Proposed, City: "Paris", Country: "France"}
	contradicted.Contradictions = []Contradiction{{Kind: "bandcamp", Text: "another"}}
	contradicted.Links = []Link{{Field: "instagram", Status: Contradicted}}
	r.Artists = []Entry{withLink, withPlace, contradicted}
	seal(r)
	return r
}

// seal makes the counts and the sample follow from the entries.
func seal(r *Report) {
	r.Counts = Count(r.Artists, r.LeftOut)
	r.Sample.Entries = nil
	for _, e := range r.Artists {
		if e.HasProposal() {
			r.Sample.Entries = append(r.Sample.Entries, SampledEntry{Entry: e})
		}
	}
}

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fills.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func encode(t *testing.T, r *Report) string {
	t.Helper()
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	return string(raw)
}

func TestRead(t *testing.T) {
	r, err := Read(write(t, encode(t, valid())))
	require.NoError(t, err)
	assert.Len(t, r.Artists, 3)
}

// Each entry is wrong in itself, while the counts and the sample agree with it.
func TestRead_RefusesAnEntry(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(*Report)
		wantErr string
	}{
		"no artist id":                  {func(r *Report) { r.Artists[0].ArtistID = 0 }, "names no artist"},
		"no name":                       {func(r *Report) { r.Artists[0].Name = " " }, "names no artist"},
		"an artist twice":               {func(r *Report) { r.Artists[1].ArtistID = 1 }, "artist 1 has two entries"},
		"one id for two artists":        {func(r *Report) { r.Artists[1].MusicBrainz.ID = firstID }, "have one MusicBrainz id"},
		"no MusicBrainz id":             {func(r *Report) { r.Artists[0].MusicBrainz.ID = "" }, "is not a MusicBrainz id"},
		"an id in capitals":             {func(r *Report) { r.Artists[0].MusicBrainz.ID = strings.ToUpper(firstID) }, "is not a MusicBrainz id"},
		"no list of contradictions":     {func(r *Report) { r.Artists[0].Contradictions = nil }, "a list is missing"},
		"no list of links":              {func(r *Report) { r.Artists[1].Links = nil }, "a list is missing"},
		"contradicted, with a proposal": {func(r *Report) { r.Artists[2].Links[0] = link("instagram", "https://instagram.com/three") }, "contradicted and has a proposal"},
		"an unknown field":              {func(r *Report) { r.Artists[0].Links[0].Field = "website " }, "unknown or there twice"},
		"a field twice":                 {func(r *Report) { r.Artists[0].Links[1].Field = "instagram" }, "unknown or there twice"},
		"proposed without a value":      {func(r *Report) { r.Artists[0].Links[0].Value = "" }, `has status "proposed" and value ""`},
		"a value that is not proposed":  {func(r *Report) { r.Artists[0].Links[1].Value = "https://twitter.com/one" }, `has status "none"`},
		"a link with space around it":   {func(r *Report) { r.Artists[0].Links[0].Value += " " }, "space around it"},
		"a link the API refuses":        {func(r *Report) { r.Artists[0].Links[0].Value = "javascript:alert(1)" }, ""},
		"a link of another platform":    {func(r *Report) { r.Artists[0].Links[0].Value = "https://example.com/one" }, ""},
		"a link that leads elsewhere": {func(r *Report) {
			r.Artists[0].Links[0] = link("facebook", "https://l.facebook.com/l.php?u=https%3A%2F%2Fluna.example")
		}, "a query or a fragment"},
		"a host without profiles":      {func(r *Report) { r.Artists[0].Links[0] = link("facebook", "https://l.facebook.com/luna") }, "the page of nobody"},
		"one page for two artists":     {func(r *Report) { r.Artists[1].Links = []Link{link("instagram", "https://www.instagram.com/ONE/")} }, "is proposed for the artists 1 and 2"},
		"a place that is not proposed": {func(r *Report) { r.Artists[1].Place.Status = None }, `a place with status "none"`},
		"a place without a country":    {func(r *Report) { r.Artists[1].Place.Country = "" }, "without a country"},
		"a place with space around it": {func(r *Report) { r.Artists[1].Place.City = "Paris " }, "space around it"},
		"a state that is too long":     {func(r *Report) { r.Artists[1].Place.State = "Ile-de-France" }, "too long to store"},
	} {
		t.Run(name, func(t *testing.T) {
			r := valid()
			tc.change(r)
			if r.Artists[0].Links[0].Field != "website " {
				seal(r) // which cannot count an unknown field
			}
			_, err := Read(write(t, encode(t, r)))
			require.ErrorContains(t, err, "is not a report to trust")
			require.ErrorContains(t, err, tc.wantErr)
			assert.NotContains(t, err.Error(), "counts do not match")
			assert.NotContains(t, err.Error(), "sample")
		})
	}
}

func TestRead_RefusesAReportThatWasChanged(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(*Report)
		wantErr string
	}{
		"not a dry run":              {func(r *Report) { r.DryRun = false }, "does not say when"},
		"no database":                {func(r *Report) { r.Database = "" }, "does not say when"},
		"no download":                {func(r *Report) { r.Download.ExportedAt = time.Time{} }, "does not say when"},
		"no artists":                 {func(r *Report) { r.Artists = nil }, "no artists"},
		"an entry taken out":         {func(r *Report) { r.Artists = r.Artists[:2] }, "counts do not match"},
		"a mark taken off":           {func(r *Report) { r.Artists[1].Place.Birthplace = true }, "counts do not match"},
		"a verdict":                  {func(r *Report) { r.Sample.Entries[0].Verdict = "wrong" }, "verdict filled in"},
		"a link corrected there":     {func(r *Report) { r.Sample.Entries[0].Links = []Link{link("instagram", "https://instagram.com/uno")} }, "not the same in the sample"},
		"a sample entry taken out":   {func(r *Report) { r.Sample.Entries = r.Sample.Entries[:1] }, "1 entries, not 2"},
		"a sample entry there twice": {func(r *Report) { r.Sample.Entries[1] = r.Sample.Entries[0] }, "in the sample twice"},
	} {
		t.Run(name, func(t *testing.T) {
			r := valid()
			tc.change(r)
			_, err := Read(write(t, encode(t, r)))
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
	_, err := Read(write(t, strings.Replace(encode(t, valid()), `"dry_run"`, `"dry"`, 1)))
	assert.ErrorContains(t, err, "is not a report of propose-musicbrainz-fills")
}
