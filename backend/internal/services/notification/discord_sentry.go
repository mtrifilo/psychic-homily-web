package notification

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// SentryProblemKind says which of the three Sentry problem notices to send.
type SentryProblemKind int

const (
	// SentryProblemNew is a problem announced for the first time.
	SentryProblemNew SentryProblemKind = iota + 1
	// SentryProblemBack is a resolved problem that came back.
	SentryProblemBack
	// SentryProblemSpiking is a known problem happening far more often.
	SentryProblemSpiking
)

// SentryProblem is everything a Sentry problem notice is built from: Sentry's
// identifiers, a count and the issue's link. It has no field for an issue's
// title, message, culprit, tags or any event value, so none of them can reach
// a notice.
type SentryProblem struct {
	Kind        SentryProblemKind
	ProjectSlug string
	ShortID     string
	Level       string
	// EventsLastHour is the issue's event count over the trailing hour.
	EventsLastHour int
	// Permalink is the issue's link as Sentry gave it. It is sent only when
	// sentryLink accepts it.
	Permalink string
}

// The notice titles, field names and project names are the owner's approved
// wording; TestSentryProblemNotice pins each one.
const (
	sentryTitleNew        = "New problem on the site"
	sentryTitleBack       = "A resolved problem is back"
	sentryTitleSpiking    = "A problem is spiking"
	sentryTitleUnreadable = "Sentry could not be read"

	sentryFieldProject = "Project"
	sentryFieldShortID = "Sentry ID"
	sentryFieldLevel   = "Level"
	sentryFieldSeen    = "Seen"
	// sentryFieldLink is the last field: an embed has no line after its
	// fields, so the link line is a field of its own.
	sentryFieldLink = "Open in Sentry"

	sentryFieldStatus = "Status"
	sentryFieldSince  = "Since"
)

// sentrySinceLayout is the approved form of the Since field, as in
// "19 Dec 2026, 16:05 UTC". The value is always formatted in UTC.
const sentrySinceLayout = "2 Jan 2006, 15:04 UTC"

// sentryProjectNames are the display names of the projects the owner named.
// Any other slug is shown as the slug alone.
var sentryProjectNames = map[string]string{
	"nextjs-frontend": "Website (nextjs-frontend)",
	"go-http":         "API (go-http)",
}

// sentryLinkMaxLen bounds the link sent. Sentry's issue permalinks are well
// under it.
const sentryLinkMaxLen = 512

var sentryNoticeKinds = map[SentryProblemKind]struct {
	kind  noticeKind
	title string
	color int
}{
	SentryProblemNew:     {kindSentryNew, sentryTitleNew, ColorRed},
	SentryProblemBack:    {kindSentryBack, sentryTitleBack, ColorRed},
	SentryProblemSpiking: {kindSentrySpiking, sentryTitleSpiking, ColorOrange},
}

// NotifySentryProblem sends one Sentry problem notice. A kind it does not
// know sends nothing.
func (s *DiscordService) NotifySentryProblem(p SentryProblem) {
	if !s.IsConfigured() {
		return
	}
	k, ok := sentryNoticeKinds[p.Kind]
	if !ok {
		return
	}
	s.enqueue(discordNotice{kind: k.kind, embed: sentryProblemEmbed(k.title, k.color, p, time.Now())})
}

// sentryProblemEmbed builds a problem notice: the four approved fields, then
// the link field when the link is Sentry's.
func sentryProblemEmbed(title string, color int, p SentryProblem, now time.Time) DiscordEmbed {
	fields := []DiscordEmbedField{
		{Name: sentryFieldProject, Value: sentryProjectName(p.ProjectSlug)},
		{Name: sentryFieldShortID, Value: p.ShortID},
		{Name: sentryFieldLevel, Value: p.Level},
		{Name: sentryFieldSeen, Value: sentrySeen(p.EventsLastHour)},
	}
	if link, ok := sentryLink(p.Permalink); ok {
		fields = append(fields, DiscordEmbedField{Name: sentryFieldLink, Value: link})
	}
	return DiscordEmbed{
		Title:     title,
		Color:     color,
		Timestamp: now.UTC().Format(time.RFC3339),
		Fields:    fields,
	}
}

// NotifySentryUnreadable sends the notice that Sentry's API refused or failed
// a read. status is the answer's HTTP status as digits, such as "401", or a
// short fixed description when there was none; since is when the reads
// started failing.
func (s *DiscordService) NotifySentryUnreadable(status string, since time.Time) {
	if !s.IsConfigured() {
		return
	}
	s.enqueue(discordNotice{kind: kindSentryUnreadable, embed: sentryUnreadableEmbed(status, since, time.Now())})
}

func sentryUnreadableEmbed(status string, since, now time.Time) DiscordEmbed {
	return DiscordEmbed{
		Title:     sentryTitleUnreadable,
		Color:     ColorOrange,
		Timestamp: now.UTC().Format(time.RFC3339),
		Fields: []DiscordEmbedField{
			{Name: sentryFieldStatus, Value: status},
			{Name: sentryFieldSince, Value: since.UTC().Format(sentrySinceLayout)},
		},
	}
}

func sentryProjectName(slug string) string {
	if name, ok := sentryProjectNames[slug]; ok {
		return name
	}
	return slug
}

// sentrySeen is the Seen field's value.
func sentrySeen(n int) string {
	if n == 1 {
		return "1 time in the last hour"
	}
	return fmt.Sprintf("%d times in the last hour", n)
}

// sentryLink returns raw, re-serialized, when it is an https URL on sentry.io
// or one of its subdomains, with no user info, no port and no character that
// could start Markdown or a new line. Nothing is ever fetched from it.
func sentryLink(raw string) (string, bool) {
	if raw == "" || len(raw) > sentryLinkMaxLen || strings.ContainsAny(raw, " <>()[]*`|\\\"'\r\n\t") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Opaque != "" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host != "sentry.io" && !strings.HasSuffix(host, ".sentry.io") {
		return "", false
	}
	return u.String(), true
}
