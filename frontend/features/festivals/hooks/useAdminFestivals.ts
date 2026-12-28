'use client'

/**
 * Admin Festival Hooks
 *
 * TanStack Query mutations for admin festival CRUD operations:
 * create, update, delete festivals, manage lineup and venues.
 */

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from '@/lib/api'
import { queryKeys } from '@/lib/queryClient'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import { festivalEndpoints } from '@/features/festivals/api'
import type {
  FestivalDetail,
  FestivalArtist,
  FestivalCancelledDay,
  FestivalVenue,
} from '../types'

// ============================================================================
// Request Types
// ============================================================================

export interface CreateFestivalInput {
  name: string
  series_slug: string
  edition_year: number
  description?: string | null
  location_name?: string | null
  city?: string | null
  state?: string | null
  country?: string | null
  start_date: string
  end_date: string
  website?: string | null
  ticket_url?: string | null
  flyer_url?: string | null
  status?: string
  /** The page that says the edition was cancelled. Only with status `cancelled`. */
  cancelled_source_url?: string
}

export interface UpdateFestivalInput {
  name?: string
  series_slug?: string
  edition_year?: number
  description?: string | null
  location_name?: string | null
  city?: string | null
  state?: string | null
  country?: string | null
  start_date?: string
  end_date?: string
  website?: string | null
  ticket_url?: string | null
  flyer_url?: string | null
  status?: string
  /** The page that says the edition was cancelled. Only with status `cancelled`. */
  cancelled_source_url?: string
}

export interface AddFestivalArtistInput {
  artist_id: number
  billing_tier?: string
  position?: number
  day_date?: string | null
  stage?: string | null
  set_time?: string | null
  venue_id?: number | null
}

export interface UpdateLineupEntryInput {
  billing_tier?: string
  position?: number
  day_date?: string | null
  stage?: string | null
  set_time?: string | null
  venue_id?: number | null
  /**
   * The page that says the act was cancelled. Left out, the stored mark stays;
   * empty, it is removed.
   */
  cancelled_source_url?: string
}

export interface AddFestivalVenueInput {
  venue_id: number
  is_primary?: boolean
}

// ============================================================================
// Festival CRUD Mutations
// ============================================================================

/**
 * Hook for creating a new festival (admin only)
 */
export function useCreateFestival() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (input: CreateFestivalInput): Promise<FestivalDetail> => {
      return apiRequest<FestivalDetail>(festivalEndpoints.CREATE, {
        method: 'POST',
        body: JSON.stringify(input),
      })
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}

/**
 * Hook for updating an existing festival (admin only)
 */
export function useUpdateFestival() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      festivalId,
      data,
    }: {
      festivalId: number
      data: UpdateFestivalInput
    }): Promise<FestivalDetail> => {
      return apiRequest<FestivalDetail>(
        festivalEndpoints.UPDATE(festivalId),
        {
          method: 'PUT',
          body: JSON.stringify(data),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}

/**
 * Hook for deleting a festival (admin only)
 */
export function useDeleteFestival() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (festivalId: number): Promise<void> => {
      return apiRequest<void>(festivalEndpoints.DELETE(festivalId), {
        method: 'DELETE',
      })
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}

// ============================================================================
// Festival Lineup Mutations
// ============================================================================

/**
 * Hook for adding an artist to a festival lineup (admin only)
 */
export function useAddFestivalArtist() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      festivalId,
      data,
    }: {
      festivalId: number
      data: AddFestivalArtistInput
    }): Promise<FestivalArtist> => {
      return apiRequest<FestivalArtist>(
        festivalEndpoints.ADD_ARTIST(festivalId),
        {
          method: 'POST',
          body: JSON.stringify(data),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}

/**
 * Hook for updating one lineup entry by its id (admin only)
 */
export function useUpdateLineupEntry() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      festivalId,
      entryId,
      data,
    }: {
      festivalId: number
      entryId: number
      data: UpdateLineupEntryInput
    }): Promise<FestivalArtist> => {
      return apiRequest<FestivalArtist>(
        festivalEndpoints.LINEUP_ENTRY(festivalId, entryId),
        {
          method: 'PUT',
          body: JSON.stringify(data),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}

/**
 * Hook for removing one lineup entry by its id (admin only). The artist's
 * entries for other days stay.
 */
export function useRemoveLineupEntry() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      festivalId,
      entryId,
    }: {
      festivalId: number
      entryId: number
    }): Promise<void> => {
      return apiRequest<void>(
        festivalEndpoints.LINEUP_ENTRY(festivalId, entryId),
        { method: 'DELETE' }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}

// ============================================================================
// Cancelled Day Mutations
// ============================================================================

/**
 * Hook for marking a festival day cancelled, or replacing the source of a day
 * already marked (admin only)
 */
export function useCancelFestivalDay() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      festivalId,
      dayDate,
      sourceUrl,
    }: {
      festivalId: number
      dayDate: string
      sourceUrl: string
    }): Promise<FestivalCancelledDay> => {
      return apiRequest<FestivalCancelledDay>(
        festivalEndpoints.CANCELLED_DAY(festivalId, dayDate),
        {
          method: 'PUT',
          body: JSON.stringify({ source_url: sourceUrl }),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}

/**
 * Hook for removing a day's cancelled mark (admin only). Marks on that day's
 * acts are their own and stay.
 */
export function useRestoreFestivalDay() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      festivalId,
      dayDate,
    }: {
      festivalId: number
      dayDate: string
    }): Promise<void> => {
      return apiRequest<void>(
        festivalEndpoints.CANCELLED_DAY(festivalId, dayDate),
        { method: 'DELETE' }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}

// ============================================================================
// Festival Venue Mutations
// ============================================================================

/**
 * Hook for adding a venue to a festival (admin only)
 */
export function useAddFestivalVenue() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      festivalId,
      data,
    }: {
      festivalId: number
      data: AddFestivalVenueInput
    }): Promise<FestivalVenue> => {
      return apiRequest<FestivalVenue>(
        festivalEndpoints.ADD_VENUE(festivalId),
        {
          method: 'POST',
          body: JSON.stringify(data),
        }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}

/**
 * Hook for removing a venue from a festival (admin only)
 */
export function useRemoveFestivalVenue() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      festivalId,
      venueId,
    }: {
      festivalId: number
      venueId: number
    }): Promise<void> => {
      return apiRequest<void>(
        festivalEndpoints.REMOVE_VENUE(festivalId, venueId),
        { method: 'DELETE' }
      )
    },
    onSuccess: () => {
      void refetchAfterMutation(queryClient, queryKeys.festivals.all)
    },
  })
}
