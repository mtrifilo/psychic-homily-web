'use client'

import { useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useProfile, useSetFavoriteCities } from '@/features/auth'
import { readProfileViewerId } from '@/features/auth/hooks/profilePreferenceCache'
import { queryKeys, refetchSignedInProfile } from '@/lib/queryClient'
import type { CityState } from '@/components/filters/CityFilters'

/** `limit`: the last pick was past the limit and was not taken. */
export type FavoriteCitySaveStatus =
  | 'idle'
  | 'saving'
  | 'saved'
  | 'error'
  | 'limit'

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
 * picks waiting with it down too.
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
  const [saveStatus, setSaveStatus] = useState<
    Exclude<FavoriteCitySaveStatus, 'limit'>
  >('idle')
  /** Apart from the save status, since a save can be running meanwhile. */
  const [wasRefused, setWasRefused] = useState(false)
  /** The newest list while a save is running; null when none is. */
  const unsavedRef = useRef<CityState[] | null>(null)

  // The draft gives way to the profile once the profile moves on, which
  // includes a save made on another page.
  const [seenStored, setSeenStored] = useState(stored)
  if (seenStored !== stored) {
    setSeenStored(stored)
    if (saveStatus !== 'saving') setDraft(null)
  }

  const picked = draft ?? stored
  // The length check drops the message when the list got shorter elsewhere.
  const status: FavoriteCitySaveStatus =
    wasRefused && picked.length >= MAX_FAVORITE_CITIES ? 'limit' : saveStatus

  const readViewerId = () =>
    readProfileViewerId(queryClient.getQueryData(queryKeys.auth.profile))

  const save = async () => {
    const viewerId = readViewerId()
    let sent: CityState[] | null = null
    try {
      while (unsavedRef.current && unsavedRef.current !== sent) {
        // A list still waiting belongs to the account it was picked on.
        if (readViewerId() !== viewerId) {
          setDraft(null)
          setWasRefused(false)
          setSaveStatus('idle')
          return
        }
        sent = unsavedRef.current
        await mutateAsync(sent)
      }
      setSaveStatus('saved')
    } catch {
      setDraft(null)
      setWasRefused(false)
      setSaveStatus('error')
      if (readViewerId() === viewerId) void refetchSignedInProfile(queryClient)
    } finally {
      unsavedRef.current = null
    }
  }

  const change = (edit: (cities: CityState[]) => CityState[]) => {
    const isSaving = unsavedRef.current !== null
    const current = unsavedRef.current ?? picked
    const next = edit(current)
    const isRefused =
      next.length > MAX_FAVORITE_CITIES && next.length > current.length
    setWasRefused(isRefused)
    if (isRefused) return
    unsavedRef.current = next
    setDraft(next)
    setSaveStatus('saving')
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
