'use client'

import { useSyncExternalStore } from 'react'

/**
 * Anchor for graph sections on entity detail pages (RelatedArtists,
 * CollectionGraph, SceneGraph, VenueBillNetwork). Cmd+K constructs
 * `${path}${GRAPH_HASH}` deep-links; consumers compare `useUrlHash() ===
 * GRAPH_HASH` to decide whether to auto-open. Centralized so a rename
 * doesn't have to update five callsites.
 */
export const GRAPH_HASH = '#graph'

// Back and forward between two routes' history entries fire `popstate` but no
// `hashchange`, so both are needed for the hash to follow the address bar. A
// client navigation's pushState fires neither; React re-reads the snapshot
// after that commit.
const subscribe = (callback: () => void): (() => void) => {
  if (typeof window === 'undefined') return () => {}
  window.addEventListener('hashchange', callback)
  window.addEventListener('popstate', callback)
  return () => {
    window.removeEventListener('hashchange', callback)
    window.removeEventListener('popstate', callback)
  }
}

const getSnapshot = (): string =>
  typeof window === 'undefined' ? '' : window.location.hash

// Returns "" so SSR + hydration agree; client re-renders with the real hash.
const getServerSnapshot = (): string => ''

/**
 * Subscribe to `window.location.hash`. Returns the hash including the
 * leading `#`, or `""` on the server. Re-renders on `hashchange` and
 * `popstate`.
 *
 * Prefer this over `useEffect`-driven reads (visible flash of wrong UI on
 * mount) and over `useState(() => window.location.hash)` (hydration
 * mismatch in `'use client'` components — server returns one value, client
 * another). `useSyncExternalStore` is the React-recommended pattern for
 * browser APIs with subscribable mutable values.
 */
export function useUrlHash(): string {
  return useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot)
}
