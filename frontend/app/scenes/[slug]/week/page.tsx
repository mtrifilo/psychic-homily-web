import { Suspense } from 'react'
import type { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'
import {
  buildSceneWeekMetadata,
  getSceneWeek,
  SceneWeekContent,
} from '@/features/scenes/sceneWeekPage'

interface PageProps {
  params: Promise<{ slug: string }>
}

/**
 * `/scenes/{slug}/week` — the scene's CURRENT week.
 *
 * This is the rolling URL: the one that gets posted, always fresh, and its own
 * canonical (see buildSceneWeekMetadata). It is the page that answers "live
 * shows in {city} this week" every week, so it is the URL that query should
 * rank, and the sitemap announces it with a daily lastmod. The archived
 * `{iso-week}` permalink stays the share target and the card.
 *
 * Next.js resolves static segments before dynamic siblings, so this route wins
 * over `[period]` for the literal path `/scenes/{slug}/week`.
 */
export async function generateMetadata({ params }: PageProps): Promise<Metadata> {
  const { slug } = await params
  return buildSceneWeekMetadata(slug)
}

/**
 * The page stays synchronous and its body streams under a boundary of its own,
 * so a client navigation shows the spinner at once; Next 16.5's dev navigation
 * check reports any await above that boundary. The body awaits everything
 * itself and returns no async server component, so its content streams as one
 * segment. `app/page-loading-fallback-routes.test.tsx` pins the shape.
 */
export default function SceneCurrentWeekPage({ params }: PageProps) {
  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <SceneCurrentWeekPageBody params={params} />
    </Suspense>
  )
}

async function SceneCurrentWeekPageBody({ params }: PageProps) {
  const { slug } = await params
  // This notFound() renders the not-found body after the shell has streamed,
  // so it cannot set the status: the real 404 comes from the scenes branch of
  // `proxy.ts`, before the render. This is what a reader sees when that check
  // fails open.
  const data = await getSceneWeek(slug)
  if (!data) notFound()
  return <SceneWeekContent data={data} isRollingRoute />
}
