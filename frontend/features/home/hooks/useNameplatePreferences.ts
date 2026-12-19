'use client'

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import { queryKeys } from '@/lib/queryClient'
// Concrete module path, not the `@/features/auth` barrel (see useHomeLayout).
import { useProfile } from '@/features/auth/hooks/useAuth'
import {
  readProfilePreference,
  readProfileViewerId,
  settleProfilePreference,
  withProfilePreference,
} from '@/features/auth/hooks/profilePreferenceCache'
import type { components } from '@/types/api'
import {
  resolveNameplatePreferences,
  type ProfileWithNameplatePreferences,
  type ResolvedNameplatePreferences,
} from '../nameplatePreferences'

type SetNameplatePreferencesResponse =
  components['schemas']['SetNameplatePreferencesResponseBody']

/** The stored field this module writes. Named here only for the PATCH body
 *  and the cache entry; every read goes through resolveNameplatePreferences. */
const MOTION_FIELD = 'nameplate_motion'

/**
 * The viewer's nameplate preferences, or `known: false` until a profile that
 * names a viewer has answered. Motion must not start before then: a viewer
 * who paused would otherwise see the nameplate move on load and then stop.
 * The resolver alone cannot tell "still loading" from "never stored" (both
 * read as on), so this gates on the payload naming a user first.
 */
export function useNameplatePreferences():
  | ({ known: true } & ResolvedNameplatePreferences)
  | { known: false } {
  const { data } = useProfile()
  const profile = data as ProfileWithNameplatePreferences | undefined
  if (!profile?.user) return { known: false }
  return { known: true, ...resolveNameplatePreferences(profile) }
}

/**
 * Issue order for motion writes, module scoped: only the last one issued may
 * settle the cache (two presses in flight is ordinary for a toggle).
 */
let issuedWrites = 0
/** Writes issued and not yet settled. */
let writesInFlight = 0
/** The raw stored value when the current run of overlapping writes began:
 *  what a failure restores. A later write's own snapshot would be an earlier
 *  write's optimistic value, never stored. */
let storedBeforeWrites: boolean | null = null

/**
 * Saves whether the nameplate animates by itself to the account,
 * optimistically, so any other surface reading the profile agrees at once.
 * Requests go one at a time, in press order, so the server stores the last
 * press: two in flight together could commit in either order. The page
 * paints from its own choice, not from this cache, so the queue costs no
 * visible delay.
 * When the last write issued fails, the cache goes back to the value stored
 * before its run of overlapping writes; if writes overlapped, an earlier one
 * may have been stored, so the profile is also refetched. The caller decides
 * what the page shows meanwhile.
 */
export function useSaveNameplateMotion() {
  const queryClient = useQueryClient()

  return useMutation<
    SetNameplatePreferencesResponse,
    Error,
    boolean,
    { issue: number; previous: boolean | null; overlapped: boolean; viewerId: unknown }
  >({
    scope: { id: 'nameplate-motion' },
    mutationFn: (motion: boolean) =>
      apiRequest<SetNameplatePreferencesResponse>(API_ENDPOINTS.AUTH.NAMEPLATE_PREFERENCES, {
        method: 'PATCH',
        body: JSON.stringify({ [MOTION_FIELD]: motion }),
      }),
    onMutate: async (motion: boolean) => {
      await queryClient.cancelQueries({ queryKey: queryKeys.auth.profile })
      const cached = queryClient.getQueryData(queryKeys.auth.profile)
      // The raw stored value, null included, so a rollback restores exactly
      // what was stored (an absent value and null both resolve to on).
      const overlapped = writesInFlight > 0
      if (!overlapped) storedBeforeWrites = readProfilePreference<boolean>(cached, MOTION_FIELD)
      writesInFlight += 1
      const context = {
        issue: ++issuedWrites,
        previous: storedBeforeWrites,
        overlapped,
        viewerId: readProfileViewerId(cached),
      }
      queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
        withProfilePreference(old, MOTION_FIELD, motion)
      )
      return context
    },
    onSuccess: (response, _motion, context) => {
      if (!context || context.issue !== issuedWrites) return
      queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
        settleProfilePreference(old, context.viewerId, MOTION_FIELD, response.nameplate_motion)
      )
    },
    onError: (_error, _motion, context) => {
      if (!context || context.issue !== issuedWrites) return
      queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
        settleProfilePreference(old, context.viewerId, MOTION_FIELD, context.previous)
      )
      if (context.overlapped) void refetchAfterMutation(queryClient, queryKeys.auth.profile)
    },
    onSettled: (_response, _error, _motion, context) => {
      if (context) writesInFlight -= 1
    },
  })
}
