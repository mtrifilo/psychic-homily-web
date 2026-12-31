import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createTestQueryClient, renderWithProviders } from '@/test/utils'
import { radioQueryKeys } from '../api'
import type {
  RadioStationDetail,
  RadioStationEpisodeRow,
  RadioStationEpisodesResponse,
} from '../types'

vi.mock('next/link', () => import('@/test/mocks/nextLink'))

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import { StationPlaylistsFeed } from './StationPlaylistsFeed'

const STATION = { id: 1, name: 'Harbor Radio', slug: 'harbor' } as RadioStationDetail
const FAILED_FIRST = "Couldn't load."
const FAILED_MORE = "Couldn't load. Try again."

function page(rows: number, total: number): RadioStationEpisodesResponse {
  const episodes = Array.from(
    { length: rows },
    (_, i) =>
      ({
        id: i + 1,
        air_date: '2026-06-09',
        starts_at: null,
        ends_at: null,
        play_count: 5,
        show_id: i + 1,
        show_name: `Show ${i + 1}`,
        show_slug: `show-${i + 1}`,
        station_slug: 'harbor',
        artist_preview: [],
      }) as unknown as RadioStationEpisodeRow
  )
  return { episodes, total } as RadioStationEpisodesResponse
}

/** Leaves the next read waiting; the returned functions settle it. */
function holdNextRead() {
  let resolve!: (value: RadioStationEpisodesResponse) => void
  let reject!: (reason: Error) => void
  mockApiRequest.mockImplementationOnce(
    () =>
      new Promise<RadioStationEpisodesResponse>((res, rej) => {
        resolve = res
        reject = rej
      })
  )
  return {
    succeed: (value: RadioStationEpisodesResponse) => resolve(value),
    fail: () => reject(new Error('down')),
  }
}

const more = () => screen.getByRole('button', { name: 'More playlists' })
const rowCount = () => screen.getAllByRole('row').length - 1

describe('StationPlaylistsFeed when a load fails', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
  })

  it('says the first load failed, not that the station has no playlists', async () => {
    mockApiRequest.mockRejectedValueOnce(new Error('down'))
    renderWithProviders(<StationPlaylistsFeed station={STATION} />)
    expect(screen.getByRole('status')).toBeEmptyDOMElement()

    expect(await screen.findByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent(FAILED_FIRST)
    expect(screen.queryByText('No playlists logged yet.')).not.toBeInTheDocument()
  })

  it('keeps focus on [Try again] through a second failure, then moves it to the rows', async () => {
    const user = userEvent.setup()
    mockApiRequest.mockRejectedValueOnce(new Error('down'))
    renderWithProviders(<StationPlaylistsFeed station={STATION} />)
    const control = await screen.findByRole('button', { name: 'Try again' })

    const second = holdNextRead()
    await user.click(control)
    await waitFor(() => expect(screen.getByRole('status')).toBeEmptyDOMElement())
    expect(control).toHaveFocus()
    expect(control).toHaveAttribute('aria-disabled', 'true')
    await user.click(control)
    expect(mockApiRequest).toHaveBeenCalledTimes(2)

    second.fail()
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(FAILED_FIRST))
    expect(control).toHaveFocus()

    mockApiRequest.mockResolvedValueOnce(page(10, 45))
    await user.click(control)
    await waitFor(() => expect(rowCount()).toBe(10))
    expect(screen.queryByText(FAILED_FIRST)).not.toBeInTheDocument()
    expect(screen.getAllByRole('row')[1]).toContainElement(document.activeElement as HTMLElement)
  })

  it('still says a station has no playlists when that is the answer', async () => {
    mockApiRequest.mockResolvedValueOnce(page(0, 0))
    renderWithProviders(<StationPlaylistsFeed station={STATION} />)
    expect(await screen.findByText('No playlists logged yet.')).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('keeps the rows when "More playlists" fails, and a second press loads them', async () => {
    const user = userEvent.setup()
    mockApiRequest.mockResolvedValueOnce(page(10, 45))
    renderWithProviders(<StationPlaylistsFeed station={STATION} />)
    const control = await screen.findByRole('button', { name: 'More playlists' })
    const status = screen.getByRole('status')
    expect(status).toBeEmptyDOMElement()

    const first = holdNextRead()
    await user.click(control)
    expect(control).toHaveTextContent('Loading…')
    expect(control).toHaveFocus()
    await user.click(control)
    expect(mockApiRequest).toHaveBeenCalledTimes(2)

    first.fail()
    await waitFor(() => expect(status).toHaveTextContent(FAILED_MORE))
    expect(rowCount()).toBe(10)
    expect(screen.getByText('Showing 10 of 45 playlists')).toBeInTheDocument()
    expect(more()).toBe(control)
    expect(control).toHaveFocus()

    const retry = holdNextRead()
    await user.click(control)
    await waitFor(() => expect(status).toBeEmptyDOMElement())
    expect(rowCount()).toBe(10)
    expect(mockApiRequest.mock.lastCall?.[0]).toContain('limit=30')

    retry.succeed(page(30, 45))
    await waitFor(() => expect(rowCount()).toBe(30))
    expect(status).toBeEmptyDOMElement()
    expect(screen.getAllByRole('row')[11]).toContainElement(document.activeElement as HTMLElement)
  })

  it('offers the last page again when it fails', async () => {
    const user = userEvent.setup()
    mockApiRequest.mockImplementation(async (url: string) => {
      const limit = Number(new URL(url, 'http://test').searchParams.get('limit'))
      if (limit === 100) throw new Error('down')
      return page(limit, 400)
    })
    renderWithProviders(<StationPlaylistsFeed station={STATION} />)
    for (const rows of [10, 30, 50, 70, 90]) {
      await waitFor(() => expect(rowCount()).toBe(rows))
      await user.click(more())
    }
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(FAILED_MORE))
    expect(rowCount()).toBe(90)

    mockApiRequest.mockResolvedValue(page(100, 400))
    await user.click(more())
    await waitFor(() => expect(rowCount()).toBe(100))
    expect(screen.queryByRole('button', { name: 'More playlists' })).not.toBeInTheDocument()
  })

  it('keeps the rows and says nothing when a background refresh fails', async () => {
    const queryClient = createTestQueryClient()
    mockApiRequest.mockResolvedValueOnce(page(10, 45))
    renderWithProviders(<StationPlaylistsFeed station={STATION} />, { queryClient })
    await screen.findByRole('button', { name: 'More playlists' })

    mockApiRequest.mockRejectedValueOnce(new Error('down'))
    const queryKey = radioQueryKeys.stationEpisodes('harbor', { limit: 10, offset: 0 })
    await queryClient.refetchQueries({ queryKey })
    expect(queryClient.getQueryState(queryKey)?.status).toBe('error')

    await waitFor(() => expect(more()).toBeInTheDocument())
    expect(rowCount()).toBe(10)
    expect(screen.getByRole('status')).toBeEmptyDOMElement()
  })
})
