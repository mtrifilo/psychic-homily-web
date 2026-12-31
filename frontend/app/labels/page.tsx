import { Suspense } from 'react'
import { HydrationBoundary } from '@tanstack/react-query'
import { LabelList } from '@/features/labels/components/LabelList'
import {
  LABEL_LIST_FIRST_SCREEN_DEFEATING_PARAMS,
  LABEL_LIST_FIRST_SCREEN_KEY,
  LABEL_LIST_FIRST_SCREEN_URL,
} from '@/features/labels/listFirstScreen'
import { LoadingSpinner } from '@/components/shared'
import { CachedListFallback } from '@/components/shared/CachedListFallback'
import {
  dehydrateListFirstScreen,
  type FirstScreenRead,
} from '@/lib/ssr/firstScreenSeed'
import { listRootCanonical } from '@/lib/seo/siteMetadata'
import type { RouteSearchParams } from '@/lib/ssr/firstScreenParams'

export const metadata = {
  title: 'Labels',
  description: 'Browse record labels and their rosters and catalogs.',
  // Every `?page=` is a slice of one list: see `listRootCanonical`.
  alternates: { canonical: listRootCanonical('/labels') },
  openGraph: {
    title: 'Labels | Psychic Homily',
    description: 'Browse record labels and their rosters and catalogs.',
    url: '/labels',
    type: 'website',
  },
}

/** The reads that seed a bare `/labels`. */
const FIRST_SCREEN_READS: readonly FirstScreenRead[] = [
  {
    url: LABEL_LIST_FIRST_SCREEN_URL,
    queryKey: LABEL_LIST_FIRST_SCREEN_KEY,
    collection: 'labels',
    service: 'labels-first-screen',
  },
]

/** The keys those reads seed: what the page's fallback gates on. */
const FIRST_SCREEN_KEYS = FIRST_SCREEN_READS.map(read => read.queryKey)

/**
 * `LabelList` under a boundary seeded with the first page of labels on a bare
 * `/labels`, so the rows and the page links are in the server HTML.
 *
 * Only the rows are seeded because only the rows gate the first paint; the tag
 * facet fills in after hydration.
 *
 * The element is a `HydrationBoundary` on every path, seeded or not: a
 * different element type here would remount the list on the first navigation
 * off the seeded URL. A failed read seeds nothing, and the list fetches for
 * itself and owns the loading and error states.
 */
export async function HydratedLabelList({
  searchParams,
}: {
  searchParams: Promise<RouteSearchParams>
}) {
  const dehydratedState = await dehydrateListFirstScreen(
    await searchParams,
    LABEL_LIST_FIRST_SCREEN_DEFEATING_PARAMS,
    FIRST_SCREEN_READS,
  )

  return (
    <HydrationBoundary state={dehydratedState}>
      <LabelList />
    </HydrationBoundary>
  )
}

export default function LabelsPage({
  searchParams,
}: {
  searchParams: Promise<RouteSearchParams>
}) {
  return (
    <div className="flex min-h-screen items-start justify-center">
      <main className="w-full max-w-6xl px-4 py-8 md:px-8">
        <h1 className="text-3xl font-bold text-center mb-8">Labels</h1>
        <Suspense
          fallback={
            <CachedListFallback
              seededKeys={FIRST_SCREEN_KEYS}
              defeatingParams={LABEL_LIST_FIRST_SCREEN_DEFEATING_PARAMS}
              loader={
                <div className="flex justify-center items-center py-12">
                  <LoadingSpinner />
                </div>
              }
            >
              <LabelList />
            </CachedListFallback>
          }
        >
          <HydratedLabelList searchParams={searchParams} />
        </Suspense>
      </main>
    </div>
  )
}
