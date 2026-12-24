package catalog

import (
	"context"
	"fmt"
	"strings"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// lastAnswer is one row of musicbrainz_artist_rels_last_answers.
type lastAnswer struct {
	ArtistID            uint      `gorm:"column:artist_id"`
	MusicBrainzArtistID string    `gorm:"column:musicbrainz_artist_id"`
	AnsweredAt          time.Time `gorm:"column:answered_at"`
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) lastAnswers() map[uint]lastAnswer {
	var rows []lastAnswer
	suite.Require().NoError(suite.db.Raw(
		"SELECT artist_id, musicbrainz_artist_id, answered_at FROM musicbrainz_artist_rels_last_answers").
		Scan(&rows).Error)
	out := make(map[uint]lastAnswer, len(rows))
	for _, r := range rows {
		out[r.ArtistID] = r
	}
	return out
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) setLastAnswer(artistID uint, mbid string, at time.Time) {
	suite.Require().NoError(suite.db.Exec(`
		INSERT INTO musicbrainz_artist_rels_last_answers (artist_id, musicbrainz_artist_id, answered_at)
		VALUES (?, ?, ?)
		ON CONFLICT (artist_id) DO UPDATE SET musicbrainz_artist_id = EXCLUDED.musicbrainz_artist_id,
			answered_at = EXCLUDED.answered_at`, artistID, mbid, at).Error)
}

// createArtistsWithMBIDs creates one artist per mbid, named after it, in order.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) createArtistsWithMBIDs(mbids ...string) map[string]uint {
	ids := make(map[string]uint, len(mbids))
	for _, mbid := range mbids {
		ids[mbid] = suite.createArtistWithMBID(mbid, mbid)
	}
	return ids
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_FullPassRecordsEveryArtistThenOldestFirst() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c", "mbid-d")
	// The pause keeps each answer's time distinct at Postgres's microseconds.
	client := &hookedMBRels{onLookup: func(string) { time.Sleep(2 * time.Millisecond) }}
	suite.svc.SetArtistRelsClient(client)

	before := time.Now().Add(-time.Second)
	_, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal([]string{"mbid-a", "mbid-b", "mbid-c", "mbid-d"}, client.calls, "never answered: by id")

	answers := suite.lastAnswers()
	suite.Len(answers, 4, "a full normal pass records every artist")
	for mbid, id := range ids {
		suite.Equal(mbid, answers[id].MusicBrainzArtistID)
		suite.True(answers[id].AnsweredAt.After(before), "recorded during the pass")
	}
	for _, pair := range [][2]string{{"mbid-a", "mbid-b"}, {"mbid-b", "mbid-c"}, {"mbid-c", "mbid-d"}} {
		suite.True(answers[ids[pair[0]]].AnsweredAt.Before(answers[ids[pair[1]]].AnsweredAt),
			"each answer keeps its own lookup's time: %s before %s", pair[0], pair[1])
	}

	// c oldest, then a and d tied, then b; a new artist e has no answer.
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	suite.setLastAnswer(ids["mbid-b"], "mbid-b", base.Add(3*time.Hour))
	suite.setLastAnswer(ids["mbid-a"], "mbid-a", base.Add(2*time.Hour))
	suite.setLastAnswer(ids["mbid-d"], "mbid-d", base.Add(2*time.Hour))
	suite.setLastAnswer(ids["mbid-c"], "mbid-c", base.Add(time.Hour))
	_ = suite.createArtistWithMBID("mbid-e", "mbid-e")

	client.calls = nil
	_, err = suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal([]string{"mbid-e", "mbid-c", "mbid-a", "mbid-d", "mbid-b"}, client.calls,
		"never answered first, then oldest answer first, ties by id")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_OnlyDefiniteAnswersAreRecorded() {
	ids := suite.createArtistsWithMBIDs(
		"mbid-rels", "mbid-none", "mbid-notfound",
		"mbid-declined", "mbid-500", "mbid-timeout", "mbid-unsent")
	client := &scriptedMBRels{
		rels: map[string][]MBArtistRel{
			"mbid-rels": {{Type: "member of band", PeerMBID: "mbid-none"}},
		},
		errs: map[string]error{
			"mbid-notfound": fmt.Errorf("%w: unexpected status code: 404", ErrMBArtistNotFound),
			"mbid-declined": fmt.Errorf("%w: rate limited (HTTP 503)", ErrMBLookupDeclined),
			"mbid-500":      fmt.Errorf("unexpected status code: 500"),
			"mbid-timeout":  fmt.Errorf("request failed: Get \"x\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)"),
			"mbid-unsent":   fmt.Errorf("%w: rate limited (request not sent)", ErrMBLookupNotSent),
		},
	}
	suite.svc.SetArtistRelsClient(client)

	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Len(client.calls, 7, "an unsent lookup before the wait limit does not stop the pass")

	answers := suite.lastAnswers()
	for _, mbid := range []string{"mbid-rels", "mbid-none", "mbid-notfound"} {
		suite.Contains(answers, ids[mbid], "%s is a definite answer", mbid)
	}
	for _, mbid := range []string{"mbid-declined", "mbid-500", "mbid-timeout", "mbid-unsent"} {
		suite.NotContains(answers, ids[mbid], "%s is not a definite answer", mbid)
	}
	suite.Equal(4, result.LookupsFailed, "declined, 500, timeout and not found")
	suite.Equal(1, result.LookupsGaveUp)
	suite.Equal(1, result.LookupsNotFound)
	suite.Equal(1, result.LookupsNotAttempted, "the unsent lookup")
	suite.Equal(int64(1), result.MemberOfUpserted)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_ChangedIDGoesToTheFront() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c")
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	suite.setLastAnswer(ids["mbid-a"], "mbid-a", base.Add(time.Hour))
	suite.setLastAnswer(ids["mbid-b"], "mbid-b", base.Add(2*time.Hour))
	suite.setLastAnswer(ids["mbid-c"], "mbid-c", base.Add(3*time.Hour))
	suite.Require().NoError(suite.db.Model(&catalogm.Artist{}).Where("id = ?", ids["mbid-c"]).
		Update("musicbrainz_artist_id", "mbid-c2").Error)

	client := &scriptedMBRels{}
	suite.svc.SetArtistRelsClient(client)
	_, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal([]string{"mbid-c2", "mbid-a", "mbid-b"}, client.calls,
		"an answer for another id counts as none")
	suite.Equal("mbid-c2", suite.lastAnswers()[ids["mbid-c"]].MusicBrainzArtistID,
		"the new answer is recorded for the new id")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_DryRunRecordsNothingLimitRecordsWhatItLookedUp() {
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c", "mbid-d")
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	suite.setLastAnswer(ids["mbid-a"], "mbid-a", base)
	client := &scriptedMBRels{}
	suite.svc.SetArtistRelsClient(client)

	_, err := suite.svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(), MusicBrainzArtistRelsOptions{DryRun: true})
	suite.Require().NoError(err)
	suite.Len(client.calls, 4)
	answers := suite.lastAnswers()
	suite.Len(answers, 1, "a dry run records nothing")
	suite.True(answers[ids["mbid-a"]].AnsweredAt.Equal(base))

	client.calls = nil
	result, err := suite.svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(), MusicBrainzArtistRelsOptions{Limit: 2})
	suite.Require().NoError(err)
	suite.Equal(2, result.ArtistsScanned)
	suite.Equal([]string{"mbid-b", "mbid-c"}, client.calls, "a limit takes the first in the order")
	answers = suite.lastAnswers()
	suite.Len(answers, 3)
	suite.True(answers[ids["mbid-a"]].AnsweredAt.Equal(base), "the artist past the limit is untouched")
	suite.Contains(answers, ids["mbid-b"])
	suite.Contains(answers, ids["mbid-c"])
	suite.NotContains(answers, ids["mbid-d"])
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_UnsentLookupsAreNotFailures() {
	for _, tc := range []struct {
		name          string
		err           error
		wantCalls     int
		wantNotTried  int
		wantStoppedOn bool
		wantLinkKept  bool
	}{
		{
			name:          "suspended and unsent: stops with no failed lookup",
			err:           fmt.Errorf("%w: %w: request not sent", ErrMBRetriesSuspended, ErrMBLookupNotSent),
			wantCalls:     2,
			wantNotTried:  2,
			wantStoppedOn: true,
			wantLinkKept:  true,
		},
		{
			name:         "unsent before the wait limit: goes on",
			err:          fmt.Errorf("%w: request not sent", ErrMBLookupNotSent),
			wantCalls:    3,
			wantNotTried: 1,
		},
	} {
		suite.Run(tc.name, func() {
			suite.SetupTest()
			logs := captureDefaultSlog(suite.T())
			src, tgt := suite.seedStaleMemberOf("mbid-a", "mbid-b", "mbid-c")
			client := &scriptedMBRels{errs: map[string]error{"mbid-b": tc.err}}
			suite.svc.SetArtistRelsClient(client)

			result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
			suite.Require().NoError(err)
			suite.Len(client.calls, tc.wantCalls)
			suite.Equal(0, result.LookupsFailed)
			suite.Equal(0, result.LookupsGaveUp)
			suite.Equal(tc.wantNotTried, result.LookupsNotAttempted)
			suite.Equal(tc.wantLinkKept, suite.memberOfEdgeExists(src, tgt),
				"the link goes only when both its artists were looked up")
			suite.Contains(logs.String(), "musicbrainz artist-rels lookups not attempted")
			suite.NotContains(logs.String(), "lookups failed", "no lookup failed")
			suite.Contains(logs.String(), fmt.Sprintf("stopped_early=%t", tc.wantStoppedOn))
		})
	}
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_SuspendedErrorAloneStillStops() {
	logs := captureDefaultSlog(suite.T())
	_ = suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c")
	client := &scriptedMBRels{errs: map[string]error{
		"mbid-b": fmt.Errorf("%w: client stopped retrying", ErrMBRetriesSuspended),
	}}
	suite.svc.SetArtistRelsClient(client)

	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal([]string{"mbid-a", "mbid-b"}, client.calls, "no lookup after the client stopped retrying")
	suite.Equal(1, result.LookupsFailed)
	suite.Equal(0, result.LookupsGaveUp)
	suite.Equal(1, result.LookupsNotAttempted)
	suite.Contains(logs.String(), "stopped_early=true")
}

// hookedMBRels answers like scriptedMBRels after running onLookup for the
// MBID about to be answered.
type hookedMBRels struct {
	scriptedMBRels
	onLookup func(mbid string)
}

func (f *hookedMBRels) ForPass() MBArtistRelsLookups { return f }

func (f *hookedMBRels) LookupArtistArtistRelationsOnce(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	return f.LookupArtistArtistRelations(ctx, mbid)
}

func (f *hookedMBRels) LookupArtistArtistRelations(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	f.onLookup(mbid)
	return f.scriptedMBRels.LookupArtistArtistRelations(ctx, mbid)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_ArtistDeletedOrRenamedDuringItsLookupIsNotRecorded() {
	logs := captureDefaultSlog(suite.T())
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-del", "mbid-ren")
	artists := &ArtistService{db: suite.db}
	client := &hookedMBRels{onLookup: func(mbid string) {
		switch mbid {
		case "mbid-del":
			suite.Require().NoError(artists.DeleteArtist(ids["mbid-del"], deleteAsAdmin()))
		case "mbid-ren":
			suite.Require().NoError(suite.db.Model(&catalogm.Artist{}).Where("id = ?", ids["mbid-ren"]).
				Update("musicbrainz_artist_id", "mbid-ren2").Error)
		}
	}}
	suite.svc.SetArtistRelsClient(client)

	_, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Len(client.calls, 3)
	answers := suite.lastAnswers()
	suite.Len(answers, 1, "only the artist unchanged during its lookup is recorded")
	suite.Contains(answers, ids["mbid-a"])
	suite.NotContains(logs.String(), "could not record some answers", "writing nothing is not a failure")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_FailedRecordingIsReportedAndThePassGoesOn() {
	logs := captureDefaultSlog(suite.T())
	ids := suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c")
	suite.Require().NoError(suite.db.Exec(`
		CREATE FUNCTION refuse_last_answer() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'recording refused'; END $$`).Error)
	suite.Require().NoError(suite.db.Exec(`
		CREATE TRIGGER refuse_last_answer BEFORE INSERT ON musicbrainz_artist_rels_last_answers
		FOR EACH ROW EXECUTE FUNCTION refuse_last_answer()`).Error)
	defer func() {
		suite.Require().NoError(suite.db.Exec("DROP TRIGGER refuse_last_answer ON musicbrainz_artist_rels_last_answers").Error)
		suite.Require().NoError(suite.db.Exec("DROP FUNCTION refuse_last_answer()").Error)
	}()
	client := &scriptedMBRels{rels: map[string][]MBArtistRel{
		"mbid-a": {{Type: "member of band", PeerMBID: "mbid-b"}},
	}}
	suite.svc.SetArtistRelsClient(client)

	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err, "the links are saved, so the pass does not fail")
	suite.Len(client.calls, 3, "every artist is looked up")
	suite.Equal(0, result.LookupsFailed)
	src, tgt := catalogm.CanonicalOrder(ids["mbid-a"], ids["mbid-b"])
	suite.True(suite.memberOfEdgeExists(src, tgt), "the links are saved")
	suite.Empty(suite.lastAnswers())
	out := logs.String()
	suite.Equal(1, strings.Count(out, "could not record some answers"), "one line per pass")
	suite.Contains(out, "answers_not_recorded=3")
	suite.Contains(out, "recording refused")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_RecordsAnswersAcrossStatements() {
	n := lastAnswersPerStatement + 1
	for i := 0; i < n; i++ {
		mbid := fmt.Sprintf("mbid-%04d", i)
		_ = suite.createArtistWithMBID(mbid, mbid)
	}
	suite.svc.SetArtistRelsClient(&scriptedMBRels{})

	_, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Len(suite.lastAnswers(), n, "every answer is recorded, the last statement's included")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_CancelledPassRecordsNothing() {
	_ = suite.createArtistsWithMBIDs("mbid-a", "mbid-b", "mbid-c")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &cancellingMBRels{ok: map[string][]MBArtistRel{}, cancelMBID: "mbid-c", cancel: cancel}
	suite.svc.SetArtistRelsClient(client)

	_, err := suite.svc.DeriveMusicBrainzArtistRels(ctx)
	suite.Require().ErrorIs(err, context.Canceled)
	suite.Empty(suite.lastAnswers(), "a pass that saved no links records no answer")

	next := &scriptedMBRels{}
	suite.svc.SetArtistRelsClient(next)
	_, err = suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal([]string{"mbid-a", "mbid-b", "mbid-c"}, next.calls, "the next pass starts with the same artists")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_FailedLinkSaveRecordsNothing() {
	_ = suite.createArtistsWithMBIDs("mbid-a", "mbid-b")
	suite.Require().NoError(suite.db.Exec(`
		CREATE FUNCTION refuse_link() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'link refused'; END $$`).Error)
	suite.Require().NoError(suite.db.Exec(`
		CREATE TRIGGER refuse_link BEFORE INSERT ON artist_relationships
		FOR EACH ROW EXECUTE FUNCTION refuse_link()`).Error)
	defer func() {
		suite.Require().NoError(suite.db.Exec("DROP TRIGGER refuse_link ON artist_relationships").Error)
		suite.Require().NoError(suite.db.Exec("DROP FUNCTION refuse_link()").Error)
	}()
	client := &scriptedMBRels{rels: map[string][]MBArtistRel{
		"mbid-a": {{Type: "member of band", PeerMBID: "mbid-b"}},
	}}
	suite.svc.SetArtistRelsClient(client)

	_, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().ErrorContains(err, "member_of persist")
	suite.Len(client.calls, 2)
	suite.Empty(suite.lastAnswers(), "answers whose links were not saved are not recorded")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_MergeAndDelete() {
	ids := suite.createArtistsWithMBIDs("mbid-keep", "mbid-gone", "mbid-del")
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	suite.setLastAnswer(ids["mbid-keep"], "mbid-keep", base)
	suite.setLastAnswer(ids["mbid-gone"], "mbid-gone", base.Add(time.Hour))
	suite.setLastAnswer(ids["mbid-del"], "mbid-del", base.Add(2*time.Hour))
	artists := &ArtistService{db: suite.db}

	_, err := artists.MergeArtists(ids["mbid-keep"], ids["mbid-gone"])
	suite.Require().NoError(err)
	answers := suite.lastAnswers()
	suite.NotContains(answers, ids["mbid-gone"], "the merged-away artist's row goes with it")
	suite.Require().Contains(answers, ids["mbid-keep"])
	suite.Equal("mbid-keep", answers[ids["mbid-keep"]].MusicBrainzArtistID, "the survivor keeps its own row")
	suite.True(answers[ids["mbid-keep"]].AnsweredAt.Equal(base), "nothing is copied onto the survivor")

	suite.Require().NoError(artists.DeleteArtist(ids["mbid-del"], deleteAsAdmin()))
	suite.NotContains(suite.lastAnswers(), ids["mbid-del"], "a deleted artist's row goes with it")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_MergeOntoASurvivorWithNoAnswerCopiesNothing() {
	survivor := suite.createArtist("Survivor with no id")
	merged := suite.createArtistWithMBID("Merged away", "mbid-carried")
	suite.setLastAnswer(merged, "mbid-carried", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))

	_, err := (&ArtistService{db: suite.db}).MergeArtists(survivor, merged)
	suite.Require().NoError(err)

	var survivorMBID *string
	suite.Require().NoError(suite.db.Raw("SELECT musicbrainz_artist_id FROM artists WHERE id = ?", survivor).
		Scan(&survivorMBID).Error)
	suite.Require().NotNil(survivorMBID)
	suite.Equal("mbid-carried", *survivorMBID, "the merge carries the id onto the survivor")
	suite.Empty(suite.lastAnswers(), "the merged-away artist's answer is not copied onto the survivor")

	client := &scriptedMBRels{}
	suite.svc.SetArtistRelsClient(client)
	_, err = suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal([]string{"mbid-carried"}, client.calls, "the survivor is looked up as never answered")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestMusicBrainzRelsOrder_SharedIDResolvesToTheHigherArtist() {
	ids := suite.createArtistsWithMBIDs("mbid-a")
	low := suite.createArtistWithMBID("Twin low", "mbid-twin")
	high := suite.createArtistWithMBID("Twin high", "mbid-twin")
	// The higher twin is looked up first, so map order alone would pick low.
	suite.setLastAnswer(low, "mbid-twin", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))
	suite.setLastAnswer(ids["mbid-a"], "mbid-a", time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	client := &scriptedMBRels{rels: map[string][]MBArtistRel{
		"mbid-a": {{Type: "member of band", PeerMBID: "mbid-twin"}},
	}}
	suite.svc.SetArtistRelsClient(client)

	_, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	src, tgt := catalogm.CanonicalOrder(ids["mbid-a"], high)
	suite.True(suite.memberOfEdgeExists(src, tgt), "the peer is the higher artist id")
	src, tgt = catalogm.CanonicalOrder(ids["mbid-a"], low)
	suite.False(suite.memberOfEdgeExists(src, tgt))
}
