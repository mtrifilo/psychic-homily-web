package contracts

import (
	"context"
	"time"

	communitym "psychic-homily-backend/internal/models/community"
)

// ──────────────────────────────────────────────
// Email types
// ──────────────────────────────────────────────

// CollectionDigestEntry describes a single item added to a subscribed
// collection for inclusion in the weekly digest email. PSY-350.
type CollectionDigestEntry struct {
	EntityType string
	EntityName string
	EntityURL  string
	AddedBy    string
}

// CollectionDigestGroup is one subscribed collection's worth of new items in
// a single user's weekly digest. PSY-350.
type CollectionDigestGroup struct {
	CollectionTitle string
	CollectionURL   string
	Items           []CollectionDigestEntry
}

// SceneDigestShow is one show line in the weekly scene digest's rolling
// next-7-days section (PSY-1342). DisplayTitle is the resolved
// title→bill→"Untitled Show" label.
type SceneDigestShow struct {
	DisplayTitle string
	Date         string // human date, e.g. "Fri, Jul 4"
	VenueName    string
	ShowURL      string
}

// SceneDigestArtist is one "new band based here" line (PSY-1342).
type SceneDigestArtist struct {
	Name      string
	ArtistURL string
}

// SceneDigestGroup is one followed scene's section in a user's weekly scene
// digest — next-7-days shows + new bands based there since the last digest. A
// section is rendered only when at least one of the two is non-empty. PSY-1342.
type SceneDigestGroup struct {
	SceneName  string // "City, ST"
	SceneURL   string
	Shows      []SceneDigestShow
	NewArtists []SceneDigestArtist
	// MoreNewArtists is how many new bands beyond the listed ones fell in the
	// window (>0 renders "+N more" so the per-scene cap never silently drops
	// bands the digest cursor then advances past). PSY-1342.
	MoreNewArtists int
}

// LocalizedEventTime is an event instant already read on the zone it will be
// printed in, paired with whether that zone is one the site knows.
//
// ZoneResolved false means the reading came from the America/Phoenix fallback,
// which utils.EventLocation surrenders to for a room with no stored zone in a
// state outside the US map. The hour is then wrong by hours for the non-US rooms
// that case is made of, so only the calendar DAY may be published; the day
// itself is still the best available answer and is printed unmarked.
//
// The flag travels WITH the instant rather than beside it so a caller cannot
// localize on one input and decide publishability on another.
// shared.EventLocationResolved answers it.
type LocalizedEventTime struct {
	At           time.Time
	ZoneResolved bool
}

// ──────────────────────────────────────────────
// Email Service Interface
// ──────────────────────────────────────────────

// EmailServiceInterface defines the contract for email operations.
type EmailServiceInterface interface {
	IsConfigured() bool
	SendVerificationEmail(toEmail, token string) error
	SendMagicLinkEmail(toEmail, token string) error
	SendAccountRecoveryEmail(toEmail, token string, daysRemaining int) error
	SendPasswordResetEmail(toEmail, token string) error
	// SendCalendarStepsEmail is transactional and sent only on the account's
	// own request, so it takes no unsubscribe URL.
	SendCalendarStepsEmail(toEmail string) error
	SendShowReminderEmail(toEmail, showTitle, showURL, unsubscribeURL string, eventTime LocalizedEventTime, venues []string) error
	SendFilterNotificationEmail(toEmail, subject, htmlBody, unsubscribeURL string) error
	// Each takes an HMAC-signed unsubscribeURL (RFC 8058 one-click).
	SendTierPromotionEmail(toEmail, username, oldTier, newTier, reason, unsubscribeURL string, newPermissions []string) error
	SendTierDemotionEmail(toEmail, username, oldTier, newTier, reason, unsubscribeURL string) error
	SendTierDemotionWarningEmail(toEmail, username, currentTier string, currentRate float64, threshold float64, unsubscribeURL string) error
	SendEditApprovedEmail(toEmail, username, entityType, entityName, entityURL, unsubscribeURL string) error
	SendEditRejectedEmail(toEmail, username, entityType, entityName, rejectionReason, unsubscribeURL string) error
	// PSY-289: comment + mention notifications.
	SendCommentNotification(toEmail, commenterName, entityType, entityName, commentExcerpt, entityURL, unsubscribeURL string) error
	SendMentionNotification(toEmail, mentionerName, entityType, entityName, commentExcerpt, commentURL, unsubscribeURL string) error
	// PSY-350: collection digest email — single batched email per user per
	// week grouping items added across all subscribed collections.
	SendCollectionDigestEmail(toEmail string, groups []CollectionDigestGroup, unsubscribeURL string) error
	// PSY-1342: weekly scene digest — single batched email per user grouping
	// the next 7 days of shows + new bands across all the scenes they follow.
	SendSceneDigestEmail(toEmail string, groups []SceneDigestGroup, unsubscribeURL string) error
}

// ──────────────────────────────────────────────
// Reminder Service Interface
// ──────────────────────────────────────────────

// ReminderServiceInterface defines the contract for the show reminder background service.
type ReminderServiceInterface interface {
	Start(ctx context.Context)
	Stop()
	RunReminderCycleNow()
}

// ──────────────────────────────────────────────
// Discord Service Interface
// ──────────────────────────────────────────────

// DiscordServiceInterface defines the contract for Discord notification operations.
//
// No parameter is an email address or an account record: a new account is
// passed as its ID and a show report as a ShowReportNotice. A ShowResponse can
// carry its submitter's public credit (SubmittedByName, SubmittedByUsername);
// no notice reads it.
type DiscordServiceInterface interface {
	IsConfigured() bool
	NotifyNewUser(userID uint)
	NotifyNewShow(show *ShowResponse)
	NotifyShowStatusChange(showTitle string, showID uint, oldStatus, newStatus string)
	NotifyShowApproved(show *ShowResponse)
	NotifyShowRejected(show *ShowResponse, reason string)
	NotifyShowReport(report ShowReportNotice)
	NotifyNewVenue(venueID uint, venueName, city, state string, address *string)
	NotifyNewRadioShows(stationName string, newShowNames []string)
}

// ShowReportNotice is what a show report's Discord notice is built from: the
// report and the show it names, and none of the accounts a report row relates
// to (its reporter and reviewer).
type ShowReportNotice struct {
	ReportType communitym.ShowReportType
	Details    *string
	// ShowID is zero when the reported show was not loaded with the report.
	ShowID    uint
	ShowTitle string
	EventDate time.Time
	ShowState *string
}

// NewShowReportNotice copies from report the values its notice shows.
func NewShowReportNotice(report *communitym.ShowReport) ShowReportNotice {
	return ShowReportNotice{
		ReportType: report.ReportType,
		Details:    report.Details,
		ShowID:     report.Show.ID,
		ShowTitle:  report.Show.Title,
		EventDate:  report.Show.EventDate,
		ShowState:  report.Show.State,
	}
}
