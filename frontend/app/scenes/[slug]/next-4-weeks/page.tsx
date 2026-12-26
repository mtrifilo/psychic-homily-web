import { Suspense } from 'react'
import type { Metadata } from 'next'
import { connection } from 'next/server'
import { notFound } from 'next/navigation'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'
import {
  SceneWindowContent,
  buildSceneWindowMetadata,
  getRequestNow,
  getSceneWindow,
} from '@/features/scenes/sceneWindowPage'

interface PageProps {
  params: Promise<{ slug: string }>
}

/**
 * `/scenes/{slug}/next-4-weeks` — the 28 nights ahead, in the scene's own
 * timezone.
 *
 * ROLLING from tonight, not anchored to the week's Monday. Four Monday-anchored
 * weeks would spend up to six of their days on nights that have already
 * happened, and a window whose label names a forward stretch of time while
 * listing a backward one is wrong in the way that looks authoritative.
 *
 * Composed from consecutive week payloads rather than `GET /scenes/{slug}/shows`
 * — that endpoint bounds at `event_date >= now()` as a UTC instant and a
 * date-only show is stored at UTC midnight, so tonight's date-only shows have
 * already dropped out of it (verified live, PSY-1849). Fixing that bound is its
 * own backend ticket; this page must not be built on it in the meantime.
 *
 * `await connection()` is load-bearing: the window is bounded against the
 * scene-local clock, and under `cacheComponents` reading a clock is only legal
 * at request time.
 */
export async function generateMetadata({ params }: PageProps): Promise<Metadata> {
  await connection()
  const { slug } = await params
  return buildSceneWindowMetadata(slug, 'next-4-weeks', getRequestNow())
}

/**
 * The page stays synchronous and its body streams under a boundary of its own,
 * so a client navigation shows the spinner at once; Next 16.5's dev navigation
 * check reports any await above that boundary. The body awaits everything
 * itself and returns no async server component, so its content streams as one
 * segment. `app/page-loading-fallback-routes.test.tsx` pins the shape.
 */
export default function SceneNext4WeeksPage({ params }: PageProps) {
  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <SceneNext4WeeksPageBody params={params} />
    </Suspense>
  )
}

async function SceneNext4WeeksPageBody({ params }: PageProps) {
  await connection()
  const { slug } = await params
  // This notFound() renders the not-found body after the shell has streamed,
  // so it cannot set the status: the real 404 comes from the scenes branch of
  // `proxy.ts`, before the render. This is what a reader sees when that check
  // fails open.
  const data = await getSceneWindow(slug, 'next-4-weeks', getRequestNow())
  if (!data) notFound()
  return <SceneWindowContent data={data} />
}
