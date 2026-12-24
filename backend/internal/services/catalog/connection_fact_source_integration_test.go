package catalog

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

// Connection fact sources: every writer of an artist link, roster row, album
// label or release records where the fact came from, and the database refuses
// what the rules forbid.

// ── helpers ──

func (suite *ArtistRelationshipServiceIntegrationTestSuite) linkAssertions(a, b uint, relType string) []catalogm.ArtistRelationshipAssertion {
	src, tgt := catalogm.CanonicalOrder(a, b)
	var rows []catalogm.ArtistRelationshipAssertion
	suite.Require().NoError(suite.db.
		Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?", src, tgt, relType).
		Order("source").Find(&rows).Error)
	return rows
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) storedLink(a, b uint, relType string) catalogm.ArtistRelationship {
	src, tgt := catalogm.CanonicalOrder(a, b)
	var rel catalogm.ArtistRelationship
	suite.Require().NoError(suite.db.
		Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?", src, tgt, relType).
		Take(&rel).Error)
	return rel
}

// requireOneComputedAssertion asserts the link carries exactly one row, of
// source, with no asserter and the link's own created_at.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) requireOneComputedAssertion(a, b uint, relType, source string) {
	rows := suite.linkAssertions(a, b, relType)
	suite.Require().Len(rows, 1, "a computed link carries exactly one assertion row")
	suite.Equal(source, rows[0].Source)
	suite.Nil(rows[0].AssertedByUserID, "a computed row records no asserter")
	suite.Require().NotNil(rows[0].CreatedAt)
	suite.True(suite.storedLink(a, b, relType).CreatedAt.Equal(*rows[0].CreatedAt),
		"a computed row's created_at is when its job first computed the link")
}

// ── the vocabulary ──

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestConnectionFactSourceConstantsMatchTable() {
	var names []string
	suite.Require().NoError(suite.db.Raw(`SELECT name FROM connection_fact_sources`).Scan(&names).Error)
	suite.ElementsMatch(catalogm.ConnectionFactSources(), names)
	suite.Len(names, 9)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestEveryComputedSourceIsInTheVocabulary() {
	for _, relType := range []string{
		catalogm.RelationshipTypeSharedBills, catalogm.RelationshipTypeSharedLabel,
		catalogm.RelationshipTypeRadioCooccurrence, catalogm.RelationshipTypeMemberOf,
		catalogm.RelationshipTypeSideProject,
	} {
		source, ok := catalogm.ComputedRelationshipSource(relType)
		suite.True(ok, relType)
		suite.Contains(catalogm.ConnectionFactSources(), source, relType)
	}
	_, ok := catalogm.ComputedRelationshipSource(catalogm.RelationshipTypeSimilar)
	suite.False(ok, "no job computes similar links")
}

// ── what the database refuses ──

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDatabaseRefusesSourceOutsideTheLookup() {
	a1, a2 := suite.createArtist("Refuse A"), suite.createArtist("Refuse B")
	suite.Require().NoError(suite.insertComputedLink(a1, a2, catalogm.RelationshipTypeSharedBills))
	src, tgt := catalogm.CanonicalOrder(a1, a2)

	err := suite.db.Exec(`INSERT INTO artist_relationship_assertions
		(source_artist_id, target_artist_id, relationship_type, source) VALUES (?, ?, ?, 'scraper')`,
		src, tgt, catalogm.RelationshipTypeSharedBills).Error
	suite.Error(err, "a link source outside connection_fact_sources is refused")

	label := suite.createLabel("Refuse Label")
	err = suite.db.Exec(`INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'scraper')`, a1, label).Error
	suite.Error(err, "a roster source outside connection_fact_sources is refused")

	err = suite.db.Exec(`INSERT INTO releases (title, slug, data_source) VALUES ('Refused', 'refused-src', 'scraper')`).Error
	suite.Error(err, "a release data_source outside connection_fact_sources is refused")

	var releaseID uint
	suite.Require().NoError(suite.db.Raw(`INSERT INTO releases (title, slug) VALUES ('Album Refused', 'album-refused-src') RETURNING id`).Scan(&releaseID).Error)
	suite.Require().NoError(suite.db.Exec(`INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)`, releaseID, label).Error)
	err = suite.db.Exec(`INSERT INTO release_label_assertions (release_id, label_id, source) VALUES (?, ?, 'scraper')`, releaseID, label).Error
	suite.Error(err, "an album-label source outside connection_fact_sources is refused")
	suite.Require().NoError(suite.db.Exec(`DELETE FROM releases WHERE id = ?`, releaseID).Error)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDatabaseRefusesAnAsserterOnANonEditorRow() {
	a1, a2 := suite.createArtist("Asserter A"), suite.createArtist("Asserter B")
	user := suite.createUser("asserter")
	suite.Require().NoError(suite.insertComputedLink(a1, a2, catalogm.RelationshipTypeSharedBills))
	src, tgt := catalogm.CanonicalOrder(a1, a2)

	err := suite.db.Exec(`INSERT INTO artist_relationship_assertions
		(source_artist_id, target_artist_id, relationship_type, source, asserted_by_user_id) VALUES (?, ?, ?, 'shows', ?)`,
		src, tgt, catalogm.RelationshipTypeSharedBills, user.ID).Error
	suite.Error(err, "a link row of a non-editor source cannot name an asserter")

	label := suite.createLabel("Asserter Label")
	err = suite.db.Exec(`INSERT INTO artist_labels (artist_id, label_id, source, asserted_by_user_id) VALUES (?, ?, 'seed', ?)`,
		a1, label, user.ID).Error
	suite.Error(err, "a roster row of a non-editor source cannot name an asserter")

	var releaseID uint
	suite.Require().NoError(suite.db.Raw(`INSERT INTO releases (title, slug) VALUES ('Asserted', 'asserted-rl') RETURNING id`).Scan(&releaseID).Error)
	suite.Require().NoError(suite.db.Exec(`INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)`, releaseID, label).Error)
	err = suite.db.Exec(`INSERT INTO release_label_assertions (release_id, label_id, source, asserted_by_user_id) VALUES (?, ?, 'unknown', ?)`,
		releaseID, label, user.ID).Error
	suite.Error(err, "an album-label row of a non-editor source cannot name an asserter")
	suite.Require().NoError(suite.db.Exec(`DELETE FROM releases WHERE id = ?`, releaseID).Error)
}

// A roster insert that names no source is recorded as unknown (the previous
// release's code writes exactly that), while a Go writer that forgets to name
// one is refused rather than silently recorded.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestARosterRowWithNoSourceIsRecordedUnknown() {
	a, b := suite.createArtist("No Source A"), suite.createArtist("No Source B")
	label := suite.createLabel("No Source Label")

	suite.Require().NoError(suite.db.Exec(`INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)`, a, label).Error)
	var source string
	suite.Require().NoError(suite.db.Raw(`SELECT source FROM artist_labels WHERE artist_id = ? AND label_id = ?`, a, label).Scan(&source).Error)
	suite.Equal(catalogm.ConnectionFactSourceUnknown, source)

	err := suite.db.Create(&catalogm.ArtistLabel{ArtistID: b, LabelID: label}).Error
	suite.Error(err, "a model written with an empty Source is refused by the foreign key")
}

// ── the hand-made writer ──

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestCreateRelationship_RecordsTheEditorAndThePerson() {
	a1, a2 := suite.createArtist("Editor A"), suite.createArtist("Editor B")
	user := suite.createUser("linker")

	_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, user.ID)
	suite.Require().NoError(err)

	rows := suite.linkAssertions(a1, a2, catalogm.RelationshipTypeMemberOf)
	suite.Require().Len(rows, 1)
	suite.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
	suite.Require().NotNil(rows[0].AssertedByUserID)
	suite.Equal(user.ID, *rows[0].AssertedByUserID)
	suite.NotNil(rows[0].CreatedAt, "a new row records when it was asserted")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestCreateRelationship_RefusesWithoutAPersonAndWritesNothing() {
	a1, a2 := suite.createArtist("Nobody A"), suite.createArtist("Nobody B")

	_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeSimilar, 0)
	suite.Error(err)

	var links int64
	suite.Require().NoError(suite.db.Model(&catalogm.ArtistRelationship{}).Count(&links).Error)
	suite.Zero(links)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestPurgingTheAsserterKeepsTheFact() {
	a1, a2 := suite.createArtist("Purge A"), suite.createArtist("Purge B")
	user := suite.createUser("purged")
	_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeSimilar, user.ID)
	suite.Require().NoError(err)

	suite.Require().NoError(suite.db.Unscoped().Delete(&authm.User{}, user.ID).Error)

	rows := suite.linkAssertions(a1, a2, catalogm.RelationshipTypeSimilar)
	suite.Require().Len(rows, 1, "the fact stays when its asserter's account goes")
	suite.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
	suite.Nil(rows[0].AssertedByUserID, "the asserter is cleared")
}

// ── the computed writers ──

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveSharedBills_RecordsShows() {
	a1, a2 := suite.createArtist("Bills A"), suite.createArtist("Bills B")
	for i := 0; i < 2; i++ {
		show := suite.createShow("Bill")
		suite.addArtistToShow(show, a1)
		suite.addArtistToShow(show, a2)
	}

	_, err := suite.svc.DeriveSharedBills(2)
	suite.Require().NoError(err)
	suite.requireOneComputedAssertion(a1, a2, catalogm.RelationshipTypeSharedBills, catalogm.ConnectionFactSourceShows)

	// A second run finds its row present and adds nothing.
	_, err = suite.svc.DeriveSharedBills(2)
	suite.Require().NoError(err)
	suite.requireOneComputedAssertion(a1, a2, catalogm.RelationshipTypeSharedBills, catalogm.ConnectionFactSourceShows)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveSharedLabels_RecordsRosters() {
	a1, a2 := suite.createArtist("Roster A"), suite.createArtist("Roster B")
	label := suite.createLabel("Shared Roster")
	suite.addArtistToLabel(label, a1)
	suite.addArtistToLabel(label, a2)

	_, err := suite.svc.DeriveSharedLabels(1)
	suite.Require().NoError(err)
	suite.requireOneComputedAssertion(a1, a2, catalogm.RelationshipTypeSharedLabel, catalogm.ConnectionFactSourceRosters)

	// rosters names the link computed from the rosters; the roster rows keep
	// their own source.
	var rosterSources []string
	suite.Require().NoError(suite.db.Raw(`SELECT DISTINCT source FROM artist_labels WHERE label_id = ?`, label).Scan(&rosterSources).Error)
	suite.Equal([]string{catalogm.ConnectionFactSourceUnknown}, rosterSources)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDerive_GivesAComputedLinkWithNoRowItsSource() {
	a1, a2 := suite.createArtist("Heal A"), suite.createArtist("Heal B")
	label := suite.createLabel("Heal Roster")
	suite.addArtistToLabel(label, a1)
	suite.addArtistToLabel(label, a2)
	suite.Require().NoError(suite.insertComputedLink(a1, a2, catalogm.RelationshipTypeSharedLabel))
	suite.Require().Empty(suite.linkAssertions(a1, a2, catalogm.RelationshipTypeSharedLabel))

	_, err := suite.svc.DeriveSharedLabels(1)
	suite.Require().NoError(err)
	suite.requireOneComputedAssertion(a1, a2, catalogm.RelationshipTypeSharedLabel, catalogm.ConnectionFactSourceRosters)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDerive_ALinkNotRederivedLosesItsRows() {
	a1, a2 := suite.createArtist("Stale A"), suite.createArtist("Stale B")
	show := suite.createShow("Once")
	suite.addArtistToShow(show, a1)
	suite.addArtistToShow(show, a2)

	_, err := suite.svc.DeriveSharedBills(1)
	suite.Require().NoError(err)
	suite.Require().Len(suite.linkAssertions(a1, a2, catalogm.RelationshipTypeSharedBills), 1)

	// One shared show no longer qualifies at two: the sweep deletes the link,
	// and its assertion row goes with it.
	_, err = suite.svc.DeriveSharedBills(2)
	suite.Require().NoError(err)
	var orphans int64
	suite.Require().NoError(suite.db.Model(&catalogm.ArtistRelationshipAssertion{}).Count(&orphans).Error)
	suite.Zero(orphans)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzPersist_RecordsMusicBrainzOnFullAndPartialPasses() {
	for _, reconcile := range []bool{true, false} {
		a1 := suite.createArtist(fmt.Sprintf("MB A %v", reconcile))
		a2 := suite.createArtist(fmt.Sprintf("MB B %v", reconcile))
		src, tgt := catalogm.CanonicalOrder(a1, a2)
		rels := []catalogm.ArtistRelationship{{
			SourceArtistID: src, TargetArtistID: tgt,
			RelationshipType: catalogm.RelationshipTypeSideProject, Score: 1, AutoDerived: true,
		}}
		_, err := suite.svc.writeComputedLinks(catalogm.RelationshipTypeSideProject, rels, time.Now(), reconcile)
		suite.Require().NoError(err)
		suite.requireOneComputedAssertion(a1, a2, catalogm.RelationshipTypeSideProject, catalogm.ConnectionFactSourceMusicBrainz)
	}
}

// A computed upsert that lands on a hand-made link adds the job's row beside
// the editor row, and the link stays hand-made with its asserter.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestComputedUpsertOnAHandMadeLinkAddsItsRowBesideTheEditor() {
	for _, reconcile := range []bool{true, false} {
		a1 := suite.createArtist(fmt.Sprintf("Hand A %v", reconcile))
		a2 := suite.createArtist(fmt.Sprintf("Hand B %v", reconcile))
		user := suite.createUser("hand")
		_, err := suite.svc.CreateRelationship(a1, a2, catalogm.RelationshipTypeMemberOf, user.ID)
		suite.Require().NoError(err)

		src, tgt := catalogm.CanonicalOrder(a1, a2)
		rels := []catalogm.ArtistRelationship{{
			SourceArtistID: src, TargetArtistID: tgt,
			RelationshipType: catalogm.RelationshipTypeMemberOf, Score: 1, AutoDerived: true,
		}}
		_, err = suite.svc.writeComputedLinks(catalogm.RelationshipTypeMemberOf, rels, time.Now(), reconcile)
		suite.Require().NoError(err)

		suite.False(suite.storedLink(a1, a2, catalogm.RelationshipTypeMemberOf).AutoDerived, "the link stays hand-made")
		rows := suite.linkAssertions(a1, a2, catalogm.RelationshipTypeMemberOf)
		suite.Require().Len(rows, 2, "reconcile=%v", reconcile)
		suite.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
		suite.Require().NotNil(rows[0].AssertedByUserID)
		suite.Equal(user.ID, *rows[0].AssertedByUserID)
		suite.Equal(catalogm.ConnectionFactSourceMusicBrainz, rows[1].Source)
		suite.Nil(rows[1].AssertedByUserID)
	}
	suite.requireFlagMatchesFacts()
}

// ── radio ──

func (s *RadioAffinitySyncSuite) radioAssertions(a, b uint) []catalogm.ArtistRelationshipAssertion {
	var rows []catalogm.ArtistRelationshipAssertion
	s.Require().NoError(s.db.Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?",
		a, b, catalogm.RelationshipTypeRadioCooccurrence).Find(&rows).Error)
	return rows
}

func (s *RadioAffinitySyncSuite) orderedPair(prefix string) (uint, uint) {
	x := s.createArtist(prefix+" A", prefix+"-a")
	y := s.createArtist(prefix+" B", prefix+"-b")
	return catalogm.CanonicalOrder(x.ID, y.ID)
}

func (s *RadioAffinitySyncSuite) TestSync_RecordsRadioOnACreatedLink() {
	lo, hi := s.orderedPair("radio-src-create")
	s.insertAffinity(lo, hi, 5, 3, 1)

	_, err := s.svc.SyncAffinityToRelationships()
	s.Require().NoError(err)

	rows := s.radioAssertions(lo, hi)
	s.Require().Len(rows, 1)
	s.Equal(catalogm.ConnectionFactSourceRadio, rows[0].Source)
	s.Nil(rows[0].AssertedByUserID)
	s.NotNil(rows[0].CreatedAt)
}

// A kept computed link gets its radio row and the fresh score; a hand-made
// link gets the radio row beside its editor row and keeps its vote score.
func (s *RadioAffinitySyncSuite) TestSync_GivesAKeptLinkItsRowAndKeepsAHandMadeScore() {
	lo, hi := s.orderedPair("radio-src-kept")
	s.Require().NoError(s.db.Create(&catalogm.ArtistRelationship{
		SourceArtistID: lo, TargetArtistID: hi,
		RelationshipType: catalogm.RelationshipTypeRadioCooccurrence, Score: 0.7, AutoDerived: true,
	}).Error)
	s.insertAffinity(lo, hi, 5, 3, 1)

	handLo, handHi := s.orderedPair("radio-src-hand")
	s.Require().NoError(s.db.Create(&catalogm.ArtistRelationship{
		SourceArtistID: handLo, TargetArtistID: handHi,
		RelationshipType: catalogm.RelationshipTypeRadioCooccurrence, Score: 0.7, AutoDerived: false,
	}).Error)
	s.Require().NoError(s.db.Create(&catalogm.ArtistRelationshipAssertion{
		SourceArtistID: handLo, TargetArtistID: handHi,
		RelationshipType: catalogm.RelationshipTypeRadioCooccurrence, Source: catalogm.ConnectionFactSourceEditor,
	}).Error)
	s.insertAffinity(handLo, handHi, 5, 3, 1)

	_, err := s.svc.SyncAffinityToRelationships()
	s.Require().NoError(err)

	rows := s.radioAssertions(lo, hi)
	s.Require().Len(rows, 1, "an updated computed link gets its radio row")
	s.Equal(catalogm.ConnectionFactSourceRadio, rows[0].Source)

	handRows := s.radioAssertions(handLo, handHi)
	s.Require().Len(handRows, 2, "a hand-made link gets the radio row beside its own")
	var sources []string
	for _, r := range handRows {
		sources = append(sources, r.Source)
	}
	s.ElementsMatch([]string{catalogm.ConnectionFactSourceEditor, catalogm.ConnectionFactSourceRadio}, sources)

	s.Equal(float32(0.1), s.radioScore(lo, hi), "a computed link takes the fresh score (5 / 50)")
	s.Equal(float32(0.7), s.radioScore(handLo, handHi), "a hand-made link keeps its vote score")
	n, err := linksWhoseFlagDisagrees(s.db)
	s.Require().NoError(err)
	s.Zero(n)
}

func (s *RadioAffinitySyncSuite) radioScore(a, b uint) float32 {
	var score float32
	s.Require().NoError(s.db.Raw(`SELECT score FROM artist_relationships
		WHERE source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?`,
		a, b, catalogm.RelationshipTypeRadioCooccurrence).Scan(&score).Error)
	return score
}

// A failure to record the radio sources is reported on the result without
// failing the sync: the links are written, and Failed still counts pairs only.
func (s *RadioAffinitySyncSuite) TestSync_ASourcesFailureIsReportedNotFatal() {
	// A created link is written with its row, so only a kept link that lacks
	// one reaches the sources step.
	lo, hi := s.orderedPair("radio-src-fail")
	s.Require().NoError(s.db.Create(&catalogm.ArtistRelationship{
		SourceArtistID: lo, TargetArtistID: hi,
		RelationshipType: catalogm.RelationshipTypeRadioCooccurrence, Score: 0.7, AutoDerived: true,
	}).Error)
	s.insertAffinity(lo, hi, 5, 3, 1)
	newLo, newHi := s.orderedPair("radio-src-fail-new")
	s.insertAffinity(newLo, newHi, 5, 3, 1)

	const cbName = "test:fail_assert_computed_relationships"
	s.Require().NoError(s.db.Callback().Raw().Before("gorm:raw").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement != nil && strings.Contains(tx.Statement.SQL.String(), "INSERT INTO artist_relationship_assertions") {
			_ = tx.AddError(fmt.Errorf("simulated sources failure"))
		}
	}))
	defer func() {
		s.Require().NoError(s.db.Callback().Raw().Remove(cbName))
	}()

	result, err := s.svc.SyncAffinityToRelationships()
	s.Require().NoError(err)
	s.Require().Error(result.SourcesErr)
	s.Contains(result.SourcesErr.Error(), "simulated sources failure")
	s.Equal(1, result.Created)
	s.Equal(1, result.Updated)
	s.Equal(0, result.Failed)
	s.Equal(float32(0.1), s.radioScore(lo, hi), "the kept link is still written")
	// The kept link is left without its row by the simulated failure, so only
	// the flag half of the whole-table check applies.
	n, err := linksWhoseFlagDisagrees(s.db)
	s.Require().NoError(err)
	s.Zero(n)
}

// Radio no longer finds a link a person also asserts: the link keeps the
// person's row, its score and its votes; radio's row and evidence go.
func (s *RadioAffinitySyncSuite) TestSync_StopsFindingATwoFactLink_RemovesOnlyItsRow() {
	lo, hi := s.orderedPair("radio-two-fact")
	person := s.createVoter("radio-two-fact")
	detail := json.RawMessage(`{"co_occurrence_count": 9}`)
	significance := 0.01
	s.Require().NoError(s.db.Create(&catalogm.ArtistRelationship{
		SourceArtistID: lo, TargetArtistID: hi, RelationshipType: catalogm.RelationshipTypeRadioCooccurrence,
		Score: 0.7, AutoDerived: false, Detail: &detail, BackboneSignificance: &significance,
	}).Error)
	for _, row := range []catalogm.ArtistRelationshipAssertion{
		{Source: catalogm.ConnectionFactSourceEditor, AssertedByUserID: &person.ID},
		{Source: catalogm.ConnectionFactSourceRadio},
	} {
		row.SourceArtistID, row.TargetArtistID, row.RelationshipType = lo, hi, catalogm.RelationshipTypeRadioCooccurrence
		s.Require().NoError(s.db.Create(&row).Error)
	}
	s.castVote(lo, hi, person.ID)

	result, err := s.svc.SyncAffinityToRelationships()
	s.Require().NoError(err)
	s.Equal(0, result.Deleted)

	rows := s.radioAssertions(lo, hi)
	s.Require().Len(rows, 1)
	s.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
	var link catalogm.ArtistRelationship
	s.Require().NoError(s.db.Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?",
		lo, hi, catalogm.RelationshipTypeRadioCooccurrence).Take(&link).Error)
	s.False(link.AutoDerived)
	s.Equal(float32(0.7), link.Score)
	s.Nil(link.Detail)
	s.Nil(link.BackboneSignificance)
	s.Equal(1, s.radioVotes(lo, hi))
	requireLinksMatchFacts(s, s.db)
}

// A stale computed radio link that carries votes (written before votes on
// computed links were refused) goes with its votes.
func (s *RadioAffinitySyncSuite) TestSync_StaleComputedLinkWithVotes_GoesWithItsVotes() {
	lo, hi := s.orderedPair("radio-legacy-votes")
	voter := s.createVoter("radio-legacy-votes")
	s.Require().NoError(s.db.Create(&catalogm.ArtistRelationship{
		SourceArtistID: lo, TargetArtistID: hi, RelationshipType: catalogm.RelationshipTypeRadioCooccurrence,
		Score: 0.4, AutoDerived: true,
	}).Error)
	s.Require().NoError(s.db.Create(&catalogm.ArtistRelationshipAssertion{
		SourceArtistID: lo, TargetArtistID: hi, RelationshipType: catalogm.RelationshipTypeRadioCooccurrence,
		Source: catalogm.ConnectionFactSourceRadio,
	}).Error)
	s.castVote(lo, hi, voter.ID)

	result, err := s.svc.SyncAffinityToRelationships()
	s.Require().NoError(err)
	s.Equal(1, result.Deleted)
	s.Empty(s.radioAssertions(lo, hi))
	s.Zero(s.radioVotes(lo, hi))
	var links int64
	s.Require().NoError(s.db.Model(&catalogm.ArtistRelationship{}).Where("source_artist_id = ?", lo).Count(&links).Error)
	s.Zero(links)
	requireLinksMatchFacts(s, s.db)
}

func (s *RadioAffinitySyncSuite) createVoter(name string) *authm.User {
	email := fmt.Sprintf("%s-%d@test.com", name, time.Now().UnixNano())
	user := &authm.User{Email: &email, FirstName: &name, IsActive: true, EmailVerified: true}
	s.Require().NoError(s.db.Create(user).Error)
	return user
}

// castVote writes an upvote row directly, as votes on any link once could be.
func (s *RadioAffinitySyncSuite) castVote(a, b, userID uint) {
	s.Require().NoError(s.db.Exec(`INSERT INTO artist_relationship_votes
		(source_artist_id, target_artist_id, relationship_type, user_id, direction, created_at)
		VALUES (?, ?, ?, ?, 1, now())`, a, b, catalogm.RelationshipTypeRadioCooccurrence, userID).Error)
}

func (s *RadioAffinitySyncSuite) radioVotes(a, b uint) int {
	var n int64
	s.Require().NoError(s.db.Model(&catalogm.ArtistRelationshipVote{}).
		Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?",
			a, b, catalogm.RelationshipTypeRadioCooccurrence).Count(&n).Error)
	return int(n)
}

// ── labels ──

func (suite *LabelServiceIntegrationTestSuite) rosterRow(artistID, labelID uint) catalogm.ArtistLabel {
	var row catalogm.ArtistLabel
	suite.Require().NoError(suite.db.Where("artist_id = ? AND label_id = ?", artistID, labelID).Take(&row).Error)
	return row
}

func (suite *LabelServiceIntegrationTestSuite) albumLabelAssertions(releaseID, labelID uint) []catalogm.ReleaseLabelAssertion {
	var rows []catalogm.ReleaseLabelAssertion
	suite.Require().NoError(suite.db.Where("release_id = ? AND label_id = ?", releaseID, labelID).
		Order("source").Find(&rows).Error)
	return rows
}

func (suite *LabelServiceIntegrationTestSuite) TestAddArtistToLabel_RecordsTheEditorAndThePerson() {
	label := suite.createTestLabel("Editor Roster Label")
	artist := suite.createTestArtistForLabel("Editor Roster Artist")
	editor := suite.createTestEditor()

	suite.Require().NoError(suite.labelService.AddArtistToLabel(label.ID, artist.ID, editor))

	row := suite.rosterRow(artist.ID, label.ID)
	suite.Equal(catalogm.ConnectionFactSourceEditor, row.Source)
	suite.Require().NotNil(row.AssertedByUserID)
	suite.Equal(editor, *row.AssertedByUserID)
	suite.NotNil(row.CreatedAt)
}

func (suite *LabelServiceIntegrationTestSuite) TestAddArtistToLabel_LeavesAnExistingRowAsItIs() {
	label := suite.createTestLabel("Kept Roster Label")
	artist := suite.createTestArtistForLabel("Kept Roster Artist")
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO artist_labels (artist_id, label_id, source, created_at) VALUES (?, ?, 'unknown', NULL)`,
		artist.ID, label.ID).Error)

	suite.Require().NoError(suite.labelService.AddArtistToLabel(label.ID, artist.ID, suite.createTestEditor()))

	row := suite.rosterRow(artist.ID, label.ID)
	suite.Equal(catalogm.ConnectionFactSourceUnknown, row.Source, "a roster row has one source and keeps it")
	suite.Nil(row.AssertedByUserID)
	suite.Nil(row.CreatedAt)
}

func (suite *LabelServiceIntegrationTestSuite) TestAddReleaseToLabel_RecordsTheEditorAndThePerson() {
	label := suite.createTestLabel("Editor Album Label")
	release := suite.createTestReleaseForLabel("Editor Album")
	editor := suite.createTestEditor()

	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, nil, false, editor))

	rows := suite.albumLabelAssertions(release.ID, label.ID)
	suite.Require().Len(rows, 1)
	suite.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
	suite.Require().NotNil(rows[0].AssertedByUserID)
	suite.Equal(editor, *rows[0].AssertedByUserID)
	suite.NotNil(rows[0].CreatedAt)
}

func (suite *LabelServiceIntegrationTestSuite) TestAddReleaseToLabel_OnAnExistingAlbumLabelAddsAnEditorRowBesideTheOld() {
	label := suite.createTestLabel("Existing Album Label")
	release := suite.createTestReleaseForLabel("Existing Album")
	suite.Require().NoError(suite.db.Exec(`INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)`, release.ID, label.ID).Error)
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO release_label_assertions (release_id, label_id, source, created_at) VALUES (?, ?, 'unknown', NULL)`,
		release.ID, label.ID).Error)
	first := suite.createTestEditor()

	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, nil, false, first))
	// A second person's call finds the editor row present and leaves it.
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, nil, false, suite.createTestEditor()))

	rows := suite.albumLabelAssertions(release.ID, label.ID)
	suite.Require().Len(rows, 2)
	suite.Equal(catalogm.ConnectionFactSourceEditor, rows[0].Source)
	suite.Require().NotNil(rows[0].AssertedByUserID)
	suite.Equal(first, *rows[0].AssertedByUserID)
	suite.Equal(catalogm.ConnectionFactSourceUnknown, rows[1].Source)
	suite.Nil(rows[1].AssertedByUserID)
	suite.Nil(rows[1].CreatedAt)
}

func (suite *LabelServiceIntegrationTestSuite) TestDeletingAnAlbumLabelDeletesItsRows() {
	label := suite.createTestLabel("Gone Album Label")
	release := suite.createTestReleaseForLabel("Gone Album")
	suite.Require().NoError(suite.labelService.AddReleaseToLabel(label.ID, release.ID, nil, false, suite.createTestEditor()))

	suite.Require().NoError(suite.db.Exec(`DELETE FROM release_labels WHERE release_id = ?`, release.ID).Error)
	suite.Empty(suite.albumLabelAssertions(release.ID, label.ID))
}

// ── releases ──

func (s *ReleaseDedupTestSuite) TestCreateRelease_RecordsEditor() {
	id := s.createPlain("Editor Record", s.artist("Editor Band"))
	r := s.reload(id)
	s.Require().NotNil(r.DataSource)
	s.Equal(catalogm.ConnectionFactSourceEditor, *r.DataSource)
}

func (s *ReleaseDedupTestSuite) TestImporterCreate_RecordsMusicBrainz() {
	r, created, err := FindOrCreateReleaseByReleaseGroupMBID(s.db, mbidA, releaseReq("Imported Record", s.artist("Imported Band")))
	s.Require().NoError(err)
	s.Require().True(created)
	s.Require().NotNil(s.reload(r.ID).DataSource)
	s.Equal(catalogm.ConnectionFactSourceMusicBrainz, *s.reload(r.ID).DataSource)
}

func (s *ReleaseDedupTestSuite) TestTitleMatchFill_LeavesDataSourceAlone() {
	a := s.artist("Legacy Band")
	editorMade := s.createPlain("Editor Made", a)
	var legacy uint
	s.Require().NoError(s.db.Raw(`INSERT INTO releases (title, slug) VALUES ('Legacy Made', 'legacy-made-src') RETURNING id`).Scan(&legacy).Error)
	s.Require().NoError(s.db.Exec(`INSERT INTO artist_releases (artist_id, release_id, role, position) VALUES (?, ?, 'main', 0)`, a, legacy).Error)

	_, created, err := FindOrCreateReleaseByReleaseGroupMBID(s.db, mbidA, releaseReq("editor made", a))
	s.Require().NoError(err)
	s.Require().False(created)
	_, created, err = FindOrCreateReleaseByReleaseGroupMBID(s.db, mbidB, releaseReq("legacy made", a))
	s.Require().NoError(err)
	s.Require().False(created)

	s.Equal(catalogm.ConnectionFactSourceEditor, *s.reload(editorMade).DataSource)
	s.Nil(s.reload(legacy).DataSource, "a title match stamps the MBID and leaves data_source as it was")
}
