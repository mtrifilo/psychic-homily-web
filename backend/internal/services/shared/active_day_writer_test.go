package shared

import (
	"testing"
	"time"
)

// A submitted active-day record runs on the process-wide writer.
func TestSubmitActiveDayWrite_RunsTheWork(t *testing.T) {
	ran := make(chan struct{})
	if !SubmitActiveDayWrite(func() { close(ran) }) {
		t.Fatal("an idle writer must accept the work")
	}
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the submitted work did not run within 5s")
	}
}
