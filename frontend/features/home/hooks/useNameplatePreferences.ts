'use client'

import { useMutation, useQueryClient, type QueryClient } from '@tanstack/react-query'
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
/** Names motion writes in the mutation cache, so overlap is read from there:
 *  clearing the cache at sign-out drops queued writes that never settle, and
 *  a counter of our own would count them forever. */
const MOTION_WRITES = ['nameplate-motion']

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
 * The motion this tab last asked for that the account has not confirmed: the
 * last write is still pending or failed. Null once it succeeded, when the
 * profile holds it and the account rules again. Read from the mutation cache
 * so it outlives the home unmounting mid-save, and so sign-out's clear drops
 * it with the viewer.
 */
export function readUnconfirmedMotion(queryClient: QueryClient): boolean | null {
  const last = queryClient.getMutationCache().findAll({ mutationKey: MOTION_WRITES }).at(-1)
  if (!last || (last.state.status !== 'pending' && last.state.status !== 'error')) return null
  return typeof last.state.variables === 'boolean' ? last.state.variables : null
}

/**
 * Issue order for motion writes, module scoped: only the last one issued may
 * settle the cache (two presses in flight is ordinary for a toggle).
 */
let issuedWrites = 0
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
    mutationKey: MOTION_WRITES,
    scope: { id: 'nameplate-motion' },
    // A failed write is kept for the tab: dropping it would let the next
    // visit read the rolled-back profile and restart motion the person
    // paused (readUnconfirmedMotion).
    gcTime: Infinity,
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
      // This write is already pending in the cache, so a second one overlaps.
      const overlapped = queryClient.isMutating({ mutationKey: MOTION_WRITES }) > 1
      if (!overlapped) storedBeforeWrites = readProfilePreference<boolean>(cached, MOTION_FIELD)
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
  })
}
