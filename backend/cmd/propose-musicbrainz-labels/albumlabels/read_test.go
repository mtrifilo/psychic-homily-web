package albumlabels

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

const albumA = "fedcba00-0000-4000-8000-000000000001"

func report() *Report {
	r := &Report{DryRun: true, GeneratedAt: time.Now(), Database: "test", NewFromYear: 2026, Mapping: []Mapping{{LabelID: 1, Name: "Warp", IDs: []string{idA}}}}
	r.Download.ExportedAt = time.Now()
	r.Labels = []Label{{OurLabel: OurLabel{LabelID: 1, Name: "Warp"}, Decision: FromFile, Theirs: []string{idA}, Counts: LabelCounts{LabelLookedAt: LabelLookedAt{Today: 3, Supported: 3}}}}
	r.Counts.Releases = 9
	missing := func(id uint, position Position, first, ours string) Missing {
		return Missing{Release: Release{ReleaseID: id, Title: "Split", ReleaseGroupID: albumA, CreditedHere: []CreditedArtist{{ArtistID: 7}}}, Label: r.Labels[0].OurLabel, Decision: FromFile, Position: position,
			Evidence: Evidence{ReleaseGroupID: albumA, Labels: []string{idA}, Earliest: first, OnLabelFrom: ours}}
	}
	r.Proposed = []Missing{missing(1, First, "2001", "2001"), missing(2, First, "", "")}
	r.Unclear = []Missing{missing(3, Unclear, "2001-05-02", "2001"), missing(4, Unclear, "2001", ""), missing(5, Unclear, "", "")}
	r.Reissues = []Missing{missing(6, Later, "2001-05-02", "2001-05-03"), missing(7, Later, "2001", "2002")}
	return r
}

func finished(edit func(*Report)) *Report {
	r := report()
	edit(r)
	r.Count()
	r.Sample = DrawSample(r.Proposed, r.NewFromYear)
	return r
}

func readReport(t *testing.T, r *Report, edit func(string) string) (*Report, error) {
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "report.json")
	require.NoError(t, os.WriteFile(path, []byte(edit(string(raw))), 0o600))
	return Read(path)
}

func asIs(s string) string { return s }

func TestIn(t *testing.T) {
	r, err := readReport(t, finished(func(*Report) {}), asIs)
	require.NoError(t, err)
	ids := map[Group][]uint{}
	for _, g := range Groups {
		for _, m := range r.In(g) {
			ids[g] = append(ids[g], m.ReleaseID)
		}
	}
	assert.Equal(t, map[Group][]uint{EarliestPressing: {1, 2}, OrderUnclearSameYear: {3}, LaterPressingSameYear: {6}}, ids)
	assert.Empty(t, r.In("later_pressing_only"))
	assert.Equal(t, []int{len(r.In(OrderUnclearSameYear)), len(r.In(LaterPressingSameYear))}, []int{r.Counts.UnclearSameYear, r.Counts.SameYear})
}

func TestRead(t *testing.T) {
	first := func(edit func(*Missing)) *Report { return finished(func(r *Report) { edit(&r.Proposed[0]) }) }
	after := func(edit func(*Report)) *Report {
		r := finished(func(*Report) {})
		edit(r)
		return r
	}
	for want, r := range map[string]*Report{
		"it does not say when":           finished(func(r *Report) { r.Database = "" }),
		"it is there twice":              finished(func(r *Report) { r.Unclear[0].ReleaseID = 1 }),
		"names no album":                 first(func(m *Missing) { m.ReleaseID = 0 }),
		"does not agree with the report": first(func(m *Missing) { m.Decision = OnlyCandidate }),
		"reasons to be held back":        first(func(m *Missing) { m.Reasons = []Reason{NoSafeArtist} }),
		"which artists the album has":    first(func(m *Missing) { m.CreditedHere = nil }),
		"no MusicBrainz label puts it":   first(func(m *Missing) { m.Evidence.Labels = nil }),
		"is not the one of ours":         first(func(m *Missing) { m.Evidence.Labels = []string{idB} }),
		"is no MusicBrainz id":           first(func(m *Missing) { m.ReleaseGroupID = strings.ToUpper(albumA) }),
		`its position is "unclear"`:      first(func(m *Missing) { m.Position = Unclear }),
		"held back without a reason":     after(func(r *Report) { r.Held = []Missing{{Label: r.Labels[0].OurLabel}} }),
		"its mapping is not that":        after(func(r *Report) { r.Mapping = nil }),
		"its sample has a verdict":       after(func(r *Report) { r.Sample.Rows[1].Verdict = "wrong" }),
		"its sample is not the one":      after(func(r *Report) { r.Sample.Rows = r.Sample.Rows[:1] }),
		"its counts do not match":        after(func(r *Report) { r.Counts.SameYear++ }),
	} {
		_, err := readReport(t, r, asIs)
		assert.ErrorContains(t, err, want)
	}
	_, err := readReport(t, after(func(r *Report) { r.Labels[0].Counts.Proposed++ }), asIs)
	assert.ErrorContains(t, err, "its counts do not match", "those of a label")
	_, err = readReport(t, finished(func(*Report) {}), func(s string) string { return strings.Replace(s, `"dry_run"`, `"extra":1,"dry_run"`, 1) })
	assert.ErrorContains(t, err, "is not a report of propose-musicbrainz-labels")
}
