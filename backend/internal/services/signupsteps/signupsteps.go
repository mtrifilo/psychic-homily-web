// Package signupsteps keeps the daily totals of the sign-up steps: how many
// sign-ups were started, how many accounts were created, how many verified
// their address, and how many made a first save or follow, each by the kind of
// page that prompted the sign-up.
//
// The table holds totals only. Nothing here stores an account, an address or a
// path, and no step can be joined to another step of the same person.
//
// What each step counts:
//
//   - StepStarted: a submit, not a person. Someone who corrects a refused
//     password and submits again is two. Password and passkey sign-ups count
//     the submit itself. A Google or Apple start is the same request for a
//     sign-in and a sign-up, so neither counts there. Google's counts at its
//     callback with an identity no account holds, so someone who gives up on
//     Google's own page is in no total. Apple's counts as the account is
//     created, so it always equals Apple's StepCreated, and someone who gives
//     up before that is in no total.
//   - StepCreated: the insert of an account, so at most once per account.
//   - StepVerified: an account's address becoming verified, once per account.
//     An account whose provider vouched for the address is verified as it is
//     created.
//   - StepFirstMark: a non-admin account's first save or follow, once per
//     account. The save a submitted show gets on its submitter's behalf is one.
package signupsteps

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/shared"
)

// Step is one step of signing up. The values are signup_step_counts_step_check's.
type Step string

const (
	StepStarted   Step = "started"
	StepCreated   Step = "created"
	StepVerified  Step = "verified"
	StepFirstMark Step = "first_mark"
)

// Source is the kind of page that prompted a sign-up. The values are
// signup_step_counts_source_check's, and SourceOfPath only ever returns one of
// them, so nothing a request carries can add a value.
type Source string

const (
	SourceShow    Source = "show"
	SourceArtist  Source = "artist"
	SourceVenue   Source = "venue"
	SourceRelease Source = "release"
	SourceScene   Source = "scene"
	SourceHome    Source = "home"
	// SourceOther is a page that is none of the kinds above: a list page, a
	// calendar page, a label, settings.
	SourceOther Source = "other"
	// SourceUnknown is a step nothing named a page for.
	SourceUnknown Source = "unknown"
)

// entityPageSources are the first path segments whose pages under them are one
// entity's own.
var entityPageSources = map[string]Source{
	"shows":    SourceShow,
	"artists":  SourceArtist,
	"venues":   SourceVenue,
	"releases": SourceRelease,
	"scenes":   SourceScene,
}

// SourceOfPath is the kind of page path names. path is a decoded URL path on
// the frontend, without query or fragment.
//
// An entity's own page and the pages under it are that entity's kind; the list
// at /shows, /artists and so on is SourceOther. Two routes under /shows are not
// a show: the submit form, and the calendar at /shows/{year}/{month}.
func SourceOfPath(path string) Source {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return SourceHome
	}
	family, rest, nested := strings.Cut(trimmed, "/")
	source, ok := entityPageSources[family]
	if !ok || !nested {
		return SourceOther
	}
	if source == SourceShow && (rest == "submit" || strings.Contains(rest, "/")) {
		return SourceOther
	}
	return source
}

// writeTimeout bounds how long one count may hold the background writer and a
// database connection.
const writeTimeout = 5 * time.Second

// Recorder counts sign-up steps. Every method returns at once and reports
// nothing: the write happens on a bounded background writer, and one that
// fails, times out or finds the queue full is logged and leaves a total low.
// A caller can therefore never be failed, delayed or changed by a count.
//
// A nil Recorder counts nothing.
type Recorder struct {
	db *gorm.DB
	// submit runs the write after the caller has moved on. Production uses
	// shared.SubmitSignupStepWrite.
	submit func(work func()) bool
	now    func() time.Time
}

// NewRecorder creates the recorder over database.
func NewRecorder(database *gorm.DB) *Recorder {
	return &Recorder{db: database, submit: shared.SubmitSignupStepWrite, now: time.Now}
}

// NewSynchronousRecorder is NewRecorder with every write finished before the
// call returns, for tests that read the totals.
func NewSynchronousRecorder(database *gorm.DB) *Recorder {
	return &Recorder{db: database, submit: func(work func()) bool { work(); return true }, now: time.Now}
}

// Count adds one to today's total of step for source. The caller says that the
// step happened; StepFirstMark is CountFirstMark's, which decides that itself.
func (r *Recorder) Count(step Step, source Source) {
	r.write(string(step), `
		INSERT INTO signup_step_counts (day, step, source, count)
		VALUES (?::date, ?, ?, 1)
		ON CONFLICT (day, step, source) DO UPDATE SET count = signup_step_counts.count + 1`,
		func(day string) []any { return []any{day, string(step), string(source)} })
}

// CountCreated counts an account this request inserted, and its verification
// with it when it was created with a verified address.
func (r *Recorder) CountCreated(source Source, emailVerified bool) {
	r.Count(StepCreated, source)
	if emailVerified {
		r.Count(StepVerified, source)
	}
}

// CountFirstMark counts userID's save or follow when it is the account's first
// and the account is not an admin. Call it after the save or follow has
// committed; every later call for the account does nothing.
//
// Once per account holds under concurrent calls because the marker and the
// count are one statement: the UPDATE takes the account's row lock, and a call
// that waited for it re-reads the marker and matches no row. A statement that
// fails leaves the marker unset too, so the account's next mark counts instead.
// An admin's first mark sets the marker without counting, so an account that
// stops being an admin does not count a later one as its first.
//
// The source is always unknown: nothing on the account says which page
// prompted its sign-up, and keeping that would be a personal record.
func (r *Recorder) CountFirstMark(userID uint) {
	r.write(string(StepFirstMark), `
		WITH marked AS (
			UPDATE users SET first_mark_counted = TRUE
			WHERE id = ? AND NOT first_mark_counted
			RETURNING is_admin
		)
		INSERT INTO signup_step_counts (day, step, source, count)
		SELECT ?::date, ?::text, ?::text, 1 FROM marked WHERE is_admin IS NOT TRUE
		ON CONFLICT (day, step, source) DO UPDATE SET count = signup_step_counts.count + 1`,
		func(day string) []any {
			return []any{userID, day, string(StepFirstMark), string(SourceUnknown)}
		})
}

// write hands one statement to the background writer. The day is the UTC day
// of the call, not of the write, and this is the one place it is computed.
func (r *Recorder) write(step, statement string, args func(day string) []any) {
	if r == nil || r.db == nil {
		return
	}
	bound := args(r.now().UTC().Format(time.DateOnly))
	r.submit(func() {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		if err := r.db.WithContext(ctx).Exec(statement, bound...).Error; err != nil {
			slog.Default().Error("signup_step_count_failed", "step", step, "error", err)
		}
	})
}
