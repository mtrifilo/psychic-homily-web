import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { HomeShowListView } from './HomeShowListView'
import type { HomeShowCitySelection } from '../hooks/useHomeShowCitySelection'

const mockUseUpcomingShows = vi.fn()
const mockUseShowSaveCountBatch = vi.fn()

vi.mock('../hooks/useShows', () => ({
  useUpcomingShows: (...args: unknown[]) => mockUseUpcomingShows(...args),
}))
vi.mock('../hooks/useSavedShows', async importOriginal => ({
  ...(await importOriginal<typeof import('../hooks/useSavedShows')>()),
  useShowSaveCountBatch: (...args: unknown[]) =>
    mockUseShowSaveCountBatch(...args),
}))
vi.mock('@/lib/hooks/common/usePrefetchRoutes', () => ({
  usePrefetchRoutes: () => undefined,
}))
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({
    user: { id: '42', is_admin: false },
    isAuthenticated: true,
    authStatus: 'authenticated',
  }),
}))
vi.mock('./ShowCard', () => ({
  ShowCard: ({
    show,
    saveReturnPath,
  }: {
    show: { id: number; title: string }
    saveReturnPath?: string
  }) => (
    <div data-testid="show-card" data-return-path={saveReturnPath}>
      {show.title}
    </div>
  ),
}))
vi.mock('./ShowRow', () => ({
  ShowRow: ({
    show,
    trailing,
  }: {
    show: { id: number; title: string }
    trailing: React.ReactNode
  }) => (
    <div data-testid="show-row">
      {show.title}
      {trailing}
    </div>
  ),
  ShowRowSaveButton: ({
    saveData,
    returnPath,
  }: {
    saveData?: { is_saved: boolean } | 'pending'
    returnPath?: string
  }) => (
    <span data-testid="row-heart" data-return-path={returnPath}>
      {saveData === 'pending' ? 'pending' : String(saveData?.is_saved)}
    </span>
  ),
}))
vi.mock('@/components/filters', () => ({
  CityFilters: ({ children }: { children?: React.ReactNode }) => (
    <div data-testid="city-filters">{children}</div>
  ),
}))
vi.mock('@/components/filters/SaveDefaultsButton', () => ({
  SaveDefaultsButton: () => <button>Save as default</button>,
}))

const phoenix = { city: 'Phoenix', state: 'AZ' }
const baseSelection: HomeShowCitySelection = {
  cities: [],
  favoriteCities: [],
  effectiveCities: [],
  source: 'none',
  isResolving: false,
  isSettled: true,
  geoAffordanceCity: null,
  selectionDiffersFromFavorites: false,
  onFilterChange: vi.fn(),
}
const selection = baseSelection

const soon = (days: number) =>
  new Date(Date.now() + days * 24 * 60 * 60 * 1000).toISOString()

const shows = [
  { id: 1, title: 'Saved one', event_date: soon(1) },
  { id: 2, title: 'Not saved', event_date: soon(2) },
]

function batch(entries: Record<string, { save_count: number; is_saved: boolean }>) {
  mockUseShowSaveCountBatch.mockReturnValue({
    data: entries,
    fetchStatus: 'idle',
  })
}

beforeEach(() => {
  mockUseUpcomingShows.mockReturnValue({
    data: { shows },
    isLoading: false,
    isFetching: false,
    error: null,
  })
  batch({
    '1': { save_count: 3, is_saved: true },
    '2': { save_count: 1, is_saved: false },
  })
})

describe('HomeShowListView', () => {
  it('renders every row by default', () => {
    render(<HomeShowListView selection={selection} />)

    expect(screen.getAllByTestId('show-card')).toHaveLength(2)
  })

  it('paints dense rows with the batch heart when asked for rows', () => {
    render(<HomeShowListView selection={selection} layout="rows" />)

    expect(screen.queryByTestId('show-card')).not.toBeInTheDocument()
    const rows = screen.getAllByTestId('show-row')
    expect(rows).toHaveLength(2)
    expect(screen.getAllByTestId('row-heart').map(h => h.textContent)).toEqual([
      'true',
      'false',
    ])
  })

  it.each([
    ['cards', 'show-card'],
    ['rows', 'row-heart'],
  ] as const)('sends a signed-out Save in %s to the show\'s own page', (layout, testId) => {
    mockUseUpcomingShows.mockReturnValue({
      data: { shows: [{ ...shows[0], slug: 'saved-one' }, shows[1]] },
      isLoading: false,
      isFetching: false,
      error: null,
    })
    render(<HomeShowListView selection={selection} layout={layout} />)

    expect(
      screen.getAllByTestId(testId).map(el => el.dataset.returnPath)
    ).toEqual(['/shows/saved-one', '/shows/2'])
  })

  it('keeps the filter bar at every width unless the caller owns a phone control', () => {
    const withCities: HomeShowCitySelection = {
      ...baseSelection,
      cities: [{ ...phoenix, count: 3 }],
    }
    const { unmount } = render(<HomeShowListView selection={withCities} />)
    expect(
      screen.getByTestId('city-filters').parentElement?.className
    ).not.toContain('hidden')
    unmount()

    render(
      <HomeShowListView selection={withCities} hideCityFiltersBelowMd />
    )
    const bar = screen.getByTestId('city-filters').parentElement
    expect(bar?.className).toContain('hidden')
    expect(bar?.className).toContain('md:block')
  })

  it('keeps the save-as-default offer and the geo notice on phones when the bar hides', () => {
    render(
      <HomeShowListView
        selection={{
          ...baseSelection,
          cities: [{ ...phoenix, count: 3 }],
          effectiveCities: [phoenix],
          source: 'user',
          selectionDiffersFromFavorites: true,
          geoAffordanceCity: phoenix,
        }}
        hideCityFiltersBelowMd
      />
    )

    const extras = screen.getByTestId('home-city-phone-extras')
    expect(extras.className).toContain('md:hidden')
    expect(
      within(extras).getByRole('button', { name: 'Save as default' })
    ).toBeInTheDocument()
    expect(within(extras).getByText(/from your location/)).toBeInTheDocument()
  })

  it('adds no phone extras when the bar stays at every width', () => {
    render(
      <HomeShowListView
        selection={{
          ...baseSelection,
          cities: [{ ...phoenix, count: 3 }],
          geoAffordanceCity: phoenix,
        }}
      />
    )

    expect(screen.queryByTestId('home-city-phone-extras')).not.toBeInTheDocument()
  })

  it('asks for only its rows when it is not excluding', () => {
    render(<HomeShowListView selection={selection} />)

    expect(mockUseUpcomingShows).toHaveBeenCalledWith(
      expect.objectContaining({ limit: 5 })
    )
  })

  it('drops the rows the viewer has saved, read from the batch it already makes', () => {
    render(<HomeShowListView selection={selection} excludeSaved />)

    expect(screen.queryByText('Saved one')).not.toBeInTheDocument()
    expect(screen.getByText('Not saved')).toBeInTheDocument()
    // The batch is keyed on every FETCHED row, so the exclusion is exact for
    // the page without a second read.
    expect(mockUseShowSaveCountBatch).toHaveBeenCalledWith(
      [1, 2],
      true,
      '42',
      true
    )
  })

  it('over-fetches by a constant headroom so the query key cannot churn', () => {
    render(<HomeShowListView selection={selection} excludeSaved rows={4} />)

    expect(mockUseUpcomingShows).toHaveBeenCalledWith(
      expect.objectContaining({ limit: 8 })
    )
  })

  it('waits for the batch rather than painting rows it is about to drop', () => {
    mockUseShowSaveCountBatch.mockReturnValue({
      data: undefined,
      fetchStatus: 'fetching',
    })

    render(<HomeShowListView selection={selection} excludeSaved />)

    expect(screen.queryByTestId('show-card')).not.toBeInTheDocument()
  })

  it('paints the rows unexcluded when the batch errored, rather than spin forever', () => {
    mockUseShowSaveCountBatch.mockReturnValue({
      data: undefined,
      fetchStatus: 'idle',
      isError: true,
    })

    render(<HomeShowListView selection={selection} excludeSaved />)

    expect(screen.getAllByTestId('show-card')).toHaveLength(2)
  })

  it('reports an exhausted COMPLETE page as saved, not as empty', () => {
    batch({
      '1': { save_count: 3, is_saved: true },
      '2': { save_count: 1, is_saved: true },
    })

    render(
      <HomeShowListView
        selection={selection}
        excludeSaved
        excludedLabel="Phoenix, AZ"
      />
    )

    expect(screen.queryByTestId('show-card')).not.toBeInTheDocument()
    expect(screen.queryByText(/No upcoming shows/i)).not.toBeInTheDocument()
    expect(
      screen.getByText(
        'Every show in Phoenix, AZ is already in your saved shows.'
      )
    ).toBeInTheDocument()
  })

  it('scopes the exhausted claim to the window when one is set', () => {
    // Complete page of two; both inside the week and saved; a third would be
    // outside the week, so the sentence must not speak for the whole city.
    batch({
      '1': { save_count: 3, is_saved: true },
      '2': { save_count: 1, is_saved: true },
    })

    render(
      <HomeShowListView
        selection={selection}
        excludeSaved
        withinDays={7}
        excludedLabel="Phoenix, AZ"
      />
    )

    expect(
      screen.getByText(
        'Every show in Phoenix, AZ in the next 7 days is already in your saved shows.'
      )
    ).toBeInTheDocument()
  })

  it('does not claim the city is exhausted when the page was cut off at the limit', () => {
    // rows 1 + headroom 4 = limit 5; a full page of five says nothing about
    // the shows beyond it.
    const page = [1, 2, 3, 4, 5].map(id => ({
      id,
      title: `Show ${id}`,
      event_date: soon(1),
    }))
    mockUseUpcomingShows.mockReturnValue({
      data: { shows: page },
      isLoading: false,
      isFetching: false,
      error: null,
    })
    batch(
      Object.fromEntries(
        page.map(show => [String(show.id), { save_count: 1, is_saved: true }])
      )
    )

    render(
      <HomeShowListView
        selection={selection}
        excludeSaved
        rows={1}
        excludedLabel="Phoenix, AZ"
      />
    )

    expect(
      screen.getByText(
        'The next 5 shows in Phoenix, AZ are all in your saved shows.'
      )
    ).toBeInTheDocument()
    expect(screen.queryByText(/^Every show/)).not.toBeInTheDocument()
  })

  it('drops the city from those sentences when none resolved', () => {
    batch({
      '1': { save_count: 3, is_saved: true },
      '2': { save_count: 1, is_saved: true },
    })

    render(<HomeShowListView selection={selection} excludeSaved />)

    expect(
      screen.getByText('Every show is already in your saved shows.')
    ).toBeInTheDocument()
  })

  it('holds rows to the window it was asked for', () => {
    mockUseUpcomingShows.mockReturnValue({
      data: {
        shows: [
          { id: 1, title: 'This week', event_date: soon(3) },
          { id: 2, title: 'Next month', event_date: soon(30) },
        ],
      },
      isLoading: false,
      isFetching: false,
      error: null,
    })

    render(<HomeShowListView selection={selection} withinDays={7} />)

    expect(screen.getByText('This week')).toBeInTheDocument()
    expect(screen.queryByText('Next month')).not.toBeInTheDocument()
  })

  it('says the window is empty rather than the city, when only the window is', () => {
    mockUseUpcomingShows.mockReturnValue({
      data: { shows: [{ id: 2, title: 'Next month', event_date: soon(30) }] },
      isLoading: false,
      isFetching: false,
      error: null,
    })

    render(
      <HomeShowListView
        selection={selection}
        withinDays={7}
        excludedLabel="Phoenix, AZ"
      />
    )

    expect(
      screen.getByText('No shows in Phoenix, AZ in the next 7 days.')
    ).toBeInTheDocument()
  })

  it('still reports a genuinely empty page', () => {
    mockUseUpcomingShows.mockReturnValue({
      data: { shows: [] },
      isLoading: false,
      isFetching: false,
      error: null,
    })

    render(<HomeShowListView selection={selection} excludeSaved />)

    expect(
      screen.getByText('No upcoming shows at this time.')
    ).toBeInTheDocument()
  })
})

describe('HomeShowListView save-as-default', () => {
  const withCities = (
    source: HomeShowCitySelection['source']
  ): HomeShowCitySelection => ({
    ...baseSelection,
    cities: [{ ...phoenix, count: 3 }],
    effectiveCities: [phoenix],
    source,
    selectionDiffersFromFavorites: true,
  })

  it('offers to save only a city the viewer chose themselves', () => {
    render(<HomeShowListView selection={withCities('user')} />)

    expect(
      screen.getByRole('button', { name: 'Save as default' })
    ).toBeInTheDocument()
  })

  it.each(['geo', 'liveliest'] as const)(
    'never offers to persist a %s default the viewer did not pick',
    source => {
      render(<HomeShowListView selection={withCities(source)} />)

      expect(
        screen.queryByRole('button', { name: 'Save as default' })
      ).not.toBeInTheDocument()
    }
  )
})

describe('HomeShowListView refresh states', () => {
  const rowsWrapper = () =>
    screen.getAllByTestId('show-card')[0].parentElement?.parentElement

  // `dataUpdatedAt: 0` is how a server seed arrives (`seedFirstScreen`); a
  // browser read stamps the time it landed.
  const SEEDED = 0
  const FETCHED = 1_700_000_000_000

  function upcoming(state: {
    dataUpdatedAt: number
    isFetching: boolean
    isPlaceholderData?: boolean
    error?: Error | null
  }) {
    mockUseUpcomingShows.mockReturnValue({
      data: { shows },
      isLoading: false,
      isPlaceholderData: false,
      error: null,
      ...state,
    })
  }

  it('keeps server-seeded rows at full strength while they revalidate', () => {
    upcoming({ dataUpdatedAt: SEEDED, isFetching: true })

    render(<HomeShowListView selection={selection} />)

    expect(rowsWrapper()).not.toHaveClass('opacity-60')
  })

  it('keeps server-seeded rows when their refresh fails', () => {
    upcoming({ dataUpdatedAt: SEEDED, isFetching: false, error: new Error('down') })

    render(<HomeShowListView selection={selection} />)

    expect(screen.getAllByTestId('show-card')).toHaveLength(2)
    expect(screen.queryByText('Unable to load shows.')).not.toBeInTheDocument()
  })

  it('dims browser-fetched rows while they revalidate', () => {
    upcoming({ dataUpdatedAt: FETCHED, isFetching: true })

    render(<HomeShowListView selection={selection} />)

    expect(rowsWrapper()).toHaveClass('opacity-60')
  })

  it('reports a failed refresh of browser-fetched rows', () => {
    upcoming({ dataUpdatedAt: FETCHED, isFetching: false, error: new Error('down') })

    render(<HomeShowListView selection={selection} />)

    expect(screen.getByText('Unable to load shows.')).toBeInTheDocument()
  })

  it('dims rows held over from a previous key, even when those were seeded', () => {
    upcoming({ dataUpdatedAt: SEEDED, isFetching: true, isPlaceholderData: true })

    render(<HomeShowListView selection={selection} />)

    expect(rowsWrapper()).toHaveClass('opacity-60')
  })
})

describe('HomeShowListView waiting for the city', () => {
  const unsettled = { ...baseSelection, isSettled: false, isResolving: true }
  const listOptions = () => mockUseUpcomingShows.mock.lastCall?.[0]
  const batchEnabled = () => mockUseShowSaveCountBatch.mock.lastCall?.[3]
  const listResult = ({
    dataUpdatedAt,
    isFetching = false,
    isPlaceholderData = false,
    failureCount = 0,
  }: {
    dataUpdatedAt: number
    isFetching?: boolean
    isPlaceholderData?: boolean
    failureCount?: number
  }) =>
    mockUseUpcomingShows.mockReturnValue({
      data: { shows },
      dataUpdatedAt,
      isLoading: false,
      isFetching,
      isPlaceholderData,
      failureCount,
      error: null,
    })

  it('asks the list hook to hold a seed only until the city settles', () => {
    listResult({ dataUpdatedAt: 0 })
    const { rerender } = render(<HomeShowListView selection={unsettled} />)
    expect(listOptions()).toMatchObject({ holdUnrefreshedSeed: true })

    rerender(<HomeShowListView selection={baseSelection} />)
    expect(listOptions()).toMatchObject({ holdUnrefreshedSeed: false })
  })

  // The signed-in nearby list has no seed: its hearts must not wait on geo or
  // on a key change.
  it('a list that did not open on a seed never holds its batch', () => {
    listResult({ dataUpdatedAt: 1_000 })
    const { rerender } = render(
      <HomeShowListView selection={unsettled} layout="rows" />
    )
    expect(batchEnabled()).toBe(true)

    listResult({ dataUpdatedAt: 1_000, isFetching: true, isPlaceholderData: true })
    rerender(<HomeShowListView selection={baseSelection} layout="rows" />)
    expect(batchEnabled()).toBe(true)
  })

  it('a list that opened on a seed paints it and holds its batch until the city settles', () => {
    listResult({ dataUpdatedAt: 0 })
    render(<HomeShowListView selection={unsettled} />)

    expect(batchEnabled()).toBe(false)
    expect(screen.getAllByTestId('show-card')).toHaveLength(2)
  })

  it('settled on the seeded key, a seeded list batches the seed rows while they revalidate', () => {
    listResult({ dataUpdatedAt: 0, isFetching: true })
    render(<HomeShowListView selection={baseSelection} />)

    expect(batchEnabled()).toBe(true)
  })

  it('when the city moved the key, a seeded list waits for the first answer, and neither a failure nor a later refresh holds it', () => {
    listResult({ dataUpdatedAt: 0 })
    const { rerender } = render(<HomeShowListView selection={unsettled} />)
    expect(batchEnabled()).toBe(false)

    // The held-over seed rows are about to be replaced.
    listResult({ dataUpdatedAt: 0, isFetching: true, isPlaceholderData: true })
    rerender(<HomeShowListView selection={baseSelection} />)
    expect(batchEnabled()).toBe(false)

    // A failed first attempt: the retries must not keep the hearts empty.
    listResult({
      dataUpdatedAt: 0,
      isFetching: true,
      isPlaceholderData: true,
      failureCount: 1,
    })
    rerender(<HomeShowListView selection={baseSelection} />)
    expect(batchEnabled()).toBe(true)

    listResult({ dataUpdatedAt: 5_000 })
    rerender(<HomeShowListView selection={baseSelection} />)
    expect(batchEnabled()).toBe(true)

    listResult({ dataUpdatedAt: 5_000, isFetching: true })
    rerender(<HomeShowListView selection={baseSelection} />)
    expect(batchEnabled()).toBe(true)
  })
})
