package engagement

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	authm "psychic-homily-backend/internal/models/auth"
	engagementm "psychic-homily-backend/internal/models/engagement"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// In-app notification channel + entity type constants for comment-driven
// rows in `notification_log`. These let the inbox / bell surface render
// comment reply + mention notifications alongside the existing show-filter
// rows (channel="email") with no schema change. PSY-595.
const (
	// NotificationChannelInApp is the channel value written for in-app
	// notification_log rows (vs the existing "email" channel used by the
	// show-filter matcher).
	NotificationChannelInApp = "in_app"

	// NotificationEntityCommentReply marks a notification_log row created
	// when a subscriber receives a new comment on an entity they're
	// subscribed to. entity_id holds the comment_id; the comment's parent
	// entity (artist/show/etc.) is resolved at read time via JOIN.
	NotificationEntityCommentReply = notificationm.NotificationEntityCommentReply

	// NotificationEntityCommentMention marks a notification_log row created
	// when a user is @-mentioned in a comment. entity_id holds the
	// comment_id; mentions are not gated by subscription.
	NotificationEntityCommentMention = notificationm.NotificationEntityCommentMention
)

// CommentNotificationService sends emails to subscribers and @-mentioned users on
// new comments. Both entry points are fire-and-forget: the caller should invoke
// them in a goroutine and ignore the returned error (logged internally).
type CommentNotificationService struct {
	db           *gorm.DB
	emailService contracts.EmailServiceInterface
	jwtSecret    string
	frontendURL  string
	// backendURL is this backend's public origin, which serves the unsubscribe
	// addresses.
	backendURL string
}

// NewCommentNotificationService constructs the service. All args required
// except jwtSecret/frontendURL/backendURL, which must be non-empty in
// production (used to mint the links in the emails).
func NewCommentNotificationService(
	db *gorm.DB,
	emailService contracts.EmailServiceInterface,
	jwtSecret, frontendURL, backendURL string,
) *CommentNotificationService {
	return &CommentNotificationService{
		db:           db,
		emailService: emailService,
		jwtSecret:    jwtSecret,
		frontendURL:  frontendURL,
		backendURL:   backendURL,
	}
}

// subscriberDedupWindow is the cool-down between subscriber emails per
// (user, entity) — a user won't get multiple comment-subscription emails on
// the same entity within this window. Mentions have no such dedup.
const subscriberDedupWindow = 1 * time.Hour

// commentExcerptMaxChars is the max plain-text excerpt rendered into emails.
const commentExcerptMaxChars = 200

// ─────────────────────────────────────────────────────────────
// Mention regex
// ─────────────────────────────────────────────────────────────

// mentionRegex matches `@username` where username matches Psychic Homily
// rules (3-30 chars, alphanumeric + underscore + hyphen). The leading
// lookbehind is simulated via the "preceded by non-alphanumeric or start"
// check in parseMentions, because Go's regexp package lacks lookbehind.
//
// The regex itself captures candidate @handles; parseMentions filters out
// matches where the '@' is preceded by a non-whitespace character (as in
// email addresses or URL fragments like `user@host` / `@example.com/path`).
var mentionRegex = regexp.MustCompile(`@([a-zA-Z0-9][a-zA-Z0-9_-]{2,29})`)

// urlLikeRegex matches anything that looks like an http(s):// URL so we can
// strip URLs before running mention extraction — this prevents a URL whose
// path happens to contain `@something` from being treated as a mention.
var urlLikeRegex = regexp.MustCompile(`https?://\S+`)

// parseMentions extracts unique lowercase usernames from a comment body.
//
// Rules:
//  1. Strip URLs first — anything inside an http(s):// URL is ignored.
//  2. Strip email-address-like substrings (localpart@domain) — these are NOT
//     mentions.
//  3. After stripping, match `@username` where the character immediately
//     before `@` is either start-of-string or whitespace/punctuation (NOT
//     an alphanumeric, underscore, or hyphen — which would indicate we're
//     still inside a word, e.g. part of a badly-stripped email).
//  4. Usernames are de-duped (case-insensitive) preserving first-occurrence
//     order so notification order is stable for tests.
func parseMentions(body string) []string {
	if body == "" {
		return nil
	}

	// 1. Strip URLs.
	cleaned := urlLikeRegex.ReplaceAllString(body, " ")

	// 2. Strip email addresses — anything matching [localpart]@[domain]
	//    where localpart has at least one non-@ char and domain has a dot.
	//    We replace with a space so positions stay reasonable.
	emailRegex := regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	cleaned = emailRegex.ReplaceAllString(cleaned, " ")

	// 3. Find mention candidates on the cleaned body, and enforce the
	//    "preceded by non-word char" rule manually (Go regexp has no
	//    lookbehind).
	matches := mentionRegex.FindAllStringSubmatchIndex(cleaned, -1)
	if len(matches) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		// m[0] = start of full match (`@`); m[2]..m[3] = capture group.
		atPos := m[0]
		if atPos > 0 {
			prev := cleaned[atPos-1]
			if isWordChar(prev) {
				// E.g. text like `foo@bar` where the email regex above
				// didn't match (no TLD). Skip.
				continue
			}
		}
		username := strings.ToLower(cleaned[m[2]:m[3]])
		if _, dup := seen[username]; dup {
			continue
		}
		seen[username] = struct{}{}
		out = append(out, username)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isWordChar(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == '_' || b == '-'
}

// ─────────────────────────────────────────────────────────────
// Helpers
// ─────────────────────────────────────────────────────────────

// StripMarkdownToPlain does a best-effort conversion of markdown body to
// plain text suitable for an email or inbox excerpt. Intentionally simple —
// we only need "readable preview", not perfect rendering. Exported so the
// notification (in-app inbox) service can share the same excerpt shape.
func StripMarkdownToPlain(body string) string {
	// Remove code fences.
	body = regexp.MustCompile("```[\\s\\S]*?```").ReplaceAllString(body, " ")
	// Remove inline code.
	body = regexp.MustCompile("`[^`]*`").ReplaceAllString(body, " ")
	// Remove markdown link syntax `[text](url)` → keep text.
	body = regexp.MustCompile(`\[([^\]]+)\]\([^\)]+\)`).ReplaceAllString(body, "$1")
	// Remove heading / quote / list markers at line start.
	body = regexp.MustCompile(`(?m)^\s*(#{1,6}|[>*\-+])\s+`).ReplaceAllString(body, "")
	// Collapse whitespace.
	body = regexp.MustCompile(`\s+`).ReplaceAllString(body, " ")
	return strings.TrimSpace(body)
}

// BuildExcerpt returns a plain-text preview of body capped at maxRunes.
// When maxRunes <= 0 the package default (commentExcerptMaxChars) is used.
// Exported so the notification service can render bell/inbox excerpts
// without rolling its own markdown stripper. PSY-595.
func BuildExcerpt(body string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = commentExcerptMaxChars
	}
	plain := StripMarkdownToPlain(body)
	runes := []rune(plain)
	if len(runes) <= maxRunes {
		return plain
	}
	return string(runes[:maxRunes]) + "…"
}

// buildExcerpt is the legacy in-package call site; defers to BuildExcerpt
// at the package default length so the email path stays unchanged.
func buildExcerpt(body string) string {
	return BuildExcerpt(body, commentExcerptMaxChars)
}

// stripMarkdownToPlain is a private alias kept so the existing
// comment_notification_test.go can keep asserting on the package-local
// helper without becoming sensitive to the export.
func stripMarkdownToPlain(body string) string {
	return StripMarkdownToPlain(body)
}

// buildEntityURL returns the frontend URL for the parent entity, or a
// best-effort fallback if the entity's slug cannot be resolved.
//
// The path segment and the table both come from
// engagementm.CommentEntityPathAndTable, which is where the per-type mapping is
// decided for every surface that resolves a comment's parent.
func (s *CommentNotificationService) buildEntityURL(entityType engagementm.CommentEntityType, entityID uint) string {
	pathSegment, tableName, _, ok := engagementm.CommentEntityPathAndTable(string(entityType))
	if !ok {
		return s.frontendURL
	}
	var slug string
	// Not every entity has a slug: pluck it, ignore errors, fall back to ID.
	_ = s.db.Table(tableName).Where("id = ?", entityID).Pluck("slug", &slug).Error
	if slug != "" {
		return fmt.Sprintf("%s/%s/%s", s.frontendURL, pathSegment, slug)
	}
	return fmt.Sprintf("%s/%s/%d", s.frontendURL, pathSegment, entityID)
}

// buildEntityName returns a display name for the entity for use in email
// subjects and bodies. Falls back to "<entity_type> #<id>".
//
// THE DISPLAY COLUMN IS NOT UNIFORM and is read from
// engagementm.CommentEntityPathAndTable rather than decided here, because a
// wrong column is not a caught error: it is an undefined-column failure inside
// this query, which the fallback below renders as a deleted entity.
//
// NO VISIBILITY FENCE HERE, unlike shared.LoadCommentEntityNames, and that is a
// property of WHO reaches this function rather than an omission: the fan-out
// narrows its recipients with whereRecipientMaySeeCommentParent before any
// message is assembled, so every caller of this has already been decided against
// the parent. A caller that resolves a name for somebody the fan-out did not
// admit would need its own fence.
func (s *CommentNotificationService) buildEntityName(entityType engagementm.CommentEntityType, entityID uint) string {
	_, tableName, nameCol, ok := engagementm.CommentEntityPathAndTable(string(entityType))
	if !ok {
		return fmt.Sprintf("%s #%d", entityType, entityID)
	}
	var name string
	if err := s.db.Table(tableName).Where("id = ?", entityID).Pluck(nameCol, &name).Error; err == nil && name != "" {
		return name
	}
	return fmt.Sprintf("%s #%d", entityType, entityID)
}

// buildCommentURL returns the URL to the specific comment on its entity page.
// We anchor via `#comment-<id>` — the frontend handles scrolling.
func (s *CommentNotificationService) buildCommentURL(entityType engagementm.CommentEntityType, entityID, commentID uint) string {
	return fmt.Sprintf("%s#comment-%d", s.buildEntityURL(entityType, entityID), commentID)
}

// ─────────────────────────────────────────────────────────────
// NotifySubscribers
// ─────────────────────────────────────────────────────────────

// NotifySubscribers fans out notifications to all users subscribed to the
// parent entity, skipping the comment author.
//
// Two delivery channels in one pass, each with independent dedup semantics:
//   - In-app row in `notification_log` (channel=in_app, entity_type=
//     comment_reply, entity_id=comment.id) for EVERY subscriber — no email
//     dedup window, idempotent via the UNIQUE constraint on the row key.
//     This is what backs the bell + inbox UI.
//   - Email send for subscribers whose `last_notified_at` is OLDER than the
//     subscriber dedup window AND who have `notify_on_comment_subscription`
//     opted-in. Updates `last_notified_at` on the subscription row after a
//     successful send.
//
// Both channels skip the comment author. The in-app fan-out does NOT respect
// the email dedup window — readers should still see new replies in the inbox
// even if email was throttled.
//
// Callers MUST invoke this in a goroutine — errors are logged only.
func (s *CommentNotificationService) NotifySubscribers(commentID uint) error {
	if s.db == nil {
		return errors.New("database not initialized")
	}

	// 1. Load the comment + author.
	var comment engagementm.Comment
	if err := s.db.Preload("User").First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("comment not found")
		}
		return fmt.Errorf("failed to load comment: %w", err)
	}

	// 2. Query ALL subscribers (no email-dedup filter — that's applied
	//    per-row below for the email channel only). Excludes:
	//    - the comment author (no self-notify)
	//    - inactive / deleted users
	type row struct {
		UserID                      uint
		Email                       *string
		Username                    *string
		FirstName                   *string
		NotifyOnCommentSubscription bool
		LastNotifiedAt              *time.Time
	}
	var rows []row
	q := s.db.Table("comment_subscriptions cs").
		Select(`cs.user_id,
			cs.last_notified_at,
			u.email,
			u.username,
			u.first_name,
			COALESCE(up.notify_on_comment_subscription, TRUE) AS notify_on_comment_subscription`).
		Joins("JOIN users u ON u.id = cs.user_id").
		Joins("LEFT JOIN user_preferences up ON up.user_id = cs.user_id").
		Where("cs.entity_type = ? AND cs.entity_id = ?", string(comment.EntityType), comment.EntityID).
		Where("cs.user_id <> ?", comment.UserID).
		Where(authm.LiveAccountSQL("u"))
	q = whereRecipientMaySeeCommentParent(q, &comment, "cs.user_id", "u.is_admin")
	err := q.Scan(&rows).Error
	if err != nil {
		return fmt.Errorf("failed to load subscribers: %w", err)
	}

	if len(rows) == 0 {
		return nil
	}

	// Sort for stable test output.
	sort.Slice(rows, func(i, j int) bool { return rows[i].UserID < rows[j].UserID })

	// Pre-compute shared email content.
	entityType := string(comment.EntityType)
	entityName := s.buildEntityName(comment.EntityType, comment.EntityID)
	entityURL := s.buildEntityURL(comment.EntityType, comment.EntityID)
	excerpt := buildExcerpt(comment.Body)
	// Public chain (PSY-1940): the name belongs to a THIRD PARTY, the
	// commenter, and must read the same here as on the comment this
	// notification points at — which is public.
	commenterName := shared.ResolvePublicUserName(&comment.User)
	now := time.Now().UTC()
	emailCutoff := now.Add(-subscriberDedupWindow)

	for _, r := range rows {
		// In-app fan-out is independent of email gating — every subscriber
		// gets a bell/inbox entry. Idempotent via the row UNIQUE constraint.
		// Respects notify_on_comment_subscription as a shared "this user wants
		// to hear about replies on this entity" toggle.
		if r.NotifyOnCommentSubscription {
			s.writeInAppNotification(r.UserID, NotificationEntityCommentReply, comment.ID, now)
		}

		// Email channel: gated by preference + dedup window + email
		// configured.
		if !r.NotifyOnCommentSubscription {
			continue
		}
		if r.LastNotifiedAt != nil && r.LastNotifiedAt.After(emailCutoff) {
			continue
		}
		if r.Email == nil || *r.Email == "" {
			continue
		}

		unsubURL := GenerateCommentSubscriptionUnsubscribeURL(
			s.backendURL, r.UserID, entityType, comment.EntityID, s.jwtSecret,
		)

		if s.emailService != nil && s.emailService.IsConfigured() {
			if sendErr := s.emailService.SendCommentNotification(
				*r.Email,
				commenterName,
				entityType,
				entityName,
				excerpt,
				entityURL,
				unsubURL,
			); sendErr != nil {
				sentry.WithScope(func(scope *sentry.Scope) {
					scope.SetTag("service", "comment_notification")
					scope.SetTag("notification_type", "subscriber")
					sentry.CaptureException(sendErr)
				})
				log.Printf("failed to send comment notification email to user %d: %v", r.UserID, sendErr)
				// Don't update last_notified_at on failure.
				continue
			}
		}

		// Bump last_notified_at even if email is not configured — the row
		// still reflects that we "attempted to notify" for this cycle.
		if upErr := s.db.Model(&engagementm.CommentSubscription{}).
			Where("user_id = ? AND entity_type = ? AND entity_id = ?",
				r.UserID, entityType, comment.EntityID).
			Update("last_notified_at", now).Error; upErr != nil {
			log.Printf("failed to update last_notified_at for user %d: %v", r.UserID, upErr)
		}
	}

	return nil
}

// whereRecipientMaySeeCommentParent narrows a recipient query to the users who
// may see the entity the comment hangs off.
//
// The fan-out is the channel a read-time gate cannot reach. Both callers below
// send EMAIL carrying the parent's title, the comment's excerpt and a link, and
// a message already in somebody's mailbox is not withdrawn by a later 404. A
// stranger who subscribed while the show was public, or while the collection was
// public, would otherwise keep being mailed its private activity indefinitely.
//
// UNCONDITIONAL: the gate is spliced in for every parent entity type, with no
// early return for the types that have no rule. An early return there is the
// fan-out's half of a default-open, and it is how a collection turned private
// keeps mailing its comments to everyone who ever subscribed.
// shared.CommentEntityRecipientsSQL answers for every entity type, including
// "nobody" for one that has no recorded rule.
//
// recipientIDExpr names the column holding each candidate's user id, and it is a
// literal at each call site: the subscriber query joins users through
// comment_subscriptions, the mention query reads the users table directly, so
// they name different columns for the same thing. Both already have the users
// table in scope, which is why the admin tier is passed as u.is_admin rather
// than dropped — the SHOW arm reads it, because that gate is FINAL and an admin
// left out of a fan-out never receives that activity at all. The COLLECTION arm
// ignores it, because no collection read grants an admin anything to disagree
// with. The asymmetry lives in services/shared, where both rules are.
//
// Takes the comment by POINTER: both callers hold one with its User association
// preloaded, and a value parameter copies that whole graph on every fan-out to
// read two fields off it.
func whereRecipientMaySeeCommentParent(q *gorm.DB, comment *engagementm.Comment, recipientIDExpr, recipientIsAdminExpr string) *gorm.DB {
	cond, args := shared.CommentEntityRecipientsSQL(
		string(comment.EntityType), comment.EntityID, recipientIDExpr, recipientIsAdminExpr)
	return q.Where(cond, args...)
}

// writeInAppNotification inserts an idempotent in-app notification_log row.
// Errors are logged but never bubbled — the bell/inbox surface is
// fire-and-forget alongside the email channel.
func (s *CommentNotificationService) writeInAppNotification(userID uint, entityType string, entityID uint, sentAt time.Time) {
	entry := notificationm.NotificationLog{
		UserID:     userID,
		EntityType: entityType,
		EntityID:   entityID,
		Channel:    NotificationChannelInApp,
		SentAt:     sentAt,
	}
	// ON CONFLICT DO NOTHING — UNIQUE(user_id, filter_id, entity_type,
	// entity_id, channel) makes the write naturally idempotent. NULL filter_id
	// is treated as distinct in PG, so re-firing for the same (user, comment)
	// is still no-op via the surrounding caller (NotifySubscribers /
	// NotifyMentioned each call this at most once per user per comment).
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&entry).Error; err != nil {
		log.Printf("warning: failed to write in-app notification row for user %d, %s/%d: %v", userID, entityType, entityID, err)
	}
}

// ─────────────────────────────────────────────────────────────
// NotifyMentioned
// ─────────────────────────────────────────────────────────────

// NotifyMentioned parses @mentions in a comment body and emails each mentioned
// user who has notify_on_mention=true. No dedup — each mention is one-off by
// definition. Mentioned users don't have to be subscribed to the entity.
//
// Callers MUST invoke this in a goroutine — errors are logged only.
func (s *CommentNotificationService) NotifyMentioned(commentID uint) error {
	if s.db == nil {
		return errors.New("database not initialized")
	}

	var comment engagementm.Comment
	if err := s.db.Preload("User").First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("comment not found")
		}
		return fmt.Errorf("failed to load comment: %w", err)
	}

	mentions := parseMentions(comment.Body)
	if len(mentions) == 0 {
		return nil
	}

	// Case-insensitive author username — skip self-mentions.
	var authorUsername string
	if comment.User.Username != nil {
		authorUsername = strings.ToLower(*comment.User.Username)
	}

	// Look up each mentioned user (case-insensitive username match).
	type row struct {
		UserID          uint
		Email           *string
		Username        *string
		FirstName       *string
		NotifyOnMention bool
	}
	var rows []row
	q := s.db.Table("users u").
		Select(`u.id AS user_id,
			u.email,
			u.username,
			u.first_name,
			COALESCE(up.notify_on_mention, TRUE) AS notify_on_mention`).
		Joins("LEFT JOIN user_preferences up ON up.user_id = u.id").
		Where("LOWER(u.username) IN ?", mentions).
		Where(authm.LiveAccountSQL("u"))
	q = whereRecipientMaySeeCommentParent(q, &comment, "u.id", "u.is_admin")
	err := q.Scan(&rows).Error
	if err != nil {
		return fmt.Errorf("failed to resolve mentioned users: %w", err)
	}

	if len(rows) == 0 {
		return nil
	}

	entityType := string(comment.EntityType)
	entityName := s.buildEntityName(comment.EntityType, comment.EntityID)
	commentURL := s.buildCommentURL(comment.EntityType, comment.EntityID, comment.ID)
	excerpt := buildExcerpt(comment.Body)
	// Public chain, for the reason on commenterName above.
	mentionerName := shared.ResolvePublicUserName(&comment.User)

	now := time.Now().UTC()
	for _, r := range rows {
		if r.UserID == comment.UserID {
			continue // self-mention
		}
		if r.Username != nil && strings.ToLower(*r.Username) == authorUsername && authorUsername != "" {
			continue
		}
		if !r.NotifyOnMention {
			continue
		}

		// In-app fan-out: idempotent row per (user, comment_id). Independent
		// of email gating; if a mention email failed or is disabled, the
		// user still sees the mention in their bell/inbox.
		s.writeInAppNotification(r.UserID, NotificationEntityCommentMention, comment.ID, now)

		if r.Email == nil || *r.Email == "" {
			continue
		}

		unsubURL := GenerateMentionUnsubscribeURL(s.backendURL, r.UserID, s.jwtSecret)

		if s.emailService != nil && s.emailService.IsConfigured() {
			if sendErr := s.emailService.SendMentionNotification(
				*r.Email,
				mentionerName,
				entityType,
				entityName,
				excerpt,
				commentURL,
				unsubURL,
			); sendErr != nil {
				sentry.WithScope(func(scope *sentry.Scope) {
					scope.SetTag("service", "comment_notification")
					scope.SetTag("notification_type", "mention")
					sentry.CaptureException(sendErr)
				})
				log.Printf("failed to send mention notification email to user %d: %v", r.UserID, sendErr)
			}
		}
	}

	return nil
}

// ─────────────────────────────────────────────────────────────
// HMAC unsubscribe URL helpers (public — used by email templates and the
// unsubscribe HTTP handlers).
// ─────────────────────────────────────────────────────────────

// GenerateCommentSubscriptionUnsubscribeURL mints an HMAC-signed URL that,
// when visited, flips the recipient's `notify_on_comment_subscription`
// preference off. Bound to (userID, entityType, entityID) so the link
// can't be replayed against a different user. baseURL is the public backend
// origin.
func GenerateCommentSubscriptionUnsubscribeURL(baseURL string, userID uint, entityType string, entityID uint, secret string) string {
	sig := ComputeCommentSubscriptionUnsubscribeSignature(userID, entityType, entityID, secret)
	return fmt.Sprintf(
		"%s/unsubscribe/comment-subscription?uid=%d&entity_type=%s&entity_id=%d&sig=%s",
		baseURL, userID, url.QueryEscape(entityType), entityID, sig,
	)
}

// VerifyCommentSubscriptionUnsubscribeSignature checks the HMAC for a
// comment-subscription unsubscribe request.
func VerifyCommentSubscriptionUnsubscribeSignature(userID uint, entityType string, entityID uint, signature, secret string) bool {
	expected := ComputeCommentSubscriptionUnsubscribeSignature(userID, entityType, entityID, secret)
	return hmac.Equal([]byte(expected), []byte(signature))
}

// ComputeCommentSubscriptionUnsubscribeSignature hashes (userID, entityType,
// entityID) under secret — stable across processes so the link stays valid
// as long as the JWT secret doesn't rotate.
func ComputeCommentSubscriptionUnsubscribeSignature(userID uint, entityType string, entityID uint, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	// hash.Hash.Write never returns an error; the drop is intentional.
	_, _ = fmt.Fprintf(mac, "unsubscribe:comment-subscription:%d:%s:%d", userID, entityType, entityID)
	return hex.EncodeToString(mac.Sum(nil))
}

// GenerateMentionUnsubscribeURL mints an HMAC-signed URL that flips the
// recipient's `notify_on_mention` preference off. Keyed by userID only —
// the preference is account-wide. baseURL is the public backend origin.
func GenerateMentionUnsubscribeURL(baseURL string, userID uint, secret string) string {
	return GenerateScopedUnsubscribeURL(baseURL, userID, UnsubscribeScopeMention, secret)
}
