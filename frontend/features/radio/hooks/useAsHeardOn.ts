'use client'

/**
 * The "As heard on" reads of an artist or a release: a summary, and the same
 * list opened in place, a page at a time.
 */

import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { apiRequest } from '@/lib/api'
import { EXPANDED_PAGE_SIZE, nextPageOffset } from '@/lib/pagedList'
import { radioEndpoints, radioQueryKeys } from '../api'
import type { RadioAsHeardOnResponse, RadioPlayedEntityType } from '../types'

/** Radio shows the summary holds, at every width. */
export const AS_HEARD_ON_SUMMARY_ROWS = 10

const STALE_TIME_MS = 5 * 60 * 1000

interface AsHeardOnReadOptions {
  entityType: RadioPlayedEntityType
  entitySlug: string
  enabled?: boolean
}

/** The first `AS_HEARD_ON_SUMMARY_ROWS` radio shows and the total. */
export function useAsHeardOnSummary({ entityType, entitySlug, enabled = true }: AsHeardOnReadOptions) {
  return useQuery({
    queryKey: radioQueryKeys.asHeardOnSummary(entityType, entitySlug),
    queryFn: () =>
      apiRequest<RadioAsHeardOnResponse>(
        radioEndpoints.AS_HEARD_ON_PAGE(entityType, entitySlug, AS_HEARD_ON_SUMMARY_ROWS)
      ),
    enabled: enabled && entitySlug.length > 0,
    staleTime: STALE_TIME_MS,
  })
}

/** The list opened in place, `EXPANDED_PAGE_SIZE` radio shows a page. */
export function useAsHeardOnExpanded({ entityType, entitySlug, enabled = true }: AsHeardOnReadOptions) {
  return useInfiniteQuery({
    queryKey: radioQueryKeys.asHeardOnExpanded(entityType, entitySlug),
    queryFn: ({ pageParam }) =>
      apiRequest<RadioAsHeardOnResponse>(
        radioEndpoints.AS_HEARD_ON_PAGE(entityType, entitySlug, EXPANDED_PAGE_SIZE, pageParam)
      ),
    initialPageParam: 0,
    getNextPageParam: (lastPage, _pages, lastOffset) => nextPageOffset(lastOffset, lastPage.total),
    enabled: enabled && entitySlug.length > 0,
    staleTime: STALE_TIME_MS,
  })
}
