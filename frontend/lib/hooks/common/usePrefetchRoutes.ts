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
 * Prefetches the /shows first screen during browser idle time. Called from
 * the homepage, so the step to /shows feels instant (served from the TanStack
 * Query cache).
 *
 * Keep it to /shows: every home load pays for each read here, visitors and
 * bots who never leave the home included. /venues needs none: the server
 * seeds the city facet its first paint waits on, and its rows follow the
 * visitor's city, which resolves in the browser.
 *
 * The two show entries reuse the `*_FIRST_SCREEN_*` constants rather than
 * rebuilding a key here, so this prefetch provably warms the entry an arriving
 * `/shows` reads instead of one that merely hashes the same today. It could not
 * before PSY-1678: this hook keyed on the viewer's real zone while `/shows`
 * first rendered against a canonical one, so the prefetch was a near-guaranteed
 * miss on arrival. Removing the timezone left one canonical answer for both.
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
