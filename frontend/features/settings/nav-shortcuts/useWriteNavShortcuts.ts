'use client'

import { useCallback } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import type { QueryClient } from '@tanstack/react-query'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { queryKeys } from '@/lib/queryClient'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import {
  readProfilePreference,
  readProfileViewerId,
  settleProfilePreference,
  withProfilePreference,
} from '@/features/auth/hooks/profilePreferenceCache'
import { isSameUserId } from '@/features/auth/authUser'
import type { UserIdLike } from '@/features/auth/authUser'
import { canEditNavShortcuts, navShortcutsWithBar } from '@/components/layout/nav/navShortcuts'
import type { NavShortcutsBar, NavShortcutsDocument } from '@/components/layout/nav/navShortcuts'
import type { components } from '@/types/api'

type NavShortcutsResponse = components['schemas']['NavShortcutsResponseBody']

const NAV_SHORTCUTS_KEY = 'nav_shortcuts'
const NAV_SHORTCUTS_MUTATION_KEY = ['auth', 'preferences', NAV_SHORTCUTS_KEY] as const

/** One bar's new list. `ids` of null takes the bar back to its default. */
export interface NavShortcutsBarChange {
  bar: NavShortcutsBar
  ids: readonly string[] | null
}

/**
 * A change, and the account whose bar it was made on. A save can wait in line
 * behind another one, and when its turn comes it must still go to that
 * account, whichever account the tab shows by then.
 */
interface IssuedChange extends NavShortcutsBarChange {
  viewerId: unknown
}

/** What a bar's editor gets: the save, and whether its last save failed. */
export interface NavShortcutsWrite {
  mutate: (change: NavShortcutsBarChange, options?: { onSuccess?: () => void }) => void
  isError: boolean
}

// Shared by every observer of the mutation. Each bar's card holds one, and
// both write the one document, so state kept per card would let one card's
// response settle over the other card's newer write.

/** Issue order of the writes: only the last one issued may settle the cache. */
let issuedWrites = 0

/**
 * Overlapping writes by one viewer, and the document the server holds as far
 * as they know: what the cache held when the first of them started, then what
 * each success stored. It is what a failed write puts back.
 *
 * A run is over once none of its writes is still pending in the mutation
 * cache. The cache is asked, not a count kept: a sign-out clears it with
 * writes still queued, those writes never settle, and a count of them would
 * hold the run, and the signed-out account's document, open for the next
 * account to be rolled back to.
 */
interface WriteRun {
  viewerId: unknown
  document: NavShortcutsDocument | null
  writes: WeakSet<object>
  /** One of the writes dropped a profile read as it began, and none has been made since. */
  owesProfileRead: boolean
}
let currentRun: WriteRun | undefined

interface WriteContext {
  issue: number
  viewerId: unknown
  run: WriteRun
}

/**
 * The document the account holds now, read from the server and not from this
 * tab's cache.
 *
 * The server replaces the whole document on a save, so a save of one bar
 * carries the other bar's list too. This tab's copy of that list is as old as
 * its last profile read, which in a tab left open is hours, and the other bar
 * is the one the person sets on their other device. Sent from the cache, a
 * save here would put that bar back to what this tab last saw.
 *
 * Read past the query cache: a profile fetched into the cache would paint the
 * bar as stored over the change the person has just made.
 *
 * Refused, so nothing is saved, when the session is not the account the
 * change was made on (`viewerId`), and when the document is of another
 * version, which this build would overwrite.
 */
async function readHeldNavShortcuts(viewerId: unknown): Promise<NavShortcutsDocument | null> {
  const profile = await apiRequest<unknown>(API_ENDPOINTS.AUTH.PROFILE, { method: 'GET' })
  if (!isSameUserId(readProfileViewerId(profile) as UserIdLike, viewerId as UserIdLike)) {
    throw new Error('The session is not the account the change was made on')
  }
  const held = readProfilePreference<NavShortcutsDocument>(profile, NAV_SHORTCUTS_KEY)
  if (!canEditNavShortcuts(held)) {
    throw new Error('The account holds nav shortcuts of another version')
  }
  return held
}

/** Whether a read of the profile has been asked for and not yet answered. */
function profileReadIsOut(queryClient: QueryClient): boolean {
  const profile = queryClient.getQueryState(queryKeys.auth.profile)
  return profile !== undefined && profile.fetchStatus !== 'idle'
}

/**
 * Write what a settled save leaves the account holding into the profile
 * cache, when that save is the last one issued, then make good the profile
 * reads the saves got in the way of.
 *
 * A read dropped as a write began (`onMutate`) is made again. So is a read
 * that is out now: it may have been answered from before the save, and
 * landing on the settled entry it would put the old bar back and leave the
 * entry looking fresh. Made again, not only dropped, because other code
 * waits on those reads (the question a 401 asks about who is signed in, the
 * read after a profile edit), and its answer has to be from after the save.
 *
 * None of it once the entry holds no profile, or another account's. A save
 * can outlive its session, and the entry and its reads are then the next
 * session's: its first read, dropped, would leave it with no answer about
 * who is signed in.
 */
function settleCache(
  queryClient: QueryClient,
  context: WriteContext,
  document: NavShortcutsDocument | null
) {
  if (context.issue !== issuedWrites) return
  // Checked before the write, not left to it: a write of even the same
  // payload marks an entry freshly read and clears its error.
  const cached = queryClient.getQueryData(queryKeys.auth.profile)
  if (cached === undefined || readProfileViewerId(cached) !== context.viewerId) return
  queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
    settleProfilePreference(old, context.viewerId, NAV_SHORTCUTS_KEY, document)
  )
  const { run } = context
  if (!run.owesProfileRead && !profileReadIsOut(queryClient)) return
  run.owesProfileRead = false
  void refetchAfterMutation(queryClient, queryKeys.auth.profile)
}

/**
 * Save one bar's list, optimistically.
 *
 * Both bars read the document from the profile cache, so writing it there is
 * the live preview: the real bar changes at once and the request confirms it.
 *
 * The request carries both bars: the changed one as the person sees it, and
 * the other as the account holds it when the request goes out
 * (`readHeldNavShortcuts`), at the cost of one profile read per save. With no
 * list left for either bar, the stored document is deleted.
 *
 * Moving a tab two places is two writes, so writes overlap in ordinary use.
 * Two rules keep overlapping writes honest:
 *
 * - The requests go out one at a time, in the order the changes were made
 *   (the mutation scope). Each carries the bar's whole list, so the server
 *   ends on the last change the person made, never on an earlier one that
 *   arrived late. The scope holds back the request only: the cache is written
 *   as each change is made.
 * - Only the last write issued may touch the cache when it settles. An
 *   earlier response would undo a change the person has already seen applied.
 *   When that last write fails, the cache goes back to what the server last
 *   confirmed, not to the optimistic document of a write that failed before
 *   it. The same goes for marking the entry stale and for reading the
 *   profile again (`settleCache`): either one while a later save is out
 *   would bring in the profile from before that save.
 *
 * `useWriteHomeLayout` writes another profile preference the same optimistic
 * way and settles overlapping writes by a rule of its own (no scope, each
 * failure back to that write's own starting document). A change to how either
 * settles should be weighed against the other.
 */
export function useWriteNavShortcuts(): NavShortcutsWrite {
  const queryClient = useQueryClient()

  const { mutate: issue, isError } = useMutation<
    NavShortcutsResponse,
    Error,
    IssuedChange,
    WriteContext
  >({
    mutationKey: NAV_SHORTCUTS_MUTATION_KEY,
    scope: { id: NAV_SHORTCUTS_KEY },
    mutationFn: async ({ bar, ids, viewerId }: IssuedChange) => {
      const document = navShortcutsWithBar(await readHeldNavShortcuts(viewerId), bar, ids)
      return apiRequest<NavShortcutsResponse>(
        API_ENDPOINTS.AUTH.NAV_SHORTCUTS,
        document ? { method: 'PUT', body: JSON.stringify(document) } : { method: 'DELETE' }
      )
    },
    onMutate: async ({ bar, ids }: IssuedChange) => {
      // A read still out would paint the bar as stored over this change. It
      // is dropped here and made again once the saves have settled.
      const dropsProfileRead = profileReadIsOut(queryClient)
      await queryClient.cancelQueries({ queryKey: queryKeys.auth.profile })
      const cached = queryClient.getQueryData(queryKeys.auth.profile)
      const viewerId = readProfileViewerId(cached)
      // This write and every other one not yet settled.
      const pending = queryClient
        .getMutationCache()
        .findAll({ mutationKey: NAV_SHORTCUTS_MUTATION_KEY, status: 'pending' })
      let run = currentRun
      const continues =
        run !== undefined &&
        run.viewerId === viewerId &&
        pending.some(write => run?.writes.has(write))
      if (!run || !continues) {
        // The one field, not the whole payload: restoring a whole profile
        // would put a signed-out viewer's identity back into a cache that a
        // sign-out had already cleared.
        run = {
          viewerId,
          document: readProfilePreference<NavShortcutsDocument>(cached, NAV_SHORTCUTS_KEY),
          writes: new WeakSet(),
          owesProfileRead: false,
        }
        currentRun = run
      }
      for (const write of pending) run.writes.add(write)
      run.owesProfileRead ||= dropsProfileRead
      queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
        withProfilePreference(
          old,
          NAV_SHORTCUTS_KEY,
          navShortcutsWithBar(
            readProfilePreference<NavShortcutsDocument>(old, NAV_SHORTCUTS_KEY),
            bar,
            ids
          )
        )
      )
      return { issue: ++issuedWrites, viewerId, run }
    },
    onSuccess: (response: NavShortcutsResponse, _change, context) => {
      if (!context) return
      const stored = response.nav_shortcuts ?? null
      context.run.document = stored
      settleCache(queryClient, context, stored)
    },
    onError: (_error: Error, _change, context) => {
      if (!context) return
      settleCache(queryClient, context, context.run.document)
    },
    onSettled: (_response, _error, _change, context) => {
      if (!context || context.issue !== issuedWrites) return
      // Marked stale, not refetched: the entry is already reconciled, and the
      // next natural read re-validates it.
      // eslint-disable-next-line no-restricted-syntax -- refetchType none starts no fetch, and settleCache has just replaced any read that was out with one from after the save
      queryClient.invalidateQueries({
        queryKey: queryKeys.auth.profile,
        refetchType: 'none',
      })
    },
  })

  const mutate = useCallback<NavShortcutsWrite['mutate']>(
    (change, options) => {
      const viewerId = readProfileViewerId(queryClient.getQueryData(queryKeys.auth.profile))
      issue({ ...change, viewerId }, options)
    },
    [issue, queryClient]
  )

  return { mutate, isError }
}
