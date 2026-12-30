/**
 * The way back from signing in again for a deletion, in two halves.
 *
 * The query pair opens the dialog when Settings loads. Anyone can put it in a
 * link, so by itself it opens the dialog at its first step.
 *
 * The record in sessionStorage says that this tab asked for the sign-in, and
 * for which account. It opens the confirm step, for that account alone, once.
 * Neither ticks nor sends anything.
 */
const REOPEN_PARAM = 'reopen'
const REOPEN_DELETE_ACCOUNT = 'delete-account'

/** Where signing in again for a deletion returns the reader: the open dialog. */
export const DELETE_ACCOUNT_RETURN_HREF = `/profile?tab=settings&${REOPEN_PARAM}=${REOPEN_DELETE_ACCOUNT}`

export function asksToReopenDeleteAccount(searchParams: {
  get: (name: string) => string | null
}): boolean {
  return searchParams.get(REOPEN_PARAM) === REOPEN_DELETE_ACCOUNT
}

/**
 * Takes the pair out of the address bar, so a reload or a copied address does
 * not open the dialog again. The App Router syncs `useSearchParams` with a
 * `replaceState` whose state argument is null.
 */
export function forgetDeleteAccountReturn(): void {
  const url = new URL(window.location.href)
  url.searchParams.delete(REOPEN_PARAM)
  window.history.replaceState(null, '', `${url.pathname}${url.search}${url.hash}`)
}

export const DELETE_ACCOUNT_RETURN_KEY = 'ph-delete-account-return'

/** Long enough for a sign-in; the server counts one as recent for as long. */
const RETURN_LIFETIME_MS = 10 * 60 * 1000

/** Records that this tab is leaving to sign in again to delete `accountId`. */
export function rememberDeleteAccountReturn(accountId: number): void {
  try {
    window.sessionStorage.setItem(
      DELETE_ACCOUNT_RETURN_KEY,
      JSON.stringify({ accountId, expires: Date.now() + RETURN_LIFETIME_MS })
    )
  } catch {
    // Storage unavailable: the dialog reopens at its first step.
  }
}

/** The account this tab left to sign in again for, once, or null. */
export function takeDeleteAccountReturn(): number | null {
  try {
    const stored = window.sessionStorage.getItem(DELETE_ACCOUNT_RETURN_KEY)
    window.sessionStorage.removeItem(DELETE_ACCOUNT_RETURN_KEY)
    if (stored === null) return null
    const { accountId, expires } = JSON.parse(stored)
    if (typeof accountId !== 'number' || typeof expires !== 'number') return null
    return Date.now() < expires ? accountId : null
  } catch {
    return null
  }
}
