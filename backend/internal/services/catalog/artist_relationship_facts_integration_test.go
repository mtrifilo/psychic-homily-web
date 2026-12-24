package catalog

import (
	"context"
	"encoding/json"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

// A person's fact and a job's fact on one artist link: each is its own
// assertion row, a link with a person-side row takes votes and shows the vote
// score, and a job removes only its own rows.

// linksWhoseFlagDisagreesSQL counts links where auto_derived is not "the link
// has no person-side assertion row".
const linksWhoseFlagDisagreesSQL = `
	SELECT count(*) FROM artist_relationships r
	WHERE r.auto_derived = EXISTS (
		SELECT 1 FROM artist_relationship_assertions a
		WHERE a.source_artist_id = r.source_artist_id
		  AND a.target_artist_id = r.target_artist_id
		  AND a.relationship_type = r.relationship_type
		  AND a.source = ANY(?))`

func linksWhoseFlagDisagrees(db *gorm.DB) (int64, error) {
	var n int64
	err := db.Raw(linksWhoseFlagDisagreesSQL, pq.Array(catalogm.PersonSideConnectionFactSources())).Scan(&n).Error
	return n, err
}

// linksWithoutRows counts links that carry no assertion row at all.
func linksWithoutRows(db *gorm.DB) (int64, error) {
	var n int64
	err := db.Raw(`
		SELECT count(*) FROM artist_relationships r
		WHERE NOT EXISTS (
			SELECT 1 FROM artist_relationship_assertions a
			WHERE a.source_artist_id = r.source_artist_id
			  AND a.target_artist_id = r.target_artist_id
			  AND a.relationship_type = r.relationship_type)`).Scan(&n).Error
	return n, err
}

// requireLinksMatchFacts checks, over every link, the auto_derived invariant
// and that each link carries at least one assertion row.
func requireLinksMatchFacts(s interface {
	Require() *require.Assertions
}, db *gorm.DB) {
	n, err := linksWhoseFlagDisagrees(db)
	s.Require().NoError(err)
	s.Require().Zero(n, "auto_derived is true exactly when a link has no person-side row")
	n, err = linksWithoutRows(db)
	s.Require().NoError(err)
	s.Require().Zero(n, "every link carries at least one assertion row")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) requireFlagMatchesFacts() {
	requireLinksMatchFacts(suite, suite.db)
}

// sourcesOf returns the link's assertion sources, sorted.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) sourcesOf(a, b uint, relType string) []string {
	var sources []string
	for _, row := range suite.linkAssertions(a, b, relType) {
		sources = append(sources, row.Source)
	}
	return sources
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) linkExists(a, b uint, relType string) bool {
	src, tgt := catalogm.CanonicalOrder(a, b)
	var n int64
	suite.Require().NoError(suite.db.Model(&catalogm.ArtistRelationship{}).
		Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?", src, tgt, relType).
		Count(&n).Error)
	return n == 1
}

// mbLinks is one MusicBrainz pass's result: a member_of link per pair, with
// the score and detail the pass writes.
func mbLinks(relType string, pairs ...[2]uint) []catalogm.ArtistRelationship {
	detail := json.RawMessage(`{"mb_type":"member of band","ended":false}`)
	rels := make([]catalogm.ArtistRelationship, 0, len(pairs))
	for _, p := range pairs {
		src, tgt := catalogm.CanonicalOrder(p[0], p[1])
		rels = append(rels, catalogm.ArtistRelationship{
			SourceArtistID: src, TargetArtistID: tgt, RelationshipType: relType,
			Score: 1, AutoDerived: true, Detail: &detail,
		})
	}
	return rels
}

// computeMember runs one MusicBrainz persist of member_of links for pairs.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) computeMember(runStart time.Time, reconcile bool, pairs ...[2]uint) {
	_, err := suite.svc.writeComputedLinks(catalogm.RelationshipTypeMemberOf,
		mbLinks(catalogm.RelationshipTypeMemberOf, pairs...), runStart, reconcile)
	suite.Require().NoError(err)
}

func testRunStart() time.Time { return time.Now().Truncate(time.Microsecond) }

// ── classification ──

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestEverySourceIsClassifiedComputedOrPersonSide() {
	for _, source := range catalogm.ConnectionFactSources() {
		suite.True(catalogm.ConnectionFactSourceClassified(source),
			"%s must be classified as computed or person-side", source)
	}
	suite.Equal([]string{
		catalogm.ConnectionFactSourceEditor, catalogm.ConnectionFactSourceSeed, catalogm.ConnectionFactSourceUnknown,
	}, catalogm.PersonSideConnectionFactSources())
	for _, relType := range []string{
		catalogm.RelationshipTypeSharedBills, catalogm.RelationshipTypeSharedLabel,
		catalogm.RelationshipTypeRadioCooccurrence, catalogm.RelationshipTypeMemberOf,
		catalogm.RelationshipTypeSideProject,
	} {
		source, _ := catalogm.ComputedRelationshipSource(relType)
		suite.True(catalogm.IsComputedConnectionFactSource(source), "%s links record a computed source", relType)
	}
}

// ── a person adds a link a job computed ──

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestPersonAddsAComputedLink_KeepsBothFactsAndTakesVotes() {
	a1, a2 := suite.createArtist("Join A"), suite.createArtist("Join B")
	suite.computeMember(testRunStart(), true, [2]uint{a1, a2})
	suite.Require().Equal(float32(1), suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf).Score)
	err := suite.svc.Vote(a1, a2, catalogm.RelationshipTypeMemberOf, suite.editor(), true)
	suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipComputed)

	person := suite.createUser("joiner")
	_, err = suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID)
	suite.Require().NoError(err)

	rows := suite.linkAssertions(a1, a2, catalogm.RelationshipTypeMemberOf)
	suite.Require().Len(rows, 2, "the person's fact sits beside the job's")
	suite.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
	suite.Require().NotNil(rows[0].AssertedByUserID)
	suite.Equal(person.ID, *rows[0].AssertedByUserID)
	suite.Equal(catalogm.ConnectionFactSourceMusicBrainz, rows[1].Source)
	suite.Nil(rows[1].AssertedByUserID)
	link := suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf)
	suite.False(link.AutoDerived, "the link is hand-made now")
	suite.Equal(wilson(0, 0), link.Score, "its score is the vote score, with no votes yet")

	// The create handler casts the creator's first upvote; anyone else's vote
	// is accepted too.
	suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID, true))
	suite.Equal(wilson(1, 0), suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf).Score)
	suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeMemberOf, suite.editor(), false))
	suite.Equal(wilson(1, 1), suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf).Score)
	suite.requireFlagMatchesFacts()
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestPersonReAddsAHandMadeLink_IsRefusedAndWritesNothing() {
	a1, a2 := suite.createArtist("Again A"), suite.createArtist("Again B")
	first := suite.createUser("first")
	_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeSimilar, first.ID)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeSimilar, first.ID, true))
	before := suite.storedLink(a1, a2, catalogm.RelationshipTypeSimilar)

	for _, who := range []uint{first.ID, suite.editor()} {
		_, err = suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeSimilar, who)
		suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipExists)
		suite.Contains(err.Error(), "already exists", "the artist page's suggest form matches these words")
	}

	rows := suite.linkAssertions(a1, a2, catalogm.RelationshipTypeSimilar)
	suite.Require().Len(rows, 1)
	suite.Equal(first.ID, *rows[0].AssertedByUserID)
	after := suite.storedLink(a1, a2, catalogm.RelationshipTypeSimilar)
	suite.Equal(before.Score, after.Score)
	suite.True(before.UpdatedAt.Equal(after.UpdatedAt), "a refused create writes nothing")
	suite.requireFlagMatchesFacts()
}

// A hand-made link recorded by a seed or before sources were kept is refused
// like one a person made on the site.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestPersonAddsASeededLink_IsRefused() {
	for _, source := range []string{catalogm.ConnectionFactSourceSeed, catalogm.ConnectionFactSourceUnknown} {
		a1, a2 := suite.createArtist("Seeded A "+source), suite.createArtist("Seeded B "+source)
		src, tgt := suite.seedRelationship(a1, a2, catalogm.RelationshipTypeSimilar, 0.5, false)
		suite.Require().NoError(suite.db.Create(&catalogm.ArtistRelationshipAssertion{
			SourceArtistID: src, TargetArtistID: tgt, RelationshipType: catalogm.RelationshipTypeSimilar, Source: source,
		}).Error)

		_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeSimilar, suite.editor())
		suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipExists)
		suite.Equal([]string{source}, suite.sourcesOf(a1, a2, catalogm.RelationshipTypeSimilar))
	}
	suite.requireFlagMatchesFacts()
}

// ── a job computes a link a person made ──

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestJobComputesAPersonsLink_AddsItsRowAndLeavesTheRest() {
	for _, reconcile := range []bool{true, false} {
		suite.SetupTest()
		a1, a2 := suite.createArtist("Person A"), suite.createArtist("Person B")
		person := suite.createUser("person")
		_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID)
		suite.Require().NoError(err)
		suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID, true))
		before := suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf)
		suite.Require().Equal(wilson(1, 0), before.Score)

		runStart := testRunStart()
		suite.computeMember(runStart, reconcile, [2]uint{a1, a2})

		rows := suite.linkAssertions(a1, a2, catalogm.RelationshipTypeMemberOf)
		suite.Require().Len(rows, 2, "reconcile=%v", reconcile)
		suite.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
		suite.Equal(person.ID, *rows[0].AssertedByUserID, "the person's row and its asserter are unchanged")
		suite.Equal(catalogm.ConnectionFactSourceMusicBrainz, rows[1].Source)
		suite.Nil(rows[1].AssertedByUserID)
		suite.Require().NotNil(rows[1].CreatedAt)
		suite.True(runStart.Equal(*rows[1].CreatedAt),
			"a job row added to a hand-made link is dated when the job first asserted it")

		after := suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf)
		suite.False(after.AutoDerived)
		suite.Equal(before.Score, after.Score, "the computed score never replaces the vote score")
		suite.True(before.CreatedAt.Equal(after.CreatedAt))
		suite.Require().NotNil(after.Detail, "the job's evidence is written")

		suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeMemberOf, suite.editor(), true))
		suite.Equal(wilson(2, 0), suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf).Score, "votes are still accepted")
		suite.requireFlagMatchesFacts()
	}
}

// One upsert writes the fresh score on a computed link and leaves a hand-made
// link's vote score alone.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestComputedUpsert_WritesScoreOnlyOnComputedLinks() {
	comp1, comp2 := suite.createArtist("Score C1"), suite.createArtist("Score C2")
	hand1, hand2 := suite.createArtist("Score H1"), suite.createArtist("Score H2")
	csrc, ctgt := suite.seedRelationship(comp1, comp2, catalogm.RelationshipTypeSharedBills, 0.1, true)
	suite.Require().NoError(suite.db.Create(&catalogm.ArtistRelationshipAssertion{
		SourceArtistID: csrc, TargetArtistID: ctgt, RelationshipType: catalogm.RelationshipTypeSharedBills,
		Source: catalogm.ConnectionFactSourceShows,
	}).Error)
	_, err := suite.svc.CreateRelationship(hand1, hand2, catalogm.RelationshipTypeSharedBills, suite.editor())
	suite.Require().NoError(err)
	suite.Require().Equal(float32(0), suite.storedLink(hand1, hand2, catalogm.RelationshipTypeSharedBills).Score)

	hsrc, htgt := catalogm.CanonicalOrder(hand1, hand2)
	_, err = suite.svc.upsertAndReconcileDerived(catalogm.RelationshipTypeSharedBills, []catalogm.ArtistRelationship{
		{SourceArtistID: csrc, TargetArtistID: ctgt, RelationshipType: catalogm.RelationshipTypeSharedBills, Score: 0.9, AutoDerived: true},
		{SourceArtistID: hsrc, TargetArtistID: htgt, RelationshipType: catalogm.RelationshipTypeSharedBills, Score: 0.9, AutoDerived: true},
	}, testRunStart())
	suite.Require().NoError(err)

	suite.Equal(float32(0.9), suite.storedLink(comp1, comp2, catalogm.RelationshipTypeSharedBills).Score)
	suite.Equal(float32(0), suite.storedLink(hand1, hand2, catalogm.RelationshipTypeSharedBills).Score)
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor, catalogm.ConnectionFactSourceShows},
		suite.sourcesOf(hand1, hand2, catalogm.RelationshipTypeSharedBills))
	suite.requireFlagMatchesFacts()
}

// ── a job stops finding a link ──

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestJobStopsFindingATwoFactLink_RemovesOnlyItsRow() {
	a1, a2 := suite.createArtist("Lose A"), suite.createArtist("Lose B")
	person := suite.createUser("keeper")
	suite.computeMember(testRunStart(), true, [2]uint{a1, a2})
	_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID, true))
	suite.Require().NotNil(suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf).Detail)
	src, tgt := catalogm.CanonicalOrder(a1, a2)
	suite.Require().NoError(suite.db.Exec(`UPDATE artist_relationships SET backbone_significance = 0.01
		WHERE source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?`,
		src, tgt, catalogm.RelationshipTypeMemberOf).Error)

	suite.computeMember(testRunStart(), true) // a full pass that no longer finds it

	suite.Require().True(suite.linkExists(a1, a2, catalogm.RelationshipTypeMemberOf), "the person's fact keeps the link")
	rows := suite.linkAssertions(a1, a2, catalogm.RelationshipTypeMemberOf)
	suite.Require().Len(rows, 1)
	suite.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
	suite.Equal(person.ID, *rows[0].AssertedByUserID)
	link := suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf)
	suite.False(link.AutoDerived)
	suite.Equal(wilson(1, 0), link.Score, "the score stays the vote score")
	suite.Nil(link.Detail, "the removed job's evidence goes with its fact")
	suite.Nil(link.BackboneSignificance, "the removed job's significance goes with its fact")
	suite.Len(suite.votesOn(src, tgt, catalogm.RelationshipTypeMemberOf), 1, "the votes stay")
	suite.requireFlagMatchesFacts()
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestJobStopsFindingAComputedLink_RemovesTheLink() {
	a1, a2 := suite.createArtist("Gone A"), suite.createArtist("Gone B")
	r1, r2 := suite.createArtist("Rowless A"), suite.createArtist("Rowless B")
	suite.computeMember(testRunStart(), true, [2]uint{a1, a2})
	// A computed link with no assertion row at all is still swept.
	suite.Require().NoError(suite.insertComputedLink(r1, r2, catalogm.RelationshipTypeMemberOf))

	suite.computeMember(testRunStart(), true)

	suite.False(suite.linkExists(a1, a2, catalogm.RelationshipTypeMemberOf))
	suite.False(suite.linkExists(r1, r2, catalogm.RelationshipTypeMemberOf))
	var rows int64
	suite.Require().NoError(suite.db.Model(&catalogm.ArtistRelationshipAssertion{}).Count(&rows).Error)
	suite.Zero(rows)
	suite.requireFlagMatchesFacts()
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestSharedBillsStopsFinding_SameRuleAsMusicBrainz() {
	two1, two2 := suite.createArtist("Bills Two A"), suite.createArtist("Bills Two B")
	one1, one2 := suite.createArtist("Bills One A"), suite.createArtist("Bills One B")
	for _, pair := range [][2]uint{{two1, two2}, {one1, one2}} {
		show := suite.createShow("Shared")
		suite.addArtistToShow(show, pair[0])
		suite.addArtistToShow(show, pair[1])
	}
	_, err := suite.svc.DeriveSharedBills(1)
	suite.Require().NoError(err)
	_, err = suite.svc.CreateRelationship(two1, two2, catalogm.RelationshipTypeSharedBills, suite.editor())
	suite.Require().NoError(err)

	_, err = suite.svc.DeriveSharedBills(2) // one shared show no longer qualifies
	suite.Require().NoError(err)

	suite.Equal([]string{catalogm.ConnectionFactSourceEditor}, suite.sourcesOf(two1, two2, catalogm.RelationshipTypeSharedBills))
	suite.False(suite.linkExists(one1, one2, catalogm.RelationshipTypeSharedBills))
	suite.requireFlagMatchesFacts()
}

// Each type has exactly one computing job (ComputedRelationshipSource maps a
// type to one source) and the type is part of a link's key, so two jobs never
// assert one link. Should a second source's row sit on a computed link, the
// job removes only its own.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestSweep_RemovesOnlyItsOwnSource() {
	a1, a2 := suite.createArtist("Own A"), suite.createArtist("Own B")
	show := suite.createShow("Own")
	suite.addArtistToShow(show, a1)
	suite.addArtistToShow(show, a2)
	_, err := suite.svc.DeriveSharedBills(1)
	suite.Require().NoError(err)
	src, tgt := catalogm.CanonicalOrder(a1, a2)
	suite.Require().NoError(suite.db.Create(&catalogm.ArtistRelationshipAssertion{
		SourceArtistID: src, TargetArtistID: tgt, RelationshipType: catalogm.RelationshipTypeSharedBills,
		Source: catalogm.ConnectionFactSourceRosters,
	}).Error)

	_, err = suite.svc.DeriveSharedLabels(1)
	suite.Require().NoError(err)
	suite.Equal([]string{catalogm.ConnectionFactSourceRosters, catalogm.ConnectionFactSourceShows},
		suite.sourcesOf(a1, a2, catalogm.RelationshipTypeSharedBills), "another type's job touches nothing here")

	_, err = suite.svc.DeriveSharedBills(2)
	suite.Require().NoError(err)
	suite.Equal([]string{catalogm.ConnectionFactSourceRosters},
		suite.sourcesOf(a1, a2, catalogm.RelationshipTypeSharedBills), "the shows job removed only its own row")
	suite.requireFlagMatchesFacts()
}

// Two passes of one job overlap: the pass that started first sweeps after the
// later one wrote. A computed link the later pass created stays, and the next
// pass that does not find it removes it. The later pass's row on a person's
// link goes with the earlier sweep, and the next pass that finds the link puts
// it back.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestOverlappingPass_KeepsWhatTheOtherPassWrote() {
	n1, n2 := suite.createArtist("Overlap New A"), suite.createArtist("Overlap New B")
	p1, p2 := suite.createArtist("Overlap Person A"), suite.createArtist("Overlap Person B")
	_, err := suite.svc.CreateRelationship(p1, p2, catalogm.RelationshipTypeMemberOf, suite.editor())
	suite.Require().NoError(err)

	earlier := testRunStart()
	time.Sleep(2 * time.Millisecond)
	suite.computeMember(testRunStart(), false, [2]uint{n1, n2}, [2]uint{p1, p2})
	suite.computeMember(earlier, true)

	suite.True(suite.linkExists(n1, n2, catalogm.RelationshipTypeMemberOf), "a link the later pass wrote stays")
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor},
		suite.sourcesOf(p1, p2, catalogm.RelationshipTypeMemberOf), "a hand-made link loses the stale row")
	suite.requireFlagMatchesFacts()

	suite.computeMember(testRunStart(), true, [2]uint{p1, p2})
	suite.False(suite.linkExists(n1, n2, catalogm.RelationshipTypeMemberOf))
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor, catalogm.ConnectionFactSourceMusicBrainz},
		suite.sourcesOf(p1, p2, catalogm.RelationshipTypeMemberOf), "the next pass that finds it puts the row back")
	suite.requireFlagMatchesFacts()
}

// A vote during a pass does not keep the job's stale row on a hand-made link.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestVoteDuringAPass_DoesNotKeepAStaleRow() {
	a1, a2 := suite.createArtist("Voted A"), suite.createArtist("Voted B")
	person := suite.createUser("voted")
	suite.computeMember(testRunStart(), true, [2]uint{a1, a2})
	_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID)
	suite.Require().NoError(err)

	runStart := testRunStart()
	time.Sleep(2 * time.Millisecond)
	suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID, true))
	suite.computeMember(runStart, true)

	suite.Equal([]string{catalogm.ConnectionFactSourceEditor}, suite.sourcesOf(a1, a2, catalogm.RelationshipTypeMemberOf))
	suite.Nil(suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf).Detail)
	suite.requireFlagMatchesFacts()
}

// Links that existed before both passes: the later pass finds them again, and
// the earlier pass, sweeping last, leaves the computed link's row and evidence.
// The person's link loses the job's row until the next pass that finds it.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestOverlappingPass_KeepsTheRowsOfWhatTheOtherPassFoundAgain() {
	c1, c2 := suite.createArtist("Refound Computed A"), suite.createArtist("Refound Computed B")
	h1, h2 := suite.createArtist("Refound Hand A"), suite.createArtist("Refound Hand B")
	suite.computeMember(testRunStart(), true, [2]uint{c1, c2}, [2]uint{h1, h2})
	_, err := suite.svc.CreateRelationship(h1, h2, catalogm.RelationshipTypeMemberOf, suite.editor())
	suite.Require().NoError(err)

	earlier := testRunStart()
	time.Sleep(2 * time.Millisecond)
	suite.computeMember(testRunStart(), false, [2]uint{c1, c2}, [2]uint{h1, h2})
	suite.computeMember(earlier, true)

	suite.Equal([]string{catalogm.ConnectionFactSourceMusicBrainz}, suite.sourcesOf(c1, c2, catalogm.RelationshipTypeMemberOf))
	suite.NotNil(suite.storedLink(c1, c2, catalogm.RelationshipTypeMemberOf).Detail)
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor}, suite.sourcesOf(h1, h2, catalogm.RelationshipTypeMemberOf))
	suite.requireFlagMatchesFacts()

	suite.computeMember(testRunStart(), true, [2]uint{c1, c2}, [2]uint{h1, h2})
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor, catalogm.ConnectionFactSourceMusicBrainz},
		suite.sourcesOf(h1, h2, catalogm.RelationshipTypeMemberOf))
	suite.NotNil(suite.storedLink(h1, h2, catalogm.RelationshipTypeMemberOf).Detail)
	suite.requireFlagMatchesFacts()
}

// A MusicBrainz pass with a failed lookup writes what it found and keeps every
// link of the artist it got no answer for, computed or two-fact.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzPartialPass_KeepsTheUnansweredArtistsLinks() {
	a := suite.createArtistWithMBID("Part A", "mbid-part-a")
	b := suite.createArtistWithMBID("Part B", "mbid-part-b")
	c := suite.createArtistWithMBID("Part C", "mbid-part-c")
	d := suite.createArtistWithMBID("Part D", "mbid-part-d")
	suite.computeMember(testRunStart(), true, [2]uint{a, c}, [2]uint{c, d})
	_, err := suite.svc.CreateRelationship(c, d, catalogm.RelationshipTypeMemberOf, suite.editor())
	suite.Require().NoError(err)

	suite.svc.SetArtistRelsClient(&failingMBRels{
		ok: map[string][]MBArtistRel{
			"mbid-part-a": {{Type: "member of band", PeerMBID: "mbid-part-b"}},
			"mbid-part-b": {{Type: "member of band", PeerMBID: "mbid-part-a"}},
		},
		failMBID: "mbid-part-c",
	})
	defer suite.svc.SetArtistRelsClient(nil)

	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Require().Equal(1, result.LookupsFailed)

	suite.Equal([]string{catalogm.ConnectionFactSourceMusicBrainz}, suite.sourcesOf(a, b, catalogm.RelationshipTypeMemberOf))
	suite.Equal([]string{catalogm.ConnectionFactSourceMusicBrainz}, suite.sourcesOf(a, c, catalogm.RelationshipTypeMemberOf))
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor, catalogm.ConnectionFactSourceMusicBrainz},
		suite.sourcesOf(c, d, catalogm.RelationshipTypeMemberOf))
	suite.requireFlagMatchesFacts()
}

// ── deleting a two-fact link ──

// The delete endpoint removes the link with all its rows and votes; the job's
// next pass re-creates it computed-only.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeletingATwoFactLink_JobRecreatesItComputedOnly() {
	a1, a2 := suite.createArtist("Del A"), suite.createArtist("Del B")
	person := suite.createUser("deleted")
	suite.computeMember(testRunStart(), true, [2]uint{a1, a2})
	_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID, true))

	suite.Require().NoError(suite.svc.DeleteRelationship(a1, a2, catalogm.RelationshipTypeMemberOf))
	suite.False(suite.linkExists(a1, a2, catalogm.RelationshipTypeMemberOf))
	suite.Empty(suite.linkAssertions(a1, a2, catalogm.RelationshipTypeMemberOf))
	suite.Zero(suite.voteRowsTotal())

	suite.computeMember(testRunStart(), true, [2]uint{a1, a2})
	link := suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf)
	suite.True(link.AutoDerived)
	suite.Equal(float32(1), link.Score)
	suite.Equal([]string{catalogm.ConnectionFactSourceMusicBrainz}, suite.sourcesOf(a1, a2, catalogm.RelationshipTypeMemberOf))
	suite.requireFlagMatchesFacts()
}

// ── artist merge ──

// Both artists hold a two-fact link to the same third artist. The losing
// artist's link goes with its rows and votes; the canonical artist's link
// keeps both rows and its votes; no row is left without its link.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMergeArtists_WithTwoFactLinks() {
	canonical, loser, other := suite.createArtist("Merge Keep"), suite.createArtist("Merge Lose"), suite.createArtist("Merge Other")
	person := suite.createUser("merger")
	suite.computeMember(testRunStart(), true, [2]uint{canonical, other}, [2]uint{loser, other}, [2]uint{canonical, loser})
	for _, pair := range [][2]uint{{canonical, other}, {loser, other}, {canonical, loser}} {
		_, err := suite.svc.CreateRelationship(pair[0], pair[1], catalogm.RelationshipTypeMemberOf, person.ID)
		suite.Require().NoError(err)
		suite.Require().NoError(suite.svc.Vote(pair[0], pair[1], catalogm.RelationshipTypeMemberOf, person.ID, true))
	}

	_, err := NewArtistService(suite.db).MergeArtists(canonical, loser)
	suite.Require().NoError(err)

	suite.Equal([]string{catalogm.ConnectionFactSourceEditor, catalogm.ConnectionFactSourceMusicBrainz},
		suite.sourcesOf(canonical, other, catalogm.RelationshipTypeMemberOf))
	src, tgt := catalogm.CanonicalOrder(canonical, other)
	suite.Len(suite.votesOn(src, tgt, catalogm.RelationshipTypeMemberOf), 1)
	var leftovers int64
	suite.Require().NoError(suite.db.Raw(`
		SELECT (SELECT count(*) FROM artist_relationship_assertions WHERE source_artist_id = @id OR target_artist_id = @id)
		     + (SELECT count(*) FROM artist_relationship_votes WHERE source_artist_id = @id OR target_artist_id = @id)
		     + (SELECT count(*) FROM artist_relationships WHERE source_artist_id = @id OR target_artist_id = @id)`,
		map[string]interface{}{"id": loser}).Scan(&leftovers).Error)
	suite.Zero(leftovers)
	suite.requireFlagMatchesFacts()
}

// ── a person and a sweep at the same moment ──

// waitForLockWaiter waits until a backend of this database is blocked on a
// lock, or fails after a few seconds.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) waitForLockWaiter() {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var waiting int64
		suite.Require().NoError(suite.db.Raw(`
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting).Error)
		if waiting > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	suite.FailNow("no backend waited on a lock")
}

// The sweep reads the link as computed and stale, then waits on the row lock a
// person's open create holds. Once the create commits, the sweep's delete
// finds the link hand-made and keeps it; the job's row still goes.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestSweepRacingAPersonsCreate_KeepsTheLink() {
	a1, a2 := suite.createArtist("Race A"), suite.createArtist("Race B")
	person := suite.createUser("racer")
	suite.computeMember(testRunStart(), true, [2]uint{a1, a2})

	create := suite.db.Begin()
	suite.Require().NoError(create.Error)
	committed := false
	defer func() {
		if !committed {
			create.Rollback()
		}
	}()
	_, err := NewArtistRelationshipService(create).CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID)
	suite.Require().NoError(err)

	sweepDone := make(chan error, 1)
	go func() {
		_, err := suite.svc.writeComputedLinks(catalogm.RelationshipTypeMemberOf, nil, testRunStart(), true)
		sweepDone <- err
	}()
	suite.waitForLockWaiter()
	select {
	case err := <-sweepDone:
		suite.FailNow("the sweep finished while the create held the link", "err: %v", err)
	default:
	}

	suite.Require().NoError(create.Commit().Error)
	committed = true
	select {
	case err := <-sweepDone:
		suite.Require().NoError(err)
	case <-time.After(10 * time.Second):
		suite.FailNow("the sweep did not finish after the create committed")
	}

	suite.Require().True(suite.linkExists(a1, a2, catalogm.RelationshipTypeMemberOf), "the person's link survives")
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor}, suite.sourcesOf(a1, a2, catalogm.RelationshipTypeMemberOf),
		"the job's leftover row is removed")
	suite.False(suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf).AutoDerived)
	suite.requireFlagMatchesFacts()

	// The next pass that again does not find it changes nothing.
	suite.computeMember(testRunStart(), true)
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor}, suite.sourcesOf(a1, a2, catalogm.RelationshipTypeMemberOf))
	suite.requireFlagMatchesFacts()
}

// The create that loses the race to a sweep's delete creates a fresh
// hand-made link once the sweep commits.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestPersonsCreateRacingASweep_CreatesTheLinkAfresh() {
	a1, a2 := suite.createArtist("Late A"), suite.createArtist("Late B")
	person := suite.createUser("late")
	suite.computeMember(testRunStart(), true, [2]uint{a1, a2})

	sweep := suite.db.Begin()
	suite.Require().NoError(sweep.Error)
	committed := false
	defer func() {
		if !committed {
			sweep.Rollback()
		}
	}()
	_, err := NewArtistRelationshipService(sweep).writeComputedLinks(catalogm.RelationshipTypeMemberOf, nil, testRunStart(), true)
	suite.Require().NoError(err)

	createDone := make(chan error, 1)
	go func() {
		_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID)
		createDone <- err
	}()
	suite.waitForLockWaiter()
	suite.Require().NoError(sweep.Commit().Error)
	committed = true
	select {
	case err := <-createDone:
		suite.Require().NoError(err)
	case <-time.After(10 * time.Second):
		suite.FailNow("the create did not finish after the sweep committed")
	}

	link := suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf)
	suite.False(link.AutoDerived)
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor}, suite.sourcesOf(a1, a2, catalogm.RelationshipTypeMemberOf))
	suite.requireFlagMatchesFacts()
}

// A sweep deletes the link after the person's insert collided with it and
// before the person's lock: the create inserts the link afresh.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestPersonsCreate_LinkDeletedBeforeTheLock_CreatesItAfresh() {
	a1, a2 := suite.createArtist("Gap A"), suite.createArtist("Gap B")
	person := suite.createUser("gap")
	suite.computeMember(testRunStart(), true, [2]uint{a1, a2})
	src, tgt := catalogm.CanonicalOrder(a1, a2)

	const cbName = "test:delete_link_before_lock"
	deleted := false
	suite.Require().NoError(suite.db.Callback().Query().Before("gorm:query").Register(cbName, func(tx *gorm.DB) {
		if _, locking := tx.Statement.Clauses["FOR"]; !locking || deleted {
			return
		}
		deleted = true
		suite.Require().NoError(suite.db.Exec(`DELETE FROM artist_relationships
			WHERE source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?`,
			src, tgt, catalogm.RelationshipTypeMemberOf).Error)
	}))
	defer func() { suite.Require().NoError(suite.db.Callback().Query().Remove(cbName)) }()

	_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, person.ID)
	suite.Require().NoError(err)
	suite.Require().True(deleted, "the link was deleted between the insert and the lock")

	link := suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf)
	suite.False(link.AutoDerived)
	suite.Equal(float32(0), link.Score, "a new hand-made link's score")
	suite.Equal([]string{catalogm.ConnectionFactSourceEditor}, suite.sourcesOf(a1, a2, catalogm.RelationshipTypeMemberOf))
	suite.requireFlagMatchesFacts()
}
