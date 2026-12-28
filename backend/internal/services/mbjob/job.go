// Package mbjob is the scheduled job around packages mbcopy and mbreports: one
// daily run, its log and notification, and its launchd entry on this Mac.
//
// The log, musicbrainz-copy-job.log, has one line for each run:
//
//	<UTC start> commit=<12 hex, or -> outcome=<outcome> ...
//
// The outcome is current (nothing was due), refreshed (a new copy was
// published), reported (a report was written from the copy that was there),
// skipped (another run was going), interrupted (a logout, a shutdown or a
// reinstall stopped it) or failed. previous=failed follows it when the last run
// that was not skipped or interrupted failed, and notice=unposted when the
// notification of a failure could not be posted; the next failure then posts
// one. A reason goes on in indented lines.
//
// starter.sh, the installed half, writes failed and interrupted lines of the
// same form for what happens before the job runs, or when it ends without a
// line. Only SIGKILL and a power loss leave none. The interface between the two
// is frozen; starter.sh states it.
package mbjob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"psychic-homily-backend/internal/services/mbcopy"
	"psychic-homily-backend/internal/services/mbreports"
)

// logName is spelled out in starter.sh too.
const logName = "musicbrainz-copy-job.log"

var entryLine = regexp.MustCompile(`(?m)^[0-9TZ:-]+ commit=\S+ outcome=(\S+)( previous=failed)?( notice=unposted)?`)

// copier is what the job needs of mbcopy.
type copier interface {
	Refresh(ctx context.Context, force bool) error
	// Newest returns the copy that reports can be made from.
	Newest() (dir, export string, err error)
}

// reporter writes the report of an export unless there is one.
type reporter interface {
	Path(export string) string
	Run(ctx context.Context, dump, export string, now time.Time) error
}

// Job is one run.
type Job struct {
	out    string
	commit string
	copies copier
	// reports is nil when reports are off; then nothing in the job can reach
	// production.
	reports reporter
	notify  func(text string) error
	now     func() time.Time
}

// New returns the job for the folder dir that starter.sh runs in. reports
// turns on the dry runs against production.
func New(dir, repo, out, commit string, reports bool, say func(format string, args ...any)) (*Job, error) {
	state, err := mbcopy.DefaultDir()
	if err != nil {
		return nil, err
	}
	j := &Job{out: out, commit: commit, copies: mbcopy.New(state, say), notify: postNotification, now: time.Now}
	if reports {
		j.reports = mbreports.New(filepath.Join(dir, "source", "backend"), repo, dir, out)
	}
	return j, nil
}

// Run refreshes the copy when it is due, makes the report that is missing, and
// logs one line. A failed report leaves the copy alone and is made by the next
// run. Run returns false when something failed.
func (j *Job) Run(ctx context.Context) bool {
	started := j.now().UTC()
	outcome, detail, err := j.work(ctx)
	switch {
	case err != nil && ctx.Err() != nil:
		outcome = "interrupted"
	case err != nil:
		outcome = "failed"
	}
	previouslyFailed, noticePosted := j.previous()
	line := fmt.Sprintf("%s commit=%s outcome=%s", started.Format(time.RFC3339), j.commit, outcome)
	if previouslyFailed {
		line += " previous=failed"
	}
	// Once for each row of failures: a daily job would otherwise repeat it.
	owed := !previouslyFailed || !noticePosted
	if outcome == "failed" && owed {
		if !j.post() {
			line += " notice=unposted"
		}
		owed = false
	}
	line += detail
	if err != nil {
		line += " reason=" + strings.ReplaceAll(printable(err.Error()), "\n", "\n    | ")
	}
	if logErr := j.log(line); logErr != nil {
		fmt.Fprintf(os.Stderr, "%s\nthe log could not be written: %v\n", line, logErr)
		if owed && outcome != "interrupted" {
			j.post()
		}
		err = errors.Join(err, logErr)
	}
	return err == nil
}

func (j *Job) post() bool {
	err := j.notify("The job failed. See " + filepath.Join(j.out, logName))
	if err != nil {
		fmt.Fprintf(os.Stderr, "the notification could not be posted: %v\n", err)
	}
	return err == nil
}

func (j *Job) work(ctx context.Context) (outcome, detail string, err error) {
	_, before, err := j.copies.Newest()
	if err != nil {
		return "", "", err
	}
	refreshErr := j.copies.Refresh(ctx, false)
	if errors.Is(refreshErr, mbcopy.ErrRunning) {
		return "skipped", "", nil
	}
	dir, export, err := j.copies.Newest()
	if err != nil {
		return "", "", errors.Join(refreshErr, err)
	}
	outcome = "current"
	if export != before {
		outcome = "refreshed"
	}
	if export == "" {
		return outcome, "", refreshErr
	}
	detail = " copy=" + export
	if j.reports == nil || ctx.Err() != nil {
		return outcome, detail, refreshErr
	}
	path := j.reports.Path(export)
	_, statErr := os.Lstat(path)
	if err := j.reports.Run(ctx, dir, export, j.now()); err != nil {
		return outcome, detail, errors.Join(refreshErr, fmt.Errorf("the copy is good, but its report failed: %w", err))
	}
	if statErr != nil && outcome == "current" {
		outcome = "reported"
	}
	return outcome, detail + " report=" + filepath.Base(path), refreshErr
}

// previous looks at the last run that was not skipped or interrupted.
func (j *Job) previous() (failed, noticePosted bool) {
	raw, err := os.ReadFile(filepath.Join(j.out, logName))
	if err != nil {
		return false, false
	}
	for _, entry := range entryLine.FindAllStringSubmatch(string(raw), -1) {
		if entry[1] != "skipped" && entry[1] != "interrupted" {
			failed, noticePosted = entry[1] == "failed", entry[3] == ""
		}
	}
	return failed, noticePosted
}

func (j *Job) log(line string) error {
	f, err := os.OpenFile(filepath.Join(j.out, logName), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line + "\n")
	return errors.Join(err, f.Close())
}

// printable drops control characters, which could disguise a line of the log.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' {
			return -1
		}
		return r
	}, text)
}

// postNotification passes the text as an argument, never as script.
func postNotification(text string) error {
	return exec.Command("osascript", "-e", "on run argv",
		"-e", `display notification (item 1 of argv) with title "MusicBrainz copy"`, "-e", "end run", text).Run()
}
