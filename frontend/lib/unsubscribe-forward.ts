import * as Sentry from '@sentry/nextjs'
import { OAUTH_BACKEND_URL } from '@/lib/api-base'

/**
 * Emails link to the API host for unsubscribing. Emails delivered before that
 * was so carry the same path and signature on this host, and these two
 * functions keep them working.
 *
 * The target host is configuration and `path` comes from the matched route, so
 * the request only ever supplies the query string.
 */
function apiAddress(request: Request, path: string): URL {
  const target = new URL(path, OAUTH_BACKEND_URL)
  target.search = new URL(request.url).search
  return target
}

/** GET: a person opened the link. Sends them on to the API host's page. */
export function openUnsubscribePage(request: Request, path: string): Response {
  return new Response(null, {
    status: 307,
    headers: {
      Location: apiAddress(request, path).toString(),
      'Cache-Control': 'no-store',
    },
  })
}

/**
 * POST: a mail app's one-click button. Passed on rather than redirected,
 * because RFC 8058 warns that mail apps do not repeat a POST after a redirect.
 */
export async function forwardOneClickUnsubscribe(
  request: Request,
  path: string
): Promise<Response> {
  try {
    const answer = await fetch(apiAddress(request, path), {
      method: 'POST',
      headers: {
        'Content-Type':
          request.headers.get('content-type') ?? 'application/x-www-form-urlencoded',
      },
      body: await request.text(),
      cache: 'no-store',
      signal: AbortSignal.timeout(10_000),
    })
    return new Response(await answer.text(), {
      status: answer.status,
      headers: {
        'Content-Type': answer.headers.get('content-type') ?? 'application/json',
        'Cache-Control': 'no-store',
      },
    })
  } catch (error) {
    Sentry.captureException(error, { tags: { service: 'unsubscribe-forward' } })
    return Response.json({ unsubscribed: false }, { status: 502 })
  }
}
