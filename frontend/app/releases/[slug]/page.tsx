import { Suspense } from 'react'
import { Metadata } from 'next'
import dynamic from 'next/dynamic'
import { cacheLife, cacheTag } from 'next/cache'
import { notFound, permanentRedirect } from 'next/navigation'
import * as Sentry from '@sentry/nextjs'
import { Loader2 } from 'lucide-react'
import { HydrationBoundary, type DehydratedState } from '@tanstack/react-query'
import type { ReleaseDetail as ReleaseDetailData } from '@/features/releases/types'
import {
  creditedReleaseArtists,
  knownReleaseYear,
  releaseLabelName,
  releaseListenServiceNames,
  releaseTypeLabel,
} from '@/features/releases/releaseSearchFacts'
import { JsonLd } from '@/components/seo/JsonLd'
import { generateMusicAlbumSchema } from '@/lib/seo/jsonld'
import { releaseSnippet } from '@/lib/seo/entitySnippets'
import { API_BASE_URL } from '@/lib/api-base'
import { reportServerFetchFailure } from '@/lib/ssr/reportServerFetchFailure'
import { serverReadHeaders } from '@/lib/ssr/serverReadHeaders'
import { queryKeys } from '@/lib/queryClient'
import { prefetchEntity } from '@/lib/query-hydration'

// Imported from the component FILE, never the `@/features/releases/components`
// barrel — see the note there for why the barrel would undo this.
// `ssr: true` preserves the prefetchEntity + HydrationBoundary server render;
// the page's own <Suspense> below is the boundary this lazy resolves against.
const ReleaseDetail = dynamic(
  () =>
    import('@/features/releases/components/ReleaseDetail').then(m => ({
      default: m.ReleaseDetail,
    })),
  { ssr: true },
)

interface ReleasePageProps {
  params: Promise<{ slug: string }>
}

/** SPIKE PSY-2680: the one slug the build prerenders. */
const SPIKE_LISTED_SLUG = 'a-long-way-from-kansas'

/** SPIKE PSY-2680: the slug whose cache lifetime is computed from its data. */
const SPIKE_COMPUTED_LIFE_SLUG = 'lima-romeo'

/** SPIKE PSY-2680: a slug no release has; it renders not-found with no backend read. */
const SPIKE_PLACEHOLDER_SLUG = 'psy2680-placeholder'

export async function generateStaticParams() {
  void SPIKE_LISTED_SLUG
  return [{ slug: SPIKE_PLACEHOLDER_SLUG }]
}

interface CachedRelease {
  release: ReleaseDetailData | null
  /** The query-cache seed, built here because it reads the clock. */
  dehydratedState: DehydratedState | null
  /** When this cache entry was filled. */
  filledAt: string
}

/**
 * SPIKE PSY-2680: the release read as a cached function. A backend 404 is an
 * answer and is cached as `null`; any other failure throws so that nothing is
 * cached for it.
 */
async function getRelease(slug: string): Promise<CachedRelease> {
  'use cache'
  cacheTag(`release:${slug}`, 'releases')
  let res: Response
  try {
    res = await fetch(`${API_BASE_URL}/releases/${encodeURIComponent(slug)}`, {
      headers: serverReadHeaders(),
    })
  } catch (error) {
    Sentry.captureException(error, {
      level: 'error',
      tags: { service: 'release-page' },
      extra: { slug },
    })
    throw error
  }
  const filledAt = new Date().toISOString()
  if (res.status === 404) {
    cacheLife('days')
    return { release: null, dehydratedState: null, filledAt }
  }
  if (!res.ok) {
    reportServerFetchFailure({
      response: res,
      service: 'release-page',
      pathFamily: '/releases/{slug}',
      notFoundIsAnswer: true,
      context: { slug },
    })
    throw new Error(`release read failed with HTTP ${res.status}`)
  }
  const release = (await res.json()) as ReleaseDetailData
  if (slug === SPIKE_COMPUTED_LIFE_SLUG) {
    cacheLife({ stale: 30, revalidate: 100 + release.title.length, expire: 3600 })
  } else {
    cacheLife('weeks')
  }
  const dehydratedState = await prefetchEntity(queryKeys.releases.detail(slug), release)
  return { release, dehydratedState, filledAt }
}

/** SPIKE PSY-2680: a stamp from a `'use cache: remote'` entry. */
async function remoteStamp(slug: string): Promise<string> {
  'use cache: remote'
  cacheLife('weeks')
  cacheTag(`release:${slug}`)
  return `${slug}@${new Date().toISOString()}`
}

export async function generateMetadata({
  params,
}: ReleasePageProps): Promise<Metadata> {
  const { slug } = await params
  if (slug === SPIKE_PLACEHOLDER_SLUG) {
    return { title: 'Release' }
  }
  const { release } = await getRelease(slug)

  if (release) {
    const { title, description } = releaseSnippet({
      title: release.title,
      artists: creditedReleaseArtists(release.artists).map(artist => artist.name),
      typeLabel: releaseTypeLabel(release.release_type),
      year: knownReleaseYear(release.release_year),
      label: releaseLabelName(release.labels),
      listenServices: releaseListenServiceNames(release.external_links),
    })
    return {
      title,
      description,
      alternates: {
        canonical: `https://psychichomily.com/releases/${slug}`,
      },
      openGraph: {
        title,
        description,
        type: 'website',
        url: `/releases/${slug}`,
      },
    }
  }

  return {
    title: 'Release',
    description: 'View release details',
  }
}

function ReleaseLoadingFallback() {
  return (
    <div className="flex min-h-[60vh] items-center justify-center">
      <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
    </div>
  )
}

export default async function ReleasePage({ params }: ReleasePageProps) {
  const { slug } = await params

  if (!slug || slug === SPIKE_PLACEHOLDER_SLUG) {
    notFound()
  }

  const { release: releaseData, dehydratedState, filledAt } = await getRelease(slug)

  if (!releaseData) {
    notFound()
  }

  // SPIKE PSY-2680: an id (or any alias the backend resolves) answers with a
  // permanent redirect to the release's own slug.
  if (releaseData.slug && releaseData.slug !== slug) {
    permanentRedirect(`/releases/${releaseData.slug}`)
  }

  const remote = await remoteStamp(slug)

  return (
    <>
      <JsonLd data={generateMusicAlbumSchema({
        title: releaseData.title,
        slug: releaseData.slug || slug,
        year: knownReleaseYear(releaseData.release_year),
        release_type: releaseData.release_type,
        cover_art_url: releaseData.cover_art_url,
        artists: creditedReleaseArtists(releaseData.artists),
      })} />
      <div
        id="psy2680-stamps"
        hidden
        data-use-cache-filled-at={filledAt}
        data-remote-stamp={remote}
      />
      <HydrationBoundary state={dehydratedState}>
        <Suspense fallback={<ReleaseLoadingFallback />}>
          <ReleaseDetail idOrSlug={slug} />
        </Suspense>
      </HydrationBoundary>
    </>
  )
}
