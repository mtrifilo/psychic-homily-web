package labelreport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func label(id, name, typ string) PressingLabel {
	return PressingLabel{LabelID: id, Name: name, Type: typ}
}

// Text from MusicBrainz reaches the terminal with its unprintable characters
// replaced, so a name cannot carry a terminal escape.
func TestPrintReplacesUnprintableText(t *testing.T) {
	r := Build(Input{
		Artists: []Artist{{ID: 1, Name: "A"}},
		Albums:  []Album{{ReleaseID: 1, ArtistIDs: []uint{1}}},
		Lookups: map[uint]AlbumLookup{1: {Lookup: LookupArtistBrowse, Pressings: []Pressing{
			pressing("p", "Official\x1b[2J", nil, label("l-esc", "Evil\x1b]0;title\x07 Records", "Imprint\x1b[31m")),
		}}},
	})
	var out bytes.Buffer
	Print(&out, r)
	assert.NotContains(t, out.String(), "\x1b")
	assert.NotContains(t, out.String(), "\x07")
	assert.Contains(t, out.String(), "Evil\uFFFD]0;title\uFFFD Records")

	assert.Equal(t, "\u6771\u4eac\u3000Records\u00a0Ltd", printable("\u6771\u4eac\u3000Records\u00a0Ltd"), "ideographic and no-break spaces are kept")
	assert.Equal(t, "a\uFFFDb", printable("a\u202Eb"), "a bidirectional override is replaced")
}

// An album whose only labels are bracketed placeholders is counted apart.
func TestBuild_CountsAlbumsWithOnlyBracketedLabels(t *testing.T) {
	r := Build(Input{
		Artists: []Artist{{ID: 1}},
		Albums:  []Album{{ReleaseID: 1, ArtistIDs: []uint{1}}, {ReleaseID: 2, ArtistIDs: []uint{1}}},
		Lookups: map[uint]AlbumLookup{
			1: {Lookup: LookupArtistBrowse, Pressings: []Pressing{pressing("a", "Official", nil, label("l-none", "[no label]", ""))}},
			2: {Lookup: LookupArtistBrowse, Pressings: []Pressing{
				pressing("b", "Official", nil, label("l-none", "[no label]", "")),
				pressing("c", "Official", nil, label("l-real", "Real", "")),
			}},
		},
	})
	assert.Equal(t, 2, r.Albums.WithLabel)
	assert.Equal(t, 1, r.Albums.WithOnlyBracketedLabels)
}

func pressing(id, status string, credits []string, labels ...PressingLabel) Pressing {
	p := Pressing{ReleaseID: id, Status: status, Labels: labels}
	for _, c := range credits {
		p.Credits = append(p.Credits, Credit{Name: c, ArtistName: c})
	}
	return p
}

var (
	sargent = label("l-sargent", "Sargent House", "Original Production")
	daymare = label("l-daymare", "Daymare Recordings", "Original Production")
	bella   = label("l-bella", "Bella Union", "Original Production")
	sacred  = label("l-sacred", "Sacred Bones Records", "Original Production")
	nolabel = label("l-nolabel", "[no label]", "")
	self    = label("l-self", "Chelsea Wolfe", "")
	distrib = label("l-distrib", "3245973 Records DK", "Distributor")
)

// fixtureInput is five albums by three artists: pressings that agree,
// disagree with and without a majority, a label only on a promotion, a joint
// credit, odd names, an album MusicBrainz does not know, a failed lookup and
// one not looked up.
func fixtureInput() Input {
	cw, mn := []string{"Chelsea Wolfe"}, []string{"Marissa Nadler"}
	return Input{
		Run: RunStats{ArtistsWithMBID: 3, CoveredArtistIDs: []uint{1, 2, 3}},
		Artists: []Artist{
			{ID: 1, Name: "Chelsea Wolfe"}, {ID: 2, Name: "Emma Ruth Rundle"}, {ID: 3, Name: "Marissa Nadler"},
		},
		Albums: []Album{
			{ReleaseID: 10, ReleaseGroupID: "rg-hiss", ArtistIDs: []uint{1}, LabelIDsHere: []uint{7}},
			{ReleaseID: 11, ReleaseGroupID: "rg-self", ArtistIDs: []uint{1}},
			{ReleaseID: 20, ReleaseGroupID: "rg-chambers", ArtistIDs: []uint{2}},
			{ReleaseID: 21, ReleaseGroupID: "rg-unknown", ArtistIDs: []uint{2}},
			{ReleaseID: 30, ReleaseGroupID: "rg-crimes", ArtistIDs: []uint{3}},
			{ReleaseID: 31, ReleaseGroupID: "rg-split", ArtistIDs: []uint{3, 1}},
			{ReleaseID: 32, ReleaseGroupID: "rg-failed", ArtistIDs: []uint{3}},
			{ReleaseID: 33, ReleaseGroupID: "rg-later", ArtistIDs: []uint{3}},
		},
		Labels: []LabelHere{{ID: 7, Name: "  sargent HOUSE "}, {ID: 8, Name: "Not On MusicBrainz"}},
		Lookups: map[uint]AlbumLookup{
			// Disagree; Sargent House on 4 of 5: a majority.
			10: {Lookup: LookupArtistBrowse, Pressings: []Pressing{
				pressing("a", "Official", cw, sargent), pressing("b", "Official", cw, sargent),
				pressing("c", "Official", cw, daymare), pressing("d", "Official", cw, sargent),
				pressing("e", "Official", cw, sargent, sargent),
			}},
			// Self-named label and [no label] on one pressing; agree.
			11: {Lookup: LookupArtistBrowse, Pressings: []Pressing{
				pressing("f", "Official", cw, self, nolabel), pressing("g", "Official", cw, nolabel, self),
			}},
			// Found by the album browse, no label anywhere, joint credit.
			20: {Lookup: LookupAlbumBrowse, Pressings: []Pressing{
				pressing("h", "Official", []string{"Emma Ruth Rundle", "Thou"}),
			}},
			21: {Lookup: LookupAlbumBrowse},
			// Disagree two against two: no majority. Bella on a promotion.
			30: {Lookup: LookupArtistBrowse, Pressings: []Pressing{
				pressing("i", "Official", mn, sacred), pressing("j", "Official", mn, bella),
				pressing("k", "Promotion", mn, bella), pressing("l", "Official", mn, sacred),
				pressing("m", "Official", mn),
			}},
			// The only labelled pressing is a bootleg; a distributor name.
			31: {Lookup: LookupArtistBrowse, Pressings: []Pressing{
				pressing("n", "Bootleg", mn, distrib), pressing("o", "", mn),
			}},
			32: {Lookup: LookupFailed},
		},
	}
}

func TestBuild_AlbumCounts(t *testing.T) {
	r := Build(fixtureInput())
	assert.Equal(t, AlbumCounts{
		Covered: 8, WithLabel: 4, WithoutLabel: 1, NotFound: 1, Failed: 1, NotLookedUp: 1,
		FoundByArtistBrowse: 4, FoundByAlbumBrowse: 1, AlreadyLabelledHere: 1,
	}, r.Albums)
	assert.False(t, r.Partial)
	require.Len(t, r.AlbumDetail, 8)
	assert.Equal(t, LookupNotLookedUp, r.AlbumDetail[7].Lookup, "an album with no lookup is not looked up")
}

// An album taken from the artist browses may lack pressings when one of its
// artists was not browsed whole or has no MusicBrainz id; an album with both
// is counted once in the total.
func TestBuild_CountsAlbumsThatMayLackPressings(t *testing.T) {
	in := fixtureInput()
	in.Albums[0].ArtistsWithoutMBID = 1 // 10: no MusicBrainz id only
	in.Albums[5].ArtistsWithoutMBID = 2 // 31: both
	notWhole := func(id uint, artists ...uint) {
		l := in.Lookups[id]
		l.ArtistsNotBrowsedWhole = artists
		in.Lookups[id] = l
	}
	notWhole(31, 1)
	notWhole(30, 3)                     // 30: not browsed whole only
	in.Albums[2].ArtistsWithoutMBID = 1 // 20: album browse, not counted
	r := Build(in)
	assert.Equal(t, 3, r.Albums.FoundByArtistBrowseThatMayLackPressings)
	assert.Equal(t, 2, r.Albums.FoundByArtistBrowseWithArtistNotBrowsedWhole)
	assert.Equal(t, 2, r.Albums.FoundByArtistBrowseCreditingArtistWithoutMBID)

	var out bytes.Buffer
	Print(&out, r)
	for _, want := range []string{
		"though it may lack pressings crediting only another of its artists: 3\n",
		"of those, one of its artists was not browsed whole: 2\n",
		"of those, it also credits an artist with no MusicBrainz id: 2\n",
	} {
		assert.Contains(t, out.String(), want)
	}
}

func TestBuild_LabelsTypesAndBands(t *testing.T) {
	r := Build(fixtureInput())
	assert.Equal(t, 7, r.DistinctLabels)
	assert.Equal(t, []NamedCount{{"Original Production", 4}, {NoType, 2}, {"Distributor", 1}}, r.LabelsByType)
	// The distributor is on album 31, credited to artists 3 and 1.
	assert.Equal(t, []NamedCount{{"1", 6}, {"2 to 4", 1}, {"5 to 10", 0}, {"11 or more", 0}}, r.LabelsByArtistBand)

	require.Len(t, r.TopLabels, 7)
	assert.Equal(t, "l-distrib", r.TopLabels[0].ID, "most artists first")
	assert.Equal(t, LabelSummary{ID: "l-distrib", Name: "3245973 Records DK", Type: "Distributor", Artists: 2, Albums: 1}, r.TopLabels[0])
	sargent := labelDetail(t, r, "l-sargent")
	assert.Equal(t, 4, sargent.Pressings, "a label twice on one pressing counts that pressing once")
	assert.Equal(t, []uint{1}, sargent.ArtistIDs)
	assert.Equal(t, []uint{10}, sargent.AlbumIDs)
}

// labelDetail returns the label with id, failing the test when it is absent.
func labelDetail(t *testing.T, r Report, id string) LabelDetail {
	t.Helper()
	for _, l := range r.Labels {
		if l.ID == id {
			return l
		}
	}
	require.Failf(t, "label missing", "no label %s in the report", id)
	return LabelDetail{}
}

// oddNameGroup returns the labels the odd-name rule named rule found.
func oddNameGroup(t *testing.T, r Report, rule string) []LabelSummary {
	t.Helper()
	for _, g := range r.OddNames {
		if g.Rule == rule {
			return g.Labels
		}
	}
	require.Failf(t, "rule missing", "no odd-name rule %q in the report", rule)
	return nil
}

func TestBuild_TopLabelsAreBounded(t *testing.T) {
	in := Input{Lookups: map[uint]AlbumLookup{}}
	for i := 1; i <= TopLabelsByArtists+5; i++ {
		in.Albums = append(in.Albums, Album{ReleaseID: uint(i), ArtistIDs: []uint{uint(i)}})
		in.Lookups[uint(i)] = AlbumLookup{Lookup: LookupArtistBrowse, Pressings: []Pressing{
			pressing("p", "Official", nil, label(fmt.Sprintf("l-%03d", i), fmt.Sprintf("Label %03d", i), "")),
		}}
	}
	r := Build(in)
	assert.Len(t, r.TopLabels, TopLabelsByArtists)
	assert.Len(t, r.Labels, TopLabelsByArtists+5, "the JSON keeps every label")
	assert.Equal(t, "Label 001", r.TopLabels[0].Name, "ties ordered by name")
}

func TestBuild_NameMatchesAreExactAfterFoldingAndTrimming(t *testing.T) {
	r := Build(fixtureInput())
	require.Len(t, r.LabelsHere.Matches, 1)
	assert.Equal(t, uint(7), r.LabelsHere.Matches[0].Here.ID)
	assert.Equal(t, "l-sargent", r.LabelsHere.Matches[0].MusicBrainz[0].ID)
	assert.Equal(t, []LabelHere{{ID: 8, Name: "Not On MusicBrainz"}}, r.LabelsHere.Unmatched)
	assert.Equal(t, 6, r.LabelsHere.MusicBrainzLabelsUnmatched)

	in := fixtureInput()
	in.Labels = []LabelHere{{ID: 9, Name: "Sargent Hous"}, {ID: 10, Name: ""}}
	r = Build(in)
	assert.Empty(t, r.LabelsHere.Matches, "no near matches")
	assert.Len(t, r.LabelsHere.Unmatched, 2)
}

func TestBuild_OddNames(t *testing.T) {
	r := Build(fixtureInput())
	got := map[string][]string{}
	for _, g := range r.OddNames {
		for _, l := range g.Labels {
			got[g.Rule] = append(got[g.Rule], l.ID)
		}
	}
	assert.Equal(t, map[string][]string{
		OddBracketed:              {"l-nolabel"},
		OddArtistOwnName:          {"l-self"},
		OddDistributorPlaceholder: {"l-distrib"},
	}, got)

	for name, want := range map[string]bool{
		"3245973 Records": true, " 12345 records us ": true, "1234 Records": false, "4AD": false,
		"2000 Records": false, "12345 Recordings": false, "12345 Records USA": false,
	} {
		assert.Equal(t, want, distributorPlaceholderName.MatchString(trim(name)), name)
	}
}

func trim(s string) string { return string(bytes.TrimSpace([]byte(s))) }

func TestBuild_EmptyNameAndCreditedNameAreOdd(t *testing.T) {
	in := Input{
		Albums: []Album{{ReleaseID: 1, ArtistIDs: []uint{5}}},
		Lookups: map[uint]AlbumLookup{1: {Lookup: LookupArtistBrowse, Pressings: []Pressing{{
			ReleaseID: "p",
			Labels:    []PressingLabel{label("l-empty", "  ", ""), label("l-alias", "The Alias", "")},
			Credits:   []Credit{{Name: "The Alias", ArtistName: "Real Name"}},
		}}}},
	}
	r := Build(in)
	empty := oddNameGroup(t, r, OddEmpty)
	require.Len(t, empty, 1)
	assert.Equal(t, "l-empty", empty[0].ID)
	own := oddNameGroup(t, r, OddArtistOwnName)
	require.Len(t, own, 1)
	assert.Equal(t, "l-alias", own[0].ID)
}

func TestBuild_DisagreementStatusAndJointCredits(t *testing.T) {
	r := Build(fixtureInput())
	assert.Equal(t, Disagreement{Albums: 2, WithOneLabelOnMajority: 1}, r.PressingsDisagree)
	assert.Equal(t, []NamedCount{{"Official", 12}, {NoStatus, 1}, {"Bootleg", 1}, {"Promotion", 1}}, r.PressingsByStatus)
	assert.Equal(t, 1, r.AlbumsLosingLabelsIfOfficialOnly, "album 31's only label is on a bootleg")
	assert.Equal(t, 1, r.AlbumsWithJointCredits)
}

// Two albums sharing a release group are two albums, but their shared
// pressings count once by status and once per label.
func TestBuild_SharedReleaseGroupCountsPressingsOnce(t *testing.T) {
	shared := AlbumLookup{Lookup: LookupAlbumBrowse, Pressings: []Pressing{
		pressing("x", "Official", nil, sargent), pressing("y", "Official", nil, sargent), pressing("z", "Promotion", nil, sargent),
	}}
	r := Build(Input{
		Albums:  []Album{{ReleaseID: 1, ReleaseGroupID: "rg", ArtistIDs: []uint{1}}, {ReleaseID: 2, ReleaseGroupID: "rg", ArtistIDs: []uint{2}}},
		Lookups: map[uint]AlbumLookup{1: shared, 2: shared},
	})
	assert.Equal(t, 2, r.Albums.WithLabel)
	assert.Equal(t, []NamedCount{{"Official", 2}, {"Promotion", 1}}, r.PressingsByStatus)
	require.Len(t, r.Labels, 1)
	assert.Equal(t, 3, r.Labels[0].Pressings)
	assert.Equal(t, []uint{1, 2}, r.Labels[0].AlbumIDs)
}

// A label named after a credited artist outside the covered set is still an
// artist's own name.
func TestBuild_OwnNameUsesEveryCreditedArtist(t *testing.T) {
	r := Build(Input{
		Artists:     []Artist{{ID: 1, Name: "Covered"}},
		ArtistNames: map[uint]string{1: "Covered", 2: "Beyond The Limit"},
		Albums:      []Album{{ReleaseID: 1, ArtistIDs: []uint{1, 2}}},
		Lookups: map[uint]AlbumLookup{1: {Lookup: LookupArtistBrowse, Pressings: []Pressing{
			pressing("p", "Official", []string{"Covered", "BTL"}, label("l-btl", "beyond the limit", "")),
		}}},
	})
	own := oddNameGroup(t, r, OddArtistOwnName)
	require.Len(t, own, 1)
	assert.Equal(t, "l-btl", own[0].ID)
}

func TestBuild_PartialWhenArtistsRemainOrStopped(t *testing.T) {
	in := fixtureInput()
	in.Run.ArtistsRemaining = 2
	assert.True(t, Build(in).Partial)
	in.Run.ArtistsRemaining = 0
	in.Run.Stopped = true
	assert.True(t, Build(in).Partial)
}

// The printed report names every item, says when it is partial, and the JSON
// round-trips with every label and album.
func TestPrintAndJSON(t *testing.T) {
	in := fixtureInput()
	in.Run.Stopped, in.Run.StopReason, in.Run.ArtistsRemaining = true, "interrupted (Ctrl-C or SIGTERM)", 4
	in.Run.ArtistsBeyondLimit = 5
	r := Build(in)
	var out bytes.Buffer
	Print(&out, r)
	text := out.String()
	for _, want := range []string{
		"PARTIAL REPORT: it covers 3 of 3 artists with a MusicBrainz id, and only their albums; 1 of those albums were not looked up.",
		"STOPPED: interrupted", "Artists remaining:           4 ", "Artists past --limit:        5\n",
		"\n1. Requests", "\n2. Albums of ours covered: 8", "\n3. Distinct MusicBrainz labels found: 7",
		"\n4. Labels by how many", "\n5. Our 2 labels", "\n6. Odd names", "\n7. Albums whose pressings disagree on the label: 2",
		"\n8. Pressings by status", "\n9. Albums whose MusicBrainz credit names more than one artist: 1",
		`"[no label]"`,
	} {
		assert.Contains(t, text, want)
	}

	raw, err := json.Marshal(r)
	require.NoError(t, err)
	var back map[string]any
	require.NoError(t, json.Unmarshal(raw, &back))
	assert.Equal(t, true, back["partial"])
	assert.Len(t, back["labels"], 7)
	assert.Len(t, back["album_details"], 8)
}

// The Requests section and the JSON name the pace and count first tries and
// retries apart, with the declines of each.
func TestPrintAndJSON_PaceAndFirstTries(t *testing.T) {
	in := fixtureInput()
	in.Run.PaceSeconds = 5
	in.Run.FirstTriesSent, in.Run.FirstTriesDeclined, in.Run.RetriesSent, in.Run.RetriesDeclined = 100, 40, 60, 30
	in.Run.Retries = 61
	r := Build(in)
	var out bytes.Buffer
	Print(&out, r)
	assert.Contains(t, out.String(), "   Pace:                        at least 5 s between request starts\n   First tries sent:            100, declined 40\n   Retries sent:                60, declined 30\n   Retries never sent:          1 (")

	in.Run.Retries = 60
	out.Reset()
	Print(&out, Build(in))
	assert.NotContains(t, out.String(), "Retries never sent")

	raw, err := json.Marshal(r)
	require.NoError(t, err)
	var back struct {
		Run map[string]any `json:"run"`
	}
	require.NoError(t, json.Unmarshal(raw, &back))
	for key, want := range map[string]float64{"pace_seconds": 5, "first_tries_sent": 100, "first_tries_declined": 40, "retries_sent": 60, "retries_declined": 30} {
		assert.InDelta(t, want, back.Run[key], 0, key)
	}
}

// A report walked by id prints the first and last id and its JSON names the
// order with no upcoming-show counts; one walked by next show prints the two
// counts in their place and its JSON carries them.
func TestPrintAndJSON_NameTheArtistOrder(t *testing.T) {
	encodeRun := func(r Report) map[string]any {
		raw, err := json.Marshal(r)
		require.NoError(t, err)
		var back struct {
			Run map[string]any `json:"run"`
		}
		require.NoError(t, json.Unmarshal(raw, &back))
		return back.Run
	}

	byID := fixtureInput()
	byID.Run.ArtistOrder = OrderByID
	r := Build(byID)
	var out bytes.Buffer
	Print(&out, r)
	assert.Contains(t, out.String(), "Artists covered, walked by id: 3 (first id 1, last id 3): browsed 0, browse failed 0, invalid id 0\n")
	run := encodeRun(r)
	assert.Equal(t, OrderByID, run["artist_order"])
	assert.NotContains(t, run, "artists_with_upcoming_show")
	assert.NotContains(t, run, "covered_artists_with_upcoming_show")
	assert.NotContains(t, run, "next_show_ranked_at")
	assert.NotContains(t, out.String(), "Walked in next-show order")

	byShow := fixtureInput()
	total, covered := 7, 2
	byShow.Run.ArtistOrder = OrderByNextShow
	byShow.Run.CoveredArtistIDs = []uint{3, 1, 2}
	byShow.Run.ArtistsWithUpcomingShow, byShow.Run.CoveredArtistsWithUpcomingShow = &total, &covered
	rankedAt := time.Date(2026, 12, 21, 11, 20, 5, 0, time.UTC)
	byShow.Run.NextShowRankedAt = &rankedAt
	r = Build(byShow)
	out.Reset()
	Print(&out, r)
	assert.Contains(t, out.String(), "Walked in next-show order, ranked against the shows as of 2026-12-21T11:20:05Z (the database's time at its read).\n")
	assert.Contains(t, out.String(), "Artists covered, walked by next show: 3 (with an upcoming show: 2 of the 7 artists that have one): browsed 0, browse failed 0, invalid id 0\n")
	assert.NotContains(t, out.String(), "first id")
	run = encodeRun(r)
	assert.Equal(t, OrderByNextShow, run["artist_order"])
	assert.InDelta(t, 7, run["artists_with_upcoming_show"], 0)
	assert.InDelta(t, 2, run["covered_artists_with_upcoming_show"], 0)
	assert.Equal(t, "2026-12-21T11:20:05Z", run["next_show_ranked_at"])

	byShow.Run.ArtistsWithUpcomingShow, byShow.Run.CoveredArtistsWithUpcomingShow = nil, nil
	out.Reset()
	Print(&out, Build(byShow))
	assert.Contains(t, out.String(), "Artists covered, walked by next show: 3: browsed 0", "without its counts it still names its order")
	assert.NotContains(t, out.String(), "walked by id")

	// The rerun notes change only in next-show order with a limit.
	byShow.Run.ArtistsFailed = []ArtistFailure{{ArtistID: 2, Error: "unexpected status code: 500"}}
	out.Reset()
	Print(&out, Build(byShow))
	assert.Contains(t, out.String(), "(listed in the JSON); a rerun with the same --cache-dir sends for them again.\n", "without a limit")
	assert.Contains(t, out.String(), "(within the limit, not reached; a rerun also retries the failed ones)")
	byShow.Run.ArtistLimit = 3
	out.Reset()
	Print(&out, Build(byShow))
	assert.Contains(t, out.String(), "(listed in the JSON); in next-show order a rerun sends for them only if they are still among its first 3 artists.\n")
	assert.Contains(t, out.String(), "(within the limit, not reached; in next-show order a rerun may walk other artists)")
	byShow.Run.ArtistsFailed, byShow.Run.ArtistLimit = nil, 0

	noneTotal, noneCovered := 0, 0
	byShow.Run.ArtistsWithUpcomingShow, byShow.Run.CoveredArtistsWithUpcomingShow = &noneTotal, &noneCovered
	run = encodeRun(Build(byShow))
	assert.Contains(t, run, "artists_with_upcoming_show", "a count of zero is written, not left out")
	assert.InDelta(t, 0, run["covered_artists_with_upcoming_show"], 0)
}
