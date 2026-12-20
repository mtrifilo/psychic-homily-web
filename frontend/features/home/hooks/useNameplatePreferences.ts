'use client'

import { useCallback, useSyncExternalStore } from 'react'
import {
  notifyManager,
  useMutation,
  useQueryClient,
  type MutationCache,
  type QueryClient,
} from '@tanstack/react-query'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import { queryKeys } from '@/lib/queryClient'
// Concrete module path, not the `@/features/auth` barrel (see useHomeLayout).
import { useProfile } from '@/features/auth/hooks/useAuth'
import {
  profileReadIsOut,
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

type SetNameplatePreferencesRequest =
  components['schemas']['SetNameplatePreferencesRequestBody']
type SetNameplatePreferencesResponse =
  components['schemas']['SetNameplatePreferencesResponseBody']

/** One of the nameplate preferences, by the resolver's name for it. */
export type NameplatePreference = keyof ResolvedNameplatePreferences

/**
 * Per preference: the stored field, named here only for the PATCH body and
 * the cache entry (every read goes through resolveNameplatePreferences), and
 * the key its writes carry in the mutation cache. Overlap and the unconfirmed
 * value are read from that cache: clearing it at sign-out drops queued writes
 * that never settle, and a counter of our own would count them forever.
 *
 * Each preference queues its own writes. The PATCH names only the field it
 * changes, so writes to the two never race over one stored value.
 */
const STORED = {
  motion: { field: 'nameplate_motion', key: 'nameplate-motion' },
  pauseButton: { field: 'nameplate_pause_button', key: 'nameplate-pause-button' },
} as const satisfies Record<
  NameplatePreference,
  {
    field: keyof SetNameplatePreferencesRequest & keyof SetNameplatePreferencesResponse
    key: string
  }
>

const PREFERENCES = Object.keys(STORED) as NameplatePreference[]

/**
 * The viewer's nameplate preferences, or `known: false` until a profile that
 * names a viewer has answered. Motion must not start before then: a viewer
 * who paused would otherwise see the nameplate move on load and then stop.
 * The resolver alone cannot tell "still loading" from "never stored" (both
 * read as on), so this gates on the payload naming a user first.
 */
export function useNameplatePreferences():
  | ({ known: true; viewerId: unknown } & ResolvedNameplatePreferences)
  | { known: false } {
  const { data } = useProfile()
  const profile = data as ProfileWithNameplatePreferences | undefined
  if (!profile?.user) return { known: false }
  return {
    known: true,
    viewerId: readProfileViewerId(profile),
    ...resolveNameplatePreferences(profile),
  }
}

type PreferenceWriteContext = {
  issue: number
  previous: boolean | null
  overlapped: boolean
  /** The viewer whose profile the change was made against. */
  viewerId: unknown
}

/** The tab's last write of `preference` while it is pending or failed and
 *  names this viewer; null otherwise. */
function readUnconfirmedWrite(
  mutationCache: MutationCache,
  preference: NameplatePreference,
  viewerId: unknown
): { value: boolean; failed: boolean } | null {
  const last = mutationCache.findAll({ mutationKey: [STORED[preference].key] }).at(-1)
  if (!last) return null
  const { status, variables, context } = last.state
  if (status !== 'pending' && status !== 'error') return null
  const writer = (context as PreferenceWriteContext | undefined)?.viewerId
  if (writer === undefined || writer !== viewerId) return null
  if (typeof variables !== 'boolean') return null
  return { value: variables, failed: status === 'error' }
}

/** What a mutation-cache reader last heard, once a removal has made it
 *  unknown: the next event tells the reader whatever it then reads. */
const UNKNOWN = Symbol('unknown')

/**
 * A primitive derived from the mutation cache, read on every render and on
 * every change to the cache, never a remembered answer, so it is right
 * however the reader spent a write's lifetime: unmounted mid-save, or hidden
 * by a navigation. Next keeps a page the person left mounted in a hidden
 * Activity, which unsubscribes it; a snapshot taken while subscribed
 * (useMutationState's) would still say pending when the page shows again.
 * Sign-out's clear empties the cache for the next read.
 *
 * The cache announces every event of every mutation in the app, among them
 * each render of each useMutation; the reader is told only when its value
 * changed, so none of those schedules work for nothing. A removal is always
 * told: the cache's clear announces each removal before it empties, so a
 * value read at that moment would still see every write, and the reader is
 * asked again once the announcement batch has run. `read` must be stable for
 * as long as its inputs are, or the reader resubscribes on every render.
 */
function useMutationCacheRead<T extends boolean | null>(
  read: (mutationCache: MutationCache) => T,
  serverValue: T
): T {
  const mutationCache = useQueryClient().getMutationCache()
  const subscribe = useCallback(
    (onStoreChange: () => void) => {
      const announce = notifyManager.batchCalls(onStoreChange)
      let heard: T | typeof UNKNOWN = read(mutationCache)
      return mutationCache.subscribe(event => {
        if (event.type === 'removed') {
          heard = UNKNOWN
          announce()
          return
        }
        const now = read(mutationCache)
        if (Object.is(now, heard)) return
        heard = now
        announce()
      })
    },
    [mutationCache, read]
  )
  return useSyncExternalStore(
    subscribe,
    () => read(mutationCache),
    () => serverValue
  )
}

/**
 * The value of `preference` this viewer last chose that the account has not
 * confirmed: the tab's last write of it is still pending or failed, and was
 * made by this viewer. Null once it succeeded, when the profile holds it and
 * the account rules again, and null for a change another viewer made in this
 * tab (sign-in does not clear the mutation cache).
 */
export function useUnconfirmedNameplatePreference(
  preference: NameplatePreference,
  viewerId: unknown
): boolean | null {
  const read = useCallback(
    (mutationCache: MutationCache) =>
      readUnconfirmedWrite(mutationCache, preference, viewerId)?.value ?? null,
    [preference, viewerId]
  )
  return useMutationCacheRead(read, null)
}

/**
 * The nameplate preferences as every surface shows them: for each, the
 * viewer's unconfirmed choice if there is one, else the account's. The home
 * and the Settings card both read this, so they cannot disagree while a save
 * is pending or after one failed.
 *
 * `saveFailed` is true while either shown value is a choice whose save
 * failed. It ends when that preference is changed again (a new write starts)
 * or the tab reloads, and it never names another viewer's write.
 */
export function useShownNameplatePreferences():
  | ({ known: true; saveFailed: boolean } & ResolvedNameplatePreferences)
  | { known: false } {
  const preferences = useNameplatePreferences()
  const viewerId = preferences.known ? preferences.viewerId : undefined
  const motion = useUnconfirmedNameplatePreference('motion', viewerId)
  const pauseButton = useUnconfirmedNameplatePreference('pauseButton', viewerId)
  const readSaveFailed = useCallback(
    (mutationCache: MutationCache) =>
      PREFERENCES.some(
        preference => readUnconfirmedWrite(mutationCache, preference, viewerId)?.failed === true
      ),
    [viewerId]
  )
  const saveFailed = useMutationCacheRead(readSaveFailed, false)
  if (!preferences.known) return { known: false }
  return {
    known: true,
    motion: motion ?? preferences.motion,
    pauseButton: pauseButton ?? preferences.pauseButton,
    saveFailed,
  }
}

/**
 * Per preference, module scoped. `issued` orders its writes: only the last
 * one issued may settle the cache (two changes in flight is ordinary for a
 * toggle). `storedBefore` is the raw stored value when the current run of
 * overlapping writes began, which is what a failure restores: a later
 * write's own snapshot would be an earlier write's optimistic value, never
 * stored. `owesProfileRead` is set when a write dropped a profile read that
 * was out as it began; the last write to settle makes it again.
 */
const writeRuns = Object.fromEntries(
  PREFERENCES.map(preference => [
    preference,
    { issued: 0, storedBefore: null, owesProfileRead: false },
  ])
) as Record<
  NameplatePreference,
  { issued: number; storedBefore: boolean | null; owesProfileRead: boolean }
>

/**
 * Saves one nameplate preference to the account, optimistically, so any
 * other surface reading the profile agrees at once. Requests go one at a
 * time, in the order the changes were made, so the server stores the last
 * one: two in flight together could commit in either order. Surfaces paint
 * the last change from the mutation cache (useShownNameplatePreferences),
 * not from the profile, so the queue costs no visible delay.
 * When the last write issued fails, the cache goes back to the value stored
 * before its run of overlapping writes (settleWrite). The caller decides what
 * the page shows meanwhile.
 */
export function useSaveNameplatePreference(preference: NameplatePreference) {
  const queryClient = useQueryClient()
  const { field, key } = STORED[preference]
  const run = writeRuns[preference]

  return useMutation<
    SetNameplatePreferencesResponse,
    Error,
    boolean,
    PreferenceWriteContext
  >({
    mutationKey: [key],
    scope: { id: key },
    // A failed write is kept for the tab: dropping it would let the next
    // visit read the rolled-back profile and undo the person's choice
    // (restart motion they paused, show a button they hid).
    gcTime: Infinity,
    mutationFn: (value: boolean) =>
      apiRequest<SetNameplatePreferencesResponse>(API_ENDPOINTS.AUTH.NAMEPLATE_PREFERENCES, {
        method: 'PATCH',
        body: JSON.stringify({ [field]: value }),
      }),
    onMutate: async (value: boolean) => {
      run.owesProfileRead ||= profileReadIsOut(queryClient)
      await queryClient.cancelQueries({ queryKey: queryKeys.auth.profile })
      const cached = queryClient.getQueryData(queryKeys.auth.profile)
      // The raw stored value, null included, so a rollback restores exactly
      // what was stored (an absent value and null both resolve to on).
      // This write is already pending in the cache, so a second one overlaps.
      const overlapped = queryClient.isMutating({ mutationKey: [key] }) > 1
      if (!overlapped) run.storedBefore = readProfilePreference<boolean>(cached, field)
      const context = {
        issue: ++run.issued,
        previous: run.storedBefore,
        overlapped,
        viewerId: readProfileViewerId(cached),
      }
      queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
        withProfilePreference(old, field, value)
      )
      return context
    },
    onSuccess: (response, _value, context) => {
      if (context) settleWrite(queryClient, preference, context, response[field], false)
    },
    // Overlapping writes may have stored an earlier one before this failed,
    // so the account is read again rather than trusted to hold `previous`.
    onError: (_error, _value, context) => {
      if (context) settleWrite(queryClient, preference, context, context.previous, context.overlapped)
    },
  })
}

/**
 * Writes what a settled write leaves the account holding into the profile
 * cache, when it is the last write of its preference issued, then reads the
 * profile again when the cache may still disagree with the account: a read
 * was dropped as a write began, or a read is out now (answered from before
 * the save, it would land over the settled value, and a surface showing the
 * account after a confirmed save would show the old one), or `readAgain`.
 * Other code waits on those reads, such as the read after a profile edit on
 * the same page, so a dropped one is made again, not only forgotten.
 *
 * None of it once the entry holds no profile, or another account's: a save
 * can outlive its session, and the entry and its reads are then the next
 * session's.
 */
function settleWrite(
  queryClient: QueryClient,
  preference: NameplatePreference,
  context: PreferenceWriteContext,
  value: boolean | null,
  readAgain: boolean
) {
  const run = writeRuns[preference]
  if (context.issue !== run.issued) return
  const cached = queryClient.getQueryData(queryKeys.auth.profile)
  if (cached === undefined || readProfileViewerId(cached) !== context.viewerId) return
  queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
    settleProfilePreference(old, context.viewerId, STORED[preference].field, value)
  )
  if (!readAgain && !run.owesProfileRead && !profileReadIsOut(queryClient)) return
  run.owesProfileRead = false
  void refetchAfterMutation(queryClient, queryKeys.auth.profile)
}
