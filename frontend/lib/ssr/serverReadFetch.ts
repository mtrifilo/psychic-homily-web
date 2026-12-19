/**
 * The options a server read may pass: those of `fetch`, minus a body, with the
 * method narrowed to the two that are safe to send twice.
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
 * `fetch` for a server-side read of the backend, sent a second time, once, when
 * the first attempt dies on a stale keep-alive connection.
 *
 * Why: the API's edge closes an HTTP/1.1 connection after 60 idle seconds,
 * while a suspended function instance runs no timers, so the pool's own 4s idle
 * close never fires and the next read after a long enough pause can be written
 * onto a dead socket. That read never reaches the API, so the second attempt is
 * the first request the API (and its rate limiter) counts.
 *
 * Contract:
 * - Resolves with the first Response either attempt produces, whatever its
 *   status. A 429, a 404 or a 5xx is an answer and is never retried.
 * - Retries only when the first attempt throws a stale-connection failure (see
 *   STALE_CONNECTION_CODES), never on any other error, and at most once.
 * - Both attempts share `init.signal`, so a timeout budget covers the pair and a
 *   retry never extends it; an already-aborted signal is not retried.
 * - Rejects with the SECOND attempt's error when both fail, so a caller that
 *   reports its catch reports the read once.
 * - GET and HEAD only (the type forbids a body), because only an idempotent read
 *   may be sent twice without the caller knowing.
 *
 * The retry always carries a signal, even when the caller passed none. Next's
 * fetch memoizes an unsignalled GET per render by URL and headers, rejections
 * included, so an unsignalled retry would be handed the first attempt's
 * rejection without touching the network; a signal is that memo's documented
 * opt-out. The Data Cache key ignores the signal, so the retry reads and fills
 * the same entry.
 *
 * `fetchImpl` is a test seam; production always uses the global `fetch`.
 */
export async function serverReadFetch(
  url: string,
  init: ServerReadInit = {},
  fetchImpl: typeof fetch = fetch,
): Promise<Response> {
  try {
    return await fetchImpl(url, init)
  } catch (error) {
    if (!isStaleConnectionFailure(error) || init.signal?.aborted) throw error
    return fetchImpl(url, {
      ...init,
      signal: init.signal ?? new AbortController().signal,
    })
  }
}
