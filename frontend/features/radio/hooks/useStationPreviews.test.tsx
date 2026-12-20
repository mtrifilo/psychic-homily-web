import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'
import { createWrapper } from '@/test/utils'
import { radioQueryKeys } from '../api'

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import { useStationPreviews } from './useStationPreviews'

const BASE = 'http://localhost:8080'
const SLUGS = ['kexp', 'wfmu', 'nts-radio']

describe('useStationPreviews', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
  })

  it('keys the query by the slug list, in order', () => {
    expect(radioQueryKeys.stationPreviews(SLUGS)).toEqual([
      'radio',
      'station-previews',
      ['kexp', 'wfmu', 'nts-radio'],
    ])
  })

  it('fetches every station in one request with a comma-separated slug list', async () => {
    const mockResponse = {
      stations: SLUGS.map(slug => ({
        slug,
        status: 'ok',
        latest_episode: null,
        latest_episode_status: 'ok',
        now_playing: null,
        now_playing_status: 'timeout',
      })),
    }
    mockApiRequest.mockResolvedValueOnce(mockResponse)

    const { result } = renderHook(() => useStationPreviews(SLUGS), {
      wrapper: createWrapper(),
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    expect(mockApiRequest).toHaveBeenCalledWith(
      `${BASE}/radio/station-previews?slugs=kexp,wfmu,nts-radio`,
      { method: 'GET' }
    )
    expect(result.current.data).toEqual(mockResponse)
  })

  it('does not fetch for an empty slug list', () => {
    const { result } = renderHook(() => useStationPreviews([]), {
      wrapper: createWrapper(),
    })
    expect(mockApiRequest).not.toHaveBeenCalled()
    expect(result.current.fetchStatus).toBe('idle')
  })

  it('does not fetch while disabled, then fetches once enabled', async () => {
    mockApiRequest.mockResolvedValue({ stations: [] })
    const { result, rerender } = renderHook(
      ({ enabled }: { enabled: boolean }) => useStationPreviews(SLUGS, { enabled }),
      { wrapper: createWrapper(), initialProps: { enabled: false } }
    )
    expect(mockApiRequest).not.toHaveBeenCalled()
    expect(result.current.fetchStatus).toBe('idle')

    rerender({ enabled: true })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
  })

  it('surfaces a whole-request error', async () => {
    const error = new Error('Unprocessable Entity')
    Object.assign(error, { status: 422 })
    mockApiRequest.mockRejectedValueOnce(error)

    const { result } = renderHook(() => useStationPreviews(SLUGS), {
      wrapper: createWrapper(),
    })

    await waitFor(() => expect(result.current.isError).toBe(true))
    expect((result.current.error as Error).message).toBe('Unprocessable Entity')
  })
})
