package mbjob

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"psychic-homily-backend/internal/services/mbcopy"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

type fakeCopies struct {
	export, next string
	err          error
	// during is called while a refresh runs.
	during func()
}

func (c *fakeCopies) Refresh(context.Context, bool) error {
	if c.next != "" {
		c.export, c.next = c.next, ""
	}
	if c.during != nil {
		c.during()
	}
	return c.err
}

func (c *fakeCopies) Newest() (string, string, error) { return "/state/" + c.export, c.export, nil }

type fakeReports struct {
	out   string
	err   error
	dumps []string
	at    time.Time
}

func (r *fakeReports) Path(export string) string { return filepath.Join(r.out, "report-"+export+".md") }

func (r *fakeReports) Run(_ context.Context, dump, export string, now time.Time) error {
	r.at = now
	r.dumps = append(r.dumps, dump)
	if r.err != nil {
		return r.err
	}
	return os.WriteFile(r.Path(export), nil, 0o600)
}

type jobTest struct {
	*testing.T
	job     *Job
	copies  *fakeCopies
	reports *fakeReports
	notices int
	// noNotice makes a notification fail.
	noNotice error
}

func newJobTest(t *testing.T) *jobTest {
	out := t.TempDir()
	jt := &jobTest{T: t, copies: &fakeCopies{export: "A"}, reports: &fakeReports{out: out}}
	jt.job = &Job{
		out: out, commit: "0123456789ab", copies: jt.copies, reports: jt.reports,
		notify: func(string) error { jt.notices++; return jt.noNotice },
		now:    func() time.Time { return time.Date(2026, 12, 26, 20, 0, 0, 0, time.UTC) },
	}
	return jt
}

// wantRun runs the job and checks its result, its log entry after the commit,
// and how many notifications there were in all.
func (jt *jobTest) wantRun(ok bool, entry string, notices int) {
	jt.Helper()
	before, _ := os.ReadFile(filepath.Join(jt.job.out, logName))
	if got := jt.job.Run(context.Background()); got != ok {
		jt.Errorf("Run = %v, want %v", got, ok)
	}
	after, err := os.ReadFile(filepath.Join(jt.job.out, logName))
	if err != nil {
		jt.Fatal(err)
	}
	want := "2026-12-26T20:00:00Z commit=0123456789ab outcome=" + entry + "\n"
	if got := strings.TrimPrefix(string(after), string(before)); got != want {
		jt.Errorf("the log got %q, want %q", got, want)
	}
	if jt.notices != notices {
		jt.Errorf("%d notifications, want %d", jt.notices, notices)
	}
}

func TestJob_Outcomes(t *testing.T) {
	jt := newJobTest(t)
	jt.wantRun(true, "reported copy=A report=report-A.md", 0)
	jt.wantRun(true, "current copy=A report=report-A.md", 0)
	jt.copies.next = "B"
	jt.wantRun(true, "refreshed copy=B report=report-B.md", 0)
	if got := jt.reports.dumps[len(jt.reports.dumps)-1]; got != "/state/B" {
		t.Errorf("the report was made from %s", got)
	}
}

func TestJob_NotifiesOncePerRowOfFailures(t *testing.T) {
	jt := newJobTest(t)
	jt.job.reports = nil
	down := errors.New("the server is down\nand \x1b[31mout")
	jt.copies.err = down
	jt.wantRun(false, "failed copy=A reason=the server is down\n    | and [31mout", 1)
	jt.wantRun(false, "failed previous=failed copy=A reason=the server is down\n    | and [31mout", 1)
	// A skipped run does not end the row.
	jt.copies.err = mbcopy.ErrRunning
	jt.wantRun(true, "skipped previous=failed", 1)
	jt.copies.err = down
	jt.wantRun(false, "failed previous=failed copy=A reason=the server is down\n    | and [31mout", 1)
	jt.copies.err = nil
	jt.wantRun(true, "current previous=failed copy=A", 1)
	jt.copies.err = errors.New("again")
	jt.wantRun(false, "failed copy=A reason=again", 2)
}

// A notification that could not be posted is owed by the next failure.
func TestJob_NotificationThatFails(t *testing.T) {
	jt := newJobTest(t)
	jt.job.reports, jt.copies.err, jt.noNotice = nil, errors.New("down"), errors.New("no osascript")
	jt.wantRun(false, "failed notice=unposted copy=A reason=down", 1)
	jt.noNotice = nil
	jt.wantRun(false, "failed previous=failed copy=A reason=down", 2)
	jt.wantRun(false, "failed previous=failed copy=A reason=down", 2)
}

// A logout during a run is no failure, and does not silence the next one.
func TestJob_Interrupted(t *testing.T) {
	jt := newJobTest(t)
	ctx, stop := context.WithCancel(context.Background())
	jt.copies.during, jt.copies.err = stop, context.Canceled
	if jt.job.Run(ctx) || jt.notices != 0 || len(jt.reports.dumps) != 0 {
		t.Errorf("%d notifications, %d reports, want an interrupted run", jt.notices, len(jt.reports.dumps))
	}
	raw, err := os.ReadFile(filepath.Join(jt.job.out, logName))
	if err != nil || !strings.Contains(string(raw), "outcome=interrupted copy=A reason=context canceled") {
		t.Errorf("the log holds %q, %v", raw, err)
	}
	jt.copies.during, jt.copies.err, jt.job.reports = nil, errors.New("down"), nil
	jt.wantRun(false, "failed copy=A reason=down", 1)
}

// A refresh takes hours; the report is of the time after it.
func TestJob_ReportSaysWhenItRan(t *testing.T) {
	jt := newJobTest(t)
	now := time.Date(2026, 12, 26, 20, 0, 0, 0, time.UTC)
	jt.job.now = func() time.Time { return now }
	jt.copies.during = func() { now = now.Add(3 * time.Hour) }
	if !jt.job.Run(context.Background()) || jt.reports.at.Hour() != 23 {
		t.Errorf("the report is of %s", jt.reports.at)
	}
}

func TestJob_FailedReportKeepsTheCopy(t *testing.T) {
	jt := newJobTest(t)
	jt.copies.next, jt.reports.err = "B", errors.New("no database")
	jt.wantRun(false, "failed copy=B reason=the copy is good, but its report failed: no database", 1)
	jt.reports.err = nil
	jt.wantRun(true, "reported previous=failed copy=B report=report-B.md", 1)
}

func TestJob_LogThatCannotBeWritten(t *testing.T) {
	jt := newJobTest(t)
	jt.job.reports, jt.job.out = nil, filepath.Join(jt.job.out, "gone")
	if jt.job.Run(context.Background()) || jt.notices != 1 {
		t.Errorf("a run nobody can read about passed, with %d notifications", jt.notices)
	}
}

// Without --reports nothing in the job can start the Railway CLI.
func TestNew_ReportsAreOffUnlessAsked(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, on := range []bool{false, true} {
		j, err := New("/job", "/repo", "/out", "-", on, t.Logf)
		if err != nil {
			t.Fatal(err)
		}
		if (j.reports != nil) != on {
			t.Errorf("asked for reports: %v; has them: %v", on, j.reports != nil)
		}
	}
}
