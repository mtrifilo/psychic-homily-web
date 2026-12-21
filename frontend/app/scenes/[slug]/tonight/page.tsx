import { Suspense } from 'react'
import type { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'
import {
  buildSceneDayMetadata,
  getSceneDay,
  SceneDayContent,
} from '@/features/scenes/sceneDayPage'

interface PageProps {
  params: Promise<{ slug: string }>
}

/**
 * `/scenes/{slug}/tonight` — the scene's current night.
 *
 * The URL people type, and its own canonical (see buildSceneDayMetadata): it is
 * the page that answers "live shows in {city} tonight" every night, so it is
 * the URL that query should rank, and the sitemap announces it with a daily
 * lastmod.
 *
 * "Tonight" is resolved by the BACKEND, in the scene's own timezone and against
 * its 6am night boundary — at 01:00 the answer is still the previous date, so
 * a reader at a show can find the show they are standing at. Nothing about that
 * answer may be computed here: the viewer's clock is the one clock that is
 * never the right one.
 *
 * Next resolves static segments before dynamic siblings, so this route wins
 * over `[period]` for the literal path `/scenes/{slug}/tonight`.
 */
export async function generateMetadata({ params }: PageProps): Promise<Metadata> {
  const { slug } = await params
  return buildSceneDayMetadata(slug)
}

/**
 * The page awaits nothing; its body streams under a boundary of its own, so a
 * client navigation shows the spinner at once. Invariant: the body does all of
 * its awaiting before it returns.
 */
export default function SceneTonightPage({ params }: PageProps) {
  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <SceneTonightPageBody params={params} />
    </Suspense>
  )
}

async function SceneTonightPageBody({ params }: PageProps) {
  const { slug } = await params
  // This notFound() renders the not-found body after the shell has streamed,
  // so it cannot set the status: the real 404 comes from the scenes branch of
  // `proxy.ts`, before the render. This is what a reader sees when that check
  // fails open.
  //
  // `undefined` passed EXPLICITLY: React.cache keys on `arguments.length`, so
  // a one-argument call here and the two-argument one inside generateMetadata
  // land on different cache entries and the request pays for two fetches.
  const data = await getSceneDay(slug, undefined)
  if (!data) notFound()
  return <SceneDayContent data={data} isRollingRoute />
}
