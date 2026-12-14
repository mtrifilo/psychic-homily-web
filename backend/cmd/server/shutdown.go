package main

import (
	"context"
	"log"
	"strings"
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

	stillStopping := make([]bool, len(services))
	for i := range stillStopping {
		stillStopping[i] = true
	}
	for remaining := len(services); remaining > 0; remaining-- {
		select {
		case i := <-returned:
			stillStopping[i] = false
		case <-ctx.Done():
			var names []string
			for i, svc := range services {
				if stillStopping[i] {
					names = append(names, svc.name)
				}
			}
			return names
		}
	}
	return nil
}

// cleanStopLine is the last line of a shutdown in which every step finished.
// A deploy log is read for this exact line to tell a clean stop from an
// unclean one, so no other outcome prints it.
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
	// backgroundStopContext returns the context whose end is the shared
	// deadline for every service's Stop.
	backgroundStopContext func() (context.Context, context.CancelFunc)

	shutdownHTTP                func(context.Context) error
	drainAuditWrites            func(context.Context) error
	drainCalendarFeedReadWrites func(context.Context) error
	shutdownDiscord             func(context.Context) error
}

// run performs the sequence and returns the HTTP server's shutdown error. When
// that error is nil, run logs the final line itself.
//
// The HTTP shutdown, the two drains and the Discord wait run whether or not
// every background service stopped by the shared deadline, and none of them
// waits for a service that did not.
func (s shutdownSequence) run() error {
	// Held Discord notices go to the sender now, so they are posted while the
	// steps below run; shutdownDiscord, last, waits for them.
	s.flushHeldDiscord()

	stopCtx, stopCancel := s.backgroundStopContext()
	stillStopping := stopBackgroundServices(stopCtx, s.services)
	stopCancel()
	if len(stillStopping) > 0 {
		s.logger.Printf("WARNING: background services did not stop by the shutdown deadline and are left running: %s",
			strings.Join(stillStopping, ", "))
	}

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

	if len(stillStopping) > 0 {
		s.logger.Println(uncleanStopLine)
	} else {
		s.logger.Println(cleanStopLine)
	}
	return nil
}
