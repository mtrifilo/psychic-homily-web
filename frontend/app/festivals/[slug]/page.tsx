import { Suspense, cache } from 'react'
import { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { connection } from 'next/server'
import * as Sentry from '@sentry/nextjs'
import { Loader2 } from 'lucide-react'
import { HydrationBoundary } from '@tanstack/react-query'
import { FestivalDetail } from '@/features/festivals/components'
import type {
  FestivalDetail as FestivalDetailData,
  FestivalsListResponse,
} from '@/features/festivals/types'
import { API_BASE_URL } from '@/lib/api-base'
import { reportServerFetchFailure } from '@/lib/ssr/reportServerFetchFailure'
import { festivalDescription } from '@/lib/seo/entitySnippets'
import { serverReadHeaders } from '@/lib/ssr/serverReadHeaders'
import { queryKeys } from '@/lib/queryClient'
import { prefetchEntity, seedFirstScreen } from '@/lib/query-hydration'

interface FestivalPageProps {
  params: Promise<{ slug: string }>
}

/**
 * Wrapped with `React.cache()` so `generateMetadata` and the page body
 * share ONE backend fetch per request instead of two. The result also
 * seeds the TanStack Query cache via `prefetchEntity` below, eliminating
 * the client-side refetch on first paint.
 */
const getFestival = cache(async (slug: string): Promise<FestivalDetailData | null> => {
  try {
    const res = await fetch(`${API_BASE_URL}/festivals/${encodeURIComponent(slug)}`, {
      headers: serverReadHeaders(),
      next: { revalidate: 3600 },
    })
    if (res.ok) {
      return res.json()
    }
    reportServerFetchFailure({
      response: res,
      service: 'festival-page',
      pathFamily: '/festivals/{slug}',
      notFoundIsAnswer: true,
      context: { slug },
    })
  } catch (error) {
    Sentry.captureException(error, {
      level: 'error',
      tags: { service: 'festival-page' },
      extra: { slug },
    })
  }
  return null
})

/**
 * Every stored year of the series, for the year strip in the header. Read on
 * the server so the strip is in the first paint: arriving later it would push
 * the lineup down. Null on failure, which leaves the read to the client.
 */
async function getSeriesEditions(
  seriesSlug: string
): Promise<FestivalsListResponse | null> {
  try {
    const res = await fetch(
      `${API_BASE_URL}/festivals?series_slug=${encodeURIComponent(seriesSlug)}`,
      { headers: serverReadHeaders(), next: { revalidate: 3600 } }
    )
    if (res.ok) {
      return await res.json()
    }
    reportServerFetchFailure({
      response: res,
      service: 'festival-page',
      pathFamily: '/festivals',
      notFoundIsAnswer: false,
      context: { seriesSlug },
    })
  } catch (error) {
    Sentry.captureException(error, {
      level: 'error',
      tags: { service: 'festival-page' },
      extra: { seriesSlug },
    })
  }
  return null
}

export async function generateMetadata({
  params,
}: FestivalPageProps): Promise<Metadata> {
  const { slug } = await params
  const festival = await getFestival(slug)

  if (festival) {
    const locationSuffix =
      festival.city && festival.state ? ` - ${festival.city}, ${festival.state}` : ''
    const title = `${festival.name}${locationSuffix}`
    const description = festivalDescription({
      name: festival.name,
      startDate: festival.start_date,
      endDate: festival.end_date,
      locationName: festival.location_name,
      city: festival.city,
      state: festival.state,
      status: festival.status,
      artistCount: festival.artist_count,
      venueCount: festival.venue_count,
    })
    return {
      title,
      description,
      alternates: {
        canonical: `https://psychichomily.com/festivals/${slug}`,
      },
      openGraph: {
        title,
        description,
        type: 'website',
        url: `/festivals/${slug}`,
      },
    }
  }

  return {
    title: 'Festival',
    description: 'View festival details',
  }
}

function FestivalLoadingFallback() {
  return (
    <div className="flex min-h-[60vh] items-center justify-center">
      <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
    </div>
  )
}

export default async function FestivalPage({ params }: FestivalPageProps) {
  const { slug } = await params

  if (!slug) {
    notFound()
  }

  const festivalData = await getFestival(slug)

  if (!festivalData) {
    notFound()
  }

  const dehydratedState = await prefetchEntity(
    queryKeys.festivals.detail(slug),
    festivalData,
  )

  // Stamped stale (`seedFirstScreen`): the years paint from the server and the
  // browser re-asks on mount, so a year added since the Data Cache entry was
  // written still appears. A failed read seeds nothing.
  const editions = await getSeriesEditions(festivalData.series_slug)
  const editionsState = await seedFirstScreen(
    editions
      ? [
          {
            queryKey: queryKeys.festivals.list({
              seriesSlug: festivalData.series_slug,
            }),
            data: editions,
          },
        ]
      : []
  )

  // A prerender may not read the time.
  await connection()
  const renderedAt = new Date().toISOString()

  return (
    <HydrationBoundary state={dehydratedState}>
      <HydrationBoundary state={editionsState}>
        <Suspense fallback={<FestivalLoadingFallback />}>
          <FestivalDetail idOrSlug={slug} renderedAt={renderedAt} />
        </Suspense>
      </HydrationBoundary>
    </HydrationBoundary>
  )
}
