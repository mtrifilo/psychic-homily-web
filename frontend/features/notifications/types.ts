// Notification filter types — aligned with backend contracts/notification_filter.go response types.

import { formatTimeAgo as sharedFormatTimeAgo } from '@/lib/formatTimeAgo'

/** City criteria for notification filter */
export interface FilterCity {
  city: string
  state: string
}

/**
 * NotificationLogEntry mirrors backend contracts/notification_filter.go
 * `NotificationLogEntry`. Two row shapes share this contract:
 *
 *  - Show-filter rows: entity_type="show", filter_name set. channel is "email"
 *    when an email went with the row, "in_app" otherwise.
 *  - Comment-driven rows (PSY-595): entity_type="comment_reply" |
 *    "comment_mention", channel="in_app". The backend enriches each
 *    comment-driven row with commenter_*, comment_excerpt, comment_url, and
 *    comment_entity_* so the bell + inbox UI can render a clickable line.
 *
 * Comment-enrichment fields are optional; show rows leave them undefined.
 */
export interface NotificationLogEntry {
  id: number
  filter_id?: number | null
  filter_name?: string
  entity_type: string
  entity_id: number
  channel: string
  sent_at: string
  read_at?: string | null
  // Comment-driven enrichment (PSY-595)
  commenter_name?: string
  commenter_username?: string
  comment_excerpt?: string
  comment_url?: string
  comment_entity_type?: string
  comment_entity_id?: number
  comment_entity_name?: string
  // Request-driven enrichment (PSY-890): entity_id holds the request_id; the
  // backend populates request_title + request_url for the inbox row + link.
  request_title?: string
  request_url?: string
  // Artist show-alert enrichment (PSY-1896): entity_id holds the show_id and
  // subject_entity_id the followed artist, so the row can say which band the
  // alert is about rather than only which show.
  subject_entity_id?: number
  alert_artist_name?: string
  alert_show_title?: string
  alert_show_url?: string
  // Venue show-alert enrichment (PSY-1895). Unlike the artist alert above,
  // entity_id holds the VENUE id and subject_entity_id is absent: the row is
  // COALESCED over every show announced at that venue on one venue-local day,
  // so there is no single show for it to point at. `alert_bucket` is that day
  // (YYYY-MM-DD) and is part of the row's identity, not a timestamp about it.
  //
  // `alert_show_count` is the batch's FULL size; `alert_show_summary` is a
  // server-capped preview that ends in "and N more" when it is shorter.
  // `alert_shows` is the same counted set, soonest first, cut by the server to
  // its first entries, so `alert_show_count - alert_shows.length` is how many
  // went unlisted. A backend that predates the list omits it, and the row then
  // falls back to the summary. The server resolves all of them at read time,
  // which is why a row can grow after it was delivered.
  //
  // `alert_show_timezone` is the zone the row's show dates read in (the venue's
  // clock), omitted when the server does not know one.
  alert_bucket?: string
  alert_venue_name?: string
  alert_venue_url?: string
  alert_show_count?: number
  alert_show_summary?: string
  alert_shows?: AlertShowItem[] | null
  alert_show_timezone?: string
  // Artist release-digest enrichment. entity_id holds the reader's own user id:
  // the row is coalesced over every release by every artist they follow in one
  // UTC week, and `alert_bucket` is that week's Monday. Resolved at read time,
  // so a row can grow after it was delivered. `alert_release_count` and
  // `alert_release_artist_count` are full sizes; `alert_release_artists` is a
  // server-capped name list. `alert_release_url` is set only for a one-release
  // week, the one case with a single destination.
  alert_release_count?: number
  alert_release_artist_count?: number
  alert_release_artists?: string
  alert_release_url?: string
}

/**
 * One show in a venue alert's list (backend `contracts.AlertShowItem`).
 * `title` is the show's display name, already resolved by the server: its own
 * title, or for a show without one (nearly every show) the acts on its bill.
 */
export interface AlertShowItem {
  id: number
  title: string
  event_date: string
  /** Absolute from the server; same-origin relative after
   *  `normalizeNotificationDeepLinks`. */
  url: string
}

/** GET /me/notifications response shape */
export interface NotificationListResponse {
  notifications: NotificationLogEntry[]
  /** The whole inbox's unread rows, not this page's. */
  unread_count: number
  /** Whether rows follow this page. Absent from a backend that predates it. */
  has_more?: boolean
}

/** POST /me/notifications/mark-read response shape */
export interface MarkReadResponse {
  updated_count: number
  unread_count: number
}

/**
 * Backend notification_log entity_type values for PSY-595 in-app rows. Must
 * stay in sync with the engagement.NotificationEntity* constants on the Go
 * side — both surfaces query / render the same rows.
 */
export const NOTIFICATION_ENTITY_COMMENT_REPLY = 'comment_reply' as const
export const NOTIFICATION_ENTITY_COMMENT_MENTION = 'comment_mention' as const

/**
 * Backend notification_log entity_type for the PSY-890 request-fulfillment
 * in-app row. Must stay in sync with
 * models/notification.NotificationEntityRequestFulfillmentProposed.
 */
export const NOTIFICATION_ENTITY_REQUEST_FULFILLMENT_PROPOSED =
  'request_fulfillment_proposed' as const

/**
 * Backend notification_log entity_type for the PSY-1896 artist new-show alert.
 * Must stay in sync with
 * models/notification.NotificationEntityArtistShowAlert.
 *
 * Its own discriminator rather than the generic 'show' row, because the label
 * differs: a filter match names its filter, a scene follow is labelled from the
 * show's venues, and this one names the followed band.
 */
export const NOTIFICATION_ENTITY_ARTIST_SHOW_ALERT =
  'artist_show_alert' as const

/**
 * Backend notification_log entity_type for the PSY-1895 venue new-show alert.
 * Must stay in sync with
 * models/notification.NotificationEntityVenueShowAlert.
 *
 * Its own discriminator AND its own id shape. An artist alert points at a show;
 * this points at the VENUE, because it is coalesced over every show announced
 * there on one venue-local day. Rendering it through the artist branch would
 * treat a venue id as a show id.
 */
export const NOTIFICATION_ENTITY_VENUE_SHOW_ALERT =
  'venue_show_alert' as const

/**
 * Backend notification_log entity_type for the weekly artist new-release
 * roundup. Must stay in sync with
 * models/notification.NotificationEntityArtistReleaseDigest.
 *
 * Its entity_id is the READER's user id, not an artist, release or show id.
 */
export const NOTIFICATION_ENTITY_ARTIST_RELEASE_DIGEST =
  'artist_release_digest' as const

/** isCommentNotification returns true for the PSY-595 comment row types. */
export function isCommentNotification(entry: NotificationLogEntry): boolean {
  return (
    entry.entity_type === NOTIFICATION_ENTITY_COMMENT_REPLY ||
    entry.entity_type === NOTIFICATION_ENTITY_COMMENT_MENTION
  )
}

/** isRequestNotification returns true for the PSY-890 request-fulfillment row. */
/**
 * Server-built deep links (`comment_url`, `request_url`, `alert_show_url`) are
 * ABSOLUTE URLs.
 * Rendered as-is in a <Link>, a same-origin absolute href triggers a full
 * browser navigation, which cancels the in-flight scoped mark-read POST
 * fired from the same click (read-on-click is load-bearing since the
 * PSY-1018 view-clears-count reversal). Rewriting same-origin URLs to
 * relative paths keeps navigation client-side so the mutation survives.
 * Cross-origin and malformed URLs pass through untouched. No-op during SSR
 * (notification queries only run client-side).
 */
export function toRelativeIfSameOrigin(href: string): string {
  if (!/^https?:\/\//.test(href)) return href
  if (typeof window === 'undefined') return href
  try {
    const url = new URL(href)
    if (url.origin === window.location.origin) {
      return url.pathname + url.search + url.hash
    }
  } catch {
    // Malformed URL — render it untouched.
  }
  return href
}

/**
 * The app path an alert URL names, for a caller that renders on the server.
 *
 * The backend builds alert_show_url, alert_venue_url and alert_release_url from
 * FRONTEND_URL, so each always names a page of this app, and its path is that
 * page on whichever origin is serving (apex or www). Unlike
 * `toRelativeIfSameOrigin` it needs no `window`, so a server render and the
 * hydrating client produce the SAME href. Only for those server-built alert
 * URLs: a URL that may name another site must keep its origin.
 */
export function toAppPath(href: string): string {
  if (!/^https?:\/\//.test(href)) return href
  try {
    const url = new URL(href)
    return url.pathname + url.search + url.hash
  } catch {
    return href
  }
}

/**
 * What every alert-row surface (bell, inbox, Home) prints and links when a
 * row's enrichment came back empty (a merged artist, a deleted show or venue,
 * a roundup whose members are all gone). The notification still happened, so
 * the row degrades instead of disappearing; one copy keeps the surfaces saying
 * and opening the same thing for the same row.
 */
export const ALERT_ROW_FALLBACK = {
  artistSubject: 'An artist you follow',
  venueSubject: 'A venue you follow',
  releaseSubject: 'Artists you follow',
  showHref: '/shows',
  venueHref: '/venues',
  releaseHref: '/library',
} as const

/**
 * The weekly release roundup's verb. "Last week": the row is delivered only
 * after its UTC week has closed.
 */
export function releaseDigestVerb(releaseCount: number | undefined): string {
  return releaseCount === 1
    ? 'added a release last week'
    : 'added releases last week'
}

const NOTIFICATION_ARRIVAL_FRAGMENT = '#notification-'

/**
 * Where a surface outside the inbox sends a reader to see ONE inbox row: the
 * Notifications page, with the row named in the URL fragment. A fragment,
 * not a query parameter, because the browser never sends it to the server, so
 * the page's server render cannot depend on it; the page reads it on the
 * client, where its rows load.
 */
export function notificationArrivalHref(notificationId: number): string {
  return `/notifications${NOTIFICATION_ARRIVAL_FRAGMENT}${notificationId}`
}

/**
 * The row id a `notificationArrivalHref` fragment names, or null for any other
 * fragment (including none).
 */
export function arrivalNotificationId(hash: string): number | null {
  if (!hash.startsWith(NOTIFICATION_ARRIVAL_FRAGMENT)) return null
  const digits = hash.slice(NOTIFICATION_ARRIVAL_FRAGMENT.length)
  if (!/^\d+$/.test(digits)) return null
  const id = Number(digits)
  return Number.isSafeInteger(id) ? id : null
}

function normalizeAlertShows(
  shows: AlertShowItem[] | null | undefined
): AlertShowItem[] | null | undefined {
  if (!shows) return shows
  let changed = false
  const normalized = shows.map(show => {
    const url = show.url ? toRelativeIfSameOrigin(show.url) : show.url
    if (url === show.url) return show
    changed = true
    return { ...show, url }
  })
  return changed ? normalized : shows
}

/** Normalize one log entry's deep links for client-side navigation. */
export function normalizeNotificationDeepLinks(
  entry: NotificationLogEntry
): NotificationLogEntry {
  const comment_url = entry.comment_url
    ? toRelativeIfSameOrigin(entry.comment_url)
    : entry.comment_url
  const request_url = entry.request_url
    ? toRelativeIfSameOrigin(entry.request_url)
    : entry.request_url
  const alert_show_url = entry.alert_show_url
    ? toRelativeIfSameOrigin(entry.alert_show_url)
    : entry.alert_show_url
  const alert_venue_url = entry.alert_venue_url
    ? toRelativeIfSameOrigin(entry.alert_venue_url)
    : entry.alert_venue_url
  const alert_release_url = entry.alert_release_url
    ? toRelativeIfSameOrigin(entry.alert_release_url)
    : entry.alert_release_url
  const alert_shows = normalizeAlertShows(entry.alert_shows)
  if (
    comment_url === entry.comment_url &&
    request_url === entry.request_url &&
    alert_show_url === entry.alert_show_url &&
    alert_venue_url === entry.alert_venue_url &&
    alert_release_url === entry.alert_release_url &&
    alert_shows === entry.alert_shows
  ) {
    return entry
  }
  return {
    ...entry,
    comment_url,
    request_url,
    alert_show_url,
    alert_venue_url,
    alert_release_url,
    alert_shows,
  }
}

export function isRequestNotification(entry: NotificationLogEntry): boolean {
  return entry.entity_type === NOTIFICATION_ENTITY_REQUEST_FULFILLMENT_PROPOSED
}

/**
 * isArtistShowAlertNotification returns true for the PSY-1896 row created when
 * an artist the user follows announces a show.
 */
export function isArtistShowAlertNotification(
  entry: NotificationLogEntry
): boolean {
  return entry.entity_type === NOTIFICATION_ENTITY_ARTIST_SHOW_ALERT
}

/**
 * isVenueShowAlertNotification returns true for the PSY-1895 row created when a
 * venue the user follows announces new shows.
 */
export function isVenueShowAlertNotification(
  entry: NotificationLogEntry
): boolean {
  return entry.entity_type === NOTIFICATION_ENTITY_VENUE_SHOW_ALERT
}

/** isArtistReleaseDigestNotification returns true for the weekly release roundup row. */
export function isArtistReleaseDigestNotification(
  entry: NotificationLogEntry
): boolean {
  return entry.entity_type === NOTIFICATION_ENTITY_ARTIST_RELEASE_DIGEST
}

/** Notification filter ownership (PSY-1467). Must stay in sync with
 * models/notification.FilterSource* on the Go side. */
export const FILTER_SOURCE_USER = 'user' as const
export const FILTER_SOURCE_MANAGED = 'managed' as const
export type FilterSource =
  | typeof FILTER_SOURCE_USER
  | typeof FILTER_SOURCE_MANAGED

/** Notification filter response from the API */
export interface NotificationFilter {
  id: number
  name: string
  /** 'user' = settings-authored; 'managed' = entity-page quick toggle (PSY-1467) */
  source: FilterSource
  is_active: boolean
  artist_ids?: number[] | null
  venue_ids?: number[] | null
  label_ids?: number[] | null
  tag_ids?: number[] | null
  exclude_tag_ids?: number[] | null
  cities?: FilterCity[] | null
  price_max_cents?: number | null
  notify_email: boolean
  /** Stored but not acted on: a match always reaches the inbox. */
  notify_in_app: boolean
  notify_push: boolean
  match_count: number
  last_matched_at?: string | null
  created_at: string
  updated_at: string
}

/** Create filter request body */
export interface CreateFilterInput {
  name: string
  artist_ids?: number[]
  venue_ids?: number[]
  label_ids?: number[]
  tag_ids?: number[]
  exclude_tag_ids?: number[]
  cities?: FilterCity[]
  price_max_cents?: number | null
  notify_email?: boolean
}

/** Update filter request body (all fields optional) */
export interface UpdateFilterInput {
  name?: string
  is_active?: boolean
  artist_ids?: number[]
  venue_ids?: number[]
  label_ids?: number[]
  tag_ids?: number[]
  exclude_tag_ids?: number[]
  cities?: FilterCity[]
  price_max_cents?: number | null
  notify_email?: boolean
}

/** Entity types that support quick-create notification filters */
export const NOTIFY_ENTITY_TYPES = ['artist', 'venue', 'label', 'tag'] as const
export type NotifyEntityType = (typeof NOTIFY_ENTITY_TYPES)[number]

/**
 * Helper: format relative time for last_matched_at.
 *
 * Re-exports the canonical `formatTimeAgo` (PSY-780). Prior copy was missing
 * the month branch, so anything older than 5 weeks dropped straight to an
 * absolute date — the divergence was accidental, not a deliberate UX choice.
 */
export const formatTimeAgo = sharedFormatTimeAgo

/** Helper: build a human-readable summary of filter criteria */
export function getFilterSummary(filter: NotificationFilter): string {
  const parts: string[] = []

  if (filter.artist_ids?.length) {
    parts.push(
      `${filter.artist_ids.length} ${filter.artist_ids.length === 1 ? 'artist' : 'artists'}`
    )
  }
  if (filter.venue_ids?.length) {
    parts.push(
      `${filter.venue_ids.length} ${filter.venue_ids.length === 1 ? 'venue' : 'venues'}`
    )
  }
  if (filter.label_ids?.length) {
    parts.push(
      `${filter.label_ids.length} ${filter.label_ids.length === 1 ? 'label' : 'labels'}`
    )
  }
  if (filter.tag_ids?.length) {
    parts.push(
      `${filter.tag_ids.length} ${filter.tag_ids.length === 1 ? 'tag' : 'tags'}`
    )
  }
  if (filter.exclude_tag_ids?.length) {
    parts.push(
      `excluding ${filter.exclude_tag_ids.length} ${filter.exclude_tag_ids.length === 1 ? 'tag' : 'tags'}`
    )
  }
  if (filter.cities?.length) {
    parts.push(
      filter.cities.map(c => `${c.city}, ${c.state}`).join('; ')
    )
  }
  if (filter.price_max_cents != null) {
    if (filter.price_max_cents === 0) {
      parts.push('free only')
    } else {
      parts.push(`max $${(filter.price_max_cents / 100).toFixed(0)}`)
    }
  }

  return parts.length > 0 ? parts.join(' / ') : 'No criteria set'
}
