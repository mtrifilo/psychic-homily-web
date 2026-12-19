'use client'

import { useState, useEffect, useCallback } from 'react'

const RECENT_SEARCHES_KEY = 'command-palette-recent-v2'
/**
 * Where recents lived when each was a bare label. Read only until
 * RECENT_SEARCHES_KEY is first written, by a save or a clear, and never given
 * a value: a tab still running an older copy of this app reads and rewrites
 * this key as a list of strings, so it must not meet an entry of another shape
 * here, and what it writes must not replace entries it cannot hold. The cost
 * is that what such a tab (or a rolled-back release) saves after that first
 * write is never read. Clearing recents removes this key, so the names in it
 * do not outlive the clear.
 */
const LABEL_ONLY_RECENT_SEARCHES_KEY = 'command-palette-recent'
const MAX_RECENT_SEARCHES = 5

/**
 * Something picked from the palette before.
 *
 * A page is its label alone: the palette's route table resolves the label, so
 * the recent follows the page when it is renamed or moved. An entity carries
 * the site path of its page as `href`, because nothing else can name it. A
 * recent with no `href` that names no page is a name and nothing more, and
 * what it stands for is the palette's to decide: an entity saved before paths
 * were stored, or a label the palette no longer keeps as a recent.
 */
export interface RecentSearch {
  label: string
  href?: string
}

/**
 * Two recents with the same key are the same entry: the same path, or the same
 * label with no path. An artist and a venue that share a name have different
 * paths, so they are two entries.
 */
export function recentSearchKey(recent: RecentSearch): string {
  return recent.href === undefined
    ? `label:${recent.label}`
    : `path:${recent.href}`
}

/**
 * Whether `href` is a path on this site. A stored recent is navigated to and
 * storage is outside this app's control, so the test is where the browser
 * would take it, not how it is spelled: "//host", "/\host" and a slash followed
 * by a tab all resolve to another origin.
 */
function isSitePath(href: string): boolean {
  if (!href.startsWith('/')) return false
  try {
    return (
      new URL(href, window.location.origin).origin === window.location.origin
    )
  } catch {
    return false
  }
}

/**
 * The recent one stored value holds, or none when it holds nothing usable. A
 * bare string reads as a label under either key; it is the only shape
 * LABEL_ONLY_RECENT_SEARCHES_KEY holds. An entry whose path is present and is
 * not a site path is dropped whole, not kept as a label: its name would then
 * be offered as something to open.
 */
function recentFromStored(value: unknown): RecentSearch | undefined {
  if (typeof value === 'string') {
    return value.trim() ? { label: value } : undefined
  }
  if (typeof value !== 'object' || value === null) return undefined
  const { label, href } = value as { label?: unknown; href?: unknown }
  if (typeof label !== 'string' || !label.trim()) return undefined
  if (href === undefined) return { label }
  if (typeof href !== 'string' || !isSitePath(href)) return undefined
  return { label, href }
}

/**
 * The stored recents, or none. Storage is outside this app's control (an
 * extension or a hand edit can leave anything there), so a value that is not
 * a list reads as no recents, and an entry that is not a recent this app
 * could have written reads as no recent, never reaching render or
 * navigation. Unreadable text reads as no recents too, not as an error, so
 * the next recent saved replaces it.
 */
function readStoredRecents(): RecentSearch[] {
  const stored =
    localStorage.getItem(RECENT_SEARCHES_KEY) ??
    localStorage.getItem(LABEL_ONLY_RECENT_SEARCHES_KEY)
  if (!stored) return []
  let parsed: unknown
  try {
    parsed = JSON.parse(stored)
  } catch {
    return []
  }
  if (!Array.isArray(parsed)) return []
  return parsed
    .flatMap(value => recentFromStored(value) ?? [])
    .slice(0, MAX_RECENT_SEARCHES)
}

/**
 * Hook for managing the command palette open/close state and keyboard shortcut.
 * Handles Cmd+K (Mac) / Ctrl+K (Windows/Linux) to toggle the palette.
 * Also manages recent searches persisted in localStorage.
 *
 * Should only be used once in the component tree (in CommandPalette).
 * Other components can trigger the palette by dispatching a custom event:
 *   window.dispatchEvent(new Event('open-command-palette'))
 */
export function useCommandPalette() {
  const [open, setOpen] = useState(false)

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'k' && (e.metaKey || e.ctrlKey)) {
        e.preventDefault()
        setOpen(prev => !prev)
      }
    }

    const handleCustomOpen = () => {
      setOpen(true)
    }

    document.addEventListener('keydown', handleKeyDown)
    window.addEventListener('open-command-palette', handleCustomOpen)
    return () => {
      document.removeEventListener('keydown', handleKeyDown)
      window.removeEventListener('open-command-palette', handleCustomOpen)
    }
  }, [])

  const getRecentSearches = useCallback((): RecentSearch[] => {
    if (typeof window === 'undefined') return []
    try {
      return readStoredRecents()
    } catch {
      return []
    }
  }, [])

  /**
   * Moves `recent` to the front of the recents. `isSameEntry` names stored
   * entries that are the same destination under another key (a route's former
   * label, an entity saved without its path), which are dropped so they do
   * not hold a slot.
   */
  const addRecentSearch = useCallback(
    (recent: RecentSearch, isSameEntry?: (stored: RecentSearch) => boolean) => {
      if (typeof window === 'undefined') return
      const label = recent.label.trim()
      if (!label) return
      const added: RecentSearch = { ...recent, label }
      const addedKey = recentSearchKey(added)

      try {
        const kept = readStoredRecents().filter(
          stored => recentSearchKey(stored) !== addedKey && !isSameEntry?.(stored)
        )
        const updated = [added, ...kept].slice(0, MAX_RECENT_SEARCHES)
        localStorage.setItem(RECENT_SEARCHES_KEY, JSON.stringify(updated))
      } catch {
        // Ignore storage errors
      }
    },
    []
  )

  const clearRecentSearches = useCallback(() => {
    if (typeof window === 'undefined') return
    try {
      // Both lists go first, because removing cannot run out of room: if the
      // write below fails, nothing is left to read.
      localStorage.removeItem(LABEL_ONLY_RECENT_SEARCHES_KEY)
      localStorage.removeItem(RECENT_SEARCHES_KEY)
      // An empty list, not a missing key: a missing key reads as "never
      // written" and falls back to the label-only key.
      localStorage.setItem(RECENT_SEARCHES_KEY, '[]')
    } catch {
      // Ignore storage errors
    }
  }, [])

  return {
    open,
    setOpen,
    getRecentSearches,
    addRecentSearch,
    clearRecentSearches,
  }
}

/**
 * Utility to open the command palette from any component.
 * Dispatches a custom DOM event that useCommandPalette listens for.
 */
export function openCommandPalette() {
  window.dispatchEvent(new Event('open-command-palette'))
}
