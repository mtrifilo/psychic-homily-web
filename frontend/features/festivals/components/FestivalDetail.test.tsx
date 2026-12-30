import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderToString } from 'react-dom/server'
import { renderWithProviders } from '@/test/utils'
import type { FestivalArtist, FestivalDetail as FestivalDetailType } from '../types'

// next/link
vi.mock('next/link', () => ({
  default: ({
    href,
    children,
    ...rest
  }: {
    href: string
    children: React.ReactNode
  }) => (
    <a href={href} {...rest}>
      {children}
    </a>
  ),
}))

// Data hooks (festival detail + its lineup/venue/series companions)
const mockUseFestival = vi.fn()
const mockUseFestivalArtists = vi.fn()
const mockUseFestivalVenues = vi.fn()
const mockUseFestivals = vi.fn()
vi.mock('../hooks/useFestivals', () => ({
  useFestival: (opts: unknown) => mockUseFestival(opts),
  useFestivalArtists: (opts: unknown) => mockUseFestivalArtists(opts),
  useFestivalVenues: (opts: unknown) => mockUseFestivalVenues(opts),
  useFestivals: (opts: unknown) => mockUseFestivals(opts),
}))

const mockUseIsAuthenticated = vi.fn()
vi.mock('@/features/auth', () => ({
  useIsAuthenticated: () => mockUseIsAuthenticated(),
}))

// Heavy intelligence children get their own coverage; stub here to stay focused.
vi.mock('./FestivalLineup', () => ({
  FestivalLineup: ({
    artists,
    multiDay,
    lineupOrder,
    cancelledDays = [],
    editionCancelled,
    ended,
  }: {
    artists: unknown[]
    multiDay?: boolean
    lineupOrder?: string
    cancelledDays?: { day_date: string }[]
    editionCancelled?: boolean
    ended?: boolean
  }) => (
    <div
      data-testid="festival-lineup"
      data-order={lineupOrder}
      data-days={multiDay}
      data-cancelled-days={cancelledDays.map((day) => day.day_date).join(' ')}
      data-edition-cancelled={editionCancelled}
      data-ended={ended}
    >Lineup ({artists.length})</div>
  ),
}))
vi.mock('./SimilarFestivals', () => ({
  SimilarFestivals: () => <div data-testid="similar-festivals" />,
}))
vi.mock('./SeriesHistory', () => ({
  SeriesHistory: () => <div data-testid="series-history" />,
}))

vi.mock('@/features/collections', () => ({
  EntityCollections: () => <div data-testid="entity-collections" />,
}))

vi.mock('@/features/contributions', () => ({
  EntityEditDrawer: ({ open }: { open: boolean }) =>
    open ? <div data-testid="edit-drawer">Edit Drawer</div> : null,
  EntitySaveSuccessBanner: ({ visible }: { visible: boolean }) =>
    visible ? <div data-testid="save-banner">Saved</div> : null,
  useEntitySaveSuccessBanner: () => ({
    isVisible: false,
    handleSaveSuccess: vi.fn(),
  }),
  AttributionLine: (): null => null,
  ReportEntityDialog: ({ open }: { open: boolean }) =>
    open ? <div data-testid="report-dialog" /> : null,
}))

vi.mock('@/features/comments', () => ({
  CommentThread: () => <div data-testid="comment-thread" />,
}))

vi.mock('@/features/tags', () => ({
  EntityTagList: () => <div data-testid="entity-tag-list" />,
  AddTagDialog: (): null => null,
}))

vi.mock('@/components/shared', async () => ({
  YearStrip: (await import('@/components/shared/YearStrip')).YearStrip,
  EntityDetailContainer: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="entity-detail-container">{children}</div>
  ),
  EntityDetailLayout: ({
    children,
    sidebar,
    header,
    fallback,
  }: {
    children: React.ReactNode
    sidebar: React.ReactNode
    header: React.ReactNode
    fallback: { href: string; label: string }
  }) => (
    <div data-testid="entity-layout">
      <a href={fallback.href}>{fallback.label}</a>
      <div data-testid="header-slot">{header}</div>
      <div data-testid="sidebar-slot">{sidebar}</div>
      <div data-testid="content-slot">{children}</div>
    </div>
  ),
  EntityHeader: ({
    title,
    subtitle,
    actions,
  }: {
    title: string
    subtitle?: React.ReactNode
    actions?: React.ReactNode
  }) => (
    <div data-testid="entity-header">
      <h1>{title}</h1>
      {subtitle && <div data-testid="subtitle">{subtitle}</div>}
      {actions && <div data-testid="header-actions">{actions}</div>}
    </div>
  ),
  SocialLinks: () => <div data-testid="social-links" />,
  FollowButton: () => <button data-testid="follow-button">Follow</button>,
  AddToCollectionButton: () => (
    <button data-testid="add-to-collection">Add</button>
  ),
  RevisionHistory: () => <div data-testid="revision-history" />,
  BracketLink: ({ label, onClick }: { label: string; onClick?: () => void }) => (
    <button onClick={onClick} data-testid={`bracket-${label}`}>
      [{label}]
    </button>
  ),
  SectionHeader: ({ title }: { title: string }) => <h3>{title}</h3>,
  StatsList: ({ items }: { items: { label: string; value: React.ReactNode }[] }) => (
    <dl data-testid="stats-list">
      {items.map((i) => (
        <div key={i.label}>
          <dt>{i.label}</dt>
          <dd>{i.value}</dd>
        </div>
      ))}
    </dl>
  ),
}))

import { FestivalDetail } from './FestivalDetail'

function makeFestival(
  overrides: Partial<FestivalDetailType> = {}
): FestivalDetailType {
  return {
    id: 1,
    name: 'FORM Arcosanti',
    slug: 'form-arcosanti-2025',
    series_slug: 'form-arcosanti',
    edition_year: 2025,
    description: null,
    location_name: 'Arcosanti',
    city: 'Mayer',
    state: 'AZ',
    country: 'US',
    start_date: '2025-05-09',
    end_date: '2025-05-11',
    website: null,
    ticket_url: null,
    flyer_url: null,
    status: 'confirmed',
    social: null,
    cancelled_source_url: null,
    lineup_order: 'source',
    artist_count: 12,
    venue_count: 1,
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    ...overrides,
  }
}

describe('FestivalDetail', () => {
  // No test may leak a configured partner ID into the cases that assert a
  // withheld ticket link.
  afterEach(() => {
    delete process.env.NEXT_PUBLIC_IMPACT_PARTNER_ID
  })

  beforeEach(() => {
    vi.clearAllMocks()
    mockUseIsAuthenticated.mockReturnValue({
      user: null,
      isAuthenticated: false,
      isLoading: false,
    })
    mockUseFestivalArtists.mockReturnValue({ data: { artists: [] }, isLoading: false })
    mockUseFestivalVenues.mockReturnValue({ data: { venues: [] }, isLoading: false })
    mockUseFestivals.mockReturnValue({ data: { festivals: [] } })
  })

  it('shows a loading spinner while the festival is fetching', () => {
    mockUseFestival.mockReturnValue({ data: undefined, isLoading: true, error: null })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)
    expect(document.querySelector('.animate-spin')).toBeInTheDocument()
  })

  it('renders a 404 message for a not-found error', () => {
    mockUseFestival.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new Error('festival not found'),
    })
    renderWithProviders(<FestivalDetail idOrSlug="missing" renderedAt="2025-06-01T12:00:00Z" />)
    expect(screen.getByText('Festival Not Found')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Back to Festivals' })).toHaveAttribute(
      'href',
      '/festivals'
    )
  })

  it('renders a generic error message for non-404 errors', () => {
    mockUseFestival.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new Error('server exploded'),
    })
    renderWithProviders(<FestivalDetail idOrSlug="boom" renderedAt="2025-06-01T12:00:00Z" />)
    expect(screen.getByText('Error Loading Festival')).toBeInTheDocument()
    expect(screen.getByText('server exploded')).toBeInTheDocument()
  })

  it('renders the header, stats, and lineup when the festival loads', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival(),
      isLoading: false,
      error: null,
    })
    mockUseFestivalArtists.mockReturnValue({
      data: { artists: [{ id: 1, day_date: null }] },
      isLoading: false,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(
      screen.getByRole('heading', { name: 'FORM Arcosanti' })
    ).toBeInTheDocument()
    expect(screen.getByText('Confirmed')).toBeInTheDocument()
    expect(screen.getByText('May 9–11, 2025')).toBeInTheDocument()
    expect(screen.getByTestId('festival-lineup')).toHaveTextContent('Lineup (1)')
    expect(screen.getByTestId('festival-lineup')).toHaveAttribute('data-order', 'source')
  })

  it.each([
    [2, 'true'],
    [3, 'false'],
  ])('with two acts dated and %i not, day headings are %s', (undated, expected) => {
    mockUseFestival.mockReturnValue({ data: makeFestival(), isLoading: false, error: null })
    const days = ['2025-05-09', '2025-05-10', ...Array(undated).fill(null)]
    mockUseFestivalArtists.mockReturnValue({
      data: { artists: days.map((day_date, i) => ({ id: i, artist_id: i, day_date })) },
      isLoading: false,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)
    expect(screen.getByTestId('festival-lineup')).toHaveAttribute('data-days', expected)
  })

  describe('cancellations', () => {
    const source = 'https://example.com/news'
    const day = (date: string, source_url = source) => ({ day_date: date, source_url })
    const stats = () =>
      within(screen.getByTestId('stats-list'))
        .getAllByRole('term')
        .map((term) => `${term.textContent} ${term.nextElementSibling?.textContent}`)

    function renderFestival(
      festival: Parameters<typeof makeFestival>[0],
      acts: Partial<FestivalArtist>[] = []
    ) {
      mockUseFestival.mockReturnValue({ data: makeFestival(festival), isLoading: false, error: null })
      mockUseFestivalArtists.mockReturnValue({ data: { artists: acts }, isLoading: false })
      renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)
    }
    const lineup = () => screen.getByTestId('festival-lineup')

    it.each([[undefined], [[]]])('shows no notice with cancelled days %j', (cancelled_days) => {
      renderFestival({ status: 'completed', cancelled_days })
      expect(screen.queryByTestId('cancellation-notice')).not.toBeInTheDocument()
      expect(stats()).toEqual(['Artists 12', 'Venues 1'])
    })

    it.each([
      ['completed', ['Artists 12', 'Played 1', 'Venues 1']],
      ['confirmed', ['Artists 12', 'Venues 1']],
    ])('names the cancelled days of a %s edition', (status, expected) => {
      renderFestival(
        {
          status,
          cancelled_days: [day('2025-05-10'), day('2025-05-11')],
        },
        [
          { id: 1, artist_id: 1, day_date: '2025-05-10', cancelled: true },
          { id: 2, artist_id: 2, day_date: '2025-05-09', cancelled: false },
        ]
      )
      const notice = screen.getByTestId('cancellation-notice')
      expect(notice).toHaveTextContent(
        'Two of the three days were cancelledSaturday and Sunday did not take place. ' +
          'The acts announced for those days are kept below and marked. Source'
      )
      expect(within(notice).getByRole('link')).toHaveAttribute('href', source)
      expect(stats()).toEqual(expected)
      expect(lineup()).toHaveAttribute('data-cancelled-days', '2025-05-10 2025-05-11')
      expect(lineup()).toHaveAttribute('data-edition-cancelled', 'false')
    })

    it('does not say who played while an act may belong to the cancelled day', () => {
      renderFestival({ status: 'completed', cancelled_days: [day('2025-05-10')] }, [
        { id: 1, artist_id: 1, day_date: '2025-05-09', cancelled: false },
        { id: 2, artist_id: 2, day_date: null, cancelled: false },
      ])
      expect(stats()).toEqual(['Artists 12', 'Venues 1'])
    })

    it('says an edition did not take place, how many acts were announced, and who says so', () => {
      renderFestival(
        {
          status: 'cancelled',
          cancelled_source_url: source,
          cancelled_days: [day('2025-05-10')],
          artist_count: 1,
        },
        [
          { id: 1, artist_id: 1, day_date: '2025-05-09' },
          { id: 2, artist_id: 1, day_date: '2025-05-10' },
          { id: 3, artist_id: null, artist_name: 'Jane Doe', text_only: true, day_date: null },
        ]
      )
      const notice = screen.getByTestId('cancellation-notice')
      expect(notice).toHaveTextContent(
        'This edition did not take placeTwo acts had been announced before it was called off. ' +
          'They are kept below as announced. Source'
      )
      expect(within(notice).getByRole('link')).toHaveAttribute('href', source)
      expect(stats()).toEqual(['Announced 2', 'Played 0', 'Venues 1'])
      expect(lineup()).toHaveAttribute('data-edition-cancelled', 'true')
    })

    it.each([
      [true, /12 acts had been announced .* kept below as announced\.$/],
      [false, /^This edition did not take place$/],
    ])('points to the acts below only if they can appear (loading %s)', (isLoading, text) => {
      mockUseFestival.mockReturnValue({
        data: makeFestival({ status: 'cancelled' }), isLoading: false, error: null,
      })
      mockUseFestivalArtists.mockReturnValue({ data: undefined, isLoading })
      renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)
      expect(screen.getByTestId('cancellation-notice')).toHaveTextContent(text)
      expect(stats()).toEqual(['Announced 12', 'Played 0', 'Venues 1'])
    })

    it('shows no lineup when it could not be read, though a day was cancelled', () => {
      mockUseFestival.mockReturnValue({
        data: makeFestival({ status: 'completed', cancelled_days: [day('2025-05-10')] }),
        isLoading: false,
        error: null,
      })
      mockUseFestivalArtists.mockReturnValue({ data: undefined, isLoading: false })
      renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)
      expect(screen.getByTestId('cancellation-notice')).toBeInTheDocument()
      expect(screen.queryByTestId('festival-lineup')).not.toBeInTheDocument()
      expect(stats()).toEqual(['Artists 12', 'Venues 1'])
    })

    // The dates end on May 11, 2025, in Arizona (UTC-7).
    describe('a cancelled edition around its last day', () => {
      const lastEvening = '2025-05-12T06:59:00Z'
      const dayAfter = '2025-05-12T07:00:00Z'
      const upcoming = /^This edition is cancelled12 acts had been announced/
      const over = /^This edition did not take place12 acts had been announced/
      const page = (renderedAt: string) => (
        <FestivalDetail idOrSlug="form-arcosanti" renderedAt={renderedAt} />
      )
      const notice = () => screen.getByTestId('cancellation-notice')

      beforeEach(() => {
        vi.useFakeTimers({ toFake: ['Date'] })
        mockUseFestival.mockReturnValue({
          data: makeFestival({ status: 'cancelled' }), isLoading: false, error: null,
        })
        mockUseFestivalArtists.mockReturnValue({
          data: { artists: Array.from({ length: 12 }, (_, i) => ({ id: i, artist_id: i, day_date: null })), count: 12 },
          isLoading: false,
        })
      })
      afterEach(() => {
        vi.useRealTimers()
      })

      it('is cancelled until the day ends there, and says nothing yet about who played', () => {
        vi.setSystemTime(lastEvening)
        renderWithProviders(page(lastEvening))
        expect(notice()).toHaveTextContent(upcoming)
        expect(stats()).toEqual(['Announced 12', 'Venues 1'])
        expect(lineup()).toHaveAttribute('data-ended', 'false')
      })

      it('did not take place from the next day on', () => {
        vi.setSystemTime(dayAfter)
        renderWithProviders(page(dayAfter))
        expect(notice()).toHaveTextContent(over)
        expect(stats()).toEqual(['Announced 12', 'Played 0', 'Venues 1'])
        expect(lineup()).toHaveAttribute('data-ended', 'true')
      })

      it('flips when HTML cached before the last day ended is opened after it', () => {
        vi.setSystemTime(dayAfter)
        const client = new QueryClient()
        const app = <QueryClientProvider client={client}>{page(lastEvening)}</QueryClientProvider>
        const container = document.createElement('div')
        document.body.appendChild(container)
        container.innerHTML = renderToString(app)
        expect(within(container).getByTestId('cancellation-notice')).toHaveTextContent(upcoming)

        const recoverable = vi.fn()
        const { unmount } = render(app, { container, hydrate: true, onRecoverableError: recoverable })
        expect(notice()).toHaveTextContent(over)
        expect(recoverable).not.toHaveBeenCalled()
        unmount()
        container.remove()
      })
    })

    it('shows a cancelled edition stored with no source and no acts', () => {
      renderFestival({ status: 'cancelled', cancelled_source_url: null })
      expect(stats()).toEqual(['Played 0', 'Venues 1'])
      const notice = screen.getByTestId('cancellation-notice')
      expect(notice).toHaveTextContent(/^This edition did not take place$/)
      expect(within(notice).queryByRole('link')).not.toBeInTheDocument()
    })
  })

  describe('year strip', () => {
    // The page's own year is 2025, with 12 acts.
    function renderWithEditions(years: number[]) {
      mockUseFestival.mockReturnValue({
        data: makeFestival(),
        isLoading: false,
        error: null,
      })
      mockUseFestivals.mockReturnValue({
        data: {
          festivals: years.map((year) => ({
            id: year === 2025 ? 1 : year,
            slug: `form-arcosanti-${year}`,
            series_slug: 'form-arcosanti',
            edition_year: year,
            artist_count: year - 2000,
          })),
        },
      })
      renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti-2025" renderedAt="2025-06-01T12:00:00Z" />)
    }

    it('shows no strip when one year is stored', () => {
      renderWithEditions([2025])
      expect(screen.queryByTestId('year-strip')).not.toBeInTheDocument()
    })

    it('links both years of a two-year festival, newest first', () => {
      renderWithEditions([2024, 2025])
      const strip = screen.getByRole('navigation', { name: 'Festival years' })
      const links = within(strip).getAllByRole('link')
      expect(links.map((a) => a.getAttribute('href'))).toEqual([
        '/festivals/form-arcosanti-2025',
        '/festivals/form-arcosanti-2024',
      ])
      expect(links[0]).toHaveAccessibleName('2025 (12)')
      expect(links[0]).toHaveAttribute('aria-current', 'page')
      expect(links[1]).not.toHaveAttribute('aria-current')
      expect(within(strip).getByText('Years')).toBeInTheDocument()
    })

    it('keeps every year past eight as a real link, folded from sm up', () => {
      const years = Array.from({ length: 15 }, (_, i) => 2026 - i)
      renderWithEditions(years)
      const strip = screen.getByRole('navigation', { name: 'Festival years' })
      const links = within(strip).getAllByRole('link')
      expect(links.map((a) => a.getAttribute('href'))).toEqual(
        years.map((year) => `/festivals/form-arcosanti-${year}`)
      )
      const folded = links.filter((a) =>
        a.closest('li')?.classList.contains('sm:hidden')
      )
      expect(folded).toHaveLength(7)
      expect(within(strip).getByRole('button', { name: /older/ })).toBeInTheDocument()
    })
  })

  it('mounts the comment thread only while discussions are switched on', () => {
    mockUseFestival.mockReturnValue({ data: makeFestival(), isLoading: false, error: null })
    mockUseFestivalArtists.mockReturnValue({ data: { artists: [] }, isLoading: false })

    const { unmount } = renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)
    expect(screen.getByTestId('comment-thread')).toBeInTheDocument()
    unmount()

    vi.stubEnv('NEXT_PUBLIC_DISCUSSIONS_ENABLED', '')
    try {
      renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)
      expect(screen.getByTestId('revision-history')).toBeInTheDocument()
      expect(screen.queryByTestId('comment-thread')).toBeNull()
    } finally {
      vi.unstubAllEnvs()
    }
  })

  // The website column is read through the same gate SocialLinks applies to it,
  // which is what makes a scheme-less value absolute instead of a relative href
  // resolving under /festivals/.
  it('resolves a scheme-less website to an absolute URL', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival({ website: 'formarcosanti.com', ticket_url: null }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(
      screen.getByRole('link', { name: 'Official Website' })
    ).toHaveAttribute('href', 'https://formarcosanti.com')
  })

  it('renders no website anchor for a value that is not a URL', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival({ website: 'javascript:alert(1)', ticket_url: null }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(screen.queryByRole('link', { name: 'Official Website' })).toBeNull()
  })

  it('renders the website link, and names the ticket vendor unlinked', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival({
        website: 'https://form.com',
        ticket_url: 'https://tickets.com',
      }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(
      screen.getByRole('link', { name: 'Official Website' })
    ).toHaveAttribute('href', 'https://form.com')
    // THE PAID-REFERRAL RULE. A festival states no price, so it has no
    // free-admission exemption: with no partner ID the vendor is named and the
    // anchor is withheld.
    expect(screen.queryByRole('link', { name: 'Buy Tickets' })).toBeNull()
    expect(screen.getByTestId('festival-ticket-vendor')).toHaveTextContent(
      'tickets.com'
    )
  })

  // Affiliate tagging is a config flip: the festival ticket link reads the same
  // vendor table as the show page's, and a partner ID reaches both surfaces.
  it('tags a configured vendor and qualifies the paid link', () => {
    process.env.NEXT_PUBLIC_IMPACT_PARTNER_ID = '1234567'
    mockUseFestival.mockReturnValue({
      data: makeFestival({ ticket_url: 'https://www.ticketweb.com/event/2' }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    const buy = screen.getByRole('link', { name: 'Buy Tickets' })
    expect(buy).toHaveAttribute(
      'href',
      'https://www.ticketweb.com/event/2?irmp=1234567'
    )
    expect(buy).toHaveAttribute('rel', 'noopener noreferrer sponsored')
    expect(buy).toHaveAttribute('data-visitor-action', 'ticket_click')
  })

  // The show page repairs a scheme-less ticket url; this surface had no repair
  // at all, so the value shipped as a relative href that navigated under
  // /festivals/ and could never be tagged.
  it('repairs a scheme-less ticket url instead of rendering it relative', () => {
    process.env.NEXT_PUBLIC_IMPACT_PARTNER_ID = '1234567'
    mockUseFestival.mockReturnValue({
      data: makeFestival({ ticket_url: 'ticketweb.com/event/1' }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(screen.getByRole('link', { name: 'Buy Tickets' })).toHaveAttribute(
      'href',
      'https://ticketweb.com/event/1?irmp=1234567'
    )
  })

  // A whitespace-only ticket_url is storable (the column is validated for
  // length only). Gating the section on the raw value while gating the anchor
  // on the resolved one renders a Links heading over nothing.
  it('renders no Links section for a whitespace-only ticket url', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival({ ticket_url: '   ', website: null }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(screen.queryByRole('heading', { name: 'Links' })).toBeNull()
    expect(screen.queryByRole('link', { name: 'Buy Tickets' })).toBeNull()
    expect(screen.queryByTestId('festival-ticket-vendor')).toBeNull()
  })

  // Non-empty and refused. The festival social wrapper is free-form JSONB, so
  // this is also the case where a key that is not a platform reaches the gate.
  it('renders no Links section when every social value is off-platform', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival({
        website: null,
        ticket_url: null,
        social: {
          instagram: 'https://instagram.com.evil.test/form',
          spotify: 'https://spotify-account-verify.evil.test/',
        },
      }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(screen.queryByRole('heading', { name: 'Links' })).toBeNull()
  })

  it('renders the Links section for a conforming social value', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival({
        website: null,
        ticket_url: null,
        social: { instagram: 'https://instagram.com/formarcosanti' },
      }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(screen.getByRole('heading', { name: 'Links' })).toBeTruthy()
  })

  // The gate and the anchor read the same value: gating the section on the raw
  // column while rendering a trimmed one (or the reverse) yields either a
  // heading over nothing or an href="   " that reopens the current page.
  it('renders no website anchor for a whitespace-only website', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival({
        website: '   ',
        ticket_url: 'https://tickets.example/1',
      }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(screen.getByTestId('festival-ticket-vendor')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Official Website' })).toBeNull()
  })

  // A planted tag credits somebody else, so this build never appends ours and
  // the click is not paid for: the anchor is withheld even on a configured
  // vendor.
  it('withholds the anchor for a planted tag on a configured vendor', () => {
    process.env.NEXT_PUBLIC_IMPACT_PARTNER_ID = '1234567'
    mockUseFestival.mockReturnValue({
      data: makeFestival({
        ticket_url: 'https://www.ticketweb.com/event/2?irmp=9999999',
      }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(screen.queryByRole('link', { name: 'Buy Tickets' })).toBeNull()
    expect(screen.getByTestId('festival-ticket-vendor')).toHaveTextContent(
      'TicketWeb'
    )
  })

  // A script-bearing value survives `repairTicketUrl` as the absolute-looking
  // `https://javascript:alert(1)`, which names no host. Asserted with a partner
  // ID configured, because without one NO value renders an anchor and the
  // assertion would hold for the wrong reason.
  it('renders neither a href nor a vendor name for a script-bearing value', () => {
    process.env.NEXT_PUBLIC_IMPACT_PARTNER_ID = '1234567'
    mockUseFestival.mockReturnValue({
      data: makeFestival({ ticket_url: 'javascript:alert(1)', website: null }),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(screen.queryByRole('link', { name: 'Buy Tickets' })).toBeNull()
    expect(screen.queryByTestId('festival-ticket-vendor')).toBeNull()
    expect(screen.queryByRole('heading', { name: 'Links' })).toBeNull()
  })

  it('renders the venues section with venue links', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival(),
      isLoading: false,
      error: null,
    })
    mockUseFestivalVenues.mockReturnValue({
      data: {
        venues: [
          {
            id: 1,
            venue_id: 5,
            venue_name: 'The Venue',
            venue_slug: 'the-venue',
            city: 'Phoenix',
            state: 'AZ',
            is_primary: true,
          },
        ],
      },
      isLoading: false,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)

    expect(screen.getByRole('heading', { name: 'Venues' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'The Venue' })).toHaveAttribute(
      'href',
      '/venues/the-venue'
    )
    expect(screen.getByText('Primary')).toBeInTheDocument()
  })

  it('hides contribution affordances for anonymous visitors', () => {
    mockUseFestival.mockReturnValue({
      data: makeFestival(),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)
    expect(screen.queryByTestId('bracket-Report')).not.toBeInTheDocument()
    expect(screen.queryByTestId('bracket-Edit')).not.toBeInTheDocument()
  })

  it('shows an Edit affordance for trusted contributors', () => {
    mockUseIsAuthenticated.mockReturnValue({
      user: { is_admin: false, user_tier: 'trusted_contributor' },
      isAuthenticated: true,
      isLoading: false,
    })
    mockUseFestival.mockReturnValue({
      data: makeFestival(),
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalDetail idOrSlug="form-arcosanti" renderedAt="2025-06-01T12:00:00Z" />)
    expect(screen.getByTestId('bracket-Edit')).toBeInTheDocument()
  })
})
