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

// The DOM typings in use do not describe `window.navigation`.
type WindowWithNavigation = Window & { navigation?: EventTarget }

const subscribe = (callback: () => void): (() => void) => {
  if (typeof window === 'undefined') return () => {}
  // The router writes the address with pushState, which fires no hashchange.
  // Where the Navigation API exists, `currententrychange` fires for it, so a
  // page that stays on screen while a link changes only its fragment reads
  // the new one.
  // The router pushes from an insertion effect, and the event fires inside
  // pushState, where React refuses to schedule an update; the read waits for
  // that commit to finish.
  const onEntryChange = () => queueMicrotask(callback)
  const navigation = (window as WindowWithNavigation).navigation
  window.addEventListener('hashchange', callback)
  navigation?.addEventListener('currententrychange', onEntryChange)
  return () => {
    window.removeEventListener('hashchange', callback)
    navigation?.removeEventListener('currententrychange', onEntryChange)
  }
}

const getSnapshot = (): string =>
  typeof window === 'undefined' ? '' : window.location.hash

// Returns "" so SSR + hydration agree; client re-renders with the real hash.
const getServerSnapshot = (): string => ''

/**
 * Subscribe to `window.location.hash`. Returns the hash including the
 * leading `#`, or `""` on the server. Re-renders when the fragment changes.
 *
 * Prefer this over `useEffect`-driven reads (visible flash of wrong UI on
 * mount) and over `useState(() => window.location.hash)` (hydration
 * mismatch in `'use client'` components — server returns one value, client
 * another). `useSyncExternalStore` is the React-recommended pattern for
 * browser APIs with subscribable mutable values.
 *
 * A client navigation writes the address with `pushState`, which fires no
 * `hashchange`. React compares the snapshot itself after a first
 * subscription, so a consumer that mounts during the navigation reads the new
 * fragment. A consumer that stays mounted and visible reads it through the
 * Navigation API's `currententrychange`, in browsers that have it. React does
 * not compare the snapshot again for a tree it kept hidden and shows again (a
 * page the router keeps for back and forward): that tree may have rendered
 * while hidden with the address of the page in front of it, and it is shown
 * before the address is written. Rendering once more whenever the effects
 * reconnect makes it read the address it is shown under.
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
