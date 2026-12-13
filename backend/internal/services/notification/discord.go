package notification

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/getsentry/sentry-go"

	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// Discord's two date registers for a show. The date-only one is not a
// truncation of the other: it is what a post says when the hour it would print
// is a guess.
const (
	discordShowDateLayout     = "Jan 2, 2006"
	discordShowDateTimeLayout = "Jan 2, 2006 3:04 PM"
)

// showResponseClock resolves the event-time location for a ShowResponse from its
// first venue's timezone, falling back to the show's state, and reports whether
// that zone is one the site knows. Show notifications previously formatted the
// raw UTC instant, so an evening US show (e.g. 8 PM Central, stored as 01:00Z
// the next day) rendered as "1:00 AM" on the wrong date. (PSY-996)
func showResponseClock(show *contracts.ShowResponse) (*time.Location, bool) {
	if len(show.Venues) > 0 {
		return shared.EventLocationResolved(show.Venues[0].Timezone, show.Venues[0].State)
	}
	return shared.EventLocationResolved(nil, derefString(show.State))
}

// discordShowDate is the show's calendar date on the room's own clock. Always
// printed: the fallback's day is the best available answer even when the zone
// behind it is a guess.
func discordShowDate(show *contracts.ShowResponse) string {
	loc, _ := showResponseClock(show)
	return show.EventDate.In(loc).Format(discordShowDateLayout)
}

// discordShowDateTime adds the hour, and only when the zone is one the site
// knows. For a room outside the US map with no stored zone the hour would be the
// Arizona fallback's reading, wrong by hours, so the line stops at the date.
func discordShowDateTime(show *contracts.ShowResponse) string {
	loc, resolved := showResponseClock(show)
	layout := discordShowDateLayout
	if resolved {
		layout = discordShowDateTimeLayout
	}
	return show.EventDate.In(loc).Format(layout)
}

// derefString returns the pointed-to string, or "" when nil.
func derefString(s *string) string {
	if s != nil {
		return *s
	}
	return ""
}

// Discord embed colors
const (
	ColorGreen  = 0x00FF00 // New user signups, show approved
	ColorBlue   = 0x0066FF // New show submissions
	ColorOrange = 0xFFA500 // Status changes (unpublish/publish/make-private)
	ColorRed    = 0xFF0000 // Show rejected
	ColorPurple = 0x9B59B6 // Venue needs verification
)

// DiscordEmbed represents a Discord embed object
type DiscordEmbed struct {
	Title       string              `json:"title,omitempty"`
	Description string              `json:"description,omitempty"`
	Color       int                 `json:"color,omitempty"`
	Fields      []DiscordEmbedField `json:"fields,omitempty"`
	Timestamp   string              `json:"timestamp,omitempty"`
}

// DiscordEmbedField represents a field in a Discord embed
type DiscordEmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// DiscordWebhookPayload represents the payload sent to Discord webhooks
type DiscordWebhookPayload struct {
	Embeds []DiscordEmbed `json:"embeds"`
}

// DiscordService handles sending notifications to Discord via webhooks.
//
// A service that is not configured never starts its sender, arms no timer and
// holds nothing. A configured one starts its sender on its first notice; see
// discord_sender.go for how notices are held, queued and sent.
type DiscordService struct {
	webhookURL  string
	enabled     bool
	frontendURL string
	httpClient  *http.Client
	clock       discordClock
	// logger and newHub fall back to slog.Default and the current Sentry
	// client when nil.
	logger *slog.Logger
	newHub func() *sentry.Hub
	// observe, when set, is called with every notice's outcome.
	observe func(noticeOutcome)

	// mu guards everything below it.
	mu   sync.Mutex
	held heldShows
	// burstSeq numbers the held burst; a burst timer acts only on its own.
	burstSeq uint64
	// sender is nil until the first notice is offered.
	sender      *senderHandle
	closed      bool
	dropped     int64
	dropEpisode bool

	// abandonedNotices and abandonedShows count what the shutdown deadline
	// cut off.
	abandonedNotices atomic.Int64
	abandonedShows   atomic.Int64
}

// NewDiscordService creates a new Discord notification service
func NewDiscordService(cfg *config.Config) *DiscordService {
	return &DiscordService{
		webhookURL:  cfg.Discord.WebhookURL,
		enabled:     cfg.Discord.Enabled,
		frontendURL: cfg.Email.FrontendURL, // Reuse frontend URL from email config
		httpClient: &http.Client{
			Timeout: webhookAttemptTimeout,
			// A redirect is answered, not followed: following one would send
			// the webhook URL, secret token and all, to the redirect's host
			// in the Referer header.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		clock: wallClock{},
	}
}

// IsConfigured returns true if the Discord service is properly configured
func (s *DiscordService) IsConfigured() bool {
	return s.enabled && s.webhookURL != ""
}

// NotifyNewUser sends a notification when a new user registers
func (s *DiscordService) NotifyNewUser(user *authm.User) {
	if !s.IsConfigured() || user == nil {
		return
	}

	email := ""
	if user.Email != nil {
		email = HashEmail(*user.Email)
	}

	name := buildUserName(user)

	embed := DiscordEmbed{
		Title:     "New User Registration",
		Color:     ColorGreen,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Fields: []DiscordEmbedField{
			{Name: "User ID", Value: fmt.Sprintf("%d", user.ID), Inline: true},
			{Name: "Email", Value: email, Inline: true},
			{Name: "Name", Value: name, Inline: true},
		},
	}

	s.enqueue(discordNotice{kind: kindNewUser, embed: embed})
}

// NotifyNewShow sends a notification when a new show is submitted. A pending
// show is sent at once with its review link; any other show is held and sent
// with the rest of its burst.
func (s *DiscordService) NotifyNewShow(show *contracts.ShowResponse, submitterEmail string) {
	if !s.IsConfigured() || show == nil {
		return
	}

	venues := buildVenueList(show.Venues)
	artists := buildArtistList(show.Artists)

	fields := []DiscordEmbedField{
		{Name: "Show ID", Value: fmt.Sprintf("%d", show.ID), Inline: true},
		{Name: "Status", Value: show.Status, Inline: true},
		{Name: "Submitter", Value: HashEmail(submitterEmail), Inline: true},
		{Name: "Venue(s)", Value: venues, Inline: false},
		{Name: "Artist(s)", Value: artists, Inline: false},
	}

	pending := show.Status == string(catalogm.ShowStatusPending)
	if pending {
		actions := fmt.Sprintf("[Review Pending Shows](%s/admin)", s.frontendURL)
		fields = append(fields, DiscordEmbedField{Name: "Actions", Value: actions, Inline: false})
	}

	when := discordShowDateTime(show)
	embed := DiscordEmbed{
		Title:       fmt.Sprintf("New Show: %s", show.Title),
		Description: fmt.Sprintf("Event Date: %s", when),
		Color:       ColorBlue,
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		Fields:      fields,
	}

	if pending {
		s.enqueue(discordNotice{kind: kindNewShow, embed: embed, shows: 1})
		return
	}
	s.hold(embed, showSummaryLine(artists, venues, when))
}

// showSummaryLine is one show's line in a burst summary. Control characters
// and the Unicode line and paragraph separators become spaces, so a name
// cannot start a line of its own, and the line is at most
// showSummaryLineMaxRunes runes, the ellipsis truncateRunes appends included.
func showSummaryLine(artists, venues, when string) string {
	line := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, fmt.Sprintf("%s at %s, %s", artists, venues, when))
	return truncateRunes(line, showSummaryLineMaxRunes-1)
}

// NotifyShowStatusChange sends a notification when a show's status changes
func (s *DiscordService) NotifyShowStatusChange(showTitle string, showID uint, oldStatus, newStatus, actorEmail string) {
	if !s.IsConfigured() {
		return
	}

	fields := []DiscordEmbedField{
		{Name: "Show ID", Value: fmt.Sprintf("%d", showID), Inline: true},
		{Name: "Changed By", Value: HashEmail(actorEmail), Inline: true},
	}

	// Add action links based on new status
	if newStatus == "pending" {
		actions := fmt.Sprintf("[Review Pending Shows](%s/admin)", s.frontendURL)
		fields = append(fields, DiscordEmbedField{Name: "Actions", Value: actions, Inline: false})
	}

	embed := DiscordEmbed{
		Title:       fmt.Sprintf("Show Status Changed: %s", showTitle),
		Description: fmt.Sprintf("%s → %s", oldStatus, newStatus),
		Color:       ColorOrange,
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		Fields:      fields,
	}

	s.enqueue(discordNotice{kind: kindShowStatusChange, embed: embed})
}

// NotifyShowApproved sends a notification when an admin approves a show
func (s *DiscordService) NotifyShowApproved(show *contracts.ShowResponse) {
	if !s.IsConfigured() || show == nil {
		return
	}

	venues := buildVenueList(show.Venues)
	viewLink := fmt.Sprintf("[View on Calendar](%s)", s.frontendURL)

	embed := DiscordEmbed{
		Title:     fmt.Sprintf("Show Approved: %s", show.Title),
		Color:     ColorGreen,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Fields: []DiscordEmbedField{
			{Name: "Show ID", Value: fmt.Sprintf("%d", show.ID), Inline: true},
			{Name: "Event Date", Value: discordShowDate(show), Inline: true},
			{Name: "Venue(s)", Value: venues, Inline: false},
			{Name: "Actions", Value: viewLink, Inline: false},
		},
	}

	s.enqueue(discordNotice{kind: kindShowApproved, embed: embed})
}

// NotifyShowRejected sends a notification when an admin rejects a show
func (s *DiscordService) NotifyShowRejected(show *contracts.ShowResponse, reason string) {
	if !s.IsConfigured() || show == nil {
		return
	}

	venues := buildVenueList(show.Venues)
	adminLink := fmt.Sprintf("[View Admin Panel](%s/admin)", s.frontendURL)

	embed := DiscordEmbed{
		Title:       fmt.Sprintf("Show Rejected: %s", show.Title),
		Description: fmt.Sprintf("Reason: %s", reason),
		Color:       ColorRed,
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		Fields: []DiscordEmbedField{
			{Name: "Show ID", Value: fmt.Sprintf("%d", show.ID), Inline: true},
			{Name: "Event Date", Value: discordShowDate(show), Inline: true},
			{Name: "Venue(s)", Value: venues, Inline: false},
			{Name: "Actions", Value: adminLink, Inline: false},
		},
	}

	s.enqueue(discordNotice{kind: kindShowRejected, embed: embed})
}

// NotifyShowReport sends a notification when a user reports a show issue
func (s *DiscordService) NotifyShowReport(report *communitym.ShowReport, reporterEmail string) {
	if !s.IsConfigured() || report == nil {
		return
	}

	// Format report type for display
	reportTypeDisplay := string(report.ReportType)
	switch report.ReportType {
	case communitym.ShowReportTypeCancelled:
		reportTypeDisplay = "Cancelled"
	case communitym.ShowReportTypeSoldOut:
		reportTypeDisplay = "Sold Out"
	case communitym.ShowReportTypeInaccurate:
		reportTypeDisplay = "Inaccurate Info"
	}

	showTitle := "Unknown Show"
	eventDate := "Unknown Date"
	if report.Show.ID != 0 {
		showTitle = report.Show.Title
		// Date only, so the show row's own state is enough: the report model
		// carries no venue and a date read on the fallback is still the best
		// available answer. The layout is the shared one so every Discord post
		// prints a date the same way.
		eventDate = report.Show.EventDate.
			In(utils.EventLocation(nil, derefString(report.Show.State))).
			Format(discordShowDateLayout)
	}

	fields := []DiscordEmbedField{
		{Name: "Report Type", Value: reportTypeDisplay, Inline: true},
		{Name: "Show", Value: showTitle, Inline: true},
		{Name: "Event Date", Value: eventDate, Inline: true},
		{Name: "Reporter", Value: HashEmail(reporterEmail), Inline: true},
	}

	// Add details if provided
	if report.Details != nil && *report.Details != "" {
		details := *report.Details
		if len(details) > 200 {
			details = details[:197] + "..."
		}
		fields = append(fields, DiscordEmbedField{Name: "Details", Value: details, Inline: false})
	}

	// Add action link
	actions := fmt.Sprintf("[Review Reports](%s/admin?tab=reports)", s.frontendURL)
	fields = append(fields, DiscordEmbedField{Name: "Actions", Value: actions, Inline: false})

	embed := DiscordEmbed{
		Title:     fmt.Sprintf("Show Report: %s", showTitle),
		Color:     ColorOrange,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Fields:    fields,
	}

	s.enqueue(discordNotice{kind: kindShowReport, embed: embed})
}

// NotifyNewVenue sends a notification when a new unverified venue is created
func (s *DiscordService) NotifyNewVenue(venueID uint, venueName, city, state string, address *string, submitterEmail string) {
	if !s.IsConfigured() {
		return
	}

	location := city
	if state != "" {
		location = fmt.Sprintf("%s, %s", city, state)
	}

	fields := []DiscordEmbedField{
		{Name: "Venue ID", Value: fmt.Sprintf("%d", venueID), Inline: true},
		{Name: "Location", Value: location, Inline: true},
		{Name: "Submitted By", Value: HashEmail(submitterEmail), Inline: true},
	}

	if address != nil && *address != "" {
		fields = append(fields, DiscordEmbedField{Name: "Address", Value: *address, Inline: false})
	}

	// Add action link
	actions := fmt.Sprintf("[Review Venues](%s/admin?tab=venues)", s.frontendURL)
	fields = append(fields, DiscordEmbedField{Name: "Actions", Value: actions, Inline: false})

	embed := DiscordEmbed{
		Title:       fmt.Sprintf("New Venue: %s", venueName),
		Description: "Needs verification",
		Color:       ColorPurple,
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		Fields:      fields,
	}

	s.enqueue(discordNotice{kind: kindNewVenue, embed: embed})
}

// NotifyNewRadioShows sends a notification when the periodic discover loop
// finds one or more shows that didn't previously exist for a station.
// Fire-and-forget; silently skipped when Discord isn't configured.
func (s *DiscordService) NotifyNewRadioShows(stationName string, newShowNames []string) {
	if !s.IsConfigured() || len(newShowNames) == 0 {
		return
	}

	// Cap the rendered list so a one-off provider-grid expansion doesn't blow
	// past Discord's embed-field limits. Surface a count tail when truncated.
	const maxShown = 25
	displayed := newShowNames
	tail := ""
	if len(newShowNames) > maxShown {
		displayed = newShowNames[:maxShown]
		tail = fmt.Sprintf("\n…and %d more", len(newShowNames)-maxShown)
	}

	embed := DiscordEmbed{
		Title:       fmt.Sprintf("New Radio Shows: %s", stationName),
		Description: fmt.Sprintf("Discovered %d new show(s)", len(newShowNames)),
		Color:       ColorBlue,
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		Fields: []DiscordEmbedField{
			{Name: "Shows", Value: strings.Join(displayed, "\n") + tail, Inline: false},
		},
	}

	s.enqueue(discordNotice{kind: kindNewRadioShows, embed: embed})
}

// HashEmail masks an email for privacy (e.g., "jo***@example.com")
func HashEmail(email string) string {
	if email == "" {
		return "N/A"
	}

	parts := strings.Split(email, "@")
	if len(parts) != 2 {
		return "N/A"
	}

	local := parts[0]
	domain := parts[1]

	if len(local) <= 2 {
		return local[:1] + "***@" + domain
	}

	return local[:2] + "***@" + domain
}

// buildUserName builds a display name from user fields.
//
// Thin wrapper over the canonical shared.ResolveUserName chain (username →
// first/last → email-prefix → anonymous). The only Discord-specific twist is
// the terminal label: where the canonical chain yields its anonymous sentinel,
// this surface shows "Not provided" to match the embed's other empty-field copy.
func buildUserName(user *authm.User) string {
	name := shared.ResolveUserName(user)
	if name == shared.AnonymousUserName {
		return "Not provided"
	}
	return name
}

// buildVenueList builds a comma-separated list of venue names
func buildVenueList(venues []contracts.VenueResponse) string {
	if len(venues) == 0 {
		return "N/A"
	}

	names := make([]string, len(venues))
	for i, v := range venues {
		names[i] = v.Name
	}

	return strings.Join(names, ", ")
}

// buildArtistList builds a comma-separated list of artist names
func buildArtistList(artists []contracts.ArtistResponse) string {
	if len(artists) == 0 {
		return "N/A"
	}

	names := make([]string, len(artists))
	for i, a := range artists {
		name := a.Name
		if a.IsHeadliner != nil && *a.IsHeadliner {
			name += " (headliner)"
		}
		names[i] = name
	}

	return strings.Join(names, ", ")
}
