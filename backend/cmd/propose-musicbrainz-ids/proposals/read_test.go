package proposals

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
	linkID   = "70000000-0000-4000-8000-000000000001"
	factID   = "70000000-0000-4000-8000-000000000002"
	sharedID = "70000000-0000-4000-8000-000000000003"
)

func proposal(mbid string, inFavour, against []string) *Candidate {
	list := func(kinds []string) []Evidence {
		out := []Evidence{}
		for _, k := range kinds {
			out = append(out, Evidence{Kind: k, Text: "because"})
		}
		return out
	}
	return &Candidate{MBID: mbid, Name: "Name", For: list(inFavour), Against: list(against), NotCounted: list(nil), Links: []string{}}
}

func entryOf(id uint, outcome string, tier int, proposed *Candidate) Entry {
	return Entry{ArtistID: id, Name: "Name", Outcome: outcome, Tier: tier, Proposed: proposed, SameName: []Candidate{}, OtherName: []Candidate{}}
}

func valid() *Report {
	r := &Report{DryRun: true, GeneratedAt: time.Now(), Database: "a database", Artists: []Entry{
		entryOf(1, OutcomeProposed, TierLink, proposal(linkID, []string{ForLink}, nil)),
		entryOf(2, OutcomeProposed, TierFact, proposal(factID, []string{ForSharedBill}, []string{AgainstEnded})),
		entryOf(3, OutcomeNameOnly, TierName, proposal(sharedID, nil, []string{AgainstProposed})),
		entryOf(4, OutcomeNameOnly, TierName, proposal(sharedID, nil, []string{AgainstProposed})),
		entryOf(5, OutcomeNoMatch, 0, nil),
	}}
	r.Download.ExportedAt = time.Now()
	r.Sample.Entries = []SampledEntry{{Entry: r.Artists[0]}, {Entry: r.Artists[1]}}
	r.Counts = Counts{Artists: 5, NoMatch: 1, Tiers: []TierCount{{Tier: 1, Artists: 1}, {Tier: 2, Artists: 1, WithAgainst: 1}, {Tier: 3, Artists: 2, WithAgainst: 2}}}
	return r
}

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "proposals.json")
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
	assert.Len(t, r.Artists, 5)
}

func TestRead_RefusesContradictions(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(*Report)
		wantErr string
	}{
		"not a dry run":                        {func(r *Report) { r.DryRun = false }, "does not say when"},
		"no database":                          {func(r *Report) { r.Database = "" }, "does not say when"},
		"no download":                          {func(r *Report) { r.Download.ExportedAt = time.Time{} }, "does not say when"},
		"no artists":                           {func(r *Report) { r.Artists = nil }, "no artists"},
		"an artist twice":                      {func(r *Report) { r.Artists[4].ArtistID = 1 }, "artist 1 has two entries"},
		"an artist without an id":              {func(r *Report) { r.Artists[4].ArtistID = 0 }, "names no artist"},
		"an artist without a name":             {func(r *Report) { r.Artists[4].Name = " " }, "names no artist"},
		"an id twice, one unmarked":            {func(r *Report) { r.Artists[0].Proposed.MBID = sharedID }, "is proposed for 3 artists, and artist 1"},
		"an id that is no UUID":                {func(r *Report) { r.Artists[0].Proposed.MBID = linkID[1:] }, "is not a MusicBrainz id"},
		"an id with space around it":           {func(r *Report) { r.Artists[0].Proposed.MBID = linkID + " " }, "is not a MusicBrainz id"},
		"an id in capitals":                    {func(r *Report) { r.Artists[0].Proposed.MBID = "A" + linkID[1:] }, "is not a MusicBrainz id"},
		"a tier the outcome lacks":             {func(r *Report) { r.Artists[2].Tier = TierFact }, "contradict each other"},
		"an outcome the tier lacks":            {func(r *Report) { r.Artists[2].Outcome = OutcomeProposed }, "contradict each other"},
		"a proposal without a tier":            {func(r *Report) { r.Artists[4].Proposed = proposal(factID, nil, nil) }, "contradict each other"},
		"a tier without a proposal":            {func(r *Report) { r.Artists[0].Proposed = nil }, "contradict each other"},
		"an unknown outcome":                   {func(r *Report) { r.Artists[4].Outcome = "sure" }, "unknown outcome"},
		"tier 1 without a link":                {func(r *Report) { r.Artists[0].Proposed.For[0].Kind = ForSharedBill }, "does not fit tier 1"},
		"tier 2 without a fact":                {func(r *Report) { r.Artists[1].Proposed.For = []Evidence{} }, "does not fit tier 2"},
		"tier 2 with a rival":                  {func(r *Report) { r.Artists[1].SameName = []Candidate{*proposal(linkID, nil, nil)} }, "does not fit tier 2"},
		"tier 3 with a fact":                   {func(r *Report) { r.Artists[2].Proposed.For = r.Artists[1].Proposed.For }, "does not fit tier 3"},
		"evidence against missing":             {func(r *Report) { r.Artists[0].Proposed.Against = nil }, "a list of evidence"},
		"a rival's list missing":               {func(r *Report) { r.Artists[0].SameName = []Candidate{{MBID: factID}} }, "a list of evidence"},
		"candidates missing":                   {func(r *Report) { r.Artists[4].SameName = nil }, "a list of candidates"},
		"evidence of an unknown kind":          {func(r *Report) { r.Artists[1].Proposed.Against[0].Kind = "odd" }, `"odd"`},
		"evidence in the wrong list":           {func(r *Report) { r.Artists[1].Proposed.NotCounted = r.Artists[1].Proposed.Against }, "in the wrong list"},
		"evidence against taken out":           {func(r *Report) { r.Artists[1].Proposed.Against = []Evidence{} }, "counts for tier 2"},
		"an entry taken out":                   {func(r *Report) { r.Artists = r.Artists[:4] }, "counts 5 artists"},
		"no sample":                            {func(r *Report) { r.Sample.Entries = nil }, "its sample has 0 entries, not 2"},
		"an entry was taken out of the sample": {func(r *Report) { r.Sample.Entries = r.Sample.Entries[1:] }, "its sample has 1 entries, not 2"},
		"an artist is in the sample twice":     {func(r *Report) { r.Sample.Entries[1] = r.Sample.Entries[0] }, "artist 1 is in the sample twice"},
		"the sample was corrected": {func(r *Report) {
			r.Sample.Entries[0].Proposed = proposal(linkID, []string{ForLink}, []string{AgainstLink})
		}, "artist 1 is not the same in the sample"},
		"the sample has another artist": {func(r *Report) { r.Sample.Entries[0].ArtistID = 9 }, "artist 9 is not the same in the sample"},
		"counts for a tier are missing": {func(r *Report) { r.Counts.Tiers = r.Counts.Tiers[:2] }, "in 2 tiers"},
	} {
		t.Run(name, func(t *testing.T) {
			r := valid()
			tc.change(r)
			_, err := Read(write(t, encode(t, r)))
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestRead_RefusesUnknownShapes(t *testing.T) {
	doc := encode(t, valid())
	for name, content := range map[string]string{
		"empty":                   "",
		"another document":        `{"removed_artist_labels": []}`,
		"an unknown field":        strings.Replace(doc, `"evidence_against"`, `"evidence_opposed"`, 1),
		"something after the end": doc + `{}`,
		"a field twice":           strings.Replace(doc, `"evidence_against":`, `"Evidence_Against":[],"evidence_against":`, 1),
		"cut off":                 doc[:len(doc)-10],
	} {
		_, err := Read(write(t, content))
		require.ErrorContains(t, err, "is not a proposals file", name)
	}
	_, err := Read(filepath.Join(t.TempDir(), "none.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
