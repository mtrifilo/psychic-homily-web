import React from 'react'
import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { screen, act, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import { CommandPalette, adminRoutes } from './CommandPalette'
import { isValidTab, adminNavGroups, adminTabHref } from './adminNav'

// jsdom does not implement scrollIntoView
beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
})

// Mock next/navigation
const mockPush = vi.fn()
let mockPathname = '/'
// cmdk itself, with its own filter wrapped to remember the score it gave each
// row value it was last asked about. Nothing about cmdk's behaviour changes.
const cmdkOwnScores = vi.hoisted(() => new Map<string, number>())

vi.mock('cmdk', async importOriginal => {
  const cmdk = await importOriginal<typeof import('cmdk')>()
  const defaultFilter: typeof cmdk.defaultFilter = (value, search, keywords) => {
    const score = cmdk.defaultFilter(value, search, keywords)
    cmdkOwnScores.set(value, score)
    return score
  }
  return { ...cmdk, defaultFilter }
})

vi.mock('next/navigation', () => ({
  useRouter: () => ({
    push: mockPush,
    replace: vi.fn(),
    prefetch: vi.fn(),
  }),
  // PSY-366: usePathname drives the contextual "Explore graph" entries.
  usePathname: () => mockPathname,
}))

// Mock AuthContext
const mockAuthContext = {
  user: null as { id: string; email: string; is_admin?: boolean } | null,
  isAuthenticated: false,
  isLoading: false,
  error: null as Error | null,
  setUser: vi.fn(),
  setError: vi.fn(),
  clearError: vi.fn(),
  logout: vi.fn(),
}
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => mockAuthContext,
}))

// Mock the entity search hook to avoid real API calls in basic tests.
// `mockEntitySearchResult` lets individual tests seed tag/entity results
// without refactoring module-level mocks.
type MockedEntitySearchData = {
  artists: unknown[]
  venues: unknown[]
  // PSY-372: shows are returned by useEntitySearch but the palette doesn't
  // surface them; included here so the mock matches the real shape.
  shows: unknown[]
  releases: unknown[]
  labels: unknown[]
  festivals: unknown[]
  tags: unknown[]
}
const emptyEntityData: MockedEntitySearchData = {
  artists: [],
  venues: [],
  shows: [],
  releases: [],
  labels: [],
  festivals: [],
  tags: [],
}
let mockEntitySearchResult: {
  data: MockedEntitySearchData
  /** Radio rows (stations, then shows). Left out, the palette gets none. */
  radio?: unknown[]
  isSearching: boolean
  totalResults: number
  isFetching: boolean
  /**
   * PSY-725: total-outage flag exposed by useEntitySearch. Defaults false
   * so existing tests don't accidentally surface the banner.
   */
  searchError: boolean
} = {
  data: emptyEntityData,
  isSearching: false,
  totalResults: 0,
  isFetching: false,
  searchError: false,
}
vi.mock('@/lib/hooks/common/useEntitySearch', () => ({
  useEntitySearch: () => ({ radio: [], ...mockEntitySearchResult }),
  // PSY-725: consumers import the canonical banner copy from the same
  // module. Re-export the literal here so the mock fully replaces the real
  // module without forcing tests to assert against a stub value.
  ENTITY_SEARCH_UNAVAILABLE_MESSAGE:
    'Search is temporarily unavailable. Try again in a moment.',
}))

describe('CommandPalette', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    mockAuthContext.user = null
    mockAuthContext.isAuthenticated = false
    mockEntitySearchResult = {
      data: emptyEntityData,
      isSearching: false,
      totalResults: 0,
      isFetching: false,
      searchError: false,
    }
  })

  it('should open on Cmd+K', async () => {
    renderWithProviders(<CommandPalette />)

    // Dialog should not be visible initially
    expect(screen.queryByPlaceholderText('Search entities or go to page...')).not.toBeInTheDocument()

    // Press Cmd+K
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    // Dialog should be visible
    expect(screen.getByPlaceholderText('Search entities or go to page...')).toBeInTheDocument()
  })

  it('should show public pages for unauthenticated users', async () => {
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    // Public pages visible
    expect(screen.getByText('Shows')).toBeInTheDocument()
    expect(screen.getByText('Artists')).toBeInTheDocument()
    expect(screen.getByText('Venues')).toBeInTheDocument()
    expect(screen.getByText('Blog')).toBeInTheDocument()
    expect(screen.getByText('DJ Sets')).toBeInTheDocument()

    // Auth-only pages hidden (My Submissions gated like every other surface
    // since PSY-1821)
    expect(screen.queryByText('My Submissions')).not.toBeInTheDocument()
    expect(screen.queryByText('Library')).not.toBeInTheDocument()
    expect(screen.queryByText('Settings')).not.toBeInTheDocument()
    expect(screen.queryByText('Admin')).not.toBeInTheDocument()
  })

  it('should show auth pages for authenticated users', async () => {
    mockAuthContext.user = { id: '1', email: 'test@test.com' }
    mockAuthContext.isAuthenticated = true

    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    expect(screen.getByText('Library')).toBeInTheDocument()
    expect(screen.getByText('Settings')).toBeInTheDocument()
    // Admin should still be hidden for non-admin
    expect(screen.queryByText('Admin')).not.toBeInTheDocument()
  })

  // Library was "My Library"; the retired name stays searchable.
  it('finds Library by its former name', async () => {
    mockAuthContext.user = { id: '1', email: 'test@test.com' }
    mockAuthContext.isAuthenticated = true
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })
    await user.type(screen.getByPlaceholderText('Search entities or go to page...'), 'my library')
    expect(screen.getByRole('option', { name: 'Library/library' })).toBeInTheDocument()
  })

  it.each([
    ['My Profile', 'Profile/users/me', '/users/me', 'Profile'],
    [
      'Notification Filters',
      'Custom alerts/settings/notification-filters',
      '/settings/notification-filters',
      'Custom alerts',
    ],
  ])('opens the page a recent saved as %j now names', async (former, row, href, label) => {
    mockAuthContext.user = { id: '1', email: 'test@test.com' }
    mockAuthContext.isAuthenticated = true
    localStorage.setItem('command-palette-recent', JSON.stringify([former]))
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    const recentGroup = screen.getByRole('group', { name: 'Recent' })
    await user.click(within(recentGroup).getByRole('option', { name: row }))

    expect(mockPush).toHaveBeenCalledWith(href)
    expect(JSON.parse(localStorage.getItem('command-palette-recent-v2')!)).toEqual([{ label }])
  })

  // A page's recent is stored as its label, so one saved before the rename
  // must still read as the route's current label, appear once beside a newer
  // recent of the same route, and navigate.
  it('resolves a recent saved under a former label to the renamed route', async () => {
    mockAuthContext.user = { id: '1', email: 'test@test.com' }
    mockAuthContext.isAuthenticated = true
    localStorage.setItem('command-palette-recent', JSON.stringify(['Library', 'My Library']))
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })
    expect(screen.queryByText('My Library')).not.toBeInTheDocument()
    const recentGroup = screen.getByRole('group', { name: 'Recent' })
    const recent = within(recentGroup).getAllByRole('option', { name: 'Library/library' })
    expect(recent).toHaveLength(1)
    await user.click(recent[0])
    expect(mockPush).toHaveBeenCalledWith('/library')
    // Selecting it retires the former label from storage, so it stops
    // holding one of the recents slots.
    expect(JSON.parse(localStorage.getItem('command-palette-recent-v2')!)).toEqual([
      { label: 'Library' },
    ])
  })

  it('should not have a standalone "Collection" entry (merged into Library)', async () => {
    mockAuthContext.user = { id: '1', email: 'test@test.com' }
    mockAuthContext.isAuthenticated = true

    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    // "Collections" (plural) exists from the Discover section; "Collection" (singular) should not.
    expect(screen.getByText('Collections')).toBeInTheDocument()
    expect(screen.queryByText('Collection')).not.toBeInTheDocument()
  })

  it('should show admin page for admin users', async () => {
    mockAuthContext.user = { id: '1', email: 'admin@test.com', is_admin: true }
    mockAuthContext.isAuthenticated = true

    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    expect(screen.getByText('Admin')).toBeInTheDocument()
  })

  it('should navigate on item selection', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    const showsItem = screen.getByText('Shows')
    await user.click(showsItem)

    expect(mockPush).toHaveBeenCalledWith('/shows')
  })

  it('should show recent searches after selection', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    // Open and select Shows
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    await user.click(screen.getByText('Shows'))

    // Reopen -- recent searches should appear
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    expect(screen.getByText('Recent')).toBeInTheDocument()
  })

  it('should close on Escape', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    expect(screen.getByPlaceholderText('Search entities or go to page...')).toBeInTheDocument()

    await user.keyboard('{Escape}')

    expect(screen.queryByPlaceholderText('Search entities or go to page...')).not.toBeInTheDocument()
  })

  it('should show keyboard navigation hints', async () => {
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    expect(screen.getByText('navigate')).toBeInTheDocument()
    expect(screen.getByText('select')).toBeInTheDocument()
    expect(screen.getByText('close')).toBeInTheDocument()
  })

  it('should open via custom event (openCommandPalette)', async () => {
    renderWithProviders(<CommandPalette />)

    act(() => {
      window.dispatchEvent(new Event('open-command-palette'))
    })

    expect(screen.getByPlaceholderText('Search entities or go to page...')).toBeInTheDocument()
  })

  // Avoid false coverage: the previous Cmd+K test only checked the search
  // input was visible. Pinning the dialog role here ensures the palette
  // actually OPENED rather than something rendering the input incidentally.
  it('should open the dialog (role="dialog") on Cmd+K', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    await user.keyboard('{Meta>}k{/Meta}')

    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('should toggle closed on a second Cmd+K press', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    await user.keyboard('{Meta>}k{/Meta}')
    expect(screen.getByRole('dialog')).toBeInTheDocument()

    await user.keyboard('{Meta>}k{/Meta}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('clears the search query after closing and reopening', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    // Seed the input
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })
    const input = screen.getByPlaceholderText('Search entities or go to page...')
    await user.type(input, 'shoegaze')
    expect(input).toHaveValue('shoegaze')

    // Close + reopen — useEffect on `open` resets the query.
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })
    const reopened = screen.getByPlaceholderText('Search entities or go to page...')
    expect(reopened).toHaveValue('')
  })

  it('shows a Clear button that empties the query without closing the palette', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    const input = screen.getByPlaceholderText('Search entities or go to page...')
    await user.type(input, 'doom')
    expect(input).toHaveValue('doom')
    // Clear button only appears with a non-empty query
    const clearButton = screen.getByRole('button', { name: 'Clear search' })
    await user.click(clearButton)
    expect(input).toHaveValue('')
    // Dialog still open after clearing
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('clearing recent searches removes the Recent group from the palette', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    // Open + select to seed a recent search
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })
    await user.click(screen.getByText('Shows'))

    // Reopen — Recent group should now exist
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })
    expect(screen.getByText('Recent')).toBeInTheDocument()

    // PSY-1071: Clear is a CommandItem row (role="option") at the end of
    // the Recent group — no longer a button inside the aria-hidden heading.
    await user.click(screen.getByRole('option', { name: /clear recent searches/i }))

    // Recent group disappears immediately, palette stays open
    expect(screen.queryByText('Recent')).not.toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  // PSY-1071: the old Clear button lived inside the cmdk group heading,
  // which cmdk renders with aria-hidden="true" — invisible to AT (WCAG
  // 4.1.2). As a CommandItem it must be exposed as an option with an
  // accessible name and operable via the existing arrow-key model.
  it('clear-recent is an AT-visible option and keyboard-operable (PSY-1071)', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    // Seed a recent entry, then reopen
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })
    await user.click(screen.getByText('Shows'))
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })
    expect(screen.getByText('Recent')).toBeInTheDocument()

    // getByRole excludes aria-hidden subtrees by default, so this both
    // finds the control by accessible name AND proves AT can reach it.
    const clearItem = screen.getByRole('option', { name: /clear recent searches/i })
    expect(clearItem.closest('[aria-hidden="true"]')).toBeNull()

    // Keyboard path: first option (the recent entry) is auto-selected on
    // open; one ArrowDown lands on the clear row, Enter activates it.
    await user.keyboard('{ArrowDown}{Enter}')

    expect(screen.queryByText('Recent')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('option', { name: /clear recent searches/i })
    ).not.toBeInTheDocument()
    // Clearing keeps the palette open and triggers no navigation beyond
    // the seeding click on Shows.
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(mockPush).toHaveBeenCalledTimes(1)
  })

  it('navigates to an entity result when an entity row is clicked', async () => {
    const user = userEvent.setup()
    mockEntitySearchResult = {
      data: {
        ...emptyEntityData,
        artists: [
          {
            id: 7,
            slug: 'sunn-o',
            name: 'Sunn O)))',
            subtitle: 'Seattle, WA',
            entityType: 'artist',
            href: '/artists/sunn-o',
          },
        ],
      },
      isSearching: false,
      totalResults: 1,
      isFetching: false,
      searchError: false,
    }

    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    const input = screen.getByPlaceholderText('Search entities or go to page...')
    await user.type(input, 'sun')

    // PSY-1019: the subtitle is the row's right-aligned metadata (the href
    // column is gone) — assert it actually renders alongside the name.
    expect(screen.getByText('Seattle, WA')).toBeInTheDocument()

    const row = screen.getByText('Sunn O)))')
    await user.click(row)

    expect(mockPush).toHaveBeenCalledWith('/artists/sunn-o')
  })

  it('shows a loading spinner while isSearching is true', async () => {
    const user = userEvent.setup()
    mockEntitySearchResult = {
      data: emptyEntityData,
      isSearching: true,
      totalResults: 0,
      isFetching: true,
      searchError: false,
    }
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    const input = screen.getByPlaceholderText('Search entities or go to page...')
    await user.type(input, 'do')

    // Loader2 renders with .animate-spin while isSearching is true.
    expect(document.querySelector('.animate-spin')).toBeInTheDocument()
    // Clear button is suppressed while searching; spinner replaces it.
    expect(screen.queryByRole('button', { name: 'Clear search' })).not.toBeInTheDocument()
  })
})

describe('CommandPalette: a recent opens what it names', () => {
  const PLACEHOLDER = 'Search entities or go to page...'

  type EntityGroup = Exclude<keyof MockedEntitySearchData, 'shows'>

  const openPalette = () =>
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

  const seedResult = (group: EntityGroup, name: string, href: string) => {
    mockEntitySearchResult = {
      data: {
        ...emptyEntityData,
        [group]: [
          {
            id: 7,
            slug: href.split('/').pop(),
            name,
            subtitle: null,
            entityType: group.slice(0, -1),
            href,
          },
        ],
      },
      isSearching: false,
      totalResults: 1,
      isFetching: false,
      searchError: false,
    }
  }

  const seedRecents = (recents: unknown[]) =>
    localStorage.setItem('command-palette-recent-v2', JSON.stringify(recents))

  // Recents as every earlier version of the app stored them: names only.
  const seedLabelOnlyRecents = (labels: string[]) =>
    localStorage.setItem('command-palette-recent', JSON.stringify(labels))

  const storedRecents = (): unknown =>
    JSON.parse(localStorage.getItem('command-palette-recent-v2') ?? 'null')

  const storedLabelOnlyRecents = (): unknown =>
    JSON.parse(localStorage.getItem('command-palette-recent') ?? 'null')

  const recentGroup = () => screen.getByRole('group', { name: 'Recent' })

  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    mockAuthContext.user = null
    mockAuthContext.isAuthenticated = false
    mockPathname = '/'
    mockEntitySearchResult = {
      data: emptyEntityData,
      isSearching: false,
      totalResults: 0,
      isFetching: false,
      searchError: false,
    }
  })

  it.each<[EntityGroup, string, string]>([
    ['artists', 'Sunn O)))', '/artists/sunn-o'],
    ['venues', 'The Rebel Lounge', '/venues/the-rebel-lounge-phoenix-az'],
    ['releases', 'Monoliths & Dimensions', '/releases/monoliths-dimensions'],
    ['labels', 'Southern Lord', '/labels/southern-lord'],
    ['festivals', 'Roadburn 2027', '/festivals/roadburn-2027'],
    ['tags', 'drone', '/tags/drone'],
  ])(
    'reopens a result picked from %s when its recent is clicked',
    async (group, name, href) => {
      const user = userEvent.setup()
      seedResult(group, name, href)
      renderWithProviders(<CommandPalette />)

      openPalette()
      await user.type(screen.getByPlaceholderText(PLACEHOLDER), name.slice(0, 3))
      await user.click(screen.getByText(name))

      expect(mockPush).toHaveBeenCalledTimes(1)
      expect(storedRecents()).toEqual([{ label: name, href }])

      openPalette()
      const recent = within(recentGroup()).getByRole('option', { name })
      // The row is the name and nothing else: no path beside it.
      expect(recent.textContent).toBe(name)
      await user.click(recent)

      expect(mockPush).toHaveBeenCalledTimes(2)
      expect(mockPush).toHaveBeenLastCalledWith(href)
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    }
  )

  it('searches for an entity saved before paths were stored', async () => {
    const user = userEvent.setup()
    const name = 'Emma Ruth Rundle'
    seedLabelOnlyRecents([name])
    renderWithProviders(<CommandPalette />)

    openPalette()
    await user.click(within(recentGroup()).getByRole('option', { name }))

    const input = screen.getByPlaceholderText(PLACEHOLDER)
    expect(input).toHaveValue(name)
    expect(input).toHaveFocus()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(mockPush).not.toHaveBeenCalled()
    // Nothing was picked, so nothing is saved.
    expect(storedRecents()).toBeNull()
    expect(storedLabelOnlyRecents()).toEqual([name])
  })

  it('searches for a name carried over without a path', async () => {
    const user = userEvent.setup()
    seedRecents([{ label: 'Emma Ruth Rundle' }, { label: 'Low', href: '/artists/low' }])
    renderWithProviders(<CommandPalette />)

    openPalette()
    await user.click(
      within(recentGroup()).getByRole('option', { name: 'Emma Ruth Rundle' })
    )

    expect(screen.getByPlaceholderText(PLACEHOLDER)).toHaveValue('Emma Ruth Rundle')
    expect(mockPush).not.toHaveBeenCalled()
  })

  it('replaces a name stored without a path once its result is picked', async () => {
    const user = userEvent.setup()
    seedLabelOnlyRecents(['Emma Ruth Rundle', 'Shows'])
    seedResult('artists', 'Emma Ruth Rundle', '/artists/emma-ruth-rundle')
    renderWithProviders(<CommandPalette />)

    openPalette()
    await user.click(
      within(recentGroup()).getByRole('option', { name: 'Emma Ruth Rundle' })
    )
    await user.click(
      within(screen.getByRole('group', { name: 'Artists' })).getByRole('option', {
        name: 'Emma Ruth Rundle',
      })
    )

    expect(mockPush).toHaveBeenCalledWith('/artists/emma-ruth-rundle')
    expect(storedRecents()).toEqual([
      { label: 'Emma Ruth Rundle', href: '/artists/emma-ruth-rundle' },
      { label: 'Shows' },
    ])
    // An older tab still reads this list, and reads only strings.
    expect(storedLabelOnlyRecents()).toEqual(['Emma Ruth Rundle', 'Shows'])
  })

  // An Explore entry's label ("this artist") names the page it is offered on,
  // so it cannot say where a recent would lead.
  describe('an Explore entry is not a recent', () => {
    const EXPLORE_ARTIST = 'Explore graph for this artist'

    it('opens a picked Explore entry and saves nothing', async () => {
      const user = userEvent.setup()
      mockPathname = '/artists/sunn-o'
      seedRecents([{ label: 'Shows' }])
      renderWithProviders(<CommandPalette />)

      openPalette()
      await user.click(
        within(screen.getByRole('group', { name: 'Explore' })).getByRole('option')
      )

      expect(mockPush).toHaveBeenCalledWith('/artists/sunn-o#graph')
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
      expect(storedRecents()).toEqual([{ label: 'Shows' }])
      expect(storedLabelOnlyRecents()).toBeNull()
    })

    it.each<[string, () => void]>([
      ['a name', () => seedLabelOnlyRecents([EXPLORE_ARTIST, 'Shows'])],
      [
        'a label under the current key',
        () => seedRecents([{ label: 'Explore graph for this station' }, { label: 'Shows' }]),
      ],
    ])('leaves out one saved earlier as %s', (_shape, seed) => {
      seed()
      renderWithProviders(<CommandPalette />)

      openPalette()

      const names = within(recentGroup())
        .getAllByRole('option')
        .map(option => option.textContent)
      expect(names.filter(name => name?.startsWith('Explore'))).toEqual([])
      expect(names).toContain('Shows/shows')
    })

    it('shows no Recent group when Explore entries are all that was saved', () => {
      seedLabelOnlyRecents([EXPLORE_ARTIST, 'Explore graph for this venue'])
      renderWithProviders(<CommandPalette />)

      openPalette()

      expect(screen.queryByRole('group', { name: 'Recent' })).not.toBeInTheDocument()
    })

    it('drops one saved earlier when an entity is picked', async () => {
      const user = userEvent.setup()
      seedRecents([{ label: EXPLORE_ARTIST }, { label: 'Shows' }])
      seedResult('artists', 'Low', '/artists/low')
      renderWithProviders(<CommandPalette />)

      openPalette()
      await user.type(screen.getByPlaceholderText(PLACEHOLDER), 'Low')
      await user.click(
        within(screen.getByRole('group', { name: 'Artists' })).getByRole('option', {
          name: 'Low',
        })
      )

      expect(storedRecents()).toEqual([
        { label: 'Low', href: '/artists/low' },
        { label: 'Shows' },
      ])
    })

    it('drops one saved earlier when a page is picked', async () => {
      const user = userEvent.setup()
      seedRecents([{ label: EXPLORE_ARTIST }, { label: 'Low', href: '/artists/low' }])
      renderWithProviders(<CommandPalette />)

      openPalette()
      await user.type(screen.getByPlaceholderText(PLACEHOLDER), 'venues')
      await user.click(screen.getByRole('option', { name: 'Venues/venues' }))

      expect(mockPush).toHaveBeenCalledWith('/venues')
      expect(storedRecents()).toEqual([
        { label: 'Venues' },
        { label: 'Low', href: '/artists/low' },
      ])
    })

    it('keeps an entity whose name is an Explore label', () => {
      seedRecents([{ label: EXPLORE_ARTIST, href: '/releases/explore-graph-for-this-artist' }])
      renderWithProviders(<CommandPalette />)

      openPalette()

      expect(
        within(recentGroup()).getByRole('option', { name: EXPLORE_ARTIST })
      ).toBeInTheDocument()
    })
  })

  it('keeps an artist and a venue of one name as two recents, each opening its own page', async () => {
    const user = userEvent.setup()
    seedRecents([
      { label: 'Low', href: '/artists/low' },
      { label: 'Low', href: '/venues/low' },
    ])
    renderWithProviders(<CommandPalette />)

    openPalette()
    let rows = within(recentGroup()).getAllByRole('option', { name: 'Low' })
    expect(rows).toHaveLength(2)
    await user.click(rows[1])
    expect(mockPush).toHaveBeenLastCalledWith('/venues/low')

    // The one just opened moved to the front; the other is still there.
    openPalette()
    rows = within(recentGroup()).getAllByRole('option', { name: 'Low' })
    expect(rows).toHaveLength(2)
    await user.click(rows[1])
    expect(mockPush).toHaveBeenLastCalledWith('/artists/low')
  })

  it('never shows or opens a stored entry whose path leaves the site', async () => {
    const user = userEvent.setup()
    seedRecents([
      { label: 'Elsewhere', href: '//evil.example/artists/x' },
      { label: 'Good', href: '/artists/good' },
    ])
    renderWithProviders(<CommandPalette />)

    openPalette()
    expect(screen.queryByText('Elsewhere')).not.toBeInTheDocument()
    const rows = within(recentGroup()).getAllByRole('option')
    // The entity recent, then the clear action.
    expect(rows).toHaveLength(2)
    await user.click(rows[0])

    expect(mockPush).toHaveBeenCalledTimes(1)
    expect(mockPush).toHaveBeenCalledWith('/artists/good')
  })

  describe('an entity that shares a page label', () => {
    // A band called Shows, beside the Shows page.
    const entity = { label: 'Shows', href: '/artists/shows' }
    const page = { label: 'Shows' }

    it('opens the entity from its own recent and leaves the page recent alone', async () => {
      const user = userEvent.setup()
      seedRecents([page, entity])
      renderWithProviders(<CommandPalette />)

      openPalette()
      // The page row reads "Shows/shows"; the entity row is the bare name.
      expect(
        within(recentGroup()).getByRole('option', { name: 'Shows/shows' })
      ).toBeInTheDocument()
      await user.click(within(recentGroup()).getByRole('option', { name: 'Shows' }))

      expect(mockPush).toHaveBeenCalledWith('/artists/shows')
      expect(storedRecents()).toEqual([entity, page])
    })

    it('opens the page from its recent and leaves the entity recent alone', async () => {
      const user = userEvent.setup()
      seedRecents([entity, page])
      renderWithProviders(<CommandPalette />)

      openPalette()
      await user.click(
        within(recentGroup()).getByRole('option', { name: 'Shows/shows' })
      )

      expect(mockPush).toHaveBeenCalledWith('/shows')
      expect(storedRecents()).toEqual([page, entity])
    })

    it('keeps the page recent when the entity is picked from results', async () => {
      const user = userEvent.setup()
      seedRecents([page])
      seedResult('artists', 'Shows', '/artists/shows')
      renderWithProviders(<CommandPalette />)

      openPalette()
      await user.type(screen.getByPlaceholderText(PLACEHOLDER), 'sho')
      await user.click(
        within(screen.getByRole('group', { name: 'Artists' })).getByRole('option', {
          name: 'Shows',
        })
      )

      expect(mockPush).toHaveBeenCalledWith('/artists/shows')
      expect(storedRecents()).toEqual([entity, page])
    })
  })
})

describe('CommandPalette — tag row official indicator (PSY-453)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    mockAuthContext.user = null
    mockAuthContext.isAuthenticated = false
  })

  it('renders the shared official indicator on official tag rows only', async () => {
    const user = userEvent.setup()
    mockEntitySearchResult = {
      data: {
        artists: [],
        venues: [],
        shows: [],
        releases: [],
        labels: [],
        festivals: [],
        tags: [
          {
            id: 1,
            slug: 'shoegaze',
            name: 'shoegaze',
            subtitle: 'Genre',
            entityType: 'tag',
            href: '/tags/shoegaze',
            isOfficial: true,
          },
          {
            id: 2,
            slug: 'dreampop',
            name: 'dreampop',
            subtitle: 'Genre',
            entityType: 'tag',
            href: '/tags/dreampop',
            isOfficial: false,
          },
        ],
      },
      isSearching: false,
      totalResults: 2,
      isFetching: false,
      searchError: false,
    }

    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    const input = screen.getByPlaceholderText('Search entities or go to page...')
    await user.type(input, 'sho')

    const markers = screen.getAllByRole('img', { name: 'Official tag' })
    expect(markers).toHaveLength(1)
    expect(markers[0]).toHaveAttribute('title', 'shoegaze (Official)')
  })
})

describe('CommandPalette — contextual Explore graph entries (PSY-366)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    mockAuthContext.user = null
    mockAuthContext.isAuthenticated = false
    mockPathname = '/'
    mockEntitySearchResult = {
      data: emptyEntityData,
      isSearching: false,
      totalResults: 0,
      isFetching: false,
      searchError: false,
    }
  })

  it('shows "Explore graph for this artist" on /artists/[slug]', async () => {
    mockPathname = '/artists/sunn-o'
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    expect(screen.getByText('Explore graph for this artist')).toBeInTheDocument()
  })

  it('does NOT show contextual graph entry on a non-entity page', async () => {
    // mockPathname stays at '/' from beforeEach.
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    expect(screen.queryByText('Explore graph for this artist')).not.toBeInTheDocument()
    expect(screen.queryByText('Explore graph for this venue')).not.toBeInTheDocument()
    expect(screen.queryByText('Explore graph for this scene')).not.toBeInTheDocument()
  })

  // PSY-1299: station pages carry an airplay graph; show pages + hub pages don't.
  it.each([
    ['/radio/kexp', true],
    ['/radio/wfmu/channel/give-the-drummer', true],
    ['/radio/kexp/the-morning-show', false], // show page
    ['/radio/playlists', false], // hub page
    ['/radio/new-releases', false], // hub page
    ['/radio', false],
  ])('station graph entry on %s → %s', (path, visible) => {
    mockPathname = path
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    const entry = screen.queryByText('Explore graph for this station')
    if (visible) {
      expect(entry).toBeInTheDocument()
    } else {
      expect(entry).not.toBeInTheDocument()
    }
  })
})

// PSY-725: when every backing search endpoint fails, the hook flips its
// `searchError` flag and the palette has to swap the silent empty state for
// an explicit outage banner. Otherwise users read "no matches" and retype.
describe('CommandPalette — search outage banner (PSY-725)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    mockAuthContext.user = null
    mockAuthContext.isAuthenticated = false
    mockEntitySearchResult = {
      data: emptyEntityData,
      isSearching: false,
      totalResults: 0,
      isFetching: false,
      searchError: true,
    }
  })

  it('renders the InlineErrorBanner when searchError is true and query is 2+ chars', async () => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    const input = screen.getByPlaceholderText('Search entities or go to page...')
    await user.type(input, 'doom')

    const banner = screen.getByTestId('entity-search-error-banner')
    expect(banner).toBeInTheDocument()
    expect(banner).toHaveTextContent(/Search is temporarily unavailable/i)
    // role="alert" is part of the banner contract — screen readers should
    // announce the outage immediately.
    expect(banner).toHaveAttribute('role', 'alert')
  })

  it('does NOT render the banner before the user types 2+ chars', async () => {
    renderWithProviders(<CommandPalette />)

    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

    // Palette open with searchError=true but no query yet — banner must
    // stay hidden so users see the static routes, not a stale outage flag.
    expect(screen.queryByTestId('entity-search-error-banner')).not.toBeInTheDocument()
  })
})

// PSY-934: the palette's admin routes are now DERIVED from the nav SSOT
// (adminNavGroups + adminTabHref in adminNav.ts) instead of a third hardcoded
// copy. This guards that coupling: every admin href must resolve to a real
// section, so a dead link like the old `?tab=pending-venue-edits` (which fell
// back to the Dashboard) can never ship again, and every nav section stays
// reachable via Cmd-K.
describe('CommandPalette — admin routes derived from nav SSOT (PSY-934)', () => {
  // The `?tab=` value an admin href resolves to. Dashboard is the bare /admin
  // (resolves to 'dashboard' in page.tsx via the isValidTab fallback).
  const tabOf = (href: string): string => {
    const url = new URL(href, 'https://x.test')
    return url.searchParams.get('tab') ?? 'dashboard'
  }

  it('every admin href resolves to a valid section (⊆ VALID_TABS)', () => {
    for (const route of adminRoutes) {
      expect(route.href.startsWith('/admin')).toBe(true)
      // isValidTab accepts the resolved tab — no Dashboard fallback for a
      // stale/typo'd tab. This is what the dead `pending-venue-edits` link
      // failed before this fix.
      expect(isValidTab(tabOf(route.href))).toBe(true)
    }
  })

  it('has no dead `pending-venue-edits` link (the PSY-934 regression)', () => {
    expect(adminRoutes.some(r => r.href.includes('pending-venue-edits'))).toBe(false)
  })

  it('covers exactly the nav SSOT sections, in order (Radio reachable via Cmd-K)', () => {
    const expectedTabs = adminNavGroups.flatMap(g => g.items.map(i => i.tab))
    expect(adminRoutes.map(r => tabOf(r.href))).toEqual(expectedTabs)
    // Radio was missing from the prior hardcoded copy; the SSOT includes it.
    expect(adminRoutes.some(r => r.href === adminTabHref('radio'))).toBe(true)
  })

  it('every admin route is admin-gated and prefixed', () => {
    for (const route of adminRoutes) {
      expect(route.requireAdmin).toBe(true)
      expect(route.label.startsWith('Admin: ')).toBe(true)
      expect(route.keywords).toContain('admin')
    }
  })
})

// Every group takes its heading colour and its rule from one shared class
// list. A group rendered without it would keep gray headings and get no rule
// above it, and nothing else here would notice.
describe('CommandPalette: every group shares the group styling', () => {
  const PLACEHOLDER = 'Search entities or go to page...'

  const openPalette = () =>
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

  const groups = () => Array.from(document.querySelectorAll('[cmdk-group]'))

  const headings = () =>
    groups().map(group => group.querySelector('[cmdk-group-heading]')?.textContent)

  const expectOneSharedStyling = () => {
    const classLists = new Set(groups().map(group => group.className))
    expect(classLists.size).toBe(1)
    const [classList] = classLists
    expect(classList).toContain('[&_[cmdk-group-heading]]:text-foreground')
    expect(classList).toContain('after-visible-group:border-separator')
  }

  // An admin on an artist page sees every group the palette can render.
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    mockAuthContext.user = { id: '1', email: 'admin@example.com', is_admin: true }
    mockAuthContext.isAuthenticated = true
    mockPathname = '/artists/sunn-o'
    mockEntitySearchResult = {
      data: emptyEntityData,
      isSearching: false,
      totalResults: 0,
      isFetching: false,
      searchError: false,
    }
  })

  it('styles Recent, Explore, Pages and Admin alike before a search', () => {
    localStorage.setItem('command-palette-recent-v2', JSON.stringify([{ label: 'Shows' }]))
    renderWithProviders(<CommandPalette />)

    openPalette()

    expect(headings()).toEqual(['Recent', 'Explore', 'Pages', 'Admin'])
    expectOneSharedStyling()
  })

  it('styles every entity group like the rest during a search', async () => {
    const user = userEvent.setup()
    const result = (entityType: string, name: string) => ({
      id: 7,
      slug: 'sunn',
      name,
      subtitle: null,
      entityType,
      href: `/${entityType}s/sunn`,
    })
    mockEntitySearchResult = {
      data: {
        artists: [result('artist', 'Sunn artist')],
        venues: [result('venue', 'Sunn venue')],
        shows: [],
        releases: [result('release', 'Sunn release')],
        labels: [result('label', 'Sunn label')],
        festivals: [result('festival', 'Sunn festival')],
        tags: [result('tag', 'Sunn tag')],
      },
      isSearching: false,
      totalResults: 6,
      isFetching: false,
      searchError: false,
    }
    renderWithProviders(<CommandPalette />)

    openPalette()
    await user.type(screen.getByPlaceholderText(PLACEHOLDER), 'sunn')

    expect(headings()).toEqual(
      expect.arrayContaining(['Artists', 'Venues', 'Releases', 'Labels', 'Festivals', 'Tags'])
    )
    expectOneSharedStyling()
  })
})

describe('CommandPalette: radio results', () => {
  const PLACEHOLDER = 'Search entities or go to page...'

  const openPalette = () =>
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true })
      )
    })

  const station = (id: number, name: string, href: string) => ({
    kind: 'station',
    id,
    name,
    hostName: null,
    subtitle: 'Station · Jersey City, NJ',
    href,
  })

  const show = (
    id: number,
    name: string,
    extra: { hostName?: string; subtitle?: string } = {}
  ) => ({
    kind: 'show',
    id,
    name,
    hostName: null,
    subtitle: 'WFMU',
    href: `/radio/wfmu/show-${id}`,
    ...extra,
  })

  const seedSearch = (radio: unknown[], data = emptyEntityData) => {
    mockEntitySearchResult = {
      data,
      radio,
      isSearching: false,
      totalResults: radio.length,
      isFetching: false,
      searchError: false,
    }
  }

  const search = async (text: string) => {
    const user = userEvent.setup()
    renderWithProviders(<CommandPalette />)
    openPalette()
    await user.type(screen.getByPlaceholderText(PLACEHOLDER), text)
    return user
  }

  const headings = () =>
    Array.from(document.querySelectorAll('[cmdk-group-heading]')).map(
      heading => heading.textContent
    )

  /** The Radio group's rows, top to bottom. */
  const radioRows = () => {
    const radioHeading = Array.from(
      document.querySelectorAll('[cmdk-group-heading]')
    ).find(heading => heading.textContent === 'Radio')
    const group = radioHeading?.closest('[cmdk-group]') as HTMLElement
    return within(group).getAllByRole('option')
  }

  const rowName = (row: HTMLElement) =>
    row.querySelector('span')?.firstChild?.textContent

  /** The names of the Radio group's rows, top to bottom. */
  const radioRowNames = () => radioRows().map(rowName)

  /**
   * The score cmdk's own filter gave a rendered radio row for what was last
   * typed. It is the score of what the palette really handed cmdk for that
   * row (its value and keywords), not of a string rebuilt here.
   */
  const cmdkOwnScore = (name: string) => {
    const row = radioRows().find(candidate => rowName(candidate) === name)
    const score = cmdkOwnScores.get(row?.getAttribute('data-value') ?? '')
    if (score === undefined) {
      throw new Error(`cmdk was not asked to score a radio row named "${name}"`)
    }
    return score
  }

  beforeEach(() => {
    vi.clearAllMocks()
    cmdkOwnScores.clear()
    localStorage.clear()
    mockAuthContext.user = null
    mockAuthContext.isAuthenticated = false
    mockPathname = '/'
  })

  it('puts the Radio group third, under Venues', async () => {
    const result = (entityType: string) => ({
      id: 7,
      slug: 'sunn',
      name: `Sunn ${entityType}`,
      subtitle: null,
      entityType,
      href: `/${entityType}s/sunn`,
    })
    seedSearch([show(1, 'Sunn radio')], {
      artists: [result('artist')],
      venues: [result('venue')],
      shows: [],
      releases: [result('release')],
      labels: [result('label')],
      festivals: [result('festival')],
      tags: [result('tag')],
    })

    await search('sunn')

    expect(headings().slice(0, 7)).toEqual([
      'Artists',
      'Venues',
      'Radio',
      'Releases',
      'Labels',
      'Festivals',
      'Tags',
    ])
  })

  // The two order tests below only guard anything while cmdk, left to itself,
  // would put the second row above the first. This states that premise on the
  // scores cmdk gave the rendered rows, so a cmdk release that scores
  // differently, or a change to what the palette hands cmdk for a row, fails
  // here and not silently.
  const expectCmdkAloneToReverse = (first: string, second: string) =>
    expect(cmdkOwnScore(second)).toBeGreaterThan(cmdkOwnScore(first))

  it('keeps stations above shows', async () => {
    seedSearch([station(8, 'Ken Radio', '/radio/ken-radio'), show(2, 'Ken')])

    await search('ken')

    expectCmdkAloneToReverse('Ken Radio', 'Ken')
    expect(radioRowNames()).toEqual(['Ken Radio', 'Ken'])
  })

  it('keeps shows in the order the search ranked them', async () => {
    seedSearch([show(1, 'Kentucky Fried'), show(2, 'Ken')])

    await search('ken')

    expectCmdkAloneToReverse('Kentucky Fried', 'Ken')
    expect(radioRowNames()).toEqual(['Kentucky Fried', 'Ken'])
  })

  it('keeps a show found by its host alone, with the host and the station', async () => {
    seedSearch([
      show(1, 'Wake', { hostName: 'Clay Pigeon' }),
      show(2, 'The Dusty Show', { hostName: 'Clay Pigeon', subtitle: 'Inactive · WFMU' }),
    ])

    await search('clay')

    const wake = screen.getByRole('option', { name: /^Wake/ })
    expect(within(wake).getByText('w/ Clay Pigeon')).toBeInTheDocument()
    expect(within(wake).getByText('WFMU')).toBeInTheDocument()
    const dusty = screen.getByRole('option', { name: /^The Dusty Show/ })
    expect(within(dusty).getByText('Inactive · WFMU')).toBeInTheDocument()
  })

  // The host is the last thing a row can match, so nothing follows it for a
  // typed space to match.
  it('keeps a show found by its host when a space is typed after the name', async () => {
    seedSearch([show(1, 'Wake', { hostName: 'Clay Pigeon' })])

    await search('clay pigeon ')

    expect(screen.getByRole('option', { name: /^Wake/ })).toBeInTheDocument()
  })

  it('shows no host credit for a show without one', async () => {
    seedSearch([show(1, 'Sydney')])

    await search('sydney')

    const row = screen.getByRole('option', { name: /^Sydney/ })
    expect(row).not.toHaveTextContent('w/')
  })

  // The rows on screen belong to the last finished search until the next one
  // answers, so one that no longer matches what is typed has to go.
  it('drops a radio row that no longer matches what is typed', async () => {
    seedSearch([show(1, 'Wake', { hostName: 'Clay Pigeon' })])

    await search('zzz')

    expect(screen.queryByRole('option', { name: /^Wake/ })).not.toBeInTheDocument()
  })

  it("opens a station's page", async () => {
    seedSearch([station(8, 'WFMU', '/radio/wfmu')])

    const user = await search('wfmu')
    await user.click(screen.getByRole('option', { name: /^WFMU/ }))

    expect(mockPush).toHaveBeenCalledWith('/radio/wfmu')
  })

  it("opens a show's page and offers it again under Recent", async () => {
    seedSearch([show(21, 'Wake', { hostName: 'Clay Pigeon' })])

    const user = await search('wake')
    await user.click(screen.getByRole('option', { name: /^Wake/ }))
    expect(mockPush).toHaveBeenLastCalledWith('/radio/wfmu/show-21')

    mockPush.mockClear()
    openPalette()
    await user.click(screen.getByRole('option', { name: 'Wake' }))

    expect(mockPush).toHaveBeenLastCalledWith('/radio/wfmu/show-21')
  })
})
