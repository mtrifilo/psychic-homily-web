import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, waitFor, act } from '@testing-library/react'
import { createWrapper } from '@/test/utils'

const mockApiRequest = vi.fn()

vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  API_BASE_URL: 'http://localhost:8080',
}))

vi.mock('@/lib/queryClient', () => ({
  queryKeys: {
    notificationFilters: {
      all: ['notificationFilters'],
    },
  },
}))

// PSY-477: useNotificationFilters now gates on isAuthenticated so
// anonymous visitors of public entity pages don't fire 401 requests.
// Default the mock to authenticated for all existing behavioral tests;
// the anonymous case has its own dedicated test below.
const mockUseAuthContext = vi.fn(() => ({ isAuthenticated: true }))
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => mockUseAuthContext(),
}))

import {
  useNotificationFilters,
  useNotificationFilterCheck,
  useCreateFilter,
  useUpdateFilter,
  useDeleteFilter,
  useQuickCreateFilter,
  useUserNotifications,
  useNotificationInbox,
  useUnreadNotificationCount,
  useMarkNotificationsRead,
  NOTIFICATION_LOG_SHARED_LIMIT,
} from './index'


describe('useNotificationFilters', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  it('fetches notification filters', async () => {
    const mockFilters = {
      filters: [
        { id: 1, name: 'My Filter', is_active: true, artist_ids: [1, 2] },
      ],
    }
    mockApiRequest.mockResolvedValueOnce(mockFilters)

    const { result } = renderHook(() => useNotificationFilters(), {
      wrapper: createWrapper(),
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledWith(
      'http://localhost:8080/me/notification-filters'
    )
  })

  it('handles empty filters', async () => {
    mockApiRequest.mockResolvedValueOnce({ filters: [] })

    const { result } = renderHook(() => useNotificationFilters(), {
      wrapper: createWrapper(),
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
  })

  // PSY-477: the hook is called transitively by NotifyMeButton on public
  // entity pages (artist / venue / label / festival). Without the auth
  // gate, every anonymous visit fires a 401'd GET /me/notification-filters.
  it('does not fire the query when user is unauthenticated', () => {
    mockUseAuthContext.mockReturnValueOnce({ isAuthenticated: false })
    mockApiRequest.mockRejectedValue(new Error('should not be called'))

    renderHook(() => useNotificationFilters(), {
      wrapper: createWrapper(),
    })

    expect(mockApiRequest).not.toHaveBeenCalled()
  })
})

describe('useNotificationFilterCheck', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  it('finds matching managed filter for artist entity', async () => {
    mockApiRequest.mockResolvedValueOnce({
      filters: [
        {
          id: 1,
          name: 'Artists',
          source: 'managed',
          is_active: true,
          artist_ids: [10],
          venue_ids: null,
          label_ids: null,
          tag_ids: null,
        },
        {
          id: 2,
          name: 'Venues',
          source: 'managed',
          is_active: true,
          artist_ids: null,
          venue_ids: [30],
          label_ids: null,
          tag_ids: null,
        },
      ],
    })

    const { result } = renderHook(
      () => useNotificationFilterCheck('artist', 10),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.hasFilter).toBe(true))
    expect(result.current.data?.id).toBe(1)
  })

  it('finds matching managed filter for venue entity', async () => {
    mockApiRequest.mockResolvedValueOnce({
      filters: [
        {
          id: 1,
          name: 'Venues',
          source: 'managed',
          is_active: true,
          artist_ids: null,
          venue_ids: [30],
          label_ids: null,
          tag_ids: null,
        },
      ],
    })

    const { result } = renderHook(
      () => useNotificationFilterCheck('venue', 30),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.hasFilter).toBe(true))
  })

  it('finds matching managed filter for label entity', async () => {
    mockApiRequest.mockResolvedValueOnce({
      filters: [
        {
          id: 1,
          name: 'Labels',
          source: 'managed',
          is_active: true,
          artist_ids: null,
          venue_ids: null,
          label_ids: [50],
          tag_ids: null,
        },
      ],
    })

    const { result } = renderHook(
      () => useNotificationFilterCheck('label', 50),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.hasFilter).toBe(true))
  })

  it('finds matching managed filter for tag entity', async () => {
    mockApiRequest.mockResolvedValueOnce({
      filters: [
        {
          id: 1,
          name: 'Tags',
          source: 'managed',
          is_active: true,
          artist_ids: null,
          venue_ids: null,
          label_ids: null,
          tag_ids: [60],
        },
      ],
    })

    const { result } = renderHook(
      () => useNotificationFilterCheck('tag', 60),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.hasFilter).toBe(true))
  })

  it('ignores user-authored filters that contain the entity (PSY-1467)', async () => {
    mockApiRequest.mockResolvedValueOnce({
      filters: [
        {
          id: 1,
          name: 'Compound',
          source: 'user',
          is_active: true,
          artist_ids: [10, 20],
          venue_ids: [30],
          label_ids: null,
          tag_ids: null,
        },
      ],
    })

    const { result } = renderHook(
      () => useNotificationFilterCheck('artist', 10),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.hasFilter).toBe(false)
    expect(result.current.data).toBeUndefined()
  })

  it('ignores managed filters that are compound (not quick-shaped)', async () => {
    mockApiRequest.mockResolvedValueOnce({
      filters: [
        {
          id: 1,
          name: 'Edited managed',
          source: 'managed',
          is_active: true,
          artist_ids: [10],
          venue_ids: [99],
          label_ids: null,
          tag_ids: null,
        },
      ],
    })

    const { result } = renderHook(
      () => useNotificationFilterCheck('artist', 10),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.hasFilter).toBe(false)
  })

  it('returns hasFilter false when no matching filter exists', async () => {
    mockApiRequest.mockResolvedValueOnce({
      filters: [
        {
          id: 1,
          name: 'Filter',
          source: 'managed',
          is_active: true,
          artist_ids: [1, 2],
          venue_ids: null,
          label_ids: null,
          tag_ids: null,
        },
      ],
    })

    const { result } = renderHook(
      () => useNotificationFilterCheck('artist', 999),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.hasFilter).toBe(false)
    expect(result.current.data).toBeUndefined()
  })

  it('ignores inactive filters', async () => {
    mockApiRequest.mockResolvedValueOnce({
      filters: [
        {
          id: 1,
          name: 'Inactive',
          source: 'managed',
          is_active: false,
          artist_ids: [10],
          venue_ids: null,
          label_ids: null,
          tag_ids: null,
        },
      ],
    })

    const { result } = renderHook(
      () => useNotificationFilterCheck('artist', 10),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.hasFilter).toBe(false)
  })
})

describe('useCreateFilter', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  it('creates a filter with POST', async () => {
    mockApiRequest.mockResolvedValueOnce({ id: 1, name: 'New Filter' })

    const { result } = renderHook(() => useCreateFilter(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ name: 'New Filter', artist_ids: [1] })
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledWith(
      'http://localhost:8080/me/notification-filters',
      expect.objectContaining({ method: 'POST' })
    )
  })
})

describe('useUpdateFilter', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  it('updates a filter with PATCH', async () => {
    mockApiRequest.mockResolvedValueOnce({ id: 1, name: 'Updated' })

    const { result } = renderHook(() => useUpdateFilter(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ id: 1, name: 'Updated' })
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledWith(
      'http://localhost:8080/me/notification-filters/1',
      expect.objectContaining({ method: 'PATCH' })
    )
  })
})

describe('useDeleteFilter', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  it('deletes a filter with DELETE', async () => {
    mockApiRequest.mockResolvedValueOnce(undefined)

    const { result } = renderHook(() => useDeleteFilter(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate(1)
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledWith(
      'http://localhost:8080/me/notification-filters/1',
      expect.objectContaining({ method: 'DELETE' })
    )
  })
})

describe('useQuickCreateFilter', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  it('quick-creates a filter for an entity', async () => {
    mockApiRequest.mockResolvedValueOnce({ id: 1, name: 'Quick Filter' })

    const { result } = renderHook(() => useQuickCreateFilter(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ entityType: 'artist', entityId: 42 })
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledWith(
      'http://localhost:8080/me/notification-filters/quick',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ entity_type: 'artist', entity_id: 42 }),
      })
    )
  })
})

// PSY-1819: the mobile bottom tab bar badges its Account tab with this count.
// That bar renders on EVERY page below xl, so the acceptance bar is "costs no
// request" — which holds only while it reads the same {limit, offset} cache
// entry as the header bell.
describe('useUnreadNotificationCount', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
    mockUseAuthContext.mockReturnValue({ isAuthenticated: true })
  })

  it('reads the unread count off the log payload', async () => {
    mockApiRequest.mockResolvedValue({ notifications: [], unread_count: 4 })

    const { result } = renderHook(() => useUnreadNotificationCount(), {
      wrapper: createWrapper(),
    })

    await waitFor(() => expect(result.current).toBe(4))
  })

  it('shares the bell cache entry — a badge alongside the bell fires ONE request', async () => {
    mockApiRequest.mockResolvedValue({ notifications: [], unread_count: 2 })
    const wrapper = createWrapper()

    const { result } = renderHook(
      () => ({
        bell: useUserNotifications({ limit: NOTIFICATION_LOG_SHARED_LIMIT }),
        badge: useUnreadNotificationCount(),
      }),
      { wrapper }
    )

    await waitFor(() => expect(result.current.badge).toBe(2))
    expect(result.current.bell.data?.unread_count).toBe(2)
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
  })

  // The drift that actually happens is not an inlined literal, it's the lazy
  // call: someone writes `useUserNotifications()` for a count and silently
  // opens a second 60s poll forever. The bare call must land on the shared
  // entry, which is why the shared limit is the hook's DEFAULT.
  it('shares the entry with a bare useUserNotifications() — the lazy call is the correct one', async () => {
    mockApiRequest.mockResolvedValue({ notifications: [], unread_count: 5 })
    const wrapper = createWrapper()

    const { result } = renderHook(
      () => ({
        lazy: useUserNotifications(),
        badge: useUnreadNotificationCount(),
      }),
      { wrapper }
    )

    await waitFor(() => expect(result.current.badge).toBe(5))
    expect(result.current.lazy.data?.unread_count).toBe(5)
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
  })

  it('is 0 with no request when anonymous — the bar renders for logged-out visitors too', () => {
    mockUseAuthContext.mockReturnValue({ isAuthenticated: false })
    mockApiRequest.mockRejectedValue(new Error('should not be called'))

    const { result } = renderHook(() => useUnreadNotificationCount(), {
      wrapper: createWrapper(),
    })

    expect(result.current).toBe(0)
    expect(mockApiRequest).not.toHaveBeenCalled()
  })

  it('is 0 before the query resolves, so no badge flashes during hydration', () => {
    mockApiRequest.mockReturnValue(new Promise(() => {}))

    const { result } = renderHook(() => useUnreadNotificationCount(), {
      wrapper: createWrapper(),
    })

    expect(result.current).toBe(0)
  })
})

// The bell and the inbox page read separate entries, so each must reduce
// an older backend's full addresses to app paths itself.
describe('notification links', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
    mockApiRequest.mockResolvedValue({
      notifications: [
        {
          id: 1,
          entity_type: 'artist_show_alert',
          entity_id: 10,
          channel: 'in_app',
          sent_at: '2026-12-31T12:00:00Z',
          alert_show_url: 'https://www.psychichomily.com/shows/oneida',
        },
      ],
      unread_count: 1,
      has_more: false,
    })
  })

  it.each([
    ['bell', () => useUserNotifications()],
    ['inbox page', () => useNotificationInbox()],
  ])('are app paths in the %s', async (_surface, useSurface) => {
    const { result } = renderHook(useSurface, { wrapper: createWrapper() })
    await waitFor(() =>
      expect(result.current.data?.notifications[0].alert_show_url).toBe(
        '/shows/oneida'
      )
    )
  })
})

describe('useMarkNotificationsRead', () => {
  it('sends a request that outlives the page', async () => {
    mockApiRequest.mockReset()
    mockApiRequest.mockResolvedValue({ updated_count: 1, unread_count: 0 })
    const { result } = renderHook(() => useMarkNotificationsRead(), {
      wrapper: createWrapper(),
    })

    await result.current.mutateAsync([7])

    expect(mockApiRequest).toHaveBeenCalledWith(
      expect.stringMatching(/\/me\/notifications\/mark-read$/),
      { method: 'POST', body: JSON.stringify({ ids: [7] }), keepalive: true }
    )
  })
})
