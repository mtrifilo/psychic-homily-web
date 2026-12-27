package mbcopy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// exportsURL lists the full exports, one directory each.
	exportsURL = "https://data.metabrainz.org/pub/musicbrainz/data/fullexport"
	// clientName names no person, project or address.
	clientName = "database-export-fetch/1.0"

	archiveName = "mbdump.tar.bz2"
	// The archive keeps this name in the state folder: every run checks it
	// against the server's checksum again before it is used.
	partialName = archiveName + ".partial"
	sourceName  = "source.json"

	maxListingBytes = 1 << 20
)

var (
	exportName  = regexp.MustCompile(`^\d{8}-\d{6}$`)
	exportInURL = regexp.MustCompile(`\b\d{8}-\d{6}/`)
)

// errPermanent marks a failure that trying again now cannot mend.
var errPermanent = errors.New("not tried again")

// server is the download server. Every request carries clientName and nothing
// else about who asks.
type server struct {
	base   string
	client *http.Client
	// tries is how many times in a row a request may fail without bringing a
	// new byte; wait is the pause between them.
	tries int
	wait  time.Duration
	// stall is how long a connection may stay silent.
	stall time.Duration
}

func newServer(base string, tries int, wait, stall time.Duration) *server {
	return &server{base: base, tries: tries, wait: wait, stall: stall, client: &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != via[0].URL.Scheme || len(via) > 5 {
				return errors.New("refused a redirect")
			}
			return nil
		},
	}}
}

// retry calls try until it succeeds, fails for good, or fails tries times in a
// row without progress.
func (s *server) retry(ctx context.Context, try func(ctx context.Context) (progress bool, err error)) error {
	for failures := 0; ; {
		progress, err := try(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errPermanent) {
			return err
		}
		if progress {
			failures = 0
		}
		if failures++; failures >= s.tries {
			return fmt.Errorf("gave up after %d tries in a row without progress: %w", failures, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.wait):
		}
	}
}

// get sends one request and hands the answer to use. A connection that goes
// silent for s.stall is dropped.
func (s *server) get(run context.Context, url string, header map[string]string, use func(*http.Response) error) (err error) {
	ctx, cancel := context.WithCancel(run)
	defer cancel()
	defer func() {
		// Told apart from a run that someone stopped.
		if errors.Is(err, context.Canceled) && run.Err() == nil {
			err = fmt.Errorf("%s: the server sent nothing for %s", url, s.stall)
		}
	}()
	silent := time.AfterFunc(s.stall, cancel)
	defer silent.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", errPermanent, err)
	}
	req.Header.Set("User-Agent", clientName)
	// Without this Go may ask for gzip and hide the length of the answer.
	req.Header.Set("Accept-Encoding", "identity")
	for name, value := range header {
		req.Header.Set(name, value)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	// The server's own words for the code stay out: they could hold anything.
	answer := fmt.Sprintf("%s: the server answered %d %s", url, resp.StatusCode, http.StatusText(resp.StatusCode))
	switch code := resp.StatusCode; {
	case code == http.StatusOK, code == http.StatusPartialContent, code == http.StatusRequestedRangeNotSatisfiable:
	case code == http.StatusRequestTimeout, code == http.StatusTooManyRequests, code >= 500:
		return errors.New(answer)
	default:
		return fmt.Errorf("%s: %w", answer, errPermanent)
	}
	body := resp.Body
	resp.Body = readCloser{readerFunc(func(p []byte) (int, error) {
		n, err := body.Read(p)
		if n > 0 {
			silent.Reset(s.stall)
		}
		return n, err
	}), body}
	return use(resp)
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

type readCloser struct {
	io.Reader
	io.Closer
}

// text fetches a small file.
func (s *server) text(ctx context.Context, url string) (string, error) {
	var text string
	err := s.retry(ctx, func(ctx context.Context) (bool, error) {
		return false, s.get(ctx, url, nil, func(resp *http.Response) error {
			raw, err := io.ReadAll(io.LimitReader(resp.Body, maxListingBytes+1))
			if err == nil && len(raw) > maxListingBytes {
				return fmt.Errorf("%s is larger than it can be: %w", url, errPermanent)
			}
			text = string(raw)
			return err
		})
	})
	return text, err
}

// newestExport reads the server's listing. The names are times, so the
// greatest is the newest. A name that is no time, or lies ahead of now by more
// than time zones explain, is passed over: published, it would count as the
// newest for ever.
func (s *server) newestExport(ctx context.Context, now time.Time) (string, error) {
	listing, err := s.text(ctx, s.base+"/")
	if err != nil {
		return "", fmt.Errorf("the list of exports: %w", err)
	}
	newest := ""
	for _, name := range exportInURL.FindAllString(listing, -1) {
		name = strings.TrimSuffix(name, "/")
		if at, err := time.Parse("20060102-150405", name); err == nil && at.Before(now.Add(48*time.Hour)) {
			newest = max(newest, name)
		}
	}
	if newest == "" {
		return "", errors.New("the server's list names no full export")
	}
	return newest, nil
}

// checksum reads the archive's SHA-256 from the export's own list. It comes
// from the same server as the archive, so a match proves that the download is
// whole and undamaged. It does not prove who made the file; for that the run
// relies on HTTPS to the server alone.
func (s *server) checksum(ctx context.Context, export string) (string, error) {
	list, err := s.text(ctx, s.base+"/"+export+"/SHA256SUMS")
	if err != nil {
		return "", fmt.Errorf("the checksum list of export %s: %w", export, err)
	}
	var sums []string
	for _, line := range strings.Split(list, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == archiveName {
			sums = append(sums, strings.ToLower(fields[0]))
		}
	}
	if len(sums) != 1 {
		return "", fmt.Errorf("the checksum list of export %s has %d entries for %s, want one", export, len(sums), archiveName)
	}
	if raw, err := hex.DecodeString(sums[0]); err != nil || len(raw) != sha256.Size {
		return "", fmt.Errorf("the checksum list of export %s holds no SHA-256 for %s", export, archiveName)
	}
	return sums[0], nil
}

// source is what a partial file is a part of. A server answer that disagrees
// means that the export was replaced, and the file is started again.
type source struct {
	Export string `json:"export"`
	Size   int64  `json:"size"`
	ETag   string `json:"etag,omitempty"`
}

// diskError keeps a failed write apart from a failed read.
type diskError struct{ err error }

func (e diskError) Error() string { return "write the archive: " + e.err.Error() }
func (e diskError) Unwrap() error { return e.err }

// roomEvery is how many bytes a download writes between two looks at the free
// disk space, which other programs use too.
const roomEvery = 256 << 20

type diskWriter struct {
	f    *os.File
	room func(need int64) error
	// unlooked counts the bytes written since the last look.
	unlooked int64
}

func (w *diskWriter) Write(p []byte) (int, error) {
	if w.unlooked += int64(len(p)); w.unlooked >= roomEvery {
		w.unlooked = 0
		if err := w.room(int64(len(p))); err != nil {
			return 0, diskError{err}
		}
	}
	n, err := w.f.Write(p)
	if err != nil {
		err = diskError{err}
	}
	return n, err
}

// archive brings dir's partial file up to the whole archive of the export,
// going on from where an earlier run stopped. room says whether so many more
// bytes fit on the disk.
func (s *server) archive(ctx context.Context, dir *os.Root, export string, room func(need int64) error) error {
	f, err := dir.OpenFile(partialName, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	have := readSource(dir)
	if have.Export != export || have.Size <= 0 {
		have = source{}
	}
	// The most this call has had of the archive. Bytes below it, downloaded
	// again after a start from zero, are no progress; without that a server
	// that never resumes would be asked for them all day.
	var most int64
	return s.retry(ctx, func(ctx context.Context) (bool, error) {
		offset, err := f.Seek(0, io.SeekEnd)
		if err != nil {
			return false, fmt.Errorf("%w: %w", errPermanent, err)
		}
		if offset > 0 && have.Size == offset {
			return true, nil
		}
		if have.Size == 0 || offset > have.Size {
			offset = 0
		}
		header := map[string]string{}
		if offset > 0 {
			header["Range"] = fmt.Sprintf("bytes=%d-", offset)
		}
		progress := false
		err = s.get(ctx, s.base+"/"+export+"/"+archiveName, header, func(resp *http.Response) error {
			now := source{Export: export, Size: resp.ContentLength, ETag: resp.Header.Get("ETag")}
			if resp.StatusCode != http.StatusOK {
				if resp.StatusCode == http.StatusPartialContent {
					now.Size = rangeTotal(resp.Header.Get("Content-Range"), offset)
				}
				if resp.StatusCode != http.StatusPartialContent || now != have {
					have = source{}
					return errors.New("the export changed on the server during the download; starting it again")
				}
			} else {
				// A new file, or a server that does not resume.
				if now.Size <= 0 {
					return fmt.Errorf("the server does not say how large the archive is: %w", errPermanent)
				}
				offset = 0
				if err := errors.Join(f.Truncate(0), writeSource(dir, now)); err != nil {
					return fmt.Errorf("%w: %w", errPermanent, diskError{err})
				}
				have = now
			}
			if _, err := f.Seek(offset, io.SeekStart); err != nil {
				return fmt.Errorf("%w: %w", errPermanent, err)
			}
			if err := room(have.Size - offset); err != nil {
				return fmt.Errorf("%w: %w", errPermanent, err)
			}
			n, err := io.Copy(&diskWriter{f: f, room: room}, io.LimitReader(resp.Body, have.Size-offset))
			progress = n > 0 && offset+n > most
			most = max(most, offset+n)
			var disk diskError
			switch {
			case errors.As(err, &disk) && errors.Is(err, syscall.ENOSPC):
				return fmt.Errorf("low disk: the disk filled up during the download: %w", errPermanent)
			case errors.As(err, &disk):
				return fmt.Errorf("%w: %w", errPermanent, err)
			case err != nil:
				return err
			case offset+n < have.Size:
				return io.ErrUnexpectedEOF
			}
			return nil
		})
		return progress, err
	})
}

// rangeTotal returns the whole size that a Content-Range starting at offset
// names, or 0.
func rangeTotal(contentRange string, offset int64) int64 {
	span, total, ok := strings.Cut(strings.TrimPrefix(contentRange, "bytes "), "/")
	if !ok || !strings.HasPrefix(span, strconv.FormatInt(offset, 10)+"-") {
		return 0
	}
	size, err := strconv.ParseInt(total, 10, 64)
	if err != nil {
		return 0
	}
	return size
}

// readSource returns the zero source when there is none that can be read; the
// partial file beside it is then started again.
func readSource(dir *os.Root) source {
	var have source
	raw, err := fs.ReadFile(dir.FS(), sourceName)
	if err != nil || json.Unmarshal(raw, &have) != nil {
		return source{}
	}
	return have
}

func writeSource(dir *os.Root, have source) error {
	raw, err := json.Marshal(have)
	if err != nil {
		return err
	}
	f, err := dir.OpenFile(sourceName, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	return errors.Join(err, f.Close())
}

// sha256Of hashes a file of dir.
func sha256Of(ctx context.Context, dir *os.Root, name string) (string, error) {
	f, err := dir.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, contextReader(ctx, f)); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// contextReader stops a long read once ctx is done.
func contextReader(ctx context.Context, r io.Reader) io.Reader {
	return readerFunc(func(p []byte) (int, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return r.Read(p)
	})
}
