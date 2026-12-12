'use client'

import { useEffect } from 'react'
import { useAuthContext } from '@/lib/context/AuthContext'
import { currentNavMode, isNavMode, setNavMode } from '@/lib/nav-mode'

/**
 * Brings this browser's nav layout in line with the signed-in account's saved
 * choice.
 *
 * First paint follows this browser's cookie, because the server HTML is the
 * same for every visitor. The account can therefore only be applied here,
 * once the profile is known on the client: when it differs from the layout on
 * screen the account wins, and the cookie is rewritten so the next page load
 * paints it first.
 *
 * A signed-out visitor is left alone, and so is a profile that carries no
 * saved choice: "no answer" is not a choice of the top bar.
 *
 * The effect depends on the saved value alone, so it runs when the account's
 * choice arrives or changes and not on every profile refetch. A control that
 * changes the layout ahead of its own save is therefore not undone by an
 * unrelated refetch that still carries the old value.
 *
 * Renders nothing.
 */
export function NavModeAccountSync(): null {
  // AuthProvider hands out a user only for a settled signed-in viewer.
  const { user } = useAuthContext()
  const saved = user?.nav_mode

  useEffect(() => {
    if (isNavMode(saved) && saved !== currentNavMode()) {
      setNavMode(saved)
    }
  }, [saved])

  return null
}
