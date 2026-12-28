'use client'

import { useEffect } from 'react'
import { usePathname } from 'next/navigation'
import { useAuthContext } from '@/lib/context/AuthContext'
import { followPendingAction } from '@/lib/hooks/common/pendingGatedAction'

/**
 * Tells the action a signed-out viewer pressed where they are, so it is
 * forgotten once they stop signing in for it (see `followPendingAction`).
 *
 * Mounted once, above every page, because the pages that matter most are the
 * ones with no gated control on them. Renders nothing.
 */
export function PendingActionTrip(): null {
  const pathname = usePathname()
  const { authStatus } = useAuthContext()

  useEffect(() => {
    followPendingAction(pathname, authStatus)
  }, [pathname, authStatus])

  return null
}
