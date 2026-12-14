package main

import (
	"context"
	"log"
)

// backgroundService is one started background service as shutdown sees it.
type backgroundService struct {
	// name identifies the service in the shutdown log.
	name string
	// cancel ends the context the service was started with.
	cancel context.CancelFunc
	// stop is the service's Stop: it ends the service's loops and waits for
	// them to return.
	stop func()
}

// startedServices returns the services that were started, in the order given.
// A nil cancel marks a service that was never started.
func startedServices(services ...backgroundService) []backgroundService {
	started := make([]backgroundService, 0, len(services))
	for _, svc := range services {
		if svc.cancel != nil {
			started = append(started, svc)
		}
	}
	return started
}

// stopBackgroundServices cancels and stops each service in turn.
func stopBackgroundServices(services []backgroundService) {
	for _, svc := range services {
		svc.cancel()
		svc.stop()
	}
}

// shutdownSequence is the server's stop-and-drain sequence. Each step is a
// field so a test can drive the sequence with fakes.
type shutdownSequence struct {
	logger *log.Logger

	flushHeldDiscord func()
	services         []backgroundService

	shutdownHTTP                func(context.Context) error
	drainAuditWrites            func(context.Context) error
	drainCalendarFeedReadWrites func(context.Context) error
	shutdownDiscord             func(context.Context) error
}

// run performs the sequence and returns the HTTP server's shutdown error. When
// that error is nil, run logs the final line itself.
func (s shutdownSequence) run() error {
	// Held Discord notices go to the sender now, so they are posted while the
	// steps below run; shutdownDiscord, last, waits for them.
	s.flushHeldDiscord()

	stopBackgroundServices(s.services)

	ctx, cancel := context.WithTimeout(context.Background(), httpShutdownTimeout)
	defer cancel()

	shutdownErr := s.shutdownHTTP(ctx)

	// After the HTTP server, so no request is still submitting.
	//
	// Its own deadline, not the server's leftovers. The case with a backlog to
	// drain is the same case where srv.Shutdown waited on a long request and
	// spent the budget, so sharing that context would give the drain zero time
	// exactly when it has the most to do.
	drainCtx, drainCancel := context.WithTimeout(context.Background(), auditDrainTimeout)
	defer drainCancel()
	if err := s.drainAuditWrites(drainCtx); err != nil {
		s.logger.Printf("WARNING: %s", err)
	}
	if err := s.drainCalendarFeedReadWrites(drainCtx); err != nil {
		s.logger.Printf("WARNING: %s", err)
	}

	// After the drains above, on a deadline of its own, so it neither takes
	// their time nor holds the process past discordFlushTimeout.
	discordCtx, discordCancel := context.WithTimeout(context.Background(), discordFlushTimeout)
	defer discordCancel()
	if err := s.shutdownDiscord(discordCtx); err != nil {
		s.logger.Printf("WARNING: %s", err)
	}

	if shutdownErr != nil {
		return shutdownErr
	}

	s.logger.Println("Server gracefully stopped.")
	return nil
}
