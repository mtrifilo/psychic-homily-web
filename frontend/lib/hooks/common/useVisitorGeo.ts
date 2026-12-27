'use client'

import { useState } from 'react'
import { queryOptions, useQuery } from '@tanstack/react-query'
import * as Sentry from '@sentry/nextjs'
import type { GeoLocation } from '@/lib/geo-default'
import {
  readCachedGeoAnswer,
  toGeoLocation,
  writeCachedGeoAnswer,
} from '@/lib/geo-client'
import { queryKeys } from '@/lib/queryClient'

/**
 * How long the `/api/geo` read may take before it counts as failed. `fetch`
 * rejects on a network error and not on a connection that hangs, and a caller
 * that shows a loading state until the answer lands would wait on that hang
 * for the life of the page. Generous enough for a cold edge invocation.
 */
const GEO_FETCH_TIMEOUT_MS = 5_000

/**
 * Only a 200 is an answer, "no city" included, and only an answer is kept for
 * the session. Everything else is a failed read, so a surface mounted later
 * asks again: one refusal must not cost the visitor their city on every page
 * until they close the tab.
 */
async function fetchVisitorGeo(): Promise<GeoLocation | null> {
  let res: Response
  let body: { geo?: unknown } | null
  try {
    res = await fetch('/api/geo', {
      signal: AbortSignal.timeout(GEO_FETCH_TIMEOUT_MS),
    })
    body = res.ok ? ((await res.json()) as { geo?: unknown } | null) : null
  } catch (error) {
    // Every caller has a default to fall back on, so this is a warning; it is
    // reported at all so that a broken edge route is visible.
    Sentry.captureException(error, {
      level: 'warning',
      tags: { service: 'visitor-geo' },
    })
    throw error
  }
  // Not reported: only a request that got no readable response is.
  if (!res.ok) throw new Error(`/api/geo answered ${res.status}`)

  const geo = toGeoLocation(body?.geo)
  writeCachedGeoAnswer(geo)
  return geo
}

const visitorGeoQuery = queryOptions({
  queryKey: queryKeys.geo.visitor,
  queryFn: fetchVisitorGeo,
  // `undefined` on the server and with nothing cached, which leaves the query
  // unanswered. A cached "no city" is `null`, which is an answer.
  initialData: readCachedGeoAnswer,
  staleTime: Infinity,
  retry: false,
  // The default mode pauses while the browser reports itself offline, and a
  // paused read never settles.
  networkMode: 'always',
})

/**
 * The visitor's IP-geo location: `undefined` until it is known, `null` when
 * there is none to use (no city, or the read failed), else the location.
 *
 * Every caller shares one request, one in-memory answer and one sessionStorage
 * entry. It is requested by the browser, only while some caller passes
 * `enabled`, and never on the server: the answer is one visitor's, and the
 * pages that use it are cached for everybody.
 *
 * The FIRST answer a caller gets is the one it keeps for as long as it is
 * mounted. After a failed read, another surface mounting asks again, and
 * without this that later answer would move a page already settled on its
 * default.
 *
 * Hydration: with a warm session cache the answer is returned on the first
 * render, where the server returned `undefined`. A server-rendered caller must
 * keep it out of its markup until after hydration.
 */
export function useVisitorGeo(enabled: boolean): GeoLocation | null | undefined {
  const [kept, setKept] = useState<GeoLocation | null | undefined>(undefined)
  const asking = enabled && kept === undefined
  const { data, isPending } = useQuery({ ...visitorGeoQuery, enabled: asking })

  if (asking && !isPending) {
    const answer = data ?? null
    setKept(answer)
    return answer
  }
  return kept
}
