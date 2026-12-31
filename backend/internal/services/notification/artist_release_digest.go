package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/lib/pq"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/services/shared"
)

// Artist new-release weekly roundups: a coalesced alert loop whose batch is
// keyed on the RECIPIENT rather than on a catalogue entity.
//
// Accrual is per (artist, release), in services/catalog
// (enqueueArtistReleaseAlerts), and resolves nothing. Delivery is per
// (user, week): one flush pass over a closed week resolves followers,
// preferences and the message once across every artist in it.
//
// The bucket is the schedule. A week is flushed only once it is over (the week
// hold is measured from the bucket's Monday, not from its last member), because
// the claim is per (user, week) and an early flush would never email what landed
// later in the week.
//
// Accrual writes the current, still-open week, so a member reaches an
// already-delivered week only when its accrual commits after the flush read
// (a commit straddling Monday 00:00 UTC) or an artist merge moves it. The flush
// then re-resolves that week and the inbox row grows. The UNIQUE claim (uq_notification_log_artist_release_digest
// with ON CONFLICT DO NOTHING) is the exactly-once guarantee, and the loser of a
// concurrent tick claims and sends nothing. dispatched_at is bookkeeping.
//
// No cross-system dedup: nothing else notifies about a release. If something
// does, build a shared predicate like notifiedAboutShow; never add this
// discriminator to showAlertEntityTypes, because its entity_id is a USER id.
//
// No self-exclusion: releases have no submitted_by. Release data is not all
// admin-curated: the MusicBrainz discography importer creates releases from
// third-party data, so titles and years are untrusted text.
//
// No scope axis for releases: engagement.followAlertHasScopeAxis("artist",
// "releases") is false, and this file must not invent one.
//
// Accrual and the flush both fence on catalogm.ReleaseAnnounceable, which keeps
// a back-catalogue ingest from being announced as new music.

// ──────────────────────────────────────────────
// Types
// ──────────────────────────────────────────────

// releaseDigestRelease is one announceable member of a week, with the fields the
// email and the inbox row need.
type releaseDigestRelease struct {
	ReleaseID   uint
	ArtistID    uint
	ArtistName  string
	Title       string
	ReleaseType string
	ReleaseDate *string
	ReleaseYear *int
	URL         string
}

// releaseDigestWeek is one resolved week: its bucket and the members still worth
// announcing.
type releaseDigestWeek struct {
	week     string
	releases []releaseDigestRelease
	// resolved is every member this flush read, announceable or not.
	resolved []weeklyBatchMember
}

// artistIDs returns the distinct credited artists in this week's announceable
// members, which is the input to the follower query.
func (w *releaseDigestWeek) artistIDs() []uint {
	ids := make([]uint, 0, len(w.releases))
	for _, r := range w.releases {
		ids = append(ids, r.ArtistID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// releaseDigestRecipient is what one user receives for one week: the channels
// their follows enable, and the releases those follows entitle them to.
type releaseDigestRecipient struct {
	userID   uint
	inApp    bool
	email    bool
	releases []releaseDigestRelease
}

// delivers reports whether this recipient has anything to receive.
func (r releaseDigestRecipient) delivers() bool {
	return len(r.releases) > 0 && (r.inApp || r.email)
}

// releaseDigestArtistGroup is one artist's records inside a roundup; the email
// renders one group per artist.
type releaseDigestArtistGroup struct {
	ArtistName string
	Releases   []releaseDigestRelease
}

// groupReleasesByArtist folds a recipient's releases into per-artist groups,
// preserving the caller's ordering for both the groups and the records inside
// them.
func groupReleasesByArtist(releases []releaseDigestRelease) []releaseDigestArtistGroup {
	groups := make([]releaseDigestArtistGroup, 0, len(releases))
	index := make(map[uint]int, len(releases))
	for _, rel := range releases {
		at, ok := index[rel.ArtistID]
		if !ok {
			index[rel.ArtistID] = len(groups)
			groups = append(groups, releaseDigestArtistGroup{ArtistName: rel.ArtistName})
			at = len(groups) - 1
		}
		groups[at].Releases = append(groups[at].Releases, rel)
	}
	return groups
}

// ──────────────────────────────────────────────
// Flush
// ──────────────────────────────────────────────

// artistReleaseBatch is where the followed artists' releases accrue.
var artistReleaseBatch = weeklyBatch{
	table:         "artist_release_alert_batch",
	subjectColumn: "artist_id",
	name:          "release-digest",
	audience:      "its followers",
}

// FlushArtistReleaseDigests resolves and delivers every week that has closed,
// returning how many weeks it retired.
func (s *NotificationFilterService) FlushArtistReleaseDigests(
	ctx context.Context,
	limit int,
	weekHold, maxAge time.Duration,
) int {
	return s.flushWeeklyBatch(ctx, artistReleaseBatch, limit, weekHold, maxAge,
		func(ctx context.Context, week string) ([]weeklyBatchMember, error) {
			batch, err := s.loadReleaseDigestWeek(week)
			if err != nil {
				return nil, err
			}
			return batch.resolved, s.deliverReleaseDigestWeek(ctx, batch)
		})
}

// loadReleaseDigestWeek reads a week's members and the ones still worth
// announcing.
func (s *NotificationFilterService) loadReleaseDigestWeek(week string) (*releaseDigestWeek, error) {
	// Every member row in the week, read without a time bound: the dispatch
	// stamp is bounded by the resolved member set, never by a clock. Accrual
	// stamps created_at before its INSERT commits, so a row can become visible
	// after a watermark while carrying an earlier created_at, and a clock bound
	// would retire it unread.
	var rows []struct {
		ArtistID    uint      `gorm:"column:artist_id"`
		ArtistName  string    `gorm:"column:artist_name"`
		ReleaseID   uint      `gorm:"column:release_id"`
		Title       string    `gorm:"column:title"`
		Slug        *string   `gorm:"column:slug"`
		ReleaseType string    `gorm:"column:release_type"`
		ReleaseDate *string   `gorm:"column:release_date"`
		ReleaseYear *int      `gorm:"column:release_year"`
		AccruedAt   time.Time `gorm:"column:accrued_at"`
		Credited    bool      `gorm:"column:credited"`
	}
	err := s.db.Raw(`
		SELECT b.artist_id, a.name AS artist_name, b.release_id,
		       r.title, r.slug, r.release_type,
		       to_char(r.release_date, 'YYYY-MM-DD') AS release_date,
		       r.release_year, b.created_at AS accrued_at,
		       bool_or(ar.release_id IS NOT NULL) AS credited
		FROM artist_release_alert_batch b
		JOIN releases r ON r.id = b.release_id
		JOIN artists a ON a.id = b.artist_id
		-- The credit is read from the CURRENT artist_releases rows: a batch row
		-- outlives a removed credit, and must be read (and retired) all the same.
		LEFT JOIN artist_releases ar ON ar.artist_id = b.artist_id AND ar.release_id = b.release_id
		WHERE b.alert_week = ?::date
		GROUP BY b.artist_id, a.name, b.release_id, r.title, r.slug,
		         r.release_type, r.release_date, r.release_year, b.created_at
		ORDER BY a.name ASC, b.artist_id ASC, r.release_date DESC NULLS LAST, b.release_id ASC
	`, week).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("release digest members for week %s: %w", week, err)
	}

	members := make([]releaseDigestRelease, 0, len(rows))
	// resolved is every member row read, delivered or not; leaving a rejected
	// row undispatched would re-select the week forever.
	resolved := make([]weeklyBatchMember, 0, len(rows))
	for _, row := range rows {
		resolved = append(resolved, weeklyBatchMember{SubjectID: row.ArtistID, ReleaseID: row.ReleaseID})
		if !row.Credited {
			continue
		}
		// Judged as of accrual, so only an edit to the release's date fields can
		// drop it; the calendar moving on between accrual and flush cannot.
		release := &catalogm.Release{ReleaseDate: row.ReleaseDate, ReleaseYear: row.ReleaseYear}
		if ok, _ := catalogm.ReleaseAnnounceable(release, row.AccruedAt); !ok {
			continue
		}

		members = append(members, releaseDigestRelease{
			ReleaseID:   row.ReleaseID,
			ArtistID:    row.ArtistID,
			ArtistName:  row.ArtistName,
			Title:       row.Title,
			ReleaseType: row.ReleaseType,
			ReleaseDate: row.ReleaseDate,
			ReleaseYear: row.ReleaseYear,
			URL:         s.frontendURL + entityPath("releases", row.Slug, row.ReleaseID),
		})
	}

	// No post-load sort: the query's ORDER BY (artist name, then newest record)
	// is the one definition of reading order.

	return &releaseDigestWeek{week: week, releases: members, resolved: resolved}, nil
}

// ──────────────────────────────────────────────
// Delivery
// ──────────────────────────────────────────────

// deliverReleaseDigestWeek resolves this week's recipients and delivers to each.
// A per-recipient failure is returned so the caller leaves the week
// undispatched; the retry is safe because every claim is ON CONFLICT DO NOTHING.
func (s *NotificationFilterService) deliverReleaseDigestWeek(
	ctx context.Context,
	batch *releaseDigestWeek,
) error {
	followers, err := s.artistReleaseFollowers(batch.artistIDs())
	if err != nil {
		return err
	}
	if len(followers) == 0 {
		return nil
	}

	prefs, err := s.alertPrefsForUsers(followers)
	if err != nil {
		return err
	}

	recipients := resolveReleaseDigestRecipients(followers, prefs, batch.releases)

	now := time.Now().UTC()
	var failed int
	for i, r := range recipients {
		// ctx is honoured between recipients too, since one week can be an
		// unbounded number of sends. The error leaves the week undispatched and
		// the claim keeps already-delivered recipients silent on the next tick.
		if ctx.Err() != nil {
			return fmt.Errorf("release digest delivery for week %s canceled after %d of %d recipients: %w",
				batch.week, i, len(recipients), ctx.Err())
		}
		if err := s.deliverReleaseDigest(r, batch, now); err != nil {
			log.Printf("release-digest notify: user %d, week %s: %v", r.userID, batch.week, err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("release digest delivery for week %s: %d of %d recipients failed",
			batch.week, failed, len(recipients))
	}
	return nil
}

// artistReleaseFollowers returns every follow of every artist in this week, in
// one query.
func (s *NotificationFilterService) artistReleaseFollowers(artistIDs []uint) ([]artistFollowerRow, error) {
	if len(artistIDs) == 0 {
		return nil, nil
	}
	var rows []artistFollowerRow
	// = ANY(array) rather than IN, which GORM expands into one bind parameter per
	// element: a week's artist list is unbounded, and Postgres caps a statement
	// at 65535 parameters.
	err := s.db.Raw(`
		SELECT b.user_id, b.entity_id AS artist_id, b.settings
		FROM user_bookmarks b
		-- A closed account keeps its bookmarks through its grace period.
		JOIN users u ON u.id = b.user_id AND u.is_active AND u.deleted_at IS NULL
		WHERE b.entity_type = ?
		  AND b.action = ?
		  AND b.entity_id = ANY(?)
	`, artistFollowEntityType, string(engagementm.BookmarkActionFollow),
		pq.Array(artistIDs)).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("artist release followers for %d artists: %w", len(artistIDs), err)
	}
	return rows, nil
}

// resolveReleaseDigestRecipients turns the week's followers into the roundups
// they will receive: many follower rows per user, one recipient per user.
//
// Channels are OR-ed across a user's follows, unlike the artist show alert's
// per-lane attribution, because this message names every artist it covers: a
// user who enabled email for one of six bands gets an email that truthfully says
// why. Pure, so the batching rules are testable without a database.
func resolveReleaseDigestRecipients(
	followers []artistFollowerRow,
	prefs map[uint]recipientAlertPrefs,
	releases []releaseDigestRelease,
) []releaseDigestRecipient {
	// Deterministic output order from a query with no ORDER BY.
	ordered := make([]artistFollowerRow, len(followers))
	copy(ordered, followers)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].UserID != ordered[j].UserID {
			return ordered[i].UserID < ordered[j].UserID
		}
		return ordered[i].ArtistID < ordered[j].ArtistID
	})

	type userState struct {
		inApp   bool
		email   bool
		artists map[uint]struct{}
	}
	byUser := make(map[uint]*userState, len(ordered))
	order := make([]uint, 0, len(ordered))

	for _, f := range ordered {
		account := prefs[f.UserID]
		resolved := engagement.ResolveFollowAlerts(
			artistFollowEntityType, f.ArtistID, f.Settings,
			authm.ResolveAccountAlertDefaults(account.AlertDefaults),
		)
		// Releases is a pointer, nil for entity types that never emit releases.
		// Artists always do; the guard keeps a nil deref from killing the tick.
		if resolved.Releases == nil {
			continue
		}
		pref := *resolved.Releases

		if !pref.Enabled || (!pref.InApp && !pref.Email) {
			continue
		}

		// No scope check: release alerts have no scope axis, so pref.Scope is
		// empty and comparing it against near-me would silence every follower.

		state := byUser[f.UserID]
		if state == nil {
			state = &userState{artists: map[uint]struct{}{}}
			byUser[f.UserID] = state
			order = append(order, f.UserID)
		}
		state.inApp = state.inApp || pref.InApp
		state.email = state.email || pref.Email
		state.artists[f.ArtistID] = struct{}{}
	}

	out := make([]releaseDigestRecipient, 0, len(order))
	for _, userID := range order {
		state := byUser[userID]
		// The week's releases, in the week's order, narrowed to the artists this
		// user subscribed to with the release alert on.
		var mine []releaseDigestRelease
		for _, rel := range releases {
			if _, ok := state.artists[rel.ArtistID]; !ok {
				continue
			}
			mine = append(mine, rel)
		}
		r := releaseDigestRecipient{
			userID:   userID,
			inApp:    state.inApp,
			email:    state.email,
			releases: mine,
		}
		if !r.delivers() {
			continue
		}
		out = append(out, r)
	}
	return out
}

// releaseDigestEmailLaneEnabled is the build-time gate on the digest's email
// lane. While it is false a flush never claims an email-lane row and never
// sends, whatever the reader's email preference says, so the in-app row is the
// whole delivery and the email code below is unreachable. Enabling it is a
// deliberate code change; TestReleaseDigestEmailLaneIsGatedOff pins it off.
//
// Known defects to fix before enabling: the subject and headline count
// (artist, release) pairs, so a split release counts twice and is listed under
// both artists; the fine print says email is on for "these artists" while
// channels are OR-ed across follows; recipients are not filtered to verified
// addresses.
const releaseDigestEmailLaneEnabled = false

// deliverReleaseDigest writes this recipient's rows and, when the email lane is
// on and its row was newly claimed, sends the email. Ordering mirrors
// deliverVenueAlert:
//
//   - the in-app row first, and its result does not gate the email;
//   - the daily email budget before the claim, because a claim is permanent and
//     a lane claimed then refused can never be sent;
//   - the claim before the send, because a crash between them loses an email
//     whereas claiming after risks sending two.
//
// A failed claim is returned so the week is retried. A failed send is not: the
// row is already claimed, so a retry could never send it.
func (s *NotificationFilterService) deliverReleaseDigest(
	r releaseDigestRecipient,
	batch *releaseDigestWeek,
	now time.Time,
) error {
	if r.inApp {
		if _, err := s.claimReleaseDigestRow(
			r.userID, batch.week, notificationm.NotificationChannelInApp, now,
		); err != nil {
			return fmt.Errorf("in-app row: %w", err)
		}
	}

	if !r.email || !releaseDigestEmailLaneEnabled {
		return nil
	}
	if s.emailService == nil || !s.emailService.IsConfigured() {
		return nil
	}
	// A failed budget check skips the email like a refusal does; the check has
	// already logged it.
	if within, err := s.withinDailyAlertEmailBudget(r.userID); err != nil || !within {
		if err == nil {
			log.Printf("rate limit: skipping release-digest email for user %d", r.userID)
		}
		return nil
	}

	claimed, err := s.claimReleaseDigestRow(
		r.userID, batch.week, notificationm.NotificationChannelEmail, now)
	if err != nil {
		return fmt.Errorf("email row: %w", err)
	}
	if !claimed {
		return nil
	}
	s.sendArtistReleaseDigestEmail(r, batch)
	return nil
}

// claimReleaseDigestRow inserts one lane's row, reporting whether THIS call
// created it. False with no error means the lane was already claimed, by an
// earlier or concurrent flush of the same week.
//
// entity_id is the reader's USER id (see NotificationEntityArtistReleaseDigest).
func (s *NotificationFilterService) claimReleaseDigestRow(
	userID uint,
	week string,
	channel string,
	now time.Time,
) (bool, error) {
	return s.claimCoalescedAlertRow(userID,
		notificationm.NotificationEntityArtistReleaseDigest, userID, week, channel, now)
}

// ──────────────────────────────────────────────
// Email
// ──────────────────────────────────────────────

// sendArtistReleaseDigestEmail renders and sends the roundup. The caller has
// already checked the daily budget and claimed the email lane.
//
// No edited-after-accrual guard, unlike the venue digest: releases.updated_at
// moves on routine enrichment writes, so such a guard would drop most of a
// week's roundup. Titles still come partly from MusicBrainz imports, so every
// interpolated string is escaped by the layout builders.
func (s *NotificationFilterService) sendArtistReleaseDigestEmail(
	r releaseDigestRecipient,
	batch *releaseDigestWeek,
) {
	var email string
	if err := s.db.Table("users").Where("id = ?", r.userID).Pluck("email", &email).Error; err != nil || email == "" {
		log.Printf("release-digest notify: no email for user %d: %v", r.userID, err)
		return
	}

	// Its own scope: `releases` is a separate alert_defaults key with its own
	// setter, so reusing UnsubscribeScopeArtistShowAlerts would stop the wrong
	// stream. TestReleaseDigestUsesItsOwnUnsubscribeScope pins this.
	unsubscribeURL := engagement.GenerateScopedUnsubscribeURL(
		s.backendURL,
		r.userID,
		engagement.UnsubscribeScopeArtistReleaseAlerts,
		s.jwtSecret,
	)
	manageURL := fmt.Sprintf("%s/settings/notifications", s.frontendURL)

	html := buildArtistReleaseDigestEmailHTML(r.releases, s.frontendURL, unsubscribeURL, manageURL)

	// The subject is a header carrying scraped artist text, so it must be free
	// of CR/LF (header injection) and bounded in length.
	subject := releaseDigestSubject(r.releases)

	if err := s.sendEmail(email, subject, html, unsubscribeURL); err != nil {
		sentry.WithScope(func(scope *sentry.Scope) {
			scope.SetTag("service", "notification_filter")
			scope.SetTag("email_type", "artist_release_digest")
			sentry.CaptureException(err)
		})
		log.Printf("release-digest notify: failed to send roundup email to user %d: %v", r.userID, err)
	}
}

// releaseDigestCountPhrase renders the count for both the subject line and the
// headline, so the two cannot disagree.
func releaseDigestCountPhrase(n int) string {
	if n == 1 {
		return "New release"
	}
	return fmt.Sprintf("%d new releases", n)
}

// releaseDigestSubject builds the Subject header. A roundup of one names the
// artist; a roundup of several names none, since picking one would misdescribe
// the message.
func releaseDigestSubject(releases []releaseDigestRelease) string {
	if len(releases) == 1 {
		return fmt.Sprintf("New release from %s",
			entityNameForSubject(releases[0].ArtistName))
	}
	return fmt.Sprintf("%s from artists you follow", releaseDigestCountPhrase(len(releases)))
}

// releaseDigestArtistPhrase names the artists in a roundup for the "why you got
// this" sentence, capped so the sentence stays a sentence.
func releaseDigestArtistPhrase(groups []releaseDigestArtistGroup) string {
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		names = append(names, g.ArtistName)
	}
	switch {
	case len(names) == 1:
		return names[0]
	case len(names) == 2:
		return names[0] + " and " + names[1]
	case len(names) <= releaseDigestWhyArtistLimit:
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	default:
		return fmt.Sprintf("%s and %d other artists",
			strings.Join(names[:releaseDigestWhyArtistLimit], ", "),
			len(names)-releaseDigestWhyArtistLimit)
	}
}

// releaseDigestWhyArtistLimit caps how many artists the "why you got this"
// sentence names before it switches to a count.
const releaseDigestWhyArtistLimit = 3

// buildArtistReleaseDigestEmailHTML renders the roundup in the shared email
// layout, as one emailSectionLabel + emailListRows pair per artist.
//
// Every string reaching this is escaped by the builders: an ingest-created
// release is scraped third-party text, and the message ships from the
// platform's own DKIM-aligned sender.
func buildArtistReleaseDigestEmailHTML(
	releases []releaseDigestRelease,
	frontendURL string,
	unsubscribeURL, manageURL string,
) string {
	groups := groupReleasesByArtist(releases)

	var body strings.Builder
	body.WriteString(emailHeadline(fmt.Sprintf("%s from artists you follow.",
		releaseDigestCountPhrase(len(releases)))))

	for _, group := range groups {
		body.WriteString(emailSectionLabel(group.ArtistName))
		rows := make([]emailListRow, 0, len(group.Releases))
		for _, rel := range group.Releases {
			rows = append(rows, emailListRow{
				Label:  releaseTypeLabel(rel.ReleaseType),
				Title:  rel.Title,
				Detail: releaseDateLine(rel),
				// Each record links to its own page.
				Href: rel.URL,
			})
		}
		body.WriteString(emailListRows(rows))
	}

	// Promises grouping, not completeness: a member that reaches a delivered
	// week appears in the inbox row without a second email.
	body.WriteString(emailParagraph(fmt.Sprintf(
		"You follow %s. New releases from artists you follow are grouped into one roundup a week, so a run of records reaches you as one message instead of one per release.",
		releaseDigestArtistPhrase(groups))))

	// The CTA is the reader's follows (/library), not a catalogue page: the
	// message is about their subscriptions.
	body.WriteString(emailButton(fmt.Sprintf("%s/library", frontendURL), "View your follows"))

	body.WriteString(emailFineprintWithLinks(
		[]string{"You are getting this because you follow these artists with email alerts on."},
		[]emailFineprintLink{
			// "release alerts", precisely: this link stops only this stream.
			{Href: unsubscribeURL, Label: "Unsubscribe from release alerts"},
			{Href: manageURL, Label: "Manage alerts in Settings"},
		},
	))

	return emailShell("RELEASE ALERT · NEW MUSIC", body.String())
}

// releaseTypeLabel renders a release type for the list's mono left column:
// upper-cased, since stored values are lowercase enum tokens. An unknown value
// passes through upper-cased rather than blanked.
func releaseTypeLabel(releaseType string) string {
	if strings.TrimSpace(releaseType) == "" {
		return "RELEASE"
	}
	return strings.ToUpper(releaseType)
}

// releaseDateLine renders the secondary line under a release title: a full
// date, a year only, or empty (which renders no line).
func releaseDateLine(rel releaseDigestRelease) string {
	if rel.ReleaseDate != nil && *rel.ReleaseDate != "" {
		if day, err := time.Parse(time.DateOnly, *rel.ReleaseDate); err == nil {
			return "Released " + day.Format("Jan 2, 2006")
		}
	}
	if rel.ReleaseYear != nil {
		return fmt.Sprintf("Released %d", *rel.ReleaseYear)
	}
	return ""
}

// ArtistReleaseAlertsEnabled reports whether the release-roundup loop is on.
// Accrual in services/catalog reads the same flag name from models/notification.
func ArtistReleaseAlertsEnabled() bool {
	return !shared.EnvServiceDisabled(notificationm.ArtistReleaseAlertsDisableFlag)
}

// ──────────────────────────────────────────────
// Inbox enrichment
// ──────────────────────────────────────────────

// releaseDigestSummaryLimit caps how many artist names an inbox row carries in
// AlertReleaseArtists; AlertReleaseArtistCount carries the full count.
const releaseDigestSummaryLimit = 3

// enrichArtistReleaseDigestNotifications fills AlertReleaseCount,
// AlertReleaseArtistCount, AlertReleaseArtists and (for a one-release week)
// AlertReleaseURL on artist_release_digest rows.
//
// Members are read from artist_release_alert_batch at read time, so a member
// that reaches a delivered week appears in its row. Because the read is live,
// it re-applies the delivery rules with CURRENT state:
//
//   - announceability, judged as of each member's accrual, so the calendar
//     moving on never empties a row but a date edit into back catalogue does;
//   - the credit, by re-joining artist_releases, as the flush does;
//   - the reader's current follow of each artist, and their current in-app
//     release preference for it.
//
// The last rule means an unfollow or a release-alert opt-out also shrinks rows
// already delivered (no history of either is kept). A row whose members are all
// gone keeps its place with no counts rather than disappearing.
func (s *NotificationFilterService) enrichArtistReleaseDigestNotifications(
	userID uint,
	entries []contracts.NotificationLogEntry,
) {
	if len(entries) == 0 {
		return
	}

	buckets := make([]string, 0, len(entries))
	seenBucket := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if e.EntityType != notificationm.NotificationEntityArtistReleaseDigest || e.AlertBucket == "" {
			continue
		}
		if _, dup := seenBucket[e.AlertBucket]; dup {
			continue
		}
		seenBucket[e.AlertBucket] = struct{}{}
		buckets = append(buckets, e.AlertBucket)
	}
	if len(buckets) == 0 {
		return
	}

	var members []struct {
		AlertWeek   string           `gorm:"column:alert_week"`
		ReleaseID   uint             `gorm:"column:release_id"`
		Slug        *string          `gorm:"column:slug"`
		ArtistID    uint             `gorm:"column:artist_id"`
		ArtistName  string           `gorm:"column:artist_name"`
		ReleaseDate *string          `gorm:"column:release_date"`
		ReleaseYear *int             `gorm:"column:release_year"`
		AccruedAt   time.Time        `gorm:"column:accrued_at"`
		Settings    *json.RawMessage `gorm:"column:settings"`
	}
	if err := s.db.Raw(`
		SELECT to_char(b.alert_week, 'YYYY-MM-DD') AS alert_week,
		       b.release_id, r.slug, b.artist_id, a.name AS artist_name,
		       to_char(r.release_date, 'YYYY-MM-DD') AS release_date, r.release_year,
		       b.created_at AS accrued_at, ub.settings
		FROM artist_release_alert_batch b
		JOIN releases r ON r.id = b.release_id
		JOIN artists a ON a.id = b.artist_id
		-- The record must still be CREDITED to this artist: artist_releases is
		-- rewritten by a credit correction and never touches the batch row.
		JOIN artist_releases ar ON ar.artist_id = b.artist_id AND ar.release_id = b.release_id
		-- The reader's OWN follow of that artist, so the row describes this
		-- reader's roundup rather than the week's whole membership.
		JOIN user_bookmarks ub
		  ON ub.user_id = ?
		 AND ub.entity_type = ?
		 AND ub.action = ?
		 AND ub.entity_id = b.artist_id
		WHERE b.alert_week = ANY(?::date[])
		-- artist_releases is keyed by role, so one credit can join twice.
		GROUP BY b.alert_week, b.release_id, r.slug, b.artist_id, a.name, r.release_date,
		         r.release_year, b.created_at, ub.settings
		ORDER BY b.alert_week, a.name ASC, b.artist_id ASC, b.release_id ASC
	`,
		userID,
		artistFollowEntityType,
		string(engagementm.BookmarkActionFollow),
		pq.Array(buckets),
	).Scan(&members).Error; err != nil {
		log.Printf("warning: failed to load release digest batches for inbox enrichment: %v", err)
		return
	}

	// A release credited to two followed artists counts once as a release and
	// once per artist, so the row's artist list names both.
	type weekSummary struct {
		releases map[uint]struct{}
		artists  map[uint]struct{}
		names    []string
		solePath string
	}
	prefs, err := s.alertPrefsForUserIDs([]uint{userID})
	if err != nil {
		log.Printf("warning: failed to load alert preferences for release digest enrichment: %v", err)
		return
	}
	accountDefaults := authm.ResolveAccountAlertDefaults(prefs[userID].AlertDefaults)

	byWeek := make(map[string]*weekSummary, len(buckets))
	for _, m := range members {
		// The predicate the flush applied, judged as of accrual, so the row does
		// not empty out as the calendar moves on; a date corrected into back
		// catalogue still leaves it.
		release := &catalogm.Release{ReleaseDate: m.ReleaseDate, ReleaseYear: m.ReleaseYear}
		if ok, _ := catalogm.ReleaseAnnounceable(release, m.AccruedAt); !ok {
			continue
		}
		// The reader's own in-app release alert for this artist, as the flush
		// resolves it; an artist they switched release alerts off for is not
		// theirs to hear about.
		pref := engagement.ResolveFollowAlerts(
			artistFollowEntityType, m.ArtistID, m.Settings, accountDefaults).Releases
		if pref == nil || !pref.Enabled || !pref.InApp {
			continue
		}
		w := byWeek[m.AlertWeek]
		if w == nil {
			w = &weekSummary{releases: map[uint]struct{}{}, artists: map[uint]struct{}{}}
			byWeek[m.AlertWeek] = w
		}
		if _, seen := w.releases[m.ReleaseID]; !seen {
			w.releases[m.ReleaseID] = struct{}{}
			w.solePath = entityPath("releases", m.Slug, m.ReleaseID)
		}
		if _, seen := w.artists[m.ArtistID]; !seen {
			w.artists[m.ArtistID] = struct{}{}
			w.names = append(w.names, m.ArtistName)
		}
	}

	for i := range entries {
		e := &entries[i]
		if e.EntityType != notificationm.NotificationEntityArtistReleaseDigest || e.AlertBucket == "" {
			continue
		}
		w := byWeek[e.AlertBucket]
		if w == nil {
			continue
		}
		e.AlertReleaseCount = len(w.releases)
		e.AlertReleaseArtistCount = len(w.artists)
		e.AlertReleaseArtists = releaseDigestArtistList(w.names)
		// Only a one-release week has an honest single destination.
		if len(w.releases) == 1 {
			e.AlertReleaseURL = w.solePath
		}
	}
}

// releaseDigestArtistList joins the inbox row's artist names, naming at most
// releaseDigestSummaryLimit and counting the rest.
func releaseDigestArtistList(names []string) string {
	if len(names) <= releaseDigestSummaryLimit {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more",
		strings.Join(names[:releaseDigestSummaryLimit], ", "),
		len(names)-releaseDigestSummaryLimit)
}
