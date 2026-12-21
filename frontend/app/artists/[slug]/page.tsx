import { Suspense, cache } from 'react'
import { Metadata } from 'next'
import dynamic from 'next/dynamic'
import { notFound } from 'next/navigation'
import * as Sentry from '@sentry/nextjs'
import { Loader2 } from 'lucide-react'
import { HydrationBoundary } from '@tanstack/react-query'
import type {
  Artist,
  ArtistGraph,
  ArtistShowsResponse,
} from '@/features/artists/types'
import type { ArtistReleasesResponse } from '@/features/releases/types'
import {
  ARTIST_UPCOMING_SHOWS_REQUEST,
  artistGraphUrl,
  artistUpcomingShowsUrl,
} from '@/features/artists/api'
import { artistReleasesUrl } from '@/features/releases/api'
import { CURRENT_PERIOD_REVALIDATE } from '@/features/scenes/scenePeriodApi'
import { fetchListPayload } from '@/lib/ssr/fetchListPayload'
import { withoutPassedShows } from '@/lib/ssr/withoutPassedShows'
import { JsonLd } from '@/components/seo/JsonLd'
import { generateMusicGroupSchema, generateBreadcrumbSchema } from '@/lib/seo/jsonld'
import {
  artistNextShowFrom,
  artistSnippet,
  statedUpcomingCount,
  withoutEndedShows,
} from '@/lib/seo/entitySnippets'
import { API_BASE_URL } from '@/lib/api-base'
import { reportServerFetchFailure } from '@/lib/ssr/reportServerFetchFailure'
import { serverReadFetch } from '@/lib/ssr/serverReadFetch'
import { serverReadHeaders } from '@/lib/ssr/serverReadHeaders'
import { queryKeys } from '@/lib/queryClient'
import {
  prefetchEntity,
  seedFirstScreen,
  type QuerySeed,
} from '@/lib/query-hydration'

// Dynamic-imported from the component FILE (never the `@/features/artists` barrel)
// to evict ArtistDetail.tsx (~40 KB raw) from Turbopack's global shared client
// chunk that loads on every route incl. /explore. PSY-950 (rollout) / PSY-944
// (spike): `dynamic()` alone is a no-op — a barrel re-export keeps the module
// reachable from 2+ routes so Turbopack re-hoists it. The eviction only holds
// when this is paired with REMOVING ArtistDetail from features/artists/index.ts
// + features/artists/components/index.ts. Do NOT re-add the barrel export or this
// silently un-does the chunk split. ssr:true preserves the PSY-796/841
// prefetchEntity + HydrationBoundary SSR (verified byte-equivalent in the spike).
const ArtistDetail = dynamic(
  () =>
    import('@/features/artists/components/ArtistDetail').then((m) => ({
      default: m.ArtistDetail,
    })),
  { ssr: true },
)

interface ArtistPageProps {
  params: Promise<{ slug: string }>
}

/**
 * Wrapped with `React.cache()` so `generateMetadata` and the page body
 * share ONE backend fetch per request instead of two. The result also
 * seeds the TanStack Query cache via `prefetchEntity` below, eliminating
 * the client-side refetch on first paint.
 */
const getArtist = cache(async (slug: string): Promise<Artist | null> => {
  try {
    const res = await serverReadFetch(`${API_BASE_URL}/artists/${encodeURIComponent(slug)}`, {
      headers: serverReadHeaders(),
      next: { revalidate: 3600 },
    })
    if (res.ok) {
      return res.json()
    }
    reportServerFetchFailure({
      response: res,
      service: 'artist-page',
      pathFamily: '/artists/{slug}',
      notFoundIsAnswer: true,
      context: { slug },
    })
  } catch (error) {
    Sentry.captureException(error, {
      level: 'error',
      tags: { service: 'artist-page' },
      extra: { slug },
    })
  }
  return null
})

/**
 * The artist's upcoming shows, wrapped with `React.cache()` so
 * `generateMetadata` (the description's next show and count) and the page body
 * (the list's server seed) share ONE backend fetch per request. The fetch
 * carries an abort signal, which opts it out of Next's own request dedupe, so
 * this wrapper is what keeps the two callers to one request.
 *
 * Revalidated every `CURRENT_PERIOD_REVALIDATE` because each row carries
 * cancelled and sold-out state; that window does not bound the age of what a
 * render receives (see `withoutPassedShows`).
 */
const getUpcomingShows = cache((slug: string) =>
  fetchListPayload<ArtistShowsResponse>({
    url: artistUpcomingShowsUrl(slug),
    collection: 'shows',
    service: 'artist-page-upcoming-shows',
    pathFamily: '/artists/{slug}/shows',
    notFoundIsAnswer: true,
    revalidateSeconds: CURRENT_PERIOD_REVALIDATE,
  })
)

/**
 * The upcoming payload as both the description and the list use it: without
 * the rows that have provably passed since the read (`withoutPassedShows`), or
 * null when the read failed or answered for another artist.
 */
function upcomingFor(
  read: ArtistShowsResponse | null,
  artistId: number
): ArtistShowsResponse | null {
  return read?.artist_id === artistId ? withoutPassedShows(read) : null
}

export async function generateMetadata({ params }: ArtistPageProps): Promise<Metadata> {
  const { slug } = await params
  const [artist, upcomingRead] = await Promise.all([
    getArtist(slug),
    getUpcomingShows(slug),
  ])

  if (artist) {
    const listed = upcomingFor(upcomingRead, artist.id)
    const upcoming = listed
      ? withoutEndedShows(
          listed,
          row => ({ state: row.venue?.state, timezone: row.venue?.timezone }),
          new Date(),
        )
      : null
    const { title, description } = artistSnippet({
      name: artist.name,
      city: artist.city,
      state: artist.state,
      nextShow: upcoming ? artistNextShowFrom(upcoming.shows) : null,
      upcomingCount: statedUpcomingCount(upcoming),
      releaseCount: artist.stats?.releases,
      similarArtistCount: artist.stats?.similar_artists,
    })
    return {
      title,
      description,
      alternates: {
        canonical: `https://psychichomily.com/artists/${slug}`,
      },
      openGraph: {
        title,
        description,
        type: 'website',
        url: `/artists/${slug}`,
      },
    }
  }

  return {
    title: 'Artist',
    description: 'View artist details and upcoming shows',
  }
}

function ArtistLoadingFallback() {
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
export default function ArtistPage({ params }: ArtistPageProps) {
  return (
    <Suspense fallback={<ArtistLoadingFallback />}>
      <ArtistPageBody params={params} />
    </Suspense>
  )
}

async function ArtistPageBody({ params }: ArtistPageProps) {
  const { slug } = await params

  if (!slug) {
    notFound()
  }

  // Both list reads start before the artist is awaited so the three reads
  // overlap. Each resolves to null rather than rejecting, so leaving them in
  // flight through `notFound()` cannot raise an unhandled rejection. The shows
  // read is shared with `generateMetadata` through `getUpcomingShows`.
  const upcomingShowsPromise = getUpcomingShows(slug)
  // A 404 here arrives only for an artist the read below found, so it means
  // that artist has no discography to show: it seeds the empty list, and the
  // section renders as it does for an artist with no releases.
  const releasesPromise = fetchListPayload<ArtistReleasesResponse>({
    url: artistReleasesUrl(slug),
    collection: 'releases',
    service: 'artist-page-releases',
    pathFamily: '/artists/{slug}/releases',
    notFoundPayload: { releases: [], count: 0 },
  })
  const artistData = await getArtist(slug)

  if (!artistData) {
    notFound()
  }

  // The graph endpoint takes the numeric id only, so this read waits for the
  // artist. Like the list reads above it resolves to null rather than
  // rejecting.
  const similarArtistsPromise = fetchListPayload<ArtistGraph>({
    url: artistGraphUrl(artistData.id),
    collection: 'nodes',
    service: 'artist-page-similar-artists',
    pathFamily: '/artists/{id}/graph',
  })
  const [upcomingShows, releases, similarArtists] = await Promise.all([
    upcomingShowsPromise,
    releasesPromise,
    similarArtistsPromise,
  ])

  const dehydratedState = await prefetchEntity(
    queryKeys.artists.detail(slug),
    artistData,
  )

  // The three lists travel by cache KEY because `ArtistDetail` renders them
  // with no rows prop. The upcoming key is the NUMERIC id `ArtistShowsList`
  // passes to `useArtistShows`, and `ARTIST_UPCOMING_SHOWS_REQUEST` is the one
  // spelling of the rest of it. The discography key is the route slug, which
  // `ArtistDetail` passes unchanged to `useArtistReleases`; that hook sends no
  // parameters, so its one response is the whole discography. The Similar
  // artists key is the NUMERIC id with no `types`, as `ArtistSimilarSidebar`
  // passes it to `useArtistGraph`.
  //
  // Stamped stale (`seedFirstScreen`), unlike the detail above: the rows paint
  // from the server and the browser then re-asks the live endpoint on mount,
  // so a Data Cache entry older than a mutation is corrected after paint, the
  // signed-in viewer's own relationship votes (absent from the anonymous graph
  // read) arrive with that refetch, and a stale stamp never overwrites a
  // fresher entry the client already holds. Upcoming rows that have provably
  // left the upcoming window since the read are dropped (`withoutPassedShows`).
  // A list gets no seed when its read failed, and the upcoming and Similar
  // artists lists none when their read answered for another artist; that list
  // then fetches for itself.
  const listSeeds: QuerySeed[] = []
  const upcoming = upcomingFor(upcomingShows, artistData.id)
  if (upcoming) {
    listSeeds.push({
      queryKey: queryKeys.artists.showsPage(
        artistData.id,
        ARTIST_UPCOMING_SHOWS_REQUEST,
      ),
      data: upcoming,
    })
  }
  if (releases) {
    listSeeds.push({
      queryKey: queryKeys.releases.artistReleases(slug),
      data: releases,
    })
  }
  // `fetchListPayload` checked `nodes`. The Similar artists list also reads
  // `links` unguarded, so a body without it is a contract break, reported like
  // a missing `nodes`; one centred on another artist is withheld like the
  // upcoming rows.
  if (similarArtists && !Array.isArray(similarArtists.links)) {
    Sentry.captureMessage(
      'artist-page-similar-artists: response has no "links" array',
      { level: 'error', tags: { service: 'artist-page-similar-artists' } },
    )
  } else if (similarArtists?.center?.id === artistData.id) {
    listSeeds.push({
      queryKey: queryKeys.artists.graph(artistData.id),
      data: similarArtists,
    })
  }
  const listSeedState = await seedFirstScreen(listSeeds)

  return (
    <>
      <JsonLd data={generateMusicGroupSchema({
        name: artistData.name,
        slug: artistData.slug || slug,
        city: artistData.city,
        state: artistData.state,
        // `ArtistSocial` is a struct of named optional fields; spread into a
        // plain object so it satisfies the schema helper's index-signature
        // parameter type without changing the cross-feature type.
        social: { ...artistData.social },
      })} />
      <JsonLd data={generateBreadcrumbSchema([
        { name: 'Home', url: 'https://psychichomily.com' },
        { name: 'Artists', url: 'https://psychichomily.com/artists' },
        { name: artistData.name, url: `https://psychichomily.com/artists/${artistData.slug || slug}` },
      ])} />
      <HydrationBoundary state={dehydratedState}>
        <HydrationBoundary state={listSeedState}>
          <Suspense fallback={<ArtistLoadingFallback />}>
            <ArtistDetail artistId={slug} />
          </Suspense>
        </HydrationBoundary>
      </HydrationBoundary>
    </>
  )
}
