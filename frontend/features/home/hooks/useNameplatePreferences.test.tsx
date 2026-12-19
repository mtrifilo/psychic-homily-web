import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { QueryClient } from '@tanstack/react-query'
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

import { useNameplatePreferences, useSaveNameplateMotion } from './useNameplatePreferences'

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
    expect(result.current).toEqual({ known: true, motion: true, pauseButton: true })

    profile = payload(7, { nameplate_motion: false, nameplate_pause_button: false })
    rerender()
    expect(result.current).toEqual({ known: true, motion: false, pauseButton: false })
  })
})

describe('useSaveNameplateMotion', () => {
  it('lets only the last press settle the cache, whatever order the answers come in', async () => {
    const queryClient = client(payload(7))
    const first = deferredPatch()
    const second = deferredPatch()
    const { result } = renderHook(() => useSaveNameplateMotion(), {
      wrapper: createWrapperWithClient(queryClient),
    })

    await act(async () => result.current.mutate(false))
    await act(async () => result.current.mutate(true))
    expect(storedMotion(queryClient)).toBe(true)

    await act(async () => second().resolve(true))
    // The earlier press answers last, and fails: it must not roll back over
    // the later one.
    await act(async () => first().reject())
    expect(storedMotion(queryClient)).toBe(true)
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
})
