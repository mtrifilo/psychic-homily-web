import { LIST_PAGE_SIZE } from '@/components/shared/paginationChrome'
import { radioEndpoints, radioQueryKeys } from './api'

/**
 * The exact request the feed on a bare `/radio/playlists` issues, and the
 * cache key it lands on. `app/radio/playlists/page.tsx` fetches the URL
 * server-side and seeds the key, so the first page's rows and the page links
 * are in the server HTML. The two only work as a pair: the page's test renders
 * the real feed over the seed.
 *
 * No directive: the server page imports this module, and a value from a
 * `'use client'` module reaches a server module as a client reference rather
 * than as the value.
 */
export const PLAYLISTS_FIRST_SCREEN_URL = `${radioEndpoints.RECENT_EPISODES}?limit=${LIST_PAGE_SIZE}`

export const PLAYLISTS_FIRST_SCREEN_KEY = radioQueryKeys.recentEpisodes({
  limit: LIST_PAGE_SIZE,
  offset: 0,
})

/** Search params that move the feed off that key. */
export const PLAYLISTS_FIRST_SCREEN_DEFEATING_PARAMS = ['page'] as const
