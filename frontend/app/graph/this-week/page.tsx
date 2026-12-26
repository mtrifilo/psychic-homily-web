import { Suspense } from 'react'
import type { Metadata } from 'next'
import { connection } from 'next/server'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'

import { buildGraphWeekMetadata, getGraphWeek } from '@/features/graph/graphWeekPage'
import {
  GraphWeekContent,
  GraphWeekUnbuilt,
} from '@/features/graph/components/GraphWeekView'

export async function generateMetadata(): Promise<Metadata> {
  return buildGraphWeekMetadata()
}

/**
 * `/graph/this-week` — the share URL for the weekly growth card.
 *
 * IT ANSWERS 200 EVEN WITH NO SNAPSHOT, and that is a decision reached by
 * measurement rather than the family's usual reflex.
 *
 * The reflex is `notFound()`, which the scene-week pages also call. It cannot
 * set a status here. Under `cacheComponents` the shell flushes with HTTP 200
 * before the dynamic body resolves, after which `notFound()` still renders the
 * not-found body but can no longer set the status. Measured against a
 * production build with the backend answering 503: this route gave 200 with a
 * 404 body. The scene pages' real 404s come from `proxy.ts`, which answers
 * before the render; nothing does that for this URL. `await connection()`
 * makes the body dynamic but does not move the status.
 *
 * So the choice was between a 404 body under a 200 status, which is the worst
 * of both, and telling the truth. The truth is an EMPTY STATE: unlike a bad
 * scene slug, this URL is permanent and always meaningful — only the data is
 * temporarily absent, and it arrives with the next nightly build. The card
 * already answers this state with the family's branded fallback, so the page
 * and the image now tell one story. `generateMetadata` holds the line that
 * actually matters for a thin page: `noindex, nofollow`, and no `og:image`.
 */
export default function GraphThisWeekPage() {
  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <GraphThisWeekPageBody />
    </Suspense>
  )
}

/**
 * The page stays synchronous and its body streams under a boundary of its own,
 * so a client navigation shows the spinner at once; Next 16.5's dev navigation
 * check reports any await above that boundary. The body awaits everything
 * itself and returns no async server component, so its content streams as one
 * segment. `app/page-loading-fallback-routes.test.tsx` pins the shape.
 */
async function GraphThisWeekPageBody() {
  // Keeps the BODY out of the prerender, so what a visitor gets is never a
  // snapshot of whatever the build machine could reach. A route's render mode
  // is otherwise conditional on whether its build-time fetch succeeded, which
  // for an endpoint that 503s until a nightly job has run is not something to
  // leave to whichever build happens to run.
  await connection()

  const view = await getGraphWeek()
  if (!view) return <GraphWeekUnbuilt />
  return <GraphWeekContent view={view} />
}
