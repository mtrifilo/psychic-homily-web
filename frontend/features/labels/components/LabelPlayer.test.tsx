import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import { renderToString } from 'react-dom/server'
import { onlineManager, QueryClientProvider } from '@tanstack/react-query'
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

  /** The page seeds the roster stamped stale, so it is asked again on mount. */
  function seededClient(player: LabelPlayerArtist) {
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(labelQueryKeys.rosterSummary('matador'), roster(player), { updatedAt: 1 })
    return queryClient
  }
  const other = pick({ id: 2, name: 'Glass Orchard', bandcamp_embed_url: 'https://glass.bandcamp.com/album/x' })

  it('looks up only the live roster pick, never the one it was seeded with', async () => {
    let answer: (body: LabelRosterPage) => void = () => {}
    mockApiRequest.mockReturnValue(new Promise<LabelRosterPage>(resolve => (answer = resolve)))
    renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />, { queryClient: seededClient(pick()) })

    expect(screen.getByTestId('label-player-pending')).toBeInTheDocument()
    expect(mockFetch).not.toHaveBeenCalled()

    answer(roster(other))
    await screen.findByTitle('Glass Orchard on Bandcamp')
    expect(lookups()).toEqual([other.bandcamp_embed_url])
  })

  it('keeps its pick when a later read names another, and stops dating it', async () => {
    mockApiRequest.mockResolvedValueOnce(roster(pick())).mockResolvedValueOnce(roster(other))
    const { queryClient } = renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />)
    await screen.findByTitle('Pale Harbor on Bandcamp')

    await act(() => queryClient.refetchQueries({ queryKey: labelQueryKeys.rosterSummary('matador') }))
    await waitFor(() =>
      expect(screen.getByTestId('label-player').textContent).toBe('Bandcamp · Pale Harbor')
    )
    expect(screen.getByTitle('Pale Harbor on Bandcamp')).toBeInTheDocument()
    expect(lookups()).toEqual([ALBUM_URL])
  })

  it('plays the seeded pick when the live read fails', async () => {
    mockApiRequest.mockRejectedValue(new Error('down'))
    renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />, { queryClient: seededClient(pick()) })
    await screen.findByTitle('Pale Harbor on Bandcamp')
    expect(lookups()).toEqual([ALBUM_URL])
  })

  it('does not repeat a failed lookup when the browser reconnects', async () => {
    mockFetch.mockImplementation(async () => new Response('{}', { status: 429 }))
    mockApiRequest.mockResolvedValue(roster(pick()))
    renderWithProviders(<LabelPlayer labelIdOrSlug="matador" />)
    await screen.findByRole('link', { name: 'Listen to Pale Harbor on Bandcamp' })

    await act(async () => {
      onlineManager.setOnline(false)
      onlineManager.setOnline(true)
    })
    await waitFor(() => expect(mockApiRequest).toHaveBeenCalled())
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
    expect(html).toContain('label-player')
    expect(mockFetch).not.toHaveBeenCalled()
  })
})
