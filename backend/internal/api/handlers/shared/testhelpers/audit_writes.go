package testhelpers

import (
	"sync"

	servicesshared "psychic-homily-backend/internal/services/shared"
)

// WaitForAuditWrites returns once every audit write queued so far is done. The
// queue is first in, first out, so occupying every worker at the same moment
// proves no earlier write is still waiting or running.
func WaitForAuditWrites() {
	var barrier sync.WaitGroup
	barrier.Add(servicesshared.AuditWriteWorkers)
	for range servicesshared.AuditWriteWorkers {
		servicesshared.SubmitAuditWrite("test_barrier", func() {
			barrier.Done()
			barrier.Wait()
		})
	}
	barrier.Wait()
}
