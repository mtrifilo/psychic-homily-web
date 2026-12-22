import * as Sentry from '@sentry/nextjs'
import { createBuildTimeApiSignal } from '@/lib/build-time-api'
import {
  DataCacheBudgetError,
  readJsonWithinDataCacheBudget,
} from '@/lib/data-cache-budget/assert'
import {
  FIRST_SCREEN_FETCH_TIMEOUT_MS,
  FIRST_SCREEN_REVALIDATE_SECONDS,
} from '@/lib/ssr/fetchListPayload'
import { reportServerFetchFailure } from '@/lib/ssr/reportServerFetchFailure'
import { serverReadFetch } from '@/lib/ssr/serverReadFetch'
import { serverReadHeaders } from '@/lib/ssr/serverReadHeaders'
import type { LabelShowsPage } from './types'

const SERVICE = 'label-page-shows'

function isShowGroup(value: unknown): boolean {
  if (value === null || typeof value !== 'object') return false
  const group = value as Record<string, unknown>
  return Array.isArray(group.shows) && typeof group.total === 'number'
}

/**
 * The label page's first-screen Upcoming read, server side, or `null` when it
 * did not produce a usable body.
 *
 * `fetchListPayload`'s twin for a body whose rows sit in two groups rather than
 * one top-level array, which that helper's shape check cannot name. Same
 * timeout, cache lifetime, reporting and budget rule; a `null` leaves the
 * section to its own client fetch.
 */
export async function fetchLabelShowsSeed(
  url: string,
  fetchImpl: typeof fetch = fetch
): Promise<LabelShowsPage | null> {
  try {
    const res = await serverReadFetch(
      url,
      {
        headers: serverReadHeaders(),
        next: { revalidate: FIRST_SCREEN_REVALIDATE_SECONDS },
        signal: createBuildTimeApiSignal(FIRST_SCREEN_FETCH_TIMEOUT_MS),
      },
      fetchImpl
    )
    if (!res.ok) {
      reportServerFetchFailure({
        response: res,
        service: SERVICE,
        pathFamily: '/labels/{slug}/shows',
        notFoundIsAnswer: true,
      })
      return null
    }
    const body = await readJsonWithinDataCacheBudget<unknown>(url, res)
    const record = body as Record<string, unknown> | null
    if (
      record === null ||
      typeof record !== 'object' ||
      !isShowGroup(record.near) ||
      !isShowGroup(record.everywhere) ||
      typeof record.total_shows !== 'number' ||
      typeof record.total_cities !== 'number'
    ) {
      Sentry.captureMessage(`${SERVICE}: response is not a label shows body`, {
        level: 'error',
        tags: { service: SERVICE },
        extra: { url },
      })
      return null
    }
    // A nil element of a Go pointer slice marshals as null; one null row would
    // crash the row render through the seeded cache.
    const page = record as unknown as LabelShowsPage
    return {
      ...page,
      near: { ...page.near, shows: (page.near.shows ?? []).filter(show => show != null) },
      everywhere: {
        ...page.everywhere,
        shows: (page.everywhere.shows ?? []).filter(show => show != null),
      },
    }
  } catch (error) {
    if (error instanceof DataCacheBudgetError) throw error
    Sentry.captureException(error, { level: 'error', tags: { service: SERVICE } })
    return null
  }
}
