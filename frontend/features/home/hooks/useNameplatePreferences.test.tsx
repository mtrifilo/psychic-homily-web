import { Activity } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, fireEvent, render, renderHook, screen } from '@testing-library/react'
import { QueryClient, defaultScheduler, notifyManager } from '@tanstack/react-query'
import { createWrapperWithClient } from '@/test/utils'
import { queryKeys } from '@/lib/queryClient'
import { resolveNameplatePreferences } from '../nameplatePreferences'

const apiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))

let profile: unknown
vi.mock('@/features/auth/hooks/useAuth', () => ({
  useProfile: () => ({ data: profile }),
}))

import {
  useNameplatePreferences,
  useSaveNameplateMotion,
  useUnconfirmedMotion,
} from './useNameplatePreferences'

function payload(id: number, preferences?: Record<string, unknown>) {
  return { success: true, user: { id, ...(preferences ? { preferences } : {}) } }
}

/** Keeps the profile entry with no observer (the shared client's `gcTime: 0`
 *  would collect it when `cancelQueries` touches it). */
function client(cached: unknown) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  queryClient.setQueryData(queryKeys.auth.profile, cached)
  return queryClient
}

const storedMotion = (queryClient: QueryClient) =>
  resolveNameplatePreferences(queryClient.getQueryData(queryKeys.auth.profile)).motion

/** A PATCH that answers when the test says. */
function deferredPatch() {
  let settle!: { resolve: (motion: boolean) => void; reject: () => void }
  apiRequest.mockImplementationOnce(
    () =>
      new Promise((resolve, reject) => {
        settle = {
          resolve: (motion: boolean) =>
            resolve({ success: true, nameplate_motion: motion, nameplate_pause_button: true }),
          reject: () => reject(new Error('Service unavailable')),
        }
      })
  )
  return () => settle
}

beforeEach(() => {
  apiRequest.mockReset()
  profile = undefined
})

describe('useNameplatePreferences', () => {
  it('is unknown until the profile names a viewer, whatever the resolver would say', () => {
    const { result, rerender } = renderHook(() => useNameplatePreferences())
    expect(result.current).toEqual({ known: false })

    profile = { success: false }
    rerender()
    expect(result.current).toEqual({ known: false })

    profile = payload(7)
    rerender()
    expect(result.current).toEqual({ known: true, viewerId: 7, motion: true, pauseButton: true })

    profile = payload(7, { nameplate_motion: false, nameplate_pause_button: false })
    rerender()
    expect(result.current).toEqual({
      known: true,
      viewerId: 7,
      motion: false,
      pauseButton: false,
    })
  })
})

describe('useSaveNameplateMotion', () => {
  it('sends presses one at a time, in press order, and settles on the last', async () => {
    const queryClient = client(payload(7))
    const first = deferredPatch()
    const second = deferredPatch()
    const { result } = renderHook(() => useSaveNameplateMotion(), {
      wrapper: createWrapperWithClient(queryClient),
    })

    await act(async () => result.current.mutate(false))
    await act(async () => result.current.mutate(true))
    // Both applied at once, one request out.
    expect(storedMotion(queryClient)).toBe(true)
    expect(apiRequest).toHaveBeenCalledTimes(1)
    expect(JSON.parse(apiRequest.mock.calls[0][1].body)).toEqual({ nameplate_motion: false })

    await act(async () => first().resolve(false))
    // The first answer does not settle over the later press.
    expect(storedMotion(queryClient)).toBe(true)
    expect(apiRequest).toHaveBeenCalledTimes(2)
    expect(JSON.parse(apiRequest.mock.calls[1][1].body)).toEqual({ nameplate_motion: true })

    await act(async () => second().resolve(true))
    expect(storedMotion(queryClient)).toBe(true)
  })

  it('restores the value stored before both presses when both fail, and refetches', async () => {
    const queryClient = client(payload(7))
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const first = deferredPatch()
    const second = deferredPatch()
    const { result } = renderHook(() => useSaveNameplateMotion(), {
      wrapper: createWrapperWithClient(queryClient),
    })

    await act(async () => result.current.mutate(false))
    await act(async () => result.current.mutate(true))
    invalidate.mockClear()
    await act(async () => first().reject())
    await act(async () => second().reject())
    // Nothing was stored, not the first press's optimistic false.
    expect(
      (queryClient.getQueryData(queryKeys.auth.profile) as ReturnType<typeof payload>).user
    ).toEqual({ id: 7, preferences: { nameplate_motion: null } })
    expect(storedMotion(queryClient)).toBe(true)
    // The first press might have been stored before the second failed.
    expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.auth.profile })
  })

  it('treats a press after a cache clear as alone, though a write queued before it never settles', async () => {
    const queryClient = client(payload(7))
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const first = deferredPatch()
    const { result } = renderHook(() => useSaveNameplateMotion(), {
      wrapper: createWrapperWithClient(queryClient),
    })

    await act(async () => result.current.mutate(false))
    // Queued behind the first; sign-out's clear drops it before it is sent.
    await act(async () => result.current.mutate(true))
    act(() => queryClient.clear())
    await act(async () => first().resolve(false))

    queryClient.setQueryData(queryKeys.auth.profile, payload(8, { nameplate_motion: false }))
    const lone = deferredPatch()
    await act(async () => result.current.mutate(true))
    invalidate.mockClear()
    await act(async () => lone().reject())
    expect(
      (queryClient.getQueryData(queryKeys.auth.profile) as ReturnType<typeof payload>).user
    ).toEqual({ id: 8, preferences: { nameplate_motion: false } })
    expect(invalidate).not.toHaveBeenCalled()
  })

  describe('the unconfirmed press', () => {
    // Mutation-state notifications run in the same task, so each read below
    // sees the write's current status.
    beforeEach(() => notifyManager.setScheduler(callback => callback()))
    afterEach(() => notifyManager.setScheduler(defaultScheduler))

    function renderBoth(queryClient: QueryClient, viewerId: unknown) {
      return renderHook(
        () => ({ save: useSaveNameplateMotion(), unconfirmed: useUnconfirmedMotion(viewerId) }),
        { wrapper: createWrapperWithClient(queryClient) }
      )
    }

    it('is the last press while it is pending or after it failed, not once it succeeded', async () => {
      const queryClient = client(payload(7))
      const { result } = renderBoth(queryClient, 7)
      expect(result.current.unconfirmed).toBeNull()

      const saved = deferredPatch()
      await act(async () => result.current.save.mutate(false))
      expect(result.current.unconfirmed).toBe(false)
      await act(async () => saved().resolve(false))
      expect(result.current.unconfirmed).toBeNull()

      const failed = deferredPatch()
      await act(async () => result.current.save.mutate(true))
      await act(async () => failed().reject())
      expect(result.current.unconfirmed).toBe(true)

      // Sign-out's clear takes it with the viewer. A mounted reader keeps
      // its last answer (the cache announces the removals before it empties);
      // sign-out unmounts the signed-in home, so the next reader is fresh.
      act(() => queryClient.clear())
      expect(renderBoth(queryClient, 7).result.current.unconfirmed).toBeNull()
    })

    it('belongs to the viewer who pressed', async () => {
      const queryClient = client(payload(7))
      const failed = deferredPatch()
      const { result } = renderBoth(queryClient, 7)
      await act(async () => result.current.save.mutate(false))
      await act(async () => failed().reject())
      expect(result.current.unconfirmed).toBe(false)

      const other = renderBoth(queryClient, 8)
      expect(other.result.current.unconfirmed).toBeNull()
    })

    // A navigation hides a page without unmounting it: the reader stops
    // hearing the mutation cache, then is shown again with no event to hear.
    // Both elements keep their identity, so showing re-renders nothing, and
    // the presser sits outside the hidden part, so no remount of it reports
    // to the cache either.
    it('is read again when a hidden reader is shown, though the write settled unheard', async () => {
      const queryClient = client(payload(7))
      const saved = deferredPatch()
      function Presser() {
        const save = useSaveNameplateMotion()
        return <button onClick={() => save.mutate(false)}>Pause</button>
      }
      function Reader() {
        return <output>{String(useUnconfirmedMotion(7))}</output>
      }
      const presser = <Presser />
      const reader = <Reader />
      const page = (mode: 'visible' | 'hidden') => (
        <>
          {presser}
          <Activity mode={mode}>{reader}</Activity>
        </>
      )
      const view = render(page('visible'), { wrapper: createWrapperWithClient(queryClient) })
      await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Pause' })))
      expect(screen.getByRole('status')).toHaveTextContent('false')

      view.rerender(page('hidden'))
      await act(async () => saved().resolve(false))
      view.rerender(page('visible'))
      expect(screen.getByRole('status')).toHaveTextContent('null')
    })

    it('outlives the default mutation lifetime once the home has unmounted', async () => {
      vi.useFakeTimers()
      try {
        const queryClient = client(payload(7))
        const failed = deferredPatch()
        const pressing = renderBoth(queryClient, 7)
        await act(async () => pressing.result.current.save.mutate(false))
        await act(async () => failed().reject())
        pressing.unmount()
        // Past the five minutes a settled mutation is kept by default.
        act(() => vi.advanceTimersByTime(30 * 60_000))

        const later = renderBoth(queryClient, 7)
        expect(later.result.current.unconfirmed).toBe(false)
      } finally {
        vi.useRealTimers()
      }
    })
  })

  it('rolls back a lone failed press without a refetch', async () => {
    const queryClient = client(payload(7))
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const patch = deferredPatch()
    const { result } = renderHook(() => useSaveNameplateMotion(), {
      wrapper: createWrapperWithClient(queryClient),
    })

    await act(async () => result.current.mutate(false))
    invalidate.mockClear()
    await act(async () => patch().reject())
    expect(storedMotion(queryClient)).toBe(true)
    expect(invalidate).not.toHaveBeenCalled()
  })

  it('restores the exact stored value when the only write fails', async () => {
    const queryClient = client(payload(7, { nameplate_motion: null }))
    const patch = deferredPatch()
    const { result } = renderHook(() => useSaveNameplateMotion(), {
      wrapper: createWrapperWithClient(queryClient),
    })

    await act(async () => result.current.mutate(false))
    expect(storedMotion(queryClient)).toBe(false)
    await act(async () => patch().reject())
    expect(
      (queryClient.getQueryData(queryKeys.auth.profile) as ReturnType<typeof payload>).user
    ).toEqual({ id: 7, preferences: { nameplate_motion: null } })
  })

  it('leaves another viewer’s profile alone when a write outlives the session', async () => {
    const queryClient = client(payload(7))
    const patch = deferredPatch()
    const { result } = renderHook(() => useSaveNameplateMotion(), {
      wrapper: createWrapperWithClient(queryClient),
    })

    await act(async () => result.current.mutate(false))
    queryClient.setQueryData(queryKeys.auth.profile, payload(8))
    await act(async () => patch().resolve(false))
    expect(queryClient.getQueryData(queryKeys.auth.profile)).toEqual(payload(8))
  })

  it('leaves another viewer’s profile alone when a failed write rolls back', async () => {
    const queryClient = client(payload(7))
    const patch = deferredPatch()
    const { result } = renderHook(() => useSaveNameplateMotion(), {
      wrapper: createWrapperWithClient(queryClient),
    })

    await act(async () => result.current.mutate(false))
    queryClient.setQueryData(queryKeys.auth.profile, payload(8, { nameplate_motion: false }))
    await act(async () => patch().reject())
    expect(queryClient.getQueryData(queryKeys.auth.profile)).toEqual(
      payload(8, { nameplate_motion: false })
    )
  })

  it('ignores the failure of a press a later one has replaced', async () => {
    const queryClient = client(payload(7))
    const first = deferredPatch()
    // The later two stay unanswered.
    deferredPatch()
    deferredPatch()
    const { result } = renderHook(() => useSaveNameplateMotion(), {
      wrapper: createWrapperWithClient(queryClient),
    })

    await act(async () => result.current.mutate(false))
    await act(async () => result.current.mutate(true))
    await act(async () => result.current.mutate(false))
    expect(storedMotion(queryClient)).toBe(false)
    // The first answers first (writes run in order); the last press stands.
    await act(async () => first().reject())
    expect(storedMotion(queryClient)).toBe(false)
  })
})
