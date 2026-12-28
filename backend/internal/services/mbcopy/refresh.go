// Package mbcopy keeps one local copy of the MusicBrainz database export: it
// downloads the newest full export, checks it, unpacks the tables package
// mbdump names, and publishes them as one directory.
//
// The state folder holds the newest good copy in a directory named for its
// export. It gets that name by a rename, after everything in it was checked,
// so whoever finds it finds all of it. The copy before it is deleted only
// after that, and the archive too.
package mbcopy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"psychic-homily-backend/internal/services/mbdump"
)

const (
	gb = 1_000_000_000

	// RefreshAfter is the age at which the newest good copy is replaced.
	RefreshAfter = 14 * 24 * time.Hour

	// startFree is the free disk space a run needs. The archive's size can be
	// asked for before the download, but not the size of the unpacked tables,
	// so this is a fixed figure: a trial in December 2026 needed 7.9 GB for the
	// archive and 7.7 GB for the tables, beside the copy already there.
	startFree = 35 * gb
	// spareFree is what a run leaves free at any moment.
	spareFree = 2 * gb

	// longestRun ends a run that a slow server would keep going for ever.
	longestRun = 12 * time.Hour
)

// Refresher brings the copy up to date.
type Refresher struct {
	dir    string
	server *server
	now    func() time.Time
	// free returns the free bytes of the disk that holds the path.
	free func(path string) (uint64, error)
	say  func(format string, args ...any)
}

// New returns a Refresher for the state folder dir that tells say what it does.
func New(dir string, say func(format string, args ...any)) *Refresher {
	return &Refresher{
		dir: dir, server: newServer(exportsURL, 10, time.Minute, 2*time.Minute),
		now: time.Now, free: freeSpace, say: say,
	}
}

// DefaultDir is the state folder a scheduled run uses.
func DefaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Application Support", "psychic-homily-musicbrainz-copy"), nil
}

func freeSpace(path string) (uint64, error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return 0, err
	}
	return fs.Bavail * uint64(fs.Bsize), nil
}

// Newest returns the directory and the export of the newest good copy that this
// program can read, and empty names when there is none.
func (r *Refresher) Newest() (dir, export string, err error) {
	s, err := openState(r.dir)
	if err != nil {
		return "", "", err
	}
	defer s.close()
	copies, err := s.copies()
	if err != nil || len(copies) == 0 || copies[0].Reader != readerVersion() {
		return "", "", err
	}
	return filepath.Join(s.path, copies[0].Export), copies[0].Export, nil
}

// Refresh fetches and publishes the newest export, unless the newest good copy
// is younger than RefreshAfter and force is not set. force also looks again at
// an export that was refused before. A run that fails or is stopped keeps the
// copy there is, and what it downloaded, for the next run. It returns
// ErrRunning when another run is going.
func (r *Refresher) Refresh(ctx context.Context, force bool) error {
	ctx, cancel := context.WithTimeout(ctx, longestRun)
	defer cancel()
	s, err := openState(r.dir)
	if err != nil {
		return err
	}
	defer s.close()
	release, err := s.lock()
	if err != nil {
		return err
	}
	defer release()

	st, err := s.readStatus()
	if err != nil {
		// It only saves work and tells of the last run, so a run can do without.
		r.say("could not read what the last run left, going on without it: %v", err)
	}
	if st.LastRun != nil && st.LastRun.Error != "" {
		r.say("the last run that had work to do, %s, failed: %s", st.LastRun.Started.Format(time.RFC3339), st.LastRun.Error)
	}
	if err := r.cleanUp(s); err != nil {
		return err
	}
	copies, err := s.copies()
	if err != nil {
		return err
	}
	if len(copies) > 0 && !force && !due(copies[0], r.now()) {
		r.say("the copy of export %s, published %s, is new enough", copies[0].Export, copies[0].Published.Format(time.RFC3339))
		return nil
	}

	run := &lastRun{Started: r.now().UTC()}
	if force {
		// Someone asks for another look.
		st.Rejected = nil
	}
	err = r.replace(ctx, s, &st, run, copies)
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		err = fmt.Errorf("the run was stopped: %w", err)
	} else if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("the run was ended after %s: %w", longestRun, err)
	}
	if err != nil {
		run.Error = err.Error()
	}
	st.LastRun = run
	return errors.Join(err, s.writeStatus(st))
}

// due says whether the newest good copy is to be replaced: it is old enough,
// its date lies ahead (the clock was wrong), or it was made for other tables.
func due(newest Copy, now time.Time) bool {
	age := now.Sub(newest.Published)
	return age >= RefreshAfter || age < 0 || newest.Reader != readerVersion()
}

// outdated is the retention rule: only the newest good copy stays. copies has
// the newest first.
func outdated(copies []Copy) []Copy {
	if len(copies) == 0 {
		return nil
	}
	return copies[1:]
}

// cleanUp finishes what a run that was killed could not: it deletes half-made
// directories, copies that a newer one replaced, and archives that were
// published or passed over. It names every directory without the job's marker
// and leaves it, even an empty one that a run was killed over.
func (r *Refresher) cleanUp(s *state) error {
	copies, err := s.copies()
	if err != nil {
		return err
	}
	names, err := s.directories()
	if err != nil {
		return err
	}
	for _, name := range names {
		archiveOf, isDownload := strings.CutPrefix(name, downloadPrefix)
		done := isDownload && len(copies) > 0 && archiveOf <= copies[0].Export
		if _, err := s.owned(name); err != nil {
			r.say("%v", err)
		} else if halfMade(name) || done {
			r.remove(s, name)
		}
	}
	for _, old := range outdated(copies) {
		r.remove(s, old.Export)
	}
	return nil
}

// remove deletes a directory of the job. One that cannot be deleted is named
// and left: it takes space, but does no harm to the copy.
func (r *Refresher) remove(s *state, name string) {
	if err := s.remove(name); err != nil {
		r.say("could not delete a directory: %v", err)
	}
}

// replace does the work of a run that is due.
func (r *Refresher) replace(ctx context.Context, s *state, st *status, run *lastRun, copies []Copy) error {
	if st.Rejected.covers("") {
		return fmt.Errorf("nothing was downloaded: %s", st.Rejected.Reason)
	}
	export, err := r.server.newestExport(ctx, r.now())
	if err != nil {
		return err
	}
	run.Export = export
	if len(copies) > 0 {
		switch newest := copies[0]; {
		case newest.Export > export:
			return fmt.Errorf("the server's newest export, %s, is older than the copy, %s", export, newest.Export)
		case newest.Export == export && newest.Reader != readerVersion():
			// Exports come twice a week, which is soon enough.
			return fmt.Errorf("the copy of export %s was made for another list of tables or another schema; the next export will replace it", export)
		case newest.Export == export:
			r.say("export %s is still the newest, and the copy is of it", export)
			return nil
		}
	}
	// Looked at now, not after hours of work.
	if err := s.vacant(export); err != nil {
		return err
	}
	if st.Rejected.covers(export) {
		refused := fmt.Errorf("export %s is still the newest and was refused before: %s", export, st.Rejected.Reason)
		if st.Rejected.Checksum == "" {
			return refused
		}
		// The first mismatch can come from damage on this side, or from an
		// export replaced during the download. A corrected checksum list is
		// worth another download too.
		if sum, err := r.server.checksum(ctx, export); err != nil {
			return err
		} else if sum == st.Rejected.Checksum && st.Rejected.Times >= 2 {
			return refused
		}
	}

	download := downloadPrefix + export
	names, err := s.directories()
	if err != nil {
		return err
	}
	for _, name := range names {
		if strings.HasPrefix(name, downloadPrefix) && name != download {
			r.remove(s, name)
		}
	}
	err = r.fetch(ctx, s, export, download)
	if err == nil {
		err = r.publish(ctx, s, export, download)
	}
	var bad unusable
	if errors.As(err, &bad) {
		// Remembered, so that a daily run does not download 8 GB for the same
		// answer.
		times := 1
		if st.Rejected.covers(export) && st.Rejected.Checksum == bad.checksum {
			times += st.Rejected.Times
		}
		st.Rejected = &rejection{
			Export: export, EveryExport: bad.everyExport, Checksum: bad.checksum, Times: times,
			Reader: readerVersion(), Reason: bad.reason,
		}
		r.remove(s, download)
	}
	if err != nil {
		return err
	}
	st.Rejected = nil
	r.say("published the copy of export %s in %s", export, filepath.Join(s.path, export))
	// The deletes below must not reach the disk before the new name does. The
	// next run's clean-up makes up for them.
	if err := s.sync("."); err != nil {
		return fmt.Errorf("the new copy is published, but the older one was kept: %w", err)
	}
	r.remove(s, download)
	for _, old := range copies {
		r.remove(s, old.Export)
	}
	return nil
}

// fetch leaves the whole, checked archive of the export in the directory
// download.
func (r *Refresher) fetch(ctx context.Context, s *state, export, download string) error {
	if _, err := s.root.Lstat(download); errors.Is(err, os.ErrNotExist) {
		if err := s.makeDir(download); err != nil {
			return err
		}
	}
	if _, err := s.owned(download); err != nil {
		return err
	}
	dir, err := s.root.OpenRoot(download)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()

	// What an earlier run downloaded is already off the free space.
	need := int64(startFree)
	if info, err := dir.Lstat(partialName); err == nil {
		need -= info.Size()
	}
	if err := r.room(s, max(need, 0)); err != nil {
		return err
	}
	// Nothing is downloaded that could not be checked.
	if _, err := r.server.checksum(ctx, export); err != nil {
		return err
	}
	r.say("downloading export %s", export)
	if err := r.server.archive(ctx, dir, export, r.spare(s)); err != nil {
		return fmt.Errorf("the archive of export %s: %w", export, err)
	}
	r.say("checking the archive")
	// Read again, because the export can be replaced during the download.
	want, err := r.server.checksum(ctx, export)
	if err != nil {
		return err
	}
	got, err := sha256Of(ctx, dir, partialName)
	if err != nil {
		return err
	}
	if got != want {
		return unusable{checksum: want, reason: fmt.Sprintf(
			"the archive of export %s does not match its published checksum; nothing was unpacked and it was deleted", export)}
	}
	return nil
}

// publish unpacks the archive into a staging directory, checks it, and gives
// it the export's name. On any failure the staging directory is deleted.
func (r *Refresher) publish(ctx context.Context, s *state, export, download string) (err error) {
	staging := uniqueName(stagingPrefix)
	if err := s.makeDir(staging); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			r.remove(s, staging)
		}
	}()
	from, err := s.root.OpenRoot(download)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()
	to, err := s.root.OpenRoot(staging)
	if err != nil {
		return err
	}
	defer func() { _ = to.Close() }()

	r.say("unpacking %d tables", len(mbdump.Tables()))
	if err := unpack(ctx, from, to, r.spare(s)); err != nil {
		return err
	}
	if err := verify(filepath.Join(s.path, staging)); err != nil {
		return err
	}
	if err := s.sync(filepath.Join(staging, "mbdump")); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.mark(staging, marker{Job: markerJob, Published: r.now().UTC(), Reader: readerVersion()}); err != nil {
		return err
	}
	return s.rename(staging, export)
}

// spare returns a check that writing need more bytes leaves spareFree.
func (r *Refresher) spare(s *state) func(need int64) error {
	return func(need int64) error { return r.room(s, need+spareFree) }
}

func (r *Refresher) room(s *state, need int64) error {
	free, err := r.free(s.path)
	if err != nil {
		return fmt.Errorf("read the free disk space: %w", err)
	}
	if free < uint64(need) {
		return fmt.Errorf("low disk: %.1f GB free, %.1f GB needed", float64(free)/gb, float64(need)/gb)
	}
	return nil
}

// rejection is an export that this version of the program cannot use.
type rejection struct {
	Export      string `json:"export"`
	EveryExport bool   `json:"every_export,omitempty"`
	// Checksum is the published one that the archive did not match, if that
	// was the reason.
	Checksum string `json:"checksum,omitempty"`
	// Times is how many runs in a row found this.
	Times  int    `json:"times"`
	Reader string `json:"reader"`
	Reason string `json:"reason"`
}

// covers says whether an export is known to be of no use to this program. The
// empty name asks about exports not looked at yet.
func (j *rejection) covers(export string) bool {
	return j != nil && j.Reader == readerVersion() && (j.EveryExport || j.Export == export)
}

// readerVersion changes when the schema or the tables this program needs do,
// which makes a refused export worth another look and a copy out of date.
func readerVersion() string {
	sum := sha256.Sum256([]byte(mbdump.SchemaSequence + " " + strings.Join(mbdump.Tables(), " ")))
	return hex.EncodeToString(sum[:8])
}
