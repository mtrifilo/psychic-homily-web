import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { buttonsNamed } from '@/test/buttonsNamed'
import { renderWithProviders } from '@/test/utils'
import type { RadioAsHeardOnResponse } from '../types'

vi.mock('next/link', () => ({
  default: ({ href, children, ...props }: { href: string; children: React.ReactNode; [key: string]: unknown }) => (
    <a href={href} {...props}>{children}</a>
  ),
}))

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import { AsHeardOn } from './AsHeardOn'

function response(): RadioAsHeardOnResponse {
  return {
    stations: [
      {
        station_id: 1,
        station_name: 'KEXP',
        station_slug: 'kexp',
        show_id: 10,
        show_name: 'Morning Show',
        show_slug: 'morning-show',
        play_count: 3,
        last_played: '2026-05-01',
        latest_play_id: 77,
        latest_play_position: 4,
        episodes: [
          { air_date: '2026-05-01', play_id: 77, position: 4, track_title: 'Sunflower' },
          { air_date: '2026-04-24', play_id: 61, position: 9, track_title: null },
          { air_date: '2026-04-17', play_id: 40, position: 2, track_title: 'Words' },
        ],
      },
    ],
    count: 1,
    total: 1,
  }
}

const empty: RadioAsHeardOnResponse = { stations: [], count: 0, total: 0 }

describe('AsHeardOn', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
    mockApiRequest.mockResolvedValue(empty)
  })

  /** Renders one artist row from `data` and returns its link. */
  async function renderArtistRow(data = response()) {
    mockApiRequest.mockResolvedValue(data)
    renderWithProviders(<AsHeardOn entityType="artist" entitySlug="gatecreeper" />)
    return (await screen.findByText('Morning Show')).closest('a')
  }

  it('links an artist row to the latest play on its episode playlist', async () => {
    const link = await renderArtistRow()
    expect(screen.getByText('As heard on')).toBeInTheDocument()
    expect(link).toHaveAttribute('href', '/radio/kexp/morning-show/2026-05-01#play-77')
  })

  it('opens the last-played day unanchored when no episode is listed', async () => {
    const data = response()
    data.stations[0].episodes = null
    expect(await renderArtistRow(data)).toHaveAttribute('href', '/radio/kexp/morning-show/2026-05-01')
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('links the newest listed episode even when the last play is on a day it cannot open', async () => {
    const data = response()
    data.stations[0].last_played = '2026-05-08'
    const link = (await renderArtistRow(data))!
    expect(link).toHaveAttribute('href', '/radio/kexp/morning-show/2026-05-01#play-77')
    expect(link).toHaveTextContent('last on May 8')
  })

  it('renders the station, pluralized play count and last-played date', async () => {
    const link = (await renderArtistRow())!
    expect(link).toHaveTextContent('KEXP · 3 plays · last on May 1')
    expect(within(link).getByText('May 1')).toHaveClass('font-data')
  })

  it('singularizes a single play and offers no disclosure', async () => {
    const data = response()
    data.stations[0].play_count = 1
    data.stations[0].episodes = data.stations[0].episodes!.slice(0, 1)
    expect(await renderArtistRow(data)).toHaveTextContent('KEXP · 1 play · last on May 1')
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('discloses two plays in one episode as that episode', async () => {
    const data = response()
    data.stations[0].play_count = 2
    data.stations[0].episodes = data.stations[0].episodes!.slice(0, 1)
    await renderArtistRow(data)
    const toggle = screen.getByRole('button', { name: 'Plays on Morning Show' })
    const list = document.getElementById(toggle.getAttribute('aria-controls')!)
    expect(within(list!).getAllByRole('link', { hidden: true })).toHaveLength(1)
  })

  it('falls back to the show page and names no date without last_played', async () => {
    const data = response()
    data.stations[0].last_played = ''
    data.stations[0].episodes = null
    const link = await renderArtistRow(data)
    expect(link).toHaveAttribute('href', '/radio/kexp/morning-show')
    expect(link?.textContent).toMatch(/KEXP · 3 plays$/)
  })

  it('discloses every listed episode of a multi-play row as its own deep link', async () => {
    const user = userEvent.setup()
    await renderArtistRow()

    const toggle = screen.getByRole('button', { name: 'Plays on Morning Show' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    const list = document.getElementById(toggle.getAttribute('aria-controls')!)
    expect(list).not.toBeVisible()

    await user.click(toggle)

    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(list).toBeVisible()
    const links = within(list!).getAllByRole('link')
    expect(links.map(a => a.getAttribute('href'))).toEqual([
      '/radio/kexp/morning-show/2026-05-01#play-77',
      '/radio/kexp/morning-show/2026-04-24#play-61',
      '/radio/kexp/morning-show/2026-04-17#play-40',
    ])
    expect(links[0]).toHaveTextContent('May 1Sunflower')
    expect(links[0]).toHaveClass('text-xs')
    expect(within(links[0]).getByText('May 1')).toHaveClass('font-data', 'text-link')
    // A play with no track title is still addressable by its date.
    expect(links[1]).toHaveTextContent(/^Apr 24$/)

    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(list).not.toBeVisible()
  })

  it('reads the release list for a release', async () => {
    mockApiRequest.mockResolvedValue(response())
    renderWithProviders(<AsHeardOn entityType="release" entitySlug="an-unkindness" />)
    expect((await screen.findByText('Morning Show')).closest('a')).toHaveAttribute(
      'href',
      '/radio/kexp/morning-show/2026-05-01#play-77'
    )
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    expect(mockApiRequest.mock.calls[0][0]).toMatch(/\/releases\/an-unkindness\/radio-plays\?limit=10$/)
  })

  it('renders nothing while loading', () => {
    mockApiRequest.mockReturnValue(new Promise(() => {}))
    renderWithProviders(<AsHeardOn entityType="artist" entitySlug="gatecreeper" />)
    expect(screen.queryByText('As heard on')).toBeNull()
  })

  it.each([
    ['there are no plays', () => Promise.resolve(empty)],
    ['the read fails', () => Promise.reject(new Error('500'))],
  ])('renders nothing when %s', async (_, answer) => {
    mockApiRequest.mockImplementation(answer)
    renderWithProviders(<AsHeardOn entityType="artist" entitySlug="gatecreeper" />)
    await waitFor(() => expect(mockApiRequest).toHaveBeenCalled())
    await Promise.resolve()
    expect(screen.queryByRole('heading')).toBeNull()
  })

  it.each([
    ['disabled', 'gatecreeper', false],
    ['without a slug', '', true],
  ])('reads nothing when %s', (_, slug, enabled) => {
    renderWithProviders(<AsHeardOn entityType="artist" entitySlug={slug} enabled={enabled} />)
    expect(mockApiRequest).not.toHaveBeenCalled()
  })

  describe('short list', () => {
    function radioShows(from: number, to: number, total: number): RadioAsHeardOnResponse {
      const [base] = response().stations
      const stations = Array.from({ length: to - from + 1 }, (_, i) => ({
        ...base,
        show_id: from + i,
        show_name: `Program ${from + i}`,
        show_slug: `program-${from + i}`,
      }))
      return { stations, count: stations.length, total }
    }
    type Answer = RadioAsHeardOnResponse | Error | Promise<RadioAsHeardOnResponse>
    /** Answers by "limit:offset"; a list of answers is used up in order. */
    function serve(pages: Record<string, Answer | Answer[]>) {
      mockApiRequest.mockImplementation(async (url: string) => {
        const search = new URL(url, 'http://test.local').searchParams
        const page = pages[`${search.get('limit')}:${search.get('offset') ?? '0'}`]
        const answer = Array.isArray(page) ? page.shift() : page
        if (!answer) throw new Error(`unexpected read ${url}`)
        if (answer instanceof Error) throw answer
        return answer
      })
    }
    const shownNames = () =>
      screen.getAllByText(/^Program \d+$/).map(name => name.textContent)
    const renderList = () =>
      renderWithProviders(<AsHeardOn entityType="artist" entitySlug="gatecreeper" />)
    /** Read off the elements, not by role: see buttonsNamed. */
    const control = (name: string) =>
      waitFor(() => {
        const found = buttonsNamed(document, name)
        expect(found).toHaveLength(1)
        return found[0]
      })
    const programLink = (n: number) => screen.getByText(`Program ${n}`).closest('a')

    it('shows ten rows and the server total, and no control when that is all', async () => {
      serve({ '10:0': radioShows(1, 10, 10) })
      renderList()
      await screen.findByText('Program 10')
      expect(screen.getByRole('heading', { name: 'As heard on 10' })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /Show/ })).toBeNull()
    })

    it('opens a list of 100 or fewer whole, on the tap, and leaves no control', async () => {
      const user = userEvent.setup()
      serve({ '10:0': radioShows(1, 10, 34), '100:0': radioShows(1, 34, 34) })
      renderList()
      const showAll = await screen.findByRole('button', { name: 'Show all 34 radio shows →' })
      expect(screen.getByRole('heading', { name: 'As heard on 34' })).toBeInTheDocument()
      expect(shownNames()).toHaveLength(10)
      expect(mockApiRequest).toHaveBeenCalledTimes(1)

      await user.click(showAll)
      await screen.findByText('Program 34')
      expect(shownNames()).toHaveLength(34)
      expect(screen.queryByRole('button', { name: /Show/ })).toBeNull()
      expect(screen.queryByText(/^Showing/)).toBeNull()
      expect(programLink(11)).toHaveFocus()
    })

    it('pages past 100, dropping a repeated show, with the count line and the next size', async () => {
      const user = userEvent.setup()
      serve({
        '10:0': radioShows(1, 10, 143),
        '100:0': radioShows(1, 100, 143),
        '100:100': radioShows(100, 142, 143),
      })
      renderList()
      await user.click(await control('Show all 143 radio shows →'))
      await screen.findByText('Showing 100 of 143 radio shows')
      await user.click(await control('Show next 43 →'))
      await screen.findByText('Program 142')
      expect(shownNames()).toHaveLength(142)
      expect(screen.queryByText(/Show next/)).toBeNull()
      expect(programLink(101)).toHaveFocus()
    })

    it('puts a spinner in the control, still focused, while the rest loads', async () => {
      const user = userEvent.setup()
      let arrive = (_: RadioAsHeardOnResponse) => {}
      serve({
        '10:0': radioShows(1, 10, 34),
        '100:0': new Promise<RadioAsHeardOnResponse>(resolve => { arrive = resolve }),
      })
      renderList()
      await user.click(await control('Show all 34 radio shows →'))
      const loading = await screen.findByRole('button', { name: 'Loading radio shows' })
      expect(loading).toHaveFocus()
      expect(loading.querySelector('.animate-spin')).not.toBeNull()
      expect(screen.queryByText(/Show all/)).toBeNull()
      expect(shownNames()).toHaveLength(10)
      await user.click(loading)
      expect(mockApiRequest).toHaveBeenCalledTimes(2)

      arrive(radioShows(1, 34, 34))
      await screen.findByText('Program 34')
    })

    it('leaves focus where the visitor moved it while the rest loaded', async () => {
      const user = userEvent.setup()
      let arrive = (_: RadioAsHeardOnResponse) => {}
      serve({
        '10:0': radioShows(1, 10, 34),
        '100:0': new Promise<RadioAsHeardOnResponse>(resolve => { arrive = resolve }),
      })
      renderList()
      await user.click(await control('Show all 34 radio shows →'))
      programLink(3)!.focus()
      arrive(radioShows(1, 34, 34))
      await screen.findByText('Program 34')
      expect(programLink(3)).toHaveFocus()
    })

    it('puts the control back after a failed open, and a tap tries again with the spinner', async () => {
      const user = userEvent.setup()
      let arrive = (_: RadioAsHeardOnResponse) => {}
      serve({
        '10:0': radioShows(1, 10, 34),
        '100:0': [
          new Error('500'),
          new Promise<RadioAsHeardOnResponse>(resolve => { arrive = resolve }),
        ],
      })
      renderList()
      await user.click(await control('Show all 34 radio shows →'))
      // One element is both what is seen and what is announced.
      const line = await screen.findByText("Couldn't load. Try again.")
      expect(line).toHaveRole('status')
      expect(line).not.toHaveClass('sr-only')
      expect(shownNames()).toHaveLength(10)

      await user.click(await control('Show all 34 radio shows →'))
      await control('Loading radio shows')
      expect(screen.getByRole('status')).toBeEmptyDOMElement()
      arrive(radioShows(1, 34, 34))
      await screen.findByText('Program 34')
      expect(programLink(11)).toHaveFocus()
      expect(screen.queryByText(/Couldn't load/)).toBeNull()
    })

    it('says so when a next page fails, keeps the rows and the control', async () => {
      const user = userEvent.setup()
      serve({
        '10:0': radioShows(1, 10, 143),
        '100:0': radioShows(1, 100, 143),
        '100:100': new Error('500'),
      })
      renderList()
      await user.click(await control('Show all 143 radio shows →'))
      await user.click(await control('Show next 43 →'))
      expect(
        await screen.findByText("Couldn't load. Try again.")
      ).toHaveAttribute('role', 'status')
      expect(shownNames()).toHaveLength(100)
      expect(await control('Show next 43 →')).toHaveFocus()
    })
  })
})
