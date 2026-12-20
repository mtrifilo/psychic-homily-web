import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { MAX_STATION_PREVIEW_SLUGS } from '@/features/radio/api'
import type { RadioStationPreview } from '@/features/radio/types'
import { LatestRadioShows } from './LatestRadioShows'

vi.mock('next/link', () => ({
  default: ({ href, children, ...props }: { href: string; children: React.ReactNode; [key: string]: unknown }) => (
    <a href={href} {...props}>{children}</a>
  ),
}))

const useStationPreviews = vi.fn()

// The setup file's IntersectionObserver never intersects, so the section here
// stays short of the viewport and its read is disabled; this mock stands in
// for whatever the query cache would return. LatestRadioShows.requests.test
// covers when the request is made and the per-station statuses.
vi.mock('@/features/radio/hooks', () => ({
  useStationPreviews: (...args: unknown[]) => useStationPreviews(...args),
}))

const SLUGS = ['kexp', 'wfmu', 'nts-radio']

/** Answers the previews read with every station `ok`: each station's latest
 *  episode from `episode` (none when it returns null) and, when `onAir` is
 *  given, a now-playing payload carrying its `on_air`. */
function mockPreviews({
  episode = () => null,
  onAir,
}: {
  episode?: (slug: string) => ReturnType<typeof episodeRow> | null
  onAir?: (slug: string) => boolean
}) {
  const stations = SLUGS.map(
    (slug): RadioStationPreview => ({
      slug,
      status: 'ok',
      latest_episode: episode(slug),
      latest_episode_status: 'ok',
      // Only the field the section reads.
      now_playing: onAir
        ? ({ on_air: onAir(slug) } as RadioStationPreview['now_playing'])
        : null,
      now_playing_status: onAir ? 'ok' : 'error',
    })
  )
  useStationPreviews.mockReturnValue({ data: { stations } })
}

const wfmuEpisodeOnly = (slug: string) => (slug === 'wfmu' ? episodeRow() : null)

function episodeRow(overrides: Record<string, unknown> = {}) {
  return {
    id: 1,
    title: null,
    air_date: '2026-07-03',
    starts_at: null,
    ends_at: null,
    play_count: 12,
    archive_url: null,
    show_id: 7,
    show_name: 'Strength Through Failure',
    show_slug: 'strength-through-failure',
    station_id: 3,
    station_name: 'WFMU',
    station_slug: 'wfmu',
    artist_preview: [
      { artist_name: 'Stereolab', artist_id: 1, artist_slug: 'stereolab' },
      { artist_name: 'Broadcast', artist_id: null, artist_slug: null },
      { artist_name: 'Pram', artist_id: null, artist_slug: null },
      { artist_name: 'Fourth Artist Never Shown', artist_id: null, artist_slug: null },
    ],
    ...overrides,
  }
}

beforeEach(() => {
  useStationPreviews.mockReset().mockReturnValue({ data: undefined })
})

describe('LatestRadioShows', () => {
  it('renders the section heading and a "Browse all stations" link to /radio', () => {
    render(<LatestRadioShows variant="cards" />)
    expect(
      screen.getByRole('heading', { name: /latest radio shows/i })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: /browse all stations/i })
    ).toHaveAttribute('href', '/radio')
  })

  it('renders the three editorial station cards deep-linked to their /radio station tabs', () => {
    render(<LatestRadioShows variant="cards" />)
    expect(screen.getByText('KEXP').closest('a')).toHaveAttribute('href', '/radio/kexp')
    expect(screen.getByText('WFMU').closest('a')).toHaveAttribute('href', '/radio/wfmu')
    expect(screen.getByText('NTS').closest('a')).toHaveAttribute('href', '/radio/nts-radio')
  })

  it("shows a station's real latest episode: show name + up to 3 preview artists", () => {
    mockPreviews({ episode: wfmuEpisodeOnly })
    render(<LatestRadioShows variant="cards" />)
    expect(screen.getByText('Strength Through Failure')).toBeInTheDocument()
    expect(screen.getByText('Stereolab · Broadcast · Pram')).toBeInTheDocument()
    expect(screen.queryByText(/Fourth Artist Never Shown/)).not.toBeInTheDocument()
  })

  it('degrades gracefully with no episode data: editorial shell only, no fictional content', () => {
    mockPreviews({})
    render(<LatestRadioShows variant="cards" />)
    // Editorial shells render (call sign + city + vibe), nothing invented.
    expect(screen.getByText('KEXP')).toBeInTheDocument()
    expect(screen.getByText('Seattle')).toBeInTheDocument()
    expect(screen.getByText('Eclectic host’s-choice')).toBeInTheDocument()
    // The old placeholder fictions must be gone.
    expect(screen.queryByText('Variety Mix')).not.toBeInTheDocument()
    expect(screen.queryByText('Wake and Bake')).not.toBeInTheDocument()
    expect(screen.queryByText('Charlie Bones')).not.toBeInTheDocument()
    expect(screen.queryByText(/Sleater-Kinney/)).not.toBeInTheDocument()
  })

  it('shows the live dot only for stations the now-playing endpoint reports on air', () => {
    mockPreviews({ onAir: slug => slug === 'kexp' })
    render(<LatestRadioShows variant="cards" />)
    expect(screen.getAllByText('live')).toHaveLength(1)
    expect(screen.getByText('live').closest('a')).toHaveAttribute('href', '/radio/kexp')
  })

  describe('card height does not depend on data', () => {
    // The data can arrive after the visitor has scrolled here, so every card
    // must lay out the same lines, with the same classes, in every state.
    function cardLines() {
      return ['KEXP', 'WFMU', 'NTS'].map(station => {
        const card = screen.getByRole('link', { name: new RegExp(`^${station} · `) })
        return Array.from(card.querySelectorAll(':scope > p'))
      })
    }
    const NBSP = '\u00a0'

    it('holds both data lines with a one-line placeholder before any data', () => {
      render(<LatestRadioShows variant="cards" />)
      for (const [show, , artists] of cardLines()) {
        for (const line of [show, artists]) {
          expect(line).toHaveClass('truncate')
          expect(line).toHaveAttribute('data-placeholder')
          expect(line.textContent).toBe(NBSP)
        }
      }
    })

    it('fills the same lines in place, keeping placeholders where a station has no data', () => {
      const { rerender } = render(<LatestRadioShows variant="cards" />)
      const shellClasses = cardLines().map(lines => lines.map(line => line.className))

      mockPreviews({ episode: wfmuEpisodeOnly, onAir: () => true })
      rerender(<LatestRadioShows variant="cards" />)

      const filled = cardLines()
      expect(filled.map(lines => lines.map(line => line.className))).toEqual(shellClasses)
      const [kexp, wfmu] = filled
      expect(wfmu[0]).toHaveTextContent('Strength Through Failure')
      expect(wfmu[2]).toHaveTextContent('Stereolab · Broadcast · Pram')
      expect(wfmu[0]).not.toHaveAttribute('data-placeholder')
      expect(wfmu[2]).not.toHaveAttribute('data-placeholder')
      expect(kexp[0].textContent).toBe(NBSP)
      expect(kexp[2].textContent).toBe(NBSP)
    })

    it('treats a blank show or artist name as missing, so the line keeps its placeholder', () => {
      mockPreviews({
        episode: () =>
          episodeRow({
            show_name: '   ',
            artist_preview: [{ artist_name: ' ', artist_id: null, artist_slug: null }],
          }),
      })
      render(<LatestRadioShows variant="cards" />)
      for (const [show, , artists] of cardLines()) {
        expect(show.textContent).toBe(NBSP)
        expect(artists.textContent).toBe(NBSP)
      }
      expect(
        screen.getByRole('link', { name: 'KEXP · Seattle. Open the station page.' })
      ).toBeInTheDocument()
    })

    it('keeps the header on one line, so a live badge can truncate the city but not wrap it', () => {
      mockPreviews({ onAir: () => true })
      render(<LatestRadioShows variant="cards" />)
      const card = screen.getByRole('link', { name: /^WFMU · / })
      const station = within(card).getByText('WFMU')
      const city = within(card).getByText('Jersey City')
      const badge = within(card).getByText('live')
      expect(station.parentElement).toHaveClass('min-w-0')
      expect(station).toHaveClass('shrink-0')
      expect(city).toHaveClass('truncate')
      expect(badge).toHaveClass('shrink-0')
    })

    it('keeps the placeholders when the previews read fails', () => {
      useStationPreviews.mockReturnValue({ data: undefined, error: new Error('500') })
      render(<LatestRadioShows variant="cards" />)
      for (const [show, , artists] of cardLines()) {
        expect(show).toHaveAttribute('data-placeholder')
        expect(artists).toHaveAttribute('data-placeholder')
      }
    })
  })

  it('shows no live dot while now-playing data is absent', () => {
    render(<LatestRadioShows variant="cards" />)
    expect(screen.queryByText('live')).not.toBeInTheDocument()
  })

  it('degrades to the editorial shell on a fetch ERROR (e.g. a refused slug list 422s)', () => {
    useStationPreviews.mockReturnValue({ data: undefined, error: new Error('422') })
    render(<LatestRadioShows variant="cards" />)
    expect(screen.getByText('KEXP')).toBeInTheDocument()
    expect(screen.getByText('Eclectic host’s-choice')).toBeInTheDocument()
    expect(screen.queryByText('live')).not.toBeInTheDocument()
  })

  it('restates live status and artists in the accessible name (aria-label replaces content)', () => {
    mockPreviews({ episode: wfmuEpisodeOnly, onAir: slug => slug === 'wfmu' })
    render(<LatestRadioShows variant="cards" />)
    expect(
      screen.getByRole('link', {
        name: 'WFMU · Jersey City — live now — latest: Strength Through Failure with Stereolab, Broadcast, Pram. Open the station page.',
      })
    ).toHaveAttribute('href', '/radio/wfmu')
  })

  describe('rows variant (signed-in home)', () => {
    function rowFor(name: RegExp) {
      return screen.getByRole('link', { name })
    }

    it('renders an "All stations" header link and three rows, no cards', () => {
      render(<LatestRadioShows variant="rows" />)
      expect(
        screen.getByRole('heading', { name: /latest radio shows/i })
      ).toBeInTheDocument()
      expect(screen.getByRole('link', { name: 'All stations →' })).toHaveAttribute(
        'href',
        '/radio'
      )
      expect(screen.queryByRole('link', { name: /browse all stations/i })).toBeNull()
      expect(screen.getAllByRole('listitem')).toHaveLength(3)
      expect(rowFor(/^KEXP, Seattle/)).toHaveAttribute('href', '/radio/kexp')
      expect(rowFor(/^WFMU, Jersey City/)).toHaveAttribute('href', '/radio/wfmu')
      expect(rowFor(/^NTS, London/)).toHaveAttribute('href', '/radio/nts-radio')
    })

    it('shows "station · show" over "city · live now" with a live dot when on air', () => {
      mockPreviews({ episode: wfmuEpisodeOnly, onAir: slug => slug === 'wfmu' })
      render(<LatestRadioShows variant="rows" />)
      const wfmu = rowFor(/^WFMU · Strength Through Failure/)
      expect(wfmu).toHaveTextContent('WFMU · Strength Through Failure')
      expect(wfmu).toHaveTextContent('Jersey City · live now')
      expect(wfmu.querySelector('[data-live]')).not.toBeNull()
      expect(rowFor(/^KEXP, Seattle/).querySelector('[data-live]')).toBeNull()
      // The name opens with the visible text in visual order (WCAG 2.5.3);
      // the artists the row does not show follow it.
      expect(screen.queryByText('Stereolab · Broadcast · Pram')).toBeNull()
      expect(wfmu).toHaveAccessibleName(
        'WFMU · Strength Through Failure, Jersey City · live now. Latest show: Strength Through Failure with Stereolab, Broadcast, Pram. Open the station page.'
      )
    })

    it('keeps the "Latest show" qualifier when the episode has no artists, and omits it with no episode', () => {
      mockPreviews({
        episode: slug => (slug === 'wfmu' ? episodeRow({ artist_preview: [] }) : null),
        onAir: () => true,
      })
      render(<LatestRadioShows variant="rows" />)
      expect(rowFor(/^WFMU · Strength Through Failure/)).toHaveAccessibleName(
        'WFMU · Strength Through Failure, Jersey City · live now. Latest show: Strength Through Failure. Open the station page.'
      )
      expect(rowFor(/^KEXP, Seattle/)).toHaveAccessibleName(
        'KEXP, Seattle · live now. Open the station page.'
      )
    })

    it('falls back to "city · vibe" off air and the call sign alone with no episode', () => {
      mockPreviews({})
      render(<LatestRadioShows variant="rows" />)
      const kexp = rowFor(/^KEXP, Seattle/)
      expect(kexp).toHaveTextContent(/^KEXP\s*Seattle · Eclectic host’s-choice$/)
      expect(kexp).toHaveAccessibleName(
        'KEXP, Seattle · Eclectic host’s-choice. Open the station page.'
      )
      expect(kexp).not.toHaveTextContent(/live now/)
      expect(kexp.querySelector('[data-live]')).toBeNull()
    })

    it('degrades to the editorial shell on a fetch ERROR', () => {
      useStationPreviews.mockReturnValue({ data: undefined, error: new Error('422') })
      render(<LatestRadioShows variant="rows" />)
      expect(rowFor(/^NTS, London/)).toHaveTextContent('London · Global, two live channels')
      expect(screen.queryByText(/live now/)).toBeNull()
    })
  })

  it('reads every station through one previews call, held back until near the viewport', () => {
    render(<LatestRadioShows variant="cards" />)
    expect(useStationPreviews).toHaveBeenCalledWith(SLUGS, { enabled: false })
  })

  it('lists no more stations than one previews request accepts', () => {
    render(<LatestRadioShows variant="cards" />)
    for (const [slugs] of useStationPreviews.mock.calls) {
      expect(slugs.length).toBeLessThanOrEqual(MAX_STATION_PREVIEW_SLUGS)
    }
    // A reminder, not a link to the server: the constant mirrors the server's
    // cap, and raising it here alone would not raise the server's.
    expect(MAX_STATION_PREVIEW_SLUGS).toBe(3)
  })
})
