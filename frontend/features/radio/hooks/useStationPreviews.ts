'use client'

import { useQuery, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from '@/lib/api'
import { MAX_STATION_PREVIEW_SLUGS, radioEndpoints, radioQueryKeys } from '../api'
import type { RadioStationPreview, RadioStationPreviewsResponse } from '../types'

type PreviewStatus = RadioStationPreview['status']

/** Statuses that say "could not read in time", not "there is nothing":
 *  the server keeps reading past its wait bound, so asking again can succeed. */
const isTransient = (status: PreviewStatus) => status === 'timeout' || status === 'error'

/** How long after a transient answer the one follow-up read waits. The
 *  server's wait bound is 4 s and the read it abandoned keeps filling its
 *  cache, so a few seconds later the answer is usually there. */
export const STATION_PREVIEWS_REREAD_MS = 5_000

/**
 * Merges a new response over the cached one: a half that now answers
 * `timeout` or `error` keeps its last `ok` value, so a slow refetch never
 * blanks a card that was showing data. `not_found` and `ok` always win.
 * When a station's lookup was transient its halves copy that status, so the
 * station is restored to `ok` along with whichever halves were `ok` before.
 */
export function keepLastGoodHalves(
  previous: RadioStationPreviewsResponse | undefined,
  next: RadioStationPreviewsResponse
): RadioStationPreviewsResponse {
  if (!previous?.stations || !next.stations) return next
  const before = new Map(previous.stations.map(entry => [entry.slug, entry]))
  return {
    ...next,
    stations: next.stations.map(entry => {
      const prior = before.get(entry.slug)
      if (prior?.status !== 'ok') return entry
      if (entry.status !== 'ok' && !isTransient(entry.status)) return entry
      const keepEpisode =
        isTransient(entry.latest_episode_status) &&
        prior.latest_episode_status === 'ok'
      const keepNowPlaying =
        isTransient(entry.now_playing_status) && prior.now_playing_status === 'ok'
      return {
        ...entry,
        status: 'ok',
        latest_episode: keepEpisode ? prior.latest_episode : entry.latest_episode,
        latest_episode_status: keepEpisode ? 'ok' : entry.latest_episode_status,
        now_playing: keepNowPlaying ? prior.now_playing : entry.now_playing,
        now_playing_status: keepNowPlaying ? 'ok' : entry.now_playing_status,
      }
    }),
  }
}

function hasTransientAnswer(data: RadioStationPreviewsResponse | undefined) {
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
 * or unknown station never fails the others. Because a transient station
 * answer is a successful response, React Query's error retries never see it:
 * the first response is re-read once after STATION_PREVIEWS_REREAD_MS when
 * any station or half answered `timeout` or `error`, and later responses
 * keep the last good half (keepLastGoodHalves).
 *
 * staleTime is 60 s, as in useStationNowPlaying: the live dot is the half
 * that goes stale first. The cost is that the episode half, which
 * useStationEpisodes keeps for 5 min, is re-read as often.
 *
 * `enabled: false` holds the request back (a caller waiting for its section
 * to near the viewport); cached data is still returned meanwhile.
 */
export function useStationPreviews(
  slugs: ReadonlyArray<string>,
  { enabled = true }: { enabled?: boolean } = {}
) {
  // The server refuses a longer list as a whole, which would blank every
  // station; fail loudly where a developer or a test will see it.
  if (process.env.NODE_ENV !== 'production' && slugs.length > MAX_STATION_PREVIEW_SLUGS) {
    throw new Error(
      `useStationPreviews accepts at most ${MAX_STATION_PREVIEW_SLUGS} slugs, got ${slugs.length}`
    )
  }
  const queryClient = useQueryClient()
  const queryKey = radioQueryKeys.stationPreviews(slugs)
  const slugList = slugs.map(encodeURIComponent).join(',')
  return useQuery({
    queryKey,
    queryFn: async () => {
      const next = await apiRequest<RadioStationPreviewsResponse>(
        `${radioEndpoints.STATION_PREVIEWS}?slugs=${slugList}`,
        { method: 'GET' }
      )
      return keepLastGoodHalves(
        queryClient.getQueryData<RadioStationPreviewsResponse>(queryKey),
        next
      )
    },
    enabled: enabled && slugs.length > 0,
    staleTime: 60 * 1000,
    refetchInterval: query =>
      query.state.dataUpdateCount === 1 && hasTransientAnswer(query.state.data)
        ? STATION_PREVIEWS_REREAD_MS
        : false,
  })
}
