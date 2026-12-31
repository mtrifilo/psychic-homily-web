import { beforeEach, describe, expect, it, vi } from 'vitest'
import { HydrationBoundary, hashKey } from '@tanstack/react-query'
import {
  boundaryStateOf,
  cachedListFallbackOf,
  LOADER,
  RecordingSearchParams,
  registeredQueryHashes,
  serverRenderFirstScreen as serverRender,
} from '@/test/firstScreenRender'
import { describeCachedListFallback } from '@/test/cachedListFallbackSuite'

const { fetchListPayload, apiRequest, nav } = vi.hoisted(() => ({
  fetchListPayload: vi.fn(),
  apiRequest: vi.fn(),
  nav: { params: new URLSearchParams() },
}))
vi.mock('@/lib/ssr/fetchListPayload', () => ({ fetchListPayload }))
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest,
}))
vi.mock('next/server', () => ({ connection: vi.fn(async () => {}) }))
// On the server `getQueryClient()` mints a fresh client per call.
vi.mock('@/lib/queryClient', async importOriginal => {
  const actual = await importOriginal<typeof import('@/lib/queryClient')>()
  const { QueryClient } = await import('@tanstack/react-query')
  return { ...actual, getQueryClient: () => new QueryClient() }
})
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  useSearchParams: () => nav.params,
  usePathname: () => '/radio/playlists',
}))

import RadioPlaylistsPage, { HydratedPlaylistsFeed, metadata } from './page'
import { PlaylistsFeed } from './_components/PlaylistsFeed'
import {
  PLAYLISTS_FIRST_SCREEN_DEFEATING_PARAMS,
  PLAYLISTS_FIRST_SCREEN_KEY,
  PLAYLISTS_FIRST_SCREEN_URL,
} from '@/features/radio/playlistsFirstScreen'
import { radioQueryKeys } from '@/features/radio/api'

const payload = (showSlug: string) => ({
  episodes: [
    {
      id: 1,
      title: null,
      air_date: '2026-06-09',
      starts_at: '2026-06-10T03:00:00Z',
      ends_at: '2026-06-10T05:00:00Z',
      play_count: 24,
      archive_url: null,
      show_id: 3,
      show_name: 'The Night Owl Show',
      show_slug: showSlug,
      station_id: 2,
      station_name: 'WFMU',
      station_slug: 'wfmu',
      artist_preview: [],
    },
  ],
  total: 120,
})

const boundary = (params: Record<string, string> = {}) =>
  HydratedPlaylistsFeed({ searchParams: Promise.resolve(params) })
const pageTree = () => RadioPlaylistsPage({ searchParams: Promise.resolve({}) })

describe('/radio/playlists server HTML', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    nav.params = new URLSearchParams()
    fetchListPayload.mockResolvedValue(payload('night-owl'))
  })

  it('holds the first page of rows and the links to the other pages', async () => {
    const html = serverRender(await boundary())

    expect(fetchListPayload).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ url: PLAYLISTS_FIRST_SCREEN_URL, collection: 'episodes' })
    )
    expect(html).toContain('href="/radio/wfmu/night-owl"')
    expect(html).toContain('href="/radio/playlists?page=2"')
    expect(html).toContain('href="/radio/playlists?page=3"')
    expect(html).not.toContain(LOADER)
  })

  // The viewer's zone is unknown there, and a wrong one would fail hydration.
  it('dates a row by its station, without a clock time', async () => {
    const html = serverRender(await boundary())
    expect(html).toContain('Jun 9')
    expect(html).not.toMatch(/\d(am|pm)\b/i)
  })

  it.each([
    ['another page', { page: '2' }, payload('night-owl')],
    ['a failed read', {}, null],
  ])('seeds nothing for %s', async (_name, params, answer) => {
    fetchListPayload.mockResolvedValue(answer)
    const element = await boundary(params as Record<string, string>)
    expect(element.type).toBe(HydrationBoundary)
    expect(boundaryStateOf(element)).toEqual({ mutations: [], queries: [] })
  })

  it('seeds the key the feed registers, and skips on every param it reads', () => {
    const params = new RecordingSearchParams()
    nav.params = params
    apiRequest.mockReturnValue(new Promise(() => {}))

    expect(registeredQueryHashes(<PlaylistsFeed />)).toEqual([
      hashKey(PLAYLISTS_FIRST_SCREEN_KEY),
    ])
    expect(apiRequest.mock.calls[0][0]).toBe(PLAYLISTS_FIRST_SCREEN_URL)
    expect([...params.read]).toEqual([...PLAYLISTS_FIRST_SCREEN_DEFEATING_PARAMS])
  })

  it('names the list root as the canonical address of every page', () => {
    expect(metadata.alternates?.canonical).toBe('https://psychichomily.com/radio/playlists')
  })
})

describeCachedListFallback({
  route: '/radio/playlists',
  fallback: () => cachedListFallbackOf(pageTree()),
  seededBoundary: () => {
    fetchListPayload.mockResolvedValue(payload('night-owl'))
    return boundary()
  },
  list: PlaylistsFeed,
  seeded: [[PLAYLISTS_FIRST_SCREEN_KEY, payload('night-owl')]],
  defeatingParams: PLAYLISTS_FIRST_SCREEN_DEFEATING_PARAMS,
  seededRow: 'href="/radio/wfmu/night-owl"',
  loaders: [LOADER],
  otherQuery: {
    entry: [radioQueryKeys.recentEpisodes({ limit: 50, offset: 50 }), payload('page-two')],
    row: 'href="/radio/wfmu/page-two"',
    search: 'page=2',
  },
  nav,
  apiRequest,
})
