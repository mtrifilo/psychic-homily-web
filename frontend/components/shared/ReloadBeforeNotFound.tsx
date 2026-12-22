'use client'

import { useEffect, useSyncExternalStore, type ReactNode } from 'react'
import { LoadingSpinner } from './LoadingSpinner'
import { reloadPage } from './pageReload'

/**
 * The path the current document was loaded at. A client-side navigation
 * changes `location` but not this, so a not-found mounted at another path was
 * reached by a client-side navigation. Falls back to the current path when
 * the browser reports no navigation entry, which reads as "loaded here".
 */
function documentPath(): string {
  const [entry] = performance.getEntriesByType('navigation')
  return entry ? new URL(entry.name).pathname : window.location.pathname
}

/**
 * Whether the not-found text is shown rather than reloading. A document
 * loaded at this path came from the server just now, so its not-found is
 * current: that covers a hard load and the load a reload makes, which is what
 * bounds this to one reload. Offline, a reload would replace the page with
 * the browser's error page.
 */
function showsNotFound(): boolean {
  return documentPath() === window.location.pathname || !navigator.onLine
}

const subscribeToNothing = () => () => {}
// The server cannot read the browser's navigation entry, so it renders the
// spinner; a not-found that is current shows its text after hydration.
const showsNotFoundOnServer = () => false

/**
 * Shows `children` (the not-found UI) when the page was loaded at this path;
 * when a client-side navigation reached it, reloads the page instead.
 *
 * A page whose server render calls `notFound()` after a failed backend read
 * produces a not-found result that the client router keeps and replays, for
 * example from a full prefetch taken while the backend was failing. A
 * `router.refresh()` cannot recover it: the not-found boundary stays
 * triggered until the pathname changes. A reload starts from the server
 * with an empty router cache.
 */
export function ReloadBeforeNotFound({ children }: { children: ReactNode }) {
  const showNotFound = useSyncExternalStore(
    subscribeToNothing,
    showsNotFound,
    showsNotFoundOnServer
  )

  useEffect(() => {
    // Read live rather than from the render: hydration renders the server
    // snapshot first.
    if (!showsNotFound()) reloadPage()
  }, [])

  if (!showNotFound) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <LoadingSpinner />
      </div>
    )
  }
  return children
}
