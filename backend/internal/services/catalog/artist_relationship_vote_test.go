package catalog

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

// relationshipState is the part of an artist_relationships row a vote may
// change, read straight from the database so before/after compare at the
// database's own precision.
type relationshipState struct {
	Score     float32
	UpdatedAt time.Time
}

// fixedRelationshipTime is a past timestamp seeded into updated_at so a test
// can tell whether a write touched the row.
var fixedRelationshipTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// seedRelationship inserts one artist_relationships row with a chosen
// auto_derived flag, score and a past updated_at, and returns its canonical
// pair. Unlike insertRel, it lets the caller choose auto_derived and fixes
// updated_at, which the vote tests compare before and after.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) seedRelationship(aID, bID uint, relType string, score float32, autoDerived bool) (uint, uint) {
	src, tgt := catalogm.CanonicalOrder(aID, bID)
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO artist_relationships
			(source_artist_id, target_artist_id, relationship_type, score, auto_derived, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		src, tgt, relType, score, autoDerived, fixedRelationshipTime, fixedRelationshipTime).Error)
	return src, tgt
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) seedVote(src, tgt uint, relType string, userID uint, direction int16) {
	suite.Require().NoError(suite.db.Create(&catalogm.ArtistRelationshipVote{
		SourceArtistID:   src,
		TargetArtistID:   tgt,
		RelationshipType: relType,
		UserID:           userID,
		Direction:        direction,
	}).Error)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) relationshipStateOf(src, tgt uint, relType string) relationshipState {
	var state relationshipState
	suite.Require().NoError(suite.db.Raw(
		`SELECT score, updated_at FROM artist_relationships
		 WHERE source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?`,
		src, tgt, relType).Scan(&state).Error)
	return state
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) votesOn(src, tgt uint, relType string) map[uint]int16 {
	var votes []catalogm.ArtistRelationshipVote
	suite.Require().NoError(suite.db.
		Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?", src, tgt, relType).
		Find(&votes).Error)
	byUser := make(map[uint]int16, len(votes))
	for _, v := range votes {
		byUser[v.UserID] = v.Direction
	}
	return byUser
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) voteRowsTotal() int64 {
	var n int64
	suite.Require().NoError(suite.db.Model(&catalogm.ArtistRelationshipVote{}).Count(&n).Error)
	return n
}

func wilson(up, down int) float32 {
	var rel catalogm.ArtistRelationship
	return float32(rel.WilsonScore(up, down))
}

// The refusal follows the auto_derived flag, whatever the type, so the cases
// include user-creatable types (member_of, side_project, similar) alongside a
// type only the derive jobs write (shared_bills).
var computedRelationshipTypes = []string{
	catalogm.RelationshipTypeSharedBills,
	catalogm.RelationshipTypeMemberOf,
	catalogm.RelationshipTypeSideProject,
	catalogm.RelationshipTypeSimilar,
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestVote_RefusesComputedRelationship() {
	for _, relType := range computedRelationshipTypes {
		suite.Run(relType, func() {
			// Subtests share one SetupTest, so artist names carry the type.
			a1 := suite.createArtist("Band A " + relType)
			a2 := suite.createArtist("Band B " + relType)
			user := suite.createUser("voter")
			src, tgt := suite.seedRelationship(a1, a2, relType, 0.42, true)
			before := suite.relationshipStateOf(src, tgt, relType)
			votesBefore := suite.voteRowsTotal()

			for _, isUpvote := range []bool{true, false} {
				err := suite.svc.Vote(a1, a2, relType, user.ID, isUpvote)
				suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipComputed)
			}

			suite.Assert().Equal(before, suite.relationshipStateOf(src, tgt, relType),
				"a refused vote leaves score and updated_at untouched")
			suite.Assert().Equal(votesBefore, suite.voteRowsTotal(), "a refused vote stores no vote row")
		})
	}
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestRemoveVote_RefusesComputedRelationship() {
	for _, relType := range computedRelationshipTypes {
		suite.Run(relType, func() {
			// Subtests share one SetupTest, so artist names carry the type.
			a1 := suite.createArtist("Band A " + relType)
			a2 := suite.createArtist("Band B " + relType)
			voter := suite.createUser("voter")
			other := suite.createUser("other")
			src, tgt := suite.seedRelationship(a1, a2, relType, 0.42, true)
			// A vote row stored on a computed link (one the endpoint refuses to
			// write) stays where it is: a refused removal deletes nothing.
			suite.seedVote(src, tgt, relType, voter.ID, 1)
			before := suite.relationshipStateOf(src, tgt, relType)
			votesBefore := suite.voteRowsTotal()

			for _, userID := range []uint{voter.ID, other.ID} {
				err := suite.svc.RemoveVote(a1, a2, relType, userID)
				suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipComputed)
			}

			suite.Assert().Equal(before, suite.relationshipStateOf(src, tgt, relType),
				"a refused removal leaves score and updated_at untouched")
			suite.Assert().Equal(map[uint]int16{voter.ID: 1}, suite.votesOn(src, tgt, relType),
				"a refused removal deletes no vote row")
			suite.Assert().Equal(votesBefore, suite.voteRowsTotal())
		})
	}
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestVote_HandMadeScoreFollowsVotes() {
	a1 := suite.createArtist("Band A")
	a2 := suite.createArtist("Band B")
	u1 := suite.createUser("voter1")
	u2 := suite.createUser("voter2")
	src, tgt := suite.seedRelationship(a1, a2, catalogm.RelationshipTypeSimilar, 0, false)

	suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeSimilar, u1.ID, true))
	suite.Assert().Equal(wilson(1, 0), suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSimilar).Score, "one upvote")

	suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeSimilar, u2.ID, true))
	suite.Assert().Equal(wilson(2, 0), suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSimilar).Score, "two upvotes")

	suite.Require().NoError(suite.svc.Vote(a1, a2, catalogm.RelationshipTypeSimilar, u2.ID, false))
	suite.Assert().Equal(wilson(1, 1), suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSimilar).Score, "a changed vote")

	suite.Require().NoError(suite.svc.RemoveVote(a1, a2, catalogm.RelationshipTypeSimilar, u2.ID))
	suite.Assert().Equal(wilson(1, 0), suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSimilar).Score, "a removed vote")
	suite.Assert().Equal(map[uint]int16{u1.ID: 1}, suite.votesOn(src, tgt, catalogm.RelationshipTypeSimilar))

	suite.Require().NoError(suite.svc.RemoveVote(a1, a2, catalogm.RelationshipTypeSimilar, u1.ID))
	suite.Assert().Equal(wilson(0, 0), suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSimilar).Score, "no votes left")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestRemoveVote_NoVoteRowIsNotFound() {
	a1 := suite.createArtist("Band A")
	a2 := suite.createArtist("Band B")
	caller := suite.createUser("caller")
	other := suite.createUser("other")
	src, tgt := suite.seedRelationship(a1, a2, catalogm.RelationshipTypeSimilar, 0.85, false)
	// Another user's vote is on the link; the caller has none.
	suite.seedVote(src, tgt, catalogm.RelationshipTypeSimilar, other.ID, -1)
	before := suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSimilar)

	err := suite.svc.RemoveVote(a1, a2, catalogm.RelationshipTypeSimilar, caller.ID)
	suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipVoteNotFound)

	suite.Assert().Equal(before, suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSimilar),
		"removing a vote never cast leaves score and updated_at untouched")
	suite.Assert().Equal(map[uint]int16{other.ID: -1}, suite.votesOn(src, tgt, catalogm.RelationshipTypeSimilar))
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestRemoveVote_RelationshipNotFound() {
	a1 := suite.createArtist("Band A")
	a2 := suite.createArtist("Band B")
	user := suite.createUser("voter")
	// A row of another type does not answer for the requested type.
	suite.seedRelationship(a1, a2, catalogm.RelationshipTypeSharedBills, 0.5, true)

	err := suite.svc.RemoveVote(a1, a2, catalogm.RelationshipTypeSimilar, user.ID)
	suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipNotFound)
}

// failNthVoteCount makes the nth vote-count query (1 = upvotes, 2 = downvotes)
// fail before it reaches the database and returns the injected error. Only
// COUNT queries on the votes table are counted, so Vote's lookup of an existing
// vote passes through. Stopping the query before the database keeps the
// transaction usable, so an unchecked count would go on to write a score.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) failNthVoteCount(n int) error {
	injected := errors.New("injected vote count failure")
	const callbackName = "test:fail_vote_count"
	seen := 0
	suite.Require().NoError(suite.db.Callback().Query().Before("gorm:query").Register(callbackName, func(db *gorm.DB) {
		if _, isCount := db.Statement.Dest.(*int64); !isCount {
			return
		}
		if db.Statement.Table != (catalogm.ArtistRelationshipVote{}).TableName() {
			return
		}
		seen++
		if seen == n {
			_ = db.AddError(injected)
		}
	}))
	suite.T().Cleanup(func() {
		_ = suite.db.Callback().Query().Remove(callbackName)
	})
	return injected
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestVoteAndRemoveVote_CountErrorWritesNothing() {
	// Each op acts for voter1, who has an upvote, or for newcomer, who has none.
	ops := []struct {
		name string
		run  func(a1, a2, voter1, newcomer uint) error
	}{
		{"new vote", func(a1, a2, _, newcomer uint) error {
			return suite.svc.Vote(a1, a2, catalogm.RelationshipTypeSimilar, newcomer, true)
		}},
		{"changed vote", func(a1, a2, voter1, _ uint) error {
			return suite.svc.Vote(a1, a2, catalogm.RelationshipTypeSimilar, voter1, false)
		}},
		{"removed vote", func(a1, a2, voter1, _ uint) error {
			return suite.svc.RemoveVote(a1, a2, catalogm.RelationshipTypeSimilar, voter1)
		}},
	}
	for _, op := range ops {
		for _, failing := range []int{1, 2} {
			suite.Run(fmt.Sprintf("%s, count %d fails", op.name, failing), func() {
				// Subtests share one SetupTest, so artist names are unique per case.
				suffix := fmt.Sprintf(" %s %d", op.name, failing)
				a1 := suite.createArtist("Band A" + suffix)
				a2 := suite.createArtist("Band B" + suffix)
				u1 := suite.createUser("voter1")
				u2 := suite.createUser("voter2")
				newcomer := suite.createUser("newcomer")
				src, tgt := suite.seedRelationship(a1, a2, catalogm.RelationshipTypeSimilar, 0.85, false)
				suite.seedVote(src, tgt, catalogm.RelationshipTypeSimilar, u1.ID, 1)
				suite.seedVote(src, tgt, catalogm.RelationshipTypeSimilar, u2.ID, 1)
				before := suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSimilar)

				injected := suite.failNthVoteCount(failing)
				err := op.run(a1, a2, u1.ID, newcomer.ID)
				suite.Require().ErrorIs(err, injected)

				suite.Assert().Equal(before, suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSimilar),
					"a failed count writes no score")
				suite.Assert().Equal(map[uint]int16{u1.ID: 1, u2.ID: 1},
					suite.votesOn(src, tgt, catalogm.RelationshipTypeSimilar),
					"a failed count rolls back the vote write")
			})
		}
	}
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestRecalculateScore_RefusesComputedRelationship() {
	a1 := suite.createArtist("Band A")
	a2 := suite.createArtist("Band B")
	src, tgt := suite.seedRelationship(a1, a2, catalogm.RelationshipTypeSharedBills, 0.42, true)
	before := suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSharedBills)

	err := suite.svc.recalculateScore(suite.db, src, tgt, catalogm.RelationshipTypeSharedBills)
	suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipComputed)

	suite.Assert().Equal(before, suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSharedBills))
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestRecalculateScore_MissingRelationshipIsNotFound() {
	err := suite.svc.recalculateScore(suite.db, 99998, 99999, catalogm.RelationshipTypeSimilar)
	suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipNotFound)
}

// A refused vote leaves the derive upsert as the writer of a computed link's
// score.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveUpsert_WritesComputedScoreAfterRefusedVote() {
	a1 := suite.createArtist("Band A")
	a2 := suite.createArtist("Band B")
	user := suite.createUser("voter")
	src, tgt := suite.seedRelationship(a1, a2, catalogm.RelationshipTypeSharedBills, 0.1, true)

	err := suite.svc.Vote(a1, a2, catalogm.RelationshipTypeSharedBills, user.ID, true)
	suite.assertArtistErrCode(err, apperrors.CodeArtistRelationshipComputed)

	runStart := time.Now().UTC()
	_, err = suite.svc.upsertAndReconcileDerived(catalogm.RelationshipTypeSharedBills, []catalogm.ArtistRelationship{{
		SourceArtistID:   src,
		TargetArtistID:   tgt,
		RelationshipType: catalogm.RelationshipTypeSharedBills,
		Score:            0.9,
		AutoDerived:      true,
	}}, runStart)
	suite.Require().NoError(err)

	after := suite.relationshipStateOf(src, tgt, catalogm.RelationshipTypeSharedBills)
	suite.Assert().Equal(float32(0.9), after.Score)
	suite.Assert().True(after.UpdatedAt.After(fixedRelationshipTime), "the derive upsert stamps updated_at")
}
