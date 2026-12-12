import type { Page } from '@playwright/test'
import { poll } from './runner'
import type { Role } from './steps'

/**
 * The one place that decides how the driver tells which session a page has
 * settled into. Change it here when the product changes how it shows that.
 *
 * Signed-in state is read only from the page after it has rendered, never
 * from the server's HTML or the first frame: the session may be resolved in
 * the browser after hydration, so an early read can be wrong either way. The
 * signal is an element that is attached, not necessarily visible: the top
 * bar's account cluster is hidden by CSS below the small breakpoint but stays
 * in the DOM.
 *
 * The visitor's link also shows while the session is still pending, so for a
 * visitor it proves only that no account rendered; the visitor's context has
 * no session cookie, which is what makes it a visitor.
 */
export interface SessionSignal {
  /** Names the signal in a failure message. */
  description: string
  selector: string
}

export function sessionSignal(role: Role): SessionSignal {
  if (role === 'visitor') {
    return { description: 'the "login / sign-up" link', selector: 'a[href^="/auth"]:has-text("login / sign-up")' }
  }
  return { description: 'an enabled "User menu" button', selector: 'button[aria-label="User menu"]:not([disabled])' }
}

export const SESSION_SETTLE_MS = 15_000

/**
 * Waits, bounded, for role's signal. Returns null once it is there, or a
 * message naming the signal that never appeared.
 */
export async function waitForSession(
  page: Page,
  role: Role,
  timeoutMs = SESSION_SETTLE_MS,
  aborted: () => boolean = () => false
): Promise<string | null> {
  const signal = sessionSignal(role)
  const outcome = await poll(async () => ({ pass: (await page.locator(signal.selector).count()) > 0, detail: '' }), timeoutMs, { aborted })
  return outcome.pass ? null : `${signal.description} never appeared within ${timeoutMs} ms, so the page did not settle as ${role}`
}
