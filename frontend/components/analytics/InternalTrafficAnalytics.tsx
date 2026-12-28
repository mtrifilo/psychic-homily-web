'use client'

import { Analytics } from '@vercel/analytics/react'
import { useEffect } from 'react'
import {
  INTERNAL_FLAG_KEY,
  isInternalTraffic,
} from '@/lib/analytics/internalTraffic'
import { pageviewWithinDailyCap } from '@/lib/analytics/pageviewDailyCap'

/**
 * Vercel Web Analytics without internal traffic (PSY-1546).
 *
 * Internal traffic is a browser marked as the maintainer's own, or one a
 * program drives (`navigator.webdriver`): see `isInternalTraffic`. It is left
 * out here, of Speed Insights, of PostHog and of the visitor action counts.
 * Real traffic is small enough that development and smoke-test visits would
 * drown it, and Vercel's tools have no account to filter by.
 *
 * A browser marks itself by loading any page with `?internal=1`; `?internal=0`
 * clears the mark and does not bring an automated browser back in. The mark
 * persists in localStorage, so it is per browser profile and must be set once
 * on each device. PostHog reads it once per page load, so a tab already open
 * must be reloaded.
 *
 * Fails OPEN: if the flag can't be read (private mode, storage disabled, a
 * throwing localStorage), events are sent. Under-reporting real visitors is a
 * worse failure than counting a few of the maintainer's own.
 *
 * Pageviews are additionally subject to a per-browser daily budget; see
 * lib/analytics/pageviewDailyCap.ts for why. Non-pageview event types pass
 * through uncapped so a future custom event cannot be silently swallowed
 * here.
 */

const INTERNAL_PARAM = 'internal'

/** Apply `?internal=1` / `?internal=0` to the stored flag. Never throws. */
export function syncInternalFlagFromUrl(search: string): void {
  try {
    const value = new URLSearchParams(search).get(INTERNAL_PARAM)
    if (value === '1') window.localStorage.setItem(INTERNAL_FLAG_KEY, '1')
    else if (value === '0') window.localStorage.removeItem(INTERNAL_FLAG_KEY)
  } catch {
    // Storage unavailable — the flag simply can't be set on this browser.
  }
}

export default function InternalTrafficAnalytics() {
  useEffect(() => {
    syncInternalFlagFromUrl(window.location.search)
  }, [])

  return (
    <Analytics
      beforeSend={event => {
        if (isInternalTraffic()) return null
        if (
          event.type === 'pageview' &&
          !pageviewWithinDailyCap(new Date().toISOString().slice(0, 10))
        ) {
          return null
        }
        return event
      }}
    />
  )
}
