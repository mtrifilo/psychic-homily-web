import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'
import { createWrapper } from '@/test/utils'

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import { useVenueAnnouncedShows } from './useVenues'

describe('useVenueAnnouncedShows', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
  })

  it('asks for nothing when the address names no alert day', () => {
    const { result } = renderHook(() => useVenueAnnouncedShows(7, null), {
      wrapper: createWrapper(),
    })
    expect(mockApiRequest).not.toHaveBeenCalled()
    expect(result.current.fetchStatus).toBe('idle')
  })

  it('asks the venue for the shows it announced that day', async () => {
    mockApiRequest.mockResolvedValueOnce({
      venue_id: 7,
      day: '2026-11-19',
      show_ids: [3, 2],
    })
    const { result } = renderHook(
      () => useVenueAnnouncedShows(7, '2026-11-19'),
      { wrapper: createWrapper() }
    )

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    const [url, init] = mockApiRequest.mock.calls[0]
    expect(url).toMatch(/\/venues\/7\/shows\/announced\?day=2026-11-19$/)
    expect(init).toEqual({ method: 'GET' })
    expect(result.current.data?.show_ids).toEqual([3, 2])
  })
})
