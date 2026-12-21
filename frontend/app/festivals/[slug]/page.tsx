import { Suspense, cache } from 'react'
import { Metadata } from 'next'
import { notFound } from 'next/navigation'
import * as Sentry from '@sentry/nextjs'
import { Loader2 } from 'lucide-react'
import { HydrationBoundary } from '@tanstack/react-query'
import { FestivalDetail } from '@/features/festivals/components'
import type { FestivalDetail as FestivalDetailData } from '@/features/festivals/types'
import { API_BASE_URL } from '@/lib/api-base'
import { reportServerFetchFailure } from '@/lib/ssr/reportServerFetchFailure'
import { festivalDescription } from '@/lib/seo/entitySnippets'
import { serverReadHeaders } from '@/lib/ssr/serverReadHeaders'
import { queryKeys } from '@/lib/queryClient'
import { prefetchEntity } from '@/lib/query-hydration'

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

/**
 * Everything the page renders depends on `params`, so the whole body streams
 * under one boundary, which a client navigation can show at once.
 */
export default function FestivalPage({ params }: FestivalPageProps) {
  return (
    <Suspense fallback={<FestivalLoadingFallback />}>
      <FestivalPageBody params={params} />
    </Suspense>
  )
}

async function FestivalPageBody({ params }: FestivalPageProps) {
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

  return (
    <HydrationBoundary state={dehydratedState}>
      <Suspense fallback={<FestivalLoadingFallback />}>
        <FestivalDetail idOrSlug={slug} />
      </Suspense>
    </HydrationBoundary>
  )
}
