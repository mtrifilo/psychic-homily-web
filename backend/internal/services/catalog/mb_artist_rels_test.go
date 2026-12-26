package catalog

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

func TestMapMBArtistRels_MemberOfAndIsPerson(t *testing.T) {
	intents := MapMBArtistRels([]MBArtistRel{
		{Type: "member of band", PeerMBID: "band-1", Ended: true, Attributes: []string{"guitar"}},
		{Type: "member of band", PeerMBID: "band-1", Ended: true, Attributes: []string{"vocals"}}, // dedupe
		{Type: "is person", PeerMBID: "alias-1", Ended: false},
		{Type: "is person", PeerMBID: "alias-1", Ended: true}, // ended OR'd onto same intent
		{Type: "married", PeerMBID: "person-2"},               // ignored
		{Type: "member of band", PeerMBID: ""},                // no peer
		{Type: "collaboration", PeerMBID: "collab-1"},         // ignored
	})

	require.Len(t, intents, 2)

	byPeer := map[string]mbArtistEdgeIntent{}
	for _, i := range intents {
		byPeer[i.PeerMBID] = i
	}

	member := byPeer["band-1"]
	assert.Equal(t, catalogm.RelationshipTypeMemberOf, member.RelType)
	assert.True(t, member.Ended)

	side := byPeer["alias-1"]
	assert.Equal(t, catalogm.RelationshipTypeSideProject, side.RelType)
	assert.True(t, side.Ended, "ended=true on any contributing row wins")
}

func TestMapMBArtistRels_IncludesCurrentMemberships(t *testing.T) {
	intents := MapMBArtistRels([]MBArtistRel{
		{Type: "member of band", PeerMBID: "band-1", Ended: false},
	})
	require.Len(t, intents, 1)
	assert.False(t, intents[0].Ended)
	assert.Equal(t, catalogm.RelationshipTypeMemberOf, intents[0].RelType)
}

// fakeMBRels is a test double for artistArtistRelsClient.
type fakeMBRels struct {
	byMBID map[string][]MBArtistRel
	err    error
}

func (f *fakeMBRels) ForPass() MBArtistRelsLookups { return f }

func (f *fakeMBRels) LookupArtistArtistRelationsOnce(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	return f.LookupArtistArtistRelations(ctx, mbid)
}

func (f *fakeMBRels) LookupArtistArtistRelations(_ context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	if f.err != nil {
		return nil, MBLookupReport{}, f.err
	}
	return f.byMBID[mbid], MBLookupReport{}, nil
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) createArtistWithMBID(name, mbid string) uint {
	slug := fmt.Sprintf("%s-%d", name, time.Now().UnixNano())
	artist := &catalogm.Artist{Name: name, Slug: &slug, MusicBrainzArtistID: &mbid}
	err := suite.db.Create(artist).Error
	suite.Require().NoError(err)
	return artist.ID
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_MemberAndSideProject() {
	thurston := suite.createArtistWithMBID("Thurston Moore", "mbid-thurston")
	sonic := suite.createArtistWithMBID("Sonic Youth", "mbid-sonic")
	caribou := suite.createArtistWithMBID("Caribou", "mbid-caribou")
	_ = suite.createArtistWithMBID("Orphan", "mbid-orphan") // no rels

	fake := &fakeMBRels{byMBID: map[string][]MBArtistRel{
		"mbid-thurston": {
			{Type: "member of band", PeerMBID: "mbid-sonic", Ended: true, Attributes: []string{"guitar"}},
			{Type: "member of band", PeerMBID: "mbid-sonic", Ended: true, Attributes: []string{"vocals"}},
			{Type: "is person", PeerMBID: "mbid-caribou", Ended: false},
			{Type: "member of band", PeerMBID: "mbid-missing-peer", Ended: false}, // skip
			{Type: "married", PeerMBID: "mbid-caribou"},                          // ignore
		},
		"mbid-sonic": {
			{Type: "member of band", PeerMBID: "mbid-thurston", Ended: true}, // reverse; same undirected edge
		},
		"mbid-caribou": {
			{Type: "is person", PeerMBID: "mbid-thurston", Ended: false},
		},
	}}
	suite.svc.SetArtistRelsClient(fake)

	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal(4, result.ArtistsScanned)
	suite.Equal(1, result.PeersSkipped)
	suite.GreaterOrEqual(result.MemberOfUpserted, int64(1))
	suite.GreaterOrEqual(result.SideProjectUpserted, int64(1))

	var member catalogm.ArtistRelationship
	err = suite.db.Where("relationship_type = ? AND auto_derived = true", catalogm.RelationshipTypeMemberOf).First(&member).Error
	suite.Require().NoError(err)
	src, tgt := catalogm.CanonicalOrder(thurston, sonic)
	suite.Equal(src, member.SourceArtistID)
	suite.Equal(tgt, member.TargetArtistID)
	suite.Equal(float32(1.0), member.Score)

	var side catalogm.ArtistRelationship
	err = suite.db.Where("relationship_type = ? AND auto_derived = true", catalogm.RelationshipTypeSideProject).First(&side).Error
	suite.Require().NoError(err)
	src, tgt = catalogm.CanonicalOrder(thurston, caribou)
	suite.Equal(src, side.SourceArtistID)
	suite.Equal(tgt, side.TargetArtistID)

	// Re-run is idempotent (reconcile keeps the same set).
	result2, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.GreaterOrEqual(result2.MemberOfUpserted, int64(1))

	var memberCount int64
	suite.db.Model(&catalogm.ArtistRelationship{}).
		Where("relationship_type = ? AND auto_derived = true", catalogm.RelationshipTypeMemberOf).
		Count(&memberCount)
	suite.Equal(int64(1), memberCount)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_ReconcileRemovesStale() {
	a := suite.createArtistWithMBID("A", "mbid-a")
	b := suite.createArtistWithMBID("B", "mbid-b")
	c := suite.createArtistWithMBID("C", "mbid-c")

	// Seed a stale auto_derived member_of A↔C that the next derive will not emit.
	src, tgt := catalogm.CanonicalOrder(a, c)
	stale := catalogm.ArtistRelationship{
		SourceArtistID:   src,
		TargetArtistID:   tgt,
		RelationshipType: catalogm.RelationshipTypeMemberOf,
		Score:            1.0,
		AutoDerived:      true,
		CreatedAt:        time.Now().Add(-time.Hour),
		UpdatedAt:        time.Now().Add(-time.Hour),
	}
	suite.Require().NoError(suite.db.Create(&stale).Error)

	fake := &fakeMBRels{byMBID: map[string][]MBArtistRel{
		"mbid-a": {{Type: "member of band", PeerMBID: "mbid-b"}},
		"mbid-b": {{Type: "member of band", PeerMBID: "mbid-a"}},
		"mbid-c": {},
	}}
	suite.svc.SetArtistRelsClient(fake)

	_, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)

	var count int64
	suite.db.Model(&catalogm.ArtistRelationship{}).
		Where("relationship_type = ? AND auto_derived = true", catalogm.RelationshipTypeMemberOf).
		Count(&count)
	suite.Equal(int64(1), count)

	var kept catalogm.ArtistRelationship
	suite.Require().NoError(suite.db.Where("relationship_type = ?", catalogm.RelationshipTypeMemberOf).First(&kept).Error)
	src, tgt = catalogm.CanonicalOrder(a, b)
	suite.Equal(src, kept.SourceArtistID)
	suite.Equal(tgt, kept.TargetArtistID)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_NilClientNoop() {
	suite.svc.SetArtistRelsClient(nil)
	_ = suite.createArtistWithMBID("X", "mbid-x")
	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.True(result.Skipped)
	suite.Equal(int64(0), result.MemberOfUpserted)
	suite.Equal(int64(0), result.SideProjectUpserted)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_LookupFailureSkipsReconcile() {
	a := suite.createArtistWithMBID("A", "mbid-a")
	b := suite.createArtistWithMBID("B", "mbid-b")
	c := suite.createArtistWithMBID("C", "mbid-c")

	// Existing A↔C edge that must survive when B's lookup fails and A emits only A↔B.
	src, tgt := catalogm.CanonicalOrder(a, c)
	stale := catalogm.ArtistRelationship{
		SourceArtistID:   src,
		TargetArtistID:   tgt,
		RelationshipType: catalogm.RelationshipTypeMemberOf,
		Score:            1.0,
		AutoDerived:      true,
		CreatedAt:        time.Now().Add(-time.Hour),
		UpdatedAt:        time.Now().Add(-time.Hour),
	}
	suite.Require().NoError(suite.db.Create(&stale).Error)

	calls := 0
	// Custom client that fails for mbid-c
	suite.svc.SetArtistRelsClient(&failingMBRels{
		ok: map[string][]MBArtistRel{
			"mbid-a": {{Type: "member of band", PeerMBID: "mbid-b"}},
			"mbid-b": {{Type: "member of band", PeerMBID: "mbid-a"}},
		},
		failMBID: "mbid-c",
		calls:    &calls,
	})

	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal(1, result.LookupsFailed)

	var count int64
	suite.db.Model(&catalogm.ArtistRelationship{}).
		Where("relationship_type = ? AND auto_derived = true", catalogm.RelationshipTypeMemberOf).
		Count(&count)
	// A↔B upserted AND A↔C preserved (no stale reconcile on lookup failure).
	suite.Equal(int64(2), count)
	_ = b
}

// The cancel lands on the LAST lookup, so the pass has no later lookup whose
// pre-check would catch it: only the checks after a failed lookup and after
// the loop stop it from writing the edge found before the cancel.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_CancelDuringLastLookupWritesNothing() {
	for _, tc := range []struct {
		name        string
		lookupFails bool
	}{
		{name: "last lookup fails with the cancel", lookupFails: true},
		{name: "last lookup succeeds despite the cancel", lookupFails: false},
	} {
		suite.Run(tc.name, func() {
			suite.SetupTest()
			_ = suite.createArtistWithMBID("A", "mbid-a")
			_ = suite.createArtistWithMBID("B", "mbid-b")
			_ = suite.createArtistWithMBID("C", "mbid-c")

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			client := &cancellingMBRels{
				ok:          map[string][]MBArtistRel{"mbid-a": {{Type: "member of band", PeerMBID: "mbid-b"}}},
				cancelMBID:  "mbid-c",
				cancel:      cancel,
				lookupFails: tc.lookupFails,
			}
			suite.svc.SetArtistRelsClient(client)

			result, err := suite.svc.DeriveMusicBrainzArtistRels(ctx)
			suite.Require().ErrorIs(err, context.Canceled)
			suite.Equal(3, client.calls)
			suite.Equal(0, result.LookupsFailed, "a lookup cut short by the cancel is not a MusicBrainz failure")

			var count int64
			suite.Require().NoError(suite.db.Model(&catalogm.ArtistRelationship{}).Count(&count).Error)
			suite.Equal(int64(0), count, "the edge found before the cancel is not written")
		})
	}
}

// cancellingMBRels answers from ok, except that the lookup for cancelMBID
// cancels the pass's context and then either fails the way a request cut
// short does (lookupFails) or returns its answer anyway.
type cancellingMBRels struct {
	ok          map[string][]MBArtistRel
	cancelMBID  string
	cancel      context.CancelFunc
	lookupFails bool
	calls       int
}

func (f *cancellingMBRels) ForPass() MBArtistRelsLookups { return f }

func (f *cancellingMBRels) LookupArtistArtistRelationsOnce(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	return f.LookupArtistArtistRelations(ctx, mbid)
}

func (f *cancellingMBRels) LookupArtistArtistRelations(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	f.calls++
	if mbid == f.cancelMBID {
		f.cancel()
		if f.lookupFails {
			return nil, MBLookupReport{}, fmt.Errorf("request failed: %w", ctx.Err())
		}
	}
	return f.ok[mbid], MBLookupReport{}, nil
}

// failingMBRels fails Lookup for one MBID and succeeds for others.
type failingMBRels struct {
	ok       map[string][]MBArtistRel
	failMBID string
	calls    *int
}

func (f *failingMBRels) ForPass() MBArtistRelsLookups { return f }

func (f *failingMBRels) LookupArtistArtistRelationsOnce(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	return f.LookupArtistArtistRelations(ctx, mbid)
}

func (f *failingMBRels) LookupArtistArtistRelations(_ context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	if f.calls != nil {
		*f.calls++
	}
	if mbid == f.failMBID {
		return nil, MBLookupReport{}, fmt.Errorf("simulated mb failure")
	}
	return f.ok[mbid], MBLookupReport{}, nil
}

// scriptedMBRels answers each MBID with fixed relations, report and error.
type scriptedMBRels struct {
	rels    map[string][]MBArtistRel
	reports map[string]MBLookupReport
	errs    map[string]error
	calls   []string
}

func (f *scriptedMBRels) ForPass() MBArtistRelsLookups { return f }

func (f *scriptedMBRels) LookupArtistArtistRelationsOnce(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	return f.LookupArtistArtistRelations(ctx, mbid)
}

func (f *scriptedMBRels) LookupArtistArtistRelations(_ context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	f.calls = append(f.calls, mbid)
	if err := f.errs[mbid]; err != nil {
		return nil, f.reports[mbid], err
	}
	return f.rels[mbid], f.reports[mbid], nil
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_AggregatesDeclineReports() {
	for _, mbid := range []string{"mbid-a", "mbid-b", "mbid-c", "mbid-d"} {
		_ = suite.createArtistWithMBID(mbid, mbid)
	}
	declined := fmt.Errorf("%w: rate limited (HTTP 503)", ErrMBLookupDeclined)
	sample := &MBDeclineSample{StatusCode: 503, Body: "busy"}
	client := &scriptedMBRels{
		reports: map[string]MBLookupReport{
			"mbid-a": {Declines: 2, Retries: 2, BackoffWait: 3 * time.Second, Sample: sample},
			"mbid-b": {Declines: 3, Retries: 2, BackoffWait: 5 * time.Second, RetryAfter: "9"},
		},
		errs: map[string]error{
			"mbid-b": declined,
			"mbid-c": fmt.Errorf("unexpected status code: 500"),
		},
	}
	suite.svc.SetArtistRelsClient(client)

	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal(2, result.LookupsFailed)
	suite.Equal(1, result.LookupsGaveUp)
	suite.Equal(1, result.LookupsDeclinedRecovered)
	suite.Equal(4, result.LookupRetries)
	suite.Equal(8*time.Second, result.BackoffWait)
	suite.Equal(0, result.LookupsNotAttempted)
	suite.Len(client.calls, 4)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_StopsWhenRetriesSuspended() {
	for _, mbid := range []string{"mbid-a", "mbid-b", "mbid-c", "mbid-d"} {
		_ = suite.createArtistWithMBID(mbid, mbid)
	}
	client := &scriptedMBRels{errs: map[string]error{
		"mbid-b": fmt.Errorf("%w: %w: rate limited (HTTP 503)", ErrMBRetriesSuspended, ErrMBLookupDeclined),
	}}
	suite.svc.SetArtistRelsClient(client)

	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)
	suite.Equal([]string{"mbid-a", "mbid-b"}, client.calls, "no lookup after the client stopped retrying")
	suite.Equal(1, result.LookupsFailed)
	suite.Equal(1, result.LookupsGaveUp)
	suite.Equal(2, result.LookupsNotAttempted)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_DryRunNoWrite() {
	a := suite.createArtistWithMBID("A", "mbid-a")
	b := suite.createArtistWithMBID("B", "mbid-b")
	_ = a
	_ = b

	fake := &fakeMBRels{byMBID: map[string][]MBArtistRel{
		"mbid-a": {{Type: "member of band", PeerMBID: "mbid-b"}},
		"mbid-b": {},
	}}
	suite.svc.SetArtistRelsClient(fake)

	result, err := suite.svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(), MusicBrainzArtistRelsOptions{DryRun: true})
	suite.Require().NoError(err)
	suite.Equal(int64(1), result.MemberOfUpserted)

	var count int64
	suite.db.Model(&catalogm.ArtistRelationship{}).Count(&count)
	suite.Equal(int64(0), count)
}

// waitLimitMBRels answers each MBID with a fixed report and error, the same
// on both lookups, and records which lookup each MBID went through.
type waitLimitMBRels struct {
	reports map[string]MBLookupReport
	errs    map[string]error
	calls   []string
}

func (f *waitLimitMBRels) ForPass() MBArtistRelsLookups { return f }

func (f *waitLimitMBRels) LookupArtistArtistRelations(_ context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	f.calls = append(f.calls, "retrying:"+mbid)
	return nil, f.reports[mbid], f.errs[mbid]
}

func (f *waitLimitMBRels) LookupArtistArtistRelationsOnce(_ context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	f.calls = append(f.calls, "once:"+mbid)
	return nil, f.reports[mbid], f.errs[mbid]
}

// seedStaleMemberOf creates one artist per mbid and a stale auto-derived
// member_of edge between the first and last, which no lookup returns.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) seedStaleMemberOf(mbids ...string) (uint, uint) {
	ids := make([]uint, len(mbids))
	for i, mbid := range mbids {
		ids[i] = suite.createArtistWithMBID(mbid, mbid)
	}
	src, tgt := catalogm.CanonicalOrder(ids[0], ids[len(ids)-1])
	suite.Require().NoError(suite.db.Create(&catalogm.ArtistRelationship{
		SourceArtistID: src, TargetArtistID: tgt,
		RelationshipType: catalogm.RelationshipTypeMemberOf,
		Score:            1.0, AutoDerived: true,
		CreatedAt: time.Now().Add(-time.Hour), UpdatedAt: time.Now().Add(-time.Hour),
	}).Error)
	return src, tgt
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) memberOfEdgeExists(src, tgt uint) bool {
	var n int64
	suite.Require().NoError(suite.db.Model(&catalogm.ArtistRelationship{}).
		Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?", src, tgt, catalogm.RelationshipTypeMemberOf).
		Count(&n).Error)
	return n == 1
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_WaitLimitReachedPartWay() {
	logs := captureDefaultSlog(suite.T())
	src, tgt := suite.seedStaleMemberOf("mbid-a", "mbid-b", "mbid-c", "mbid-d", "mbid-e")
	declined := fmt.Errorf("%w: rate limited (HTTP 503)", ErrMBLookupDeclined)
	client := &waitLimitMBRels{
		reports: map[string]MBLookupReport{
			"mbid-a": {Declines: 2, Retries: 2, BackoffWait: 4 * time.Second},
			// The total crosses the limit during this lookup, which keeps its retries.
			"mbid-b": {Declines: 3, Retries: 3, BackoffWait: 7 * time.Second},
			"mbid-d": {Declines: 1},
		},
		errs: map[string]error{"mbid-d": declined},
	}
	suite.svc.SetArtistRelsClient(client)

	result, err := suite.svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(),
		MusicBrainzArtistRelsOptions{BackoffWaitLimit: 10 * time.Second})
	suite.Require().NoError(err)

	suite.Equal([]string{
		"retrying:mbid-a", "retrying:mbid-b",
		"once:mbid-c", "once:mbid-d", "once:mbid-e",
	}, client.calls, "every artist is visited; lookups from the limit on are sent once")
	suite.True(result.BackoffWaitLimitReached)
	suite.Equal(3, result.LookupsAfterWaitLimit)
	suite.Equal(1, result.LookupsFailed)
	suite.Equal(1, result.LookupsGaveUp)
	suite.Equal(0, result.LookupsNotAttempted)
	suite.Equal(11*time.Second, result.BackoffWait)
	suite.True(suite.memberOfEdgeExists(src, tgt), "no stale reconcile after a failed lookup")

	out := logs.String()
	suite.Equal(1, strings.Count(out, "reached its back-off wait limit"), "one line when the limit is reached")
	suite.Contains(out, "lookups_done=2 lookups_left=3 backoff_wait_ms=11000 backoff_wait_limit_ms=10000")
	suite.Equal(1, strings.Count(out, "level=WARN"), "one WARN per pass")
	suite.Contains(out, "backoff_wait_limit_reached=true lookups_after_wait_limit=3")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_WaitLimitNotReached() {
	logs := captureDefaultSlog(suite.T())
	src, tgt := suite.seedStaleMemberOf("mbid-a", "mbid-b", "mbid-c")
	client := &waitLimitMBRels{reports: map[string]MBLookupReport{
		"mbid-a": {Declines: 4, Retries: 4, BackoffWait: 30 * time.Minute},
		"mbid-b": {Declines: 5, Retries: 5, BackoffWait: 89 * time.Minute},
	}}
	suite.svc.SetArtistRelsClient(client)

	result, err := suite.svc.DeriveMusicBrainzArtistRels(context.Background())
	suite.Require().NoError(err)

	suite.Equal([]string{"retrying:mbid-a", "retrying:mbid-b", "retrying:mbid-c"}, client.calls)
	suite.False(result.BackoffWaitLimitReached)
	suite.Equal(0, result.LookupsAfterWaitLimit)
	suite.Equal(0, result.LookupsFailed)
	suite.Equal(2, result.LookupsDeclinedRecovered)
	suite.False(suite.memberOfEdgeExists(src, tgt), "the stale reconcile ran")
	suite.NotContains(logs.String(), "wait limit")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestDeriveMusicBrainzArtistRels_NextPassStartsWithFullWaitAllowance() {
	_, _ = suite.seedStaleMemberOf("mbid-a", "mbid-b", "mbid-c")
	client := &waitLimitMBRels{reports: map[string]MBLookupReport{
		"mbid-a": {Declines: 1, Retries: 1, BackoffWait: 2 * time.Second},
	}}
	suite.svc.SetArtistRelsClient(client)
	opts := MusicBrainzArtistRelsOptions{BackoffWaitLimit: time.Second}

	first, err := suite.svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(), opts)
	suite.Require().NoError(err)
	suite.True(first.BackoffWaitLimitReached)
	suite.Equal([]string{"retrying:mbid-a", "once:mbid-b", "once:mbid-c"}, client.calls)

	client.calls = nil
	client.reports = nil
	second, err := suite.svc.DeriveMusicBrainzArtistRelsWithOptions(context.Background(), opts)
	suite.Require().NoError(err)
	suite.False(second.BackoffWaitLimitReached)
	suite.Equal(0, second.LookupsAfterWaitLimit)
	suite.Equal([]string{"retrying:mbid-a", "retrying:mbid-b", "retrying:mbid-c"}, client.calls)
}
