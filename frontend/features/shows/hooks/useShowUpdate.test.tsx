import { describe, it, expect, vi, beforeEach } from 'vitest'
import { Activity } from 'react'
import { onlineManager } from '@tanstack/react-query'
import { fireEvent, render, renderHook, screen, waitFor, act } from '@testing-library/react'
import { deferred } from '@/test/inflightOrdering'
import { createWrapper } from '@/test/utils'

// Create mocks
const mockApiRequest = vi.fn()
const mockInvalidateShows = vi.fn()
const mockInvalidateArtists = vi.fn()
const mockInvalidateVenues = vi.fn()

// Mock the api module
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

vi.mock('@/features/shows/api', () => ({
  showEndpoints: {
    UPDATE: (showId: string | number) => `/shows/${showId}`,
  },
}))

// Mock queryClient module
vi.mock('@/lib/queryClient', () => ({
  queryKeys: {},
  createInvalidateQueries: () => ({
    shows: mockInvalidateShows,
    artists: mockInvalidateArtists,
    venues: mockInvalidateVenues,
  }),
}))

// Mock showLogger
vi.mock('@/lib/utils/showLogger', () => ({
  showLogger: {
    updateAttempt: vi.fn(),
    updateSuccess: vi.fn(),
    updateFailed: vi.fn(),
    debug: vi.fn(),
    info: vi.fn(),
    warn: vi.fn(),
    error: vi.fn(),
  },
}))

// Mock errors module
vi.mock('@/lib/errors', () => ({
  ShowError: {
    fromUnknown: (error: unknown) => ({
      code: 'UNKNOWN',
      message: error instanceof Error ? error.message : String(error),
      requestId: undefined as string | undefined,
    }),
  },
  ShowErrorCode: {
    UNKNOWN: 'UNKNOWN',
  },
}))

// Import hooks after mocks are set up
import { useRefreshAfterShowUpdate, useShowUpdate } from './useShowUpdate'
import type { ShowUpdate } from './useShowUpdate'


/** A component that saves, for what happens when it goes away meanwhile. */
function Caller() {
  const { mutate } = useShowUpdate()
  return (
    <button onClick={() => mutate({ showId: 1, updates: { artists: [] } })}>
      Save
    </button>
  )
}

describe('useShowUpdate', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
    mockInvalidateShows.mockReset()
    mockInvalidateArtists.mockReset()
    mockInvalidateVenues.mockReset()
  })

  it('updates a show with correct endpoint and method', async () => {
    const mockResponse = {
      id: 1,
      slug: 'updated-show',
      title: 'Updated Title',
      event_date: '2025-06-15T20:00:00Z',
      status: 'approved',
      venues: [] as unknown[],
      artists: [] as unknown[],
      created_at: '2025-01-01T00:00:00Z',
      updated_at: '2025-01-02T00:00:00Z',
      is_sold_out: false,
      is_cancelled: false,
    }
    mockApiRequest.mockResolvedValueOnce(mockResponse)

    const updates: ShowUpdate = { title: 'Updated Title' }

    const { result } = renderHook(() => useShowUpdate(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ showId: 1, updates })
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith('/shows/1', {
      method: 'PUT',
      body: JSON.stringify(updates),
    })
  })

  it('invalidates shows, artists, and venues on success', async () => {
    mockApiRequest.mockResolvedValueOnce({
      id: 1,
      slug: 'show-1',
      title: 'Show',
      event_date: '2025-06-15T20:00:00Z',
      status: 'approved',
      venues: [],
      artists: [],
      created_at: '2025-01-01T00:00:00Z',
      updated_at: '2025-01-02T00:00:00Z',
      is_sold_out: false,
      is_cancelled: false,
    })

    const { result } = renderHook(() => useShowUpdate(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ showId: 1, updates: { title: 'New' } })
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockInvalidateShows).toHaveBeenCalled()
    expect(mockInvalidateArtists).toHaveBeenCalled()
    expect(mockInvalidateVenues).toHaveBeenCalled()
  })

  it('leaves the refetch to the caller when artists are left without shows', async () => {
    mockApiRequest.mockResolvedValueOnce({
      id: 1,
      orphaned_artists: [{ id: 12, name: 'Left Behind', slug: 'left-behind' }],
    })
    const { result } = renderHook(
      () => ({ update: useShowUpdate(), refresh: useRefreshAfterShowUpdate() }),
      { wrapper: createWrapper() }
    )

    await act(async () => {
      result.current.update.mutate({ showId: 1, updates: { artists: [] } })
    })
    await waitFor(() => expect(result.current.update.isSuccess).toBe(true))
    expect(mockInvalidateShows).not.toHaveBeenCalled()

    result.current.refresh()
    expect(mockInvalidateShows).toHaveBeenCalledTimes(1)
    expect(mockInvalidateArtists).toHaveBeenCalledTimes(1)
    expect(mockInvalidateVenues).toHaveBeenCalledTimes(1)
  })

  it('refetches itself when the caller is gone before the answer', async () => {
    const response = deferred<unknown>()
    mockApiRequest.mockReturnValueOnce(response.promise)
    const { result, unmount } = renderHook(() => useShowUpdate(), {
      wrapper: createWrapper(),
    })
    await act(async () => {
      result.current.mutate({ showId: 1, updates: { artists: [] } })
    })
    unmount()
    response.resolve({
      id: 1,
      orphaned_artists: [{ id: 12, name: 'Left Behind', slug: 'left-behind' }],
    })
    await waitFor(() => expect(mockInvalidateShows).toHaveBeenCalledTimes(1))
  })

  it('refetches itself when a save made offline runs after the caller is gone', async () => {
    mockApiRequest.mockResolvedValueOnce({
      id: 1,
      orphaned_artists: [{ id: 12, name: 'Left Behind', slug: 'left-behind' }],
    })
    onlineManager.setOnline(false)
    try {
      const { rerender } = render(<Caller />, { wrapper: createWrapper() })
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Save' }))
      })
      expect(mockApiRequest).not.toHaveBeenCalled()
      // The query client stays mounted; it resumes the save.
      rerender(<p />)
    } finally {
      onlineManager.setOnline(true)
    }
    await waitFor(() => expect(mockInvalidateShows).toHaveBeenCalledTimes(1))
  })

  it('refetches itself when the caller was hidden and shown again during the save', async () => {
    const response = deferred<unknown>()
    mockApiRequest.mockReturnValueOnce(response.promise)
    const caller = <Caller />
    const { rerender } = render(<Activity mode="visible">{caller}</Activity>, {
      wrapper: createWrapper(),
    })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    })
    rerender(<Activity mode="hidden">{caller}</Activity>)
    rerender(<Activity mode="visible">{caller}</Activity>)
    response.resolve({
      id: 1,
      orphaned_artists: [{ id: 12, name: 'Left Behind', slug: 'left-behind' }],
    })
    await waitFor(() => expect(mockInvalidateShows).toHaveBeenCalledTimes(1))
  })

  it('sends partial updates correctly', async () => {
    mockApiRequest.mockResolvedValueOnce({
      id: 5,
      slug: 'show-5',
      title: 'Show',
      event_date: '2025-07-01T19:00:00Z',
      status: 'approved',
      venues: [],
      artists: [],
      created_at: '2025-01-01T00:00:00Z',
      updated_at: '2025-01-02T00:00:00Z',
      is_sold_out: false,
      is_cancelled: false,
    })

    const partialUpdate: ShowUpdate = {
      event_date: '2025-07-01T19:00:00Z',
      price: 20,
    }

    const { result } = renderHook(() => useShowUpdate(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ showId: 5, updates: partialUpdate })
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    const sentBody = JSON.parse(mockApiRequest.mock.calls[0][1].body)
    expect(sentBody.event_date).toBe('2025-07-01T19:00:00Z')
    expect(sentBody.price).toBe(20)
    expect(sentBody.title).toBeUndefined()
  })

  it('sends venue and artist replacements', async () => {
    mockApiRequest.mockResolvedValueOnce({
      id: 10,
      slug: 'show-10',
      title: 'Show',
      event_date: '2025-06-15T20:00:00Z',
      status: 'approved',
      venues: [{ id: 2, name: 'New Venue', slug: 'new-venue', city: 'Phoenix', state: 'AZ', verified: true }],
      artists: [{ id: 3, name: 'New Artist', slug: 'new-artist', set_type: 'headliner', position: 0, socials: {} }],
      created_at: '2025-01-01T00:00:00Z',
      updated_at: '2025-01-02T00:00:00Z',
      is_sold_out: false,
      is_cancelled: false,
    })

    const updates: ShowUpdate = {
      venues: [{ id: 2, name: 'New Venue' }],
      artists: [{ id: 3, name: 'New Artist', is_headliner: true }],
    }

    const { result } = renderHook(() => useShowUpdate(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ showId: 10, updates })
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    const sentBody = JSON.parse(mockApiRequest.mock.calls[0][1].body)
    expect(sentBody.venues).toHaveLength(1)
    expect(sentBody.artists).toHaveLength(1)
    expect(sentBody.artists[0].is_headliner).toBe(true)
  })

  it('handles API errors and sets error state', async () => {
    const error = new Error('Show not found')
    Object.assign(error, { status: 404 })
    mockApiRequest.mockRejectedValueOnce(error)

    const { result } = renderHook(() => useShowUpdate(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ showId: 999, updates: { title: 'New' } })
    })

    await waitFor(() => expect(result.current.isError).toBe(true))

    expect((result.current.error as Error).message).toBe('Show not found')
  })

  it('does not invalidate queries on error', async () => {
    mockApiRequest.mockRejectedValueOnce(new Error('Server error'))

    const { result } = renderHook(() => useShowUpdate(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ showId: 1, updates: { title: 'New' } })
    })

    await waitFor(() => expect(result.current.isError).toBe(true))

    expect(mockInvalidateShows).not.toHaveBeenCalled()
    expect(mockInvalidateArtists).not.toHaveBeenCalled()
    expect(mockInvalidateVenues).not.toHaveBeenCalled()
  })

  it('updates all fields simultaneously', async () => {
    mockApiRequest.mockResolvedValueOnce({
      id: 20,
      slug: 'show-20',
      title: 'Full Update',
      event_date: '2025-08-01T21:00:00Z',
      status: 'approved',
      venues: [],
      artists: [],
      created_at: '2025-01-01T00:00:00Z',
      updated_at: '2025-01-02T00:00:00Z',
      is_sold_out: false,
      is_cancelled: false,
    })

    const fullUpdate: ShowUpdate = {
      title: 'Full Update',
      event_date: '2025-08-01T21:00:00Z',
      city: 'Tempe',
      state: 'AZ',
      price: 25,
      age_requirement: '18+',
      description: 'Updated description',
      venues: [{ id: 1 }],
      artists: [{ id: 2, is_headliner: true }],
    }

    const { result } = renderHook(() => useShowUpdate(), {
      wrapper: createWrapper(),
    })

    await act(async () => {
      result.current.mutate({ showId: 20, updates: fullUpdate })
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    const sentBody = JSON.parse(mockApiRequest.mock.calls[0][1].body)
    expect(sentBody.title).toBe('Full Update')
    expect(sentBody.event_date).toBe('2025-08-01T21:00:00Z')
    expect(sentBody.city).toBe('Tempe')
    expect(sentBody.price).toBe(25)
    expect(sentBody.age_requirement).toBe('18+')
    expect(sentBody.description).toBe('Updated description')
  })
})
