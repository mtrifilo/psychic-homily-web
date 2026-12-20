import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { createWrapper } from '@/test/utils'
import { radioQueryKeys } from '../api'
import type { RadioNowPlaying, RadioStationPreview } from '../types'

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import {
  keepLastGoodHalves,
  STATION_PREVIEWS_REREAD_MS,
  useStationPreviews,
} from './useStationPreviews'

const BASE = 'http://localhost:8080'
const SLUGS = ['kexp', 'wfmu', 'nts-radio']

// Fixtures carry only the fields the assertions read.
const onAir = { on_air: true } as RadioNowPlaying

function entry(overrides: Partial<RadioStationPreview> = {}): RadioStationPreview {
  return {
    slug: 'kexp',
    status: 'ok',
    latest_episode: null,
    latest_episode_status: 'ok',
    now_playing: onAir,
    now_playing_status: 'ok',
    ...overrides,
  }
}

const timedOutNowPlaying = entry({ now_playing: null, now_playing_status: 'timeout' })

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

  it('refuses more slugs than the server accepts, outside production', () => {
    // React reports the render error; keep the expected noise out of the log.
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    expect(() =>
      renderHook(() => useStationPreviews([...SLUGS, 'kxlu']), {
        wrapper: createWrapper(),
      })
    ).toThrow('useStationPreviews accepts at most 3 slugs, got 4')
    expect(mockApiRequest).not.toHaveBeenCalled()
    consoleError.mockRestore()
  })

  it('keeps the last good half when a refetch answers timeout', async () => {
    mockApiRequest.mockResolvedValueOnce({ stations: [entry()] })
    const { result } = renderHook(() => useStationPreviews(['kexp']), {
      wrapper: createWrapper(),
    })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))

    mockApiRequest.mockResolvedValueOnce({ stations: [timedOutNowPlaying] })
    // The refetch resolves with the cached result; the hook's own re-render
    // can land a tick later.
    let refetched: Awaited<ReturnType<typeof result.current.refetch>> | undefined
    await act(async () => {
      refetched = await result.current.refetch()
    })

    expect(mockApiRequest).toHaveBeenCalledTimes(2)
    expect(refetched?.data?.stations?.[0]).toMatchObject({
      now_playing: onAir,
      now_playing_status: 'ok',
    })
  })

  describe('re-reading after a transient answer', () => {
    beforeEach(() => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
    })
    afterEach(() => {
      vi.useRealTimers()
    })

    it('re-reads once when the first answer has a timed-out half, then stops', async () => {
      mockApiRequest.mockResolvedValue({ stations: [timedOutNowPlaying] })
      const { result } = renderHook(() => useStationPreviews(['kexp']), {
        wrapper: createWrapper(),
      })
      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledTimes(1)

      await act(async () => {
        await vi.advanceTimersByTimeAsync(STATION_PREVIEWS_REREAD_MS)
      })
      expect(mockApiRequest).toHaveBeenCalledTimes(2)

      // Still timing out: no further re-read until something refetches.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(STATION_PREVIEWS_REREAD_MS * 3)
      })
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
    })

    it('does not re-read when every answer is ok or not_found', async () => {
      mockApiRequest.mockResolvedValue({
        stations: [
          entry(),
          entry({
            slug: 'nope',
            status: 'not_found',
            latest_episode_status: 'not_found',
            now_playing: null,
            now_playing_status: 'not_found',
          }),
        ],
      })
      const { result } = renderHook(() => useStationPreviews(['kexp', 'nope']), {
        wrapper: createWrapper(),
      })
      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      await act(async () => {
        await vi.advanceTimersByTimeAsync(STATION_PREVIEWS_REREAD_MS * 2)
      })
      expect(mockApiRequest).toHaveBeenCalledTimes(1)
    })
  })
})

describe('keepLastGoodHalves', () => {
  it('returns the new response when nothing is cached', () => {
    const next = { stations: [timedOutNowPlaying] }
    expect(keepLastGoodHalves(undefined, next)).toBe(next)
  })

  it('keeps an ok half over a timeout or error, and takes every other answer', () => {
    const previous = {
      stations: [entry({ latest_episode: { show_name: 'Old' } as never })],
    }
    const next = {
      stations: [
        entry({
          latest_episode: null,
          latest_episode_status: 'error',
          now_playing: null,
          now_playing_status: 'timeout',
        }),
      ],
    }
    expect(keepLastGoodHalves(previous, next).stations?.[0]).toEqual(previous.stations[0])

    const newer = { stations: [entry({ now_playing: { on_air: false } as RadioNowPlaying })] }
    expect(keepLastGoodHalves(previous, newer).stations?.[0].now_playing).toEqual({
      on_air: false,
    })
  })

  it('restores a station whose lookup timed out, but trusts not_found', () => {
    const previous = { stations: [entry()] }
    const timedOut = entry({
      status: 'timeout',
      latest_episode_status: 'timeout',
      now_playing: null,
      now_playing_status: 'timeout',
    })
    expect(keepLastGoodHalves(previous, { stations: [timedOut] }).stations?.[0]).toEqual(
      previous.stations[0]
    )

    const gone = entry({
      status: 'not_found',
      latest_episode_status: 'not_found',
      now_playing: null,
      now_playing_status: 'not_found',
    })
    expect(keepLastGoodHalves(previous, { stations: [gone] }).stations?.[0]).toEqual(gone)
  })

  it('keeps nothing from a station that was not ok before', () => {
    const previous = {
      stations: [entry({ status: 'error', latest_episode_status: 'error', now_playing: null, now_playing_status: 'error' })],
    }
    const next = { stations: [timedOutNowPlaying] }
    expect(keepLastGoodHalves(previous, next).stations?.[0]).toEqual(timedOutNowPlaying)
  })
})
