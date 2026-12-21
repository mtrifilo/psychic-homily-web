import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient } from '@tanstack/react-query'
import { createWrapper, createWrapperWithClient } from '@/test/utils'
import { radioQueryKeys } from '../api'
import type {
  RadioNowPlaying,
  RadioStationEpisodeRow,
  RadioStationPreview,
} from '../types'

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import {
  keepLastAiredEpisode,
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
      expect.objectContaining({ method: 'GET' })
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

  describe('asking again after a transient answer', () => {
    beforeEach(() => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
    })
    afterEach(() => {
      vi.useRealTimers()
    })

    /** Renders the hook for KEXP. Every field the assertions use is read
     *  during render: React Query re-renders only for fields a render read. */
    function renderKexp() {
      return renderHook(
        () => {
          const query = useStationPreviews(['kexp'])
          return {
            query,
            kexp: query.data?.stations?.[0],
            fetchStatus: query.fetchStatus,
            isError: query.isError,
          }
        },
        { wrapper: createWrapper() }
      )
    }

    const advance = (ms: number) =>
      act(async () => {
        await vi.advanceTimersByTimeAsync(ms)
      })

    it('shows the first answer at once, asks once more, then stops', async () => {
      mockApiRequest
        .mockResolvedValueOnce({ stations: [timedOutNowPlaying] })
        .mockResolvedValueOnce({ stations: [entry()] })
      const { result } = renderKexp()

      await waitFor(() => expect(result.current.kexp?.now_playing_status).toBe('timeout'))
      expect(result.current.fetchStatus).toBe('fetching')
      expect(mockApiRequest).toHaveBeenCalledTimes(1)

      await advance(STATION_PREVIEWS_REREAD_MS)
      await waitFor(() => expect(result.current.kexp?.now_playing).toEqual(onAir))
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
      expect(result.current.fetchStatus).toBe('idle')

      await advance(STATION_PREVIEWS_REREAD_MS * 3)
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
    })

    it('asks only once more when the second answer is still transient', async () => {
      mockApiRequest.mockResolvedValue({ stations: [timedOutNowPlaying] })
      const { result } = renderKexp()
      await waitFor(() => expect(result.current.kexp).toBeDefined())

      await advance(STATION_PREVIEWS_REREAD_MS)
      await waitFor(() => expect(result.current.fetchStatus).toBe('idle'))
      await advance(STATION_PREVIEWS_REREAD_MS * 3)
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
    })

    it('keeps the first answer, and asks no more, when the second request fails', async () => {
      const unavailable = Object.assign(new Error('Service Unavailable'), { status: 503 })
      mockApiRequest
        .mockResolvedValueOnce({ stations: [timedOutNowPlaying] })
        .mockRejectedValue(unavailable)
      const { result } = renderKexp()
      await waitFor(() => expect(result.current.kexp).toBeDefined())

      await advance(STATION_PREVIEWS_REREAD_MS)
      await waitFor(() => expect(result.current.fetchStatus).toBe('idle'))
      expect(result.current.isError).toBe(false)
      expect(result.current.kexp).toEqual(timedOutNowPlaying)

      await advance(STATION_PREVIEWS_REREAD_MS * 3)
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
    })

    it('asks again on a refetch that answers transient, not only on the first read', async () => {
      mockApiRequest
        .mockResolvedValueOnce({ stations: [entry()] })
        .mockResolvedValueOnce({ stations: [timedOutNowPlaying] })
        .mockResolvedValueOnce({ stations: [entry()] })
      const { result } = renderKexp()
      await waitFor(() => expect(result.current.kexp?.now_playing).toEqual(onAir))

      act(() => {
        void result.current.query.refetch()
      })
      // A timed-out now-playing is not carried: no live mark from an old answer.
      await waitFor(() => expect(result.current.kexp?.now_playing).toBeNull())
      await advance(STATION_PREVIEWS_REREAD_MS)
      await waitFor(() => expect(result.current.kexp?.now_playing).toEqual(onAir))
      expect(mockApiRequest).toHaveBeenCalledTimes(3)
    })

    it('asks again on the next mount when the section unmounts during the wait', async () => {
      // gcTime keeps the reverted answer cached across the unmount, as the
      // app's client does; the shared test client collects it at once.
      const queryClient = new QueryClient({
        defaultOptions: { queries: { retry: false, gcTime: Infinity } },
      })
      const wrapper = createWrapperWithClient(queryClient)
      mockApiRequest
        .mockResolvedValueOnce({ stations: [timedOutNowPlaying] })
        .mockResolvedValueOnce({ stations: [entry()] })

      const first = renderHook(() => useStationPreviews(['kexp']).data, { wrapper })
      await waitFor(() => expect(first.result.current).toBeDefined())
      first.unmount()
      await advance(STATION_PREVIEWS_REREAD_MS * 2)
      // The wait was cancelled, so its second request never went out.
      expect(mockApiRequest).toHaveBeenCalledTimes(1)
      expect(queryClient.getQueryData(radioQueryKeys.stationPreviews(['kexp']))).toEqual({
        stations: [timedOutNowPlaying],
      })

      const again = renderHook(() => useStationPreviews(['kexp']).data, { wrapper })
      await waitFor(() =>
        expect(again.result.current?.stations?.[0].now_playing).toEqual(onAir)
      )
      expect(mockApiRequest).toHaveBeenCalledTimes(2)
      again.unmount()
      queryClient.clear()
    })

    it('does not ask again when every answer is ok or not_found', async () => {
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

      await advance(STATION_PREVIEWS_REREAD_MS * 2)
      expect(mockApiRequest).toHaveBeenCalledTimes(1)
    })
  })
})

describe('keepLastAiredEpisode', () => {
  const oldEpisode = { show_name: 'Old' } as RadioStationEpisodeRow

  it('returns the new response when nothing is cached', () => {
    const next = { stations: [timedOutNowPlaying] }
    expect(keepLastAiredEpisode(undefined, next)).toBe(next)
  })

  it('keeps an ok episode over a timeout or error, but never carries now-playing', () => {
    const previous = { stations: [entry({ latest_episode: oldEpisode })] }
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
    expect(keepLastAiredEpisode(previous, next).stations?.[0]).toEqual(
      entry({
        latest_episode: oldEpisode,
        now_playing: null,
        now_playing_status: 'timeout',
      })
    )
  })

  it('takes a new ok answer, including a null episode', () => {
    const previous = { stations: [entry({ latest_episode: oldEpisode })] }
    const next = { stations: [entry({ latest_episode: null })] }
    expect(keepLastAiredEpisode(previous, next).stations?.[0].latest_episode).toBeNull()
  })

  it('restores the episode of a station whose lookup timed out, but trusts not_found', () => {
    const previous = { stations: [entry({ latest_episode: oldEpisode })] }
    const timedOut = entry({
      status: 'timeout',
      latest_episode_status: 'timeout',
      now_playing: null,
      now_playing_status: 'timeout',
    })
    expect(keepLastAiredEpisode(previous, { stations: [timedOut] }).stations?.[0]).toEqual(
      entry({
        latest_episode: oldEpisode,
        now_playing: null,
        now_playing_status: 'timeout',
      })
    )

    const gone = entry({
      status: 'not_found',
      latest_episode_status: 'not_found',
      now_playing: null,
      now_playing_status: 'not_found',
    })
    expect(keepLastAiredEpisode(previous, { stations: [gone] }).stations?.[0]).toEqual(gone)
  })

  it('keeps nothing from a station whose episode was not ok before', () => {
    const previous = {
      stations: [
        entry({
          status: 'error',
          latest_episode_status: 'error',
          now_playing: null,
          now_playing_status: 'error',
        }),
      ],
    }
    const next = { stations: [entry({ latest_episode_status: 'timeout' })] }
    expect(keepLastAiredEpisode(previous, next).stations?.[0]).toEqual(next.stations[0])
  })
})
