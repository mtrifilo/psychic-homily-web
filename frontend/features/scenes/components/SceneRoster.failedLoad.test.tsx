import { Activity } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { queryKeys } from '@/lib/queryClient'
import { deferred } from '@/test/inflightOrdering'
import { createTestQueryClient, renderWithProviders } from '@/test/utils'
import type { SceneArtistsResponse, SceneDetail } from '../types'

vi.mock('next/link', () => import('@/test/mocks/nextLink'))
vi.mock('@/components/shared/MusicEmbed', () => ({
  MusicEmbed: () => <div data-testid="player" />,
}))

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import { BRACKET_TAP_TARGET_CLASS } from '@/components/shared/showAllLink'
import { SceneRoster } from './SceneRoster'

const SCENE = { city: 'Phoenix', state: 'AZ', slug: 'phoenix-az' } as SceneDetail
const FAILED = "Couldn't load. Try again."

function roster(rows: number, total: number): SceneArtistsResponse {
  return {
    artists: Array.from({ length: rows }, (_, i) => ({
      id: i + 1,
      slug: `band-${i + 1}`,
      name: `Band ${i + 1}`,
      city: 'Phoenix',
      state: 'AZ',
      show_count: 1,
      is_active: true,
    })),
    total,
    representative_embed: {
      embed_url: 'https://band.bandcamp.com/album/one',
      artist_name: 'Band 1',
      artist_slug: 'band-1',
    },
  } as SceneArtistsResponse
}

/** Leaves the next read waiting until the test settles it. */
function holdNextRead() {
  const read = deferred<SceneArtistsResponse>()
  mockApiRequest.mockReturnValueOnce(read.promise)
  return read
}

const showUpcoming = () => screen.getByRole('button', { name: 'Show upcoming →' })
const showAll = () => screen.getByRole('button', { name: 'Show all 43 →' })

describe('SceneRoster when "Show all" fails', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
    mockApiRequest.mockResolvedValueOnce(roster(10, 43))
  })

  it('brings the control back with the message, and a second press loads the list', async () => {
    const user = userEvent.setup()
    renderWithProviders(<SceneRoster scene={SCENE} />)
    await screen.findByText('Band 1', { selector: 'p.mt-2 a' })
    const player = screen.getByTestId('player')

    const first = holdNextRead()
    await user.click(showAll())
    const control = showAll()
    const status = screen.getByRole('status')
    expect(status).toBeEmptyDOMElement()
    expect(control).toHaveFocus()
    expect(control).toHaveAttribute('aria-disabled', 'true')
    await user.click(control)
    expect(mockApiRequest).toHaveBeenCalledTimes(2)

    first.reject(new Error('down'))
    await waitFor(() => expect(status).toHaveTextContent(FAILED))
    expect(screen.getAllByRole('listitem')).toHaveLength(10)
    expect(screen.getByText('Showing 10 of 43 bands based in Phoenix')).toBeInTheDocument()
    expect(showAll()).toBe(control)
    expect(control).toHaveClass(BRACKET_TAP_TARGET_CLASS)
    expect(control).toHaveFocus()

    const retry = holdNextRead()
    await user.click(control)
    await waitFor(() => expect(status).toBeEmptyDOMElement())
    expect(screen.getAllByRole('listitem')).toHaveLength(10)
    expect(control).toHaveFocus()
    expect(mockApiRequest.mock.lastCall?.[0]).toContain('limit=43')

    retry.resolve(roster(43, 43))
    await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(43))
    expect(screen.queryByText(FAILED)).not.toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(screen.queryByText(/^Showing/)).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Band 11' })).toHaveFocus()
    expect(screen.getByTestId('player')).toBe(player)
  })

  it('does not take focus when the page is hidden and shown again', async () => {
    const user = userEvent.setup()
    const page = (mode: 'visible' | 'hidden') => (
      <Activity mode={mode}>
        <SceneRoster scene={SCENE} />
      </Activity>
    )
    const { rerender } = renderWithProviders(page('visible'))
    mockApiRequest.mockRejectedValue(new Error('down'))
    await user.click(await screen.findByRole('button', { name: 'Show all 43 →' }))
    await screen.findByText(FAILED)
    showAll().blur()

    rerender(page('hidden'))
    rerender(page('visible'))
    await screen.findByText(FAILED)
    expect(document.body).toHaveFocus()
  })

  it('leaves the names line and its control alone when a background refresh fails', async () => {
    const queryClient = createTestQueryClient()
    renderWithProviders(<SceneRoster scene={SCENE} />, { queryClient })
    await screen.findByRole('button', { name: 'Show all 43 →' })

    mockApiRequest.mockRejectedValueOnce(new Error('down'))
    const queryKey = queryKeys.scenes.artists('phoenix-az', undefined, 10, false)
    await queryClient.refetchQueries({ queryKey })
    expect(queryClient.getQueryState(queryKey)?.status).toBe('error')

    await waitFor(() => expect(showAll()).toBeInTheDocument())
    expect(screen.queryByText(FAILED)).not.toBeInTheDocument()
    expect(screen.queryByText(/^Showing/)).not.toBeInTheDocument()
  })

  it('keeps the whole roster when its background refresh fails', async () => {
    const user = userEvent.setup()
    const queryClient = createTestQueryClient()
    renderWithProviders(<SceneRoster scene={SCENE} />, { queryClient })
    mockApiRequest.mockResolvedValueOnce(roster(43, 43))
    await user.click(await screen.findByRole('button', { name: 'Show all 43 →' }))
    await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(43))

    mockApiRequest.mockRejectedValueOnce(new Error('down'))
    const queryKey = queryKeys.scenes.artists('phoenix-az', undefined, 43, true)
    await queryClient.refetchQueries({ queryKey })
    expect(queryClient.getQueryState(queryKey)?.status).toBe('error')

    expect(screen.getAllByRole('listitem')).toHaveLength(43)
    expect(screen.queryByText(FAILED)).not.toBeInTheDocument()
  })
})

describe('SceneRoster when "Show upcoming" fails', () => {
  const dated = () => {
    const page = roster(6, 6)
    page.artists[0].upcoming_show_count = 2
    return page
  }

  beforeEach(() => {
    mockApiRequest.mockReset()
    mockApiRequest.mockResolvedValueOnce(roster(6, 6))
  })

  it('brings the control back with the message, and a second press loads the dates', async () => {
    const user = userEvent.setup()
    renderWithProviders(<SceneRoster scene={SCENE} />)
    await screen.findByRole('button', { name: 'Show upcoming →' })

    const first = holdNextRead()
    await user.click(showUpcoming())
    const control = showUpcoming()
    const status = screen.getByRole('status')
    expect(screen.getAllByRole('listitem')).toHaveLength(6)
    expect(status).toBeEmptyDOMElement()
    expect(control).toHaveFocus()
    expect(control).toHaveAttribute('aria-disabled', 'true')
    await user.click(control)
    expect(mockApiRequest).toHaveBeenCalledTimes(2)

    first.reject(new Error('down'))
    await waitFor(() => expect(status).toHaveTextContent(FAILED))
    expect(screen.getAllByRole('listitem')).toHaveLength(6)
    expect(screen.queryByText(/^Showing/)).not.toBeInTheDocument()
    expect(showUpcoming()).toBe(control)
    expect(control).not.toHaveAttribute('aria-disabled')
    expect(control).toHaveClass(BRACKET_TAP_TARGET_CLASS)
    expect(control).toHaveFocus()

    const retry = holdNextRead()
    await user.click(control)
    await waitFor(() => expect(status).toBeEmptyDOMElement())
    expect(control).toHaveFocus()
    expect(mockApiRequest).toHaveBeenCalledTimes(3)
    expect(mockApiRequest.mock.lastCall?.[0]).toContain('limit=10&include_upcoming=true')

    retry.resolve(dated())
    await screen.findByText('2 upcoming')
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: 'Band 1' })[0]).toHaveFocus()
  })

  it('takes focus to the first band when the first press succeeds', async () => {
    const user = userEvent.setup()
    renderWithProviders(<SceneRoster scene={SCENE} />)
    mockApiRequest.mockResolvedValueOnce(dated())
    await user.click(await screen.findByRole('button', { name: 'Show upcoming →' }))

    await screen.findByText('2 upcoming')
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: 'Band 1' })[0]).toHaveFocus()
  })

  it('keeps focus on the control when the first page grows after the failure', async () => {
    const user = userEvent.setup()
    const queryClient = createTestQueryClient()
    mockApiRequest.mockReset()
    mockApiRequest.mockResolvedValueOnce(roster(10, 10))
    renderWithProviders(<SceneRoster scene={SCENE} />, { queryClient })
    mockApiRequest.mockRejectedValueOnce(new Error('down'))
    await user.click(await screen.findByRole('button', { name: 'Show upcoming →' }))
    await screen.findByText(FAILED)

    mockApiRequest.mockResolvedValueOnce(roster(10, 11))
    await queryClient.refetchQueries({
      queryKey: queryKeys.scenes.artists('phoenix-az', undefined, 10, false),
    })
    expect(await screen.findByRole('button', { name: 'Show all 11 →' })).toHaveFocus()
  })

  it('keeps the dates when their background refresh fails', async () => {
    const user = userEvent.setup()
    const queryClient = createTestQueryClient()
    renderWithProviders(<SceneRoster scene={SCENE} />, { queryClient })
    mockApiRequest.mockResolvedValueOnce(dated())
    await user.click(await screen.findByRole('button', { name: 'Show upcoming →' }))
    await screen.findByText('2 upcoming')

    mockApiRequest.mockRejectedValueOnce(new Error('down'))
    const queryKey = queryKeys.scenes.artists('phoenix-az', undefined, 10, true)
    await queryClient.refetchQueries({ queryKey })
    expect(queryClient.getQueryState(queryKey)?.status).toBe('error')

    expect(screen.getByText('2 upcoming')).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(screen.queryByText(FAILED)).not.toBeInTheDocument()
  })
})
