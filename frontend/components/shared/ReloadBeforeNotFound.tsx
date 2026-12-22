'use client'

import { useEffect, useSyncExternalStore, type ReactNode } from 'react'
import { LoadingSpinner } from './LoadingSpinner'
import { reloadPage } from './pageReload'

/**
 * How long after a reload of one path a not-found there is shown without
 * another reload. Bounds the reloads to one per path per window, so a page
 * that stays not found never reloads in a loop.
 */
export const RELOAD_COOLDOWN_MS = 30_000

/** Session storage, because the reload drops every module's state. */
const STORAGE_KEY = 'reload-before-not-found'

interface LastReload {
  path: string
  at: number
}

/**
 * True when `path` was reloaded within the cooldown, or when session storage
 * cannot be read: without it a reload could not be bounded, so the not-found
 * page is shown at once.
 */
function reloadedRecently(path: string): boolean {
  try {
    const last = JSON.parse(
      sessionStorage.getItem(STORAGE_KEY) ?? 'null'
    ) as LastReload | null
    return (
      last !== null &&
      last.path === path &&
      Date.now() - last.at < RELOAD_COOLDOWN_MS
    )
  } catch {
    return true
  }
}

/** False when the reload could not be recorded, so it must not happen. */
function recordReload(path: string): boolean {
  try {
    const last: LastReload = { path, at: Date.now() }
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify(last))
    return true
  } catch {
    return false
  }
}

// Paths whose mounted not-found has decided to show its text. The decision
// is made once per mount, in the effect, so neither hydration (which renders
// the server snapshot first) nor a later re-render can reverse it.
const showingPaths = new Set<string>()
const listeners = new Set<() => void>()

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

function setShowing(path: string, showing: boolean): void {
  if (showing) showingPaths.add(path)
  else showingPaths.delete(path)
  listeners.forEach(listener => listener())
}

const showingOnClient = () => showingPaths.has(window.location.pathname)
// The server cannot know whether this is the reloaded load, so it renders the
// spinner; a page that stays not found shows its text after hydration.
const showingOnServer = () => false

/**
 * Shows `children` (the not-found UI) only after the document has been
 * loaded once more and is still not found; until then it shows a spinner.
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
    subscribe,
    showingOnClient,
    showingOnServer
  )

  useEffect(() => {
    const path = window.location.pathname
    if (reloadedRecently(path) || !recordReload(path)) {
      setShowing(path, true)
      return () => setShowing(path, false)
    }
    reloadPage()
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
