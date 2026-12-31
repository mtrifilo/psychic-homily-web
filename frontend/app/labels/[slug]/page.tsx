import { Suspense, cache } from 'react'
import { Metadata } from 'next'
import { notFound } from 'next/navigation'
import * as Sentry from '@sentry/nextjs'
import { Loader2 } from 'lucide-react'
import { HydrationBoundary } from '@tanstack/react-query'
import { LabelDetail } from '@/features/labels/components'
import { labelEndpoints } from '@/features/labels/api'
import { withoutPassedNextShows, withoutPassedUpcoming } from '@/features/labels/withoutPassedLabelShows'
import {
  LABEL_ROSTER_NAMES,
  LABEL_SUMMARY_ROWS,
  LABEL_UPCOMING_NEAR_LIMIT,
  NO_NEAR_CITIES,
} from '@/features/labels/labelPage'
import type {
  LabelCatalogPage,
  LabelDetail as LabelDetailData,
  LabelProfile,
  LabelRosterPage,
  LabelTouring,
} from '@/features/labels/types'
import { API_BASE_URL } from '@/lib/api-base'
import { fetchListPayload } from '@/lib/ssr/fetchListPayload'
import { reportServerFetchFailure } from '@/lib/ssr/reportServerFetchFailure'
import { serverReadHeaders } from '@/lib/ssr/serverReadHeaders'
import { queryKeys } from '@/lib/queryClient'
import { prefetchEntity, seedFirstScreen, type QuerySeed } from '@/lib/query-hydration'
import { labelDescription } from '@/lib/seo/entitySnippets'
import { unpadNumericId } from '@/lib/utils/unpadNumericId'

/**
 * How long the page's HTML may wait for the label profile. Shorter than the
 * other first-screen reads because everything it feeds is optional and the
 * browser asks for it on mount anyway: a slow profile must not hold back the
 * shows, the roster and the catalog.
 */
const PROFILE_SEED_TIMEOUT_MS = 1_000

interface LabelPageProps {
  params: Promise<{ slug: string }>
}

/**
 * Wrapped with `React.cache()` so `generateMetadata` and the page body
 * share ONE backend fetch per request instead of two. The result also
 * seeds the TanStack Query cache via `prefetchEntity` below, eliminating
 * the client-side refetch on first paint.
 */
const getLabel = cache(async (slug: string): Promise<LabelDetailData | null> => {
  try {
    const res = await fetch(`${API_BASE_URL}/labels/${encodeURIComponent(slug)}`, {
      headers: serverReadHeaders(),
      next: { revalidate: 3600 },
    })
    if (res.ok) {
      return res.json()
    }
    reportServerFetchFailure({
      response: res,
      service: 'label-page',
      pathFamily: '/labels/{slug}',
      notFoundIsAnswer: true,
      context: { slug },
    })
  } catch (error) {
    Sentry.captureException(error, {
      level: 'error',
      tags: { service: 'label-page' },
      extra: { slug },
    })
  }
  return null
})

export async function generateMetadata({
  params,
}: LabelPageProps): Promise<Metadata> {
  const { slug } = await params
  const label = await getLabel(slug)

  if (label) {
    const locationSuffix =
      label.city && label.state ? ` - ${label.city}, ${label.state}` : ''
    const title = `${label.name}${locationSuffix}`
    const description = labelDescription({
      name: label.name,
      city: label.city,
      state: label.state,
      foundedYear: label.founded_year,
      artistCount: label.artist_count,
      releaseCount: label.release_count,
    })
    return {
      title,
      description,
      alternates: {
        canonical: `https://psychichomily.com/labels/${slug}`,
      },
      openGraph: {
        title,
        description,
        type: 'website',
        url: `/labels/${slug}`,
      },
    }
  }

  return {
    title: 'Label',
    description: 'View label details',
  }
}

function LabelLoadingFallback() {
  return (
    <div className="flex min-h-[60vh] items-center justify-center">
      <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
    </div>
  )
}

export default async function LabelPage({ params }: LabelPageProps) {
  const { slug } = await params

  if (!slug) {
    notFound()
  }

  // Every read takes the slug from `params`, so none waits on another. The
  // lists are thrown away for a label that turns out not to exist, which the
  // proxy's existence check already filters before this route renders.
  //
  // The list reads ask the URLs the page's summary hooks ask: the first
  // roster names, the newest ten releases, and Upcoming with no near city
  // (the visitor's city is a browser-side answer; the section shows these rows
  // until it arrives). The profile's facts and label mates are optional: without
  // it the page renders whole, minus those lines. The slug is encoded because route params arrive
  // decoded, and a bare `/`, `?` or `#` would re-point a server-side fetch at
  // another backend path; a padded numeric id is unpadded so every padding
  // shares one Data Cache entry. Null on a failed read; a 404 says the label no
  // longer exists, which is an answer rather than a defect.
  const listSlug = encodeURIComponent(unpadNumericId(slug))
  const [labelData, roster, catalog, upcoming, profile] = await Promise.all([
    getLabel(slug),
    fetchListPayload<LabelRosterPage>({
      url: labelEndpoints.ROSTER_PAGE(listSlug, LABEL_ROSTER_NAMES),
      collection: 'artists',
      service: 'label-page-roster',
      pathFamily: '/labels/{slug}/artists',
      notFoundIsAnswer: true,
    }),
    fetchListPayload<LabelCatalogPage>({
      url: labelEndpoints.CATALOG_PAGE(listSlug, LABEL_SUMMARY_ROWS),
      collection: 'releases',
      service: 'label-page-catalog',
      pathFamily: '/labels/{slug}/releases',
      notFoundIsAnswer: true,
    }),
    fetchListPayload<LabelTouring>({
      url: labelEndpoints.TOURING(listSlug, {
        cities: NO_NEAR_CITIES,
        nearLimit: LABEL_UPCOMING_NEAR_LIMIT,
        limit: LABEL_SUMMARY_ROWS,
      }),
      collection: 'everywhere',
      service: 'label-page-touring',
      pathFamily: '/labels/{slug}/touring-artists',
      notFoundIsAnswer: true,
    }),
    fetchListPayload<LabelProfile>({
      url: labelEndpoints.PROFILE(listSlug),
      collection: 'label_mates',
      service: 'label-page-profile',
      timeoutMs: PROFILE_SEED_TIMEOUT_MS,
      pathFamily: '/labels/{slug}/profile',
      notFoundIsAnswer: true,
    }),
  ])

  if (!labelData) {
    notFound()
  }

  const dehydratedState = await prefetchEntity(
    queryKeys.labels.detail(slug),
    labelData,
  )

  // Keyed on the route slug, which is what `LabelDetail` hands the hooks.
  // Stamped stale (`seedFirstScreen`), unlike the detail above: the rows paint
  // from the server and the browser then re-asks the live endpoints on mount,
  // so a Data Cache entry older than a roster or catalog change is corrected
  // after paint, and a stale stamp never overwrites a fresher entry the client
  // already holds. A failed read seeds nothing, which leaves that section to
  // its own client fetch behind its loader; the profile has no loader, so its
  // lines are absent until that fetch answers. The Data Cache serves a stale entry
  // however old it is, so shows that have passed since the read are dropped.
  const listSeeds: QuerySeed[] = []
  const currentUpcoming = upcoming && withoutPassedUpcoming(upcoming)
  if (currentUpcoming) {
    listSeeds.push({ queryKey: queryKeys.labels.upcomingSummary(slug, NO_NEAR_CITIES), data: currentUpcoming })
  }
  if (roster) listSeeds.push({ queryKey: queryKeys.labels.rosterSummary(slug), data: withoutPassedNextShows(roster) })
  if (catalog) listSeeds.push({ queryKey: queryKeys.labels.catalogSummary(slug), data: catalog })
  if (profile) listSeeds.push({ queryKey: queryKeys.labels.profile(slug), data: profile })
  const listsState = await seedFirstScreen(listSeeds)

  return (
    <HydrationBoundary state={dehydratedState}>
      <HydrationBoundary state={listsState}>
        <Suspense fallback={<LabelLoadingFallback />}>
          <LabelDetail idOrSlug={slug} />
        </Suspense>
      </HydrationBoundary>
    </HydrationBoundary>
  )
}
