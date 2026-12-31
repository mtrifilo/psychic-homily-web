import { Suspense } from 'react'
import { HydrationBoundary } from '@tanstack/react-query'
import { FestivalList } from '@/features/festivals/components'
import {
  FESTIVAL_LIST_FIRST_SCREEN_DEFEATING_PARAMS,
  FESTIVAL_LIST_FIRST_SCREEN_KEY,
  FESTIVAL_LIST_FIRST_SCREEN_URL,
} from '@/features/festivals/listFirstScreen'
import { LoadingSpinner } from '@/components/shared'
import { CachedListFallback } from '@/components/shared/CachedListFallback'
import {
  dehydrateListFirstScreen,
  type FirstScreenRead,
} from '@/lib/ssr/firstScreenSeed'
import { listRootCanonical } from '@/lib/seo/siteMetadata'
import type { RouteSearchParams } from '@/lib/ssr/firstScreenParams'

export const metadata = {
  title: 'Festivals',
  description: 'Browse music festivals, lineups, and schedules.',
  // Every `?page=` is a slice of one list: see `listRootCanonical`.
  alternates: { canonical: listRootCanonical('/festivals') },
  openGraph: {
    title: 'Festivals | Psychic Homily',
    description: 'Browse music festivals, lineups, and schedules.',
    url: '/festivals',
    type: 'website',
  },
}

/** The reads that seed a bare `/festivals`. */
const FIRST_SCREEN_READS: readonly FirstScreenRead[] = [
  {
    url: FESTIVAL_LIST_FIRST_SCREEN_URL,
    queryKey: FESTIVAL_LIST_FIRST_SCREEN_KEY,
    collection: 'festivals',
    service: 'festivals-first-screen',
  },
]

/** The keys those reads seed: what the page's fallback gates on. */
const FIRST_SCREEN_KEYS = FIRST_SCREEN_READS.map(read => read.queryKey)

/**
 * `FestivalList` under a boundary seeded with the first page of festivals on a
 * bare `/festivals`, so the rows and the page links are in the server HTML.
 *
 * Only the rows are seeded because only the rows gate the first paint; the tag
 * facet fills in after hydration.
 *
 * The element is a `HydrationBoundary` on every path, seeded or not: a
 * different element type here would remount the list on the first navigation
 * off the seeded URL. A failed read seeds nothing, and the list fetches for
 * itself and owns the loading and error states.
 */
export async function HydratedFestivalList({
  searchParams,
}: {
  searchParams: Promise<RouteSearchParams>
}) {
  const dehydratedState = await dehydrateListFirstScreen(
    await searchParams,
    FESTIVAL_LIST_FIRST_SCREEN_DEFEATING_PARAMS,
    FIRST_SCREEN_READS,
  )

  return (
    <HydrationBoundary state={dehydratedState}>
      <FestivalList />
    </HydrationBoundary>
  )
}

export default function FestivalsPage({
  searchParams,
}: {
  searchParams: Promise<RouteSearchParams>
}) {
  return (
    <div className="flex min-h-screen items-start justify-center">
      <main className="w-full max-w-6xl px-4 py-8 md:px-8">
        <h1 className="text-3xl font-bold text-center mb-8">Festivals</h1>
        <Suspense
          fallback={
            <CachedListFallback
              seededKeys={FIRST_SCREEN_KEYS}
              defeatingParams={FESTIVAL_LIST_FIRST_SCREEN_DEFEATING_PARAMS}
              loader={
                <div className="flex justify-center items-center py-12">
                  <LoadingSpinner />
                </div>
              }
            >
              <FestivalList />
            </CachedListFallback>
          }
        >
          <HydratedFestivalList searchParams={searchParams} />
        </Suspense>
      </main>
    </div>
  )
}
