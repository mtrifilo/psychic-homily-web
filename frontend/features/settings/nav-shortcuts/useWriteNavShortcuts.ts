'use client'

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { queryKeys } from '@/lib/queryClient'
import {
  readProfilePreference,
  readProfileViewerId,
  settleProfilePreference,
  withProfilePreference,
} from '@/features/auth/hooks/profilePreferenceCache'
import type { NavShortcutsDocument } from '@/components/layout/nav/navShortcuts'
import type { components } from '@/types/api'

type NavShortcutsResponse = components['schemas']['NavShortcutsResponseBody']

const NAV_SHORTCUTS_KEY = 'nav_shortcuts'
const NAV_SHORTCUTS_MUTATION_KEY = ['auth', 'preferences', NAV_SHORTCUTS_KEY] as const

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
}
let currentRun: WriteRun | undefined

interface WriteContext {
  issue: number
  viewerId: unknown
  run: WriteRun
}

/**
 * Write the whole stored document, optimistically. `null` deletes it, which
 * puts both bars back on their defaults.
 *
 * Both bars read the document from the profile cache, so writing it there is
 * the live preview: the real bar changes at once and the request confirms it.
 *
 * Moving a tab two places is two writes, so writes overlap in ordinary use.
 * Two rules keep overlapping writes honest:
 *
 * - The requests go out one at a time, in the order the changes were made
 *   (the mutation scope). Each carries the whole document, so the server ends
 *   on the last change the person made, never on an earlier one that arrived
 *   late. The scope holds back the request only: the cache is written as each
 *   change is made.
 * - Only the last write issued may touch the cache when it settles. An
 *   earlier response would undo a change the person has already seen applied.
 *   When that last write fails, the cache goes back to what the server last
 *   confirmed, not to the optimistic document of a write that failed before
 *   it.
 *
 * `useWriteHomeLayout` writes another profile preference the same optimistic
 * way and settles overlapping writes by a rule of its own (no scope, each
 * failure back to that write's own starting document). A change to how either
 * settles should be weighed against the other.
 */
export function useWriteNavShortcuts() {
  const queryClient = useQueryClient()

  return useMutation<NavShortcutsResponse, Error, NavShortcutsDocument | null, WriteContext>({
    mutationKey: NAV_SHORTCUTS_MUTATION_KEY,
    scope: { id: NAV_SHORTCUTS_KEY },
    mutationFn: (document: NavShortcutsDocument | null) =>
      apiRequest<NavShortcutsResponse>(
        API_ENDPOINTS.AUTH.NAV_SHORTCUTS,
        document ? { method: 'PUT', body: JSON.stringify(document) } : { method: 'DELETE' }
      ),
    onMutate: async (document: NavShortcutsDocument | null) => {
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
        }
        currentRun = run
      }
      for (const write of pending) run.writes.add(write)
      queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
        withProfilePreference(old, NAV_SHORTCUTS_KEY, document)
      )
      return { issue: ++issuedWrites, viewerId, run }
    },
    onSuccess: (response: NavShortcutsResponse, _document, context) => {
      if (!context) return
      const stored = response.nav_shortcuts ?? null
      context.run.document = stored
      if (context.issue !== issuedWrites) return
      queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
        settleProfilePreference(old, context.viewerId, NAV_SHORTCUTS_KEY, stored)
      )
    },
    onError: (_error: Error, _document, context) => {
      if (!context || context.issue !== issuedWrites) return
      queryClient.setQueryData(queryKeys.auth.profile, (old: unknown) =>
        settleProfilePreference(old, context.viewerId, NAV_SHORTCUTS_KEY, context.run.document)
      )
    },
    onSettled: () => {
      // Marked stale, not refetched: the entry is already reconciled, and the
      // next natural read re-validates it.
      // eslint-disable-next-line no-restricted-syntax -- refetchType none starts no fetch, and onMutate cancelled the one in flight when the write began
      queryClient.invalidateQueries({
        queryKey: queryKeys.auth.profile,
        refetchType: 'none',
      })
    },
  })
}
