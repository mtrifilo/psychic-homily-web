/**
 * Labels API Configuration
 *
 * Co-located endpoint definitions and query keys for the labels feature.
 * Imported by label hooks and re-exported from lib/api.ts and lib/queryClient.ts
 * for backward compatibility.
 */

import { API_BASE_URL } from '@/lib/api-base'

// ============================================================================
// Endpoints
// ============================================================================

export const labelEndpoints = {
  LIST: `${API_BASE_URL}/labels`,
  SEARCH: `${API_BASE_URL}/labels/search`,
  /** Upcoming shows in `cities` (the `?cities=` wire format) per label, at most 100 ids. */
  NEAR_COUNTS: (labelIds: readonly number[], cities: string) =>
    `${API_BASE_URL}/labels/near-show-counts?${new URLSearchParams({ label_ids: labelIds.join(','), cities })}`,
  GET: (idOrSlug: string | number) => `${API_BASE_URL}/labels/${idOrSlug}`,
  CREATE: `${API_BASE_URL}/labels`,
  UPDATE: (labelId: string | number) => `${API_BASE_URL}/labels/${labelId}`,
  DELETE: (labelId: string | number) => `${API_BASE_URL}/labels/${labelId}`,
  ARTISTS: (idOrSlug: string | number) =>
    `${API_BASE_URL}/labels/${idOrSlug}/artists`,
  RELEASES: (idOrSlug: string | number) =>
    `${API_BASE_URL}/labels/${idOrSlug}/releases`,
  /** One page of the roster, A to Z. */
  ROSTER_PAGE: (idOrSlug: string | number, limit: number, offset = 0) =>
    `${API_BASE_URL}/labels/${idOrSlug}/artists?sort=name&${pageParams(limit, offset)}`,
  /** The newest `limit` releases, by release date then year. */
  CATALOG_PAGE: (idOrSlug: string | number, limit: number, offset = 0) =>
    `${API_BASE_URL}/labels/${idOrSlug}/releases?${pageParams(limit, offset)}`,
  /** Roster-derived sound, home metros and stations, and the label's mates. */
  PROFILE: (idOrSlug: string | number) => `${API_BASE_URL}/labels/${idOrSlug}/profile`,
  /** The roster's artists with a show booked, one row each, split like `SHOWS`. */
  TOURING: (idOrSlug: string | number, params: LabelTouringParams) => {
    const search = new URLSearchParams()
    if (params.cities) search.set('cities', params.cities)
    search.set('near_limit', String(params.nearLimit))
    search.set('limit', String(params.limit))
    return `${API_BASE_URL}/labels/${idOrSlug}/touring-artists?${search.toString()}`
  },
  /**
   * The roster's upcoming shows, split into Near (the given cities) and
   * Everywhere. Every page of one list must send the same `cities` and
   * `nearLimit`: Everywhere excludes the Near rows of the same request.
   */
  SHOWS: (idOrSlug: string | number, params: LabelShowsParams) => {
    const search = new URLSearchParams()
    if (params.cities) search.set('cities', params.cities)
    if (params.artistId !== undefined) search.set('artist_id', String(params.artistId))
    search.set('near_limit', String(params.nearLimit))
    search.set('limit', String(params.limit))
    search.set('offset', String(params.offset ?? 0))
    return `${API_BASE_URL}/labels/${idOrSlug}/shows?${search.toString()}`
  },
} as const

/** The query of `GET /labels/{id}/touring-artists`. */
export interface LabelTouringParams {
  /** The near cities in the `?cities=` wire format; empty for no Near group. */
  cities: string
  nearLimit: number
  limit: number
}

/** The query of one `GET /labels/{id}/shows` page. */
export interface LabelShowsParams extends LabelTouringParams {
  /** Only this roster artist's shows. */
  artistId?: number
  offset?: number
}

function pageParams(limit: number, offset: number): string {
  return offset > 0 ? `limit=${limit}&offset=${offset}` : `limit=${limit}`
}

// ============================================================================
// Query Keys
// ============================================================================

export const labelQueryKeys = {
  all: ['labels'] as const,
  list: (filters?: Record<string, unknown>) =>
    ['labels', 'list', filters] as const,
  nearCounts: (labelIds: readonly number[], cities: string) =>
    ['labels', 'near-counts', labelIds, cities] as const,
  search: (query: string) =>
    ['labels', 'search', query.toLowerCase()] as const,
  detail: (idOrSlug: string | number) => ['labels', 'detail', String(idOrSlug)] as const,
  roster: (idOrSlug: string | number) => ['labels', 'roster', String(idOrSlug)] as const,
  catalog: (idOrSlug: string | number) => ['labels', 'catalog', String(idOrSlug)] as const,
  // The label page's paged reads. Each is its own key rather than a variant of
  // `roster` or `catalog`: the artist page and the collection panel read those
  // unpaged, and a paged body under the same key would hand them a partial list.
  rosterSummary: (idOrSlug: string | number) =>
    ['labels', 'roster-summary', String(idOrSlug)] as const,
  rosterExpanded: (idOrSlug: string | number) =>
    ['labels', 'roster-expanded', String(idOrSlug)] as const,
  catalogSummary: (idOrSlug: string | number) =>
    ['labels', 'catalog-summary', String(idOrSlug)] as const,
  upcomingSummary: (idOrSlug: string | number, cities: string) =>
    ['labels', 'upcoming-summary', String(idOrSlug), cities] as const,
  artistShows: (idOrSlug: string | number, artistId: number) =>
    ['labels', 'artist-shows', String(idOrSlug), artistId] as const,
  upcomingExpanded: (idOrSlug: string | number, cities: string) =>
    ['labels', 'upcoming-expanded', String(idOrSlug), cities] as const,
  profile: (idOrSlug: string | number) => ['labels', 'profile', String(idOrSlug)] as const,
} as const
