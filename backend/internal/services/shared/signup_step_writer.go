package shared

import (
	"context"
	"sync"
	"sync/atomic"
)

// SignupStepWorkers is how many sign-up step counts may be in the database at
// once. One is enough and is also the right number: counts of the same day,
// step and source update one row, so a second worker would mostly wait on the
// first one's lock while holding a connection. Exported so the composition
// root can compare the background workers with the pool ceiling at boot.
const SignupStepWorkers = 1

// signupStepQueueDepth is how many counts may be waiting. It absorbs a burst;
// a count dropped past it makes a daily total low by one.
const signupStepQueueDepth = 256

// signupStepWriter is the process-wide bounded writer for sign-up step counts,
// built on first use like auditWriter and for the same reasons. It has a queue
// of its own so that a flood of counted requests can only ever drop counts,
// never an audit row.
var (
	signupStepWriterStarted atomic.Bool
	signupStepWriter        = sync.OnceValue(func() *boundedWriter {
		signupStepWriterStarted.Store(true)
		return newBoundedWriter("signup_step", SignupStepWorkers, signupStepQueueDepth)
	})
)

// SubmitSignupStepWrite queues a sign-up step count on its bounded writer and
// reports whether it was accepted; it never blocks. The work must bound its
// own duration (see boundedWriter's loss policy).
func SubmitSignupStepWrite(work func()) bool {
	return signupStepWriter().submit("signup_step", work)
}

// ShutdownSignupStepWrites drains the queued counts, under the same contract
// as ShutdownAuditWrites.
func ShutdownSignupStepWrites(ctx context.Context) error {
	if !signupStepWriterStarted.Load() {
		return nil
	}
	return signupStepWriter().shutdown(ctx)
}
