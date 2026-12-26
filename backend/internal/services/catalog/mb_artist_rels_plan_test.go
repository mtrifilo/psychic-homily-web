package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

func TestMBArtistLinkPlan_RemovalLimit(t *testing.T) {
	for stored, want := range map[int]int{0: 3, 3: 3, 60: 3, 79: 3, 80: 4, 102: 5, 1000: 50} {
		assert.Equal(t, want, MBArtistLinkPlan{StoredComputed: stored}.RemovalLimit(), "stored %d", stored)
	}
}

// linkNames shortens a plan's list to "type: source / target".
func linkNames(links []MBArtistLink) []string {
	var out []string
	for _, l := range links {
		out = append(out, fmt.Sprintf("%s: %s / %s", l.Type, l.SourceArtistName, l.TargetArtistName))
	}
	return out
}

// review runs ReviewMusicBrainzArtistLinks over client and returns the plan it
// showed.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) review(client MBArtistRelsLookups, apply bool, check func() error) (MBArtistLinkPlan, error) {
	var shown MBArtistLinkPlan
	err := suite.svc.ReviewMusicBrainzArtistLinks(context.Background(), MBArtistLinkReview{
		Load: func(context.Context, []string) (MBArtistRelsLookups, error) { return client, nil },
		Review: func(p MBArtistLinkPlan) error {
			shown = p
			if check != nil {
				return check()
			}
			return nil
		},
		Apply: apply,
	})
	return shown, err
}

// storedLinks reads every link and source record, for a before-and-after
// comparison.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) storedLinks() string {
	var out string
	suite.Require().NoError(suite.db.Raw(`
		SELECT COALESCE(string_agg(to_jsonb(r)::text || COALESCE((
			SELECT string_agg(to_jsonb(a)::text, ',' ORDER BY a.source) FROM artist_relationship_assertions a
			WHERE a.source_artist_id = r.source_artist_id AND a.target_artist_id = r.target_artist_id
			  AND a.relationship_type = r.relationship_type), ''), E'\n'
			ORDER BY r.relationship_type, r.source_artist_id, r.target_artist_id), '')
		FROM artist_relationships r`).Scan(&out).Error)
	return out
}

// mbStage is one set of artists with stored links and a source that disagrees
// with them in every way a plan can show.
type mbStage struct {
	person, band, ended, alias, stale, fan uint
	source                                 *fakeMBRels
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) mbStage() mbStage {
	st := mbStage{
		person: suite.createArtistWithMBID("Person", "mbid-person"),
		band:   suite.createArtistWithMBID("Band", "mbid-band"),
		ended:  suite.createArtistWithMBID("Ended Band", "mbid-ended"),
		alias:  suite.createArtistWithMBID("Alias", "mbid-alias"),
		stale:  suite.createArtistWithMBID("Stale Band", "mbid-stale"),
		fan:    suite.createArtistWithMBID("Hand Band", "mbid-hand"),
	}
	hourAgo := testRunStart().Add(-time.Hour)
	// Computed: one unchanged, one whose evidence is out of date, one stale.
	suite.computeMember(hourAgo, false, [2]uint{st.person, st.band}, [2]uint{st.person, st.ended}, [2]uint{st.person, st.stale})
	// By hand: one the source gives too, one it does not.
	user := suite.createUser("hand")
	for _, peer := range []uint{st.fan, st.alias} {
		_, err := suite.svc.CreateRelationship(st.band, peer, catalogm.RelationshipTypeMemberOf, user.ID)
		suite.Require().NoError(err)
	}
	// Another computed type is no concern of the plan.
	_, err := suite.svc.upsertAndReconcileDerived(catalogm.RelationshipTypeSharedBills,
		mbLinks(catalogm.RelationshipTypeSharedBills, [2]uint{st.stale, st.fan}), hourAgo)
	suite.Require().NoError(err)

	st.source = &fakeMBRels{byMBID: map[string][]MBArtistRel{
		"mbid-person": {
			{Type: MBRelTypeMemberOfBand, PeerMBID: "mbid-band"},
			{Type: MBRelTypeMemberOfBand, PeerMBID: "mbid-ended", Ended: true},
			{Type: MBRelTypeIsPerson, PeerMBID: "mbid-alias"},
		},
		"mbid-band": {{Type: MBRelTypeMemberOfBand, PeerMBID: "mbid-hand"}},
	}}
	return st
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestReviewMBArtistLinks_PlansEveryKindOfChange() {
	st := suite.mbStage()
	before := suite.storedLinks()

	plan, err := suite.review(st.source, false, nil)
	suite.Require().NoError(err)
	suite.Equal([]string{"side_project: Person / Alias"}, linkNames(plan.Add))
	suite.Equal([]string{"member_of: Person / Ended Band"}, linkNames(plan.Refresh))
	suite.True(plan.Refresh[0].Ended)
	suite.False(plan.Refresh[0].StoredEnded)
	suite.False(plan.Refresh[0].StoredAt.IsZero())
	suite.Equal([]string{"member_of: Person / Stale Band"}, linkNames(plan.Remove))
	suite.Equal([]string{"member_of: Band / Alias"}, linkNames(plan.Kept))
	suite.Empty(plan.Held)
	suite.Empty(plan.NotFound)
	suite.Equal(6, plan.ArtistsWithID)
	suite.Equal(3, plan.StoredComputed)
	suite.Equal(before, suite.storedLinks(), "a dry run writes nothing")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestReviewMBArtistLinks_AppliesThePlanAndNothingElse() {
	st := suite.mbStage()
	row := func(a, b uint, relType string) string {
		src, tgt := catalogm.CanonicalOrder(a, b)
		var out string
		suite.Require().NoError(suite.db.Raw(`
			SELECT to_jsonb(r)::text || COALESCE((SELECT string_agg(to_jsonb(s)::text, ',' ORDER BY s.source)
				FROM artist_relationship_assertions s WHERE (s.source_artist_id, s.target_artist_id, s.relationship_type) = (r.source_artist_id, r.target_artist_id, r.relationship_type)), '')
			FROM artist_relationships r WHERE source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?`,
			src, tgt, relType).Scan(&out).Error)
		return out
	}
	untouched := func() []string {
		return []string{
			row(st.person, st.band, catalogm.RelationshipTypeMemberOf),
			row(st.band, st.fan, catalogm.RelationshipTypeMemberOf),
			row(st.band, st.alias, catalogm.RelationshipTypeMemberOf),
			row(st.stale, st.fan, catalogm.RelationshipTypeSharedBills),
		}
	}
	before := untouched()
	suite.NotContains(before, "")

	_, err := suite.review(st.source, true, nil)
	suite.Require().NoError(err)

	suite.Equal(before, untouched(), "an unchanged link, links made by hand and other types keep every column and source record")
	suite.False(suite.linkExists(st.person, st.stale, catalogm.RelationshipTypeMemberOf))
	suite.True(suite.linkExists(st.person, st.alias, catalogm.RelationshipTypeSideProject))
	suite.Equal([]string{"musicbrainz"}, suite.sourcesOf(st.person, st.alias, catalogm.RelationshipTypeSideProject))
	refreshed := suite.storedLink(st.person, st.ended, catalogm.RelationshipTypeMemberOf)
	suite.JSONEq(`{"mb_type":"member of band","ended":true}`, string(*refreshed.Detail))
	suite.requireFlagMatchesFacts()

	var answers int64
	suite.Require().NoError(suite.db.Table("musicbrainz_artist_rels_last_answers").Count(&answers).Error)
	suite.Zero(answers, "an answer from a file is not an answer of MusicBrainz's service")

	again, err := suite.review(st.source, false, nil)
	suite.Require().NoError(err)
	suite.Empty(append(append(again.Add, again.Refresh...), again.Remove...), "a second run has nothing to do")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestReviewMBArtistLinks_AnUnknownIDHoldsEveryRemoval() {
	st := suite.mbStage()
	unknown := suite.createArtistWithMBID("Unknown", "mbid-unknown")
	source := &scriptedMBRels{rels: st.source.byMBID, errs: map[string]error{"mbid-unknown": ErrMBArtistNotFound}}

	plan, err := suite.review(source, true, nil)
	suite.Require().NoError(err)
	suite.Empty(plan.Remove)
	suite.Equal([]string{"member_of: Person / Stale Band"}, linkNames(plan.Held))
	suite.Equal([]MBArtistRef{{ID: unknown, Name: "Unknown", MusicBrainzArtistID: "mbid-unknown"}}, plan.NotFound)
	suite.True(suite.linkExists(st.person, st.stale, catalogm.RelationshipTypeMemberOf))
	suite.True(suite.linkExists(st.person, st.alias, catalogm.RelationshipTypeSideProject), "additions still apply")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestReviewMBArtistLinks_WritesNothingWhenItFails() {
	refused := errors.New("refused")
	for _, tc := range []struct {
		name string
		run  func(mbStage) error
	}{
		{"the review refuses the plan", func(st mbStage) error {
			_, err := suite.review(st.source, true, func() error { return refused })
			suite.Require().ErrorIs(err, refused)
			return err
		}},
		{"a lookup fails", func(st mbStage) error {
			_, err := suite.review(&failingMBRels{ok: st.source.byMBID, failMBID: "mbid-stale"}, true, nil)
			return err
		}},
		{"the source cannot be loaded", func(mbStage) error {
			return suite.svc.ReviewMusicBrainzArtistLinks(context.Background(), MBArtistLinkReview{
				Load:   func(context.Context, []string) (MBArtistRelsLookups, error) { return nil, refused },
				Review: func(MBArtistLinkPlan) error { suite.Fail("reviewed a plan without a source"); return nil },
				Apply:  true,
			})
		}},
	} {
		suite.Run(tc.name, func() {
			suite.SetupTest()
			st := suite.mbStage()
			before := suite.storedLinks()
			suite.Require().Error(tc.run(st))
			suite.Equal(before, suite.storedLinks())
		})
	}
}

// A computed link can lack its source record, or hold a score no pass gives.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestReviewMBArtistLinks_RepairsScoreAndSourceRecord() {
	for name, damage := range map[string]string{
		"score":         "UPDATE artist_relationships SET score = 0.5",
		"source record": "DELETE FROM artist_relationship_assertions",
	} {
		suite.Run(name, func() {
			suite.SetupTest()
			a, b := suite.createArtistWithMBID("A", "mbid-a"), suite.createArtistWithMBID("B", "mbid-b")
			suite.computeMember(testRunStart().Add(-time.Hour), false, [2]uint{a, b})
			suite.Require().NoError(suite.db.Exec(damage).Error)
			source := &fakeMBRels{byMBID: map[string][]MBArtistRel{"mbid-a": {{Type: MBRelTypeMemberOfBand, PeerMBID: "mbid-b"}}}}
			plan, err := suite.review(source, true, nil)
			suite.Require().NoError(err)
			suite.Equal([]string{"member_of: A / B"}, linkNames(plan.Refresh))
			suite.Equal(float32(1), suite.storedLink(a, b, catalogm.RelationshipTypeMemberOf).Score)
			suite.Equal([]string{"musicbrainz"}, suite.sourcesOf(a, b, catalogm.RelationshipTypeMemberOf))
		})
	}
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestReviewMBArtistLinks_AFailedCommitIsReportedAsUnknown() {
	st := suite.mbStage()
	before := suite.storedLinks()
	suite.Require().NoError(suite.db.Exec(`
		CREATE FUNCTION test_refuse_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$;
		CREATE CONSTRAINT TRIGGER test_refuse_commit AFTER INSERT ON artist_relationships
			DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION test_refuse_commit()`).Error)
	defer func() {
		suite.Require().NoError(suite.db.Exec("DROP TRIGGER test_refuse_commit ON artist_relationships; DROP FUNCTION test_refuse_commit()").Error)
	}()
	_, err := suite.review(st.source, true, nil)
	suite.Require().ErrorIs(err, ErrMBArtistLinksCommitUnknown)
	suite.Require().ErrorContains(err, "refused at commit")
	suite.Equal(before, suite.storedLinks())
}

// Another session changes a link of the plan after the plan was read. The
// member_of writes come first, so a failure on the side_project link also
// shows that they are undone.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestReviewMBArtistLinks_AConcurrentChangeUndoesTheRun() {
	for _, tc := range []struct {
		name   string
		change func(mbStage) error
	}{
		{"a person confirms the link to remove", func(st mbStage) error {
			_, err := suite.svc.CreateRelationship(st.person, st.stale, catalogm.RelationshipTypeMemberOf, suite.createUser("late").ID)
			return err
		}},
		{"a person makes the link to add", func(st mbStage) error {
			_, err := suite.svc.CreateRelationship(st.person, st.alias, catalogm.RelationshipTypeSideProject, suite.createUser("late").ID)
			return err
		}},
		{"an artist of the link to add gets another MusicBrainz id", func(st mbStage) error {
			return suite.db.Exec("UPDATE artists SET musicbrainz_artist_id = 'mbid-corrected' WHERE id = ?", st.alias).Error
		}},
		{"an artist of the link to remove gets another MusicBrainz id", func(st mbStage) error {
			return suite.db.Exec("UPDATE artists SET musicbrainz_artist_id = 'mbid-corrected' WHERE id = ?", st.stale).Error
		}},
	} {
		suite.Run(tc.name, func() {
			suite.SetupTest()
			st := suite.mbStage()
			var after string
			_, err := suite.review(st.source, true, func() error {
				err := tc.change(st)
				after = suite.storedLinks()
				return err
			})
			suite.Require().ErrorContains(err, "could not serialize access")
			suite.Equal(after, suite.storedLinks(), "only the other session's change is stored")
		})
	}
}

func TestEvidenceOf(t *testing.T) {
	raw := func(s string) *json.RawMessage { m := json.RawMessage(s); return &m }
	want := mbEvidence{MBType: "is person", Ended: true}
	assert.Equal(t, want, evidenceOf(raw(`{"ended": true, "mb_type": "is person"}`)))
	for _, other := range []*json.RawMessage{nil, raw(`null`), raw(`[1]`), raw(`{"ended":true}`)} {
		assert.NotEqual(t, want, evidenceOf(other))
	}
}
