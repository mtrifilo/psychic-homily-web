'use client'

import { useSyncExternalStore } from 'react'

// Whether the top bar is leaving links off its one line right now. PrimaryNav
// measures that and is the only writer. The top bar's editor on the
// Appearance page reads it, far from the bar in the tree, so the answer is
// kept here and not passed down.

let clipped = false
const listeners = new Set<() => void>()

/** For PrimaryNav alone: whether some of the bar's links are clipped. */
export function setTopBarLinksClipped(next: boolean): void {
  if (next === clipped) return
  clipped = next
  for (const listener of listeners) listener()
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/**
 * Whether some of the top bar's links do not fit the window. False on the
 * server, and wherever the bar shows no links at all (below `xl`, and in the
 * side layout).
 */
export function useTopBarLinksClipped(): boolean {
  return useSyncExternalStore(
    subscribe,
    () => clipped,
    () => false
  )
}
