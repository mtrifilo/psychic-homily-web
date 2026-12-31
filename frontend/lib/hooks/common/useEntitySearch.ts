'use client'

import { useQuery } from '@tanstack/react-query'
import { useDebounce } from 'use-debounce'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { artistEndpoints } from '@/features/artists/api'
import { venueEndpoints } from '@/features/venues/api'
import { releaseEndpoints } from '@/features/releases/api'
import { labelEndpoints } from '@/features/labels/api'
import { festivalEndpoints } from '@/features/festivals/api'
import { showEndpoints } from '@/features/shows/api'
import { radioEndpoints } from '@/features/radio/api'
import { getStationDetailUrl } from '@/features/radio/types'
import type { components } from '@/types/api'

// ============================================================================
// Types
// ============================================================================

export interface EntitySearchResult {
  id: number
  slug: string
  name: string
  /** Subtitle info (e.g., city/state, release type, year) */
  subtitle: string | null
  entityType: 'artist' | 'venue' | 'show' | 'release' | 'label' | 'festival' | 'tag'
  href: string
  /**
   * Only populated for tag results — surfaces the curated-tag mark in the
   * Cmd+K palette so users can distinguish official tags at a glance.
   */
  isOfficial?: boolean
}

export interface EntitySearchResults {
  artists: EntitySearchResult[]
  venues: EntitySearchResult[]
  shows: EntitySearchResult[]
  releases: EntitySearchResult[]
  labels: EntitySearchResult[]
  festivals: EntitySearchResult[]
  tags: EntitySearchResult[]
}

/**
 * A radio row of the site search: a station, or a show found by its name or
 * by its host's name. Kept apart from `EntitySearchResults` so the pickers,
 * which read every list in that shape, cannot come to offer radio rows.
 */
export interface RadioSearchResult {
  kind: 'station' | 'show'
  id: number
  name: string
  /** A show's host. Null for a station and for a show with no host stored. */
  hostName: string | null
  /** What tells this row from one of the same name: the place, the network or the station. */
  subtitle: string
  href: string
}

type RadioSearchResponse = components['schemas']['RadioSearchResponse']
type RadioSearchStationItem = components['schemas']['RadioSearchStation']
type RadioSearchShowItem = components['schemas']['RadioSearchShow']

// Response shapes from the backend search endpoints
interface ArtistSearchItem {
  id: number
  slug: string
  name: string
  city?: string | null
  state?: string | null
}

interface VenueSearchItem {
  id: number
  slug: string
  name: string
  city?: string
  state?: string
}

// PSY-372 / PSY-520: GET /shows/search row shape. Field names mirror
// backend `contracts.ShowSearchResult` exactly (snake_case on the wire).
// `event_date` is an ISO 8601 string per Go's time.Time JSON marshalling.
interface ShowSearchItem {
  id: number
  slug: string
  title: string
  headliner_name: string
  venue_name: string
  event_date: string
}

interface ReleaseSearchItem {
  id: number
  slug: string
  title: string
  release_type?: string
  release_year?: number | null
}

interface LabelSearchItem {
  id: number
  slug: string
  name: string
  city?: string | null
  state?: string | null
}

interface FestivalSearchItem {
  id: number
  slug: string
  name: string
  city?: string | null
  state?: string | null
  edition_year?: number
}

interface TagSearchItem {
  id: number
  slug: string
  name: string
  category: string
  usage_count: number
  is_official: boolean
}

// ============================================================================
// Mappers
// ============================================================================

function mapArtist(a: ArtistSearchItem): EntitySearchResult {
  const parts: string[] = []
  if (a.city && a.state) parts.push(`${a.city}, ${a.state}`)
  else if (a.city) parts.push(a.city)
  else if (a.state) parts.push(a.state)

  return {
    id: a.id,
    slug: a.slug,
    name: a.name,
    subtitle: parts.length > 0 ? parts.join(' ') : null,
    entityType: 'artist',
    href: `/artists/${a.slug}`,
  }
}

function mapVenue(v: VenueSearchItem): EntitySearchResult {
  const loc = v.city && v.state ? `${v.city}, ${v.state}` : v.city || v.state || null
  return {
    id: v.id,
    slug: v.slug,
    name: v.name,
    subtitle: loc,
    entityType: 'venue',
    href: `/venues/${v.slug}`,
  }
}

// PSY-372: shows are most recognizable by headliner+venue+date. Most shows
// have auto-generated titles, so we synthesize the full identifier label
// here and put it in `name`. Format mirrors the ticket spec exactly:
// "{Headliner} @ {Venue} · {Date}" (e.g. "Faetooth @ Valley Bar · Apr 15, 2026").
//
// Date formatting: the search row only carries the ISO event_date — there's
// no venue timezone in the payload to localize against, and search labels
// are identification, not show-up-time. Using the user's locale here is
// fine; venue-timezone formatting is reserved for show-detail UIs.
function mapShow(s: ShowSearchItem): EntitySearchResult {
  const date = new Date(s.event_date)
  const dateLabel = Number.isNaN(date.getTime())
    ? ''
    : date.toLocaleDateString('en-US', {
        month: 'short',
        day: 'numeric',
        year: 'numeric',
      })

  // Each segment is conditionally appended so a missing field (sparse data)
  // doesn't leak orphan separators into the label.
  const parts: string[] = []
  // A show with no artist is known by its title.
  const name = s.headliner_name || s.title
  if (name) parts.push(name)
  if (s.venue_name) parts.push(`@ ${s.venue_name}`)
  // Join headliner + venue with a space so we get "Faetooth @ Valley Bar".
  const left = parts.join(' ')
  const label =
    left && dateLabel ? `${left} · ${dateLabel}` : left || dateLabel

  return {
    id: s.id,
    slug: s.slug,
    name: label,
    subtitle: null,
    entityType: 'show',
    href: `/shows/${s.slug}`,
  }
}

function mapRelease(r: ReleaseSearchItem): EntitySearchResult {
  const parts: string[] = []
  if (r.release_type) parts.push(r.release_type)
  if (r.release_year) parts.push(String(r.release_year))
  return {
    id: r.id,
    slug: r.slug,
    name: r.title,
    subtitle: parts.length > 0 ? parts.join(' · ') : null,
    entityType: 'release',
    href: `/releases/${r.slug}`,
  }
}

function mapLabel(l: LabelSearchItem): EntitySearchResult {
  const loc = l.city && l.state ? `${l.city}, ${l.state}` : l.city || l.state || null
  return {
    id: l.id,
    slug: l.slug,
    name: l.name,
    subtitle: loc,
    entityType: 'label',
    href: `/labels/${l.slug}`,
  }
}

function mapFestival(f: FestivalSearchItem): EntitySearchResult {
  const parts: string[] = []
  if (f.city && f.state) parts.push(`${f.city}, ${f.state}`)
  if (f.edition_year) parts.push(String(f.edition_year))
  return {
    id: f.id,
    slug: f.slug,
    name: f.name,
    subtitle: parts.length > 0 ? parts.join(' · ') : null,
    entityType: 'festival',
    href: `/festivals/${f.slug}`,
  }
}

function mapTag(t: TagSearchItem): EntitySearchResult {
  const category = t.category.charAt(0).toUpperCase() + t.category.slice(1)
  return {
    id: t.id,
    slug: t.slug,
    name: t.name,
    subtitle: category,
    entityType: 'tag',
    href: `/tags/${t.slug}`,
    isOfficial: t.is_official,
  }
}

function mapRadioStation(station: RadioSearchStationItem): RadioSearchResult {
  // The generated type has `network` always present; the API sends null for a
  // station that belongs to no network.
  const network: RadioSearchStationItem['network'] | null = station.network ?? null
  const isChannel = network !== null && !network.is_flagship
  const place =
    station.city && station.state
      ? `${station.city}, ${station.state}`
      : station.city || station.state || null

  let subtitle = 'Station'
  if (isChannel) subtitle = `Channel · ${network.name}`
  else if (place) subtitle = `Station · ${place}`

  return {
    kind: 'station',
    id: station.id,
    name: station.name,
    hostName: null,
    subtitle,
    href: getStationDetailUrl(station.slug, network),
  }
}

function mapRadioShow(show: RadioSearchShowItem): RadioSearchResult {
  // The station directory's rule: dormant and retired shows are both inactive.
  const isInactive = show.lifecycle_state !== 'active'
  return {
    kind: 'show',
    id: show.id,
    name: show.name,
    hostName: show.host_name?.trim() || null,
    subtitle: isInactive ? `Inactive · ${show.station_name}` : show.station_name,
    href: `/radio/${show.station_slug}/${show.slug}`,
  }
}

// ============================================================================
// Query function
// ============================================================================

const MAX_RESULTS_PER_TYPE = 5

const EMPTY_RADIO_RESPONSE: RadioSearchResponse = { stations: [], shows: [] }

export interface EntitySearchOptions {
  /**
   * Also search radio stations and shows (one more request). Off unless asked
   * for: the collection and request pickers have no radio items to offer.
   */
  includeRadio?: boolean
}

/**
 * Internal shape returned by `fetchEntitySearch`. Carries the mapped results
 * plus an `allFailed` flag so the hook can distinguish a true empty
 * (every endpoint returned empty arrays) from a total outage (every
 * endpoint rejected and we swallowed the rejection per partial-failure
 * resilience). The flag is the only thing consumers need to switch the
 * UI from "no results" copy to "search unavailable" copy.
 */
interface FetchEntitySearchResult {
  results: EntitySearchResults
  /** Stations first, then shows, each in the order the endpoint ranked them. Empty unless radio was asked for. */
  radio: RadioSearchResult[]
  allFailed: boolean
}

/**
 * Helper: turn a settled promise result into either the resolved value
 * (so it flows through the existing mapper code unchanged) or the fallback
 * shape when the request rejected. We deliberately don't surface per-request
 * errors: partial failure resilience is intentional. The only signal kept
 * is whether every request rejected.
 */
function settledValue<T>(settled: PromiseSettledResult<T>, fallback: T): T {
  return settled.status === 'fulfilled' ? settled.value : fallback
}

/**
 * One-shot entity search across all types. Exported (PSY-845) so per-line
 * callers like AddItemsPicker's plain-text auto-match can fan out a search
 * for each pasted line WITHOUT the `useEntitySearch` hook's single-query +
 * debounce machinery (a hook can't be called once per line). The
 * `useEntitySearch` hook is still the canonical surface for an interactive
 * single search box; this is the underlying query for batch/per-line use.
 */
export async function fetchEntitySearch(
  query: string,
  { includeRadio = false }: EntitySearchOptions = {}
): Promise<FetchEntitySearchResult> {
  const encoded = encodeURIComponent(query)

  // Started before the entity requests are awaited, so it runs alongside them.
  // The endpoint cuts each of its two lists to `limit`, so the cap on shows is
  // set here and not left to the endpoint's default.
  const radioRequest = includeRadio
    ? Promise.allSettled([
        apiRequest<RadioSearchResponse>(
          `${radioEndpoints.SEARCH}?q=${encoded}&limit=${MAX_RESULTS_PER_TYPE}`
        ),
      ])
    : null

  // Fire all requests in parallel via allSettled so we can tally rejections
  // without losing the partial-failure resilience that .catch(() => …) on
  // Promise.all gave us. Individual rejections still degrade silently to an
  // empty group; the only new behaviour is detecting "every endpoint
  // rejected" so the hook can surface a banner instead of a silent zero.
  const settled = await Promise.allSettled([
    apiRequest<{ artists: ArtistSearchItem[]; count: number }>(
      `${artistEndpoints.SEARCH}?q=${encoded}`
    ),
    apiRequest<{ venues: VenueSearchItem[]; count: number }>(
      `${venueEndpoints.SEARCH}?q=${encoded}`
    ),
    apiRequest<{ shows: ShowSearchItem[]; count: number }>(
      `${showEndpoints.SEARCH}?q=${encoded}`
    ),
    apiRequest<{ releases: ReleaseSearchItem[]; count: number }>(
      `${releaseEndpoints.SEARCH}?q=${encoded}`
    ),
    apiRequest<{ labels: LabelSearchItem[]; count: number }>(
      `${labelEndpoints.SEARCH}?q=${encoded}`
    ),
    apiRequest<{ festivals: FestivalSearchItem[]; count: number }>(
      `${festivalEndpoints.SEARCH}?q=${encoded}`
    ),
    apiRequest<{ tags: TagSearchItem[] }>(
      `${API_ENDPOINTS.TAGS.SEARCH}?q=${encoded}`
    ),
  ])
  const radioS = radioRequest ? (await radioRequest)[0] : null

  const requests = radioS ? [...settled, radioS] : settled
  const allFailed = requests.every(s => s.status === 'rejected')

  const [artistsS, venuesS, showsS, releasesS, labelsS, festivalsS, tagsS] = settled
  const artists = settledValue(artistsS, { artists: [], count: 0 })
  const venues = settledValue(venuesS, { venues: [], count: 0 })
  const shows = settledValue(showsS, { shows: [], count: 0 })
  const releases = settledValue(releasesS, { releases: [], count: 0 })
  const labels = settledValue(labelsS, { labels: [], count: 0 })
  const festivals = settledValue(festivalsS, { festivals: [], count: 0 })
  const tags = settledValue(tagsS, { tags: [] })
  const radio = radioS
    ? settledValue(radioS, EMPTY_RADIO_RESPONSE)
    : EMPTY_RADIO_RESPONSE

  return {
    results: {
      artists: (artists.artists || []).slice(0, MAX_RESULTS_PER_TYPE).map(mapArtist),
      venues: (venues.venues || []).slice(0, MAX_RESULTS_PER_TYPE).map(mapVenue),
      shows: (shows.shows || []).slice(0, MAX_RESULTS_PER_TYPE).map(mapShow),
      releases: (releases.releases || []).slice(0, MAX_RESULTS_PER_TYPE).map(mapRelease),
      labels: (labels.labels || []).slice(0, MAX_RESULTS_PER_TYPE).map(mapLabel),
      festivals: (festivals.festivals || []).slice(0, MAX_RESULTS_PER_TYPE).map(mapFestival),
      tags: (tags.tags || []).slice(0, MAX_RESULTS_PER_TYPE).map(mapTag),
    },
    radio: [
      ...(radio.stations ?? []).map(mapRadioStation),
      ...(radio.shows ?? []).map(mapRadioShow),
    ],
    allFailed,
  }
}

/**
 * Flatten grouped search results into a single ordered list (PSY-845).
 * Order mirrors AddItemsPicker's existing `searchRows` memo so the per-line
 * auto-match and the interactive search list agree on candidate ordering.
 * Tags are intentionally EXCLUDED — they are not a collectible entity type
 * (CollectionEntityType has no `tag`), so a plain-text line must never
 * auto-match to a tag.
 */
export function flattenEntitySearchResults(
  results: EntitySearchResults
): EntitySearchResult[] {
  return [
    ...results.artists,
    ...results.shows,
    ...results.venues,
    ...results.releases,
    ...results.labels,
    ...results.festivals,
  ]
}

// ============================================================================
// Hook
// ============================================================================

const EMPTY_RESULTS: EntitySearchResults = {
  artists: [],
  venues: [],
  shows: [],
  releases: [],
  labels: [],
  festivals: [],
  tags: [],
}

const EMPTY_RADIO: RadioSearchResult[] = []

const EMPTY_FETCH_RESULT: FetchEntitySearchResult = {
  results: EMPTY_RESULTS,
  radio: EMPTY_RADIO,
  allFailed: false,
}

/**
 * Copy shown by both consumers (command palette + collection-detail Add
 * Items panel) when `searchError` flips true. Single-sourced here so the
 * two surfaces can't drift; capitalization follows the codebase's
 * user-facing-error convention.
 */
export const ENTITY_SEARCH_UNAVAILABLE_MESSAGE =
  'Search is temporarily unavailable. Try again in a moment.'

/**
 * Hook for searching entities across all types (artists, venues, shows,
 * releases, labels, festivals, tags). Used by the collection-detail
 * "Add Items" search panel and the Cmd+K command palette.
 *
 * Returns results grouped by entity type, limited to 5 per type, plus a
 * `searchError` flag that's true only when every request of the latest
 * fetch rejected. Consumers render `ENTITY_SEARCH_UNAVAILABLE_MESSAGE`
 * when the flag flips; otherwise a total backend outage looks identical
 * to "no matches" and users retype indefinitely against a dead backend.
 *
 * With `includeRadio`, `radio` holds the matching stations and shows and
 * `totalResults` counts them; without it `radio` is empty.
 *
 * Debounces input by default (300ms) and requires at least 2 characters.
 */
export function useEntitySearch(
  options: {
    query: string
    enabled?: boolean
    debounceMs?: number
  } & EntitySearchOptions
) {
  const { query, enabled = true, debounceMs = 300, includeRadio = false } = options
  const [debouncedQuery] = useDebounce(query.trim(), debounceMs)

  const isQueryLongEnough = debouncedQuery.length >= 2

  const result = useQuery({
    queryKey: ['entity-search', debouncedQuery, { includeRadio }],
    queryFn: () => fetchEntitySearch(debouncedQuery, { includeRadio }),
    enabled: enabled && isQueryLongEnough,
    staleTime: 5 * 60 * 1000,
    gcTime: 30 * 60 * 1000,
    placeholderData: EMPTY_FETCH_RESULT,
  })

  // `data` has the EntitySearchResults shape and nothing else. `radio` and
  // `searchError` are returned beside it, so a consumer that reads every list
  // in `data` (the pickers) never meets a radio row.
  const data = result.data?.results ?? EMPTY_RESULTS
  const radio = result.data?.radio ?? EMPTY_RADIO
  const searchError = result.data?.allFailed ?? false

  const totalResults =
    data.artists.length +
    data.venues.length +
    data.shows.length +
    data.releases.length +
    data.labels.length +
    data.festivals.length +
    data.tags.length +
    radio.length

  return {
    ...result,
    data,
    radio,
    totalResults,
    isSearching: isQueryLongEnough && result.isFetching,
    searchError,
  }
}
