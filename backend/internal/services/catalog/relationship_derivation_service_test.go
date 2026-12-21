package catalog

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
)

const (
	// derivationStopBound is how long Stop may take once the loop's context is
	// cancelled with a MusicBrainz lookup in flight: well under the client's
	// 1.1 s slot between lookups. The fake lookup returns as soon as its context
	// is done, so this bounds the cycle's own exit and the run-state write, not
	// the real client's throttle.
	derivationStopBound = 500 * time.Millisecond

	// derivationReachBound is a failure deadline only: a passing run reaches the
	// MusicBrainz pass in milliseconds.
	derivationReachBound = 10 * time.Second
)

// blockingMBRels holds every lookup until the lookup's context is done or
// release is closed, and closes entered when the first lookup starts.
type blockingMBRels struct {
	entered     chan struct{}
	enteredOnce sync.Once
	release     chan struct{}
	calls       atomic.Int32
}

func newBlockingMBRels() *blockingMBRels {
	return &blockingMBRels{entered: make(chan struct{}), release: make(chan struct{})}
}

func (f *blockingMBRels) ForPass() MBArtistRelsLookups { return f }

func (f *blockingMBRels) LookupArtistArtistRelationsOnce(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error) {
	return f.LookupArtistArtistRelations(ctx, mbid)
}

func (f *blockingMBRels) LookupArtistArtistRelations(ctx context.Context, _ string) ([]MBArtistRel, MBLookupReport, error) {
	f.calls.Add(1)
	f.enteredOnce.Do(func() { close(f.entered) })
	select {
	case <-ctx.Done():
		return nil, MBLookupReport{}, fmt.Errorf("request failed: %w", ctx.Err())
	case <-f.release:
		return nil, MBLookupReport{}, nil
	}
}

// newDerivationService wires a derivation service over the suite's relationship
// service, with client as its MusicBrainz client and its log written to logs.
// Read logs only after the cycle has returned (Stop, or RunDerivationCycle).
func (suite *ArtistRelationshipServiceIntegrationTestSuite) newDerivationService(client artistArtistRelsClient, logs *bytes.Buffer) *RelationshipDerivationService {
	suite.svc.SetArtistRelsClient(client)
	suite.T().Cleanup(func() { suite.svc.SetArtistRelsClient(nil) })
	svc := NewRelationshipDerivationService(suite.svc)
	svc.logger = slog.New(slog.NewTextHandler(logs, nil))
	return svc
}

// seedSharedBillAndLabel creates two artists with MBIDs who share one approved
// show and one label, so every step of a cycle has something to derive.
func (suite *ArtistRelationshipServiceIntegrationTestSuite) seedSharedBillAndLabel() (uint, uint) {
	a := suite.createArtistWithMBID("Derive A", "mbid-derive-a")
	b := suite.createArtistWithMBID("Derive B", "mbid-derive-b")
	show := suite.createShow("Shared bill")
	suite.addArtistToShow(show, a)
	suite.addArtistToShow(show, b)
	label := suite.createLabel("Shared label")
	suite.addArtistToLabel(label, a)
	suite.addArtistToLabel(label, b)
	return a, b
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) deleteDerivationRunState() {
	suite.Require().NoError(suite.db.Exec(
		"DELETE FROM background_service_runs WHERE name = ?", relationshipDerivationLoopName).Error)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) countAutoDerived(relType string) int64 {
	var n int64
	suite.Require().NoError(suite.db.Model(&catalogm.ArtistRelationship{}).
		Where("relationship_type = ? AND auto_derived = true", relType).
		Count(&n).Error)
	return n
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestRelationshipDerivation_StopReturnsPromptlyWithMusicBrainzLookupInFlight() {
	suite.seedSharedBillAndLabel()
	suite.deleteDerivationRunState()
	suite.T().Cleanup(suite.deleteDerivationRunState)

	client := newBlockingMBRels()
	logs := &bytes.Buffer{}
	svc := suite.newDerivationService(client, logs)
	svc.runAtBoot = true
	svc.runStore = shared.NewGormRunStore(suite.db)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.Start(ctx)

	select {
	case <-client.entered:
	case <-time.After(derivationReachBound):
		close(client.release)
		svc.Stop()
		suite.FailNow("the cycle never reached the MusicBrainz pass")
	}

	cancel()
	stopped := make(chan struct{})
	go func() {
		svc.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(derivationStopBound):
		// Let the pass finish so the loop goroutine exits before the next test.
		close(client.release)
		<-stopped
		suite.FailNowf("Stop waited on the MusicBrainz pass",
			"Stop() did not return within %s of the loop's context being cancelled", derivationStopBound)
	}

	suite.Equal(int32(1), client.calls.Load(), "the pass must not start another lookup after the cancel")

	log := logs.String()
	suite.Contains(log, "relationship derivation cycle interrupted")
	suite.NotContains(log, "relationship derivation cycle complete")

	// The shared steps run before the MusicBrainz pass and keep what they wrote;
	// the pass that was cut short writes nothing.
	suite.Equal(int64(1), suite.countAutoDerived(catalogm.RelationshipTypeSharedBills))
	suite.Equal(int64(1), suite.countAutoDerived(catalogm.RelationshipTypeSharedLabel))
	suite.Equal(int64(0), suite.countAutoDerived(catalogm.RelationshipTypeMemberOf))

	var run shared.BackgroundServiceRun
	suite.Require().NoError(suite.db.Where("name = ?", relationshipDerivationLoopName).First(&run).Error)
	suite.Nil(run.LastStartedAt, "the interrupted cycle's claim must be released")
	suite.Nil(run.LastCompletedAt, "an interrupted cycle must not stamp a completion")
	suite.Nil(run.LastSuccessAt, "an interrupted cycle must not stamp a success")
	suite.Equal(int64(0), run.RunCount)
	suite.Require().NotNil(run.LastError)
	suite.Equal("cycle interrupted by shutdown", *run.LastError)
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestRelationshipDerivation_CompleteCycleRunsEveryStep() {
	suite.seedSharedBillAndLabel()
	logs := &bytes.Buffer{}
	svc := suite.newDerivationService(&fakeMBRels{byMBID: map[string][]MBArtistRel{
		"mbid-derive-a": {{Type: "member of band", PeerMBID: "mbid-derive-b"}},
	}}, logs)

	svc.RunDerivationCycle(context.Background())

	log := logs.String()
	suite.Contains(log, "relationship derivation cycle complete")
	suite.NotContains(log, "relationship derivation cycle interrupted")
	suite.Equal(int64(1), suite.countAutoDerived(catalogm.RelationshipTypeSharedBills))
	suite.Equal(int64(1), suite.countAutoDerived(catalogm.RelationshipTypeSharedLabel))
	suite.Equal(int64(1), suite.countAutoDerived(catalogm.RelationshipTypeMemberOf))
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestRelationshipDerivation_SummaryReportsBackoffWaitLimit() {
	suite.seedSharedBillAndLabel()
	client := &waitLimitMBRels{reports: map[string]MBLookupReport{
		"mbid-derive-a": {Declines: 1, Retries: 1, BackoffWait: mbArtistRelsPassBackoffWaitLimit},
	}}
	logs := &bytes.Buffer{}
	svc := suite.newDerivationService(client, logs)

	svc.RunDerivationCycle(context.Background())

	suite.Equal([]string{"retrying:mbid-derive-a", "once:mbid-derive-b"}, client.calls)
	var summary string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "musicbrainz artist-rels derivation complete") {
			summary = line
		}
	}
	suite.Contains(summary, "backoff_wait_limit_reached=true lookups_after_wait_limit=1")
}

func (suite *ArtistRelationshipServiceIntegrationTestSuite) TestRelationshipDerivation_CancelledContextStartsNoStep() {
	suite.seedSharedBillAndLabel()
	client := newBlockingMBRels()
	logs := &bytes.Buffer{}
	svc := suite.newDerivationService(client, logs)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	svc.RunDerivationCycle(ctx)

	log := logs.String()
	suite.Contains(log, "relationship derivation cycle interrupted")
	suite.NotContains(log, "relationship derivation cycle complete")
	suite.NotContains(log, "shared bills derivation complete")
	suite.Equal(int32(0), client.calls.Load())

	var n int64
	suite.Require().NoError(suite.db.Model(&catalogm.ArtistRelationship{}).Count(&n).Error)
	suite.Equal(int64(0), n)
}
