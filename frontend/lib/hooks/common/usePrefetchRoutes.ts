import { useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { apiRequest } from '../../api'
import {
  SHOWS_CALENDAR_FIRST_SCREEN_KEY,
  SHOWS_CALENDAR_FIRST_SCREEN_URL,
} from '@/features/shows/api'

/**
 * Warms the /shows rows (page 1 of the calendar) during browser idle time.
 * Called from the homepage. It does not warm the month histogram, so the route's
 * fallback still shows its skeleton on arrival; what it buys is that the rows are
 * already in the cache there.
 *
 * Keep it to the rows: every home load pays for each read here, visitors and
 * bots who never leave the home included. The city facet of /shows is not the
 * entry the home reads (HOME_SHOW_CITIES_FIRST_SCREEN_KEY), so warming it would
 * cost a request.
 *
 * It reuses the `*_FIRST_SCREEN_*` constants rather than rebuilding a key here,
 * so this prefetch provably warms the entry an arriving `/shows` reads. A
 * viewer-specific key, such as one carrying the timezone, would warm an entry
 * that page never reads.
 */
export function usePrefetchRoutes() {
  const queryClient = useQueryClient()

  useEffect(() => {
    const prefetch = () => {
      // Shows page: page 1 of the list
      queryClient.prefetchQuery({
        queryKey: SHOWS_CALENDAR_FIRST_SCREEN_KEY,
        queryFn: () => apiRequest(SHOWS_CALENDAR_FIRST_SCREEN_URL),
        staleTime: 5 * 60 * 1000,
      })
    }

    // Defer to idle time to avoid competing with rendering
    if ('requestIdleCallback' in window) {
      const id = window.requestIdleCallback(prefetch)
      return () => window.cancelIdleCallback(id)
    } else {
      const id = setTimeout(prefetch, 1000)
      return () => clearTimeout(id)
    }
  }, [queryClient])
}
