package shared

import (
	"context"
	"sync"
	"sync/atomic"
)

// VisitorActionWorkers is how many visitor action counts may be in the
// database at once. One, for the reason SignupStepWorkers is one. Exported so
// the composition root can compare the background workers with the pool ceiling
// at boot.
const VisitorActionWorkers = 1

// visitorActionQueueDepth is how many counts may be waiting. It absorbs a
// burst; a count dropped past it makes a daily total low by one.
const visitorActionQueueDepth = 256

// visitorActionWriter is the process-wide bounded writer for visitor action
// counts, built on first use like auditWriter and for the same reasons. The
// counts arrive on an unauthenticated endpoint, so they have a queue of their
// own: a flood there can only ever drop visitor action counts.
var (
	visitorActionWriterStarted atomic.Bool
	visitorActionWriter        = sync.OnceValue(func() *boundedWriter {
		visitorActionWriterStarted.Store(true)
		return newBoundedWriter("visitor_action", VisitorActionWorkers, visitorActionQueueDepth)
	})
)

// SubmitVisitorActionWrite queues a visitor action count on its bounded writer
// and reports whether it was accepted; it never blocks. The work must bound
// its own duration (see boundedWriter's loss policy).
func SubmitVisitorActionWrite(work func()) bool {
	return visitorActionWriter().submit("visitor_action", work)
}

// ShutdownVisitorActionWrites drains the queued counts, under the same
// contract as ShutdownAuditWrites.
func ShutdownVisitorActionWrites(ctx context.Context) error {
	if !visitorActionWriterStarted.Load() {
		return nil
	}
	return visitorActionWriter().shutdown(ctx)
}
