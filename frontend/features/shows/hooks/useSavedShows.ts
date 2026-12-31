'use client'

import {
  type InfiniteData,
  useQuery,
  useInfiniteQuery,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { queryKeys } from '@/lib/queryClient'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import {
  SAVED_SHOWS_COLLAPSED_COUNT,
  SAVED_SHOWS_PAGE_SIZE,
} from '../savedShowsConstants'
import { useAuthContext } from '@/lib/context/AuthContext'
import { retryWhileFailed } from '@/lib/retryFailedRead'
// Note: useSavedShows uses SAVED_SHOWS endpoints from lib/api (not show-specific)
import type {
  SavedShowsListResponse,
  SaveShowResponse,
  ShowSaveCount,
  SaveCountEntry,
  BatchSaveCountsResponse,
} from '../types'

interface UseSavedShowsOptions {
  limit?: number
  offset?: number
  enabled?: boolean
  // The context viewer id verbatim. These keys scope a cache entry to a
  // viewer, so a caller that converts the id first writes a second entry for
  // the same reader and the prefix invalidations below stop matching it.
  userId?: string
  timeFilter?: 'upcoming' | 'past'
  /**
   * Retry a failed read on its own until one succeeds, and on window focus,
   * for a surface that has no other way to recover while it stays open.
   */
  retryUntilRead?: boolean
}

/**
 * A page of the viewer's saved shows.
 *
 * Holds THE WRITE-SIDE RULE itself rather than leaving it to callers (see
 * AuthStatus in lib/context/AuthContext): this key carries the viewer's
 * identity, and a request issued while the profile is in flight still sends
 * their cookie, so the response would be written under the viewer-less key and
 * outlive the session. A caller's own `enabled` cannot protect a key its
 * siblings and the optimistic mutations share.
 */
export const useSavedShows = (options: UseSavedShowsOptions = {}) => {
  const {
    limit = 50,
    offset = 0,
    enabled = true,
    userId,
    timeFilter,
    retryUntilRead = false,
  } = options
  const { authStatus } = useAuthContext()

  const params = new URLSearchParams()
  params.set('limit', limit.toString())
  params.set('offset', offset.toString())
  if (timeFilter) params.set('time_filter', timeFilter)

  const endpoint = `${API_ENDPOINTS.SAVED_SHOWS.LIST}?${params.toString()}`

  return useQuery({
    queryKey: queryKeys.savedShows.list(userId, limit, offset, timeFilter),
    queryFn: async (): Promise<SavedShowsListResponse> => {
      return apiRequest<SavedShowsListResponse>(endpoint, {
        method: 'GET',
      })
    },
    enabled: enabled && authStatus !== 'pending' && !!userId,
    staleTime: 5 * 60 * 1000, // 5 minutes
    ...(retryUntilRead
      ? {
          refetchOnWindowFocus: true,
          refetchInterval: retryWhileFailed,
        }
      : {}),
  })
}

export {
  SAVED_SHOWS_COLLAPSED_COUNT,
  SAVED_SHOWS_PAGE_SIZE,
} from '../savedShowsConstants'

/**
 * Fetch a date-partitioned saved-show list a page at a time. The first request
 * is the collapsed row count, the second fills the list to one full page, and
 * every later one brings a full page.
 *
 * The offset is the number of rows held, not the number asked for: an unsave
 * patched out of the loaded pages has moved the server's later rows up by one
 * as well.
 */
export const useInfiniteSavedShows = (
  timeFilter: 'upcoming' | 'past',
  userId: string | undefined,
  enabled: boolean = true
) =>
  useInfiniteQuery({
    queryKey: queryKeys.savedShows.infiniteList(userId, timeFilter),
    initialPageParam: { offset: 0, limit: SAVED_SHOWS_COLLAPSED_COUNT },
    queryFn: async ({ pageParam }): Promise<SavedShowsListResponse> => {
      const params = new URLSearchParams({
        limit: pageParam.limit.toString(),
        offset: pageParam.offset.toString(),
        time_filter: timeFilter,
      })

      return apiRequest<SavedShowsListResponse>(
        `${API_ENDPOINTS.SAVED_SHOWS.LIST}?${params.toString()}`,
        { method: 'GET' }
      )
    },
    getNextPageParam: (lastPage, pages) => {
      // Not cut short on a page with no rows: unsaving can empty a loaded page
      // while the server still holds more.
      const nextOffset = pages.reduce(
        (loaded, page) => loaded + page.shows.length,
        0
      )
      if (nextOffset >= lastPage.total) return undefined
      return {
        offset: nextOffset,
        limit:
          pages.length === 1
            ? SAVED_SHOWS_PAGE_SIZE - nextOffset
            : SAVED_SHOWS_PAGE_SIZE,
      }
    },
    enabled,
    staleTime: 5 * 60 * 1000,
    // Offline, a request fails and says so. The default mode would hold it,
    // reporting neither a load nor an error, until the connection returned.
    networkMode: 'always',
  })

/**
 * Hook to fetch a single show's public save count (plus the caller's own
 * is_saved when authenticated). Uses optional auth, so it works logged-out.
 */
export const useShowSaveCount = (
  showId: number,
  isAuthenticated: boolean,
  enabled: boolean = true,
  userId?: string
) => {
  const { authStatus } = useAuthContext()
  return useQuery({
    queryKey: queryKeys.savedShows.count(
      showId,
      isAuthenticated,
      isAuthenticated ? userId : undefined
    ),
    queryFn: async (): Promise<ShowSaveCount> => {
      return apiRequest<ShowSaveCount>(API_ENDPOINTS.SAVE_COUNTS.SHOW(showId), {
        method: 'GET',
      })
    },
    // The count itself is public, so a settled-anonymous viewer still fetches;
    // this control paints what comes back. The pending term is the write-side
    // rule (see AuthStatus in lib/context/AuthContext).
    enabled:
      showId > 0 &&
      enabled &&
      authStatus !== 'pending' &&
      (!isAuthenticated || !!userId),
    staleTime: 2 * 60 * 1000,
  })
}

/**
 * Hook to fetch save counts for many shows in one request.
 *
 * Uses optional auth, so it serves anonymous visitors (counts only) and
 * authenticated ones (counts + is_saved) from the same endpoint. This single
 * call replaces the two the shows list used to fire — one for public counts,
 * one for the viewer's own saved state.
 */
export const useShowSaveCountBatch = (
  showIds: number[],
  isAuthenticated: boolean,
  userId?: string,
  enabled: boolean = true
) => {
  const { authStatus } = useAuthContext()
  return useQuery({
    queryKey: queryKeys.savedShows.countBatch(
      showIds,
      isAuthenticated,
      isAuthenticated ? userId : undefined
    ),
    queryFn: async (): Promise<Record<string, SaveCountEntry>> => {
      const response = await apiRequest<BatchSaveCountsResponse>(
        API_ENDPOINTS.SAVE_COUNTS.BATCH,
        {
          method: 'POST',
          body: JSON.stringify({ show_ids: showIds }),
        }
      )
      return response.saves
    },
    // Same viewer-keyed hazard as the single-item read, on the highest-traffic
    // path: a list holds one of these for every row on screen.
    //
    // Disabling it cannot start a per-row request storm, by either of the two
    // routes a caller takes to `saveData`: `batchedSaveFor` maps an absent
    // result to 'pending' (ShowList, HomeShowList), and the chart call sites
    // pass a truthy zeroed fallback instead of undefined. `resolveBatchedSaveData`
    // reports `shouldSelfFetch: false` for both. A NEW caller that passes a bare
    // `data?.[id]` would break that, which is why the two safe shapes are named.
    enabled:
      showIds.length > 0 &&
      enabled &&
      authStatus !== 'pending' &&
      (!isAuthenticated || !!userId),
    staleTime: 2 * 60 * 1000,
  })
}

/**
 * Hook to save a show to user's list
 * Requires authentication
 */
export const useSaveShow = () => {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (showId: number): Promise<SaveShowResponse> => {
      return apiRequest<SaveShowResponse>(
        API_ENDPOINTS.SAVED_SHOWS.SAVE(showId),
        {
          method: 'POST',
        }
      )
    },
    onSuccess: () => {
      // Re-sync the user's list and every cached save count from the server.
      void refetchAfterMutation(queryClient, queryKeys.savedShows.all)
    },
    onSettled: () => {
      // Optional chart stats must reconcile even when the server committed but
      // the mutation response was lost. Never hold the core save pending on it.
      void refetchAfterMutation(queryClient, queryKeys.charts.personalRoot)
    },
  })
}

/**
 * How an unsave reaches the cached saved-show lists. `patch-infinite` is for a
 * surface rendering the infinite Library lists, which may hold many pages: it
 * patches the row out of them instead of refetching every page.
 */
export type UnsaveSyncMode = 'invalidate' | 'patch-infinite'

/**
 * Shared key for every unsave, whichever control fired it.
 *
 * Library pages its saved shows by offset, so an unsave in flight while those
 * pages are read (a next page, or a refetch of the loaded ones) shifts the
 * server's list under an offset (a row is skipped) and the read's result
 * overwrites the row-removal patch (the unsaved row comes back). Library
 * holds its unsave and "Load more" controls while either is in flight by
 * reading `useIsMutating({ mutationKey: unsaveShowMutationKey })` beside its
 * queries' `isFetching`; each row's heart owns its own mutation, so a
 * page-level `isPending` cannot see them. A read the page did not start (a
 * reconnect refetch landing mid-unsave) is not held.
 */
export const unsaveShowMutationKey = ['savedShows', 'unsave'] as const

interface UseUnsaveShowOptions {
  syncMode?: UnsaveSyncMode
  userId?: string
}

/**
 * Hook to unsave (remove) a show from user's list
 * Requires authentication
 */
export const useUnsaveShow = ({
  syncMode = 'invalidate',
  userId,
}: UseUnsaveShowOptions = {}) => {
  const queryClient = useQueryClient()

  return useMutation({
    mutationKey: unsaveShowMutationKey,
    mutationFn: async (showId: number): Promise<SaveShowResponse> => {
      return apiRequest<SaveShowResponse>(
        API_ENDPOINTS.SAVED_SHOWS.UNSAVE(showId),
        {
          method: 'DELETE',
        }
      )
    },
    onSuccess: (_, showId) => {
      if (syncMode === 'invalidate') {
        // Re-sync the user's list and every cached save count from the server.
        void refetchAfterMutation(queryClient, queryKeys.savedShows.all)
        return
      }

      // Library infinite lists may contain many loaded pages. Patch the saved
      // row out locally instead of refetching every page in both date buckets.
      queryClient.setQueriesData<InfiniteData<SavedShowsListResponse>>(
        { queryKey: queryKeys.savedShows.infiniteListPrefix(userId) },
        data => {
          if (!data) return data
          let removed = false
          const pages = data.pages.map(page => {
            const shows = page.shows.filter(show => show.id !== showId)
            if (shows.length === page.shows.length) return page
            removed = true
            return { ...page, shows }
          })

          return removed
            ? {
                ...data,
                pages: pages.map(page => ({
                  ...page,
                  total: Math.max(0, page.total - 1),
                })),
              }
            : data
        }
      )

      // Other list shapes and save-count surfaces still need server truth,
      // but these narrow invalidations avoid reloading the infinite pages.
      void refetchAfterMutation(
        queryClient,
        queryKeys.savedShows.listPrefix(userId),
        queryKeys.savedShows.countBatchPrefix(userId),
        ['savedShows', 'countBatch', false, null],
        queryKeys.savedShows.count(showId, true, userId),
        queryKeys.savedShows.count(showId, false)
      )
    },
    onSettled: () => {
      void refetchAfterMutation(queryClient, queryKeys.charts.personalRoot)
    },
  })
}

/**
 * Save/unsave toggle with optimistic updates.
 *
 * `isSaved` is supplied by the caller rather than fetched here: every caller
 * already holds it, from either the batch or the single save-count query, both
 * of which return is_saved alongside the public count. Re-querying it would
 * mean two requests for the same fact.
 *
 * `unsaveSync` is the unsave's list sync (see {@link UnsaveSyncMode}); a save
 * always refetches.
 */
export const useSaveShowToggle = (
  showId: number,
  isSaved: boolean,
  userId?: string,
  unsaveSync: UnsaveSyncMode = 'invalidate'
) => {
  const queryClient = useQueryClient()
  const saveShow = useSaveShow()
  const unsaveShow = useUnsaveShow({ syncMode: unsaveSync, userId })

  const isLoading = saveShow.isPending || unsaveShow.isPending

  const toggle = async () => {
    // Toggling requires auth, so the authenticated variant of the key is the
    // only one that can be live for this user.
    const countQueryKey = queryKeys.savedShows.count(showId, true, userId)
    // Prefix filter: patches every cached batch, regardless of its show-id set
    // or auth flag, so a row's count moves the instant the heart is clicked.
    const countBatchPrefix = queryKeys.savedShows.countBatchPrefix(userId)
    const delta = isSaved ? -1 : 1

    // Cancel in-flight reads so stale responses don't overwrite the optimistic update
    await Promise.all([
      queryClient.cancelQueries({ queryKey: countQueryKey }),
      queryClient.cancelQueries({ queryKey: countBatchPrefix }),
    ])

    // Snapshot the exact prior values. Rollback restores them verbatim rather
    // than re-applying the inverse delta: `save_count` is clamped at 0, so
    // inverting -1 on an already-clamped 0 would resurrect a phantom +1.
    const previousCount = queryClient.getQueryData<ShowSaveCount>(countQueryKey)
    const previousBatches = queryClient.getQueriesData<
      Record<string, SaveCountEntry>
    >({ queryKey: countBatchPrefix })

    queryClient.setQueryData<ShowSaveCount>(countQueryKey, prev =>
      prev
        ? {
            ...prev,
            save_count: Math.max(0, prev.save_count + delta),
            is_saved: delta > 0,
          }
        : prev
    )

    queryClient.setQueriesData<Record<string, SaveCountEntry>>(
      { queryKey: countBatchPrefix },
      prev => {
        const entry = prev?.[String(showId)]
        if (!prev || !entry) return prev
        return {
          ...prev,
          [String(showId)]: {
            save_count: Math.max(0, entry.save_count + delta),
            is_saved: delta > 0,
          },
        }
      }
    )

    try {
      if (isSaved) {
        await unsaveShow.mutateAsync(showId)
      } else {
        await saveShow.mutateAsync(showId)
      }
    } catch (error) {
      // The single-show key holds only this show, so restoring it wholesale is
      // safe. A batch entry is SHARED by every show in the list, so restore
      // only this show's slot onto the CURRENT object — replacing the whole
      // snapshot would erase a sibling show's save that succeeded in the
      // meantime.
      queryClient.setQueryData(countQueryKey, previousCount)
      for (const [key, snapshot] of previousBatches) {
        queryClient.setQueryData<Record<string, SaveCountEntry>>(
          key,
          current => {
            const priorEntry = snapshot?.[String(showId)]
            if (!current || !priorEntry) return current
            return { ...current, [String(showId)]: priorEntry }
          }
        )
      }
      // The optimistic premise (`isSaved`) may itself have been stale — e.g. the
      // row was already unsaved from another tab. Restoring the snapshot only
      // undoes our guess, so re-sync from the server rather than trusting it.
      void refetchAfterMutation(queryClient, queryKeys.savedShows.all)
      throw error
    }
  }

  return {
    isLoading,
    toggle,
    error: saveShow.error || unsaveShow.error,
  }
}
