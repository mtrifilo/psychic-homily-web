package unsubscribe

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/api/middleware"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/services/notification"
)

const (
	testSecret      = "test-secret"
	testFrontendURL = "https://www.site.test"

	formType = "application/x-www-form-urlencoded"
	jsonType = "application/json"
)

// address is one unsubscribe address under test: the links the senders' own
// code mints for it, and the way to its handler.
type address struct {
	name  string
	link  func(id uint) string
	route string
	serve func(*Handler) http.HandlerFunc
	// asksFirst: a GET shows a confirm button and changes nothing.
	asksFirst bool
	// noun is what the pages say is being stopped.
	noun string
	// confirm is the confirm page's sentence.
	confirm    string
	managePath string
	// json builds the JSON body an address accepts in place of a signed query.
	json func(id uint, sig string) string
}

func scoped(scope string) func(uint) string {
	return func(uid uint) string { return engagement.GenerateScopedUnsubscribeURL("", uid, scope, testSecret) }
}

func userJSON(uid uint, sig string) string { return fmt.Sprintf(`{"uid":%d,"sig":%q}`, uid, sig) }

var addresses = []address{
	{name: "tier notifications", link: scoped(engagement.UnsubscribeScopeTierNotifications),
		serve: func(h *Handler) http.HandlerFunc { return h.TierNotifications }, noun: "tier-change emails"},
	{name: "edit notifications", link: scoped(engagement.UnsubscribeScopeEditNotifications),
		serve: func(h *Handler) http.HandlerFunc { return h.EditNotifications }, noun: "edit-review emails"},
	{name: "collection digest", link: scoped(engagement.UnsubscribeScopeCollectionDigest),
		serve: func(h *Handler) http.HandlerFunc { return h.CollectionDigest }, noun: "collection digest emails"},
	{name: "scene digest", link: scoped(engagement.UnsubscribeScopeSceneDigest),
		serve: func(h *Handler) http.HandlerFunc { return h.SceneDigest }, noun: "weekly scene digests"},
	{name: "artist show alerts", link: scoped(engagement.UnsubscribeScopeArtistShowAlerts),
		serve: func(h *Handler) http.HandlerFunc { return h.ArtistShowAlerts }, noun: "show-alert emails", asksFirst: true,
		confirm: "This turns off show-alert emails, including any you switched on for individual artists. Your in-app alerts are not affected."},
	{name: "artist release alerts", link: scoped(engagement.UnsubscribeScopeArtistReleaseAlerts),
		serve: func(h *Handler) http.HandlerFunc { return h.ArtistReleaseAlerts }, noun: "release-alert emails", asksFirst: true,
		confirm: "This turns off release-alert emails, including any you switched on for individual artists. Your in-app alerts are not affected."},
	{name: "mention", link: scoped(engagement.UnsubscribeScopeMention),
		serve: func(h *Handler) http.HandlerFunc { return h.Mention }, noun: "mention notifications", asksFirst: true,
		confirm: "This turns off mention notifications, by email and in your inbox on Psychic Homily.",
		json:    userJSON},
	{name: "comment subscription",
		link: func(uid uint) string {
			return engagement.GenerateCommentSubscriptionUnsubscribeURL("", uid, "artist", 7, testSecret)
		},
		serve: func(h *Handler) http.HandlerFunc { return h.CommentSubscription }, noun: "comment notifications", asksFirst: true,
		confirm: "This turns off comment notifications for everything you subscribed to, by email and in your inbox on Psychic Homily.",
		json: func(uid uint, sig string) string {
			return fmt.Sprintf(`{"uid":%d,"entity_type":"artist","entity_id":7,"sig":%q}`, uid, sig)
		}},
	{name: "custom alert",
		link:  func(id uint) string { return notification.GenerateFilterUnsubscribeURL("", id, testSecret) },
		route: "/unsubscribe/filter/{id}",
		serve: func(h *Handler) http.HandlerFunc { return h.CustomAlert }, noun: "this custom alert", asksFirst: true,
		confirm:    "This pauses the whole custom alert: it stops emailing you, and its matches stop reaching your inbox on Psychic Homily.",
		managePath: "/settings/notification-filters",
		json:       func(_ uint, sig string) string { return fmt.Sprintf(`{"sig":%q}`, sig) }},
}

// stopped records what the handlers switched off, as "address name:id".
type stopped struct {
	calls []string
	err   error
}

func (s *stopped) off(name string) func(uint, bool) error {
	return func(id uint, enabled bool) error {
		if enabled {
			return fmt.Errorf("%s switched ON for %d", name, id)
		}
		return s.record(name)(id)
	}
}

func (s *stopped) record(name string) func(uint) error {
	return func(id uint) error {
		s.calls = append(s.calls, fmt.Sprintf("%s:%d", name, id))
		return s.err
	}
}

// server serves one address behind the API-wide security headers, as in
// production.
func server(a address, s *stopped) http.Handler {
	h := NewHandler(&testhelpers.MockUserService{
		SetNotifyOnTierNotificationsFn:        s.off("tier notifications"),
		SetNotifyOnEditNotificationsFn:        s.off("edit notifications"),
		SetNotifyOnCollectionDigestFn:         s.off("collection digest"),
		SetNotifyOnSceneDigestFn:              s.off("scene digest"),
		UnsubscribeArtistShowAlertEmailsFn:    s.record("artist show alerts"),
		UnsubscribeArtistReleaseAlertEmailsFn: s.record("artist release alerts"),
		SetNotifyOnMentionFn:                  s.off("mention"),
		SetNotifyOnCommentSubscriptionFn:      s.off("comment subscription"),
		SetShowRemindersFn:                    s.off("show reminders"),
	}, &testhelpers.MockNotificationFilterService{
		PauseFilterFn: s.record("custom alert"),
	}, testSecret, testFrontendURL)

	route := a.route
	if route == "" {
		route, _, _ = strings.Cut(a.link(1), "?")
	}
	router := chi.NewRouter()
	router.Use(middleware.SecurityHeaders)
	router.Get(route, a.serve(h))
	router.Post(route, a.serve(h))
	return router
}

func send(h http.Handler, method, target, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func forEachAddress(t *testing.T, test func(t *testing.T, a address)) {
	for _, a := range addresses {
		t.Run(a.name, func(t *testing.T) { test(t, a) })
	}
}

// A person opens the link from the email: the address asks first, or the
// reader is unsubscribed and told so.
func TestAddress_Opened(t *testing.T) {
	forEachAddress(t, func(t *testing.T, a address) {
		s := &stopped{}
		w := send(server(a, s), http.MethodGet, a.link(42), "", "")

		require.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Header().Get("Content-Type"), "text/html")
		assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		if a.asksFirst {
			assert.Empty(t, s.calls, "a mail scanner opens links too, so a GET must change nothing")
			assert.Contains(t, w.Body.String(), a.confirm)
			assert.Contains(t, w.Body.String(), `<form method="POST" action="`+strings.ReplaceAll(a.link(42), "&", "&amp;")+`"`)
			return
		}
		assert.Equal(t, []string{a.name + ":42"}, s.calls)
		assert.Contains(t, w.Body.String(), "been unsubscribed from "+a.noun+".")
	})
}

// The API-wide policy forbids forms and inline styles. The pages need both, and
// nothing else.
func TestAddress_PagePolicyAllowsItsOwnFormAndStyles(t *testing.T) {
	forEachAddress(t, func(t *testing.T, a address) {
		csp := send(server(a, &stopped{}), http.MethodGet, a.link(42), "", "").Header().Get("Content-Security-Policy")

		assert.Contains(t, csp, "form-action 'self'")
		assert.Contains(t, csp, "style-src 'unsafe-inline'")
		assert.Contains(t, csp, "default-src 'none'")
		assert.Contains(t, csp, "frame-ancestors 'none'")
	})
}

// The person presses "Yes, unsubscribe".
func TestAddress_ConfirmFormUnsubscribesAndAnswersAPage(t *testing.T) {
	forEachAddress(t, func(t *testing.T, a address) {
		s := &stopped{}
		w := send(server(a, s), http.MethodPost, a.link(42), formType, browserConfirmField+"=1")

		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, []string{a.name + ":42"}, s.calls)
		body := w.Body.String()
		assert.Contains(t, body, "been unsubscribed from "+a.noun+".")
		assert.NotContains(t, body, "<form", "the question must not come back")
		managePath := a.managePath
		if managePath == "" {
			managePath = "/settings"
		}
		assert.Contains(t, body, `href="`+testFrontendURL+managePath+`"`, "the API host has no settings page")
	})
}

// The mail app's one-click button, in both encodings RFC 8058 allows.
func TestAddress_OneClickPost(t *testing.T) {
	multipartBody := "--b\r\nContent-Disposition: form-data; name=\"List-Unsubscribe\"\r\n\r\nOne-Click\r\n--b--\r\n"
	forEachAddress(t, func(t *testing.T, a address) {
		for contentType, body := range map[string]string{
			formType:                          "List-Unsubscribe=One-Click",
			"multipart/form-data; boundary=b": multipartBody,
		} {
			s := &stopped{}
			w := send(server(a, s), http.MethodPost, a.link(42), contentType, body)

			require.Equal(t, http.StatusOK, w.Code, contentType)
			assert.JSONEq(t, `{"unsubscribed":true}`, w.Body.String())
			assert.Equal(t, []string{a.name + ":42"}, s.calls)
		}
	})
}

// The JSON body the mention, comment and custom-alert addresses accept.
func TestAddress_JSONPost(t *testing.T) {
	forEachAddress(t, func(t *testing.T, a address) {
		if a.json == nil {
			t.Skip("no JSON client")
		}
		path, query, _ := strings.Cut(a.link(42), "?")
		sig := query[strings.LastIndex(query, "sig=")+len("sig="):]

		s := &stopped{}
		w := send(server(a, s), http.MethodPost, path, jsonType, a.json(42, sig))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, []string{a.name + ":42"}, s.calls)

		s = &stopped{}
		w = send(server(a, s), http.MethodPost, path, jsonType, a.json(42, "bogus"))
		assert.Equal(t, http.StatusForbidden, w.Code)
		w = send(server(a, s), http.MethodPost, path, jsonType, "not json")
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, s.calls)
	})
}

// No request may stop anything unless its signature was minted for exactly this
// address and this user or alert.
func TestAddress_RefusesWhatWasNotSigned(t *testing.T) {
	forEachAddress(t, func(t *testing.T, a address) {
		path, query, _ := strings.Cut(a.link(42), "?")
		bogus := path + "?" + query[:strings.LastIndex(query, "sig=")] + "sig=bogus"
		// The signature of 43's link on 42's address: 43 is the attacker's own.
		_, foreignQuery, _ := strings.Cut(a.link(43), "?")
		foreignSig := foreignQuery[strings.LastIndex(foreignQuery, "sig="):]
		anotherID := path + "?" + query[:strings.LastIndex(query, "sig=")] + foreignSig
		// A valid signature for the same ID, minted for another category.
		otherScope := path + "?" + query[:strings.LastIndex(query, "sig=")] +
			"sig=" + engagement.ComputeScopedUnsubscribeSignature(42, engagement.UnsubscribeScopeShowReminders, testSecret)

		for name, target := range map[string]string{"bad signature": bogus, "another's signature": anotherID, "another scope": otherScope} {
			for _, body := range []string{"List-Unsubscribe=One-Click", browserConfirmField + "=1"} {
				s := &stopped{}
				w := send(server(a, s), http.MethodPost, target, formType, body)
				assert.Equal(t, http.StatusForbidden, w.Code, name)
				assert.Empty(t, s.calls, name)
			}
			s := &stopped{}
			w := send(server(a, s), http.MethodGet, target, "", "")
			assert.Equal(t, http.StatusForbidden, w.Code, name)
			assert.NotContains(t, w.Body.String(), "<form", "a refused link gets no button")
			assert.Empty(t, s.calls, name)
		}

		s := &stopped{}
		assert.Equal(t, http.StatusBadRequest, send(server(a, s), http.MethodGet, path, "", "").Code)
		assert.Empty(t, s.calls)
	})
}

// The comment signature also binds the entity the email was about.
func TestCommentSubscription_RefusesAnotherEntity(t *testing.T) {
	link := engagement.GenerateCommentSubscriptionUnsubscribeURL("", 42, "artist", 7, testSecret)
	var a address
	for _, candidate := range addresses {
		if candidate.name == "comment subscription" {
			a = candidate
		}
	}
	for _, target := range []string{
		strings.Replace(link, "entity_id=7", "entity_id=8", 1),
		strings.Replace(link, "entity_type=artist", "entity_type=venue", 1),
	} {
		s := &stopped{}
		assert.Equal(t, http.StatusForbidden, send(server(a, s), http.MethodPost, target, formType, "").Code)
		assert.Empty(t, s.calls)
	}
}

func TestAddress_FailureIsNotReportedAsSuccess(t *testing.T) {
	forEachAddress(t, func(t *testing.T, a address) {
		s := &stopped{err: assert.AnError}
		w := send(server(a, s), http.MethodPost, a.link(42), formType, "List-Unsubscribe=One-Click")
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Contains(t, w.Body.String(), `"unsubscribed":false`)
		assert.NotContains(t, w.Body.String(), assert.AnError.Error())

		w = send(server(a, s), http.MethodPost, a.link(42), formType, browserConfirmField+"=1")
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Contains(t, w.Body.String(), "Unsubscribe failed")
	})
}

// A deleted alert sends nothing any more, so its old links answer success.
func TestCustomAlert_DeletedAlertAnswersSuccess(t *testing.T) {
	a := addresses[len(addresses)-1]
	require.Equal(t, "custom alert", a.name)
	w := send(server(a, &stopped{err: apperrors.ErrFilterNotFound()}), http.MethodPost, a.link(42), formType, "List-Unsubscribe=One-Click")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"unsubscribed":true}`, w.Body.String())
}

var reminders = address{name: "show reminders", link: scoped(engagement.UnsubscribeScopeShowReminders),
	serve: func(h *Handler) http.HandlerFunc { return h.ShowReminders }, json: userJSON}

// A person goes on to the site's own page; nothing in the request can change
// where that is.
func TestShowReminders_OpenedGoesToTheSitesPage(t *testing.T) {
	s := &stopped{}
	w := send(server(reminders, s), http.MethodGet, reminders.link(42)+"&next=https://evil.test&uid=43", "", "")

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, testFrontendURL+reminders.link(42), w.Header().Get("Location"))
	assert.Empty(t, s.calls)

	w = send(server(reminders, s), http.MethodGet, "/unsubscribe/show-reminders?uid=42&sig=bogus", "", "")
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Empty(t, w.Header().Get("Location"))
}

func TestShowReminders_OneClickPost(t *testing.T) {
	s := &stopped{}
	w := send(server(reminders, s), http.MethodPost, reminders.link(42), formType, "List-Unsubscribe=One-Click")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"unsubscribed":true}`, w.Body.String())
	assert.Equal(t, []string{"show reminders:42"}, s.calls)

	s = &stopped{}
	w = send(server(reminders, s), http.MethodPost, "/unsubscribe/show-reminders?uid=42&sig=bogus", formType, "")
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Empty(t, s.calls)
}
