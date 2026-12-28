/**
 * The query pair that opens the delete-account dialog at its confirm step
 * when Settings loads. Anyone can put it in a link, so it opens the dialog and
 * does nothing else: it ticks nothing, sends nothing, and is not evidence that
 * the viewer just signed in.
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
