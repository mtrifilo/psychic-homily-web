import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createWrapper } from '@/test/utils'

// Single source of truth for the mocked auth state, mirroring the real
// AuthContext's invariant that `isAuthenticated` is DERIVED from `authStatus`.
let mockAuthStatus: 'pending' | 'authenticated' | 'anonymous' = 'anonymous'

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({
    authStatus: mockAuthStatus,
    isAuthenticated: mockAuthStatus === 'authenticated',
    user: mockAuthStatus === 'authenticated' ? { id: 42 } : null,
  }),
}))

// Create mocks
const mockApiRequest = vi.fn()

// Mock the api module
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  API_ENDPOINTS: {
    SAVED_SHOWS: {
      LIST: '/saved-shows',
      SAVE: (id: number) => `/saved-shows/${id}`,
      UNSAVE: (id: number) => `/saved-shows/${id}`,
    },
    SAVE_COUNTS: {
      SHOW: (id: number) => `/shows/${id}/saves`,
      BATCH: '/shows/saves/batch',
    },
  },
}))

// Mock queryClient module
vi.mock('@/lib/queryClient', () => ({
  queryKeys: {
    savedShows: {
      listPrefix: (userId?: string) => [
        'savedShows',
        'list',
        userId ?? null,
      ],
      list: (
        userId?: string,
        limit: number = 50,
        offset: number = 0,
        timeFilter?: 'upcoming' | 'past'
      ) => [
        'savedShows',
        'list',
        userId ?? null,
        { limit, offset, timeFilter },
      ],
      infiniteList: (
        userId: string | undefined,
        timeFilter: 'upcoming' | 'past'
      ) => ['savedShows', 'infiniteList', userId ?? null, timeFilter],
      infiniteListPrefix: (userId?: string) => [
        'savedShows',
        'infiniteList',
        userId ?? null,
      ],
      count: (
        showId: number,
        isAuthenticated: boolean,
        userId?: string | number
      ) => ['savedShows', 'count', isAuthenticated, userId ?? null, showId],
      all: ['savedShows'],
      countBatchPrefix: (userId?: string | number) => [
        'savedShows',
        'countBatch',
        true,
        userId ?? null,
      ],
      countBatch: (
        showIds: number[],
        isAuthenticated: boolean,
        userId?: string | number
      ) => [
        'savedShows',
        'countBatch',
        isAuthenticated,
        userId ?? null,
        showIds,
      ],
    },
    charts: { personalRoot: ['charts', 'personal'] },
  },
}))

// The real helper runs against the real client; the spy records which keys
// each mutation refetches.
vi.mock('@/lib/refetchAfterMutation', async importOriginal => {
  const actual =
    await importOriginal<typeof import('@/lib/refetchAfterMutation')>()
  return { refetchAfterMutation: vi.fn(actual.refetchAfterMutation) }
})

// Import hooks after mocks are set up (queryKeys resolves to the mock above)
import { queryKeys } from '@/lib/queryClient'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import {
  useInfiniteSavedShows,
  useSavedShows,
  useSaveShow,
  useShowSaveCount,
  useShowSaveCountBatch,
  useUnsaveShow,
  useSaveShowToggle,
  unsaveShowMutationKey,
} from './useSavedShows'

// The write-side rule (see AuthStatus in lib/context/AuthContext): the save
// count's key carries `isAuthenticated`, which is false during the unsettled
// window, and a request issued there carries the viewer's cookie — so an
// unguarded fetch writes a signed-in viewer's `is_saved` under the viewer-less
// key, where it outlives the session that produced it.
describe('show save-count reads and the unsettled window', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
    mockAuthStatus = 'anonymous'
  })

  it('does not read the save count while auth is unsettled', () => {
    mockAuthStatus = 'pending'
    const { result } = renderHook(() => useShowSaveCount(7, false), {
      wrapper: createWrapper(),
    })

    expect(result.current.fetchStatus).toBe('idle')
    expect(mockApiRequest).not.toHaveBeenCalled()
  })

  it('reads the public save count once auth settles anonymous', async () => {
    mockApiRequest.mockResolvedValueOnce({ save_count: 3, is_saved: false })
    const { result } = renderHook(() => useShowSaveCount(7, false), {
      wrapper: createWrapper(),
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledWith('/shows/7/saves', {
      method: 'GET',
    })
  })

  it('does not read the batch save counts while auth is unsettled', () => {
    mockAuthStatus = 'pending'
    const { result } = renderHook(() => useShowSaveCountBatch([1, 2], false), {
      wrapper: createWrapper(),
    })

    expect(result.current.fetchStatus).toBe('idle')
    expect(mockApiRequest).not.toHaveBeenCalled()
  })

  it('reads the batch save counts once auth settles anonymous', async () => {
    mockApiRequest.mockResolvedValueOnce({ saves: {} })
    const { result } = renderHook(() => useShowSaveCountBatch([1, 2], false), {
      wrapper: createWrapper(),
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalled()
  })
})

describe('useSavedShows', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  // A saved list held by the server, answering any offset and limit.
  function serveSavedShows(ids: number[]) {
    mockApiRequest.mockImplementation((url: string, init?: RequestInit) => {
      if (init?.method === 'DELETE') {
        const removed = Number(url.split('/').pop())
        ids = ids.filter(id => id !== removed)
        return Promise.resolve({ success: true })
      }
      const params = new URL(url, 'http://test').searchParams
      const offset = Number(params.get('offset'))
      const limit = Number(params.get('limit'))
      return Promise.resolve({
        shows: ids.slice(offset, offset + limit).map(id => ({ id })),
        total: ids.length,
        limit,
        offset,
      })
    })
  }
  const range = (count: number) =>
    Array.from({ length: count }, (_, index) => index + 1)
  const listRequests = () =>
    mockApiRequest.mock.calls
      .map(([url]) => String(url))
      .filter(url => url.startsWith('/saved-shows?'))

  function renderLibraryList() {
    return renderHook(
      () => {
        // Read during render: the hook re-renders only for fields read there.
        const { data, hasNextPage, isSuccess, fetchNextPage } =
          useInfiniteSavedShows('upcoming', '1')
        return {
          list: { data, hasNextPage, isSuccess, fetchNextPage },
          unsave: useUnsaveShow({ syncMode: 'patch-infinite', userId: '1' }),
        }
      },
      { wrapper: createWrapper() }
    )
  }

  it('loads four rows, fills to fifty, then brings fifty at a time', async () => {
    serveSavedShows(range(137))
    const { result } = renderLibraryList()
    await waitFor(() => expect(result.current.list.isSuccess).toBe(true))

    for (let page = 0; page < 3; page++) {
      await act(async () => {
        await result.current.list.fetchNextPage()
      })
    }

    expect(listRequests()).toEqual([
      '/saved-shows?limit=4&offset=0&time_filter=upcoming',
      '/saved-shows?limit=46&offset=4&time_filter=upcoming',
      '/saved-shows?limit=50&offset=50&time_filter=upcoming',
      '/saved-shows?limit=50&offset=100&time_filter=upcoming',
    ])
    await waitFor(() => expect(result.current.list.hasNextPage).toBe(false))
    expect(
      result.current.list.data?.pages.flatMap(page => page.shows.map(s => s.id))
    ).toEqual(range(137))
  })

  it('neither skips nor repeats a row after unsaves from loaded pages', async () => {
    serveSavedShows(range(137))
    const { result } = renderLibraryList()
    await waitFor(() => expect(result.current.list.isSuccess).toBe(true))
    await act(async () => {
      await result.current.list.fetchNextPage()
    })
    await act(async () => {
      await result.current.unsave.mutateAsync(2)
      await result.current.unsave.mutateAsync(30)
    })
    for (let page = 0; page < 2; page++) {
      await act(async () => {
        await result.current.list.fetchNextPage()
      })
    }

    await waitFor(() => expect(result.current.list.hasNextPage).toBe(false))
    expect(
      result.current.list.data?.pages.flatMap(page => page.shows.map(s => s.id))
    ).toEqual(range(137).filter(id => id !== 2 && id !== 30))
  })

  it('still offers the rest once unsaves have emptied the loaded page', async () => {
    serveSavedShows(range(10))
    const { result } = renderLibraryList()
    await waitFor(() => expect(result.current.list.isSuccess).toBe(true))
    await act(async () => {
      for (const id of [1, 2, 3, 4]) await result.current.unsave.mutateAsync(id)
    })
    await act(async () => {
      await result.current.list.fetchNextPage()
    })

    expect(listRequests().at(-1)).toBe(
      '/saved-shows?limit=50&offset=0&time_filter=upcoming'
    )
    await waitFor(() =>
      expect(
        result.current.list.data?.pages.flatMap(page => page.shows.map(s => s.id))
      ).toEqual([5, 6, 7, 8, 9, 10])
    )
  })

  it('isolates infinite saved-show caches by user identity', async () => {
    mockApiRequest
      .mockResolvedValueOnce({
        shows: [{ id: 1, title: 'Alice show' }],
        total: 1,
        limit: 4,
        offset: 0,
      })
      .mockResolvedValueOnce({
        shows: [{ id: 2, title: 'Bob show' }],
        total: 1,
        limit: 4,
        offset: 0,
      })
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )

    const alice = renderHook(() => useInfiniteSavedShows('upcoming', '1'), {
      wrapper,
    })
    await waitFor(() => expect(alice.result.current.isSuccess).toBe(true))
    expect(alice.result.current.data?.pages[0].shows[0].title).toBe(
      'Alice show'
    )
    alice.unmount()

    const bob = renderHook(() => useInfiniteSavedShows('upcoming', '2'), {
      wrapper,
    })
    await waitFor(() => expect(bob.result.current.isSuccess).toBe(true))
    expect(bob.result.current.data?.pages[0].shows[0].title).toBe('Bob show')
    expect(mockApiRequest).toHaveBeenCalledTimes(2)
  })

  it('patches infinite Library pages and resumes at the shifted offset', async () => {
    mockApiRequest
      .mockResolvedValueOnce({ success: true })
      .mockResolvedValueOnce({
        shows: [{ id: 105 }],
        total: 104,
        limit: 100,
        offset: 103,
      })
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const queryKey = queryKeys.savedShows.infiniteList('1', 'upcoming')
    queryClient.setQueryData(queryKey, {
      pages: [
        {
          shows: [{ id: 1 }, { id: 2 }, { id: 3 }, { id: 4 }],
          total: 105,
          limit: 4,
          offset: 0,
        },
        {
          shows: Array.from({ length: 100 }, (_, index) => ({ id: index + 5 })),
          total: 105,
          limit: 100,
          offset: 4,
        },
      ],
      pageParams: [
        { limit: 4, offset: 0 },
        { limit: 100, offset: 4 },
      ],
    })
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )

    const narrowListKey = queryKeys.savedShows.list('1')
    queryClient.setQueryData(narrowListKey, {
      shows: [],
      total: 0,
      limit: 50,
      offset: 0,
    })
    const { result } = renderHook(
      () => useUnsaveShow({ syncMode: 'patch-infinite', userId: '1' }),
      { wrapper }
    )
    await act(async () => {
      await result.current.mutateAsync(1)
    })

    const cached = queryClient.getQueryData<{
      pages: Array<{ shows: Array<{ id: number }>; total: number }>
    }>(queryKey)
    expect(cached?.pages[0].shows).toEqual([{ id: 2 }, { id: 3 }, { id: 4 }])
    expect(cached?.pages[0].total).toBe(104)
    expect(cached?.pages[1].total).toBe(104)
    expect(refetchAfterMutation).toHaveBeenCalledWith(
      queryClient,
      queryKeys.savedShows.listPrefix('1'),
      queryKeys.savedShows.countBatchPrefix('1'),
      ['savedShows', 'countBatch', false, null],
      queryKeys.savedShows.count(1, true, '1'),
      queryKeys.savedShows.count(1, false)
    )
    // The narrow refetch has landed once the plain list is marked; the
    // patched infinite pages must not have been marked with it.
    await waitFor(() =>
      expect(queryClient.getQueryState(narrowListKey)?.isInvalidated).toBe(true)
    )
    expect(queryClient.getQueryState(queryKey)?.isInvalidated).toBe(false)

    const infinite = renderHook(() => useInfiniteSavedShows('upcoming', '1'), {
      wrapper,
    })
    await act(async () => {
      await infinite.result.current.fetchNextPage()
    })
    expect(mockApiRequest).toHaveBeenNthCalledWith(
      2,
      '/saved-shows?limit=50&offset=103&time_filter=upcoming',
      { method: 'GET' }
    )
  })

  it('fetches saved shows list', async () => {
    const mockResponse = {
      shows: [
        { id: 1, title: 'Show 1', saved_at: '2025-01-15T00:00:00Z' },
        { id: 2, title: 'Show 2', saved_at: '2025-01-14T00:00:00Z' },
      ],
      total: 2,
    }
    mockApiRequest.mockResolvedValueOnce(mockResponse)
    mockAuthStatus = 'authenticated'

    const { result } = renderHook(() => useSavedShows({ userId: '42' }), {
      wrapper: createWrapper(),
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(
      '/saved-shows?limit=50&offset=0',
      expect.objectContaining({
        method: 'GET',
      })
    )
  })

  it('supports pagination with limit and offset', async () => {
    mockApiRequest.mockResolvedValueOnce({ shows: [], total: 0 })
    mockAuthStatus = 'authenticated'

    const { result } = renderHook(
      () => useSavedShows({ limit: 20, offset: 40, userId: '42' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(
      '/saved-shows?limit=20&offset=40',
      expect.objectContaining({
        method: 'GET',
      })
    )
  })

  it.each(['upcoming', 'past'] as const)(
    'includes the %s time filter in the request and query key',
    async timeFilter => {
      mockApiRequest.mockResolvedValueOnce({
        shows: [],
        total: 0,
        limit: 100,
        offset: 0,
      })

      const queryClient = new QueryClient({
        defaultOptions: { queries: { retry: false } },
      })
      const wrapper = ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      )

      mockAuthStatus = 'authenticated'
      const { result } = renderHook(
        () => useSavedShows({ limit: 100, timeFilter, userId: '42' }),
        { wrapper }
      )

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        `/saved-shows?limit=100&offset=0&time_filter=${timeFilter}`,
        expect.objectContaining({ method: 'GET' })
      )
      expect(
        queryClient.getQueryData(
          queryKeys.savedShows.list('42', 100, 0, timeFilter)
        )
      ).toEqual(expect.objectContaining({ total: 0 }))
    }
  )

  it('handles empty saved shows list', async () => {
    mockApiRequest.mockResolvedValueOnce({ shows: [], total: 0 })
    mockAuthStatus = 'authenticated'

    const { result } = renderHook(() => useSavedShows({ userId: '42' }), {
      wrapper: createWrapper(),
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
  })

  // The write-side rule lives in the hook: a viewer-less key must never be
  // written from a request that carries the viewer's cookie.
  it.each([
    ['auth is unsettled', 'pending' as const, '42'],
    ['no viewer id is supplied', 'authenticated' as const, undefined],
  ])('stays idle while %s', (_label, status, userId) => {
    mockAuthStatus = status
    const { result } = renderHook(() => useSavedShows({ userId }), {
      wrapper: createWrapper(),
    })
    expect(result.current.fetchStatus).toBe('idle')
    expect(mockApiRequest).not.toHaveBeenCalled()
  })
})

describe('useSaveShow', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  it('saves a show with correct endpoint', async () => {
    mockApiRequest.mockResolvedValueOnce({
      message: 'Show saved',
      saved_at: '2025-01-15T12:00:00Z',
    })

    const { result } = renderHook(() => useSaveShow(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate(100)
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(
      '/saved-shows/100',
      expect.objectContaining({
        method: 'POST',
      })
    )
  })

  it('invalidates saved shows on success', async () => {
    mockApiRequest.mockResolvedValueOnce({ message: 'Saved' })

    const { result } = renderHook(() => useSaveShow(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate(200)
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(refetchAfterMutation).toHaveBeenCalledWith(
      expect.anything(),
      queryKeys.savedShows.all
    )
    expect(refetchAfterMutation).toHaveBeenCalledWith(
      expect.anything(),
      queryKeys.charts.personalRoot
    )
  })

  it('handles save errors', async () => {
    const error = new Error('Already saved')
    Object.assign(error, { status: 409 })
    mockApiRequest.mockRejectedValueOnce(error)

    const { result } = renderHook(() => useSaveShow(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate(300)
    })

    await waitFor(() => expect(result.current.isError).toBe(true))

    expect(result.current.error).toBeDefined()
    expect(refetchAfterMutation).toHaveBeenCalledWith(
      expect.anything(),
      queryKeys.charts.personalRoot
    )
  })
})

describe('useUnsaveShow', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  it('unsaves a show with correct endpoint', async () => {
    mockApiRequest.mockResolvedValueOnce({
      message: 'Show removed from saved list',
    })

    const { result } = renderHook(() => useUnsaveShow(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate(400)
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(
      '/saved-shows/400',
      expect.objectContaining({
        method: 'DELETE',
      })
    )
  })

  it('invalidates saved shows on success', async () => {
    mockApiRequest.mockResolvedValueOnce({ message: 'Unsaved' })

    const { result } = renderHook(() => useUnsaveShow(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate(500)
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(refetchAfterMutation).toHaveBeenCalledWith(
      expect.anything(),
      queryKeys.savedShows.all
    )
    expect(refetchAfterMutation).toHaveBeenCalledWith(
      expect.anything(),
      queryKeys.charts.personalRoot
    )
  })

  it('handles unsave errors', async () => {
    const error = new Error('Show not in saved list')
    Object.assign(error, { status: 404 })
    mockApiRequest.mockRejectedValueOnce(error)

    const { result } = renderHook(() => useUnsaveShow(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate(600)
    })

    await waitFor(() => expect(result.current.isError).toBe(true))

    expect(result.current.error).toBeDefined()
    expect(refetchAfterMutation).toHaveBeenCalledWith(
      expect.anything(),
      queryKeys.charts.personalRoot
    )
  })
})

describe('useSaveShowToggle', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  it('toggle saves an unsaved show', async () => {
    mockApiRequest.mockResolvedValueOnce({ message: 'Saved' })

    const { result } = renderHook(() => useSaveShowToggle(900, false), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      await result.current.toggle()
    })

    expect(mockApiRequest).toHaveBeenCalledWith(
      '/saved-shows/900',
      expect.objectContaining({ method: 'POST' })
    )
  })

  it('toggle unsaves a saved show', async () => {
    mockApiRequest.mockResolvedValueOnce({ message: 'Unsaved' })

    const { result } = renderHook(() => useSaveShowToggle(1000, true), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      await result.current.toggle()
    })

    expect(mockApiRequest).toHaveBeenCalledWith(
      '/saved-shows/1000',
      expect.objectContaining({ method: 'DELETE' })
    )
  })

  // Library's rows unsave through this toggle. Their lists can hold many
  // loaded pages, so the unsave must patch the row out rather than refetch
  // every page in both buckets.
  // Library serializes page loads against unsaves by this key; a heart's
  // unsave that ran unkeyed would slip past that gate.
  it('runs its unsave under the shared unsave mutation key', async () => {
    let resolveDelete: (v: unknown) => void = () => {}
    mockApiRequest.mockImplementationOnce(
      () => new Promise(res => { resolveDelete = res })
    )
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )

    const { result } = renderHook(
      () => useSaveShowToggle(1200, true, '7', 'patch-infinite'),
      { wrapper }
    )
    let toggling: Promise<void> = Promise.resolve()
    act(() => {
      toggling = result.current.toggle()
    })

    await waitFor(() =>
      expect(
        queryClient.isMutating({ mutationKey: unsaveShowMutationKey })
      ).toBe(1)
    )
    await act(async () => {
      resolveDelete({ message: 'Unsaved' })
      await toggling
    })
    expect(queryClient.isMutating({ mutationKey: unsaveShowMutationKey })).toBe(0)
  })

  it('patches the infinite lists on unsave when asked to', async () => {
    mockApiRequest.mockResolvedValueOnce({ message: 'Unsaved' })
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const infiniteKey = queryKeys.savedShows.infiniteList('7', 'upcoming')
    queryClient.setQueryData(infiniteKey, {
      pages: [{ shows: [{ id: 1100 }, { id: 1101 }], total: 2, limit: 4, offset: 0 }],
      pageParams: [{ limit: 4, offset: 0 }],
    })
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )

    const { result } = renderHook(
      () => useSaveShowToggle(1100, true, '7', 'patch-infinite'),
      { wrapper }
    )
    await act(async () => {
      await result.current.toggle()
    })

    const cached = queryClient.getQueryData<{
      pages: Array<{ shows: Array<{ id: number }>; total: number }>
    }>(infiniteKey)
    expect(cached?.pages[0].shows).toEqual([{ id: 1101 }])
    expect(cached?.pages[0].total).toBe(1)
    expect(refetchAfterMutation).not.toHaveBeenCalledWith(
      expect.anything(),
      queryKeys.savedShows.all
    )
  })

  // Optimistic-update guard: assert the CACHE is patched, not just that a
  // request fired. A render-only stub of `toggle` would pass a request-only
  // assertion even with the optimistic wiring deleted.

  it('optimistically bumps the cached count before the mutation resolves', async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const countKey = ['savedShows', 'count', true, null, 1400]
    queryClient.setQueryData(countKey, {
      show_id: 1400,
      save_count: 4,
      is_saved: false,
    })

    // Hold the mutation open so we can observe the pre-resolution cache state.
    let resolveSave: (v: unknown) => void = () => {}
    mockApiRequest.mockImplementationOnce(
      () =>
        new Promise(res => {
          resolveSave = res
        })
    )

    const { result } = renderHook(() => useSaveShowToggle(1400, false), {
      wrapper: ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      ),
    })

    let toggling: Promise<void>
    await act(async () => {
      toggling = result.current.toggle()
      await Promise.resolve()
    })

    // Optimistic: count +1 and is_saved flipped BEFORE the server replied.
    expect(queryClient.getQueryData(countKey)).toEqual({
      show_id: 1400,
      save_count: 5,
      is_saved: true,
    })

    await act(async () => {
      resolveSave({ message: 'Saved' })
      await toggling!
    })
  })

  it('rolls the cached count back when the mutation fails', async () => {
    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    const countKey = ['savedShows', 'count', true, null, 1500]
    queryClient.setQueryData(countKey, {
      show_id: 1500,
      save_count: 4,
      is_saved: false,
    })

    mockApiRequest.mockRejectedValueOnce(new Error('Network error'))

    const { result } = renderHook(() => useSaveShowToggle(1500, false), {
      wrapper: ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      ),
    })

    await act(async () => {
      try {
        await result.current.toggle()
      } catch {
        // expected
      }
    })

    // Rollback restores the pre-toggle count and saved state.
    expect(queryClient.getQueryData(countKey)).toEqual({
      show_id: 1500,
      save_count: 4,
      is_saved: false,
    })
    // The optimistic premise may itself have been stale, so the failure
    // re-syncs the whole saved-shows family from the server.
    expect(refetchAfterMutation).toHaveBeenCalledWith(
      queryClient,
      queryKeys.savedShows.all
    )
  })

  it('never drives the cached count negative', async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const countKey = ['savedShows', 'count', true, null, 1600]
    // Server said 0 saves but our local state thinks we saved it — unsaving
    // must clamp at 0 rather than render "-1".
    queryClient.setQueryData(countKey, {
      show_id: 1600,
      save_count: 0,
      is_saved: true,
    })
    mockApiRequest.mockResolvedValueOnce({ message: 'Unsaved' })

    const { result } = renderHook(() => useSaveShowToggle(1600, true), {
      wrapper: ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      ),
    })

    await act(async () => {
      await result.current.toggle()
    })

    expect(
      (queryClient.getQueryData(countKey) as { save_count: number }).save_count
    ).toBe(0)
  })

  // Regression: rollback must restore the SNAPSHOT, not re-invert the delta.
  // Re-inverting against an already-clamped 0 resurrects a phantom +1.
  it('rollback after a clamped unsave does not resurrect a phantom count', async () => {
    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    const countKey = ['savedShows', 'count', true, null, 1700]
    queryClient.setQueryData(countKey, {
      show_id: 1700,
      save_count: 0,
      is_saved: true,
    })
    mockApiRequest.mockRejectedValueOnce(new Error('Network error'))

    const { result } = renderHook(() => useSaveShowToggle(1700, true), {
      wrapper: ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      ),
    })

    await act(async () => {
      try {
        await result.current.toggle()
      } catch {
        // expected
      }
    })

    expect(queryClient.getQueryData(countKey)).toEqual({
      show_id: 1700,
      save_count: 0,
      is_saved: true,
    })
  })

  // A cached batch that doesn't contain this show must be left alone entirely —
  // in both the optimistic apply and the rollback (symmetric `entry` guards).
  it('leaves unrelated batch caches untouched', async () => {
    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    const otherBatchKey = queryKeys.savedShows.countBatch([2000, 2001], true)
    const untouched = {
      '2000': { save_count: 1, is_saved: false },
      '2001': { save_count: 2, is_saved: true },
    }
    queryClient.setQueryData(otherBatchKey, untouched)
    mockApiRequest.mockRejectedValueOnce(new Error('Network error'))

    // Toggle a show that appears in NO cached batch.
    const { result } = renderHook(() => useSaveShowToggle(9999, false), {
      wrapper: ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      ),
    })

    await act(async () => {
      try {
        await result.current.toggle()
      } catch {
        // expected
      }
    })

    expect(queryClient.getQueryData(otherBatchKey)).toEqual(untouched)
  })

  // Regression: a batch cache entry is SHARED across every show in the list.
  // Rolling back a failed toggle by restoring the whole snapshot would erase a
  // sibling show's save that succeeded while our request was in flight.
  it('rollback does not clobber a sibling show in the same batch', async () => {
    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    const batchKey = queryKeys.savedShows.countBatch([1900, 1901], true)
    queryClient.setQueryData(batchKey, {
      '1900': { save_count: 4, is_saved: false },
      '1901': { save_count: 9, is_saved: false },
    })

    // Show 1900's save hangs, then fails.
    let rejectSave: (e: unknown) => void = () => {}
    mockApiRequest.mockImplementationOnce(
      () =>
        new Promise((_res, rej) => {
          rejectSave = rej
        })
    )

    const { result } = renderHook(() => useSaveShowToggle(1900, false), {
      wrapper: ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      ),
    })

    let failing: Promise<void>
    await act(async () => {
      failing = result.current.toggle().catch(() => {})
      await Promise.resolve()
    })

    // Meanwhile a sibling show in the SAME batch is saved successfully.
    queryClient.setQueryData(
      batchKey,
      (prev: Record<string, { save_count: number; is_saved: boolean }>) => ({
        ...prev,
        '1901': { save_count: 10, is_saved: true },
      })
    )

    await act(async () => {
      rejectSave(new Error('Network error'))
      await failing!
    })

    const after = queryClient.getQueryData(batchKey) as Record<
      string,
      { save_count: number; is_saved: boolean }
    >
    // 1900 rolls back to its pre-toggle value...
    expect(after['1900']).toEqual({ save_count: 4, is_saved: false })
    // ...and 1901's successful save survives.
    expect(after['1901']).toEqual({ save_count: 10, is_saved: true })
  })

  // The shows list (the highest-traffic surface) reads save data from the BATCH
  // cache, so the batch branch of the optimistic update needs its own guard.
  it('optimistically patches the cached BATCH entry, keyed via the real helper', async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const batchKey = queryKeys.savedShows.countBatch([1800, 1801], true)
    queryClient.setQueryData(batchKey, {
      '1800': { save_count: 4, is_saved: false },
      '1801': { save_count: 9, is_saved: false },
    })

    let resolveSave: (v: unknown) => void = () => {}
    mockApiRequest.mockImplementationOnce(
      () =>
        new Promise(res => {
          resolveSave = res
        })
    )

    const { result } = renderHook(() => useSaveShowToggle(1800, false), {
      wrapper: ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      ),
    })

    let toggling: Promise<void>
    await act(async () => {
      toggling = result.current.toggle()
      await Promise.resolve()
    })

    // Only the toggled show moves; its sibling in the same batch is untouched.
    expect(queryClient.getQueryData(batchKey)).toEqual({
      '1800': { save_count: 5, is_saved: true },
      '1801': { save_count: 9, is_saved: false },
    })

    await act(async () => {
      resolveSave({ message: 'Saved' })
      await toggling!
    })
  })

  it('exposes error from save mutation', async () => {
    mockApiRequest.mockRejectedValueOnce(new Error('Save failed'))

    const { result } = renderHook(() => useSaveShowToggle(1200, false), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      try {
        await result.current.toggle()
      } catch {
        // Expected
      }
    })

    await waitFor(() => expect(result.current.error).toBeDefined())
  })

  it('exposes error from unsave mutation', async () => {
    mockApiRequest.mockRejectedValueOnce(new Error('Unsave failed'))

    const { result } = renderHook(() => useSaveShowToggle(1300, true), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      try {
        await result.current.toggle()
      } catch {
        // Expected
      }
    })

    await waitFor(() => expect(result.current.error).toBeDefined())
  })
})
