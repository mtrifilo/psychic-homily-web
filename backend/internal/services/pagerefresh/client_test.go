package pagerefresh

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubReceiver records what reaches it and answers with handler.
type stubReceiver struct {
	mu       sync.Mutex
	requests []recordedRequest
	server   *httptest.Server
}

type recordedRequest struct {
	method  string
	path    string
	headers http.Header
	body    []entry
}

func newStubReceiver(t *testing.T, handler http.HandlerFunc) *stubReceiver {
	t.Helper()
	stub := &stubReceiver{}
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Entities []entry `json:"entities"`
		}
		_ = json.Unmarshal(raw, &body)
		stub.mu.Lock()
		stub.requests = append(stub.requests, recordedRequest{
			method: r.Method, path: r.URL.Path, headers: r.Header.Clone(), body: body.Entities,
		})
		stub.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(stub.server.Close)
	return stub
}

func (s *stubReceiver) received() []recordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedRequest(nil), s.requests...)
}

func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// hang answers nothing until the client gives up or the test ends.
func hang(t *testing.T) http.HandlerFunc {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	return func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}
}

func testSettings(serverURL string) settings {
	return settings{endpoint: serverURL + revalidatePath, secret: testSecret}
}

func TestPost_SendsTheContractAndTheSecretHeader(t *testing.T) {
	stub := newStubReceiver(t, answer(http.StatusOK, `{"accepted":2,"skipped":1,"paths":5}`))
	c := newClient(testSettings(stub.server.URL))

	receiverSkipped, err := c.post(context.Background(), []entry{
		{Type: "release", Slug: "a-record"},
		{Type: "artist", Slug: "a-band", Renamed: true},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, receiverSkipped)

	got := stub.received()
	require.Len(t, got, 1)
	assert.Equal(t, http.MethodPost, got[0].method)
	assert.Equal(t, "/api/internal/revalidate", got[0].path)
	assert.Equal(t, "application/json", got[0].headers.Get("Content-Type"))
	assert.Equal(t, testSecret, got[0].headers.Get(secretHeader))
	assert.Empty(t, got[0].headers.Values(vercelBypassHeader), "no bypass header without the setting")
	assert.Equal(t, []entry{
		{Type: "release", Slug: "a-record"},
		{Type: "artist", Slug: "a-band", Renamed: true},
	}, got[0].body)
}

func TestPost_SendsTheBypassHeaderOnlyWhenSet(t *testing.T) {
	stub := newStubReceiver(t, answer(http.StatusOK, `{}`))
	s := testSettings(stub.server.URL)
	s.bypass = testBypass
	_, err := newClient(s).post(context.Background(), []entry{{Type: "release", Slug: "a"}})
	require.NoError(t, err)
	assert.Equal(t, testBypass, stub.received()[0].headers.Get(vercelBypassHeader))
}

// A 2xx is delivery whatever its body: one the sender cannot read reports no
// skipped entries rather than failing the request.
func TestPost_A2xxWithAnUnreadableBodyIsDelivered(t *testing.T) {
	for _, body := range []string{"", "not json", `{"skipped":"two"}`} {
		stub := newStubReceiver(t, answer(http.StatusOK, body))
		receiverSkipped, err := newClient(testSettings(stub.server.URL)).post(context.Background(), []entry{{Type: "release", Slug: "a"}})
		require.NoError(t, err, body)
		assert.Zero(t, receiverSkipped, body)
	}
}

func TestPost_ANon2xxIsADeliveryErrorNamingOnlyTheStatus(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusBadRequest, http.StatusInternalServerError} {
		stub := newStubReceiver(t, answer(status, `{"error":"Unauthorized"}`))
		_, err := newClient(testSettings(stub.server.URL)).post(context.Background(), []entry{{Type: "release", Slug: "a"}})
		var de *deliveryError
		require.ErrorAs(t, err, &de)
		assert.Equal(t, status, de.status)
		assert.Equal(t, "HTTP "+strconv.Itoa(status), err.Error())
	}
}

// A redirect is answered as what it is: the request is not repeated at the
// Location, so the secret never reaches the host it names.
func TestPost_ARedirectIsNotFollowed(t *testing.T) {
	elsewhere := newStubReceiver(t, answer(http.StatusOK, `{}`))
	stub := newStubReceiver(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.server.URL+revalidatePath, http.StatusFound)
	})
	_, err := newClient(testSettings(stub.server.URL)).post(context.Background(), []entry{{Type: "release", Slug: "a"}})

	var de *deliveryError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, http.StatusFound, de.status)
	assert.Len(t, stub.received(), 1)
	assert.Empty(t, elsewhere.received(), "the redirect's target got nothing")
}

func TestPost_NoAnswerInTimeIsADeliveryError(t *testing.T) {
	stub := newStubReceiver(t, hang(t))
	c := newClient(testSettings(stub.server.URL))
	c.http.Timeout = 100 * time.Millisecond

	_, err := c.post(context.Background(), []entry{{Type: "release", Slug: "a"}})
	var de *deliveryError
	require.ErrorAs(t, err, &de)
	assert.Zero(t, de.status)
	assert.Contains(t, err.Error(), "no answer within")
	assert.NotContains(t, err.Error(), testSecret)
}

func TestPost_ARefusedConnectionIsADeliveryErrorWithoutTheURL(t *testing.T) {
	stub := newStubReceiver(t, answer(http.StatusOK, `{}`))
	url := stub.server.URL
	stub.server.Close()

	_, err := newClient(testSettings(url)).post(context.Background(), []entry{{Type: "release", Slug: "a"}})
	var de *deliveryError
	require.ErrorAs(t, err, &de)
	assert.Contains(t, err.Error(), "no answer: ")
	assert.NotContains(t, err.Error(), revalidatePath)
	assert.NotContains(t, err.Error(), testSecret)
}

func TestPost_AnEndedContextIsReturnedAsItself(t *testing.T) {
	stub := newStubReceiver(t, answer(http.StatusOK, `{}`))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newClient(testSettings(stub.server.URL)).post(ctx, []entry{{Type: "release", Slug: "a"}})
	assert.True(t, errors.Is(err, context.Canceled), "got %v", err)
}
