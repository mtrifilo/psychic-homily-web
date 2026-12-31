'use client'

import { ListPagination } from '@/components/shared/ListPagination'
import { LIST_PAGE_SIZE } from '@/components/shared/paginationChrome'
import { useRecentRadioEpisodes } from '@/features/radio'
import { useLastPageRedirect, useListPage } from '@/lib/hooks/common/useListPage'
import { cn } from '@/lib/utils'
import { LatestPlaylistsTable } from '../../_components/LatestPlaylistsTable'

const BASE_PATH = '/radio/playlists'

/**
 * The dial-wide latest-playlists feed, 50 to a `?page=`. Reuses the hub's
 * LatestPlaylistsTable so the row anatomy has one source of truth.
 */
export function PlaylistsFeed() {
  const { page, offset, pageHref } = useListPage(BASE_PATH)
  const feed = useRecentRadioEpisodes({ limit: LIST_PAGE_SIZE, offset })
  const { data, isLoading, isPlaceholderData, error } = feed
  const pastTheEnd = useLastPageRedirect(page, feed, pageHref)

  return (
    <div className={cn('transition-opacity duration-75', isPlaceholderData && 'opacity-60')}>
      {/* The table's columns are wider than a phone: it scrolls, not the page. */}
      <div className="overflow-x-auto">
        <LatestPlaylistsTable
          rows={data?.episodes}
          isLoading={isLoading || pastTheEnd}
          // A failed re-read of the rows on screen keeps them.
          error={data ? null : error}
        />
      </div>
      <ListPagination
        page={page}
        total={data?.total ?? 0}
        pageHref={pageHref}
        ariaLabel="Playlists pagination"
      />
    </div>
  )
}
