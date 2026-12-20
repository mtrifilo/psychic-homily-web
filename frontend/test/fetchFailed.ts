/**
 * The error Node's fetch (undici) throws when the request fails below HTTP: a
 * `TypeError('fetch failed')` whose `cause` carries the socket error's `code`,
 * such as `ECONNRESET` for a connection the far side reset.
 */
export function fetchFailed(code: string): TypeError {
  const cause = Object.assign(new Error(`read ${code}`), { code })
  return new TypeError('fetch failed', { cause })
}
