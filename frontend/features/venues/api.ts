/**
 * Venues API Configuration
 *
 * Co-located endpoint definitions and query keys for the venues feature.
 * Imported by venue hooks and re-exported from lib/api.ts and lib/queryClient.ts
 * for backward compatibility.
 */

import { API_BASE_URL } from '@/lib/api-base'
import { unpadNumericId } from '@/lib/utils/unpadNumericId'

// ============================================================================
// Endpoints
// ============================================================================

export const venueEndpoints = {
  LIST: `${API_BASE_URL}/venues`,
  CITIES: `${API_BASE_URL}/venues/cities`,
  SEARCH: `${API_BASE_URL}/venues/search`,
  GET: (venueIdOrSlug: string | number) => `${API_BASE_URL}/venues/${venueIdOrSlug}`,
  SHOWS: (venueIdOrSlug: string | number) => `${API_BASE_URL}/venues/${venueIdOrSlug}/shows`,
  // PSY-1753: venue-local calendar years that have at least one show, with
  // counts. Drives the past-shows year strip — the strip must never link a year
  // that would land on an empty page, so the years come from data, never from a
  // range the frontend invents.
  SHOW_YEARS: (venueIdOrSlug: string | number) =>
    `${API_BASE_URL}/venues/${venueIdOrSlug}/shows/years`,
  // PSY-1769: the same histogram at month resolution, for the past-shows pager's
  // range labels. Counts alone place every page's month span, so each page link
  // can say what is behind it without that page's rows ever being fetched.
  SHOW_MONTHS: (venueIdOrSlug: string | number) =>
    `${API_BASE_URL}/venues/${venueIdOrSlug}/shows/months`,
  // The shows a venue alert for one announcement day covers, which the venue
  // page marks New when it is opened from that alert (`alertDay.ts`).
  SHOWS_ANNOUNCED: (venueIdOrSlug: string | number, day: string) =>
    `${API_BASE_URL}/venues/${venueIdOrSlug}/shows/announced?day=${encodeURIComponent(day)}`,
  GENRES: (venueIdOrSlug: string | number) => `${API_BASE_URL}/venues/${venueIdOrSlug}/genres`,
  // PSY-365: venue-rooted co-bill graph endpoint.
  BILL_NETWORK: (venueIdOrSlug: string | number) =>
    `${API_BASE_URL}/venues/${venueIdOrSlug}/bill-network`,
  // PSY-1542: one-tap "this venue's info is still accurate". Numeric id only —
  // the backend refuses a slug here so a rate-limited write has exactly one
  // addressable identity per row.
  CONFIRM: (venueId: number) => `${API_BASE_URL}/venues/${venueId}/confirm`,
  UPDATE: (venueIdOrSlug: string | number) => `${API_BASE_URL}/venues/${venueIdOrSlug}`,
  DELETE: (venueIdOrSlug: string | number) => `${API_BASE_URL}/venues/${venueIdOrSlug}`,
} as const

// ============================================================================
// Shared venue-shows page parameters
// ============================================================================

/** Which side of "today" a venue-shows request asks for. */
export type VenueShowsTimeFilter = 'upcoming' | 'past' | 'all'

/**
 * The page of a venue's shows requested by surfaces that render a venue's list
 * in full without paging it: today the Atlas `VenuePanel`.
 *
 * It is NOT a rule every caller must obey. Surfaces that deliberately want a
 * different page say so and get their own entry — `VenueCard` fetches a compact
 * preview with a "view all" link out, and the collection graph's entity panel
 * only needs the next show. Before PSY-1698 the key ignored the limit, so
 * those smaller requests silently answered for the venue page (and vice
 * versa) depending purely on which one landed first.
 *
 * The venue PAGE no longer uses it: since PSY-1753 its two sections ask
 * different questions (`VENUE_UPCOMING_SHOWS_LIMIT` unpaginated, and a paged
 * past archive at `VENUE_PAST_SHOWS_PAGE_LIMIT`), so it no longer shares a
 * cache entry with the Atlas panel. That sharing was a bonus, not a
 * requirement — `showsPage()` keys on every parameter precisely so surfaces
 * asking different questions get different entries instead of one answering
 * for the other.
 */
export const VENUE_SHOWS_PAGE_LIMIT = 50

/**
 * Rows per page in the venue page's PAST shows archive (PSY-1753).
 *
 * Deliberately the same on every device: the page number is in a shareable
 * URL, so the same link has to mean the same rows on a phone and a desktop.
 */
export const VENUE_PAST_SHOWS_PAGE_LIMIT = 50

/**
 * The venue page's UPCOMING section is unpaginated, so it asks for the backend
 * maximum in one request (PSY-1753). Booking horizons bound the real number
 * far below this (~100 at the busiest venue observed); the cap exists so a
 * pathological venue degrades into a truncation note rather than an unbounded
 * page. `VenueShowsList` renders that note when `total` exceeds what came back.
 */
export const VENUE_UPCOMING_SHOWS_LIMIT = 200

/**
 * The venue page's upcoming-shows request: the ONE spelling of its cache key.
 *
 * Two readers must ask the same question: `VenueShowsList` hands it to
 * `useVenueShows`, and the venue route reads it to fetch the same rows on the
 * server and seed them under `venueQueryKeys.showsPage(venue.id, this)`. That
 * key is the one the hook registers for these arguments (it records `limit` as
 * sent and leaves `year` and `offset` unsent), so the seeded entry is the entry
 * the component reads.
 */
export const VENUE_UPCOMING_SHOWS_REQUEST = {
  timeFilter: 'upcoming',
  limit: VENUE_UPCOMING_SHOWS_LIMIT,
} as const satisfies { timeFilter: VenueShowsTimeFilter; limit: number }

/**
 * The server-side URL for {@link VENUE_UPCOMING_SHOWS_REQUEST}, by route slug.
 * It must send the parameters `useVenueShows` sends for that request; the page
 * tests compare the two.
 * Encodes the slug: route params arrive decoded, and a bare `%2F` or `%3F`
 * would re-point this server-side fetch at another backend path. A padded
 * numeric id is unpadded first (`unpadNumericId`).
 */
export function venueUpcomingShowsUrl(venueSlug: string): string {
  const params = new URLSearchParams()
  params.set('limit', String(VENUE_UPCOMING_SHOWS_REQUEST.limit))
  params.set('time_filter', VENUE_UPCOMING_SHOWS_REQUEST.timeFilter)
  return `${venueEndpoints.SHOWS(encodeURIComponent(unpadNumericId(venueSlug)))}?${params.toString()}`
}

// ============================================================================
// Query Keys
// ============================================================================

export const venueQueryKeys = {
  all: ['venues'] as const,
  list: (filters?: Record<string, unknown>) =>
    ['venues', 'list', filters] as const,
  cities: ['venues', 'cities'] as const,
  detail: (idOrSlug: string | number) => ['venues', 'detail', String(idOrSlug)] as const,
  search: (query: string) =>
    ['venues', 'search', query.toLowerCase()] as const,
  /**
   * The PREFIX every venue-shows entry lives under — an invalidation handle,
   * not a cache key. `showsPage()` builds the key an actual request lands on.
   */
  shows: (venueIdOrSlug: string | number) => ['venues', 'shows', String(venueIdOrSlug)] as const,
  /**
   * The cache key for one venue-shows REQUEST (PSY-1698).
   *
   * Every parameter that changes the response body is in the key, so two
   * surfaces share an entry exactly when they are asking the same question.
   * Before this, the key stopped at venue + time filter while `limit` still
   * varied per caller, so a compact 20-row preview and the venue page's 50-row
   * list collided: whichever request resolved first answered for both, for the
   * whole 5-minute staleTime, and which one that was depended on the order the
   * user happened to navigate in.
   *
   * NOTHING here is per-viewer, so a key a server computes is the key the
   * browser then looks under. The venue route relies on that: it seeds the
   * upcoming entry (`VENUE_UPCOMING_SHOWS_REQUEST`) server-side. `archiveApi.ts`
   * hands its rows over as `initialData` instead, which never depends on the
   * key. The endpoint reads no viewer timezone (the upcoming/past split is made
   * in each show's own venue-local day), so do not put a browser-only value in
   * this list.
   *
   * The identity segment is `String(venueIdOrSlug)`, and the two forms hash
   * differently. Callers are split: the venue page, the Atlas panel and
   * `VenueCard` pass the NUMERIC id resolved from a fetched venue, while the
   * collection entity panel passes a slug. A server seed must key on whatever
   * identity its consumer passes (the numeric id, for the venue route); one
   * keyed on the other form misses silently, and the page just stops being
   * server-rendered, with no error.
   *
   * Extends `shows()` rather than replacing it so the coarse `['venues']`
   * invalidation in `createInvalidateQueries` keeps prefix-matching every page.
   */
  showsPage: (
    venueIdOrSlug: string | number,
    params: {
      timeFilter: VenueShowsTimeFilter
      /** Omit for "not sent" — the backend's own default then applies. */
      limit?: number
      /** Venue-local calendar year filter. Omit for "every year" (PSY-1753). */
      year?: number
      /** Rows skipped. Omit for the first page (PSY-1753). */
      offset?: number
      /** Party nights left out. Omit where they are listed. */
      excludePartyNights?: boolean
    },
  ) =>
    [
      ...venueQueryKeys.shows(venueIdOrSlug),
      params.timeFilter,
      // All normalized to null so "not sent" is ONE key rather than a hole
      // that hashes differently from an explicit undefined. Callers must pass
      // what the request actually sent, not what they were handed.
      params.limit ?? null,
      params.year ?? null,
      params.offset ?? null,
      params.excludePartyNights ?? false,
    ] as const,
  /**
   * The year histogram behind the past-shows year strip (PSY-1753).
   *
   * Keyed under the same `shows()` prefix as the pages it navigates, so the
   * coarse `['venues']` invalidation and any per-venue shows invalidation
   * clear the strip and the rows together — a strip that outlived its rows
   * would link years that no longer have any.
   *
   * `'years'` cannot collide with a `showsPage()` key: the slot it occupies
   * there holds a `VenueShowsTimeFilter`, which is only ever
   * upcoming/past/all.
   */
  showYears: (
    venueIdOrSlug: string | number,
    timeFilter: VenueShowsTimeFilter,
  ) =>
    [...venueQueryKeys.shows(venueIdOrSlug), 'years', timeFilter] as const,
  /**
   * The month histogram behind the past-shows pager's range labels (PSY-1769).
   *
   * Same prefix and the same reasoning as `showYears`: labels that outlived
   * their rows would name months the pages no longer cover, so both are cleared
   * by any invalidation that clears the rows. `'months'` cannot collide with a
   * `showsPage()` key for the same reason `'years'` cannot — that slot only ever
   * holds a `VenueShowsTimeFilter`.
   *
   * NOT keyed on the active year: the histogram spans every year, and the
   * year-scoped views slice it client-side. One entry per venue therefore serves
   * every year the reader visits, and switching years cannot leave the pager
   * briefly labelled from the year they just left.
   */
  showMonths: (
    venueIdOrSlug: string | number,
    timeFilter: VenueShowsTimeFilter,
  ) =>
    [...venueQueryKeys.shows(venueIdOrSlug), 'months', timeFilter] as const,
  /**
   * The shows a venue announced on one venue-local day (`YYYY-MM-DD`). Under
   * the `shows()` prefix so any invalidation that clears the rows clears the
   * marks with them. `'announced'` cannot collide with a `showsPage()` key:
   * that slot only ever holds a `VenueShowsTimeFilter`.
   */
  showsAnnounced: (venueIdOrSlug: string | number, day: string) =>
    [...venueQueryKeys.shows(venueIdOrSlug), 'announced', day] as const,
  genres: (venueIdOrSlug: string | number) => ['venues', 'genres', String(venueIdOrSlug)] as const,
  // PSY-365: bill-network cache is keyed by venue + active window so
  // toggling all/12m/year cycles through cache entries instead of refetching.
  billNetwork: (
    venueIdOrSlug: string | number,
    window: string,
    year?: number,
  ) =>
    [
      'venues',
      'bill-network',
      String(venueIdOrSlug),
      window,
      year ?? null,
    ] as const,
} as const

/**
 * The exact `showsPage` parameters for one page of the venue page's PAST shows
 * archive (PSY-1753).
 *
 * The key must record what the request ACTUALLY SENT, not what the caller was
 * handed: `showsPage` distinguishes `0` from "absent", so page 1 built with an
 * explicit `offset: 0` hashes differently from the request that omits it, and
 * would miss the entry the route's server-seeded `initialShows` lands on. One
 * function for both halves is what makes that class of miss impossible rather
 * than merely unlikely.
 *
 * It used to have a second reader: the archive peeked at neighbouring pages'
 * cache entries to label each page button. That is gone (PSY-1769) — the labels
 * come from a month histogram now — so this has one caller. The normalization is
 * NOT dead with it; the seeding path above still depends on it exactly.
 *
 * @param page 1-based page number.
 * @param year Venue-local calendar year, or null for every year.
 */
export const venuePastShowsPageParams = (
  page: number,
  year: number | null,
) => ({
  timeFilter: 'past' as const,
  limit: VENUE_PAST_SHOWS_PAGE_LIMIT,
  year: year ?? undefined,
  // `|| undefined` rather than a ternary: page 1's offset is 0, which the key
  // must record as "not sent" because the request does not send it.
  offset: (page - 1) * VENUE_PAST_SHOWS_PAGE_LIMIT || undefined,
})

// ============================================================================
// Directory page size
// ============================================================================

/**
 * The page size the directory requests, and pages through with `offset`.
 *
 * Declared here rather than beside the pager's arithmetic because the query KEY
 * is built in this module: the number that sizes a page and the number the key
 * records have to be one value.
 */
export const VENUE_LIST_PAGE_LIMIT = 50
