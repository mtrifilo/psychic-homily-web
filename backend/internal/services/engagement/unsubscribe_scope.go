package engagement

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// Unsubscribe scopes used to bind an HMAC signature to one notification
// category, so a link minted for one email can't be replayed against another.
// These string values are part of the signed payload — changing one
// invalidates every URL already in recipients' inboxes for that scope.
const (
	UnsubscribeScopeTierNotifications = "tier-notifications"
	UnsubscribeScopeEditNotifications = "edit-notifications"
	UnsubscribeScopeShowReminders     = "show-reminders"
	UnsubscribeScopeMention           = "mention"
	UnsubscribeScopeCollectionDigest  = "collection-digest"
	UnsubscribeScopeSceneDigest       = "scene-digest"

	// UnsubscribeScopeArtistShowAlerts opts a recipient out of the emails sent
	// when an artist they follow announces a show (PSY-1896).
	//
	// Signed on the USER, not on one follow, and that is deliberate. A per-follow
	// link would be the tighter mirror of the per-filter scheme, but "unsubscribe"
	// on a mailbox provider's native button means "stop this stream"; a link that
	// silenced one band out of thirty would leave the recipient still receiving
	// the mail they just refused, and the next lever they reach for is Report
	// Spam. It stops the whole artist-show-alert email stream, and leaves the
	// IN-APP alerts alone: an email opt-out is not a request to stop being
	// notified in the product.
	UnsubscribeScopeArtistShowAlerts = "artist-show-alerts"

	// UnsubscribeScopeArtistReleaseAlerts opts a recipient out of the weekly
	// roundup of new releases from artists they follow.
	//
	// One mutation, one scope name. The venue show digest reuses
	// UnsubscribeScopeArtistShowAlerts because both share the `shows` key in
	// alert_defaults; releases have their own `releases` key and setter, so
	// reusing the show scope would silence show alerts while release emails kept
	// arriving.
	//
	// Signed on the USER like its sibling: a mailbox provider's native
	// unsubscribe means stop this stream, not mute one band. The in-app roundup is
	// untouched.
	UnsubscribeScopeArtistReleaseAlerts = "artist-release-alerts"
)

// UnsubscribeScopes lists every scope above. The route tests walk it, so a scope
// added here without an address that serves it fails them.
var UnsubscribeScopes = []string{
	UnsubscribeScopeTierNotifications,
	UnsubscribeScopeEditNotifications,
	UnsubscribeScopeShowReminders,
	UnsubscribeScopeMention,
	UnsubscribeScopeCollectionDigest,
	UnsubscribeScopeSceneDigest,
	UnsubscribeScopeArtistShowAlerts,
	UnsubscribeScopeArtistReleaseAlerts,
}

// ComputeScopedUnsubscribeSignature computes HMAC-SHA256 over
// "unsubscribe:<scope>:<userID>". The scope discriminates inbox URLs across
// notification types so a link minted for one category can't be replayed
// against another.
func ComputeScopedUnsubscribeSignature(userID uint, scope, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	// hash.Hash.Write never returns an error; the drop is intentional.
	_, _ = fmt.Fprintf(mac, "unsubscribe:%s:%d", scope, userID)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyScopedUnsubscribeSignature constant-time-compares a signature against
// the expected value for (userID, scope). Constant-time via hmac.Equal.
func VerifyScopedUnsubscribeSignature(userID uint, scope, signature, secret string) bool {
	expected := ComputeScopedUnsubscribeSignature(userID, scope, secret)
	return hmac.Equal([]byte(expected), []byte(signature))
}

// GenerateScopedUnsubscribeURL mints the HMAC-signed one-click unsubscribe URL
// for a notification category. For an email, `baseURL` must be the public
// backend URL, whose /unsubscribe/<scope> answers a person's GET and a mail
// app's one-click POST. The one caller that passes the site's URL is the
// backend's own show-reminders address, which redirects a person to the site's
// page.
func GenerateScopedUnsubscribeURL(baseURL string, userID uint, scope, secret string) string {
	sig := ComputeScopedUnsubscribeSignature(userID, scope, secret)
	return fmt.Sprintf("%s/unsubscribe/%s?uid=%d&sig=%s", baseURL, scope, userID, sig)
}
