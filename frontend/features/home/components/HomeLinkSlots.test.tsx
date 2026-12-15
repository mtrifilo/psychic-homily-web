import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HomeLayoutRuntime } from './HomeLayoutRuntime'
import { NearbyShowsSection } from './NearbyShowsSection'
import { SavedShowsModule } from './SavedShowsModule'
import { animateSlotHeight } from '../homeLayoutMotion'
import {
  HOME_SECTIONS,
  resolveHomeLayout,
  setHomeSectionVisibility,
  type HomeDiscoverLinksSlot,
  type HomeSectionId,
  type ResolvedHomeSection,
} from '../sections'

// The real runtime, page-end row, saved-shows module and nearby section, so every
// surface that can carry a link row reads the one slot value the runtime
// provides. Stubbed: the data hooks, the router, the slot animation, the
// nearby list and save button, and the three sections that carry no row.

let layout: ResolvedHomeSection[] = resolveHomeLayout(null)

vi.mock('../hooks/useHomeLayout', () => ({
  useHomeLayout: () => ({
    sections: layout,
    isReady: true,
    status: 'ready',
    retry: vi.fn(),
    hasStoredLayout: true,
  }),
  useHomeLayoutWriteFailed: () => false,
  usePersistHomeLayout: () => ({
    persist: vi.fn(),
    reset: vi.fn(),
    isResetting: false,
  }),
}))

// jsdom has no Web Animations, so the real helper answers null (settle now)
// on every call; the stand-in does the same unless a test holds a collapse.
vi.mock('../homeLayoutMotion', async importOriginal => ({
  ...(await importOriginal<object>()),
  animateSlotHeight: vi.fn(() => null),
}))

vi.mock('next/navigation', () => ({
  useRouter: () => ({ refresh: vi.fn(), push: vi.fn() }),
}))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({
    authStatus: 'authenticated',
    isAuthenticated: true,
    user: { id: '42' },
  }),
}))

vi.mock('@/features/shows/hooks/useHomeShowCitySelection', () => ({
  useHomeShowCitySelection: () => ({
    cities: [],
    favoriteCities: [],
    effectiveCities: [{ city: 'Phoenix', state: 'AZ' }],
    source: 'geo',
    isResolving: false,
    geoAffordanceCity: null,
    selectionDiffersFromFavorites: false,
    onFilterChange: vi.fn(),
  }),
}))

// The passkey offer reads the profile query and owns no link slot.
vi.mock('./PasskeyOfferCard', () => ({ PasskeyOfferCard: () => null }))

vi.mock('@/features/shows/components/HomeShowListView', () => ({
  HomeShowListView: () => <div data-testid="home-show-list" />,
}))

vi.mock('@/features/shows/hooks/useSavedShows', () => ({
  SAVED_SHOWS_COLLAPSED_COUNT: 4,
  useSavedShows: () => ({
    data: {
      shows: [
        {
          id: 1,
          title: 'Show 1',
          slug: 'show-1',
          event_date: '2026-10-01T20:00:00-07:00',
          state: 'AZ',
          saved_at: '2026-09-20T12:00:00Z',
          artists: [{ id: 1, name: 'Artist 1' }],
          venues: [{ id: 1, name: 'Valley Bar', city: 'Phoenix', state: 'AZ' }],
        },
      ],
      total: 1,
    },
    isPending: false,
    error: null,
  }),
  useShowSaveCountBatch: () => ({ data: undefined }),
}))

vi.mock('@/components/shared/SaveButton', () => ({
  SaveButton: () => <button type="button">save</button>,
}))

// The saved module's footer calendar link reads the calendar status and owns
// no link slot.
vi.mock('@/features/auth/hooks/useCalendarFeed', () => ({
  useCalendarFeedStatus: () => ({ data: undefined }),
}))

const SECTIONS = {
  saved_shows: <SavedShowsModule />,
  library_updates: <div>library_updates</div>,
  nearby_shows: <NearbyShowsSection id="nearby" />,
  nearby_venues: <div>nearby_venues</div>,
  city_graph: <div>city_graph</div>,
  radio_shows: <div>radio_shows</div>,
}

/**
 * Holds every collapse in flight with an animation that does not finish on its
 * own. Returns a function that finishes the oldest `count` held ones (all by
 * default), in the order they started, as the browser would.
 */
function holdCollapses() {
  const finishers: Array<() => void> = []
  vi.mocked(animateSlotHeight).mockImplementation(
    (_node, _direction, _reducedMotion, onFinish) => {
      finishers.push(onFinish)
      return { cancel: vi.fn() } as unknown as Animation
    }
  )
  return (count = finishers.length) =>
    act(() => finishers.splice(0, count).forEach(finish => finish()))
}

/**
 * The one Discover row on the page and the surface it sits in. Counted with
 * `hidden: true`: a section mid-collapse is aria-hidden, and a row left
 * inside one would still be painted.
 */
function discoverRowSlot(): HomeDiscoverLinksSlot | 'unknown' {
  const rows = screen.queryAllByRole('navigation', {
    name: 'Discover',
    hidden: true,
  })
  expect(rows).toHaveLength(1)
  const row = rows[0]
  if (row.closest('#nearby')) return 'nearby'
  if (row.closest('section[aria-labelledby="signed-in-home-heading"]')) {
    return 'saved'
  }
  if (row.closest('[data-testid="home-page-end"]')) return 'pageEnd'
  const surface = row.parentElement?.textContent ?? ''
  if (surface.includes('You have hidden every section.')) return 'empty'
  return 'unknown'
}

function cityLinkCount() {
  return screen.queryAllByRole('link', {
    name: /All upcoming shows/,
    hidden: true,
  }).length
}

const IDS = HOME_SECTIONS.map(section => section.id)

/** Every visibility combination of the five sections, all 32 of them. */
const COMBINATIONS = Array.from({ length: 2 ** IDS.length }, (_, mask) =>
  IDS.filter((_, bit) => mask & (1 << bit))
)

function layoutShowing(visible: readonly HomeSectionId[]) {
  return resolveHomeLayout(null).map(section => ({
    ...section,
    visible: visible.includes(section.id),
  }))
}

function expectedSlot(visible: readonly HomeSectionId[]): HomeDiscoverLinksSlot {
  if (visible.includes('nearby_shows')) return 'nearby'
  if (visible.includes('saved_shows')) return 'saved'
  if (visible.length > 0) return 'pageEnd'
  return 'empty'
}

beforeEach(() => {
  layout = resolveHomeLayout(null)
  vi.mocked(animateSlotHeight).mockImplementation(() => null)
})

describe('the relocating link rows across every layout', () => {
  it.each(COMBINATIONS.map(visible => [visible.join(', ') || 'none', visible]))(
    'renders the Discover row and the city link exactly once (visible: %s)',
    (_name, visible) => {
      layout = layoutShowing(visible as HomeSectionId[])

      render(<HomeLayoutRuntime initialLayout={null} sections={SECTIONS} />)

      expect(discoverRowSlot()).toBe(expectedSlot(visible as HomeSectionId[]))
      expect(cityLinkCount()).toBe(1)
      // Omitted below `sm` in every slot; jsdom applies no stylesheet, so the
      // classes are the observable contract.
      expect(
        screen.getByRole('navigation', { name: 'Discover', hidden: true })
      ).toHaveClass('hidden', 'sm:flex')
      expect(
        screen.getAllByRole('button', { name: 'Customize home →' })
      ).toHaveLength(1)
    }
  )

  it('renders the city link above the Discover row in the page-end row', () => {
    layout = layoutShowing(['radio_shows'])

    render(<HomeLayoutRuntime initialLayout={null} sections={SECTIONS} />)

    const pageEnd = screen.getByTestId('home-page-end')
    const cityLink = within(pageEnd).getByRole('link', {
      name: /All upcoming shows/,
    })
    const discover = within(pageEnd).getByRole('navigation', {
      name: 'Discover',
    })
    expect(
      cityLink.compareDocumentPosition(discover) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })

  it('moves the row live as sections are hidden one by one', () => {
    const { rerender } = render(
      <HomeLayoutRuntime initialLayout={null} sections={SECTIONS} />
    )
    expect(discoverRowSlot()).toBe('nearby')

    const steps: [HomeSectionId, HomeDiscoverLinksSlot][] = [
      ['nearby_shows', 'saved'],
      ['saved_shows', 'pageEnd'],
      ['library_updates', 'pageEnd'],
      ['city_graph', 'pageEnd'],
      ['nearby_venues', 'pageEnd'],
      ['radio_shows', 'empty'],
    ]
    for (const [id, slot] of steps) {
      layout = setHomeSectionVisibility(layout, id, false)
      rerender(<HomeLayoutRuntime initialLayout={null} sections={SECTIONS} />)
      expect(discoverRowSlot()).toBe(slot)
    }

    // And back: re-showing a section takes the row off the empty state.
    layout = setHomeSectionVisibility(layout, 'nearby_shows', true)
    rerender(<HomeLayoutRuntime initialLayout={null} sections={SECTIONS} />)
    expect(discoverRowSlot()).toBe('nearby')
  })

  // A collapsing section stays mounted, so a row that followed the section's
  // presence instead of the slot would be painted twice for the animation.
  it('hands the row to the footer the moment the nearby section starts collapsing', async () => {
    const user = userEvent.setup()
    holdCollapses()
    render(<HomeLayoutRuntime initialLayout={null} sections={SECTIONS} />)
    expect(discoverRowSlot()).toBe('nearby')

    await user.click(screen.getByRole('button', { name: 'Customize home →' }))
    layout = setHomeSectionVisibility(layout, 'nearby_shows', false)
    await user.click(
      screen.getByRole('checkbox', { name: 'Shows near you this week' })
    )

    expect(screen.getByTestId('home-show-list')).toBeInTheDocument()
    expect(discoverRowSlot()).toBe('saved')
    expect(cityLinkCount()).toBe(1)
  })

  // Two hides inside one collapse window: the row moves once per hide that
  // moves it, and never back into the section hidden first while that section
  // is still collapsing.
  it('keeps the row put when two sections are hidden inside one collapse', async () => {
    const user = userEvent.setup()
    layout = layoutShowing(['nearby_shows', 'radio_shows'])
    const finishCollapses = holdCollapses()
    render(<HomeLayoutRuntime initialLayout={null} sections={SECTIONS} />)
    expect(discoverRowSlot()).toBe('nearby')

    await user.click(screen.getByRole('button', { name: 'Customize home →' }))
    layout = layoutShowing(['radio_shows'])
    await user.click(
      screen.getByRole('checkbox', { name: 'Shows near you this week' })
    )
    expect(discoverRowSlot()).toBe('pageEnd')

    layout = layoutShowing([])
    await user.click(screen.getByRole('checkbox', { name: 'Latest radio shows' }))
    expect(discoverRowSlot()).toBe('pageEnd')

    // The nearby collapse settles first; the radio one is still in flight.
    finishCollapses(1)
    expect(discoverRowSlot()).toBe('pageEnd')

    finishCollapses()
    expect(discoverRowSlot()).toBe('empty')
    expect(cityLinkCount()).toBe(1)
  })

  // The empty state waits for the last section's collapse to finish. Until it
  // renders, the row stays where it was before that hide (it never stops in
  // the page-end row on its way from a section to the empty-state line), and it
  // moves there once the collapse settles.
  it.each([
    ['radio_shows', 'Latest radio shows', 'pageEnd'],
    ['nearby_shows', 'Shows near you this week', 'nearby'],
    ['saved_shows', 'Your upcoming shows', 'saved'],
  ] as const)(
    'keeps the row in place while %s collapses last, then moves it to the empty state',
    async (id, title, slot) => {
      const user = userEvent.setup()
      layout = layoutShowing([id])
      const finishCollapses = holdCollapses()
      render(<HomeLayoutRuntime initialLayout={null} sections={SECTIONS} />)
      expect(discoverRowSlot()).toBe(slot)

      await user.click(screen.getByRole('button', { name: 'Customize home →' }))
      layout = layoutShowing([])
      await user.click(screen.getByRole('checkbox', { name: title }))

      expect(
        screen.queryByText(/You have hidden every section\./)
      ).not.toBeInTheDocument()
      expect(discoverRowSlot()).toBe(slot)
      expect(cityLinkCount()).toBe(1)

      finishCollapses()

      expect(
        screen.getByText(/You have hidden every section\./)
      ).toBeInTheDocument()
      expect(discoverRowSlot()).toBe('empty')
      expect(cityLinkCount()).toBe(1)
    }
  )
})
