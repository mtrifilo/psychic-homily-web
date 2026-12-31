'use client'

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from '@/lib/api'
import { createInvalidateQueries } from '@/lib/queryClient'
import { showEndpoints } from '@/features/shows/api'
import { showLogger } from '@/lib/utils/showLogger'
import { ShowError } from '@/lib/errors'
import type { components } from '@/types/api'
import type { SetType, ShowResponse } from '../types'

/**
 * Artist data for show submission
 */
interface SubmitArtist {
  name: string
  id?: number
  is_headliner?: boolean
  /**
   * Curated bill role. Authoritative on the server when present: is_headliner
   * is derived from it. Omit to leave the slot uncurated.
   */
  set_type?: SetType
  instagram_handle?: string
}

/**
 * A performer with no artist page. `position` is its 0-based place on the whole
 * bill; omit it to bill the performer after everyone else.
 */
export type SubmitTextAct = components['schemas']['ShowTextActInput']

/**
 * Venue data for show submission
 */
interface SubmitVenue {
  name: string
  id?: number
  city: string
  state: string
  address?: string
}

/**
 * Show submission request payload
 * Matches the backend CreateShowRequestBody
 */
export interface ShowSubmission {
  title?: string
  event_date: string // ISO 8601 UTC timestamp
  city: string
  state: string
  // Advance price and door price; omitting one says nothing about the other.
  price?: number
  door_price?: number
  age_requirement?: string
  description?: string
  venues: SubmitVenue[]
  artists: SubmitArtist[]
  text_acts?: SubmitTextAct[]
  night_kind?: string
  is_party_night?: boolean
  is_private?: boolean // If true, show is private and only visible to submitter
}

/**
 * Extended show response with optional error fields
 */
interface ShowSubmitResponse extends ShowResponse {
  error_code?: string
  request_id?: string
}

/**
 * Hook for submitting a new show
 * Requires authentication (JWT cookie handled by API proxy)
 */
export function useShowSubmit() {
  const queryClient = useQueryClient()
  const invalidateQueries = createInvalidateQueries(queryClient)

  return useMutation({
    mutationFn: async (submission: ShowSubmission): Promise<ShowResponse> => {
      showLogger.submitAttempt({
        venueCount: submission.venues.length,
        artistCount: submission.artists.length,
        city: submission.city,
        state: submission.state,
      })

      const response = await apiRequest<ShowSubmitResponse>(
        showEndpoints.SUBMIT,
        {
          method: 'POST',
          body: JSON.stringify(submission),
        }
      )

      return response
    },
    onSuccess: data => {
      showLogger.submitSuccess(data.id, (data as ShowSubmitResponse).request_id)

      // Invalidate show queries to refetch with new data
      invalidateQueries.shows()
      // Also invalidate artists in case new artists were created
      invalidateQueries.artists()
      // Invalidate saved shows since backend auto-saves to user's list
      invalidateQueries.savedShows()
    },
    onError: error => {
      const showError = ShowError.fromUnknown(error)
      showLogger.submitFailed(
        showError.code,
        showError.message,
        showError.requestId
      )
    },
  })
}
