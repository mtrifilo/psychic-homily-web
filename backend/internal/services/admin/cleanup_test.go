package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	authm "psychic-homily-backend/internal/models/auth"

	"github.com/getsentry/sentry-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubUserService is a minimal stub for cleanup tests.
type stubUserService struct{}

func (s *stubUserService) GetExpiredDeletedAccounts() ([]authm.User, error) {
	return nil, fmt.Errorf("database not initialized")
}
func (s *stubUserService) PermanentlyDeleteUser(userID uint) (bool, error) {
	return false, fmt.Errorf("database not initialized")
}

// --- NewCleanupService ---

func TestNewCleanupService(t *testing.T) {
	// Pass nil DB — will call db.GetDB() which returns nil in test env
	svc := NewCleanupService(nil, &stubUserService{})
	assert.NotNil(t, svc)
	assert.Equal(t, DefaultCleanupInterval, svc.interval)
	assert.NotNil(t, svc.stopCh)
	assert.NotNil(t, svc.logger)
}

func TestNewCleanupService_EnvOverride(t *testing.T) {
	t.Setenv("CLEANUP_INTERVAL_HOURS", "12")
	svc := NewCleanupService(nil, &stubUserService{})
	assert.Equal(t, 12*time.Hour, svc.interval)
}

func TestNewCleanupService_InvalidEnvIgnored(t *testing.T) {
	t.Setenv("CLEANUP_INTERVAL_HOURS", "not-a-number")
	svc := NewCleanupService(nil, &stubUserService{})
	assert.Equal(t, DefaultCleanupInterval, svc.interval)
}

func TestNewCleanupService_ZeroEnvIgnored(t *testing.T) {
	t.Setenv("CLEANUP_INTERVAL_HOURS", "0")
	svc := NewCleanupService(nil, &stubUserService{})
	assert.Equal(t, DefaultCleanupInterval, svc.interval)
}

func TestNewCleanupService_NegativeEnvIgnored(t *testing.T) {
	t.Setenv("CLEANUP_INTERVAL_HOURS", "-5")
	svc := NewCleanupService(nil, &stubUserService{})
	assert.Equal(t, DefaultCleanupInterval, svc.interval)
}

// --- Start / Stop lifecycle ---

func TestCleanupService_StartStop(t *testing.T) {
	svc := NewCleanupService(nil, &stubUserService{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start should not block or panic (cleanup cycle will log DB error and continue)
	svc.Start(ctx)

	// Give it a moment to run the initial cleanup cycle
	time.Sleep(50 * time.Millisecond)

	// Stop should return without hanging
	done := make(chan struct{})
	go func() {
		svc.Stop()
		close(done)
	}()

	select {
	case <-done:
		// Success — stopped cleanly
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() did not return within timeout")
	}
}

func TestCleanupService_ContextCancellation(t *testing.T) {
	svc := NewCleanupService(nil, &stubUserService{})
	ctx, cancel := context.WithCancel(context.Background())

	svc.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	// Cancel the context — run loop should exit
	cancel()

	// wg.Wait should unblock
	done := make(chan struct{})
	go func() {
		svc.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// Success
	case <-time.After(2 * time.Second):
		t.Fatal("goroutine did not exit after context cancellation")
	}
}

// purgeStub fails the purge of the accounts in failing, reports the ones in
// recovered as no longer due, and counts the others.
type purgeStub struct {
	accounts  []authm.User
	listErr   error
	failing   map[uint]error
	recovered map[uint]bool
	purged    []uint
}

func (s *purgeStub) GetExpiredDeletedAccounts() ([]authm.User, error) { return s.accounts, s.listErr }
func (s *purgeStub) PermanentlyDeleteUser(userID uint) (bool, error) {
	if err := s.failing[userID]; err != nil {
		return false, err
	}
	if s.recovered[userID] {
		return false, nil
	}
	s.purged = append(s.purged, userID)
	return true, nil
}

// recordGlobalSentry keeps the events captured on the global hub and sends none.
func recordGlobalSentry(t *testing.T) func() []*sentry.Event {
	t.Helper()
	var mu sync.Mutex
	var events []*sentry.Event
	client, err := sentry.NewClient(sentry.ClientOptions{
		BeforeSend: func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			mu.Lock()
			defer mu.Unlock()
			events = append(events, event)
			return nil
		},
	})
	require.NoError(t, err)
	previous := sentry.CurrentHub().Client()
	sentry.CurrentHub().BindClient(client)
	t.Cleanup(func() { sentry.CurrentHub().BindClient(previous) })
	return func() []*sentry.Event {
		mu.Lock()
		defer mu.Unlock()
		return append([]*sentry.Event(nil), events...)
	}
}

// An account recovered after the cycle listed it is neither purged nor failed,
// and the log names accounts by id only.
func TestRunCleanupCycle_SkipsAnAccountNoLongerDue(t *testing.T) {
	recorded := recordGlobalSentry(t)
	email := "leaving@example.com"
	users := &purgeStub{
		accounts:  []authm.User{{ID: 21, Email: &email}, {ID: 22, Email: &email}},
		recovered: map[uint]bool{21: true},
	}
	svc := NewCleanupService(nil, users)
	var logged bytes.Buffer
	svc.logger = slog.New(slog.NewTextHandler(&logged, nil))

	purged, err := svc.runCleanupCycle()

	require.NoError(t, err)
	assert.Equal(t, 1, purged)
	assert.Equal(t, []uint{22}, users.purged)
	assert.Empty(t, recorded())
	assert.Contains(t, logged.String(), "user_id=22")
	assert.NotContains(t, logged.String(), "example.com")
}

func TestRunCleanupCycle_ReportsAFailedPurgeWithoutTheEmail(t *testing.T) {
	recorded := recordGlobalSentry(t)
	email := "leaving@example.com"
	users := &purgeStub{
		accounts: []authm.User{{ID: 11, Email: &email}, {ID: 12, Email: &email}, {ID: 13, Email: &email}},
		failing:  map[uint]error{11: errors.New("blocked"), 13: errors.New("blocked")},
	}

	purged, err := NewCleanupService(nil, users).runCleanupCycle()

	assert.Equal(t, 1, purged)
	assert.Equal(t, []uint{12}, users.purged, "one failure does not stop the others")
	assert.ErrorContains(t, err, "purge account 11: blocked")
	assert.ErrorContains(t, err, "purge account 13: blocked")

	events := recorded()
	require.Len(t, events, 1, "one event per cycle")
	assert.Equal(t, "account_cleanup", events[0].Tags["service"])
	assert.Equal(t, []string{"account-cleanup", "purge-failed"}, events[0].Fingerprint)
	assert.Equal(t, "[11 13]", events[0].Extra["account_ids"])
	encoded, err := json.Marshal(events[0])
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "leaving")
}

func TestRunCleanupCycle_ReportsAFailedListing(t *testing.T) {
	recorded := recordGlobalSentry(t)
	_, err := NewCleanupService(nil, &purgeStub{listErr: errors.New("db down")}).runCleanupCycle()
	assert.ErrorContains(t, err, "db down")
	require.Len(t, recorded(), 1)
}

func TestRunCleanupCycle_SuccessReportsNothing(t *testing.T) {
	recorded := recordGlobalSentry(t)
	purged, err := NewCleanupService(nil, &purgeStub{accounts: []authm.User{{ID: 1}}}).runCleanupCycle()
	require.NoError(t, err)
	assert.Equal(t, 1, purged)
	assert.Empty(t, recorded())
}
