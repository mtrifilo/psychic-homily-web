'use client'

import { useSyncExternalStore, type ReactNode } from 'react'
import { usePathname } from 'next/navigation'
import { PathnameContext } from 'next/dist/shared/lib/hooks-client-context.shared-runtime'

/** The path Next prerenders the not-found document at. */
const PRERENDERED_PATHNAME = '/_not-found'

const subscribe = () => () => {}

/**
 * Hydrates `children` at the path they were prerendered at, then re-renders
 * them at the visitor's own.
 *
 * One prerendered not-found document answers every missing path, so while it
 * hydrates `usePathname()` names a path its markup was not rendered for.
 * React keeps server attributes that differ from the first client render, so
 * the sign-in link would keep returning people to `/_not-found` and the nav
 * would never mark its section; under `/admin`, where the side rail is left
 * out, hydration fails outright.
 *
 * `PathnameContext` is a Next internal: it is the context `usePathname` reads,
 * and Next exposes no public way to set it.
 */
export function PrerenderedPathname({ children }: { children: ReactNode }) {
  const requested = usePathname()
  const pathname = useSyncExternalStore(
    subscribe,
    () => requested,
    () => PRERENDERED_PATHNAME
  )
  return <PathnameContext.Provider value={pathname}>{children}</PathnameContext.Provider>
}
