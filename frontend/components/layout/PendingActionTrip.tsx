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
 *
 * A provisional 'anonymous' counts as not knowing yet: the viewer can be back
 * on their page before the read that names them lands.
 */
export function PendingActionTrip(): null {
  const pathname = usePathname()
  const { authStatus, isAnonymousProvisional } = useAuthContext()
  const settledStatus = isAnonymousProvisional ? 'pending' : authStatus

  useEffect(() => {
    followPendingAction(pathname, settledStatus)
  }, [pathname, settledStatus])

  return null
}
