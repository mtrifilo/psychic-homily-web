'use client'

import { useMemo } from 'react'
import { isSameUserId } from '@/features/auth/authUser'
import { useProfile } from '@/features/auth/hooks/useAuth'
import { useAuthContext } from '@/lib/context/AuthContext'
import type { NavViewer } from './navData'
import { resolveNavShortcuts } from './navShortcuts'
import type { NavShortcuts, NavShortcutsDocument } from './navShortcuts'

/** A viewer's bars, and which viewer the bars were resolved for. */
export interface ViewerNavShortcuts extends NavShortcuts {
  viewer: NavViewer
  /**
   * The document the viewer's account stores: null when it stores none, and
   * undefined until the profile of the viewer the context names has been
   * read. A write replaces the whole document, so nothing may be saved while
   * this is undefined: the lists the account holds are not known yet.
   */
  stored: NavShortcutsDocument | null | undefined
}

/**
 * The bottom bar tabs and top bar links for whoever is looking.
 *
 * `signed-in` is a settled authenticated viewer only, read from `authStatus`:
 * the signal the top bar's account cluster reads, and the one the bottom bar's
 * Account cell takes from here, so a bar and the account control beside it
 * cannot disagree about who is looking. `isLoading` is not that signal. It is
 * false both before the profile fetch starts and after it fails, so it has
 * windows where it falls through to a claim the context has not settled (see
 * the AuthStatus type).
 *
 * The stored document comes from the profile query, and nothing else: no copy
 * is kept in the browser. The first paint shows the viewer's own bars only
 * when the server render was seeded with their profile (AuthHydrator, when
 * its profile read resolves). A render without that seed starts from the
 * signed-out defaults and changes to the viewer's bars once the browser's own
 * profile read settles. A change saved later reaches both bars through the
 * same cache entry.
 */
export function useNavShortcuts(): ViewerNavShortcuts {
  const { user, authStatus } = useAuthContext()
  const { data: profile } = useProfile()

  const viewer: NavViewer = authStatus === 'authenticated' ? 'signed-in' : 'signed-out'
  // The profile payload can name an earlier account than the context does: a
  // sign-in over an open session whose profile refetch failed leaves the old
  // payload in the cache, and the context then answers with the new viewer.
  // Bars are read only from the payload of the viewer the context names.
  // Preferences hang off `user.preferences`, not off the user.
  const stored = isSameUserId(profile?.user?.id, user?.id)
    ? (profile?.user?.preferences?.nav_shortcuts ?? null)
    : undefined

  return useMemo(
    () => ({ viewer, stored, ...resolveNavShortcuts(viewer, stored) }),
    [viewer, stored]
  )
}
