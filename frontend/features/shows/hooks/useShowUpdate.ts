'use client'

import { useCallback, useEffect, useRef } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { apiRequest } from '@/lib/api'
import { createInvalidateQueries } from '@/lib/queryClient'
import { showEndpoints } from '@/features/shows/api'
import { showLogger } from '@/lib/utils/showLogger'
import { ShowError } from '@/lib/errors'
import type { SetType, ShowResponse, OrphanedArtist } from '../types'
import type { SubmitTextAct } from './useShowSubmit'

/**
 * Venue data for show update requests
 * Either id (for existing venue) or name (for new/lookup) should be provided
 */
export interface ShowUpdateVenue {
  id?: number
  name?: string
  city?: string
  state?: string
  address?: string
}

/**
 * Artist data for show update requests
 * Either id (for existing artist) or name (for new/lookup) should be provided
 */
export interface ShowUpdateArtist {
  id?: number
  name?: string
  /**
   * Legacy headliner flag, ignored when set_type is present. Leaving BOTH this
   * and set_type undefined hands the slot to the server's bill-level rule: the
   * act is stored as the headliner only when it is first on a bill where no act
   * names one. Once any act names a headliner, the silent acts store
   * 'performer'. Send both fields per act (as toArtistPayloads does) to state
   * the bill outright and keep the update independent of list order.
   */
  is_headliner?: boolean
  /**
   * Curated bill role. Authoritative on the server when present: is_headliner
   * is derived from it. Omit to leave the slot uncurated, subject to the
   * bill-level rule described on is_headliner.
   */
  set_type?: SetType
  instagram_handle?: string
}

/**
 * Show update request payload
 * Matches the backend UpdateShowRequest body
 * All fields are optional for partial updates
 *
 * When venues or artists arrays are provided, they replace the existing
 * show associations entirely. Omit them to keep existing associations.
 */
export interface ShowUpdate {
  title?: string
  event_date?: string // ISO 8601 UTC timestamp
  city?: string
  state?: string
  /**
   * Advance price and door price, as a TRI-STATE (PSY-1961). Omitting a field
   * leaves the stored value alone, so writing one never clears the other;
   * sending an explicit `null` clears it to SQL NULL; a number writes that
   * number, zero included ("Free" is a price, not an absence).
   *
   * `null` rather than `0` or `''` as the clear signal: a blank field means
   * "there is no separate door price", and spelling that as 0 would publish
   * `DOOR Free` — the exact false claim this mechanism exists to make
   * retractable.
   *
   * The mutation's payload goes through JSON.stringify, which DROPS an
   * `undefined` key and KEEPS a `null` one. That is the whole encoding: the
   * three states of this type are the three states the API reads.
   */
  price?: number | null
  door_price?: number | null
  age_requirement?: string
  description?: string
  image_url?: string
  venues?: ShowUpdateVenue[]
  /** An empty list removes the artists only when `text_acts` is sent too. */
  artists?: ShowUpdateArtist[]
  /** Replaces the stored names; `[]` removes them. */
  text_acts?: SubmitTextAct[]
  /** `''` clears it. */
  night_kind?: string
  is_party_night?: boolean
}

/**
 * Extended show response with optional error fields and orphaned artists
 */
export interface ShowUpdateResponse extends ShowResponse {
  error_code?: string
  request_id?: string
  orphaned_artists?: OrphanedArtist[]
}

/** Refetches what a show update can change: shows, artists and venues. */
export function useRefreshAfterShowUpdate() {
  const queryClient = useQueryClient()
  return useCallback(() => {
    const invalidateQueries = createInvalidateQueries(queryClient)
    invalidateQueries.shows()
    invalidateQueries.artists()
    invalidateQueries.venues()
  }, [queryClient])
}

/**
 * Hook for updating an existing show
 * Requires authentication (JWT cookie handled by API proxy)
 *
 * An update that leaves artists without shows does not refetch: the caller asks
 * about them first and then calls {@link useRefreshAfterShowUpdate}. A refetch
 * can move the edited row to another day or off the page, and the question
 * would go with it. A caller that unmounted or was hidden during the save can
 * no longer ask, since its `mutate` callbacks do not run, so then it refetches.
 */
export function useShowUpdate() {
  const refresh = useRefreshAfterShowUpdate()
  // Set by a save and never by a mount: a caller that is hidden and shown again
  // stays detached from the save it had in flight.
  const callerCanAsk = useRef(false)
  useEffect(
    () => () => {
      callerCanAsk.current = false
    },
    []
  )

  return useMutation({
    // Not in mutationFn: a save made offline runs that only once the connection
    // is back, when the caller may be gone.
    onMutate: () => {
      callerCanAsk.current = true
    },
    mutationFn: async ({
      showId,
      updates,
    }: {
      showId: number
      updates: ShowUpdate
    }): Promise<ShowUpdateResponse> => {
      const updateFields = Object.keys(updates).filter(
        key => updates[key as keyof ShowUpdate] !== undefined
      )

      showLogger.updateAttempt(showId, updateFields)

      const payload = JSON.stringify(updates)
      const response = await apiRequest<ShowUpdateResponse>(
        showEndpoints.UPDATE(showId),
        {
          method: 'PUT',
          body: payload,
        }
      )

      return response
    },
    onSuccess: (data, variables) => {
      showLogger.updateSuccess(
        variables.showId,
        (data as ShowUpdateResponse).request_id
      )

      if (!data.orphaned_artists?.length || !callerCanAsk.current) refresh()
    },
    onError: (error, variables) => {
      const showError = ShowError.fromUnknown(error, variables.showId)
      showLogger.updateFailed(
        variables.showId,
        showError.code,
        showError.message,
        showError.requestId
      )
    },
  })
}
