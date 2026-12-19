package notification

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each problem notice's whole request body: the approved title, the four
// approved fields in order, then the link as a last field named "Open in
// Sentry", since an embed has no line after its fields.
func TestSentryProblemNotice(t *testing.T) {
	cases := []struct {
		name  string
		p     SentryProblem
		title string
		color int
		want  string
	}{
		{"new", SentryProblem{Kind: SentryProblemNew, ProjectSlug: "nextjs-frontend", ShortID: "NEXTJS-FRONTEND-2C",
			Level: "error", EventsLastHour: 12, Permalink: "https://psychic-homily.sentry.io/issues/4100000001/"},
			"New problem on the site", ColorRed,
			`[{"name":"Project","value":"Website (nextjs-frontend)"},
			  {"name":"Sentry ID","value":"NEXTJS-FRONTEND-2C"},
			  {"name":"Level","value":"error"},
			  {"name":"Seen","value":"12 times in the last hour"},
			  {"name":"Open in Sentry","value":"https://psychic-homily.sentry.io/issues/4100000001/"}]`},
		{"back", SentryProblem{Kind: SentryProblemBack, ProjectSlug: "go-http", ShortID: "GO-HTTP-8",
			Level: "warning", EventsLastHour: 1, Permalink: "https://sentry.io/organizations/psychic-homily/issues/4100000002/"},
			"A resolved problem is back", ColorRed,
			`[{"name":"Project","value":"API (go-http)"},
			  {"name":"Sentry ID","value":"GO-HTTP-8"},
			  {"name":"Level","value":"warning"},
			  {"name":"Seen","value":"1 time in the last hour"},
			  {"name":"Open in Sentry","value":"https://sentry.io/organizations/psychic-homily/issues/4100000002/"}]`},
		{"spiking, another project, no usable link", SentryProblem{Kind: SentryProblemSpiking, ProjectSlug: "ios-app",
			ShortID: "IOS-APP-P", Level: "fatal", EventsLastHour: 0, Permalink: "https://evil.example/sentry.io"},
			"A problem is spiking", ColorOrange,
			`[{"name":"Project","value":"ios-app"},
			  {"name":"Sentry ID","value":"IOS-APP-P"},
			  {"name":"Level","value":"fatal"},
			  {"name":"Seen","value":"0 times in the last hour"}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, payloads, _ := setupDiscordTest(t)

			svc.NotifySentryProblem(tc.p)

			raw := waitForPayload(t, payloads)
			payload := parseWebhookPayload(t, raw)
			require.Len(t, payload.Embeds, 1)
			stamp := payload.Embeds[0].Timestamp
			_, err := time.Parse(time.RFC3339, stamp)
			require.NoError(t, err)
			assert.JSONEq(t, `{"embeds":[{"title":"`+tc.title+`","color":`+strconv.Itoa(tc.color)+
				`,"fields":`+tc.want+`,"timestamp":"`+stamp+`"}]}`, string(raw))
		})
	}
}

func TestSentryUnreadableNotice(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	// A zone other than UTC proves the field is written in UTC.
	since := time.Date(2026, 12, 9, 9, 5, 59, 0, time.FixedZone("MST", -7*3600))
	svc.NotifySentryUnreadable("401", since)

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	require.Len(t, payload.Embeds, 1)
	stamp := payload.Embeds[0].Timestamp
	assert.JSONEq(t, `{"embeds":[{"title":"Sentry could not be read","color":`+strconv.Itoa(ColorOrange)+`,
		"fields":[{"name":"Status","value":"401"},{"name":"Since","value":"9 Dec 2026, 16:05 UTC"}],
		"timestamp":"`+stamp+`"}]}`, string(raw))
}

func TestSentryNotices_NotConfiguredOrUnknownKind(t *testing.T) {
	off := &DiscordService{enabled: false}
	off.NotifySentryProblem(SentryProblem{Kind: SentryProblemNew, ProjectSlug: "go-http", ShortID: "GO-HTTP-1", Level: "error"})
	off.NotifySentryUnreadable("500", time.Now())
	assertNoPayload(t, off)

	svc, _, _ := setupDiscordTest(t)
	svc.NotifySentryProblem(SentryProblem{Kind: 0, ProjectSlug: "go-http", ShortID: "GO-HTTP-1", Level: "error"})
	assertNoPayload(t, svc)
}

// The link is sent only when it is an https URL on sentry.io or one of its
// subdomains.
func TestSentryLink(t *testing.T) {
	cases := []struct {
		raw string
		ok  bool
	}{
		{"https://psychic-homily.sentry.io/issues/4100000001/", true},
		{"https://sentry.io/organizations/psychic-homily/issues/4100000001/", true},
		{"https://US.Sentry.IO/issues/1/", true},
		{"http://psychic-homily.sentry.io/issues/1/", false},
		{"https://evilsentry.io/issues/1/", false},
		{"https://sentry.io.evil.example/issues/1/", false},
		{"https://evil.example/?x=sentry.io", false},
		{"https://sentry.io@evil.example/issues/1/", false},
		{"https://user@sentry.io/issues/1/", false},
		{"https://sentry.io:8443/issues/1/", false},
		{"https://sentry.io/issues/1/) [click](https://evil.example", false},
		{"https://sentry.io/issues/1/\nnext line", false},
		{"javascript:alert(1)", false},
		{"//sentry.io/issues/1/", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			_, ok := sentryLink(tc.raw)
			assert.Equal(t, tc.ok, ok)
		})
	}
}
