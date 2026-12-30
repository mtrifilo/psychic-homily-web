package routes

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/services/notification"
)

// Emails already delivered carry these addresses, so none may be renamed or
// removed, and each must answer the reader's GET and the mail app's POST. A new
// one is added here on purpose: it is public and it changes an account, so it
// has to check a signature that binds that account.
func TestUnsubscribeRouteInventory(t *testing.T) {
	want := []string{
		"/unsubscribe/artist-release-alerts",
		"/unsubscribe/artist-show-alerts",
		"/unsubscribe/collection-digest",
		"/unsubscribe/comment-subscription",
		"/unsubscribe/edit-notifications",
		"/unsubscribe/filter/{id}",
		"/unsubscribe/mention",
		"/unsubscribe/scene-digest",
		"/unsubscribe/show-reminders",
		"/unsubscribe/tier-notifications",
	}

	methods := map[string][]string{}
	err := chi.Walk(newTestRouter(t), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/unsubscribe") {
			methods[route] = append(methods[route], method)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for route, served := range methods {
		got = append(got, route)
		slices.Sort(served)
		if !slices.Equal(served, []string{http.MethodGet, http.MethodPost}) {
			t.Errorf("%s serves %v, want GET and POST", route, served)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("unsubscribe routes:\n got %v\nwant %v", got, want)
	}
}

// Every link the senders mint names a served route.
func TestMintedUnsubscribeLinksAreRouted(t *testing.T) {
	router := newTestRouter(t)
	links := []string{
		engagement.GenerateCollectionDigestUnsubscribeURL("", 42, "secret"),
		engagement.GenerateCommentSubscriptionUnsubscribeURL("", 42, "artist", 7, "secret"),
		engagement.GenerateMentionUnsubscribeURL("", 42, "secret"),
		notification.GenerateFilterUnsubscribeURL("", 42, "secret"),
	}
	for _, scope := range []string{
		engagement.UnsubscribeScopeTierNotifications,
		engagement.UnsubscribeScopeEditNotifications,
		engagement.UnsubscribeScopeShowReminders,
		engagement.UnsubscribeScopeMention,
		engagement.UnsubscribeScopeCollectionDigest,
		engagement.UnsubscribeScopeSceneDigest,
		engagement.UnsubscribeScopeArtistShowAlerts,
		engagement.UnsubscribeScopeArtistReleaseAlerts,
	} {
		links = append(links, engagement.GenerateScopedUnsubscribeURL("", 42, scope, "secret"))
	}
	for _, link := range links {
		path, _, _ := strings.Cut(link, "?")
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if !router.Match(chi.NewRouteContext(), method, path) {
				t.Errorf("%s %s is minted into an email but not routed", method, path)
			}
		}
	}
}
