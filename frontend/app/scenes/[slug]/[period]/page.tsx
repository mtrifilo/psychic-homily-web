import { Suspense } from 'react'
import type { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'
import {
  buildSceneWeekMetadata,
  getSceneWeek,
  SceneWeekContent,
} from '@/features/scenes/sceneWeekPage'
import {
  buildSceneDayMetadata,
  getSceneDay,
  SceneDayContent,
} from '@/features/scenes/sceneDayPage'
import { looksLikeISOWeek } from '@/features/scenes/sceneWeek'
import { looksLikeCalendarDate } from '@/features/scenes/sceneDay'

interface PageProps {
  params: Promise<{ slug: string; period: string }>
}

/**
 * `/scenes/{slug}/{period}` — one stretch of a scene's calendar, addressed by
 * the key that names it: an ISO week (`2026-W31`) or a single calendar date
 * (`2026-07-31`). Both are stable permalinks and each is its own canonical; the
 * rolling siblings `/week` and `/tonight` are their own canonicals too. Why the
 * day key is not announced in any sitemap: see the note on SITEMAP_FAMILIES in
 * app/sitemap-shards.ts.
 *
 * The two share ONE dynamic segment because Next allows only one per level, not
 * because they are one page: a `[iso-week]` route alongside a `[date]` route is
 * a build error. The shape checks below are what separate them, and they cannot
 * both match — a week key carries a `W` where a date carries a month.
 *
 * This segment is dynamic, so it also catches any unmatched child path under a
 * scene. The shape checks reject obvious junk locally; anything week- or
 * date-shaped goes to the backend, which owns the calendar maths and the
 * scene's timezone and is the only thing that can say whether `2025-W53` or
 * `2026-02-30` exists (neither does).
 */
export async function generateMetadata({ params }: PageProps): Promise<Metadata> {
  const { slug, period } = await params
  if (looksLikeISOWeek(period)) return buildSceneWeekMetadata(slug, period)
  if (looksLikeCalendarDate(period)) return buildSceneDayMetadata(slug, period)
  return { title: 'Not found', robots: { index: false, follow: false } }
}

/**
 * The page stays synchronous and its body streams under a boundary of its own,
 * so a client navigation shows the spinner at once; Next 16.5's dev navigation
 * check reports any await above that boundary. The body awaits everything
 * itself and returns no async server component, so its content streams as one
 * segment. `app/page-loading-fallback-routes.test.tsx` pins the shape.
 */
export default function ScenePeriodPage({ params }: PageProps) {
  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <ScenePeriodPageBody params={params} />
    </Suspense>
  )
}

async function ScenePeriodPageBody({ params }: PageProps) {
  const { slug, period } = await params

  // This notFound() renders the not-found body after the shell has streamed,
  // so it cannot set the status: the real 404 comes from the scenes branch of
  // `proxy.ts`, before the render. This is what a reader sees when that check
  // fails open.
  if (looksLikeISOWeek(period)) {
    const week = await getSceneWeek(slug, period)
    if (!week) notFound()
    // Dated permalinks, both of them: everything that speaks about now keys
    // off this rather than off the payload's own is-current flags.
    return <SceneWeekContent data={week} isRollingRoute={false} />
  }

  if (looksLikeCalendarDate(period)) {
    const day = await getSceneDay(slug, period)
    if (!day) notFound()
    return <SceneDayContent data={day} isRollingRoute={false} />
  }

  notFound()
}
