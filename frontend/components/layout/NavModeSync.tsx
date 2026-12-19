'use client'

import { useEffect } from 'react'
import { useAuthContext } from '@/lib/context/AuthContext'
import {
  chosenNavMode,
  isNavMode,
  restoreRememberedNavMode,
  setNavMode,
} from '@/lib/nav-mode'

/**
 * Keeps the nav layout chosen on <html> in step with its source once React
 * runs the document: what this browser remembers, and over that the
 * signed-in account's saved choice.
 *
 * First paint follows this browser's cookie, because the server cannot know
 * the choice. The account can therefore only be applied here, once the
 * profile is known on the client: when it differs from the chosen layout the
 * account wins, and the cookie is rewritten so the next page load paints it
 * first.
 *
 * A signed-out visitor keeps what the browser remembers, and so does a
 * profile that carries no saved choice: "no answer" is not a choice of the
 * top bar. Their cookie is never written here.
 *
 * The remembered layout is restored before the account is compared, so the
 * comparison is against what the next page load would paint even when React
 * has stripped the attribute (see restoreRememberedNavMode).
 *
 * The effect depends on the saved value alone, so it runs on mount and when
 * the account's choice arrives or changes, not on every profile refetch. A
 * control that changes the layout ahead of its own save is therefore not
 * undone by an unrelated refetch that still carries the old value.
 *
 * Renders nothing.
 */
export function NavModeSync(): null {
  // AuthProvider hands out a user only for a settled signed-in viewer.
  const { user } = useAuthContext()
  const saved = user?.nav_mode

  useEffect(() => {
    restoreRememberedNavMode()
    if (isNavMode(saved) && saved !== chosenNavMode()) {
      setNavMode(saved)
    }
  }, [saved])

  return null
}
