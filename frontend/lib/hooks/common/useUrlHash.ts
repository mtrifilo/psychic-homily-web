'use client'

import { useEffect, useReducer, useRef, useSyncExternalStore } from 'react'

/**
 * Anchor for graph sections on entity detail pages (RelatedArtists,
 * CollectionGraph, SceneGraph, VenueBillNetwork). Cmd+K constructs
 * `${path}${GRAPH_HASH}` deep-links; consumers compare `useUrlHash() ===
 * GRAPH_HASH` to decide whether to auto-open. Centralized so a rename
 * doesn't have to update five callsites.
 */
export const GRAPH_HASH = '#graph'

const subscribe = (callback: () => void): (() => void) => {
  if (typeof window === 'undefined') return () => {}
  window.addEventListener('hashchange', callback)
  return () => window.removeEventListener('hashchange', callback)
}

const getSnapshot = (): string =>
  typeof window === 'undefined' ? '' : window.location.hash

// Returns "" so SSR + hydration agree; client re-renders with the real hash.
const getServerSnapshot = (): string => ''

/**
 * Subscribe to `window.location.hash`. Returns the hash including the
 * leading `#`, or `""` on the server. Re-renders on `hashchange`.
 *
 * Prefer this over `useEffect`-driven reads (visible flash of wrong UI on
 * mount) and over `useState(() => window.location.hash)` (hydration
 * mismatch in `'use client'` components — server returns one value, client
 * another). `useSyncExternalStore` is the React-recommended pattern for
 * browser APIs with subscribable mutable values.
 *
 * A client navigation writes the address with `pushState`, which fires no
 * event. React compares the snapshot itself after a first subscription, so a
 * consumer that mounts during the navigation reads the new fragment. It does
 * not do so for a tree it kept hidden and shows again (a page the router keeps
 * for back and forward): that tree may have rendered while hidden with the
 * address of the page in front of it, and it is shown before the address is
 * written. Rendering once more whenever the effects reconnect makes it read
 * the address it is shown under.
 */
export function useUrlHash(): string {
  const [, readAgain] = useReducer((reads: number) => reads + 1, 0)
  const hasConnected = useRef(false)
  useEffect(() => {
    if (hasConnected.current) readAgain()
    hasConnected.current = true
  }, [])
  return useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot)
}
