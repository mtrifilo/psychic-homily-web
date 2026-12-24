package visitoractions

import (
	"fmt"
	"maps"
	"testing"
	"time"

	"psychic-homily-backend/internal/services/signupsteps"
	"psychic-homily-backend/internal/testutil"
)

// Counting never needs a recorder or a database to be there.
func TestCount_WithoutARecorderOrDatabaseDoesNothing(t *testing.T) {
	var none *Recorder
	none.Count(ActionShare, signupsteps.SourceShow, false)
	NewRecorder(nil).Count(ActionShare, signupsteps.SourceShow, false)
}

// One row per UTC day, action, page and signed-in state, and the table refuses
// anything outside the fixed lists.
func TestCount_AddsToOneRowPerCombination(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	td := testutil.SetupTestPostgres(t)
	t.Cleanup(td.Cleanup)
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	r := &Recorder{
		db:     td.DB,
		submit: func(work func()) bool { work(); return true },
		now:    func() time.Time { return at },
	}

	r.Count(ActionTicketClick, signupsteps.SourceShow, false)
	r.Count(ActionTicketClick, signupsteps.SourceShow, false)
	r.Count(ActionTicketClick, signupsteps.SourceShow, true)
	r.Count(ActionShare, signupsteps.SourceShow, false)
	r.Count("page_view", signupsteps.SourceShow, false)
	r.Count(ActionShare, "/shows/some-band", false)
	// 18:00 on the 23rd in Phoenix is the 24th in UTC.
	at = time.Date(2026, 12, 23, 18, 0, 0, 0, time.FixedZone("MST", -7*3600))
	r.Count(ActionTicketClick, signupsteps.SourceShow, false)

	var rows []struct {
		Day, Action, Page string
		SignedIn          bool
		Count             int64
	}
	if err := td.DB.Raw("SELECT day::text AS day, action, page, signed_in, count FROM visitor_action_counts").Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, row := range rows {
		got[fmt.Sprintf("%s %s %s %t", row.Day, row.Action, row.Page, row.SignedIn)] = row.Count
	}
	want := map[string]int64{
		"2026-12-23 ticket_click show false": 2,
		"2026-12-23 ticket_click show true":  1,
		"2026-12-23 share show false":        1,
		"2026-12-24 ticket_click show false": 1,
	}
	if !maps.Equal(got, want) {
		t.Errorf("totals = %v, want %v", got, want)
	}
}
