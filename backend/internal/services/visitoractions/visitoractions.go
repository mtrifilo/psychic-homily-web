// Package visitoractions keeps the daily totals of what visitors do on the
// site, by the kind of page they were on and whether they were signed in.
//
// The table holds totals only. Nothing here stores an account, an address, a
// path or a link's target, and no two counts can be tied to one person.
//
// The site reports the actions, so a total is what browsers said happened. A
// script can add to one, and so can another website through its own visitors'
// browsers, which count as signed out; each address has a budget per minute,
// and nothing bounds the sum.
//
// What each action counts (frontend/lib/analytics/visitorActions.ts):
//
//   - ActionTicketClick: a ticket link clicked.
//   - ActionMusicPlay: a visitor opening the players of a show in a list. The
//     players are other sites' iframes and report nothing, so pressing play in
//     one is in no total. Show, artist, release and scene pages draw theirs
//     already open, so those pages have no rows: that is not nobody listening.
//   - ActionShare: the share sheet completed, or the page's link copied.
//   - ActionCalendarAdd: a calendar app opened with the address, or an .ics
//     file downloaded. Whether the visitor finished in the app is not known.
//   - ActionListenLinkClick: a link to Bandcamp or Spotify clicked.
package visitoractions

import (
	"context"
	"log/slog"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/services/signupsteps"
)

// Action is something a visitor did. The values are
// visitor_action_counts_action_check's.
type Action string

const (
	ActionTicketClick     Action = "ticket_click"
	ActionMusicPlay       Action = "music_play"
	ActionShare           Action = "share"
	ActionCalendarAdd     Action = "calendar_add"
	ActionListenLinkClick Action = "listen_link_click"
)

// Page is the kind of page an action happened on. It is the sign-up steps'
// source, the same list by the same rule, so the two tables compare.
type Page = signupsteps.Source

// writeTimeout bounds how long one count may hold the background writer and a
// database connection.
const writeTimeout = 5 * time.Second

// Recorder counts visitor actions. Count returns at once and reports nothing:
// the write happens on a bounded background writer, and one that fails, times
// out or finds the queue full is logged and leaves a total low.
//
// A nil Recorder counts nothing.
type Recorder struct {
	db *gorm.DB
	// submit runs the write after the caller has moved on. Production uses
	// shared.SubmitVisitorActionWrite.
	submit func(work func()) bool
	now    func() time.Time
}

// NewRecorder creates the recorder over database.
func NewRecorder(database *gorm.DB) *Recorder {
	return &Recorder{db: database, submit: shared.SubmitVisitorActionWrite, now: time.Now}
}

// Count adds one to today's total of action on page. The day is the UTC day of
// the call, not of the write, and this is the one place it is computed.
func (r *Recorder) Count(action Action, page Page, signedIn bool) {
	if r == nil || r.db == nil {
		return
	}
	day := r.now().UTC().Format(time.DateOnly)
	r.submit(func() {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		err := r.db.WithContext(ctx).Exec(`
			INSERT INTO visitor_action_counts (day, action, page, signed_in, count)
			VALUES (?::date, ?, ?, ?, 1)
			ON CONFLICT (day, action, page, signed_in) DO UPDATE SET count = visitor_action_counts.count + 1`,
			day, string(action), string(page), signedIn).Error
		if err != nil {
			slog.Default().Error("visitor_action_count_failed", "action", string(action), "error", err)
		}
	})
}
