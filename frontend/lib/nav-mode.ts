// The navigation layout a visitor chose: the top bar (the default) or the side
// rail.
//
// The server sends every visitor the same document, holding both layouts. The
// choice is the `data-nav-mode` attribute on <html>, which CSS reads through
// the `nav-top` and `nav-side` variants in app/globals.css. NAV_MODE_PRE_PAINT
// sets it from the `nav_mode` cookie before first paint.
//
// This module is the only place that touches the attribute or the cookie.
//
// Safe to import from server code: nothing here runs at module load. The
// functions that touch `document` are for event handlers and effects only.

const NAV_MODE_COOKIE = 'nav_mode'

/** On <html>. `side` selects the side layout; absent means the top bar. */
export const NAV_MODE_ATTRIBUTE = 'data-nav-mode'

export type NavMode = 'top' | 'side'

const DEFAULT_NAV_MODE: NavMode = 'top'

/**
 * Coerce an arbitrary stored value to a NavMode. Only the exact value `side`
 * opts in; anything else (missing, malformed, stale) is the top bar. Mirrors
 * the backend's users.nav_mode CHECK.
 */
export function parseNavMode(value: string | undefined | null): NavMode {
  return value === 'side' ? 'side' : DEFAULT_NAV_MODE
}

/**
 * Whether a value is a choice somebody made. Use this, not parseNavMode, where
 * "no answer" must not be read as a choice of the top bar.
 */
export function isNavMode(value: unknown): value is NavMode {
  return value === 'top' || value === 'side'
}

// One year: the cookie decides first paint for a returning visitor, signed in
// or not, so it must outlive the browser session.
const NAV_MODE_MAX_AGE_SECONDS = 60 * 60 * 24 * 365

/** The layout the document is showing. */
export function currentNavMode(): NavMode {
  return parseNavMode(
    document.documentElement.getAttribute(NAV_MODE_ATTRIBUTE)
  )
}

/**
 * Show `mode` now and remember it on this browser. Showing and remembering are
 * one operation so the layout on screen and the layout the next page load
 * paints cannot drift apart.
 */
export function setNavMode(mode: NavMode): void {
  const root = document.documentElement
  if (mode === 'side') {
    root.setAttribute(NAV_MODE_ATTRIBUTE, mode)
  } else {
    root.removeAttribute(NAV_MODE_ATTRIBUTE)
  }
  writeNavModeCookie(mode)
}

// `path=/` so every route reads it. `SameSite=Lax`: a first-party preference
// that should still ride top-level navigations. `Secure` only over HTTPS: a
// Secure cookie written by script over plain-HTTP dev (a LAN address, not
// localhost) is silently dropped. Not `HttpOnly`: the pre-paint script reads
// it.
function writeNavModeCookie(mode: NavMode): void {
  const secure = location.protocol === 'https:' ? '; Secure' : ''
  document.cookie = `${NAV_MODE_COOKIE}=${mode}; path=/; max-age=${NAV_MODE_MAX_AGE_SECONDS}; SameSite=Lax${secure}`
}

const SIDE: NavMode = 'side'

/**
 * Source of the statements that set the attribute from the cookie.
 * lib/hydration/prePaint.ts runs them inline in <head>, before first paint,
 * in their own function scope and inside a try/catch.
 *
 * Must agree with parseNavMode: only the exact value `side` opts in. It reads
 * the first `nav_mode` pair in the cookie string, as a server's cookie parser
 * does. It never removes the attribute, because the server HTML never
 * carries it.
 */
export const NAV_MODE_PRE_PAINT = `var m=/(?:^|;\\s*)${NAV_MODE_COOKIE}=([^;]*)/.exec(document.cookie);if(m&&m[1]==="${SIDE}")document.documentElement.setAttribute("${NAV_MODE_ATTRIBUTE}","${SIDE}");`
