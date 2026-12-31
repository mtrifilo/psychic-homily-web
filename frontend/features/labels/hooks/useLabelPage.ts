'use client'

/**
 * The label page's paged reads: a summary of each list, and the same list
 * opened in place, 100 rows a page.
 */

import {
  keepPreviousData,
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { apiRequest } from '@/lib/api'
import { EXPANDED_PAGE_SIZE, nextPageOffset } from '@/lib/pagedList'
import { labelEndpoints, labelQueryKeys } from '../api'
import {
  LABEL_ROSTER_NAMES,
  LABEL_SUMMARY_ROWS,
  LABEL_UPCOMING_NEAR_LIMIT,
  NO_NEAR_CITIES,
} from '../labelPage'
import type { LabelCatalogPage, LabelProfile, LabelRosterPage, LabelShowsPage, LabelTouring } from '../types'

interface LabelReadOptions {
  labelIdOrSlug: string | number
  enabled?: boolean
}

/** The roster summary: the first `LABEL_ROSTER_NAMES` artists A to Z, and the total. */
export function useLabelRosterSummary({ labelIdOrSlug, enabled = true }: LabelReadOptions) {
  return useQuery({
    queryKey: labelQueryKeys.rosterSummary(labelIdOrSlug),
    queryFn: () =>
      apiRequest<LabelRosterPage>(
        labelEndpoints.ROSTER_PAGE(labelIdOrSlug, LABEL_ROSTER_NAMES)
      ),
    enabled,
  })
}

/** The roster opened in place, `EXPANDED_PAGE_SIZE` artists a page. */
export function useLabelRosterExpanded({ labelIdOrSlug, enabled = true }: LabelReadOptions) {
  return useInfiniteQuery({
    queryKey: labelQueryKeys.rosterExpanded(labelIdOrSlug),
    queryFn: ({ pageParam }) =>
      apiRequest<LabelRosterPage>(
        labelEndpoints.ROSTER_PAGE(labelIdOrSlug, EXPANDED_PAGE_SIZE, pageParam)
      ),
    initialPageParam: 0,
    getNextPageParam: (lastPage, _pages, lastOffset) => nextPageOffset(lastOffset, lastPage.total),
    enabled,
  })
}

/**
 * The catalog summary: the newest `LABEL_SUMMARY_ROWS` releases and the total.
 * The whole catalog lives on `/releases?label_id=`.
 */
export function useLabelCatalogSummary({ labelIdOrSlug, enabled = true }: LabelReadOptions) {
  return useQuery({
    queryKey: labelQueryKeys.catalogSummary(labelIdOrSlug),
    queryFn: () =>
      apiRequest<LabelCatalogPage>(
        labelEndpoints.CATALOG_PAGE(labelIdOrSlug, LABEL_SUMMARY_ROWS)
      ),
    enabled,
  })
}

/**
 * The label's profile: roster-derived sound, home metros and stations, and the
 * labels that share its artists. Everything it feeds is optional on the page, so
 * callers render nothing for a missing or failed read.
 */
export function useLabelProfile({ labelIdOrSlug, enabled = true }: LabelReadOptions) {
  return useQuery({
    queryKey: labelQueryKeys.profile(labelIdOrSlug),
    queryFn: () => apiRequest<LabelProfile>(labelEndpoints.PROFILE(labelIdOrSlug)),
    enabled,
  })
}

interface LabelUpcomingOptions extends LabelReadOptions {
  /** The near cities in the `?cities=` wire format; empty for no Near group. */
  cities: string
}

interface LabelUpcomingSummaryOptions extends LabelUpcomingOptions {
  /** The visitor's cities are still being worked out, so `cities` may change. */
  cityPending?: boolean
}

/**
 * The Upcoming summary, one row per artist: Near (at most
 * `LABEL_UPCOMING_NEAR_LIMIT`) and the first `LABEL_SUMMARY_ROWS` of Everywhere.
 *
 * While a visitor's city answer moves the key, the rows already on screen stay
 * (the previous key's, else the server's no-city rows) rather than blanking the
 * page's lead section.
 *
 * While the city is pending, rows already held (the server's seed) are not
 * re-asked: the settled answer may change the key, and that read is the one
 * worth making. With nothing held the read goes out at once, so a missing seed
 * never leaves the section waiting on the city answer.
 */
export function useLabelUpcomingSummary({
  labelIdOrSlug,
  cities,
  cityPending = false,
  enabled = true,
}: LabelUpcomingSummaryOptions) {
  const queryClient = useQueryClient()
  return useQuery({
    queryKey: labelQueryKeys.upcomingSummary(labelIdOrSlug, cities),
    queryFn: () =>
      apiRequest<LabelTouring>(
        labelEndpoints.TOURING(labelIdOrSlug, {
          cities,
          nearLimit: LABEL_UPCOMING_NEAR_LIMIT,
          limit: LABEL_SUMMARY_ROWS,
        })
      ),
    placeholderData: previous =>
      keepPreviousData(previous) ??
      queryClient.getQueryData<LabelTouring>(
        labelQueryKeys.upcomingSummary(labelIdOrSlug, NO_NEAR_CITIES)
      ),
    enabled: query => enabled && (!cityPending || query.state.data === undefined),
  })
}

/**
 * One roster artist's upcoming shows, soonest first. One page: the rare artist
 * with more than `EXPANDED_PAGE_SIZE` has the rest in the list by date.
 */
export function useLabelArtistShows({
  labelIdOrSlug,
  artistId,
  enabled = true,
}: LabelReadOptions & { artistId: number }) {
  return useQuery({
    queryKey: labelQueryKeys.artistShows(labelIdOrSlug, artistId),
    queryFn: () =>
      apiRequest<LabelShowsPage>(
        labelEndpoints.SHOWS(labelIdOrSlug, {
          cities: NO_NEAR_CITIES,
          artistId,
          nearLimit: 0,
          limit: EXPANDED_PAGE_SIZE,
        })
      ),
    select: page => page.everywhere.shows ?? [],
    enabled,
  })
}

/**
 * The list by date, opened in place: every Near show (up to a page), and Everywhere 100
 * rows a page. The Near cap is the same on every page of this list, which is
 * what keeps Everywhere's paging free of the Near rows.
 *
 * Opened before the visitor's city settles, the list reads at once rather than
 * waiting on an answer that may never come; when the city then moves the key,
 * the opened rows stay on screen until the new list arrives.
 */
export function useLabelUpcomingExpanded({
  labelIdOrSlug,
  cities,
  enabled = true,
}: LabelUpcomingOptions) {
  return useInfiniteQuery({
    queryKey: labelQueryKeys.upcomingExpanded(labelIdOrSlug, cities),
    queryFn: ({ pageParam }) =>
      apiRequest<LabelShowsPage>(
        labelEndpoints.SHOWS(labelIdOrSlug, {
          cities,
          nearLimit: EXPANDED_PAGE_SIZE,
          limit: EXPANDED_PAGE_SIZE,
          offset: pageParam,
        })
      ),
    initialPageParam: 0,
    getNextPageParam: (lastPage, _pages, lastOffset) => nextPageOffset(lastOffset, lastPage.everywhere.total),
    placeholderData: keepPreviousData,
    enabled,
  })
}
