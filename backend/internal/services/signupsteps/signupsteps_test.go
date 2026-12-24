package signupsteps

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"psychic-homily-backend/internal/testutil"
)

func TestSourceOfPath(t *testing.T) {
	for path, want := range map[string]Source{
		"/":                               SourceHome,
		"":                                SourceHome,
		"/shows/2026-12-31-some-band":     SourceShow,
		"/shows/some-band/":               SourceShow,
		"/shows/1234":                     SourceShow,
		"/shows":                          SourceOther,
		"/shows/submit":                   SourceOther,
		"/shows/2026/12":                  SourceOther,
		"/shows/2026/12/31":               SourceOther,
		"/artists/some-band":              SourceArtist,
		"/artists":                        SourceOther,
		"/venues/the-room":                SourceVenue,
		"/venues/the-room/shows/2025":     SourceVenue,
		"/releases/an-album":              SourceRelease,
		"/scenes/phoenix-az":              SourceScene,
		"/scenes/phoenix-az/this-weekend": SourceScene,
		"/scenes":                         SourceOther,
		"/labels/some-label":              SourceOther,
		"/settings":                       SourceOther,
		"/showsabc/x":                     SourceOther,
		"/Shows/x":                        SourceOther,
	} {
		assert.Equal(t, want, SourceOfPath(path), "path %q", path)
	}
}

// A handler that was given no recorder still serves its requests.
func TestRecorder_NilCountsNothing(t *testing.T) {
	var r *Recorder
	assert.NotPanics(t, func() {
		r.Count(StepStarted, SourceShow)
		r.CountCreated(SourceShow, true)
		r.CountFirstMark(1)
	})
}

// A database that never answers does not hold up the caller.
func TestRecorder_DoesNotWaitForTheDatabase(t *testing.T) {
	r := NewRecorder(testutil.UnansweringDB(t))
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Count(StepStarted, SourceShow)
		r.CountFirstMark(1)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("a count waited for the database")
	}
}
