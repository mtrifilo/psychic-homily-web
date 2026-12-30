import * as Sentry from '@sentry/nextjs'
import { OAUTH_BACKEND_URL } from '@/lib/api-base'

/**
 * Emails link to the API host for unsubscribing. Emails delivered before that
 * was so carry the same path and signature on this host. These two functions
 * send them on: the route handlers under app/unsubscribe use both, and proxy.ts
 * uses the POST one for /unsubscribe/show-reminders, whose GET is a page here.
 *
 * The path and the query are the request's own; the host is configuration, so
 * nothing in a link can send its reader or a POST anywhere else.
 */
function apiAddress(request: Request): URL {
  const { pathname, search } = new URL(request.url)
  const target = new URL(OAUTH_BACKEND_URL)
  target.pathname = pathname
  target.search = search
  return target
}

/** GET: a person opened the link. Sends them on to the API host's page. */
export function openUnsubscribePage(request: Request): Response {
  return new Response(null, {
    status: 307,
    headers: {
      Location: apiAddress(request).toString(),
      'Cache-Control': 'no-store',
    },
  })
}

/**
 * POST: a mail app's one-click button. Passed on rather than redirected,
 * because RFC 8058 forbids answering this POST with a redirect. It only runs
 * for a request that reaches the app: a host redirect or a bot check in front of
 * the site answers first.
 */
export async function forwardOneClickUnsubscribe(
  request: Request
): Promise<Response> {
  try {
    const answer = await fetch(apiAddress(request), {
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
