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
import { listRootCanonical } from '@/lib/seo/siteMetadata'

/**
 * Closed-window immutability is enforced by the charts API's 24h TTL
 * (PSY-1421). Route-segment `revalidate` is incompatible with
 * `cacheComponents` — do not reintroduce it here.
 *
 * The canonical is this quarter's own path, which is this archive's root, per
 * the pagination indexing policy on `listRootCanonical`.
 */

export async function generateMetadata({
  params,
}: {
  params: Promise<{ module: string; period: string }>
}): Promise<Metadata> {
  const { module, period } = await params
  const window = calendarWindowFromRoute(module, period)
  if (!window) return { title: 'Charts' }
  return {
    title: formatArchiveTitle(window),
    description: formatArchiveSubtitle(window),
    alternates: {
      canonical: listRootCanonical(`/charts/${module}/${period}`),
    },
    openGraph: {
      title: `${formatArchiveTitle(window)} | Psychic Homily`,
      description: formatArchiveSubtitle(window),
      url: `/charts/${module}/${period}`,
      type: 'website',
    },
  }
}

interface ChartQuarterArchiveRouteProps {
  params: Promise<{ module: string; period: string }>
}

/**
 * The page stays synchronous and its body streams under a boundary of its own,
 * so a client navigation shows the spinner at once; Next 16.5's dev navigation
 * check reports any await above that boundary. The body awaits everything
 * itself and returns no async server component, so its content streams as one
 * segment. `app/page-loading-fallback-routes.test.tsx` pins the shape.
 */
export default function ChartQuarterArchiveRoute({
  params,
}: ChartQuarterArchiveRouteProps) {
  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <ChartQuarterArchiveBody params={params} />
    </Suspense>
  )
}

async function ChartQuarterArchiveBody({
  params,
}: ChartQuarterArchiveRouteProps) {
  const { module, period } = await params
  const window = calendarWindowFromRoute(module, period)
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
