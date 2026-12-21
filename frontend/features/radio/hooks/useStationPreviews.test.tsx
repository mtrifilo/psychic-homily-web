import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { onlineManager, QueryClient } from '@tanstack/react-query'
import { createWrapper, createWrapperWithClient } from '@/test/utils'
import { radioQueryKeys } from '../api'
import type {
  RadioNowPlaying,
  RadioStationPreview,
  RadioStationPreviewsResponse,
} from '../types'

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import { hasTransientAnswer, useStationPreviews } from './useStationPreviews'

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
        now_playing: onAir,
        now_playing_status: 'ok',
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

  it.each([
    ['a repeated slug', ['kexp', 'kexp']],
    ['a blank slug', ['kexp', ' ']],
  ])('refuses %s, outside production', (_, slugs) => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    expect(() =>
      renderHook(() => useStationPreviews(slugs), { wrapper: createWrapper() })
    ).toThrow('useStationPreviews needs distinct, non-blank slugs')
    expect(mockApiRequest).not.toHaveBeenCalled()
    consoleError.mockRestore()
  })

  describe('when a station could not be read', () => {
    // gcTime keeps an answer cached across an unmount, as the app's client
    // does; the shared test client collects it at once.
    let queryClient: QueryClient

    beforeEach(() => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
      queryClient = new QueryClient({
        defaultOptions: { queries: { retry: false, gcTime: Infinity } },
      })
    })
    afterEach(() => {
      queryClient.clear()
      vi.useRealTimers()
    })

    /** Mounts the hook for KEXP, reading `data` during render so the hook
     *  re-renders when it changes; resolves once data has arrived. */
    async function mountKexp() {
      const view = renderHook(() => useStationPreviews(['kexp']).data, {
        wrapper: createWrapperWithClient(queryClient),
      })
      await waitFor(() => expect(view.result.current).toBeDefined())
      return view
    }

    const advance = (ms: number) =>
      act(async () => {
        await vi.advanceTimersByTimeAsync(ms)
      })

    it('does not poll: time alone never asks again', async () => {
      mockApiRequest.mockResolvedValue({ stations: [timedOutNowPlaying] })
      await mountKexp()
      await advance(5 * 60 * 1000)
      expect(mockApiRequest).toHaveBeenCalledTimes(1)
    })

    it('asks again once on a network reconnect', async () => {
      mockApiRequest
        .mockResolvedValueOnce({ stations: [timedOutNowPlaying] })
        .mockResolvedValueOnce({ stations: [entry()] })
      const view = await mountKexp()

      act(() => onlineManager.setOnline(false))
      act(() => onlineManager.setOnline(true))
      await waitFor(() =>
        expect(view.result.current?.stations?.[0].now_playing).toEqual(onAir)
      )
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
    })

    it('asks again when a remount waits for the viewport, then enables', async () => {
      mockApiRequest
        .mockResolvedValueOnce({ stations: [timedOutNowPlaying] })
        .mockResolvedValueOnce({ stations: [entry()] })
      ;(await mountKexp()).unmount()

      const gated = renderHook(
        ({ enabled }: { enabled: boolean }) =>
          useStationPreviews(['kexp'], { enabled }).data,
        { wrapper: createWrapperWithClient(queryClient), initialProps: { enabled: false } }
      )
      await advance(100)
      expect(mockApiRequest).toHaveBeenCalledTimes(1)

      gated.rerender({ enabled: true })
      await waitFor(() =>
        expect(gated.result.current?.stations?.[0].now_playing).toEqual(onAir)
      )
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
    })

    it('asks again on the next mount, at once', async () => {
      mockApiRequest
        .mockResolvedValueOnce({ stations: [timedOutNowPlaying] })
        .mockResolvedValueOnce({ stations: [entry()] })
      const first = await mountKexp()
      first.unmount()

      const again = await mountKexp()
      await waitFor(() =>
        expect(again.result.current?.stations?.[0].now_playing).toEqual(onAir)
      )
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
    })

    it('keeps a fully read answer for 60 s across mounts, then asks again', async () => {
      mockApiRequest.mockResolvedValue({ stations: [entry()] })
      const first = await mountKexp()
      first.unmount()

      await advance(30 * 1000)
      ;(await mountKexp()).unmount()
      expect(mockApiRequest).toHaveBeenCalledTimes(1)

      await advance(31 * 1000)
      await mountKexp()
      await waitFor(() => expect(mockApiRequest).toHaveBeenCalledTimes(2))
    })

    it('treats not_found as a full answer, not one to ask again for', async () => {
      mockApiRequest.mockResolvedValue({
        stations: [
          entry({
            status: 'not_found',
            latest_episode_status: 'not_found',
            now_playing: null,
            now_playing_status: 'not_found',
          }),
        ],
      })
      const first = await mountKexp()
      first.unmount()
      await mountKexp()
      expect(mockApiRequest).toHaveBeenCalledTimes(1)
    })
  })
})

describe('hasTransientAnswer', () => {
  const response = (...stations: RadioStationPreview[]): RadioStationPreviewsResponse => ({
    stations,
  })

  it('is false with no data, no stations, or only ok and not_found answers', () => {
    expect(hasTransientAnswer(undefined)).toBe(false)
    expect(hasTransientAnswer({ stations: null })).toBe(false)
    expect(
      hasTransientAnswer(
        response(
          entry({ latest_episode: null }),
          entry({
            slug: 'nope',
            status: 'not_found',
            latest_episode_status: 'not_found',
            now_playing: null,
            now_playing_status: 'not_found',
          })
        )
      )
    ).toBe(false)
  })

  it('is true when a station or either half answered timeout or error', () => {
    expect(hasTransientAnswer(response(entry(), timedOutNowPlaying))).toBe(true)
    expect(
      hasTransientAnswer(response(entry({ latest_episode_status: 'error' })))
    ).toBe(true)
    expect(
      hasTransientAnswer(
        response(
          entry({
            status: 'timeout',
            latest_episode_status: 'timeout',
            now_playing: null,
            now_playing_status: 'timeout',
          })
        )
      )
    ).toBe(true)
  })
})
