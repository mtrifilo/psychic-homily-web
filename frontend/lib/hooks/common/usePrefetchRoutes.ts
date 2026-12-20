import { useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { apiRequest } from '../../api'
import {
  SHOW_CITIES_FIRST_SCREEN_KEY,
  SHOW_CITIES_FIRST_SCREEN_URL,
  SHOWS_CALENDAR_FIRST_SCREEN_KEY,
  SHOWS_CALENDAR_FIRST_SCREEN_URL,
} from '@/features/shows/api'

/**
 * Warms the /shows rows (page 1 of the calendar) and its city facet during
 * browser idle time. Called from the homepage. It does not warm the month
 * histogram, so the route's fallback still shows its skeleton on arrival; what
 * it buys is that these two entries are already in the cache there.
 *
 * Keep it to /shows: every home load pays for each read here, visitors and
 * bots who never leave the home included. The facet entry is the one the home
 * list already reads, so on the home it costs no request of its own.
 *
 * Both entries reuse the `*_FIRST_SCREEN_*` constants rather than rebuilding a
 * key here, so this prefetch provably warms the entries an arriving `/shows`
 * reads. A viewer-specific key, such as one carrying the timezone, would warm
 * an entry that page never reads.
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

      // Shows page: city filters
      queryClient.prefetchQuery({
        queryKey: SHOW_CITIES_FIRST_SCREEN_KEY,
        queryFn: () => apiRequest(SHOW_CITIES_FIRST_SCREEN_URL),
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
