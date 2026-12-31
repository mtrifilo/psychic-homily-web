import { Suspense } from 'react'
import { Metadata } from 'next'
import Link from 'next/link'
import { HydrationBoundary } from '@tanstack/react-query'
import { ArrowLeft } from 'lucide-react'
import { CachedListFallback } from '@/components/shared/CachedListFallback'
import {
  PLAYLISTS_FIRST_SCREEN_DEFEATING_PARAMS,
  PLAYLISTS_FIRST_SCREEN_KEY,
  PLAYLISTS_FIRST_SCREEN_URL,
} from '@/features/radio/playlistsFirstScreen'
import { listRootCanonical } from '@/lib/seo/siteMetadata'
import type { RouteSearchParams } from '@/lib/ssr/firstScreenParams'
import { dehydrateListFirstScreen, type FirstScreenRead } from '@/lib/ssr/firstScreenSeed'
import { LatestPlaylistsTable } from '../_components/LatestPlaylistsTable'
import { PlaylistsFeed } from './_components/PlaylistsFeed'

export const metadata: Metadata = {
  title: 'All playlists — Radio',
  description:
    'Every playlist tracked across the dial, newest first — independent radio wired into the knowledge graph',
  // Every `?page=` is a slice of one list: see `listRootCanonical`.
  alternates: { canonical: listRootCanonical('/radio/playlists') },
  openGraph: {
    title: 'All playlists — Radio',
    description:
      'Every playlist tracked across the dial, newest first — independent radio wired into the knowledge graph',
    type: 'website',
    url: '/radio/playlists',
  },
}

/** The read that seeds a bare `/radio/playlists`. */
const FIRST_SCREEN_READS: readonly FirstScreenRead[] = [
  {
    url: PLAYLISTS_FIRST_SCREEN_URL,
    queryKey: PLAYLISTS_FIRST_SCREEN_KEY,
    collection: 'episodes',
    service: 'radio-playlists-first-screen',
  },
]

const FIRST_SCREEN_KEYS = [PLAYLISTS_FIRST_SCREEN_KEY]

/**
 * The feed under a boundary seeded with its first page. The element is a
 * `HydrationBoundary` on every path, seeded or not: another type here would
 * remount the feed on the first page change.
 */
export async function HydratedPlaylistsFeed({
  searchParams,
}: {
  searchParams: Promise<RouteSearchParams>
}) {
  const dehydratedState = await dehydrateListFirstScreen(
    await searchParams,
    PLAYLISTS_FIRST_SCREEN_DEFEATING_PARAMS,
    FIRST_SCREEN_READS
  )

  return (
    <HydrationBoundary state={dehydratedState}>
      <PlaylistsFeed />
    </HydrationBoundary>
  )
}

/** /radio/playlists: the hub's "across the dial" teaser as a full feed. */
export default function RadioPlaylistsPage({
  searchParams,
}: {
  searchParams: Promise<RouteSearchParams>
}) {
  return (
    <div className="flex min-h-screen items-start justify-center">
      <main className="w-full max-w-6xl px-4 py-8 md:px-8">
        <div className="mb-6">
          <Link
            href="/radio"
            className="text-sm text-muted-foreground hover:text-foreground transition-colors flex items-center gap-1"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            Radio
          </Link>
        </div>

        <header className="mb-6">
          <h1 className="text-3xl font-bold">All playlists</h1>
          <p className="mt-1.5 text-muted-foreground">
            Every playlist tracked across the dial, newest first.
          </p>
        </header>

        <Suspense
          fallback={
            <CachedListFallback
              seededKeys={FIRST_SCREEN_KEYS}
              defeatingParams={PLAYLISTS_FIRST_SCREEN_DEFEATING_PARAMS}
              loader={<LatestPlaylistsTable rows={undefined} isLoading error={null} />}
            >
              <PlaylistsFeed />
            </CachedListFallback>
          }
        >
          <HydratedPlaylistsFeed searchParams={searchParams} />
        </Suspense>
      </main>
    </div>
  )
}
