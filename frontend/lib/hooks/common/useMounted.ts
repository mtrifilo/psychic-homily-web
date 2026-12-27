'use client'

import { useState, useSyncExternalStore } from 'react'

/** Flips when React subscribes, which it does once the component has mounted. */
function createMountStore() {
  let mounted = false
  return {
    subscribe(notify: () => void): () => void {
      mounted = true
      notify()
      return () => {}
    },
    getSnapshot: () => mounted,
  }
}

function getServerSnapshot(): boolean {
  return false
}

/**
 * `false` on this component's first render, `true` after it has mounted.
 *
 * Unlike `useHydrated`, which is already `true` on the first render of a
 * component mounted by a client-side navigation, this is `false` on EVERY
 * first render. It is for a value that must not decide the first paint even
 * when it is already known: a list keyed by that value has no previous rows to
 * hold on its first render, so it would open on a loading state in place of
 * rows it already has.
 */
export function useMounted(): boolean {
  const [store] = useState(createMountStore)
  return useSyncExternalStore(
    store.subscribe,
    store.getSnapshot,
    getServerSnapshot
  )
}
