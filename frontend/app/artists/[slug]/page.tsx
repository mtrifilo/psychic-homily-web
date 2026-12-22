import { Suspense, type ReactElement } from 'react'
import { Metadata } from 'next'
import { cacheLife } from 'next/cache'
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
  dehydrateStaleSeeds,
  prefetchEntity,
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
 * How long one artist's rendered page and metadata are shared across visitors.
 *
 * Both are read only through the anonymous reads below, so one rendering is
 * correct for every viewer; per-viewer state (votes, follows, saves) arrives
 * by client refetch. `revalidate` is the upcoming list's window, the shortest
 * of the reads; past it, a request may still get the old copy while a fresh
 * one fills, until `expire`. Every clock read inside a cached scope (the
 * passed-show filters, TanStack's timestamps) is frozen at fill time. An
 * on-demand `revalidatePath` of `/artists/{slug}` (lib/revalidate-entity.ts)
 * also clears both scopes, because Next tags each `'use cache'` entry with
 * the route it was filled from. `stale` is how long the browser's router may
 * reuse a prefetched copy without asking.
 */
const ARTIST_PAGE_LIFE = {
  stale: 300,
  revalidate: CURRENT_PERIOD_REVALIDATE,
  expire: 86400,
}

/**
 * Applied on top of {@link ARTIST_PAGE_LIFE} (the shorter lifetime wins) when
 * a read did not answer, so a failure is retried within seconds instead of
 * being served to everyone for the full window (Next's fetch cache likewise
 * keeps only a 200).
 */
function keepOnlyBriefly(): void {
  cacheLife('seconds')
}

/**
 * The artist, or null when the read did not answer with one (a 404 for an
 * unknown slug, a failure). Called inside the cached scopes only, each of
 * which reads it once per fill; the result also seeds the TanStack Query
 * cache via `prefetchEntity`, so the client does not refetch on first paint.
 */
async function getArtist(slug: string): Promise<Artist | null> {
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
}

/**
 * The artist's upcoming shows, read by both cached scopes (the description's
 * next show and count, and the list's server seed).
 *
 * Revalidated every `CURRENT_PERIOD_REVALIDATE` because each row carries
 * cancelled and sold-out state; that window does not bound the age of what a
 * render receives (see `withoutPassedShows`).
 */
function getUpcomingShows(slug: string) {
  return fetchListPayload<ArtistShowsResponse>({
    url: artistUpcomingShowsUrl(slug),
    collection: 'shows',
    service: 'artist-page-upcoming-shows',
    pathFamily: '/artists/{slug}/shows',
    notFoundIsAnswer: true,
    revalidateSeconds: CURRENT_PERIOD_REVALIDATE,
  })
}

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
  return artistMetadata(slug)
}

/** The metadata for one artist, shared across visitors (`ARTIST_PAGE_LIFE`). */
async function artistMetadata(slug: string): Promise<Metadata> {
  'use cache'
  cacheLife(ARTIST_PAGE_LIFE)
  const [artist, upcomingRead] = await Promise.all([
    getArtist(slug),
    getUpcomingShows(slug),
  ])
  if (!artist || !upcomingRead) {
    keepOnlyBriefly()
  }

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
 * The page awaits nothing, so a client navigation shows the spinner at once;
 * the venue page (`app/venues/[slug]/page.tsx`) states why a parent
 * `loading.tsx` is not enough. Invariant: `ArtistPageBody` does all of its
 * awaiting before it returns, and no async server component is nested inside
 * what it returns.
 *
 * The inner `<Suspense>` around `ArtistDetail` stays, with the same spinner.
 * On the venue page, removing the inner boundary made an embedded iframe
 * stream in a segment that was moved twice, which reloads it.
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

  const content = await artistContent(slug)
  if (!content) {
    notFound()
  }
  return content
}

/**
 * Everything the page renders for one artist, shared across visitors
 * (`ARTIST_PAGE_LIFE`), or null when the artist read did not answer with one.
 *
 * Invariant: only anonymous reads happen in here, and nothing in here reads
 * the request (cookies, headers) or the viewer. `notFound()` is called by the
 * caller, outside the cached scope.
 */
async function artistContent(slug: string): Promise<ReactElement | null> {
  'use cache'
  cacheLife(ARTIST_PAGE_LIFE)

  // Both list reads start before the artist is awaited so the three reads
  // overlap. Each resolves to null rather than rejecting, so leaving them in
  // flight through the early return below cannot raise an unhandled rejection.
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
    keepOnlyBriefly()
    return null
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
  if (!upcomingShows || !releases || !similarArtists) {
    keepOnlyBriefly()
  }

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
  // Stamped stale (`dehydrateStaleSeeds`), unlike the detail above: the rows paint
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
  const listSeedState = dehydrateStaleSeeds(listSeeds)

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
