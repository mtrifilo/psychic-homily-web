/**
 * Show-related TypeScript types
 *
 * These types match the backend API response structures
 * from backend/internal/services/show.go
 */

import type { components } from '@/types/api'
import type { SceneLink } from '@/lib/sceneLink'

export interface ShowArtistSocials {
  instagram?: string | null
  facebook?: string | null
  twitter?: string | null
  youtube?: string | null
  spotify?: string | null
  soundcloud?: string | null
  bandcamp?: string | null
  website?: string | null
}

/**
 * Curated bill role for one act on one show (show_artists.set_type).
 *
 * DERIVED from the generated OpenAPI enum rather than hand-listed, so the
 * vocabulary has exactly one source of truth: `SetTypeVocabulary()` in
 * backend/internal/services/contracts/set_type.go, which the `enum` tag on the
 * show create/update body publishes into types/api.d.ts. Regenerating types is
 * a CI gate, so a value added on the server widens this union automatically --
 * and the exhaustive SET_TYPE_LABELS record then fails to compile until the
 * form is taught the new role. That compile error is the whole point: a
 * hand-written mirror could silently fall behind, and the show form sends
 * set_type back on every save, so a role this build cannot represent would be
 * quietly overwritten.
 *
 * Deliberately reads the REQUEST schema: only that one carries the enum
 * (responses type set_type as a bare string), and the request enum is the
 * authoritative contract for what may be written.
 *
 * 'performer' is the NEUTRAL DEFAULT and means "on the bill, slot unknown".
 * It is what every uncurated row holds, so it must never be rendered as a
 * role. Every other value is an assertion somebody actually made.
 */
export type SetType = NonNullable<
  components['schemas']['Artist']['set_type']
>

/**
 * Minimal label reference rendered next to an artist on the show bill.
 *
 * DERIVED from the generated OpenAPI schema rather than hand-written, for the
 * same reason `SetType` above is: a hand-written mirror of a backend struct
 * can fall behind it silently, and regenerating types is a CI gate.
 *
 * `slug` can be an empty string: `labels.slug` is nullable in the database and
 * the backend flattens null to "". Callers must treat empty as "no label page
 * to link to" rather than building `/labels/`.
 */
export type ShowArtistLabel = components['schemas']['ShowArtistLabel']

/**
 * A performer on the bill that has no artist page. Render the name as plain
 * text, with `kind` after it when stated. `position` is its 0-based place on
 * the whole bill, artists included.
 */
export type ShowTextAct = Omit<
  components['schemas']['ShowTextActResponse'],
  'stated_position'
> & {
  /**
   * The place somebody gave the act, null when nobody did. An edit sends this
   * back, never `position`, which would pin an act nobody placed. Optional
   * because an API build that predates it omits it.
   */
  stated_position?: number | null
}

export interface ArtistResponse {
  id: number
  slug: string
  name: string
  state?: string | null
  city?: string | null
  country?: string | null
  is_headliner?: boolean | null
  set_type: SetType
  position: number
  /**
   * Labels this artist records for, name-ascending. Populated only by the
   * show-DETAIL reads (`GET /shows/{id}`); list endpoints omit the key rather
   * than pay two queries per show for a field their cards never render.
   *
   * Absent (undefined) means "not looked up"; present-but-empty means "looked
   * up, artist is unsigned". Keep that distinction: rendering an absent key as
   * "no labels" is the same pixels, but a consumer that needs to know whether
   * the lookup happened (a "add a label" prompt, say) would be reading a lie.
   */
  labels?: ShowArtistLabel[]
  is_new_artist?: boolean | null
  bandcamp_embed_url?: string | null
  socials: ShowArtistSocials
}

export interface VenueResponse {
  id: number
  slug: string
  name: string
  address?: string | null
  city: string
  state: string
  /** IANA timezone for rendering this show's time in venue-local time (PSY-985/986). Null until backfilled. */
  timezone?: string | null
  /** Room capacity (PSY-1179/1682). Null when unknown. Not redacted for unverified venues. */
  capacity?: number | null
  /**
   * The venue's HOUSE DEFAULT age rule (PSY-1682), free text ("all ages",
   * "17+", "21+"). The show's own `age_requirement` is the PER-EVENT OVERRIDE
   * and wins wherever both are set. Null means unknown, not "all ages".
   */
  age_policy?: string | null
  verified: boolean
}

/**
 * Show approval status
 * - pending: awaiting admin review (contains unverified venue)
 * - approved: visible to public
 * - rejected: rejected by admin, not visible
 * - private: personal show, only visible to submitter
 */
export type ShowStatus = 'pending' | 'approved' | 'rejected' | 'private'

export interface ShowResponse {
  id: number
  slug: string
  title: string
  event_date: string // ISO date string
  // Display times, null when unannounced (the common case). The backend always
  // emits both keys; these are optional here only because every field in this
  // hand-written mirror is, and tightening two of them alone would be the
  // inconsistency. types/api.d.ts is the strict generated contract.
  doors_at?: string | null
  music_at?: string | null
  city?: string | null
  state?: string | null
  // `price` is the show's price, and the ADVANCE price on the shows that also
  // carry a `door_price`. Null means "not known" on either, zero means free.
  price?: number | null
  door_price?: number | null
  age_requirement?: string | null
  description?: string | null
  ticket_url?: string | null
  /**
   * An admin approved this exact ticket link for display although the site
   * earns nothing from it. Read by `showTicketOffer`. Optional because a page
   * can be served by an API built before the field.
   */
  show_ticket_link?: boolean
  image_url?: string | null
  status: ShowStatus
  submitted_by?: number
  /**
   * Resolved display identity of `submitted_by`, so the provenance byline can
   * credit the submitter without a second round trip (PSY-1866).
   *
   * DETAIL READS ONLY (`GET /shows/{id|slug}`). List payloads omit both keys.
   *
   * Absence of `submitted_by_name` is deliberately opaque: it means "this show
   * has no submitter, OR the payload is a list row, OR the backend's privacy
   * gates withheld the credit". The backend fails closed — it drops the credit
   * for a contributor who set `contributions: hidden`, and for an account whose
   * only resolvable name would come from its email local-part. Do NOT try to
   * distinguish those cases or substitute a placeholder; render no credit.
   *
   * `submitted_by_username` is the `/users/:username` slug. It is absent when
   * the account has no username AND when the profile is private (linking there
   * would be a dead link), so a name with no username must render as unlinked
   * text. `UserAttribution` already gates on exactly that.
   */
  submitted_by_name?: string | null
  submitted_by_username?: string | null
  rejection_reason?: string | null
  rejection_category?: string | null
  venues: VenueResponse[]
  artists: ArtistResponse[]
  /**
   * How a show without an artist is named; read them through `billView`. A
   * party night is a show with `is_party_night` set and no artist on the bill.
   */
  text_acts?: ShowTextAct[] | null
  night_kind?: string | null
  is_party_night?: boolean
  created_at: string
  updated_at: string
  // Status flags (admin-controlled)
  is_sold_out: boolean
  is_cancelled: boolean
  // Discovery source fields
  source?: string
  source_venue?: string
  scraped_at?: string
  // Duplicate detection context
  duplicate_of_show_id?: number
  /**
   * The scene page of `venues[0]`. Detail reads only, and present only when
   * that page serves; see `SceneLink`.
   */
  scene?: SceneLink
}

/**
 * One dated row on a show timeline.
 *
 * DERIVED from the generated schema, so a field added on the server arrives
 * here without a hand-edit.
 *
 * `timezone` is the room's own resolved IANA zone, or NULL when the server
 * could not name one. Every entry names a different room, so a caller must
 * format each date in its OWN entry's zone rather than the subject show's, and
 * must go through `resolveShowTimezone(entry.state, entry.timezone)` rather than
 * handing the field to `formatInTimezone` directly: `Intl` raises a RangeError
 * on a null zone. A null also means the date is a guess, which is what
 * `components/showTimelineCopy.timelineDateLabel` marks.
 *
 * `show_slug` and `venue_slug` can be empty strings. Both columns are nullable
 * and the backend flattens null to "", and neither `/shows/` nor `/venues/` is
 * a 404 -- both are the INDEX -- so an unguarded href would quietly navigate a
 * reader off the page rather than failing visibly.
 */
export type ShowTimelineEntry = components['schemas']['ShowTimelineEntry']

/**
 * What this show's place already knows about one act on its bill.
 *
 * Carries no artist name: the caller is rendering a bill it already holds, and
 * `artist_id` joins back to it. An act the backend had nothing to say about is
 * absent from the list entirely, so every entry has `is_hometown`, a
 * `last_played`, or both.
 *
 * `last_played` is re-declared nullable: Huma emits a Go pointer-to-struct as a
 * plain `$ref` with no `nullable`, so the generated type claims a value that is
 * absent for most acts.
 */
export type ShowTimelineRecurrence = Omit<
  components['schemas']['ShowTimelineRecurrence'],
  'last_played'
> & {
  last_played: ShowTimelineEntry | null
}

/**
 * The archive read behind the show page's gig-timeline spine and its
 * last-played line.
 *
 * `previous` / `next` are re-declared nullable for the same reason
 * `last_played` is. They are independently absent: a tour's opening night has a
 * `next` and no `previous`.
 *
 * `headliner_artist_id` is the act the spine was resolved for, and is 0 for a
 * show with no bill. The backend resolves it by the same rule `splitBill` does,
 * so it matches the name the page prints as the lead.
 */
export type ShowTimelineResponse = Omit<
  components['schemas']['ShowTimelineResponse'],
  'previous' | 'next' | 'recurrence'
> & {
  previous: ShowTimelineEntry | null
  next: ShowTimelineEntry | null
  recurrence: ShowTimelineRecurrence[]
}

// Orphaned artist returned when a show edit removes an artist's only association
export interface OrphanedArtist {
  id: number
  name: string
  slug: string
}

export interface CursorPaginationMeta {
  next_cursor: string | null
  has_more: boolean
  limit: number
}

export interface UpcomingShowsResponse {
  shows: ShowResponse[]
  timezone: string
  /** Full matching-set size under the current filters (not just this page). */
  total: number
  pagination: CursorPaginationMeta
}

/**
 * One offset page of the venue-local upcoming partition (`GET /shows/calendar`).
 *
 * `year`, `month`, `day` and `days` echo the venue-local window the request
 * named, and are 0 on the unwindowed list the `/shows` root reads. There is
 * no `pagination` envelope: the page is addressed by `limit` and `offset`, and
 * `total` bounds how many of them there are.
 */
export interface ShowsCalendarResponse {
  /**
   * NARROWED from the generated contract, which types this `| null` because Go
   * marshals an empty slice that way. Every reader coalesces (`?? []`), and
   * `fetchListPayload` rejects a body whose collection is not an array, so a
   * null never reaches a consumer as one. The whole list-response family in
   * this file narrows the same way; diverging here would be the outlier.
   */
  shows: ShowResponse[]
  /** Full matching-set size under the current filters and window. */
  total: number
  limit: number
  offset: number
  year: number
  month: number
  day: number
  /** Run length as the request named it, 0 when it named none. */
  days: number
}

/** One bar of the upcoming-shows month histogram (`GET /shows/months`). */
export interface ShowMonthCount {
  year: number
  /** Calendar month, 1-12. */
  month: number
  count: number
}

export interface ShowMonthsResponse {
  /** Venue-local months with at least one upcoming show, soonest first. */
  months: ShowMonthCount[]
  /**
   * Sum of the month counts, which is the unwindowed total of the list under
   * the same filters. What makes it usable as the histogram-versus-rows premise
   * check the page labels depend on.
   */
  total: number
}

// Admin response types
export type PendingShowFilterOptions =
  components['schemas']['PendingShowFilterOptions']

export interface PendingShowsResponse {
  shows: ShowResponse[]
  total: number
}

export interface RejectedShowsResponse {
  shows: ShowResponse[]
  total: number
}

export interface ApproveShowRequest {
  verify_venues: boolean
}

export interface RejectShowRequest {
  reason: string
  category?: string
}

export type RejectionCategory = 'non_music' | 'duplicate' | 'bad_data' | 'past_event' | 'other'

export interface BatchShowError {
  show_id: number
  error: string
}

export interface BatchApproveResponse {
  approved: number
  errors: BatchShowError[]
}

export interface BatchRejectResponse {
  rejected: number
  errors: BatchShowError[]
}

// Saved shows types
export interface SavedShowResponse extends ShowResponse {
  saved_at: string // ISO date string
}

export interface SavedShowsListResponse {
  shows: SavedShowResponse[]
  total: number
  limit: number
  offset: number
}

export interface SaveShowResponse {
  success: boolean
  message: string
}

// User's submitted shows response
export interface MySubmissionsResponse {
  shows: ShowResponse[]
  total: number
}

// City with show count for filtering
export interface ShowCity {
  city: string
  state: string
  show_count: number
  // Geocoded city centroid (PSY-981, same offline GeoNames source as PSY-985
  // venue coords). Omitted by the backend when the geocoder can't resolve the
  // city; the client then falls back to exact city-name matching for geo.
  latitude?: number
  longitude?: number
}

// Response for the show cities endpoint
export interface ShowCitiesResponse {
  cities: ShowCity[]
}

// Show report types
export type ShowReportType = 'cancelled' | 'sold_out' | 'inaccurate'
export type ShowReportStatus = 'pending' | 'dismissed' | 'resolved'

// Show info for report responses
export interface ShowReportShowInfo {
  id: number
  title: string
  slug: string
  event_date: string
  city?: string | null
  state?: string | null
}

// Show report response
export interface ShowReportResponse {
  id: number
  show_id: number
  report_type: ShowReportType
  details?: string | null
  status: ShowReportStatus
  admin_notes?: string | null
  reviewed_by?: number | null
  reviewed_at?: string | null
  created_at: string
  updated_at: string
  show?: ShowReportShowInfo
}

// Request to create a show report
export interface CreateShowReportRequest {
  report_type: ShowReportType
  details?: string
}

// Response for my-report endpoint
export interface MyShowReportResponse {
  report: ShowReportResponse | null
}

// Response for admin reports list
export interface ShowReportsListResponse {
  reports: ShowReportResponse[]
  total: number
}

// Request for admin actions on reports
export interface AdminReportActionRequest {
  notes?: string
}

// Request for resolving a report (extends AdminReportActionRequest)
export interface ResolveReportRequest extends AdminReportActionRequest {
  set_show_flag?: boolean
}

// Calendar feed types
export interface CalendarTokenStatusResponse {
  has_token: boolean
  created_at?: string // ISO date string
  /** Saved-shows iCal subscribe URL; present only when url_recoverable is true. */
  feed_url?: string
  /** Followed-artist Atom subscribe URL; present only when url_recoverable is true. */
  follows_feed_url?: string
  /**
   * Whether this response carries the feed URLs. False while has_token is true
   * means the URLs cannot be shown to this caller: the token was minted before
   * its URL was stored (regenerating replaces it with one that is), or the
   * caller is not a signed-in session.
   */
  url_recoverable?: boolean
  /**
   * Calendar clients observed fetching the current saved-shows feed link in
   * the last 30 days, most recently read first. A client whose last read is
   * older, or that the account forgot, is not listed until it reads the link
   * again. Absent when none is listed, when has_token is false, or when the
   * caller is not a signed-in session.
   */
  reads?: CalendarFeedRead[] | null
  /**
   * When a security action (signing out everywhere, or a password reset)
   * deleted a feed link that a calendar app had read in the 30 days before.
   * Present only while has_token is false and the caller is a signed-in
   * session; minting a link or turning the feed off clears it.
   */
  link_reset_at?: string // ISO date string
  /** Which security action deleted the feed link; present exactly when link_reset_at is. */
  link_reset_reason?: CalendarLinkResetReason
}

/**
 * The feed status with no feed address in it (GET /calendar/token/feed-status):
 * has_token, created_at, reads and the link-reset marker, for a surface that
 * only says whether a calendar is connected. Settings reads
 * CalendarTokenStatusResponse, which carries the addresses.
 */
export type CalendarFeedStatusResponse =
  components['schemas']['CalendarFeedStatusResponse']

/** Response to forgetting one calendar client (DELETE /calendar/token/reads?client=). */
export type ForgetCalendarFeedReadResponse =
  components['schemas']['ForgetCalendarFeedReadResponseBody']

/** One calendar client family's observed reads of the current feed link. */
export type CalendarFeedRead = components['schemas']['CalendarFeedReadResponse']

/** Calendar client family, classified server-side from the feed request's User-Agent. */
export type CalendarFeedClient = CalendarFeedRead['client']

export type CalendarLinkResetReason = NonNullable<
  components['schemas']['CalendarTokenStatusResponse']['link_reset_reason']
>

export interface CalendarTokenCreateResponse {
  token: string
  feed_url: string
  /** Atom activity feed for followed artists (PSY-1505); same personal token. */
  follows_feed_url: string
  created_at: string // ISO date string
}

export interface CalendarTokenDeleteResponse {
  success: boolean
  message: string
}

// Public save-count types. The count is an aggregate visible to everyone;
// is_saved reflects the requesting user and is always false when anonymous.
export interface ShowSaveCount {
  show_id: number
  save_count: number
  is_saved: boolean
}

export interface SaveCountEntry {
  save_count: number
  is_saved: boolean
}

export interface BatchSaveCountsResponse {
  saves: Record<string, SaveCountEntry>
}
