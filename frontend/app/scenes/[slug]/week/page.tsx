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
 * The page awaits nothing; its body streams under a boundary of its own, so a
 * client navigation shows the spinner at once. Invariant: the body does all of
 * its awaiting before it returns.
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
  // notFound() must be called HERE, in the page component. Calling it from a
  // helper module rendered the not-found body but left the status at HTTP 200.
  const data = await getSceneWeek(slug)
  if (!data) notFound()
  return <SceneWeekContent data={data} isRollingRoute />
}
