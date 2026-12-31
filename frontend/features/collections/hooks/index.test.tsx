import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, waitFor, act } from '@testing-library/react'
import {
  createTestQueryClient,
  createWrapper,
  createWrapperWithClient,
} from '@/test/utils'

const mockApiRequest = vi.fn()

vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  API_ENDPOINTS: {
    COLLECTIONS: {
      LIST: '/collections',
      DETAIL: (slug: string) => `/collections/${slug}`,
      STATS: (slug: string) => `/collections/${slug}/stats`,
      ITEMS: (slug: string) => `/collections/${slug}/items`,
      ITEM: (slug: string, itemId: number) => `/collections/${slug}/items/${itemId}`,
      UPDATE_ITEM: (slug: string, itemId: number) => `/collections/${slug}/items/${itemId}`,
      REORDER: (slug: string) => `/collections/${slug}/items/reorder`,
      SUBSCRIBE: (slug: string) => `/collections/${slug}/subscribe`,
      FEATURE: (slug: string) => `/collections/${slug}/feature`,
      CLONE: (slug: string) => `/collections/${slug}/clone`,
      LIKE: (slug: string) => `/collections/${slug}/like`,
      TAGS: (slug: string) => `/collections/${slug}/tags`,
      TAG: (slug: string, tagId: number) => `/collections/${slug}/tags/${tagId}`,
      MY: '/auth/collections',
      CONTAINS: '/auth/collections/contains',
    },
  },
  API_BASE_URL: 'http://localhost:8080',
}))

// PSY-1779: the auth-only hooks (`useMyCollections`,
// `useUserCollectionsContaining`) read auth state to gate their query, so an
// anonymous visitor never fires a guaranteed-401 request. Default the mock to
// authenticated; the anonymous cases override it per test.
const mockIsAuthenticated = vi.fn(() => true)
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({
    isAuthenticated: mockIsAuthenticated(),
    user: { id: '1' },
    isLoading: false,
  }),
}))

vi.mock('@/lib/queryClient', () => ({
  queryKeys: {
    collections: {
      all: ['collections'],
      list: (params?: Record<string, unknown>) => ['collections', 'list', params],
      detail: (slug: string) => ['collections', 'detail', slug],
      stats: (slug: string) => ['collections', 'stats', slug],
      my: ['collections', 'my'],
      // PSY-580: parameterized "Yours tab" key — bare invocation collapses to
      // the same key as `my` so legacy callers and mutation invalidations
      // continue to share the cache slot. Distinct searches get distinct keys.
      myList: (params?: { search?: string }) =>
        params && Object.values(params).some((v) => v != null && v !== '')
          ? ['collections', 'my', params]
          : ['collections', 'my'],
      // PSY-359: pre-check answer for "does the user already have this entity
      // in any of their collections" — drives the multi-select popover.
      containing: (entityType: string, entityId: number) =>
        ['collections', 'containing', entityType, entityId],
      entity: (entityType: string, entityId: number) =>
        ['collections', 'entity', entityType, entityId],
    },
  },
  createInvalidateQueries: () => ({
    collections: vi.fn(),
  }),
}))

import {
  useCollections,
  useCollection,
  useCollectionStats,
  useMyCollections,
  useUserCollectionsContaining,
  useSetFeatured,
  useCreateCollection,
  useUpdateCollection,
  useDeleteCollection,
  useCloneCollection,
  useAddCollectionItem,
  useRemoveCollectionItem,
  useReorderCollectionItems,
  useUpdateCollectionItem,
  useSubscribeCollection,
  useUnsubscribeCollection,
  useLikeCollection,
  useUnlikeCollection,
  useAddCollectionTag,
  useRemoveCollectionTag,
} from './index'


describe('Collection query hooks', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
    mockIsAuthenticated.mockReturnValue(true)
  })

  describe('useCollections', () => {
    it('fetches collections list', async () => {
      const mockResponse = {
        collections: [{ id: 1, title: 'Test Collection', slug: 'test' }],
        total: 1,
      }
      mockApiRequest.mockResolvedValueOnce(mockResponse)

      const { result } = renderHook(() => useCollections(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith('/collections')
      expect(result.current.data?.collections).toHaveLength(1)
      expect(result.current.data?.total).toBe(1)
    })

    it('asks for one page of the list', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })
      const { result } = renderHook(() => useCollections({ limit: 50, offset: 100 }), {
        wrapper: createWrapper(),
      })
      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith('/collections?limit=50&offset=100')
    })

    it('handles empty collections list', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })

      const { result } = renderHook(() => useCollections(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data?.collections).toEqual([])
    })
  })

  describe('useCollection', () => {
    it('fetches a single collection by slug', async () => {
      const mockDetail = { id: 1, title: 'My Collection', slug: 'my-collection', items: [] as unknown[] }
      mockApiRequest.mockResolvedValueOnce(mockDetail)

      const { result } = renderHook(() => useCollection('my-collection'), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith('/collections/my-collection')
    })

    it('does not fetch when slug is empty', () => {
      const { result } = renderHook(() => useCollection(''), {
        wrapper: createWrapper(),
      })

      expect(result.current.fetchStatus).toBe('idle')
      expect(mockApiRequest).not.toHaveBeenCalled()
    })

    it('does not fetch when enabled is false', () => {
      const { result } = renderHook(
        () => useCollection('my-slug', { enabled: false }),
        { wrapper: createWrapper() }
      )

      expect(result.current.fetchStatus).toBe('idle')
      expect(mockApiRequest).not.toHaveBeenCalled()
    })
  })

  describe('useCollectionStats', () => {
    it('fetches stats for a collection', async () => {
      const mockStats = { item_count: 5, subscriber_count: 10 }
      mockApiRequest.mockResolvedValueOnce(mockStats)

      const { result } = renderHook(() => useCollectionStats('my-collection'), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith('/collections/my-collection/stats')
    })

    it('does not fetch when slug is empty', () => {
      const { result } = renderHook(() => useCollectionStats(''), {
        wrapper: createWrapper(),
      })

      expect(result.current.fetchStatus).toBe('idle')
    })
  })

  describe('useMyCollections', () => {
    it('fetches user collections', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })

      const { result } = renderHook(() => useMyCollections(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith('/auth/collections')
    })

    // PSY-580: passes the search term through as a `?search=` query param so
    // the backend applies the same field-expansion (title/description/notes/
    // tag-name+aliases) as the public browse listing.
    it('forwards search term as ?search= query param', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })

      const { result } = renderHook(
        () => useMyCollections({ search: 'shoegaze' }),
        { wrapper: createWrapper() }
      )

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/collections?search=shoegaze'
      )
    })

    // Empty / whitespace-only searches must not append a useless query param —
    // the bare endpoint URL is the cached cache key, and adding `?search=` to
    // it would silently fragment the cache.
    it('omits the search param when the value is whitespace', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })

      const { result } = renderHook(
        () => useMyCollections({ search: '   \t  ' }),
        { wrapper: createWrapper() }
      )

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith('/auth/collections')
    })

    // URL-encodes search terms with reserved characters so a query like
    // "post-punk & jazz" round-trips through the URL bar without
    // accidentally splitting on the ampersand.
    it('URL-encodes search terms with reserved characters', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })

      const { result } = renderHook(
        () => useMyCollections({ search: 'post-punk & jazz' }),
        { wrapper: createWrapper() }
      )

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/collections?search=post-punk%20%26%20jazz'
      )
    })

    // PSY-1779 regression: an anonymous viewer must fire no request at all.
    it('does not fetch when the viewer is not authenticated', () => {
      mockIsAuthenticated.mockReturnValue(false)

      const { result } = renderHook(() => useMyCollections(), {
        wrapper: createWrapper(),
      })

      expect(result.current.fetchStatus).toBe('idle')
      expect(mockApiRequest).not.toHaveBeenCalled()
    })

    // PSY-1779: the gate must OPEN once auth resolves — AuthContext reports
    // `isAuthenticated: false` during the pre-hydration window while
    // /auth/profile is in flight, so a gate that never re-enabled would
    // silently break the logged-in popover.
    it('fetches once auth resolves from anonymous to authenticated', async () => {
      mockIsAuthenticated.mockReturnValue(false)
      mockApiRequest.mockResolvedValue({ collections: [], total: 0 })

      const { result, rerender } = renderHook(() => useMyCollections(), {
        wrapper: createWrapper(),
      })
      expect(mockApiRequest).not.toHaveBeenCalled()

      mockIsAuthenticated.mockReturnValue(true)
      rerender()

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith('/auth/collections')
    })

    // PSY-1779: `keepPreviousData` reads an observer-scoped snapshot that
    // logout's `queryClient.clear()` does not reach, and a disabled query
    // never leaves `pending` — so keeping the placeholder while logged out
    // would surface the previous viewer's private collection titles
    // indefinitely rather than for the one round trip the old 401 took.
    it('exposes no data once the viewer logs out', async () => {
      mockApiRequest.mockResolvedValue({
        collections: [{ id: 1, title: 'Private list' }],
        total: 1,
      })

      // Mirror the real logout sequence: `useLogout` calls
      // `queryClient.clear()`, which drops the cache entry but NOT the
      // observer's keepPreviousData snapshot.
      const queryClient = createTestQueryClient()
      const { result, rerender } = renderHook(() => useMyCollections(), {
        wrapper: createWrapperWithClient(queryClient),
      })
      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data?.collections).toHaveLength(1)

      mockIsAuthenticated.mockReturnValue(false)
      queryClient.clear()
      rerender()

      expect(result.current.data).toBeUndefined()
    })
  })

  describe('useUserCollectionsContaining', () => {
    it('returns the response as a Map of collectionId → itemId (PSY-829)', async () => {
      mockApiRequest.mockResolvedValueOnce({
        items: [
          { collection_id: 3, item_id: 30 },
          { collection_id: 7, item_id: 70 },
          { collection_id: 9, item_id: 90 },
        ],
      })

      const { result } = renderHook(
        () => useUserCollectionsContaining('artist', 42),
        { wrapper: createWrapper() }
      )

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      // Built as a Map so the popover's `containing.has(id)` pre-check is O(1)
      // AND `containing.get(id)` yields the collection_item id to DELETE on
      // uncheck (PSY-829), without re-allocating per render.
      expect(result.current.data).toBeInstanceOf(Map)
      expect(result.current.data?.has(3)).toBe(true)
      expect(result.current.data?.get(7)).toBe(70)
      expect(result.current.data?.get(9)).toBe(90)
      expect(result.current.data?.has(99)).toBe(false)

      // URL is encoded — entity_type goes through encodeURIComponent so a
      // future addition of a non-ascii type wouldn't blow up the request.
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/collections/contains?entity_type=artist&entity_id=42'
      )
    })

    it('tolerates a missing items key (empty Map, no crash)', async () => {
      mockApiRequest.mockResolvedValueOnce({})

      const { result } = renderHook(
        () => useUserCollectionsContaining('artist', 42),
        { wrapper: createWrapper() }
      )

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data).toBeInstanceOf(Map)
      expect(result.current.data?.size).toBe(0)
    })

    it('skips the request when disabled', async () => {
      const { result } = renderHook(
        () => useUserCollectionsContaining('artist', 42, { enabled: false }),
        { wrapper: createWrapper() }
      )

      // Idle = no request fired. Without this gate the popover would fetch
      // on every entity page render even when the user never opens it.
      expect(result.current.fetchStatus).toBe('idle')
      expect(mockApiRequest).not.toHaveBeenCalled()
    })

    // PSY-1779 defensive gate (no reachable leak today — the sole caller
    // passes `enabled: open`, and an anonymous viewer cannot open the
    // popover). Guards a FUTURE caller that omits `enabled`, which defaults to
    // true against an endpoint that 401s without a session.
    it('skips the request when unauthenticated even if the caller enables it', () => {
      mockIsAuthenticated.mockReturnValue(false)

      const { result } = renderHook(
        () => useUserCollectionsContaining('artist', 42, { enabled: true }),
        { wrapper: createWrapper() }
      )

      expect(result.current.fetchStatus).toBe('idle')
      expect(mockApiRequest).not.toHaveBeenCalled()
    })

    // The auth term must not latch this hook off. Its `enabled` ANDs three
    // conditions, so a regression here is easy to miss: auth resolving while
    // the popover is already open would leave the pre-checks silently empty
    // and let a user re-add an item they already saved.
    it('fetches once auth resolves from anonymous to authenticated', async () => {
      mockIsAuthenticated.mockReturnValue(false)
      mockApiRequest.mockResolvedValue({ items: [] })

      const { result, rerender } = renderHook(
        () => useUserCollectionsContaining('artist', 42, { enabled: true }),
        { wrapper: createWrapper() }
      )
      expect(mockApiRequest).not.toHaveBeenCalled()

      mockIsAuthenticated.mockReturnValue(true)
      rerender()

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/collections/contains?entity_type=artist&entity_id=42'
      )
    })

    it('skips the request for a zero entity ID', async () => {
      const { result } = renderHook(
        () => useUserCollectionsContaining('artist', 0),
        { wrapper: createWrapper() }
      )

      // Zero ID means the entity hasn't been loaded yet — skip the request
      // rather than hitting the server with a guaranteed-empty answer.
      expect(result.current.fetchStatus).toBe('idle')
      expect(mockApiRequest).not.toHaveBeenCalled()
    })
  })
})

describe('Collection mutation hooks', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  describe('useCreateCollection', () => {
    it('creates a collection with POST', async () => {
      mockApiRequest.mockResolvedValueOnce({ id: 1, title: 'New', slug: 'new' })

      const { result } = renderHook(() => useCreateCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          title: 'New',
          is_public: true,
          collaborative: false,
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ title: 'New', is_public: true, collaborative: false }),
        })
      )
    })

    // PSY-585: POST must round-trip cover_image_url so the Create modal can
    // set the cover in one step (parity with the Edit form's PUT path).
    it('forwards cover_image_url in the POST body', async () => {
      mockApiRequest.mockResolvedValueOnce({ id: 1, title: 'New', slug: 'new' })

      const { result } = renderHook(() => useCreateCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          title: 'New',
          is_public: true,
          collaborative: false,
          cover_image_url: 'https://example.com/cover.jpg',
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            title: 'New',
            is_public: true,
            collaborative: false,
            cover_image_url: 'https://example.com/cover.jpg',
          }),
        })
      )
    })
  })

  describe('useUpdateCollection', () => {
    it('updates a collection with PUT', async () => {
      mockApiRequest.mockResolvedValueOnce({ id: 1, title: 'Updated', slug: 'test' })

      const { result } = renderHook(() => useUpdateCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'test', title: 'Updated' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/test',
        expect.objectContaining({
          method: 'PUT',
          body: JSON.stringify({ title: 'Updated' }),
        })
      )
    })

    // PSY-371: PUT must round-trip the cover_image_url field, both when
    // setting a new URL and when clearing it (sent as explicit null).
    it('forwards cover_image_url in the PUT body', async () => {
      mockApiRequest.mockResolvedValueOnce({ id: 1, slug: 'test' })

      const { result } = renderHook(() => useUpdateCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          slug: 'test',
          cover_image_url: 'https://example.com/cover.jpg',
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/test',
        expect.objectContaining({
          method: 'PUT',
          body: JSON.stringify({
            cover_image_url: 'https://example.com/cover.jpg',
          }),
        })
      )
    })

    it('forwards cover_image_url: null to clear the cover', async () => {
      mockApiRequest.mockResolvedValueOnce({ id: 1, slug: 'test' })

      const { result } = renderHook(() => useUpdateCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'test', cover_image_url: null })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/test',
        expect.objectContaining({
          method: 'PUT',
          body: JSON.stringify({ cover_image_url: null }),
        })
      )
    })
  })

  describe('useDeleteCollection', () => {
    it('deletes a collection with DELETE', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)

      const { result } = renderHook(() => useDeleteCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'to-delete' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/to-delete',
        expect.objectContaining({ method: 'DELETE' })
      )
    })
  })

  describe('useCloneCollection', () => {
    // PSY-351: clone hook posts to .../clone with no body and returns
    // the new collection so the caller can navigate to its slug.
    it('POSTs to /collections/{slug}/clone and returns the new collection', async () => {
      const newCollection = {
        id: 99,
        title: 'Source (fork)',
        slug: 'source-fork',
        forked_from_collection_id: 1,
      }
      mockApiRequest.mockResolvedValueOnce(newCollection)

      const { result } = renderHook(() => useCloneCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'source' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/source/clone',
        expect.objectContaining({ method: 'POST' })
      )
      expect(result.current.data).toEqual(newCollection)
    })
  })

  describe('useSetFeatured', () => {
    it('sets featured status with PUT', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)

      const { result } = renderHook(() => useSetFeatured(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'test', featured: true })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/test/feature',
        expect.objectContaining({
          method: 'PUT',
          body: JSON.stringify({ featured: true }),
        })
      )
    })
  })

  describe('useAddCollectionItem', () => {
    it('adds an item to a collection', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)

      const { result } = renderHook(() => useAddCollectionItem(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          slug: 'my-collection',
          entityType: 'artist',
          entityId: 42,
          notes: 'Great artist',
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-collection/items',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            entity_type: 'artist',
            entity_id: 42,
            notes: 'Great artist',
          }),
        })
      )
    })
  })

  describe('useRemoveCollectionItem', () => {
    it('removes an item from a collection', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)

      const { result } = renderHook(() => useRemoveCollectionItem(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'my-collection', itemId: 5 })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-collection/items/5',
        expect.objectContaining({ method: 'DELETE' })
      )
    })
  })

  describe('useReorderCollectionItems', () => {
    it('reorders items with PUT', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)

      const { result } = renderHook(() => useReorderCollectionItems(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          slug: 'my-collection',
          items: [
            { item_id: 2, position: 0 },
            { item_id: 1, position: 1 },
          ],
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-collection/items/reorder',
        expect.objectContaining({
          method: 'PUT',
          body: JSON.stringify({
            items: [
              { item_id: 2, position: 0 },
              { item_id: 1, position: 1 },
            ],
          }),
        })
      )
    })
  })

  describe('useUpdateCollectionItem', () => {
    it('updates item notes with PATCH', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)

      const { result } = renderHook(() => useUpdateCollectionItem(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          slug: 'my-collection',
          itemId: 5,
          notes: 'Updated notes',
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-collection/items/5',
        expect.objectContaining({
          method: 'PATCH',
          body: JSON.stringify({ notes: 'Updated notes' }),
        })
      )
    })

    it('clears notes when null is sent', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)

      const { result } = renderHook(() => useUpdateCollectionItem(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          slug: 'my-collection',
          itemId: 5,
          notes: null,
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-collection/items/5',
        expect.objectContaining({
          method: 'PATCH',
          body: JSON.stringify({ notes: null }),
        })
      )
    })
  })

  describe('useSubscribeCollection', () => {
    it('subscribes with POST', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)

      const { result } = renderHook(() => useSubscribeCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'my-collection' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-collection/subscribe',
        expect.objectContaining({ method: 'POST' })
      )
    })
  })

  describe('useUnsubscribeCollection', () => {
    it('unsubscribes with DELETE', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)

      const { result } = renderHook(() => useUnsubscribeCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'my-collection' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-collection/subscribe',
        expect.objectContaining({ method: 'DELETE' })
      )
    })
  })

  describe('mutation error handling', () => {
    it('handles create errors', async () => {
      const error = new Error('Server error')
      Object.assign(error, { status: 500 })
      mockApiRequest.mockRejectedValueOnce(error)

      const { result } = renderHook(() => useCreateCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          title: 'Fail',
          is_public: true,
          collaborative: false,
        })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(result.current.error).toBeDefined()
    })
  })
})

// ──────────────────────────────────────────────
// PSY-352: sort param + like/unlike toggle
// ──────────────────────────────────────────────

describe('Collection sort + like hooks', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  describe('useCollections sort param', () => {
    it('passes sort=popular to the LIST endpoint when requested', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })

      const { result } = renderHook(
        () => useCollections({ sort: 'popular' }),
        { wrapper: createWrapper() }
      )

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith('/collections?sort=popular')
    })

    it('omits sort when not provided', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })

      const { result } = renderHook(() => useCollections(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith('/collections')
    })
  })

  describe('useLikeCollection', () => {
    it('POSTs to the like endpoint and resolves with the new aggregate', async () => {
      mockApiRequest.mockResolvedValueOnce({ like_count: 1, user_likes_this: true })

      const { result } = renderHook(() => useLikeCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'my-collection' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-collection/like',
        expect.objectContaining({ method: 'POST' })
      )
      expect(result.current.data).toEqual({
        like_count: 1,
        user_likes_this: true,
      })
    })
  })

  describe('useUnlikeCollection', () => {
    it('DELETEs the like endpoint and resolves with the new aggregate', async () => {
      mockApiRequest.mockResolvedValueOnce({ like_count: 0, user_likes_this: false })

      const { result } = renderHook(() => useUnlikeCollection(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'my-collection' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-collection/like',
        expect.objectContaining({ method: 'DELETE' })
      )
      expect(result.current.data).toEqual({
        like_count: 0,
        user_likes_this: false,
      })
    })
  })

  // PSY-354: collection tag mutation hooks.
  describe('useAddCollectionTag', () => {
    it('POSTs to /collections/{slug}/tags with tag_name', async () => {
      mockApiRequest.mockResolvedValueOnce({
        tags: [
          {
            tag_id: 1,
            name: 'phoenix',
            slug: 'phoenix',
            category: 'locale',
            is_official: false,
            upvotes: 0,
            downvotes: 0,
            wilson_score: 0,
          },
        ],
      })

      const { result } = renderHook(() => useAddCollectionTag(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'my-coll', tag_name: 'phoenix' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-coll/tags',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            tag_id: undefined,
            tag_name: 'phoenix',
            category: undefined,
          }),
        })
      )
    })

    it('POSTs with tag_id when applying an existing tag', async () => {
      mockApiRequest.mockResolvedValueOnce({ tags: [] })
      const { result } = renderHook(() => useAddCollectionTag(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'my-coll', tag_id: 42 })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-coll/tags',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            tag_id: 42,
            tag_name: undefined,
            category: undefined,
          }),
        })
      )
    })
  })

  describe('useRemoveCollectionTag', () => {
    it('DELETEs /collections/{slug}/tags/{tag_id}', async () => {
      mockApiRequest.mockResolvedValueOnce(undefined)
      const { result } = renderHook(() => useRemoveCollectionTag(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ slug: 'my-coll', tagId: 7 })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/collections/my-coll/tags/7',
        expect.objectContaining({ method: 'DELETE' })
      )
    })
  })

  describe('useCollections — tag filter (PSY-354)', () => {
    it('passes tag query param when set', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })
      const { result } = renderHook(() => useCollections({ tag: 'phoenix' }), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        expect.stringContaining('tag=phoenix')
      )
    })

    it('omits tag param when undefined', async () => {
      mockApiRequest.mockResolvedValueOnce({ collections: [], total: 0 })
      const { result } = renderHook(() => useCollections({}), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      const calledUrl = mockApiRequest.mock.calls[0][0] as string
      expect(calledUrl).not.toContain('tag=')
    })
  })
})
