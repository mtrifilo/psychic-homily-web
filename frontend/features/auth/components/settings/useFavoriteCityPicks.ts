'use client'

import { useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useProfile, useSetFavoriteCities } from '@/features/auth'
import { readProfileViewerId } from '@/features/auth/hooks/profilePreferenceCache'
import { queryKeys, refetchSignedInProfile } from '@/lib/queryClient'
import type { CityState } from '@/components/filters/CityFilters'

export type FavoriteCitySaveStatus = 'idle' | 'saving' | 'saved' | 'error'

/** The most cities the server stores; it refuses a whole list that is longer. */
export const MAX_FAVORITE_CITIES = 20

const NO_CITIES: CityState[] = []

/**
 * The viewer's favorite cities, saved on every change.
 *
 * A save replaces the whole stored list, so two rules keep quick taps honest:
 *
 * - Each change starts from the list on screen, never from the last profile
 *   read, or a second tap would send a list without the first one.
 * - One request is out at a time, and changes made meanwhile go out together
 *   after it, so the server cannot end on an earlier list that arrived late.
 *
 * A failed save drops every change the server has not confirmed. The profile
 * is then read again, since a save whose answer was lost may still be stored.
 *
 * A pick past the server's limit is refused here: sent, it would take the
 * picks waiting with it down too. It reads as a failed save.
 *
 * The status is kept here and not read from the mutation, because a page left
 * mid-save stays mounted but hidden, and its mutation observer never hears
 * the save finish.
 *
 * Holds one account's unsaved list: mount it afresh for another account.
 */
export function useFavoriteCityPicks() {
  const queryClient = useQueryClient()
  const { data: profileData } = useProfile()
  const { mutateAsync } = useSetFavoriteCities()

  const stored = profileData?.user?.preferences?.favorite_cities ?? NO_CITIES

  const [draft, setDraft] = useState<CityState[] | null>(null)
  const [status, setStatus] = useState<FavoriteCitySaveStatus>('idle')
  /** The newest list while a save is running; null when none is. */
  const unsavedRef = useRef<CityState[] | null>(null)

  /** The newest change was a pick past the limit. */
  const refusedRef = useRef(false)

  // The draft gives way to the profile once the profile moves on, which
  // includes a save made on another page.
  const [seenStored, setSeenStored] = useState(stored)
  if (seenStored !== stored) {
    setSeenStored(stored)
    if (status !== 'saving') setDraft(null)
  }

  const picked = draft ?? stored

  const readViewerId = () =>
    readProfileViewerId(queryClient.getQueryData(queryKeys.auth.profile))

  const save = async () => {
    const viewerId = readViewerId()
    let sent: CityState[] | null = null
    try {
      while (unsavedRef.current && unsavedRef.current !== sent) {
        // A list still waiting belongs to the account it was picked on.
        if (readViewerId() !== viewerId) return
        sent = unsavedRef.current
        await mutateAsync(sent)
      }
      setStatus(refusedRef.current ? 'error' : 'saved')
    } catch {
      setDraft(null)
      setStatus('error')
      if (readViewerId() === viewerId) void refetchSignedInProfile(queryClient)
    } finally {
      unsavedRef.current = null
    }
  }

  const change = (edit: (cities: CityState[]) => CityState[]) => {
    const isSaving = unsavedRef.current !== null
    const current = unsavedRef.current ?? picked
    const next = edit(current)
    refusedRef.current =
      next.length > MAX_FAVORITE_CITIES && next.length > current.length
    if (refusedRef.current) {
      // A running save reports the refusal when it ends.
      if (!isSaving) setStatus('error')
      return
    }
    unsavedRef.current = next
    setDraft(next)
    setStatus('saving')
    if (!isSaving) void save()
  }

  return {
    picked,
    /** False until the stored list is known; a change before that would erase it. */
    isLoaded: Boolean(profileData?.user),
    status,
    change,
  }
}
