'use client'

import { useQuery } from '@tanstack/react-query'
import { apiRequest } from '@/lib/api'
import { radioEndpoints, radioQueryKeys } from '../api'
import type { RadioStationPreviewsResponse } from '../types'

/**
 * Several stations' latest aired episode and now-playing payload in one
 * request. At most MAX_STATION_PREVIEW_SLUGS slugs: the server refuses a
 * longer list as a whole. A station that cannot be read answers inside the
 * 200 with its own status, so one slow or unknown station never fails the
 * others.
 *
 * staleTime matches useStationNowPlaying: the response carries the live
 * state, which is the half that goes stale first, so the live dot is no older
 * than on the station pages. The server caches now-playing for about 90 s, so
 * refetching sooner than that would mostly re-read its cache.
 *
 * `enabled: false` holds the request back (a caller waiting for its section
 * to near the viewport); cached data is still returned meanwhile.
 */
export function useStationPreviews(
  slugs: ReadonlyArray<string>,
  { enabled = true }: { enabled?: boolean } = {}
) {
  const slugList = slugs.map(encodeURIComponent).join(',')
  return useQuery({
    queryKey: radioQueryKeys.stationPreviews(slugs),
    queryFn: () =>
      apiRequest<RadioStationPreviewsResponse>(
        `${radioEndpoints.STATION_PREVIEWS}?slugs=${slugList}`,
        { method: 'GET' }
      ),
    enabled: enabled && slugs.length > 0,
    staleTime: 60 * 1000,
  })
}
