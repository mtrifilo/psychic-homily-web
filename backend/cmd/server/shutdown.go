package main

import (
	"context"
	"log"
	"strings"
	"time"
)

// httpShutdownTimeout bounds how long shutdown waits for the HTTP server's
// requests in flight to finish.
const httpShutdownTimeout = 10 * time.Second

// auditDrainTimeout bounds how long shutdown waits for the queued audit writes
// after the HTTP server has stopped. It matches the server's own shutdown
// budget rather than sharing its context, so a slow request drain does not
// silently spend the audit drain's time.
const auditDrainTimeout = 10 * time.Second

// discordFlushTimeout bounds how long shutdown waits for the held and queued
// Discord notices to be posted. One post normally takes well under a second;
// a notice still waiting when it passes is abandoned.
const discordFlushTimeout = 5 * time.Second

// backgroundStopTimeout is the one deadline every background service's Stop
// shares. Every service normally stops within a few milliseconds. Railway has
// been measured to stop a server about 11 s after SIGTERM, so 3 s here leaves
// about 8 s for the HTTP shutdown, the drains and the Discord wait, which
// normally take milliseconds. A service still stopping at the deadline is
// named in the log and left running until the process exits.
const backgroundStopTimeout = 3 * time.Second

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

// stopBackgroundServices cancels every service in the order given, then calls
// every Stop at once, and returns when all of them have returned or when ctx
// is done, whichever is first. It returns the names, in the order given, of
// the services whose Stop had not returned.
//
// Every cancel happens before any Stop, and no Stop waits behind another, so
// a Stop that never returns keeps neither the cancel nor the Stop from any
// other service. A Stop still running when this returns keeps running until
// the process exits.
func stopBackgroundServices(ctx context.Context, services []backgroundService) []string {
	for _, svc := range services {
		svc.cancel()
	}

	// Buffered for every service, so a Stop that returns after this function
	// has given up on it never blocks on its send.
	returned := make(chan int, len(services))
	for i, svc := range services {
		go func() {
			svc.stop()
			returned <- i
		}()
	}

	stopped := make([]bool, len(services))
	for remaining := len(services); remaining > 0; remaining-- {
		select {
		case i := <-returned:
			stopped[i] = true
		case <-ctx.Done():
			// A Stop whose return is already sent counts as stopped, even when
			// the deadline and its send were ready together.
			for drained := false; !drained; {
				select {
				case i := <-returned:
					stopped[i] = true
				default:
					drained = true
				}
			}
			var names []string
			for i, svc := range services {
				if !stopped[i] {
					names = append(names, svc.name)
				}
			}
			return names
		}
	}
	return nil
}

// cleanStopLine is the last line of a shutdown in which every background
// service stopped by the shared deadline and the HTTP server shut down without
// error. A deploy log is read for this exact line to tell whether every
// background service stopped, so a shutdown that left one running never prints
// it. A drain or Discord wait that gave up is reported by its own WARNING line.
const cleanStopLine = "Server gracefully stopped."

// uncleanStopLine is the last line of a shutdown that went on while background
// services were still stopping.
const uncleanStopLine = "Server stopped with background services still running."

// shutdownSequence is the server's stop-and-drain sequence. Each step is a
// field so a test can drive the sequence with fakes.
type shutdownSequence struct {
	logger *log.Logger

	flushHeldDiscord func()
	services         []backgroundService
	// stopTimeout is the shared deadline for every service's Stop. Zero means
	// backgroundStopTimeout, so a sequence built without it still gives every
	// service the production deadline rather than none.
	stopTimeout time.Duration

	shutdownHTTP                func(context.Context) error
	drainAuditWrites            func(context.Context) error
	drainCalendarFeedReadWrites func(context.Context) error
	drainActiveDayWrites        func(context.Context) error
	drainSignupStepWrites       func(context.Context) error
	drainVisitorActionWrites    func(context.Context) error
	shutdownDiscord             func(context.Context) error
}

// servicesStopTimeout is the shared deadline the services' Stops get.
func (s shutdownSequence) servicesStopTimeout() time.Duration {
	if s.stopTimeout <= 0 {
		return backgroundStopTimeout
	}
	return s.stopTimeout
}

// run performs the sequence and returns the HTTP server's shutdown error. When
// that error is nil, run logs the final line itself. The services' shared stop
// deadline is s.stopTimeout (backgroundStopTimeout when zero) from now, or the
// end of ctx if sooner.
//
// The HTTP shutdown, the drains and the Discord wait run whether or not
// every background service stopped by the shared deadline, and none of them
// waits for a service that did not.
func (s shutdownSequence) run(ctx context.Context) error {
	// Held Discord notices go to the sender now, so they are posted while the
	// steps below run; shutdownDiscord, last, waits for them.
	s.flushHeldDiscord()

	stopCtx, stopCancel := context.WithTimeout(ctx, s.servicesStopTimeout())
	stillStopping := stopBackgroundServices(stopCtx, s.services)
	stopCancel()
	if len(stillStopping) > 0 {
		s.logger.Printf("WARNING: background services did not stop by the shutdown deadline and are left running: %s",
			strings.Join(stillStopping, ", "))
	}

	httpCtx, httpCancel := context.WithTimeout(context.Background(), httpShutdownTimeout)
	defer httpCancel()

	shutdownErr := s.shutdownHTTP(httpCtx)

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
	if err := s.drainActiveDayWrites(drainCtx); err != nil {
		s.logger.Printf("WARNING: %s", err)
	}
	if err := s.drainSignupStepWrites(drainCtx); err != nil {
		s.logger.Printf("WARNING: %s", err)
	}
	if err := s.drainVisitorActionWrites(drainCtx); err != nil {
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

	if len(stillStopping) > 0 {
		s.logger.Println(uncleanStopLine)
	} else {
		s.logger.Println(cleanStopLine)
	}
	return nil
}
