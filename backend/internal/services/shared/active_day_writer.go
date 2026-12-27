package shared

import (
	"context"
	"sync"
	"sync/atomic"
)

// ActiveDayWriteWorkers is how many active-day records may be in the database
// at once. Each is a single-row insert made at most once per account per day,
// so one worker is enough, and it holds at most one pool connection. Exported
// so the composition root can compare the background workers with the pool
// ceiling at boot.
const ActiveDayWriteWorkers = 1

// activeDayWriteQueueDepth is how many active-day records may be waiting. A
// dropped record is offered again by the account's next profile load that day.
const activeDayWriteQueueDepth = 256

// activeDayWriter is the process-wide bounded writer for active-day records,
// built on first use like auditWriter and for the same reasons.
var (
	activeDayWriterStarted atomic.Bool
	activeDayWriter        = sync.OnceValue(func() *boundedWriter {
		activeDayWriterStarted.Store(true)
		return newBoundedWriter("user_active_day", ActiveDayWriteWorkers, activeDayWriteQueueDepth)
	})
)

// SubmitActiveDayWrite queues an active-day record on its bounded writer and
// reports whether it was accepted; it never blocks. The work must bound its own
// duration (see boundedWriter's loss policy).
func SubmitActiveDayWrite(work func()) bool {
	return activeDayWriter().submit("user_active_day", work)
}

// ShutdownActiveDayWrites drains the queued active-day records, under the same
// contract as ShutdownAuditWrites.
func ShutdownActiveDayWrites(ctx context.Context) error {
	if !activeDayWriterStarted.Load() {
		return nil
	}
	return activeDayWriter().shutdown(ctx)
}
