package notification

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
)

func stringPtr(s string) *string { return &s }

// =============================================================================
// HELPERS
// =============================================================================

// setupDiscordTest is a configured service posting to a fake Discord that
// answers 204 to everything, on a fake clock.
func setupDiscordTest(t *testing.T) (*DiscordService, chan []byte, *fakeClock) {
	t.Helper()
	h := newDiscordHarness(t, noContent)
	return h.svc, h.payloads, h.clock
}

// waitForPayload returns the next request body the fake Discord received.
func waitForPayload(t *testing.T, ch chan []byte) []byte {
	t.Helper()
	return recvWithin(t, ch, "webhook payload")
}

// assertNoPayload asserts the service took no notice at all: nothing queued,
// no sender started, nothing held and so no burst timer armed. A notice is
// offered or held on the caller's goroutine, so this needs no waiting.
func assertNoPayload(t *testing.T, svc *DiscordService) {
	t.Helper()
	svc.mu.Lock()
	defer svc.mu.Unlock()
	assert.Nil(t, svc.sender, "no sender was started")
	assert.Zero(t, svc.held.count, "no show is held")
}

func parseWebhookPayload(t *testing.T, raw []byte) DiscordWebhookPayload {
	t.Helper()
	var payload DiscordWebhookPayload
	err := json.Unmarshal(raw, &payload)
	require.NoError(t, err, "failed to parse webhook payload JSON")
	return payload
}

// =============================================================================
// Constructor & IsConfigured
// =============================================================================

func TestNewDiscordService_Configured(t *testing.T) {
	cfg := &config.Config{
		Discord: config.DiscordConfig{
			WebhookURL: "https://discord.com/api/webhooks/123/abc",
			Enabled:    true,
		},
		Email: config.EmailConfig{
			FrontendURL: "http://localhost:3000",
		},
	}
	svc := NewDiscordService(cfg)

	assert.True(t, svc.enabled)
	assert.Equal(t, "https://discord.com/api/webhooks/123/abc", svc.webhookURL)
	assert.Equal(t, "http://localhost:3000", svc.frontendURL)
	assert.NotNil(t, svc.httpClient)
}

func TestNewDiscordService_NotConfigured(t *testing.T) {
	cfg := &config.Config{
		Discord: config.DiscordConfig{
			WebhookURL: "",
			Enabled:    false,
		},
	}
	svc := NewDiscordService(cfg)

	assert.False(t, svc.enabled)
	assert.Empty(t, svc.webhookURL)
}

func TestNewDiscordService_DefaultHTTPClient(t *testing.T) {
	cfg := &config.Config{
		Discord: config.DiscordConfig{
			WebhookURL: "https://example.com",
			Enabled:    true,
		},
	}
	svc := NewDiscordService(cfg)

	assert.NotNil(t, svc.httpClient)
	assert.Equal(t, 10*time.Second, svc.httpClient.Timeout)
}

func TestIsConfigured(t *testing.T) {
	tests := []struct {
		name       string
		enabled    bool
		webhookURL string
		want       bool
	}{
		{"enabled with URL", true, "https://example.com", true},
		{"disabled", false, "https://example.com", false},
		{"enabled but empty URL", true, "", false},
		{"disabled and empty URL", false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &DiscordService{enabled: tt.enabled, webhookURL: tt.webhookURL}
			assert.Equal(t, tt.want, svc.IsConfigured())
		})
	}
}

// =============================================================================
// Pure Helpers
// =============================================================================

func TestHashEmail(t *testing.T) {
	tests := []struct {
		name  string
		email string
		want  string
	}{
		{"normal email", "john@example.com", "jo***@example.com"},
		{"short local part", "ab@example.com", "a***@example.com"},
		{"single char local", "a@example.com", "a***@example.com"},
		{"empty string", "", "N/A"},
		{"no at sign", "invalid", "N/A"},
		{"long local part", "longname@domain.org", "lo***@domain.org"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, HashEmail(tt.email))
		})
	}
}

func TestBuildVenueList(t *testing.T) {
	tests := []struct {
		name   string
		venues []contracts.VenueResponse
		want   string
	}{
		{"no venues", nil, "N/A"},
		{"empty slice", []contracts.VenueResponse{}, "N/A"},
		{"one venue", []contracts.VenueResponse{{Name: "The Crescent"}}, "The Crescent"},
		{"multiple venues", []contracts.VenueResponse{{Name: "Venue A"}, {Name: "Venue B"}, {Name: "Venue C"}}, "Venue A, Venue B, Venue C"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, buildVenueList(tt.venues))
		})
	}
}

func TestBuildArtistList(t *testing.T) {
	headliner := true
	notHeadliner := false
	tests := []struct {
		name    string
		artists []contracts.ArtistResponse
		want    string
	}{
		{"no artists", nil, "N/A"},
		{"empty slice", []contracts.ArtistResponse{}, "N/A"},
		{"one artist, no headliner flag", []contracts.ArtistResponse{{Name: "Band"}}, "Band"},
		{"one headliner", []contracts.ArtistResponse{{Name: "Star", IsHeadliner: &headliner}}, "Star (headliner)"},
		{"mixed", []contracts.ArtistResponse{
			{Name: "Headliner", IsHeadliner: &headliner},
			{Name: "Opener", IsHeadliner: &notHeadliner},
		}, "Headliner (headliner), Opener"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, buildArtistList(tt.artists))
		})
	}
}

// =============================================================================
// Sending
// =============================================================================

func TestSend_Success(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	embed := DiscordEmbed{
		Title: "Test Embed",
		Color: ColorBlue,
	}
	svc.enqueue(discordNotice{kind: kindNewUser, embed: embed})

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	require.Len(t, payload.Embeds, 1)
	assert.Equal(t, "Test Embed", payload.Embeds[0].Title)
	assert.Equal(t, ColorBlue, payload.Embeds[0].Color)
}

func TestSend_PayloadStructure(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	embed := DiscordEmbed{
		Title:       "Structured Test",
		Description: "A description",
		Color:       ColorGreen,
		Fields: []DiscordEmbedField{
			{Name: "Field1", Value: "Value1", Inline: true},
		},
		Timestamp: "2026-01-15T12:00:00Z",
	}
	svc.enqueue(discordNotice{kind: kindNewUser, embed: embed})

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	require.Len(t, payload.Embeds, 1)
	e := payload.Embeds[0]
	assert.Equal(t, "Structured Test", e.Title)
	assert.Equal(t, "A description", e.Description)
	assert.Equal(t, ColorGreen, e.Color)
	require.Len(t, e.Fields, 1)
	assert.Equal(t, "Field1", e.Fields[0].Name)
	assert.Equal(t, "Value1", e.Fields[0].Value)
	assert.True(t, e.Fields[0].Inline)
	assert.Equal(t, "2026-01-15T12:00:00Z", e.Timestamp)
}

// =============================================================================
// Notification Methods
// =============================================================================

// The new-account notice names the account by its ID and carries nothing
// else: the whole request body is compared, so no other key can ride along.
func TestNotifyNewUser_SendsTheIDAlone(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	svc.NotifyNewUser(42)

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	require.Len(t, payload.Embeds, 1)
	stamp := payload.Embeds[0].Timestamp
	_, err := time.Parse(time.RFC3339, stamp)
	require.NoError(t, err)
	assert.JSONEq(t, `{"embeds":[{
		"title":"New User Registration",
		"color":`+strconv.Itoa(ColorGreen)+`,
		"fields":[{"name":"User ID","value":"42","inline":true}],
		"timestamp":"`+stamp+`"
	}]}`, string(raw))
}

func TestNotifyNewUser_NotConfigured(t *testing.T) {
	svc := &DiscordService{enabled: false}

	svc.NotifyNewUser(1)
	assertNoPayload(t, svc)
}

// accountMarker is in every name and address of the accounts the notice
// fixtures carry, so a notice body that quotes any of them is caught.
const accountMarker = "zyxmarker"

func markedAccount(role string) *authm.User {
	email := accountMarker + "-" + role + "@example.com"
	first, last, username := accountMarker+"First", accountMarker+"Last", accountMarker+role
	return &authm.User{ID: 501, Email: &email, FirstName: &first, LastName: &last, Username: &username}
}

// creditedShow is show with its submitter's public credit filled in.
func creditedShow(show *contracts.ShowResponse) *contracts.ShowResponse {
	id := uint(501)
	name, username := accountMarker+"First "+accountMarker+"Last", accountMarker+"submitter"
	show.SubmittedBy, show.SubmittedByName, show.SubmittedByUsername = &id, &name, &username
	return show
}

// Every notice kind's field names, in order, and a whole request body that
// carries no name or address of an account its arguments relate to. Privacy
// section 4.6 describes what these notices contain.
func TestNoticeFieldNames(t *testing.T) {
	details := "Doors moved to 9"
	address := "123 Main St"

	cases := []struct {
		name string
		send func(svc *DiscordService, clk *fakeClock)
		want []string
	}{
		{"new account", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyNewUser(1)
		}, []string{"User ID"}},
		{"new show posted alone", func(svc *DiscordService, clk *fakeClock) {
			svc.NotifyNewShow(creditedShow(approvedShow(1, "Band")))
			clk.Advance(showBurstQuietWindow)
		}, []string{"Show ID", "Status", "Venue(s)", "Artist(s)"}},
		{"new pending show", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyNewShow(creditedShow(pendingShow(2)))
		}, []string{"Show ID", "Status", "Venue(s)", "Artist(s)", "Actions"}},
		{"burst summary", func(svc *DiscordService, clk *fakeClock) {
			svc.NotifyNewShow(creditedShow(approvedShow(3, "Band")))
			svc.NotifyNewShow(creditedShow(approvedShow(4, "Band")))
			clk.Advance(showBurstQuietWindow)
		}, nil},
		{"show status change to pending", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyShowStatusChange("Show 5", 5, "approved", "pending")
		}, []string{"Show ID", "Actions"}},
		{"show status change to another status", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyShowStatusChange("Show 5", 5, "pending", "private")
		}, []string{"Show ID"}},
		{"show approved", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyShowApproved(creditedShow(approvedShow(6, "Band")))
		}, []string{"Show ID", "Event Date", "Venue(s)", "Actions"}},
		{"show rejected", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyShowRejected(creditedShow(approvedShow(7, "Band")), "Duplicate")
		}, []string{"Show ID", "Event Date", "Venue(s)", "Actions"}},
		{"show report with details", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyShowReport(inaccurateReport(&details))
		}, []string{"Report Type", "Show", "Event Date", "Details", "Actions"}},
		{"show report without details", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyShowReport(inaccurateReport(nil))
		}, []string{"Report Type", "Show", "Event Date", "Actions"}},
		{"new venue with address", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyNewVenue(8, "New Club", "Phoenix", "AZ", &address)
		}, []string{"Venue ID", "Location", "Address", "Actions"}},
		{"new venue without address", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyNewVenue(8, "New Club", "Phoenix", "AZ", nil)
		}, []string{"Venue ID", "Location", "Actions"}},
		{"new radio shows", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifyNewRadioShows("WFMU", []string{"Three Chord Monte"})
		}, []string{"Shows"}},
		{"sentry problem", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifySentryProblem(SentryProblem{Kind: SentryProblemNew, ProjectSlug: "go-http", ShortID: "GO-HTTP-8",
				Level: "error", EventsLastHour: 3, Permalink: "https://psychic-homily.sentry.io/issues/1/"})
		}, []string{"Project", "Sentry ID", "Level", "Seen", "Open in Sentry"}},
		{"sentry could not be read", func(svc *DiscordService, _ *fakeClock) {
			svc.NotifySentryUnreadable("401", time.Date(2026, 12, 19, 16, 21, 0, 0, time.UTC))
		}, []string{"Status", "Since"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, payloads, clk := setupDiscordTest(t)

			tc.send(svc, clk)

			raw := waitForPayload(t, payloads)
			payload := parseWebhookPayload(t, raw)
			require.Len(t, payload.Embeds, 1)
			var names []string
			for _, f := range payload.Embeds[0].Fields {
				names = append(names, f.Name)
			}
			assert.Equal(t, tc.want, names)
			body := strings.ToLower(string(raw))
			assert.NotContains(t, body, accountMarker)
			assert.NotContains(t, body, "@example.com")
		})
	}
}

func TestNotifyNewShow_Success(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)
	headliner := true
	show := &contracts.ShowResponse{
		ID:        10,
		Title:     "Rock Night",
		EventDate: time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC),
		Status:    "pending",
		Venues:    []contracts.VenueResponse{{Name: "Valley Bar"}},
		Artists:   []contracts.ArtistResponse{{Name: "The Band", IsHeadliner: &headliner}},
	}

	svc.NotifyNewShow(show)

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	require.Len(t, payload.Embeds, 1)
	assert.Contains(t, payload.Embeds[0].Title, "Rock Night")
	assert.Equal(t, ColorBlue, payload.Embeds[0].Color)
	// Pending shows should have action link
	hasActions := false
	for _, f := range payload.Embeds[0].Fields {
		if f.Name == "Actions" {
			hasActions = true
			assert.Contains(t, f.Value, "/admin")
		}
	}
	assert.True(t, hasActions, "pending show should have actions field")
}

// The new-show embed is the one Discord surface that names an hour, so it is
// the one that has to stop when the zone behind that hour is the Arizona
// fallback. The date survives; the room and the bill are unaffected.
func TestNotifyNewShow_UnresolvedZoneWithholdsTheClock(t *testing.T) {
	at := time.Date(2026, 7, 16, 3, 0, 0, 0, time.UTC)

	t.Run("zone the site cannot name", func(t *testing.T) {
		svc, payloads, clk := setupDiscordTest(t)
		svc.NotifyNewShow(&contracts.ShowResponse{
			ID:        11,
			Title:     "Windmill Night",
			EventDate: at,
			Status:    "approved",
			Venues:    []contracts.VenueResponse{{Name: "The Windmill", City: "London", State: "England"}},
		})
		clk.Advance(showBurstQuietWindow)

		payload := parseWebhookPayload(t, waitForPayload(t, payloads))
		require.Len(t, payload.Embeds, 1)
		assert.Equal(t, "Event Date: Jul 15, 2026", payload.Embeds[0].Description)
	})

	t.Run("state map still names one", func(t *testing.T) {
		svc, payloads, clk := setupDiscordTest(t)
		svc.NotifyNewShow(&contracts.ShowResponse{
			ID:        12,
			Title:     "Rebel Night",
			EventDate: at,
			Status:    "approved",
			Venues:    []contracts.VenueResponse{{Name: "The Rebel Lounge", City: "Phoenix", State: "AZ"}},
		})
		clk.Advance(showBurstQuietWindow)

		payload := parseWebhookPayload(t, waitForPayload(t, payloads))
		require.Len(t, payload.Embeds, 1)
		assert.Equal(t, "Event Date: Jul 15, 2026 8:00 PM", payload.Embeds[0].Description)
	})
}

func TestNotifyNewShow_NotConfigured(t *testing.T) {
	svc := &DiscordService{enabled: false}

	svc.NotifyNewShow(&contracts.ShowResponse{})
	assertNoPayload(t, svc)
}

func TestNotifyNewShow_NilShow(t *testing.T) {
	svc, _, _ := setupDiscordTest(t)

	svc.NotifyNewShow(nil)
	assertNoPayload(t, svc)
}

func TestNotifyShowApproved_Success(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)
	show := &contracts.ShowResponse{
		ID:        20,
		Title:     "Approved Gig",
		EventDate: time.Date(2026, 8, 1, 20, 0, 0, 0, time.UTC),
		Venues:    []contracts.VenueResponse{{Name: "Main Stage"}},
	}

	svc.NotifyShowApproved(show)

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	assert.Contains(t, payload.Embeds[0].Title, "Approved")
	assert.Equal(t, ColorGreen, payload.Embeds[0].Color)
}

func TestNotifyShowApproved_NotConfigured(t *testing.T) {
	svc := &DiscordService{enabled: false}

	svc.NotifyShowApproved(&contracts.ShowResponse{})
	assertNoPayload(t, svc)
}

func TestNotifyShowApproved_NilShow(t *testing.T) {
	svc, _, _ := setupDiscordTest(t)

	svc.NotifyShowApproved(nil)
	assertNoPayload(t, svc)
}

func TestNotifyShowRejected_Success(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)
	show := &contracts.ShowResponse{
		ID:        30,
		Title:     "Bad Show",
		EventDate: time.Date(2026, 9, 1, 20, 0, 0, 0, time.UTC),
		Venues:    []contracts.VenueResponse{{Name: "Some Venue"}},
	}

	svc.NotifyShowRejected(show, "Duplicate listing")

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	assert.Contains(t, payload.Embeds[0].Title, "Rejected")
	assert.Contains(t, payload.Embeds[0].Description, "Duplicate listing")
	assert.Equal(t, ColorRed, payload.Embeds[0].Color)
}

func TestNotifyShowRejected_NotConfigured(t *testing.T) {
	svc := &DiscordService{enabled: false}

	svc.NotifyShowRejected(&contracts.ShowResponse{}, "reason")
	assertNoPayload(t, svc)
}

func TestNotifyShowRejected_NilShow(t *testing.T) {
	svc, _, _ := setupDiscordTest(t)

	svc.NotifyShowRejected(nil, "reason")
	assertNoPayload(t, svc)
}

func TestNotifyShowStatusChange_Success(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	svc.NotifyShowStatusChange("Test Show", 5, "approved", "pending")

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	assert.Contains(t, payload.Embeds[0].Title, "Status Changed")
	assert.Contains(t, payload.Embeds[0].Description, "approved → pending")
	assert.Equal(t, ColorOrange, payload.Embeds[0].Color)
	// Pending status should have action link
	hasActions := false
	for _, f := range payload.Embeds[0].Fields {
		if f.Name == "Actions" {
			hasActions = true
		}
	}
	assert.True(t, hasActions)
}

func TestNotifyShowStatusChange_NotConfigured(t *testing.T) {
	svc := &DiscordService{enabled: false}

	svc.NotifyShowStatusChange("Test", 1, "a", "b")
	assertNoPayload(t, svc)
}

func TestNotifyShowStatusChange_NonPendingNoActions(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	svc.NotifyShowStatusChange("Test Show", 5, "pending", "approved")

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	for _, f := range payload.Embeds[0].Fields {
		assert.NotEqual(t, "Actions", f.Name, "approved status should not have actions field")
	}
}

// inaccurateReport is the notice for an "inaccurate" report of show 99,
// "Reported Show", built from a report row whose reporter and reviewer are
// marked accounts.
func inaccurateReport(details *string) contracts.ShowReportNotice {
	report := &communitym.ShowReport{
		ReportType: communitym.ShowReportTypeInaccurate,
		Details:    details,
		Show: catalogm.Show{
			Title:     "Reported Show",
			EventDate: time.Date(2026, 10, 1, 20, 0, 0, 0, time.UTC),
		},
		Reporter: markedAccount("reporter"),
		Reviewer: markedAccount("reviewer"),
	}
	report.Show.ID = 99
	return contracts.NewShowReportNotice(report)
}

func TestNotifyShowReport_Success(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)
	details := "Wrong date listed"

	svc.NotifyShowReport(inaccurateReport(&details))

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	assert.Contains(t, payload.Embeds[0].Title, "Reported Show")
	assert.Equal(t, ColorOrange, payload.Embeds[0].Color)
	// Check fields
	var reportType, detailsField string
	for _, f := range payload.Embeds[0].Fields {
		if f.Name == "Report Type" {
			reportType = f.Value
		}
		if f.Name == "Details" {
			detailsField = f.Value
		}
	}
	assert.Equal(t, "Inaccurate Info", reportType)
	assert.Equal(t, "Wrong date listed", detailsField)
}

func TestNotifyShowReport_NotConfigured(t *testing.T) {
	svc := &DiscordService{enabled: false}

	svc.NotifyShowReport(contracts.ShowReportNotice{})
	assertNoPayload(t, svc)
}

func TestNotifyShowReport_LongDetails(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)
	longDetails := strings.Repeat("x", 250)

	svc.NotifyShowReport(contracts.ShowReportNotice{
		ReportType: communitym.ShowReportTypeCancelled,
		Details:    &longDetails,
		ShowID:     1,
		ShowTitle:  "Test",
	})

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	assert.Equal(t, strings.Repeat("x", 197)+"...", fieldValue(payload.Embeds[0], "Details"))
}

func TestNotifyNewVenue_Success(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)
	addr := "123 Main St"

	svc.NotifyNewVenue(50, "New Club", "Phoenix", "AZ", &addr)

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	assert.Contains(t, payload.Embeds[0].Title, "New Club")
	assert.Equal(t, "Needs verification", payload.Embeds[0].Description)
	assert.Equal(t, ColorPurple, payload.Embeds[0].Color)
	// Check location field
	var location, address string
	for _, f := range payload.Embeds[0].Fields {
		if f.Name == "Location" {
			location = f.Value
		}
		if f.Name == "Address" {
			address = f.Value
		}
	}
	assert.Equal(t, "Phoenix, AZ", location)
	assert.Equal(t, "123 Main St", address)
}

func TestNotifyNewVenue_NotConfigured(t *testing.T) {
	svc := &DiscordService{enabled: false}

	svc.NotifyNewVenue(1, "V", "C", "S", nil)
	assertNoPayload(t, svc)
}

func TestNotifyNewVenue_NoAddress(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	svc.NotifyNewVenue(50, "No Addr Club", "Phoenix", "AZ", nil)

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	for _, f := range payload.Embeds[0].Fields {
		assert.NotEqual(t, "Address", f.Name, "should not have address field when nil")
	}
}

func TestNotifyNewVenue_CityOnly(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	svc.NotifyNewVenue(50, "City Club", "Phoenix", "", nil)

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	for _, f := range payload.Embeds[0].Fields {
		if f.Name == "Location" {
			assert.Equal(t, "Phoenix", f.Value) // No state means no comma
		}
	}
}

// =============================================================================
// NotifyNewRadioShows (PSY-671)
// =============================================================================

func TestNotifyNewRadioShows_Success(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	svc.NotifyNewRadioShows("WFMU", []string{"Three Chord Monte", "Bodega Pop", "Downtown Soulville"})

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	require.Len(t, payload.Embeds, 1)
	e := payload.Embeds[0]
	assert.Equal(t, "New Radio Shows: WFMU", e.Title)
	assert.Equal(t, "Discovered 3 new show(s)", e.Description)
	assert.Equal(t, ColorBlue, e.Color)
	require.Len(t, e.Fields, 1)
	assert.Equal(t, "Shows", e.Fields[0].Name)
	assert.Contains(t, e.Fields[0].Value, "Three Chord Monte")
	assert.Contains(t, e.Fields[0].Value, "Bodega Pop")
	assert.Contains(t, e.Fields[0].Value, "Downtown Soulville")
}

func TestNotifyNewRadioShows_EmptyList(t *testing.T) {
	svc, _, _ := setupDiscordTest(t)

	svc.NotifyNewRadioShows("WFMU", []string{})

	assertNoPayload(t, svc)
}

func TestNotifyNewRadioShows_NotConfigured(t *testing.T) {
	svc := &DiscordService{enabled: false}

	svc.NotifyNewRadioShows("WFMU", []string{"Show A"})
	assertNoPayload(t, svc)
}

func TestNotifyNewRadioShows_CapsAtTwentyFive(t *testing.T) {
	svc, payloads, _ := setupDiscordTest(t)

	names := make([]string, 30)
	for i := range names {
		names[i] = "Show " + string(rune('A'+i%26))
	}

	svc.NotifyNewRadioShows("WFMU", names)

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	require.Len(t, payload.Embeds, 1)
	value := payload.Embeds[0].Fields[0].Value
	assert.Contains(t, value, "…and 5 more")
	assert.Equal(t, "Discovered 30 new show(s)", payload.Embeds[0].Description)
}

// TestNotifyNewShow_RendersEventTimeInVenueTimezone is the regression for PSY-996:
// an 8 PM Central show (stored as 01:00Z the next day) must render in venue-local
// time, not the raw UTC instant ("Jul 10, 2026 1:00 AM").
func TestNotifyNewShow_RendersEventTimeInVenueTimezone(t *testing.T) {
	svc, payloads, clk := setupDiscordTest(t)
	chicago := "America/Chicago"
	show := &contracts.ShowResponse{
		ID:        68,
		Title:     "Snooper",
		EventDate: time.Date(2026, 7, 10, 1, 0, 0, 0, time.UTC), // 8 PM CDT on Jul 9
		Status:    "approved",
		// State and Timezone deliberately disagree (NY=Eastern vs Chicago=Central)
		// so the assertion proves venue.Timezone wins over the state fallback:
		// 01:00Z is 8 PM in Chicago but 9 PM in New York.
		Venues: []contracts.VenueResponse{{Name: "Gremlin", City: "McAllen", State: "NY", Timezone: &chicago}},
	}

	svc.NotifyNewShow(show)
	clk.Advance(showBurstQuietWindow)

	raw := waitForPayload(t, payloads)
	payload := parseWebhookPayload(t, raw)
	require.Len(t, payload.Embeds, 1)
	assert.Contains(t, payload.Embeds[0].Description, "Jul 9, 2026 8:00 PM")
	assert.NotContains(t, payload.Embeds[0].Description, "1:00 AM")
}
