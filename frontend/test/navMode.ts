import { NAV_MODE_ATTRIBUTE } from '@/lib/nav-mode'

/**
 * Replaces document.cookie with a temporary accessor: `read` is what a reader
 * sees (a function, to make reading throw), and every write is returned raw
 * instead of being parsed and stored as jsdom's own setter would.
 *
 * The accessor is an own property of `document`, so it outlives the test
 * unless restoreDocumentCookie (or resetNavMode) runs afterwards.
 */
export function stubDocumentCookie(
  read: string | (() => string) = ''
): string[] {
  const writes: string[] = []
  Object.defineProperty(document, 'cookie', {
    configurable: true,
    get: typeof read === 'function' ? read : () => read,
    set: (value: string) => writes.push(value),
  })
  return writes
}

/** Drops the accessor, so the prototype's real cookie is back. */
export function restoreDocumentCookie(): void {
  delete (document as { cookie?: unknown }).cookie
}

/**
 * A browser that has made no choice: no attribute on <html>, no `nav_mode`
 * cookie. jsdom keeps both between tests in one file.
 */
export function resetNavMode(): void {
  restoreDocumentCookie()
  document.documentElement.removeAttribute(NAV_MODE_ATTRIBUTE)
  document.cookie = 'nav_mode=; path=/; max-age=0'
}
