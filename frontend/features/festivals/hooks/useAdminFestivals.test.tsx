import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient } from '@tanstack/react-query'
import { createWrapperWithClient } from '@/test/utils'

const mockApiRequest = vi.fn()

vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

// The endpoint builders embed API_BASE_URL; pin it so the assertions below
// match the exact URLs the hooks pass to apiRequest.
const BASE = 'http://localhost:8080'

import {
  useCreateFestival,
  useUpdateFestival,
  useDeleteFestival,
  useAddFestivalArtist,
  useUpdateLineupEntry,
  useRemoveLineupEntry,
  useCancelFestivalDay,
  useRestoreFestivalDay,
  useAddFestivalVenue,
  useRemoveFestivalVenue,
} from './useAdminFestivals'

let queryClient: QueryClient
let invalidateSpy: ReturnType<typeof vi.spyOn>
let cancelSpy: ReturnType<typeof vi.spyOn>

beforeEach(() => {
  vi.clearAllMocks()
  mockApiRequest.mockReset()
  queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false }, queries: { retry: false } },
  })
  invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
  cancelSpy = vi.spyOn(queryClient, 'cancelQueries')
})

function wrapper() {
  return createWrapperWithClient(queryClient)
}

describe('useCreateFestival', () => {
  it('POSTs to the create endpoint and invalidates the festivals key', async () => {
    mockApiRequest.mockResolvedValueOnce({ id: 1, name: 'M3F' })

    const { result } = renderHook(() => useCreateFestival(), {
      wrapper: wrapper(),
    })

    result.current.mutate({
      name: 'M3F',
      series_slug: 'm3f',
      edition_year: 2026,
      start_date: '2026-03-06',
      end_date: '2026-03-08',
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(`${BASE}/festivals`, {
      method: 'POST',
      body: JSON.stringify({
        name: 'M3F',
        series_slug: 'm3f',
        edition_year: 2026,
        start_date: '2026-03-06',
        end_date: '2026-03-08',
      }),
    })
    await waitFor(() =>
      expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
    )
    // Cancelling first keeps an in-flight first fetch's pre-write response
    // from winning over the refetch.
    expect(cancelSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
    expect(cancelSpy.mock.invocationCallOrder[0]).toBeLessThan(
      invalidateSpy.mock.invocationCallOrder[0]
    )
  })

  it('surfaces the error and does not invalidate when the request fails', async () => {
    mockApiRequest.mockRejectedValueOnce(new Error('boom'))

    const { result } = renderHook(() => useCreateFestival(), {
      wrapper: wrapper(),
    })

    result.current.mutate({
      name: 'M3F',
      series_slug: 'm3f',
      edition_year: 2026,
      start_date: '2026-03-06',
      end_date: '2026-03-08',
    })

    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(result.current.error).toEqual(new Error('boom'))
    expect(invalidateSpy).not.toHaveBeenCalled()
  })
})

describe('useUpdateFestival', () => {
  it('PUTs to the festival endpoint and invalidates on success', async () => {
    mockApiRequest.mockResolvedValueOnce({ id: 42, name: 'Renamed' })

    const { result } = renderHook(() => useUpdateFestival(), {
      wrapper: wrapper(),
    })

    result.current.mutate({ festivalId: 42, data: { name: 'Renamed' } })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(`${BASE}/festivals/42`, {
      method: 'PUT',
      body: JSON.stringify({ name: 'Renamed' }),
    })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
  })
})

describe('useDeleteFestival', () => {
  it('DELETEs the festival endpoint and invalidates on success', async () => {
    mockApiRequest.mockResolvedValueOnce(undefined)

    const { result } = renderHook(() => useDeleteFestival(), {
      wrapper: wrapper(),
    })

    result.current.mutate(42)

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(`${BASE}/festivals/42`, {
      method: 'DELETE',
    })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
  })
})

describe('useAddFestivalArtist', () => {
  it('POSTs to the lineup endpoint and invalidates on success', async () => {
    mockApiRequest.mockResolvedValueOnce({ id: 1, artist_id: 7 })

    const { result } = renderHook(() => useAddFestivalArtist(), {
      wrapper: wrapper(),
    })

    result.current.mutate({
      festivalId: 1,
      data: { artist_id: 7, billing_tier: 'headliner' },
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(`${BASE}/festivals/1/artists`, {
      method: 'POST',
      body: JSON.stringify({ artist_id: 7, billing_tier: 'headliner' }),
    })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
  })
})

describe('useUpdateLineupEntry', () => {
  it('PUTs to the lineup-entry endpoint and invalidates on success', async () => {
    mockApiRequest.mockResolvedValueOnce({ id: 1, artist_id: 7 })

    const { result } = renderHook(() => useUpdateLineupEntry(), {
      wrapper: wrapper(),
    })

    result.current.mutate({
      festivalId: 1,
      entryId: 7,
      data: { position: 3 },
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(
      `${BASE}/festivals/1/lineup/7`,
      { method: 'PUT', body: JSON.stringify({ position: 3 }) }
    )
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
  })
})

describe('useRemoveLineupEntry', () => {
  it('DELETEs the lineup-entry endpoint and invalidates on success', async () => {
    mockApiRequest.mockResolvedValueOnce(undefined)

    const { result } = renderHook(() => useRemoveLineupEntry(), {
      wrapper: wrapper(),
    })

    result.current.mutate({ festivalId: 1, entryId: 7 })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(
      `${BASE}/festivals/1/lineup/7`,
      { method: 'DELETE' }
    )
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
  })
})

describe('cancelled days', () => {
  const url = `${BASE}/festivals/1/cancelled-days/2026-03-07`

  it('useCancelFestivalDay PUTs the source and invalidates on success', async () => {
    mockApiRequest.mockResolvedValueOnce({})
    const { result } = renderHook(() => useCancelFestivalDay(), {
      wrapper: wrapper(),
    })
    result.current.mutate({
      festivalId: 1,
      dayDate: '2026-03-07',
      sourceUrl: 'https://example.com/storm',
    })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledWith(url, {
      method: 'PUT',
      body: JSON.stringify({ source_url: 'https://example.com/storm' }),
    })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
  })

  it('useRestoreFestivalDay DELETEs the mark and invalidates on success', async () => {
    mockApiRequest.mockResolvedValueOnce(undefined)
    const { result } = renderHook(() => useRestoreFestivalDay(), {
      wrapper: wrapper(),
    })
    result.current.mutate({ festivalId: 1, dayDate: '2026-03-07' })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledWith(url, { method: 'DELETE' })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
  })
})

describe('useAddFestivalVenue', () => {
  it('POSTs to the venue endpoint and invalidates on success', async () => {
    mockApiRequest.mockResolvedValueOnce({ id: 1, venue_id: 9 })

    const { result } = renderHook(() => useAddFestivalVenue(), {
      wrapper: wrapper(),
    })

    result.current.mutate({
      festivalId: 1,
      data: { venue_id: 9, is_primary: true },
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(`${BASE}/festivals/1/venues`, {
      method: 'POST',
      body: JSON.stringify({ venue_id: 9, is_primary: true }),
    })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
  })
})

describe('useRemoveFestivalVenue', () => {
  it('DELETEs the venue endpoint and invalidates on success', async () => {
    mockApiRequest.mockResolvedValueOnce(undefined)

    const { result } = renderHook(() => useRemoveFestivalVenue(), {
      wrapper: wrapper(),
    })

    result.current.mutate({ festivalId: 1, venueId: 9 })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    expect(mockApiRequest).toHaveBeenCalledWith(
      `${BASE}/festivals/1/venues/9`,
      { method: 'DELETE' }
    )
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['festivals'] })
  })
})
