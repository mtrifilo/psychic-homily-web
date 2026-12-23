import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import { renderToString } from 'react-dom/server'
import { QueryClientProvider } from '@tanstack/react-query'
import { createTestQueryClient, renderWithProviders } from '@/test/utils'
import { labelQueryKeys } from '../api'
import type { LabelPlayerArtist, LabelRosterPage } from '../types'

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import { LabelPlayer } from './LabelPlayer'

const ALBUM_URL = 'https://pale-harbor.bandcamp.com/album/first'

function pick(overrides: Partial<LabelPlayerArtist> = {}): LabelPlayerArtist {
  return {
    id: 1,
    slug: 'pale-harbor',
    name: 'Pale Harbor',
    bandcamp_embed_url: ALBUM_URL,
    next_show: {
      id: 50,
      slug: 'pale-harbor-2026-12-27',
      event_date: '2026-12-27',
      venue_name: 'The Lantern Room',
      venue_slug: 'the-lantern-room',
      venue_city: 'Chicago',
      venue_state: 'IL',
    },
    ...overrides,
  }
}

function roster(player?: LabelPlayerArtist): LabelRosterPage {
  return { artists: [], count: 0, total: 0, ...(player && { player_artist: player }) }
}

const mockFetch = vi.fn()

/** The album-id lookups made so far, by the Bandcamp URL each one asked about. */
function lookups(): string[] {
  return mockFetch.mock.calls.map(
    ([url]) => new URL(String(url), 'http://test.local').searchParams.get('url') ?? ''
  )
}

describe('LabelPlayer', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
    mockFetch.mockReset()
    mockFetch.mockImplementation(async () => Response.json({ kind: 'album', id: '123' }))
    vi.stubGlobal('fetch', mockFetch)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('plays the picked artist and names their next show', async () => {
    mockApiRequest.mockResolvedValue(roster(pick()))
    renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />)

    const frame = await screen.findByTitle('Pale Harbor on Bandcamp')
    expect(frame).toHaveAttribute('src', expect.stringContaining('album=123'))
    expect(frame.getAttribute('src')).not.toMatch(/autoplay/i)
    expect(screen.getByTestId('label-player')).toHaveTextContent(
      'Bandcamp · Pale Harbor · playing Sun, Dec 27 in Chicago'
    )
    expect(screen.getByRole('link', { name: 'Pale Harbor' })).toHaveAttribute('href', '/artists/pale-harbor')
    expect(lookups()).toEqual([ALBUM_URL])
  })

  it('names no date for an artist with no show', async () => {
    mockApiRequest.mockResolvedValue(roster(pick({ next_show: undefined })))
    renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />)

    await screen.findByTitle('Pale Harbor on Bandcamp')
    expect(screen.getByTestId('label-player').textContent).toBe('Bandcamp · Pale Harbor')
  })

  it('renders nothing and looks nothing up when the roster has no pick', async () => {
    mockApiRequest.mockResolvedValue(roster())
    const { container, queryClient } = renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />)

    await waitFor(() => expect(queryClient.getQueryData(labelQueryKeys.rosterSummary('matador'))).toBeDefined())
    expect(container).toBeEmptyDOMElement()
    expect(mockFetch).not.toHaveBeenCalled()
  })

  it('keeps the first pick, and its one lookup, when the refreshed roster names another', async () => {
    const queryClient = createTestQueryClient()
    const key = labelQueryKeys.rosterSummary('matador')
    // Stamped stale, as the page seeds it, so the roster is asked again on mount.
    queryClient.setQueryData(key, roster(pick()), { updatedAt: 1 })
    const other = pick({ id: 2, name: 'Glass Orchard', bandcamp_embed_url: 'https://glass.bandcamp.com/album/x' })
    mockApiRequest.mockResolvedValue(roster(other))
    renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />, { queryClient })

    await waitFor(() =>
      expect(queryClient.getQueryData<LabelRosterPage>(key)?.player_artist?.name).toBe('Glass Orchard')
    )
    await screen.findByTitle('Pale Harbor on Bandcamp')
    expect(screen.getByTestId('label-player').textContent).toBe('Bandcamp · Pale Harbor')
    expect(lookups()).toEqual([ALBUM_URL])
  })

  it('dates the caption from the refreshed roster, not the rows it was seeded with', async () => {
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(labelQueryKeys.rosterSummary('matador'), roster(pick()), { updatedAt: 1 })
    const next = { ...pick().next_show!, id: 51, event_date: '2027-01-09', venue_city: 'Seattle' }
    mockApiRequest.mockResolvedValue(roster(pick({ next_show: next })))
    renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />, { queryClient })

    await waitFor(() =>
      expect(screen.getByTestId('label-player')).toHaveTextContent('playing Sat, Jan 9 in Seattle')
    )
    expect(lookups()).toEqual([ALBUM_URL])
  })

  it('leaves a link when the stored page holds no player', async () => {
    mockFetch.mockImplementation(async () => new Response('{}', { status: 404 }))
    mockApiRequest.mockResolvedValue(roster(pick({ bandcamp_embed_url: 'https://pale-harbor.bandcamp.com/' })))
    renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />)

    expect(await screen.findByRole('link', { name: 'Listen to Pale Harbor on Bandcamp' })).toHaveAttribute(
      'href',
      'https://pale-harbor.bandcamp.com/'
    )
    expect(mockFetch).toHaveBeenCalledTimes(1)
  })

  it('looks nothing up while rendering on the server', () => {
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(labelQueryKeys.rosterSummary('matador'), roster(pick()))
    const html = renderToString(
      <QueryClientProvider client={queryClient}>
        <LabelPlayer labelIdOrSlug="matador" />
      </QueryClientProvider>
    )
    expect(html).toContain('Pale Harbor')
    expect(mockFetch).not.toHaveBeenCalled()
  })
})
