import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { CollectionList } from './CollectionList'
import type { Collection } from '../types'

// Mock AuthContext.
// Return type widened so individual tests can override `user`/`isAuthenticated`
// without TS narrowing from the default-null literal.
type MockAuthContextValue = {
  user: { id: string } | null
  isAuthenticated: boolean
  isLoading: boolean
  logout: () => void
}
const mockAuthContext = vi.fn<() => MockAuthContextValue>(() => ({
  user: null,
  isAuthenticated: false,
  isLoading: false,
  logout: vi.fn(),
}))
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => mockAuthContext(),
}))

// Mock next/navigation
const mockPush = vi.fn()
const mockReplace = vi.fn()
// The address bar is jsdom's own; every write to it re-renders the readers of
// `useSearchParams`, as Next's patched history does.
const addressListeners = new Set<() => void>()
const writeHistory = {
  pushState: window.history.pushState.bind(window.history),
  replaceState: window.history.replaceState.bind(window.history),
}
const goTo = (href: string) => {
  writeHistory.replaceState(null, '', href)
  addressListeners.forEach(notify => notify())
}
const setParam = (name: string, value: string) => {
  const params = new URLSearchParams(window.location.search)
  params.set(name, value)
  goTo(`/collections?${params}`)
}
const mockRouter = {
  push: vi.fn(),
  replace: (href: string, options: unknown) => {
    mockReplace(href, options)
    goTo(href)
  },
}
vi.mock('next/navigation', async () => {
  const { useMemo, useSyncExternalStore } = await import('react')
  return {
    useRouter: () => mockRouter,
    useSearchParams: () => {
      const search = useSyncExternalStore(
        notify => {
          addressListeners.add(notify)
          return () => addressListeners.delete(notify)
        },
        () => window.location.search
      )
      return useMemo(() => new URLSearchParams(search), [search])
    },
  }
})

// Mock collection hooks
const mockUseCollections = vi.fn()
const mockCollectionsEnabled = vi.fn()
const mockUseMyCollections = vi.fn()

// PSY-961: CollectionList no longer renders the create form (moved to the
// app-level CreateCollectionDrawer), so it only needs the browse-list hooks.
vi.mock('../hooks', () => ({
  useCollections: (params: unknown, options?: { enabled?: boolean }) => {
    mockCollectionsEnabled(options?.enabled)
    return mockUseCollections(params)
  },
  // PSY-580: Yours-tab hook now takes an optional `{ search }` arg. Forward
  // it to the spy so tests can assert the search box is wired through.
  useMyCollections: (params: unknown) => mockUseMyCollections(params),
}))

// Mock child components
vi.mock('./CollectionCard', () => ({
  CollectionCard: ({ collection }: { collection: Collection }) => (
    <article data-testid={`collection-card-${collection.id}`}>{collection.title}</article>
  ),
}))

vi.mock('@/components/shared', () => ({
  LoadingSpinner: () => <div data-testid="loading-spinner">Loading...</div>,
}))

vi.mock('@/components/ui/button', () => ({
  Button: ({ children, onClick, disabled, ...props }: {
    children: React.ReactNode
    onClick?: () => void
    disabled?: boolean
    [key: string]: unknown
  }) => (
    <button onClick={onClick} disabled={disabled} type={props.type as 'button' | 'reset' | 'submit' | undefined}>{children}</button>
  ),
}))

vi.mock('@/components/ui/input', () => ({
  Input: (props: React.InputHTMLAttributes<HTMLInputElement>) => <input {...props} />,
}))

// PSY-961: the Create drawer is now app-level; CollectionList's button just
// opens it. The form itself is tested in CreateCollectionForm.test.tsx.
const mockOpenCreateDrawer = vi.fn()
vi.mock('./CreateCollectionDrawer', () => ({
  useCreateCollectionDrawer: () => ({ openCreateDrawer: mockOpenCreateDrawer }),
}))

// Track the active tab value for selective rendering of TabsContent. Also
// expose the parent's `onValueChange` so the mocked TabsTrigger can fire
// it on click — needed by PSY-586 tests that assert tab clicks push the
// new `?tab=` to the URL.
let activeTabValue = 'all'
let activeOnValueChange: ((v: string) => void) | undefined

vi.mock('@/components/ui/tabs', () => ({
  Tabs: ({ children, value, onValueChange }: {
    children: React.ReactNode
    value: string
    onValueChange: (v: string) => void
  }) => {
    activeTabValue = value
    activeOnValueChange = onValueChange
    return (
      <div data-testid="tabs" data-value={value}>
        {children}
      </div>
    )
  },
  TabsList: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="tabs-list">{children}</div>
  ),
  TabsTrigger: ({ children, value }: { children: React.ReactNode; value: string }) => (
    <button
      data-testid={`tab-${value}`}
      role="tab"
      onClick={() => activeOnValueChange?.(value)}
    >
      {children}
    </button>
  ),
  TabsContent: ({ children, value }: { children: React.ReactNode; value: string }) => {
    // Only render the active tab's content to avoid duplicate elements
    if (value !== activeTabValue) return null
    return (
      <div data-testid={`tab-content-${value}`} role="tabpanel">{children}</div>
    )
  },
}))

function makeCollection(overrides: Partial<Collection> = {}): Collection {
  return {
    id: 1,
    title: 'Test Collection',
    slug: 'test-collection',
    description: 'A test collection',
    creator_id: 1,
    creator_name: 'testuser',
    collaborative: false,
    is_public: true,
    is_featured: false,
    display_mode: 'unranked',
    item_count: 5,
    subscriber_count: 3,
    contributor_count: 1,
    forks_count: 0,
    forked_from_collection_id: null,
    like_count: 0,
    user_likes_this: false,
    created_at: '2025-01-01T00:00:00Z',
    updated_at: '2025-01-01T00:00:00Z',
    ...overrides,
  }
}

describe('CollectionList', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    // PSY-586: clear tab/tag state between tests so the URL-driven
    // active-tab/tag derivation doesn't leak across cases. (URLSearchParams
    // is module-scoped and shared.)
    goTo('/collections')
    window.history.pushState = (_state, _unused, href) => {
      mockPush(href)
      goTo(String(href))
    }
    window.history.replaceState = (_state, _unused, href) => {
      mockReplace(href)
      goTo(String(href))
    }
    mockAuthContext.mockReturnValue({
      user: null,
      isAuthenticated: false,
      isLoading: false,
      logout: vi.fn(),
    })
    // Default: my collections returns empty
    mockUseMyCollections.mockReturnValue({
      data: { collections: [] },
      isLoading: false,
      error: null,
    })
  })

  describe('loading state', () => {
    it('shows loading spinner when loading and no data', () => {
      mockUseCollections.mockReturnValue({
        data: undefined,
        isLoading: true,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('loading-spinner')).toBeInTheDocument()
    })
  })

  describe('error state', () => {
    it('shows error message when fetch fails', () => {
      mockUseCollections.mockReturnValue({
        data: undefined,
        isLoading: false,
        error: new Error('Network error'),
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByText('Failed to load collections. Please try again later.')).toBeInTheDocument()
    })

    it('shows retry button on error', () => {
      const mockRefetch = vi.fn()
      mockUseCollections.mockReturnValue({
        data: undefined,
        isLoading: false,
        error: new Error('Network error'),
        refetch: mockRefetch,
      })
      render(<CollectionList />)
      expect(screen.getByText('Retry')).toBeInTheDocument()
    })

    it('retries the failed list on the Yours tab', async () => {
      const refetch = vi.fn()
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseMyCollections.mockReturnValue({
        data: undefined,
        isLoading: false,
        error: new Error('fail'),
        refetch,
      })
      setParam('tab', 'yours')
      const user = userEvent.setup()
      render(<CollectionList />)
      await user.click(screen.getByText('Retry'))
      expect(refetch).toHaveBeenCalledTimes(1)
    })

    it('calls refetch when retry clicked', async () => {
      const user = userEvent.setup()
      const mockRefetch = vi.fn()
      mockUseCollections.mockReturnValue({
        data: undefined,
        isLoading: false,
        error: new Error('Network error'),
        refetch: mockRefetch,
      })
      render(<CollectionList />)
      await user.click(screen.getByText('Retry'))
      expect(mockRefetch).toHaveBeenCalled()
    })
  })

  describe('empty state', () => {
    it('shows empty message when no collections', () => {
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByText('No collections yet')).toBeInTheDocument()
    })

    it('shows create CTA for authenticated user when empty', () => {
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByText('Be the first to create one!')).toBeInTheDocument()
    })

    it('shows sign-in prompt for unauthenticated user when empty', () => {
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByText('Sign in to create and curate your own collections.')).toBeInTheDocument()
    })
  })

  describe('with collections', () => {
    it('renders collection cards', () => {
      mockUseCollections.mockReturnValue({
        data: {
          collections: [
            makeCollection({ id: 1, title: 'Collection One' }),
            makeCollection({ id: 2, title: 'Collection Two' }),
          ],
        },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('collection-card-1')).toBeInTheDocument()
      expect(screen.getByTestId('collection-card-2')).toBeInTheDocument()
    })
  })

  describe('tabs', () => {
    it('renders All, Popular, Recent, Featured tabs for unauthenticated user', () => {
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('tab-all')).toBeInTheDocument()
      expect(screen.getByTestId('tab-popular')).toBeInTheDocument()
      expect(screen.getByTestId('tab-recent')).toBeInTheDocument()
      expect(screen.getByTestId('tab-featured')).toBeInTheDocument()
      expect(screen.queryByTestId('tab-yours')).not.toBeInTheDocument()
    })

    it('renders Yours tab for authenticated user', () => {
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('tab-yours')).toBeInTheDocument()
    })
  })

  describe('search', () => {
    it('renders search input', () => {
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByPlaceholderText('Search collections...')).toBeInTheDocument()
    })

    it('shows search empty state when no results found', async () => {
      const user = userEvent.setup()
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      const searchInput = screen.getByPlaceholderText('Search collections...')
      await user.type(searchInput, 'nonexistent')
      expect(await screen.findByText('No collections found')).toBeInTheDocument()
    })

    // PSY-580 regression: previously the Yours tab silently ignored the
    // search box because useMyCollections() didn't accept any params, so
    // every keystroke widened the cache hit but the rendered list never
    // narrowed. Verify the typed term flows into the hook now. Note:
    // useMyCollections is also called from the inline CreateCollectionForm
    // (with no args) so we filter to the call coming from the list view —
    // the one whose first arg is the params object.
    it('forwards search term to useMyCollections on the Yours tab', async () => {
      const user = userEvent.setup()
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      mockUseMyCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
      })

      // This test is named for the Yours tab, so it has to actually be on it.
      // It previously rendered the default (All) tab and asserted the search
      // term was forwarded anyway — codifying the wasted request PSY-1779
      // removed.
      setParam('tab', 'yours')
      render(<CollectionList />)
      const searchInput = screen.getByPlaceholderText('Search collections...')
      await user.type(searchInput, 'shoegaze')
      await waitFor(() => expect(new URLSearchParams(window.location.search).get('search')).toBe('shoegaze'))

      // CreateCollectionForm also invokes useMyCollections() with no args —
      // filter to the list view's call (the one that carries the search arg).
      const searchCalls = mockUseMyCollections.mock.calls.filter(
        (args: unknown[]) => args[0] !== undefined
      )
      expect(searchCalls.length).toBeGreaterThan(0)
      const lastSearchCall = searchCalls[searchCalls.length - 1]
      expect(lastSearchCall[0]).toEqual({ search: 'shoegaze' })
    })

    // PSY-1779: `myList` keys on `search`, so forwarding the term from a
    // public tab mints a cache entry per debounced keystroke and fires a
    // `/auth/collections?search=` that tab never renders.
    it('does NOT forward the search term from a public tab', async () => {
      const user = userEvent.setup()
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      mockUseMyCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
      })

      render(<CollectionList />)
      const searchInput = screen.getByPlaceholderText('Search collections...')
      await user.type(searchInput, 'shoegaze')
      await waitFor(() => expect(new URLSearchParams(window.location.search).get('search')).toBe('shoegaze'))

      const searchCalls = mockUseMyCollections.mock.calls.filter(
        (args: unknown[]) => args[0] !== undefined
      )
      // Guard the loop: it is non-vacuous today because the list view always
      // passes an object, but a future change that stops calling the hook on
      // public tabs would silently turn this assertion into a no-op.
      expect(searchCalls.length).toBeGreaterThan(0)
      for (const call of searchCalls) {
        expect(call[0]).toEqual({ search: undefined })
      }
    })

    // PSY-1779: because the term is not forwarded from public tabs, landing on
    // Yours with a search active is a cache miss and `keepPreviousData` shows
    // the UNSEARCHED library for one round trip. The house treatment for
    // "these rows answer a different query" is a 60% dim (ShowList,
    // VenueList, ArtistList) — apply it rather than presenting stale rows as
    // the answer.
    it('dims the Yours grid while showing placeholder data for a new search', () => {
      setParam('tab', 'yours')
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      mockUseMyCollections.mockReturnValue({
        data: { collections: [{ id: 1, title: 'Stale', slug: 'stale' }] },
        isLoading: false,
        error: null,
        isFetching: true,
        isPlaceholderData: true,
      })

      render(<CollectionList />)
      expect(screen.getAllByTestId('collection-grid-wrapper')[0]).toHaveClass(
        'opacity-60'
      )
    })

    // A same-key background revalidation must NOT dim — that is the bug the
    // `isPlaceholderData` term (rather than raw `isFetching`) exists to avoid.
    it('does not dim the Yours grid during a same-key refetch', () => {
      setParam('tab', 'yours')
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      mockUseMyCollections.mockReturnValue({
        data: { collections: [{ id: 1, title: 'Fresh', slug: 'fresh' }] },
        isLoading: false,
        error: null,
        isFetching: true,
        isPlaceholderData: false,
      })

      render(<CollectionList />)
      expect(
        screen.getAllByTestId('collection-grid-wrapper')[0]
      ).not.toHaveClass('opacity-60')
    })

    // No search → list view passes `{ search: undefined }`. Confirms the
    // empty case doesn't pass an empty string through (which would still
    // differ from undefined and could fragment the query cache).
    it('passes search: undefined when the box is empty', () => {
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      mockUseMyCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
      })

      render(<CollectionList />)
      // List-view call is the one with a params object (the form's call has
      // no args); confirm the params shape is `{ search: undefined }`.
      const listViewCall = mockUseMyCollections.mock.calls.find(
        (args: unknown[]) => args[0] !== undefined
      )
      expect(listViewCall).toBeDefined()
      expect(listViewCall![0]).toEqual({ search: undefined })
    })
  })

  describe('pages', () => {
    const publicPage = (total: number, overrides: object = {}) =>
      mockUseCollections.mockReturnValue({
        data: { collections: [makeCollection()], total },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
        ...overrides,
      })

    it('asks for 50 and links the other pages, filters included', () => {
      publicPage(124)
      goTo('/collections?tab=popular&type=artist&search=doom')
      render(<CollectionList />)

      expect(mockUseCollections).toHaveBeenLastCalledWith(
        expect.objectContaining({
          limit: 50,
          offset: 0,
          sort: 'popular',
          entityType: 'artist',
          search: 'doom',
        })
      )
      expect(screen.getByText('Showing 1–50 of 124 · Page 1 of 3')).toBeInTheDocument()
      expect(screen.getAllByRole('link', { name: 'Next' })[0]).toHaveAttribute(
        'href',
        '/collections?tab=popular&type=artist&search=doom&page=2'
      )
    })

    it('shows no control when everything fits on one page', () => {
      publicPage(50)
      render(<CollectionList />)
      expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
    })

    it('leaves the newest-first order of the Recent tab to the server', () => {
      publicPage(124)
      goTo('/collections?tab=recent&page=2')
      render(<CollectionList />)
      expect(mockUseCollections).toHaveBeenLastCalledWith(
        expect.objectContaining({ sort: 'recent', offset: 50 })
      )
    })

    it('starts over at page one when a tab, a type or the search changes', async () => {
      const user = userEvent.setup()
      publicPage(124)
      goTo('/collections?page=3')
      render(<CollectionList />)

      await user.click(screen.getByRole('button', { name: 'Artists' }))
      expect(mockPush).toHaveBeenLastCalledWith('/collections?type=artist')

      act(() => goTo('/collections?type=artist&page=2'))
      await user.click(screen.getByTestId('tab-popular'))
      expect(mockPush).toHaveBeenLastCalledWith('/collections?type=artist&tab=popular')

      act(() => goTo('/collections?page=2'))
      await user.type(screen.getByLabelText('Search collections'), 'doom')
      await waitFor(() =>
        expect(mockReplace).toHaveBeenLastCalledWith('/collections?search=doom')
      )
    })

    it('writes one history entry when the same tab is reported twice', () => {
      publicPage(124)
      render(<CollectionList />)
      const tab = screen.getByTestId('tab-popular')
      act(() => {
        fireEvent.click(tab)
        fireEvent.click(tab)
      })
      expect(mockPush).toHaveBeenCalledExactlyOnceWith('/collections?tab=popular')
    })

    it('keeps a search typed just before a tab is clicked', async () => {
      const user = userEvent.setup()
      publicPage(124)
      render(<CollectionList />)
      await user.type(screen.getByLabelText('Search collections'), 'doom')
      await user.click(screen.getByTestId('tab-popular'))
      expect(window.location.search).toBe('?search=doom&tab=popular')
    })

    it('never writes a search over the address of another page', async () => {
      const user = userEvent.setup()
      publicPage(1)
      render(<CollectionList />)
      await user.type(screen.getByLabelText('Search collections'), 'doom')
      // Back: the address is Home's before the list is hidden.
      writeHistory.replaceState(null, '', '/')
      await user.tab()
      await new Promise(resolve => setTimeout(resolve, 350))
      expect(window.location.pathname + window.location.search).toBe('/')
    })

    it('follows a search that Back or a link brings', () => {
      publicPage(1)
      render(<CollectionList />)
      act(() => goTo('/collections?search=doom'))
      expect(screen.getByLabelText('Search collections')).toHaveValue('doom')
      act(() => goTo('/collections'))
      expect(screen.getByLabelText('Search collections')).toHaveValue('')
    })

    it('sends a page past the end to the last page, claiming nothing on the way', () => {
      publicPage(124, { data: { collections: [], total: 124 } })
      goTo('/collections?page=999')
      render(<CollectionList />)
      expect(mockReplace).toHaveBeenCalledWith('/collections?page=3', { scroll: false })
    })

    it('does not page the Yours tab', () => {
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      publicPage(124)
      goTo('/collections?tab=yours&page=9')
      render(<CollectionList />)
      expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
      expect(mockReplace).not.toHaveBeenCalled()
      expect(mockCollectionsEnabled).toHaveBeenLastCalledWith(false)
    })
  })

  describe('create collection button', () => {
    it('shows create button for authenticated user', () => {
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      // Button and dialog title both render "Create Collection"; verify button exists
      const matches = screen.getAllByText('Create Collection')
      const button = matches.find(el => el.closest('button'))
      expect(button).toBeTruthy()
    })

    it('does not show create button for unauthenticated user', () => {
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      // Unauthenticated user should not see the header Create Collection button
      // (there may be a CTA in the empty state)
      const matches = screen.queryAllByText('Create Collection')
      const headerButton = matches.find(el => {
        const btn = el.closest('button')
        return btn && !btn.closest('[data-testid="tab-content-all"]')
      })
      expect(headerButton).toBeUndefined()
    })

    it('opens the app-level Create drawer when the Create button is clicked', async () => {
      // PSY-961: the form moved to the app-level CreateCollectionDrawer (tested
      // in CreateCollectionForm.test.tsx) — CollectionList's button just opens it.
      const user = userEvent.setup()
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      const button = screen
        .getAllByText('Create Collection')
        .map((el) => el.closest('button'))
        .find((b): b is HTMLButtonElement => b !== null)
      expect(button).toBeTruthy()
      await user.click(button!)
      expect(mockOpenCreateDrawer).toHaveBeenCalledTimes(1)
    })
  })

  // PSY-354: tag-filter URL plumbing.
  describe('tag filter (PSY-354)', () => {
    it('does not render the active-filter pill when ?tag is absent', () => {
      goTo('/collections')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(
        screen.queryByTestId('collection-tag-filter-pill')
      ).not.toBeInTheDocument()
    })

    it('renders the active-filter pill with tag slug when ?tag is set', () => {
      setParam('tag', 'phoenix')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      const pill = screen.getByTestId('collection-tag-filter-pill')
      expect(pill).toBeInTheDocument()
      expect(pill.textContent).toContain('phoenix')
      goTo('/collections')
    })

    it('passes tag from URL into useCollections params', () => {
      setParam('tag', 'best-of-2026')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      // The hook is called with tag set when ?tag is in the URL.
      expect(mockUseCollections).toHaveBeenCalledWith(
        expect.objectContaining({ tag: 'best-of-2026' })
      )
      goTo('/collections')
    })

    it('clears the filter without a history entry when X is clicked', async () => {
      const user = userEvent.setup()
      setParam('tag', 'phoenix')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      const clearBtn = screen.getByTestId('collection-tag-filter-clear')
      await user.click(clearBtn)
      expect(mockReplace).toHaveBeenCalled()
      goTo('/collections')
    })
  })

  // PSY-586: tab is URL-routable via `?tab=<value>`. Direct nav, bookmarks,
  // and shared links land on the right tab. Clicking a tab pushes the new
  // value (so back/forward restores the previous tab). Unknown values
  // silently fall back to All.
  describe('URL-driven tab (PSY-586)', () => {
    it('lands on All when no ?tab= is present', () => {
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('tabs')).toHaveAttribute('data-value', 'all')
    })

    it('lands on All when ?tab=all is explicit', () => {
      setParam('tab', 'all')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('tabs')).toHaveAttribute('data-value', 'all')
    })

    it('lands on Popular when ?tab=popular', () => {
      setParam('tab', 'popular')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('tabs')).toHaveAttribute('data-value', 'popular')
    })

    it('lands on Recent when ?tab=recent', () => {
      setParam('tab', 'recent')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('tabs')).toHaveAttribute('data-value', 'recent')
    })

    it('lands on Featured when ?tab=featured', () => {
      setParam('tab', 'featured')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('tabs')).toHaveAttribute('data-value', 'featured')
    })

    it('lands on Yours when ?tab=yours and user is authenticated', () => {
      mockAuthContext.mockReturnValue({
        user: { id: '1' },
        isAuthenticated: true,
        isLoading: false,
        logout: vi.fn(),
      })
      setParam('tab', 'yours')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('tabs')).toHaveAttribute('data-value', 'yours')
    })

    // Auth-gate edge case: ?tab=yours for a logged-out user. The Yours tab
    // isn't rendered, so Radix would highlight nothing. Coerce to All.
    it('falls back to All when ?tab=yours but user is unauthenticated', () => {
      setParam('tab', 'yours')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      expect(screen.getByTestId('tabs')).toHaveAttribute('data-value', 'all')
    })

    it('falls back to All silently when ?tab= is an unknown value', () => {
      setParam('tab', 'garbage')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      // No error, no toast, no console output — just renders All silently.
      expect(screen.getByTestId('tabs')).toHaveAttribute('data-value', 'all')
      // And we don't try to "fix" the URL — push/replace must not fire on
      // mount, only on user interaction. (Library page does a replace-on-
      // mount cleanup; PSY-586 chose silent fallback to keep behaviour
      // predictable for shared links.)
      expect(mockPush).not.toHaveBeenCalled()
      expect(mockReplace).not.toHaveBeenCalled()
    })

    it('pushes ?tab=popular to the URL when the Popular tab is clicked', async () => {
      const user = userEvent.setup()
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      await user.click(screen.getByTestId('tab-popular'))
      expect(mockPush).toHaveBeenCalledWith(
        '/collections?tab=popular'
      )
      // Push, not replace, so back/forward restores the previous tab.
      expect(mockReplace).not.toHaveBeenCalled()
    })

    it('omits tab=all from the URL when the All tab is clicked from another tab', async () => {
      const user = userEvent.setup()
      setParam('tab', 'popular')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      await user.click(screen.getByTestId('tab-all'))
      // All is the default, so we drop the param entirely instead of
      // emitting `?tab=all`. Cleaner URLs; back-button still works.
      expect(mockPush).toHaveBeenCalledWith(
        '/collections'
      )
    })

    it('preserves unrelated query params (e.g. ?tag=) when pushing tab change', async () => {
      const user = userEvent.setup()
      setParam('tag', 'phoenix')
      mockUseCollections.mockReturnValue({
        data: { collections: [] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
      render(<CollectionList />)
      await user.click(screen.getByTestId('tab-recent'))
      // Tag filter (PSY-354) must survive the tab navigation — both are
      // independent URL state, so the user's filter shouldn't reset just
      // because they switched tabs.
      expect(mockPush).toHaveBeenCalledWith(
        expect.stringMatching(/^\/collections\?/)
      )
      const pushedUrl = mockPush.mock.calls[0]?.[0] as string
      expect(pushedUrl).toContain('tab=recent')
      expect(pushedUrl).toContain('tag=phoenix')
    })
  })

  // ──────────────────────────────────────────────
  // PSY-905: entity-type filter chips (PSY-895 D1)
  // ──────────────────────────────────────────────

  describe('PSY-905 entity-type filter chips', () => {
    beforeEach(() => {
      mockUseCollections.mockReturnValue({
        data: { collections: [makeCollection()] },
        isLoading: false,
        error: null,
        refetch: vi.fn(),
      })
    })

    it('renders the All types chip plus one chip per entity type', () => {
      render(<CollectionList />)

      const group = screen.getByRole('group', {
        name: 'Filter by entity type',
      })
      const chips = within(group).getAllByRole('button')
      // All types + artist/release/label/show/venue/festival
      expect(chips).toHaveLength(7)
      expect(
        within(group).getByRole('button', { name: 'All types' })
      ).toBeInTheDocument()
      expect(
        within(group).getByRole('button', { name: 'Artists' })
      ).toBeInTheDocument()
      expect(
        within(group).getByRole('button', { name: 'Festivals' })
      ).toBeInTheDocument()
    })

    it('marks only the active chip as pressed; defaults to All types', () => {
      render(<CollectionList />)

      const group = screen.getByRole('group', {
        name: 'Filter by entity type',
      })
      expect(
        within(group).getByRole('button', { name: 'All types' })
      ).toHaveAttribute('aria-pressed', 'true')
      expect(
        within(group).getByRole('button', { name: 'Artists' })
      ).toHaveAttribute('aria-pressed', 'false')
    })

    it('clicking a chip filters the public query by that entity type', async () => {
      const user = userEvent.setup()
      render(<CollectionList />)

      await user.click(screen.getByRole('button', { name: 'Artists' }))

      expect(mockUseCollections).toHaveBeenLastCalledWith(
        expect.objectContaining({ entityType: 'artist' })
      )
      expect(
        screen.getByRole('button', { name: 'Artists' })
      ).toHaveAttribute('aria-pressed', 'true')
      expect(
        screen.getByRole('button', { name: 'All types' })
      ).toHaveAttribute('aria-pressed', 'false')
    })

    it('chips use the DS Badge square shape — no rounded-full (PSY-895 D1)', () => {
      // PSY-895 D1 drops rounded-full per the DS editorial direction; chips
      // adopt the Badge primitive's square-ish rounded-md shape.
      // NOTE: this test (and the active-fill test below) intentionally
      // asserts class names owned by components/ui/badge.tsx — they are
      // design-lock guards for the PSY-895 AC. If a DS refactor renames the
      // Badge variant tokens, update these assertions alongside badge.tsx.
      render(<CollectionList />)

      const group = screen.getByRole('group', {
        name: 'Filter by entity type',
      })
      for (const chip of within(group).getAllByRole('button')) {
        expect(chip.className).not.toContain('rounded-full')
        expect(chip.className).toContain('rounded-md')
      }
    })

    it('active chip uses the subtle secondary fill, not the solid primary (PSY-895 D1)', () => {
      render(<CollectionList />)

      const activeChip = screen.getByRole('button', { name: 'All types' })
      const inactiveChip = screen.getByRole('button', { name: 'Artists' })
      // Active = DS Badge secondary variant (subtle), never the loud
      // primary fill that out-shouted the mode tabs pre-redesign.
      expect(activeChip.className).toContain('bg-secondary')
      expect(activeChip.className).not.toContain('bg-primary')
      // Inactive = outline shape with muted text.
      expect(inactiveChip.className).not.toContain('bg-secondary')
      expect(inactiveChip.className).toContain('text-muted-foreground')
    })
  })
})
