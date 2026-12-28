package mbcopy

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

const (
	oldExport = "20261202-002810"
	newExport = "20261216-002810"
)

var start = time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC)

// entry is one member of a made-up archive.
type entry struct {
	name, content string
	link          bool
}

// entries are the members of a good export, in the order the real one has,
// with a table nobody needs.
func entries(schema string) []entry {
	list := []entry{
		{name: "TIMESTAMP", content: "2026-12-16 00:28:11.465666+00\n"},
		{name: "COPYING", content: "words\n"},
		{name: "SCHEMA_SEQUENCE", content: schema + "\n"},
		{name: "mbdump/not_needed", content: "1\n"},
	}
	for _, table := range mbdump.Tables() {
		list = append(list, entry{name: "mbdump/" + table, content: "1\t" + table + "\n"})
	}
	return list
}

// pack makes a .tar.bz2 with the system's bzip2; Go can only read the format.
func pack(t *testing.T, list []entry) []byte {
	t.Helper()
	var plain, packed bytes.Buffer
	w := tar.NewWriter(&plain)
	for _, e := range list {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.content)), Typeflag: tar.TypeReg}
		if e.link {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, "/etc/passwd", 0
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if !e.link {
			if _, err := io.WriteString(w, e.content); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bzip2", "-c")
	cmd.Stdin, cmd.Stdout = &plain, &packed
	if err := cmd.Run(); err != nil {
		t.Fatalf("bzip2: %v", err)
	}
	return packed.Bytes()
}

// world is a download server on this machine and a state folder.
type world struct {
	t        *testing.T
	dir      string
	now      time.Time
	free     uint64
	archives map[string][]byte
	sums     map[string]string

	// answer, when set, answers a request for an archive itself unless it
	// returns false.
	answer func(w http.ResponseWriter, r *http.Request, archive []byte) bool
	// onSay is called with everything the run says.
	onSay func(string)

	mu       sync.Mutex
	requests []string
	said     strings.Builder
	url      string
}

func newWorld(t *testing.T) *world {
	w := &world{
		t: t, dir: filepath.Join(t.TempDir(), "state"), now: start, free: 100 * gb,
		archives: map[string][]byte{}, sums: map[string]string{},
	}
	w.add(oldExport, entries("31"))
	w.add(newExport, entries("31"))
	srv := httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(srv.Close)
	w.url = srv.URL
	return w
}

func (w *world) add(export string, list []entry) {
	w.t.Helper()
	w.archives[export] = pack(w.t, list)
	w.sums[export] = sumOf(w.archives[export])
}

func sumOf(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (w *world) serve(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	w.requests = append(w.requests, r.URL.Path+" "+r.Header.Get("Range"))
	w.mu.Unlock()
	if agent := r.UserAgent(); agent != clientName {
		w.t.Errorf("the request names itself %q", agent)
	}
	for name := range r.Header {
		if !slices.Contains([]string{"User-Agent", "Accept-Encoding", "Range"}, name) {
			w.t.Errorf("the request sends %s", name)
		}
	}
	if r.URL.Path == "/" {
		for export := range w.archives {
			_, _ = fmt.Fprintf(rw, "<a href=\"%s/\">%s/</a>\n", export, export)
		}
		return
	}
	export, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	archive, ok := w.archives[export]
	switch {
	case !ok:
		http.NotFound(rw, r)
	case file == "SHA256SUMS":
		if w.sums[export] == "" {
			http.NotFound(rw, r)
			return
		}
		_, _ = fmt.Fprintf(rw, "%s *mbdump-derived.tar.bz2\n%s *mbdump.tar.bz2\n", strings.Repeat("0", 64), w.sums[export])
	case w.answer != nil && w.answer(rw, r, archive):
	default:
		rw.Header().Set("ETag", `"`+sumOf(archive)[:8]+`"`)
		http.ServeContent(rw, r, "", time.Time{}, bytes.NewReader(archive))
	}
}

func (w *world) refresher() *Refresher {
	return &Refresher{
		dir: w.dir, server: newServer(w.url, 3, 0, 5*time.Second),
		now:  func() time.Time { return w.now },
		free: func(string) (uint64, error) { return w.free, nil },
		say: func(format string, args ...any) {
			line := fmt.Sprintf(format, args...)
			w.mu.Lock()
			w.said.WriteString(line + "\n")
			w.mu.Unlock()
			if w.onSay != nil {
				w.onSay(line)
			}
		},
	}
}

func (w *world) run() error { return w.refresher().Refresh(context.Background(), false) }

func (w *world) mustRun() {
	w.t.Helper()
	if err := w.run(); err != nil {
		w.t.Fatal(err)
	}
}

// wantFailure runs and checks why it failed.
func (w *world) wantFailure(reason string) {
	w.t.Helper()
	if err := w.run(); err == nil || !strings.Contains(err.Error(), reason) {
		w.t.Fatalf("err = %v, want it to say %q", err, reason)
	}
}

// wantDirs checks which directories the state folder holds; a name that ends
// in - stands for a prefix.
func (w *world) wantDirs(want ...string) {
	w.t.Helper()
	found, err := os.ReadDir(w.dir)
	if err != nil {
		w.t.Fatal(err)
	}
	var names []string
	for _, e := range found {
		if !slices.Contains([]string{lockName, statusName, markerName}, e.Name()) {
			names = append(names, e.Name())
		}
	}
	if !slices.Equal(names, want) {
		w.t.Fatalf("the state folder holds %v, want %v", names, want)
	}
}

func (w *world) wantCopy(export string) {
	w.t.Helper()
	dump, err := mbdump.Open(filepath.Join(w.dir, export))
	if err != nil {
		w.t.Fatal(err)
	}
	if err := dump.CheckComplete(); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) archiveRequests() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var got []string
	for _, r := range w.requests {
		if strings.Contains(r, "/"+archiveName+" ") {
			got = append(got, r)
		}
	}
	return got
}

func TestRefresh_PublishesTheNewestExportOnly(t *testing.T) {
	w := newWorld(t)
	w.mustRun()
	w.wantDirs(newExport)
	w.wantCopy(newExport)
	if _, err := os.Stat(filepath.Join(w.dir, newExport, "mbdump", "not_needed")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a table nobody needs was unpacked: %v", err)
	}
	if got := w.archiveRequests(); !slices.Equal(got, []string{"/" + newExport + "/" + archiveName + " "}) {
		t.Errorf("archive requests: %v", got)
	}
}

func TestRefresh_IsDueAfterFourteenDays(t *testing.T) {
	w := newWorld(t)
	delete(w.archives, newExport)
	w.mustRun()
	w.add(newExport, entries("31"))

	w.now = start.Add(13 * 24 * time.Hour)
	asked := len(w.requests)
	w.mustRun()
	if len(w.requests) != asked {
		t.Fatal("a run asked the server for something after 13 days")
	}
	w.wantDirs(oldExport)

	w.now = start.Add(14 * 24 * time.Hour)
	w.mustRun()
	w.wantDirs(newExport)
}

func TestDue(t *testing.T) {
	fresh := Copy{Published: start, Reader: readerVersion()}
	for name, tc := range map[string]struct {
		copy Copy
		now  time.Time
		want bool
	}{
		"just under 14 days": {fresh, start.Add(RefreshAfter - time.Second), false},
		"14 days":            {fresh, start.Add(RefreshAfter), true},
		"published ahead":    {fresh, start.Add(-time.Second), true},
		"other tables":       {Copy{Published: start, Reader: "other"}, start, true},
	} {
		if got := due(tc.copy, tc.now); got != tc.want {
			t.Errorf("%s: due = %v", name, got)
		}
	}
}

// A longer table list asks for a new copy at once, and says so until there is
// an export to make it from.
func TestRefresh_CopyMadeForOtherTables(t *testing.T) {
	w := newWorld(t)
	wantNewest := func(want string) {
		t.Helper()
		if dir, export, err := w.refresher().Newest(); err != nil || export != want || want != "" && filepath.Base(dir) != want {
			t.Errorf("Newest = %q, %q, %v, want %q", dir, export, err, want)
		}
	}
	wantNewest("")
	w.mustRun()
	wantNewest(newExport)
	s := openTestState(t, w.dir)
	if err := s.mark(newExport, marker{Job: markerJob, Published: start, Reader: "other"}); err != nil {
		t.Fatal(err)
	}
	wantNewest("")
	w.wantFailure("was made for another list of tables")
	w.wantDirs(newExport)
	w.add("20261219-002810", entries("31"))
	w.mustRun()
	w.wantDirs("20261219-002810")
}

func TestRefresh_ExportNamesThatAreNoPastTime(t *testing.T) {
	w := newWorld(t)
	w.add("20991231-000000", entries("31"))
	w.add("99999999-999999", entries("31"))
	w.mustRun()
	w.wantDirs(newExport)
}

func TestRefresh_ServerWentBack(t *testing.T) {
	w := newWorld(t)
	w.mustRun()
	delete(w.archives, newExport)
	w.now = start.Add(15 * 24 * time.Hour)
	w.wantFailure("is older than the copy")
	w.wantDirs(newExport)
}

// Found before the download, not after it.
func TestRefresh_SomethingHasTheExportsName(t *testing.T) {
	w := newWorld(t)
	openTestState(t, w.dir)
	writeTestFile(t, filepath.Join(w.dir, newExport, "precious"), "x")
	w.wantFailure("is in the way")
	mustExist(t, filepath.Join(w.dir, newExport, "precious"))
	if got := w.archiveRequests(); len(got) != 0 {
		t.Errorf("it downloaded: %v", got)
	}
}

func TestRefresh_ForceDoesNotWait(t *testing.T) {
	w := newWorld(t)
	delete(w.archives, newExport)
	w.mustRun()
	w.add(newExport, entries("31"))
	if err := w.refresher().Refresh(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	w.wantDirs(newExport)
}

func TestRefresh_NoNewerExport(t *testing.T) {
	w := newWorld(t)
	w.mustRun()
	w.now = start.Add(20 * 24 * time.Hour)
	w.mustRun()
	w.wantDirs(newExport)
	if got := w.archiveRequests(); len(got) != 1 {
		t.Fatalf("the same export was downloaded again: %v", got)
	}
}

// The old copy goes only once the new one has its name.
func TestRefresh_KeepsTheOldCopyUntilTheNewOneIsPublished(t *testing.T) {
	w := newWorld(t)
	delete(w.archives, newExport)
	w.mustRun()
	w.add(newExport, entries("31"))
	w.now = start.Add(15 * 24 * time.Hour)
	seen := false
	w.onSay = func(line string) {
		if strings.HasPrefix(line, "published") {
			seen = true
			w.wantCopy(oldExport)
			w.wantCopy(newExport)
		}
	}
	w.mustRun()
	if !seen {
		t.Fatal("the run did not say that it published")
	}
	w.wantDirs(newExport)
}

// cutAfter answers with the first n bytes asked for, and then the connection
// breaks.
func cutAfter(n int, times *int) func(http.ResponseWriter, *http.Request, []byte) bool {
	return func(rw http.ResponseWriter, r *http.Request, archive []byte) bool {
		if *times == 0 {
			return false
		}
		*times--
		from := 0
		if span := r.Header.Get("Range"); span != "" {
			_, _ = fmt.Sscanf(span, "bytes=%d-", &from)
			rw.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(archive)-1, len(archive)))
		}
		rw.Header().Set("ETag", `"`+sumOf(archive)[:8]+`"`)
		rw.Header().Set("Content-Length", fmt.Sprint(len(archive)-from))
		if from > 0 {
			rw.WriteHeader(http.StatusPartialContent)
		}
		_, _ = rw.Write(archive[from:min(from+n, len(archive))])
		return true
	}
}

func TestDownload_GoesOnWhereItBroke(t *testing.T) {
	w := newWorld(t)
	// More breaks than tries: each brings something, so none counts as stuck.
	times := 5
	w.answer = cutAfter(50, &times)
	w.mustRun()
	w.wantCopy(newExport)
	path := "/" + newExport + "/" + archiveName + " "
	want := []string{path, path + "bytes=50-", path + "bytes=100-", path + "bytes=150-", path + "bytes=200-", path + "bytes=250-"}
	if got := w.archiveRequests(); !slices.Equal(got, want) {
		t.Fatalf("requests %v, want %v", got, want)
	}
}

func TestDownload_NextRunGoesOn(t *testing.T) {
	w := newWorld(t)
	times, first := 1, true
	cut := cutAfter(50, &times)
	w.answer = func(rw http.ResponseWriter, r *http.Request, archive []byte) bool {
		if first && !cut(rw, r, archive) {
			http.Error(rw, "busy", http.StatusServiceUnavailable)
			return true
		}
		return first
	}
	w.wantFailure("gave up after 3 tries in a row without progress")
	w.wantDirs(downloadPrefix + newExport)
	first = false
	w.requests = nil
	w.mustRun()
	if got := w.archiveRequests(); len(got) != 1 || !strings.HasSuffix(got[0], " bytes=50-") {
		t.Fatalf("the next run asked for %v", got)
	}
	w.wantDirs(newExport)
	if !strings.Contains(w.said.String(), "the last run that had work to do, 2026-12-26T11:00:00Z, failed: the archive of export "+newExport) {
		t.Errorf("the next run does not say that the last one failed: %s", w.said.String())
	}
}

func TestDownload_ServerIgnoresRange(t *testing.T) {
	w := newWorld(t)
	times := 1
	cut := cutAfter(50, &times)
	w.answer = func(rw http.ResponseWriter, r *http.Request, archive []byte) bool {
		if cut(rw, r, archive) {
			return true
		}
		r.Header.Del("Range")
		return false
	}
	w.mustRun()
	w.wantCopy(newExport)
}

func TestDownload_ExportReplacedOnTheServer(t *testing.T) {
	for name, replacement := range map[string][]entry{
		"another size": append(entries("31"), entry{name: "mbdump/more", content: strings.Repeat("more ", 200)}),
		"another tag":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			times := 1
			cut := cutAfter(50, &times)
			w.answer = func(rw http.ResponseWriter, r *http.Request, archive []byte) bool {
				if !cut(rw, r, archive) {
					return false
				}
				if replacement != nil {
					w.add(newExport, replacement)
				} else {
					// The same size, other content.
					other := bytes.Clone(archive)
					other[40]++
					w.archives[newExport], w.sums[newExport] = other, sumOf(other)
				}
				return true
			}
			err := w.run()
			if replacement != nil && err != nil {
				t.Fatal(err)
			}
			// The changed byte spoils the archive, but it is the published one
			// from its start, so the checksum holds.
			if replacement == nil && (err == nil || !strings.Contains(err.Error(), "read the archive")) {
				t.Fatalf("err = %v, want the replaced archive to pass its checksum", err)
			}
			got := w.archiveRequests()
			if len(got) != 3 || !strings.HasSuffix(got[1], " bytes=50-") || !strings.HasSuffix(got[2], " ") {
				t.Fatalf("requests: %v, want it started again", got)
			}
		})
	}
}

func TestDownload_RefusedOutright(t *testing.T) {
	w := newWorld(t)
	w.answer = func(rw http.ResponseWriter, r *http.Request, _ []byte) bool {
		http.Error(rw, "no", http.StatusForbidden)
		return true
	}
	w.wantFailure("403 Forbidden")
	if got := w.archiveRequests(); len(got) != 1 {
		t.Fatalf("a refusal was asked for again: %v", got)
	}
}

// A server may answer a range with less than was asked for, and end cleanly.
func TestDownload_ShortRanges(t *testing.T) {
	w := newWorld(t)
	times := 1
	cut := cutAfter(50, &times)
	w.answer = func(rw http.ResponseWriter, r *http.Request, archive []byte) bool {
		if cut(rw, r, archive) {
			return true
		}
		from := 0
		_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
		to := min(from+400, len(archive))
		rw.Header().Set("ETag", `"`+sumOf(archive)[:8]+`"`)
		rw.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to-1, len(archive)))
		rw.Header().Set("Content-Length", fmt.Sprint(to-from))
		rw.WriteHeader(http.StatusPartialContent)
		_, _ = rw.Write(archive[from:to])
		return true
	}
	w.mustRun()
	w.wantCopy(newExport)
}

// A server that never answers is not reported as a run that someone stopped.
func TestDownload_ServerStaysSilent(t *testing.T) {
	w := newWorld(t)
	w.answer = func(_ http.ResponseWriter, r *http.Request, _ []byte) bool {
		<-r.Context().Done()
		return true
	}
	r := w.refresher()
	r.server.stall = 50 * time.Millisecond
	err := r.Refresh(context.Background(), false)
	if err == nil || errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "stopped") ||
		!strings.Contains(err.Error(), "the server sent nothing for 50ms") {
		t.Fatalf("err = %v", err)
	}
}

func TestDownload_SilentConnectionIsDropped(t *testing.T) {
	for name, sent := range map[string]int{"before the first byte": 0, "in the middle": 10} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			hung := make(chan struct{})
			t.Cleanup(func() { close(hung) })
			first := true
			w.answer = func(rw http.ResponseWriter, r *http.Request, archive []byte) bool {
				if !first {
					return false
				}
				first = false
				if sent > 0 {
					rw.Header().Set("Content-Length", fmt.Sprint(len(archive)))
					_, _ = rw.Write(archive[:sent])
					rw.(http.Flusher).Flush()
				}
				select {
				case <-hung:
				case <-r.Context().Done():
				}
				return true
			}
			r := w.refresher()
			r.server.stall = 100 * time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := r.Refresh(ctx, false); err != nil {
				t.Fatal(err)
			}
			w.wantCopy(newExport)
		})
	}
}

// A server that never resumes and always breaks at the same place sends bytes
// each time, but none of them is new.
func TestDownload_StartingAgainIsNoProgress(t *testing.T) {
	w := newWorld(t)
	w.answer = func(rw http.ResponseWriter, r *http.Request, archive []byte) bool {
		r.Header.Del("Range")
		times := 1
		return cutAfter(50, &times)(rw, r, archive)
	}
	w.wantFailure("gave up after 3 tries in a row without progress")
	if got := w.archiveRequests(); len(got) > 4 {
		t.Fatalf("%d requests", len(got))
	}
}

func TestDiskWriter_LooksAtTheDiskAgain(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "archive"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	full := errors.New("low disk")
	w := &diskWriter{f: f, room: func(int64) error { return full }}
	if _, err := w.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	w.unlooked = roomEvery - 1
	if n, err := w.Write([]byte("x")); n != 0 || !errors.Is(err, full) {
		t.Fatalf("wrote %d bytes, err = %v", n, err)
	}
}

func TestRefresh_ChecksumStops(t *testing.T) {
	t.Run("mismatch", func(t *testing.T) {
		w := newWorld(t)
		good := w.sums[newExport]
		w.sums[newExport] = strings.Repeat("a", 64)
		w.wantFailure("does not match its published checksum")
		w.wantDirs()
		if strings.Contains(w.said.String(), "unpacking") {
			t.Error("it was unpacked")
		}
		// The second run may find it was damage on this side; the ones after
		// that do not download it again for the same answer.
		w.wantFailure("does not match its published checksum")
		w.wantFailure("was refused before")
		if got := w.archiveRequests(); len(got) != 2 {
			t.Errorf("requests: %v, want two downloads", got)
		}
		w.sums[newExport] = good
		w.mustRun()
		w.wantCopy(newExport)
	})
	t.Run("mismatch, then forced", func(t *testing.T) {
		w := newWorld(t)
		w.sums[newExport] = strings.Repeat("a", 64)
		w.wantFailure("does not match its published checksum")
		w.wantFailure("does not match its published checksum")
		err := w.refresher().Refresh(context.Background(), true)
		if err == nil || len(w.archiveRequests()) != 3 {
			t.Errorf("err = %v, requests %v, want another download", err, w.archiveRequests())
		}
	})
	t.Run("damaged on this side", func(t *testing.T) {
		w := newWorld(t)
		w.free = startFree
		w.onSay = func(line string) {
			if strings.HasPrefix(line, "unpacking") {
				w.free = 0
			}
		}
		w.wantFailure("low disk")
		partial := filepath.Join(w.dir, downloadPrefix+newExport, partialName)
		raw, err := os.ReadFile(partial)
		if err != nil {
			t.Fatal(err)
		}
		raw[100]++
		writeTestFile(t, partial, string(raw))
		w.free, w.onSay = startFree, nil
		w.wantFailure("does not match its published checksum")
		w.mustRun()
		w.wantCopy(newExport)
	})
	t.Run("no list", func(t *testing.T) {
		w := newWorld(t)
		w.sums[newExport] = ""
		w.wantFailure("the checksum list of export " + newExport)
		if got := w.archiveRequests(); len(got) != 0 {
			t.Errorf("an archive was downloaded with nothing to check it by: %v", got)
		}
	})
}

func TestRefresh_AnotherSchemaStopsEveryDownload(t *testing.T) {
	w := newWorld(t)
	w.add(newExport, entries("32"))
	w.wantFailure(`the export has schema "32" and our readers know schema 31 only`)
	w.wantDirs()

	// A daily run must not download 8 GB for the same answer, nor for the
	// next export, which has the new schema too.
	w.add("20261219-002810", entries("32"))
	w.wantFailure("nothing was downloaded: the export has schema")
	if got := w.archiveRequests(); len(got) != 1 {
		t.Fatalf("downloaded again: %v", got)
	}
}

func TestRefresh_MissingOrEmptyTable(t *testing.T) {
	for name, change := range map[string]func(*entry){
		"missing": func(e *entry) { e.name = "mbdump/renamed" },
		"empty":   func(e *entry) { e.content = "" },
		"a link":  func(e *entry) { e.link = true },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			list := entries("31")
			i := slices.IndexFunc(list, func(e entry) bool { return e.name == "mbdump/label" })
			change(&list[i])
			w.add(newExport, list)
			w.wantFailure("lacks these tables, or has them empty: label")
			w.wantDirs()
			w.wantFailure("is still the newest and was refused before")
			if got := w.archiveRequests(); len(got) != 1 {
				t.Fatalf("downloaded again: %v", got)
			}
			// The next export is looked at.
			w.add("20261219-002810", entries("31"))
			w.mustRun()
			w.wantDirs("20261219-002810")
		})
	}
}

func TestRefresh_ArchiveCutOffAtTheSource(t *testing.T) {
	w := newWorld(t)
	w.archives[newExport] = w.archives[newExport][:300]
	w.sums[newExport] = sumOf(w.archives[newExport])
	w.wantFailure("read the archive")
	w.wantDirs(downloadPrefix + newExport)
}

func TestRefresh_LowDisk(t *testing.T) {
	t.Run("at the start", func(t *testing.T) {
		w := newWorld(t)
		w.free = startFree - 1
		w.wantFailure("low disk: 35.0 GB free, 35.0 GB needed")
		if got := w.archiveRequests(); len(got) != 0 {
			t.Errorf("it downloaded: %v", got)
		}
		w.free = startFree
		w.mustRun()
	})
	t.Run("what is downloaded counts", func(t *testing.T) {
		w := newWorld(t)
		s := openTestState(t, w.dir)
		if err := s.makeDir(downloadPrefix + newExport); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(w.dir, downloadPrefix+newExport, partialName), strings.Repeat("x", 100))
		w.free = startFree - 101
		w.wantFailure("low disk")
		w.free = startFree - 100
		w.mustRun()
	})
	t.Run("once the size is known", func(t *testing.T) {
		w := newWorld(t)
		w.onSay = func(line string) {
			if strings.HasPrefix(line, "downloading") {
				w.free = spareFree
			}
		}
		w.wantFailure("low disk: 2.0 GB free")
		if got := w.archiveRequests(); len(got) != 1 {
			t.Errorf("asked again with a full disk: %v", got)
		}
		if strings.Contains(w.said.String(), "checking") {
			t.Error("it downloaded the archive onto a full disk")
		}
	})
	t.Run("while unpacking", func(t *testing.T) {
		w := newWorld(t)
		w.onSay = func(line string) {
			if strings.HasPrefix(line, "unpacking") {
				w.free = spareFree
			}
		}
		w.wantFailure("low disk: 2.0 GB free")
		w.wantDirs(downloadPrefix + newExport)
	})
}

// A run stopped at any stage keeps the old copy, leaves nothing half-used, and
// is finished by the next run.
func TestRefresh_InterruptedAtEachStage(t *testing.T) {
	stages := map[string]func(w *world, stop func()){
		"in the download": func(w *world, stop func()) {
			w.answer = func(rw http.ResponseWriter, r *http.Request, archive []byte) bool {
				rw.Header().Set("Content-Length", fmt.Sprint(len(archive)))
				_, _ = rw.Write(archive[:50])
				rw.(http.Flusher).Flush()
				stop()
				<-r.Context().Done()
				return true
			}
		},
	}
	for _, said := range []string{"downloading", "checking", "unpacking"} {
		stages["when it says "+said] = func(w *world, stop func()) {
			w.onSay = func(line string) {
				if strings.HasPrefix(line, said) {
					stop()
				}
			}
		}
	}
	for name, arrange := range stages {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			delete(w.archives, newExport)
			w.mustRun()
			w.add(newExport, entries("31"))
			w.now = start.Add(15 * 24 * time.Hour)

			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			arrange(w, stop)
			if err := w.refresher().Refresh(ctx, false); !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want it stopped", err)
			}
			w.wantDirs(oldExport, downloadPrefix+newExport)
			w.wantCopy(oldExport)

			w.answer, w.onSay = nil, nil
			w.mustRun()
			w.wantDirs(newExport)
			w.wantCopy(newExport)
		})
	}
}

// What a killed run leaves, its deferred clean-up not having run.
func TestRefresh_CleansUpAfterAKilledRun(t *testing.T) {
	w := newWorld(t)
	delete(w.archives, newExport)
	w.mustRun()
	s := openTestState(t, w.dir)
	for _, name := range []string{"staging-1", "deleting-1", "new-1", downloadPrefix + oldExport} {
		makeTestDir(t, s, name)
	}
	// Killed after publishing, before the older copy and the archive went.
	makeTestDir(t, s, "20261201-002810")
	if err := s.mark("20261201-002810", marker{Job: markerJob, Published: start.Add(-time.Hour), Reader: readerVersion()}); err != nil {
		t.Fatal(err)
	}
	w.mustRun()
	w.wantDirs(oldExport)
}

func TestRefresh_DamagedStatusFile(t *testing.T) {
	w := newWorld(t)
	openTestState(t, w.dir)
	writeTestFile(t, filepath.Join(w.dir, statusName), "")
	w.mustRun()
	w.wantDirs(newExport)
	s := openTestState(t, w.dir)
	if st, err := s.readStatus(); err != nil || st.LastRun == nil {
		t.Errorf("the status file was not mended: %v, %v", st, err)
	}
}

// Only a fault of the export itself may get it refused for good.
func TestVerify_LocalFaultIsNotTheExports(t *testing.T) {
	w := newWorld(t)
	w.mustRun()
	dir := filepath.Join(w.dir, newExport)
	if err := verify(dir); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	for _, sub := range []string{"SCHEMA_SEQUENCE", "mbdump"} {
		path := filepath.Join(dir, sub)
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		err := verify(dir)
		if chmodErr := os.Chmod(path, 0o700); chmodErr != nil {
			t.Fatal(chmodErr)
		}
		var bad unusable
		if err == nil || errors.As(err, &bad) {
			t.Errorf("%s cannot be read: err = %v, want one that does not refuse the export", sub, err)
		}
	}
}

func TestRefresh_TwoRunsAtOnce(t *testing.T) {
	w := newWorld(t)
	checked := false
	w.onSay = func(line string) {
		if strings.HasPrefix(line, "unpacking") {
			checked = true
			if err := newQuiet(w).Refresh(context.Background(), true); !errors.Is(err, ErrRunning) {
				t.Errorf("the second run: %v, want ErrRunning", err)
			}
		}
	}
	w.mustRun()
	if !checked {
		t.Fatal("no second run was tried")
	}
	w.wantDirs(newExport)
}

func newQuiet(w *world) *Refresher {
	r := w.refresher()
	r.say = func(string, ...any) {}
	return r
}

func TestRefresh_DownloadOfAnOlderExportGoes(t *testing.T) {
	w := newWorld(t)
	s := openTestState(t, w.dir)
	makeTestDir(t, s, downloadPrefix+oldExport)
	w.mustRun()
	w.wantDirs(newExport)
}
