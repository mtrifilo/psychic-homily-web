package catalog

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

func TestMBRemovalAllowance(t *testing.T) {
	assert.Equal(t, 2, mbRemovalAllowance(3), "a small pass may still remove")
	assert.Equal(t, 5, mbRemovalAllowance(mbArtistRelsNightlyArtists), "a full nightly pass")
	assert.Equal(t, 127, mbRemovalAllowance(6392), "a pass over every artist")

	assert.Equal(t, 2, mbRemovalShareAllowance(5), "five bands read, all five dropped is over")
	assert.Equal(t, 15, mbRemovalShareAllowance(60))
}

func TestArtistsBehind(t *testing.T) {
	link := func(a, b uint) mbStoredLink {
		return mbStoredLink{Pair: linkPair{a, b}, RelType: catalogm.RelationshipTypeMemberOf}
	}
	assert.Equal(t, 0, artistsBehind(nil))
	assert.Equal(t, 1, artistsBehind([]mbStoredLink{link(1, 9), link(2, 9), link(3, 9), link(4, 9)}), "one band")
	assert.Equal(t, 3, artistsBehind([]mbStoredLink{link(1, 2), link(3, 4), link(5, 6)}), "unrelated links")
	assert.Equal(t, 2, artistsBehind([]mbStoredLink{link(1, 9), link(2, 9), link(5, 8), link(6, 8)}), "two bands")
}

func TestMBLookupQueue(t *testing.T) {
	order := make([]mbArtistRow, 10)
	for i := range order {
		order[i] = mbArtistRow{ID: uint(i + 1), MusicBrainzArtistID: fmt.Sprintf("mbid-%d", i+1)}
	}
	popAll := func(q *mbLookupQueue, onPop func(id uint)) (ids, extras []uint) {
		for {
			row, extra, ok := q.pop()
			if !ok {
				return ids, extras
			}
			ids = append(ids, row.ID)
			if extra {
				extras = append(extras, row.ID)
			}
			onPop(row.ID)
		}
	}

	t.Run("extras stay under their cap and inside the limit", func(t *testing.T) {
		q := newMBLookupQueue(order, 6, 2)
		ids, extras := popAll(q, func(id uint) {
			if id == 1 {
				q.addExtra(9)
				q.addExtra(9) // asked for twice
				q.addExtra(10)
				q.addExtra(8) // over the cap
				q.addExtra(2) // comes in turn anyway
				q.addExtra(1) // already taken
				q.addExtra(99)
			}
		})
		assert.Equal(t, []uint{1, 9, 10, 2, 3, 4}, ids)
		assert.Equal(t, []uint{9, 10}, extras)
	})

	t.Run("an artist taken as an extra is not taken again in turn", func(t *testing.T) {
		q := newMBLookupQueue(order, 9, 3)
		ids, extras := popAll(q, func(id uint) {
			if id == 1 {
				q.addExtra(7)
			}
		})
		assert.Equal(t, []uint{1, 7, 2, 3, 4, 5, 6, 8, 9}, ids)
		assert.Equal(t, []uint{7}, extras)
	})

	t.Run("a place for every artist leaves the order alone", func(t *testing.T) {
		q := newMBLookupQueue(order, 10, 3)
		ids, extras := popAll(q, func(uint) { q.addExtra(10) })
		assert.Equal(t, []uint{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, ids)
		assert.Empty(t, extras)
	})
}

// The worst case for the order: on every pass the whole cap goes to the same
// links' artists, which are the ones asked most recently.
func TestMBLookupQueue_FullCapEveryPassStillReachesEveryArtist(t *testing.T) {
	const artists, passesToReachAll = 600, 3 // at least 200 of 600 come in turn
	lastAsked := make([]int, artists+1)
	order := make([]mbArtistRow, artists)
	for i := range order {
		order[i] = mbArtistRow{ID: uint(i + 1)}
	}
	for pass := 1; pass <= 20; pass++ {
		q := newMBLookupQueue(order, mbArtistRelsNightlyArtists, mbArtistRelsNightlyExtraLookups)
		var asked []mbArtistRow
		extras := 0
		for {
			row, extra, ok := q.pop()
			if !ok {
				break
			}
			if extra {
				extras++
			}
			asked = append(asked, row)
			for _, recent := range order[artists-60:] {
				q.addExtra(recent.ID)
			}
			assert.NotEqual(t, pass, lastAsked[row.ID], "pass %d asked %d twice", pass, row.ID)
			lastAsked[row.ID] = pass
		}
		assert.Len(t, asked, 250)
		assert.Equal(t, 50, extras)

		var rest []mbArtistRow
		for _, row := range order {
			if lastAsked[row.ID] != pass {
				rest = append(rest, row)
			}
		}
		order = append(rest, asked...)
		for id := 1; pass >= passesToReachAll && id <= artists; id++ {
			assert.Greater(t, lastAsked[id], pass-passesToReachAll, "pass %d has not reached %d", pass, id)
		}
	}
}

// currentIDReports is a lookup report per mbid saying which id answered.
func currentIDReports(currentByMBID map[string]string) map[string]MBLookupReport {
	reports := make(map[string]MBLookupReport, len(currentByMBID))
	for mbid, current := range currentByMBID {
		reports[mbid] = MBLookupReport{CurrentMBID: current}
	}
	return reports
}

// seedMBLinks stores a computed member_of link per pair, as an earlier pass
// would have.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) seedMBLinks(pairs ...[2]uint) {
	suite.computeMember(testRunStart().Add(-time.Hour), false, pairs...)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) runMBPass(client artistArtistRelsClient, opts MusicBrainzArtistRelsOptions) contracts.MusicBrainzArtistRelsResult {
	suite.svc.SetArtistRelsClient(client)
	result, err := suite.svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(), opts)
	suite.Require().NoError(err)
	return result
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) seedMBSideProject(a, b uint) {
	_, err := suite.svc.writeComputedLinks(catalogm.RelationshipTypeSideProject,
		mbLinks(catalogm.RelationshipTypeSideProject, [2]uint{a, b}), testRunStart().Add(-time.Hour), false)
	suite.Require().NoError(err)
}

func numberedMBIDs(n int) []string {
	mbids := make([]string, n)
	for i := range mbids {
		mbids[i] = fmt.Sprintf("mbid-%04d", i)
	}
	return mbids
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzNightly_Asks250InOrderThenTheRest() {
	mbids := numberedMBIDs(mbArtistRelsNightlyArtists + 10)
	_ = suite.createArtistsWithMBIDs(mbids...)
	client := &scriptedMBRels{}
	logs := &bytes.Buffer{}
	svc := suite.newDerivationService(client, logs)

	svc.RunDerivationCycle(context.Background())
	suite.Equal(mbids[:250], client.calls, "the first 250 in lookup order")
	suite.Contains(logs.String(), "artists_eligible=260 artists_scanned=250 artists_asked=250 extra_lookups=0")

	client.calls = nil
	svc.RunDerivationCycle(context.Background())
	suite.Equal(append(append([]string{}, mbids[250:]...), mbids[:240]...), client.calls,
		"nobody is asked twice before everyone was asked once")
}

// Both links' second artists are past the nightly 250, so only the nightly
// job's extra lookups reach them.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzNightly_ConfirmsAndRemovesDroppedLinks() {
	mbids := numberedMBIDs(mbArtistRelsNightlyArtists + 10)
	ids := suite.createArtistsWithMBIDs(mbids...)
	suite.seedMBLinks([2]uint{ids[mbids[0]], ids[mbids[258]]})
	suite.seedMBSideProject(ids[mbids[1]], ids[mbids[259]])
	client := &scriptedMBRels{}
	logs := &bytes.Buffer{}

	suite.newDerivationService(client, logs).RunDerivationCycle(context.Background())

	suite.Len(client.calls, mbArtistRelsNightlyArtists)
	suite.False(suite.linkExists(ids[mbids[0]], ids[mbids[258]], catalogm.RelationshipTypeMemberOf))
	suite.False(suite.linkExists(ids[mbids[1]], ids[mbids[259]], catalogm.RelationshipTypeSideProject))
	suite.Contains(logs.String(), "links_removed=2 links_kept_by_other_source=0 link_removals_withheld=0")
	suite.Contains(logs.String(), "artists_eligible=260 artists_scanned=250 artists_asked=250 extra_lookups=2")
}

// Sixty links whose second artist is stored under a merged id: the first
// artist's answer never matches them, so they ask for extra lookups, more than
// the cap allows, whenever the two are not both asked in turn.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzNightly_RepeatingExtrasStillReachEveryArtist() {
	const links = 60
	mbids := numberedMBIDs(600)
	ids := suite.createArtistsWithMBIDs(mbids...)
	client := &scriptedMBRels{rels: map[string][]MBArtistRel{}, reports: map[string]MBLookupReport{}}
	pairs := make([][2]uint, links)
	for i := range pairs {
		first, second := mbids[i], mbids[599-i]
		pairs[i] = [2]uint{ids[first], ids[second]}
		client.rels[first] = []MBArtistRel{{Type: "member of band", PeerMBID: "current-" + second}}
		client.rels[second] = []MBArtistRel{{Type: "member of band", PeerMBID: first}}
		client.reports[second] = MBLookupReport{CurrentMBID: "current-" + second}
	}
	suite.seedMBLinks(pairs...)
	opts := MusicBrainzArtistRelsOptions{
		Limit: mbArtistRelsNightlyArtists, ExtraLookups: mbArtistRelsNightlyExtraLookups}

	const passes, passesToReachAll = 12, 3 // 600 artists, at least 200 of them in turn
	lastAsked := make(map[string]int, len(mbids))
	var extras []int
	for pass := 1; pass <= passes; pass++ {
		client.calls = nil
		result := suite.runMBPass(client, opts)
		suite.Require().Len(client.calls, 250)
		suite.Require().LessOrEqual(result.ExtraLookups, 50)
		extras = append(extras, result.ExtraLookups)
		seen := map[string]struct{}{}
		for _, mbid := range client.calls {
			suite.Require().NotContains(seen, mbid, "pass %d asked an artist twice", pass)
			seen[mbid] = struct{}{}
			lastAsked[mbid] = pass
		}
		if pass >= passesToReachAll {
			for _, mbid := range mbids {
				suite.Require().Greater(lastAsked[mbid], pass-passesToReachAll,
					"pass %d: %s was not asked in the last %d passes", pass, mbid, passesToReachAll)
			}
		}
	}
	suite.T().Logf("extra lookups per pass: %v", extras)
	suite.Equal(50, extras[0], "sixty links use the whole cap")
	suite.Positive(extras[passesToReachAll+1]+extras[passesToReachAll+2], "the same links ask again on the next rotation")
	suite.Equal(int64(links), suite.countAutoDerived(catalogm.RelationshipTypeMemberOf), "no listed link is removed")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_ExtraLookupConfirmsADroppedLink() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c", "mbid-d", "mbid-e", "mbid-f")
	suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-e"]}, [2]uint{ids["mbid-b"], ids["mbid-f"]})
	client := &scriptedMBRels{rels: map[string][]MBArtistRel{
		"mbid-b": {{Type: "member of band", PeerMBID: "mbid-f"}},
	}}

	result := suite.runMBPass(client, MusicBrainzArtistRelsOptions{Limit: 4, ExtraLookups: 1})

	suite.Equal([]string{"mbid-a", "mbid-e", "mbid-b", "mbid-c"}, client.calls)
	suite.Equal(1, result.ExtraLookups)
	suite.Equal(4, result.ArtistsAsked)
	suite.Equal(6, result.ArtistsEligible)
	suite.Equal(int64(1), result.LinksRemoved)
	suite.False(suite.linkExists(ids["mbid-a"], ids["mbid-e"], catalogm.RelationshipTypeMemberOf))
	suite.True(suite.linkExists(ids["mbid-b"], ids["mbid-f"], catalogm.RelationshipTypeMemberOf))
	suite.Contains(suite.lastAnswers(), ids["mbid-e"], "an extra lookup's answer is recorded")
	suite.requireFlagMatchesFacts()
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_AnExtraLookupsAnswerIsFollowed() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c", "mbid-d", "mbid-e")
	suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-d"]}, [2]uint{ids["mbid-d"], ids["mbid-e"]})
	client := &scriptedMBRels{}

	result := suite.runMBPass(client, MusicBrainzArtistRelsOptions{Limit: 4, ExtraLookups: 2})

	suite.Equal([]string{"mbid-a", "mbid-d", "mbid-e", "mbid-b"}, client.calls)
	suite.Equal(int64(2), result.LinksRemoved)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_LinkPastTheCapStaysForALaterPass() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c", "mbid-d", "mbid-e")
	suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-d"]}, [2]uint{ids["mbid-a"], ids["mbid-e"]})
	client := &scriptedMBRels{}
	opts := MusicBrainzArtistRelsOptions{Limit: 3, ExtraLookups: 1}

	first := suite.runMBPass(client, opts)
	suite.Equal([]string{"mbid-a", "mbid-d", "mbid-b"}, client.calls)
	suite.Equal(int64(1), first.LinksRemoved)
	suite.True(suite.linkExists(ids["mbid-a"], ids["mbid-e"], catalogm.RelationshipTypeMemberOf))

	client.calls = nil
	second := suite.runMBPass(client, opts)
	suite.Equal([]string{"mbid-c", "mbid-e", "mbid-a"}, client.calls)
	suite.Equal(int64(1), second.LinksRemoved)
	suite.False(suite.linkExists(ids["mbid-a"], ids["mbid-e"], catalogm.RelationshipTypeMemberOf))
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_NoDefiniteAnswerProtectsTheLink() {
	for name, lookupErr := range map[string]error{
		"failed":    fmt.Errorf("unexpected status code: 500"),
		"declined":  fmt.Errorf("%w: rate limited (HTTP 503)", ErrMBLookupDeclined),
		"unsent":    fmt.Errorf("%w: request not sent", ErrMBLookupNotSent),
		"not found": fmt.Errorf("%w: unexpected status code: 404", ErrMBArtistNotFound),
	} {
		for _, unanswered := range []string{"mbid-a", "mbid-d"} {
			suite.Run(name+" "+unanswered, func() {
				suite.SetupTest()
				ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c", "mbid-d")
				suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-d"]})
				client := &scriptedMBRels{errs: map[string]error{unanswered: lookupErr}}

				limited := suite.runMBPass(client, MusicBrainzArtistRelsOptions{Limit: 3, ExtraLookups: 1})
				full := suite.runMBPass(client, MusicBrainzArtistRelsOptions{})

				suite.Zero(limited.LinksRemoved + full.LinksRemoved)
				suite.True(suite.linkExists(ids["mbid-a"], ids["mbid-d"], catalogm.RelationshipTypeMemberOf))
			})
		}
	}
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_OtherFactsOnTheLinkSurvive() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c")
	a, b, c := ids["mbid-a"], ids["mbid-b"], ids["mbid-c"]
	person := suite.createUser("asserter")
	suite.seedMBLinks([2]uint{a, b}, [2]uint{b, c})
	_, err := suite.svc.CreateRelationship(a, b, catalogm.RelationshipTypeMemberOf, person.ID)
	suite.Require().NoError(err)
	src, tgt := catalogm.CanonicalOrder(b, c)
	suite.Require().NoError(suite.db.Create(&catalogm.ArtistRelationshipAssertion{
		SourceArtistID: src, TargetArtistID: tgt, RelationshipType: catalogm.RelationshipTypeMemberOf,
		Source: catalogm.ConnectionFactSourceRosters,
	}).Error)

	result := suite.runMBPass(&scriptedMBRels{}, MusicBrainzArtistRelsOptions{})

	suite.Zero(result.LinksRemoved)
	suite.Equal(int64(2), result.LinksKeptByOtherSource)
	rows := suite.linkAssertions(a, b, catalogm.RelationshipTypeMemberOf)
	suite.Require().Len(rows, 1)
	suite.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
	suite.Equal(person.ID, *rows[0].AssertedByUserID)
	suite.Equal([]string{catalogm.ConnectionFactSourceRosters}, suite.sourcesOf(b, c, catalogm.RelationshipTypeMemberOf))
	suite.requireFlagMatchesFacts()
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_MergedIDs() {
	ids := suite.createArtistsWithMBIDs("old-a", "old-b", "old-c", "old-d")
	listed := [2]uint{ids["old-a"], ids["old-b"]}
	gone := [2]uint{ids["old-c"], ids["old-d"]}
	suite.seedMBLinks(listed, gone)
	client := &scriptedMBRels{
		rels: map[string][]MBArtistRel{
			"old-a": {{Type: "member of band", PeerMBID: "new-b"}},
			"old-b": {{Type: "member of band", PeerMBID: "new-a"}},
			// Another type of relation does not stand for the link's.
			"old-c": {{Type: "is person", PeerMBID: "new-d"}},
		},
		reports: currentIDReports(map[string]string{
			"old-a": "new-a", "old-b": "new-b", "old-c": "new-c", "old-d": "new-d"}),
	}

	result := suite.runMBPass(client, MusicBrainzArtistRelsOptions{})

	suite.True(suite.linkExists(listed[0], listed[1], catalogm.RelationshipTypeMemberOf),
		"both answers list the other artist by its current id")
	suite.False(suite.linkExists(gone[0], gone[1], catalogm.RelationshipTypeMemberOf))
	suite.Equal(int64(1), result.LinksRemoved)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_SharedIDsRemoveNothing() {
	band := suite.createArtistWithMBID("Band", "mbid-band")
	twinA := suite.createArtistWithMBID("Twin A", "mbid-twin")
	twinB := suite.createArtistWithMBID("Twin B", "mbid-twin")
	merged := suite.createArtistWithMBID("Merged", "old-id")
	current := suite.createArtistWithMBID("Current", "new-id")
	pairs := [][2]uint{{band, twinA}, {band, merged}, {band, current}}
	suite.seedMBLinks(pairs...)
	client := &scriptedMBRels{reports: currentIDReports(map[string]string{"old-id": "new-id"})}

	result := suite.runMBPass(client, MusicBrainzArtistRelsOptions{})

	suite.Len(client.calls, 5)
	suite.Zero(result.LinksRemoved)
	suite.Zero(result.LinkRemovalsWithheld, "an ambiguous link is not a dropped one")
	for _, pair := range pairs {
		suite.True(suite.linkExists(pair[0], pair[1], catalogm.RelationshipTypeMemberOf))
	}
	suite.NotZero(twinB)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_ImplausiblyManyRemovesNone() {
	logs := captureDefaultSlog(suite.T())
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c", "mbid-d", "mbid-e", "mbid-f")
	suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-b"]}, [2]uint{ids["mbid-c"], ids["mbid-d"]})
	suite.seedMBSideProject(ids["mbid-e"], ids["mbid-f"])

	result := suite.runMBPass(&scriptedMBRels{}, MusicBrainzArtistRelsOptions{})

	suite.Zero(result.LinksRemoved)
	suite.Equal(3, result.LinkRemovalsWithheld, "both types count under one allowance")
	suite.Equal(int64(2), suite.countAutoDerived(catalogm.RelationshipTypeMemberOf))
	suite.Equal(int64(1), suite.countAutoDerived(catalogm.RelationshipTypeSideProject))
	suite.Contains(logs.String(), "level=WARN")
	suite.Contains(logs.String(), "links_dropped=3 artists_losing_links=3 artists_allowed=2 over_share=[all_types] artists_answered=6")
	suite.Contains(logs.String(), fmt.Sprintf("%d-%d side_project", ids["mbid-e"], ids["mbid-f"]), "the withheld links are named")
	suite.Len(suite.lastAnswers(), 6, "the pass still moves through the order")
}

// MusicBrainz answers every lookup with an empty list: each band alone could
// have lost its members, but not all of them at once.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_EveryBandEmptyRemovesNone() {
	logs := captureDefaultSlog(suite.T())
	const bands, members = 5, 4
	mbids := numberedMBIDs(mbArtistRelsNightlyArtists)
	ids := suite.createArtistsWithMBIDs(mbids...)
	for band := 0; band < bands; band++ {
		for m := 0; m < members; m++ {
			suite.seedMBLinks([2]uint{ids[mbids[band]], ids[mbids[bands+band*members+m]]})
		}
	}

	result := suite.runMBPass(&scriptedMBRels{}, MusicBrainzArtistRelsOptions{})

	suite.Zero(result.LinksRemoved)
	suite.Equal(bands*members, result.LinkRemovalsWithheld)
	suite.Contains(logs.String(), "artists_losing_links=5 artists_allowed=5 over_share=\"[member_of all_types]\"")
}

// One type goes missing from every answer while the other is read correctly.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_OneTypeMissingRemovesNone() {
	mbids := numberedMBIDs(mbArtistRelsNightlyArtists)
	ids := suite.createArtistsWithMBIDs(mbids...)
	client := &scriptedMBRels{rels: map[string][]MBArtistRel{}}
	for i := 0; i < 60; i += 2 {
		client.rels[mbids[i]] = []MBArtistRel{{Type: "member of band", PeerMBID: mbids[i+1]}}
	}
	for i := 60; i < 68; i += 2 {
		suite.seedMBSideProject(ids[mbids[i]], ids[mbids[i+1]])
	}

	result := suite.runMBPass(client, MusicBrainzArtistRelsOptions{})

	suite.Equal(int64(30), result.MemberOfUpserted)
	suite.Zero(result.LinksRemoved)
	suite.Equal(4, result.LinkRemovalsWithheld)
}

// Two artists' links of each type are within the bound for that type alone, but
// together they are every link the pass read.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_BothTypesEmptyRemovesNone() {
	logs := captureDefaultSlog(suite.T())
	mbids := numberedMBIDs(mbArtistRelsNightlyArtists)
	ids := suite.createArtistsWithMBIDs(mbids...)
	suite.seedMBLinks([2]uint{ids[mbids[0]], ids[mbids[1]]}, [2]uint{ids[mbids[2]], ids[mbids[3]]})
	suite.seedMBSideProject(ids[mbids[4]], ids[mbids[5]])
	suite.seedMBSideProject(ids[mbids[6]], ids[mbids[7]])

	result := suite.runMBPass(&scriptedMBRels{}, MusicBrainzArtistRelsOptions{})

	suite.Zero(result.LinksRemoved)
	suite.Equal(4, result.LinkRemovalsWithheld)
	suite.Contains(logs.String(), "artists_losing_links=4 artists_allowed=5 over_share=[all_types]")
}

// Links MusicBrainz still lists make room for more removals than the two any
// pass may make.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_FoundLinksRaiseTheShare() {
	mbids := numberedMBIDs(mbArtistRelsNightlyArtists)
	ids := suite.createArtistsWithMBIDs(mbids...)
	client := &scriptedMBRels{rels: map[string][]MBArtistRel{}}
	for i := 0; i < 24; i += 2 {
		client.rels[mbids[i]] = []MBArtistRel{{Type: "member of band", PeerMBID: mbids[i+1]}}
	}
	for i := 24; i < 30; i += 2 {
		suite.seedMBLinks([2]uint{ids[mbids[i]], ids[mbids[i+1]]})
	}

	result := suite.runMBPass(client, MusicBrainzArtistRelsOptions{})

	suite.Equal(int64(12), result.MemberOfUpserted)
	suite.Equal(int64(3), result.LinksRemoved)
	suite.Zero(result.LinkRemovalsWithheld)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_CountsWhenAnExtraIsRefusedUnsent() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c", "mbid-d", "mbid-e")
	suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-e"]})
	client := &scriptedMBRels{errs: map[string]error{
		"mbid-e": fmt.Errorf("%w: %w: request not sent", ErrMBRetriesSuspended, ErrMBLookupNotSent),
	}}

	result := suite.runMBPass(client, MusicBrainzArtistRelsOptions{Limit: 4, ExtraLookups: 1})

	suite.Equal([]string{"mbid-a", "mbid-e"}, client.calls)
	suite.Equal(4, result.ArtistsScanned)
	suite.Equal(3, result.LookupsNotAttempted)
	suite.Equal(1, result.ArtistsAsked)
	suite.Zero(result.ExtraLookups, "a lookup never sent is not an extra lookup made")
	suite.Zero(result.LinksRemoved)
}

// One band losing every member is one correction on MusicBrainz, however many
// links it takes with it.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_OneBandMayLoseAllItsLinks() {
	mbids := numberedMBIDs(9)
	ids := suite.createArtistsWithMBIDs(mbids...)
	for _, member := range mbids[1:] {
		suite.seedMBLinks([2]uint{ids[mbids[0]], ids[member]})
	}

	result := suite.runMBPass(&scriptedMBRels{}, MusicBrainzArtistRelsOptions{})

	suite.Equal(int64(8), result.LinksRemoved)
	suite.Zero(result.LinkRemovalsWithheld)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_DryRunCountsAndRemovesNothing() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c")
	suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-b"]}, [2]uint{ids["mbid-a"], ids["mbid-c"]})
	_, err := suite.svc.CreateRelationship(ids["mbid-a"], ids["mbid-c"], catalogm.RelationshipTypeMemberOf, suite.editor())
	suite.Require().NoError(err)

	preview := suite.runMBPass(&scriptedMBRels{}, MusicBrainzArtistRelsOptions{DryRun: true})

	suite.Equal(int64(1), preview.LinksRemoved)
	suite.Equal(int64(1), preview.LinksKeptByOtherSource)
	suite.True(suite.linkExists(ids["mbid-a"], ids["mbid-b"], catalogm.RelationshipTypeMemberOf))
	suite.Len(suite.sourcesOf(ids["mbid-a"], ids["mbid-c"], catalogm.RelationshipTypeMemberOf), 2)

	applied := suite.runMBPass(&scriptedMBRels{}, MusicBrainzArtistRelsOptions{})
	suite.Equal(preview.LinksRemoved, applied.LinksRemoved)
	suite.Equal(preview.LinksKeptByOtherSource, applied.LinksKeptByOtherSource)
}

// The shutdown lands while the pass saves its links, after its last lookup.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_ShutdownDuringTheSavesRemovesNothing() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c")
	suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-c"]})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const callbackName = "test:shutdown_during_save"
	suite.Require().NoError(suite.db.Callback().Create().After("gorm:create").Register(callbackName, func(db *gorm.DB) {
		if db.Statement.Table == (catalogm.ArtistRelationship{}).TableName() {
			cancel()
		}
	}))
	defer func() { _ = suite.db.Callback().Create().Remove(callbackName) }()
	suite.svc.SetArtistRelsClient(&scriptedMBRels{rels: map[string][]MBArtistRel{
		"mbid-a": {{Type: "member of band", PeerMBID: "mbid-b"}},
	}})

	_, err := suite.svc.DeriveMusicBrainzArtistRels(ctx)

	suite.Require().ErrorIs(err, context.Canceled)
	suite.True(suite.linkExists(ids["mbid-a"], ids["mbid-b"], catalogm.RelationshipTypeMemberOf), "the save finished")
	suite.True(suite.linkExists(ids["mbid-a"], ids["mbid-c"], catalogm.RelationshipTypeMemberOf))
	suite.Empty(suite.lastAnswers(), "the next pass asks the same artists")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_FailedSaveRemovesNothing() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c")
	suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-c"]})
	suite.refuseOnLinks("INSERT", "NEW.relationship_type = 'side_project'")
	suite.svc.SetArtistRelsClient(&scriptedMBRels{rels: map[string][]MBArtistRel{
		"mbid-a": {{Type: "is person", PeerMBID: "mbid-b"}},
	}})

	_, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())

	suite.Require().ErrorContains(err, "side_project persist")
	suite.True(suite.linkExists(ids["mbid-a"], ids["mbid-c"], catalogm.RelationshipTypeMemberOf))
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRemoval_FailedRemovalIsLoggedAndThePassMovesOn() {
	logs := captureDefaultSlog(suite.T())
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b")
	suite.seedMBLinks([2]uint{ids["mbid-a"], ids["mbid-b"]})
	suite.refuseOnLinks("DELETE", "true")

	result := suite.runMBPass(&scriptedMBRels{}, MusicBrainzArtistRelsOptions{})

	suite.True(result.LinkRemovalFailed)
	suite.Zero(result.LinksRemoved)
	suite.True(suite.linkExists(ids["mbid-a"], ids["mbid-b"], catalogm.RelationshipTypeMemberOf))
	suite.Len(suite.lastAnswers(), 2)
	suite.Equal(1, strings.Count(logs.String(), "level=ERROR"))
	suite.Contains(logs.String(), "could not remove dropped links")
}

// refuseOnLinks makes the database refuse op on artist_relationships rows that
// match when, for the rest of the test.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) refuseOnLinks(op, when string) {
	drop := func() {
		suite.db.Exec("DROP TRIGGER IF EXISTS refuse_links ON artist_relationships")
		suite.db.Exec("DROP FUNCTION IF EXISTS refuse_links()")
	}
	suite.T().Cleanup(drop)
	suite.Require().NoError(suite.db.Exec(`
		CREATE FUNCTION refuse_links() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'links refused'; END $$`).Error)
	suite.Require().NoError(suite.db.Exec(fmt.Sprintf(`
		CREATE TRIGGER refuse_links BEFORE %s ON artist_relationships
		FOR EACH ROW WHEN (%s) EXECUTE FUNCTION refuse_links()`, op, when)).Error)
}
