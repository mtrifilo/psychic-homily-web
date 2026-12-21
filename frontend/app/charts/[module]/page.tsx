import { Suspense } from 'react'
import type { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { LoadingSpinner } from '@/components/shared'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'
import { ChartsPage } from '@/features/charts'
import {
  calendarWindowFromRoute,
  formatArchiveSubtitle,
  formatArchiveTitle,
} from '@/features/charts/calendarWindows'
import { isChartModuleSlug } from '@/features/charts/moduleConfig'
import { ChartDrilldownPage } from '@/features/charts/components/ChartDrilldownPage'
import { listRootCanonical } from '@/lib/seo/siteMetadata'

/**
 * Aggressive closed-window caching lives on the charts API (24h TTL for
 * ended calendar periods — PSY-1421). Route-segment `revalidate` is
 * incompatible with `cacheComponents` (Next 16); the Broadsheet client
 * still pins via `pinnedWindow` and hits that API cache.
 */

/**
 * Both branches canonicalize to their own path, which is the list root, per the
 * pagination indexing policy on `listRootCanonical`. The drilldown branch had
 * no canonical at all before PSY-1767, so its `?page=`, `?window=` and
 * `?scene=` variants were each offered to crawlers as a document in their own
 * right. The drilldown is one chart; the query string picks the slice.
 *
 * `module` reaches a canonical only after `isChartModuleSlug` or
 * `calendarWindowFromRoute` has vouched for it, so no unvalidated path segment
 * is ever reflected into one. That ordering is load bearing, and it is why the
 * unrecognized-segment case returns before it can build a URL.
 */
export async function generateMetadata({
  params,
}: {
  params: Promise<{ module: string }>
}): Promise<Metadata> {
  const { module } = await params
  if (isChartModuleSlug(module)) {
    return {
      title: 'Charts',
      alternates: {
        canonical: listRootCanonical(`/charts/${module}`),
      },
    }
  }
  const window = calendarWindowFromRoute(module)
  if (!window) return { title: 'Charts' }
  return {
    title: formatArchiveTitle(window),
    description: formatArchiveSubtitle(window),
    alternates: {
      canonical: listRootCanonical(`/charts/${module}`),
    },
    openGraph: {
      title: `${formatArchiveTitle(window)} | Psychic Homily`,
      description: formatArchiveSubtitle(window),
      url: `/charts/${module}`,
      type: 'website',
    },
  }
}

interface ChartModuleOrArchiveRouteProps {
  params: Promise<{ module: string }>
}

/**
 * The page stays synchronous and its body streams under a boundary of its own,
 * so a client navigation shows the spinner at once; Next 16.5's dev navigation
 * check reports any await above that boundary. The body awaits everything
 * itself and returns no async server component, so its content streams as one
 * segment. `app/page-loading-fallback-routes.test.tsx` pins the shape.
 */
export default function ChartModuleOrArchiveRoute({
  params,
}: ChartModuleOrArchiveRouteProps) {
  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <ChartModuleOrArchiveBody params={params} />
    </Suspense>
  )
}

async function ChartModuleOrArchiveBody({
  params,
}: ChartModuleOrArchiveRouteProps) {
  const { module } = await params

  if (isChartModuleSlug(module)) {
    return (
      <div className="flex min-h-screen items-start justify-center">
        <main className="w-full max-w-6xl px-4 py-8 md:px-8">
          <Suspense
            fallback={
              <div className="flex items-center justify-center py-12">
                <LoadingSpinner />
              </div>
            }
          >
            <ChartDrilldownPage module={module} />
          </Suspense>
        </main>
      </div>
    )
  }

  const window = calendarWindowFromRoute(module)
  if (!window) notFound()

  return (
    <div className="flex min-h-screen items-start justify-center">
      <main className="w-full max-w-6xl px-4 py-8 md:px-8">
        <Suspense
          fallback={
            <div className="flex justify-center items-center py-12">
              <LoadingSpinner />
            </div>
          }
        >
          <ChartsPage pinnedWindow={window} />
        </Suspense>
      </main>
    </div>
  )
}
