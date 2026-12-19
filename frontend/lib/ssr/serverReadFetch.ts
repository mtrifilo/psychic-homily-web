/**
 * The options a server read may pass: those of `fetch`, minus a body, with the
 * method narrowed to GET and HEAD, the two a retry may send twice without the
 * caller knowing.
 */
export type ServerReadInit = Omit<RequestInit, 'method' | 'body'> & {
  method?: 'GET' | 'HEAD'
}

/**
 * The `cause.code` values of a request that died on a pooled keep-alive
 * connection the far side had already closed: the write lands on a dead socket
 * and the peer answers with a reset (`ECONNRESET`), refuses the write (`EPIPE`),
 * or its close is seen mid-request (`UND_ERR_SOCKET`, undici's "other side
 * closed").
 *
 * Deliberately narrow. A refused or timed-out CONNECT, a DNS failure or a TLS
 * error says the backend is unreachable right now, and an immediate second
 * attempt would only double the wait and the load.
 */
const STALE_CONNECTION_CODES: ReadonlySet<string> = new Set([
  'ECONNRESET',
  'EPIPE',
  'UND_ERR_SOCKET',
])

/**
 * Whether `error` is Node's fetch failing on a reused connection: the
 * `TypeError('fetch failed')` undici throws, carrying one of the codes above as
 * its `cause`. An abort or timeout is a `DOMException`, and an HTTP status never
 * throws, so neither can match.
 */
function isStaleConnectionFailure(error: unknown): boolean {
  if (!(error instanceof TypeError)) return false
  const code = (error.cause as { code?: unknown } | undefined)?.code
  return typeof code === 'string' && STALE_CONNECTION_CODES.has(code)
}

/**
 * `fetch` for a server-side GET or HEAD of the backend, sent a second time,
 * once, when the first attempt dies on a stale keep-alive connection. It adds
 * no headers: the caller still passes the server-read headers.
 *
 * Why: Railway's edge closes an idle HTTP/1.1 connection after 60 seconds (its
 * public networking limits), and the backend sends no keep-alive hint, so
 * undici keeps an idle socket for its default 4 seconds. A suspended function
 * instance runs no timers, so that close can be skipped and the next read
 * after a long pause written onto a socket the edge has closed. A retry is free
 * against the backend's rate limiter only when the dead socket fails before
 * the request reaches the API; a connection cut after the API received it
 * makes the retry a second counted read, which one retry bounds at one.
 *
 * Contract:
 * - Any Response is returned as is: a 429, a 404 or a 5xx is an answer, and
 *   only a thrown stale-connection failure is retried, at most once.
 * - Both attempts share `init.signal`, so a timeout budget covers the pair and a
 *   retry never extends it; an already-aborted signal is not retried.
 * - Rejects with the SECOND attempt's error when both fail, so a caller that
 *   reports its catch reports the read once.
 *
 * Each attempt gets its own copy of `init`, because Next's patched fetch
 * deletes `next` from the object it is handed during static generation; a
 * retry built from the mutated original would lose its cache config and, under
 * `cacheComponents`, hang instead of fetching.
 *
 * The retry sets `keepalive`, which Node's fetch ignores outside a browser.
 * Next's per-render fetch memo (`createDedupeFetch` in
 * next/dist/server/lib/dedupe-fetch.js) stores rejections too, and it skips a
 * request that has a signal or `keepalive`; Next strips the signal on a stale
 * Data Cache refresh but passes `keepalive` through, so only `keepalive` keeps
 * the retry from being handed the first attempt's rejection on every path.
 * Neither field is part of the Data Cache key, so the retry reads and fills
 * the same entry. Recheck both facts when upgrading Next.
 *
 * `fetchImpl` is a test seam; production always uses the global `fetch`.
 */
export async function serverReadFetch(
  url: string,
  init: ServerReadInit = {},
  fetchImpl: typeof fetch = fetch,
): Promise<Response> {
  try {
    return await fetchImpl(url, { ...init })
  } catch (error) {
    if (!isStaleConnectionFailure(error) || init.signal?.aborted) throw error
    return fetchImpl(url, { ...init, keepalive: true })
  }
}
