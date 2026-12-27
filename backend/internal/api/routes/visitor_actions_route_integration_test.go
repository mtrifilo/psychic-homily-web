package routes

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/config"
)

// Visitor actions driven through the ROUTER, over the container's own recorder
// and background writer.
func TestVisitorActions_CountedByTheServersOwnFacts(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	f := newPasswordResetFixture(t)

	// send is what navigator.sendBeacon sends: a bare POST with the cookie.
	send := func(ip, action, page, session string) int {
		req := httptest.NewRequest(http.MethodPost, "/visitor-actions?action="+action+"&page="+page, nil)
		req.RemoteAddr = ip + ":1234"
		if session != "" {
			req.AddCookie(&http.Cookie{Name: config.AuthCookieName, Value: session})
		}
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, req)
		if w.Code == http.StatusNoContent && w.Body.Len() != 0 {
			t.Errorf("the 204 carries a body: %q", w.Body.String())
		}
		return w.Code
	}
	total := func(where string) int64 {
		t.Helper()
		var n int64
		if err := f.td.DB.Raw("SELECT COALESCE(SUM(count), 0) FROM visitor_action_counts WHERE " + where).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	// The writer is one worker over one queue, so once the last accepted count
	// is in the table every earlier one is too.
	waitFor := func(where string, want int64) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); total(where) < want && time.Now().Before(deadline); {
			time.Sleep(20 * time.Millisecond)
		}
		if got := total(where); got != want {
			t.Fatalf("total where %s = %d, want %d", where, got, want)
		}
	}

	// Every combination the endpoint accepts is one the table accepts.
	actions := []string{"ticket_click", "music_play", "share", "calendar_add", "listen_link_click"}
	pages := []string{"show", "artist", "venue", "release", "scene", "home", "other", "unknown"}
	for _, action := range actions {
		for _, page := range pages {
			if code := send("203.0.113.10", action, page, ""); code != http.StatusNoContent {
				t.Fatalf("%s on %s: status %d, want 204", action, page, code)
			}
		}
	}
	combinations := int64(len(actions) * len(pages))
	waitFor("NOT signed_in", combinations)

	// Anything else is refused.
	for _, bad := range [][2]string{{"page_view", "show"}, {"share", "festival"}, {"", "show"}, {"share", ""}} {
		if code := send("203.0.113.11", bad[0], bad[1], ""); code != http.StatusUnprocessableEntity {
			t.Errorf("action %q on page %q: status %d, want 422", bad[0], bad[1], code)
		}
	}

	// A valid session is signed in, a session that is not one is signed out,
	// and an admin is answered the same and not counted.
	fan := f.account(t, "actions-fan@test.com", "", true)
	admin := f.account(t, "actions-admin@test.com", "", true)
	if err := f.td.DB.Model(admin).Update("is_admin", true).Error; err != nil {
		t.Fatal(err)
	}
	fanSession, err := f.sc.JWT.CreateToken(fan)
	if err != nil {
		t.Fatal(err)
	}
	adminSession, err := f.sc.JWT.CreateToken(admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range []string{adminSession, "not-a-session", fanSession} {
		if code := send("203.0.113.12", "share", "show", session); code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", code)
		}
	}
	waitFor("signed_in", 1)
	waitFor("NOT signed_in", combinations+1)

	// Past the budget an address is refused, and nothing it sends is counted.
	accepted := 0
	for range middleware.VisitorActionRequestsPerMinute + 5 {
		switch code := send("203.0.113.13", "music_play", "home", ""); code {
		case http.StatusNoContent:
			accepted++
		case http.StatusTooManyRequests:
		default:
			t.Fatalf("status %d, want 204 or 429", code)
		}
	}
	if accepted >= middleware.VisitorActionRequestsPerMinute+5 {
		t.Fatal("the budget refused nothing")
	}
	waitFor("TRUE", combinations+2+int64(accepted))
}

// A client that declares a body and never sends it is answered and dropped,
// rather than holding a connection while the server waits for the rest.
func TestVisitorActions_RefusesABodyWithoutWaitingForIt(t *testing.T) {
	srv := httptest.NewServer(newTestRouter(t))
	t.Cleanup(srv.Close)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "POST /visitor-actions?action=share&page=show HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\nx"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatalf("no answer while the body was outstanding: %v", err)
	}
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", resp.StatusCode)
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		t.Errorf("the connection was not closed: %v", err)
	}
}
