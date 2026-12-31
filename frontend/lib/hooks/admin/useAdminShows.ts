'use client'

import { keepPreviousData, useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { apiRequest, API_ENDPOINTS } from '../../api'
import { createInvalidateQueries, queryKeys } from '../../queryClient'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import type {
  ShowResponse,
  PendingShowFilterOptions,
  PendingShowsResponse,
  RejectedShowsResponse,
  ApproveShowRequest,
  RejectShowRequest,
  BatchApproveResponse,
  BatchRejectResponse,
  RejectionCategory,
} from '@/features/shows'

/**
 * Query key factory for admin queries
 */
export const adminQueryKeys = {
  pendingShows: (limit: number, offset: number, venueId?: number, source?: string) =>
    ['admin', 'shows', 'pending', { limit, offset, venueId, source }] as const,
  /** Under the pending prefix, so every write that refetches the queue refetches these too. */
  pendingShowFilters: ['admin', 'shows', 'pending', 'filters'] as const,
  rejectedShows: (limit: number, offset: number, search?: string) =>
    ['admin', 'shows', 'rejected', { limit, offset, search }] as const,
}

/**
 * Hook for fetching pending shows (admin only)
 */
export function usePendingShows(options?: {
  limit?: number
  offset?: number
  venueId?: number
  source?: string
  enabled?: boolean
}) {
  const limit = options?.limit ?? 50
  const offset = options?.offset ?? 0
  const venueId = options?.venueId
  const source = options?.source
  const enabled = options?.enabled ?? true

  return useQuery({
    queryKey: adminQueryKeys.pendingShows(limit, offset, venueId, source),
    queryFn: async () => {
      const params = new URLSearchParams({
        limit: limit.toString(),
        offset: offset.toString(),
      })
      if (venueId) params.set('venue_id', venueId.toString())
      if (source) params.set('source', source)
      return apiRequest<PendingShowsResponse>(
        `${API_ENDPOINTS.ADMIN.SHOWS.PENDING}?${params}`
      )
    },
    enabled,
    staleTime: 30 * 1000, // 30 seconds - shorter for admin data
    placeholderData: keepPreviousData,
  })
}

/**
 * Hook for the sources and venues the whole pending queue holds (admin only)
 */
export function usePendingShowFilters({ enabled }: { enabled: boolean }) {
  return useQuery({
    queryKey: adminQueryKeys.pendingShowFilters,
    queryFn: () =>
      apiRequest<PendingShowFilterOptions>(API_ENDPOINTS.ADMIN.SHOWS.PENDING_FILTERS),
    enabled,
    staleTime: 30 * 1000, // 30 seconds - shorter for admin data
  })
}

/**
 * Hook for fetching rejected shows (admin only)
 */
export function useRejectedShows(options?: {
  limit?: number
  offset?: number
  search?: string
  enabled?: boolean
}) {
  const limit = options?.limit ?? 50
  const offset = options?.offset ?? 0
  const search = options?.search
  const enabled = options?.enabled ?? true

  return useQuery({
    queryKey: adminQueryKeys.rejectedShows(limit, offset, search),
    queryFn: async () => {
      const params = new URLSearchParams({
        limit: limit.toString(),
        offset: offset.toString(),
      })
      if (search) {
        params.set('search', search)
      }
      return apiRequest<RejectedShowsResponse>(
        `${API_ENDPOINTS.ADMIN.SHOWS.REJECTED}?${params}`
      )
    },
    enabled,
    staleTime: 30 * 1000, // 30 seconds - shorter for admin data
    placeholderData: keepPreviousData,
  })
}

/**
 * Hook for approving a pending show (admin only)
 */
export function useApproveShow() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      showId,
      verifyVenues,
    }: {
      showId: number
      verifyVenues: boolean
    }) => {
      const body: ApproveShowRequest = { verify_venues: verifyVenues }
      return apiRequest<ShowResponse>(
        API_ENDPOINTS.ADMIN.SHOWS.APPROVE(showId),
        {
          method: 'POST',
          body: JSON.stringify(body),
        }
      )
    },
    onSuccess: () => {
      // The pending and rejected lists, the dashboard counts, and the public
      // shows list, which now includes the approved show
      void refetchAfterMutation(
        queryClient,
        ['admin', 'shows', 'pending'],
        ['admin', 'shows', 'rejected'],
        queryKeys.admin.stats,
        queryKeys.shows.all
      )
    },
  })
}

/**
 * Hook for rejecting a pending show (admin only)
 */
export function useRejectShow() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      showId,
      reason,
    }: {
      showId: number
      reason: string
    }) => {
      const body: RejectShowRequest = { reason }
      return apiRequest<ShowResponse>(
        API_ENDPOINTS.ADMIN.SHOWS.REJECT(showId),
        {
          method: 'POST',
          body: JSON.stringify(body),
        }
      )
    },
    onSuccess: () => {
      // Both lists and the dashboard counts
      void refetchAfterMutation(
        queryClient,
        ['admin', 'shows', 'pending'],
        ['admin', 'shows', 'rejected'],
        queryKeys.admin.stats
      )
    },
  })
}

/**
 * Hook for setting a show's sold out status (admin or submitter)
 */
export function useSetShowSoldOut() {
  const queryClient = useQueryClient()
  const invalidateQueries = createInvalidateQueries(queryClient)

  return useMutation({
    mutationFn: async ({
      showId,
      value,
    }: {
      showId: number
      value: boolean
    }) => {
      return apiRequest<ShowResponse>(
        API_ENDPOINTS.SHOWS.SET_SOLD_OUT(showId),
        {
          method: 'POST',
          body: JSON.stringify({ value }),
        }
      )
    },
    onSuccess: () => {
      // Invalidate shows list since display may change
      invalidateQueries.shows()
    },
  })
}

/**
 * Hook for setting a show's cancelled status (admin or submitter)
 */
export function useSetShowCancelled() {
  const queryClient = useQueryClient()
  const invalidateQueries = createInvalidateQueries(queryClient)

  return useMutation({
    mutationFn: async ({
      showId,
      value,
    }: {
      showId: number
      value: boolean
    }) => {
      return apiRequest<ShowResponse>(
        API_ENDPOINTS.SHOWS.SET_CANCELLED(showId),
        {
          method: 'POST',
          body: JSON.stringify({ value }),
        }
      )
    },
    onSuccess: () => {
      // Invalidate shows list since display may change
      invalidateQueries.shows()
    },
  })
}

/**
 * Hook for showing or hiding a show's ticket link (admin only).
 *
 * `ticketUrl` is the link the admin is looking at. The API refuses the approval
 * when the show carries another one by then, so the shows are re-read after a
 * refusal too: the admin needs to see the link that is there now.
 */
export function useSetShowTicketLink() {
  const queryClient = useQueryClient()
  const invalidateQueries = createInvalidateQueries(queryClient)

  return useMutation({
    mutationFn: async ({
      showId,
      value,
      ticketUrl,
    }: {
      showId: number
      value: boolean
      ticketUrl?: string
    }) => {
      return apiRequest<ShowResponse>(
        API_ENDPOINTS.SHOWS.SET_TICKET_LINK(showId),
        {
          method: 'POST',
          body: JSON.stringify({ value, ticket_url: ticketUrl }),
        }
      )
    },
    onSettled: () => {
      invalidateQueries.shows()
    },
  })
}

/**
 * Hook for batch approving pending shows (admin only)
 */
export function useBatchApproveShows() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (showIds: number[]) => {
      return apiRequest<BatchApproveResponse>(
        API_ENDPOINTS.ADMIN.SHOWS.BATCH_APPROVE,
        {
          method: 'POST',
          body: JSON.stringify({ show_ids: showIds }),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(
        queryClient,
        ['admin', 'shows', 'pending'],
        ['admin', 'shows', 'rejected'],
        queryKeys.admin.stats,
        queryKeys.shows.all
      )
    },
  })
}

/**
 * Hook for batch rejecting pending shows (admin only)
 */
export function useBatchRejectShows() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      showIds,
      reason,
      category,
    }: {
      showIds: number[]
      reason: string
      category?: RejectionCategory
    }) => {
      return apiRequest<BatchRejectResponse>(
        API_ENDPOINTS.ADMIN.SHOWS.BATCH_REJECT,
        {
          method: 'POST',
          body: JSON.stringify({
            show_ids: showIds,
            reason,
            category,
          }),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(
        queryClient,
        ['admin', 'shows', 'pending'],
        ['admin', 'shows', 'rejected'],
        queryKeys.admin.stats
      )
    },
  })
}
