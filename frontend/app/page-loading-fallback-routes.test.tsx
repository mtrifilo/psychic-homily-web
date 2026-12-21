import { describe, it, expect } from 'vitest'
import { Suspense, isValidElement, type ReactElement } from 'react'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'
import SceneTonightPage from './scenes/[slug]/tonight/page'
import SceneCurrentWeekPage from './scenes/[slug]/week/page'
import SceneThisWeekendPage from './scenes/[slug]/this-weekend/page'
import SceneNext4WeeksPage from './scenes/[slug]/next-4-weeks/page'
import ScenePeriodPage from './scenes/[slug]/[period]/page'
import StationPage from './radio/[station-slug]/page'
import RadioShowPage from './radio/[station-slug]/[show-slug]/page'
import EpisodeDatePage from './radio/[station-slug]/[show-slug]/[date]/page'
import SubStationPage from './radio/[station-slug]/channel/[sub-slug]/page'
import ChartModuleOrArchiveRoute from './charts/[module]/page'
import ChartQuarterArchiveRoute from './charts/[module]/[period]/page'
import GraphThisWeekPage from './graph/this-week/page'
import RequestPage from './requests/[id]/page'

/**
 * The routes with no loading state of their own. Each must await nothing and
 * return one boundary, with the shared page spinner as its fallback, around one
 * body component: anything else and a client navigation into it either waits
 * on the old page or (from Next 16.5) trips the dev navigation check.
 *
 * Every params promise here never settles, so a page that awaited it would
 * never return; the assertion below is on the synchronous return value. That the
 * body nests no async server component is NOT asserted, here or for most of
 * these routes elsewhere: each body's children are client or synchronous
 * components today, and that holds by review.
 */
const pending = new Promise<never>(() => {})

const ROUTES: Array<[string, () => unknown]> = [
  ['/scenes/[slug]/tonight', () => SceneTonightPage({ params: pending })],
  ['/scenes/[slug]/week', () => SceneCurrentWeekPage({ params: pending })],
  ['/scenes/[slug]/this-weekend', () => SceneThisWeekendPage({ params: pending })],
  ['/scenes/[slug]/next-4-weeks', () => SceneNext4WeeksPage({ params: pending })],
  ['/scenes/[slug]/[period]', () => ScenePeriodPage({ params: pending })],
  ['/radio/[station-slug]', () => StationPage({ params: pending })],
  ['/radio/[station-slug]/[show-slug]', () => RadioShowPage({ params: pending })],
  ['/radio/[station-slug]/[show-slug]/[date]', () => EpisodeDatePage({ params: pending })],
  ['/radio/[station-slug]/channel/[sub-slug]', () => SubStationPage({ params: pending })],
  ['/charts/[module]', () => ChartModuleOrArchiveRoute({ params: pending })],
  ['/charts/[module]/[period]', () => ChartQuarterArchiveRoute({ params: pending })],
  ['/graph/this-week', () => GraphThisWeekPage()],
  ['/requests/[id]', () => RequestPage({ params: pending })],
]

describe('routes without a loader of their own', () => {
  it.each(ROUTES)('%s streams its body under the page spinner', (_route, render) => {
    const route = render() as ReactElement

    expect(route.type).toBe(Suspense)
    const { fallback, children } = route.props as {
      fallback: ReactElement
      children: unknown
    }
    expect(fallback.type).toBe(PageLoadingFallback)
    expect(isValidElement(children)).toBe(true)
    expect(typeof (children as ReactElement).type).toBe('function')
  })
})
