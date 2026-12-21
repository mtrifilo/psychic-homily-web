'use client'

import { useQuery } from '@tanstack/react-query'
import { apiRequest } from '@/lib/api'
import { MAX_STATION_PREVIEW_SLUGS, radioEndpoints, radioQueryKeys } from '../api'
import type { RadioStationPreview, RadioStationPreviewsResponse } from '../types'

/** How long a fully read answer stays fresh: 60 s, as in useStationNowPlaying,
 *  because the live mark is the half that goes stale first. The cost is that
 *  the episode half, which useStationEpisodes keeps for 5 min, is re-read as
 *  often. */
const STATION_PREVIEWS_STALE_MS = 60 * 1000

/** Statuses that say "could not read in time", not "there is nothing": the
 *  server keeps reading past its wait bound, so asking again can succeed. */
const isTransient = (status: RadioStationPreview['status']) =>
  status === 'timeout' || status === 'error'

/** True when any station or half answered `timeout` or `error`. */
export function hasTransientAnswer(data: RadioStationPreviewsResponse | undefined) {
  return (data?.stations ?? []).some(
    entry =>
      isTransient(entry.status) ||
      isTransient(entry.latest_episode_status) ||
      isTransient(entry.now_playing_status)
  )
}

/**
 * Several stations' latest aired episode and now-playing payload in one
 * request, for at most MAX_STATION_PREVIEW_SLUGS distinct slugs. A station
 * that cannot be read answers inside the 200 with its own status, so one slow
 * or unknown station never fails the others.
 *
 * Because such an answer is a successful response, React Query's error
 * retries never see it. Instead, an answer with any `timeout` or `error` is
 * stale at once, so the next event that asks for fresh data asks again: a
 * mount, a visit, a network reconnect (and a window focus where the client
 * enables it). Nothing polls, and a station that could not be read shows no
 * data until then.
 *
 * `enabled: false` holds the request back (a caller waiting for its section
 * to near the viewport); cached data is still returned meanwhile.
 */
export function useStationPreviews(
  slugs: ReadonlyArray<string>,
  { enabled = true }: { enabled?: boolean } = {}
) {
  // The server refuses the whole list when it is too long or has a blank or
  // repeated slug, which would blank every station; fail loudly where a
  // developer or a test will see it.
  if (process.env.NODE_ENV !== 'production') {
    if (slugs.length > MAX_STATION_PREVIEW_SLUGS) {
      throw new Error(
        `useStationPreviews accepts at most ${MAX_STATION_PREVIEW_SLUGS} slugs, got ${slugs.length}`
      )
    }
    if (new Set(slugs).size !== slugs.length || slugs.some(slug => !slug.trim())) {
      throw new Error(`useStationPreviews needs distinct, non-blank slugs, got ${slugs.join(',')}`)
    }
  }
  const slugList = slugs.map(encodeURIComponent).join(',')
  return useQuery({
    queryKey: radioQueryKeys.stationPreviews(slugs),
    queryFn: () =>
      apiRequest<RadioStationPreviewsResponse>(
        `${radioEndpoints.STATION_PREVIEWS}?slugs=${slugList}`,
        { method: 'GET' }
      ),
    enabled: enabled && slugs.length > 0,
    staleTime: query =>
      hasTransientAnswer(query.state.data) ? 0 : STATION_PREVIEWS_STALE_MS,
  })
}
