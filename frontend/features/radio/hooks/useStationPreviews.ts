'use client'

import { useQuery, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from '@/lib/api'
import { MAX_STATION_PREVIEW_SLUGS, radioEndpoints, radioQueryKeys } from '../api'
import type { RadioStationPreview, RadioStationPreviewsResponse } from '../types'

type PreviewStatus = RadioStationPreview['status']

/** Statuses that say "could not read in time", not "there is nothing":
 *  the server keeps reading past its wait bound, so asking again can succeed. */
const isTransient = (status: PreviewStatus) => status === 'timeout' || status === 'error'

/** How long after a transient answer the one follow-up request waits. The
 *  server's wait bound is 4 s and the read it abandoned keeps filling its
 *  cache, so a few seconds later the answer is usually there. */
export const STATION_PREVIEWS_REREAD_MS = 5_000

/** The previews' staleTime: 60 s, as in useStationNowPlaying, because the
 *  live mark is the half that goes stale first. */
const STATION_PREVIEWS_STALE_MS = 60 * 1000

/**
 * Merges a new response over the cached one: a latest episode that now
 * answers `timeout` or `error` keeps its last `ok` value, so a slow refetch
 * does not blank a show name the card was showing (an aired episode does not
 * stop being the latest because a read was slow). A station whose lookup was
 * transient is restored to `ok` for that half. Now-playing is never carried:
 * the live mark claims only what the newest response says. `not_found` and
 * `ok` always win.
 */
export function keepLastAiredEpisode(
  previous: RadioStationPreviewsResponse | undefined,
  next: RadioStationPreviewsResponse
): RadioStationPreviewsResponse {
  if (!previous?.stations || !next.stations) return next
  const before = new Map(previous.stations.map(entry => [entry.slug, entry]))
  return {
    ...next,
    stations: next.stations.map(entry => {
      const prior = before.get(entry.slug)
      if (prior?.status !== 'ok' || prior.latest_episode_status !== 'ok') return entry
      if (!isTransient(entry.status) && entry.status !== 'ok') return entry
      if (!isTransient(entry.latest_episode_status)) return entry
      return {
        ...entry,
        status: 'ok',
        latest_episode: prior.latest_episode,
        latest_episode_status: 'ok',
      }
    }),
  }
}

/** True when any station or half answered `timeout` or `error`. */
export function hasTransientAnswer(data: RadioStationPreviewsResponse | undefined) {
  return (data?.stations ?? []).some(
    entry =>
      isTransient(entry.status) ||
      isTransient(entry.latest_episode_status) ||
      isTransient(entry.now_playing_status)
  )
}

function wait(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const timer = setTimeout(resolve, ms)
    signal.addEventListener(
      'abort',
      () => {
        clearTimeout(timer)
        reject(signal.reason)
      },
      { once: true }
    )
  })
}

/**
 * Several stations' latest aired episode and now-playing payload in one
 * request, for at most MAX_STATION_PREVIEW_SLUGS distinct slugs. A station
 * that cannot be read answers inside the 200 with its own status, so one slow
 * or unknown station never fails the others.
 *
 * Because a transient station answer is a successful response, React Query's
 * error retries never see it. Each read therefore asks at most twice: when an
 * answer has a `timeout` or `error`, it is shown at once and asked for again
 * after STATION_PREVIEWS_REREAD_MS. A failed second request keeps the first
 * answer and is not retried, so a struggling server gets one extra request,
 * never a loop.
 *
 * The cost of STATION_PREVIEWS_STALE_MS is that the episode half, which
 * useStationEpisodes keeps for 5 min, is re-read as often as the live mark.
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
  const url = `${radioEndpoints.STATION_PREVIEWS}?slugs=${slugs
    .map(encodeURIComponent)
    .join(',')}`
  return useQuery({
    queryKey,
    queryFn: async ({ signal }) => {
      const read = () =>
        apiRequest<RadioStationPreviewsResponse>(url, { method: 'GET', signal })
      const first = keepLastAiredEpisode(
        queryClient.getQueryData<RadioStationPreviewsResponse>(queryKey),
        await read()
      )
      if (!hasTransientAnswer(first)) return first

      // Written as already stale: if the read is cancelled during the wait
      // (the section unmounts), React Query reverts to this answer, and a
      // fresh timestamp would keep the next mount from asking again. While
      // the read runs, a mounting observer joins it rather than starting one.
      queryClient.setQueryData(queryKey, first, {
        updatedAt: Date.now() - STATION_PREVIEWS_STALE_MS,
      })
      await wait(STATION_PREVIEWS_REREAD_MS, signal)
      try {
        return keepLastAiredEpisode(first, await read())
      } catch (error) {
        if (signal.aborted) throw error
        return first
      }
    },
    enabled: enabled && slugs.length > 0,
    staleTime: STATION_PREVIEWS_STALE_MS,
  })
}
