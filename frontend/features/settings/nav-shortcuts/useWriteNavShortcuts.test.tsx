import type { ReactNode } from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { queryKeys } from '@/lib/queryClient'
import type { NavShortcutsDocument } from '@/components/layout/nav/navShortcuts'
import { useWriteNavShortcuts } from './useWriteNavShortcuts'
import { answerAsServer, cachedShortcuts, clientStoring, savedRequests } from '@/test/navShortcutsEditor'

const apiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))

const ORIGINAL: NavShortcutsDocument = { version: 1, bottom_bar: ['shows', 'library', 'browse'] }
const FIRST: NavShortcutsDocument = { version: 1, bottom_bar: ['library', 'shows', 'browse'] }
const SECOND: NavShortcutsDocument = { version: 1, bottom_bar: ['library', 'browse', 'shows'] }

/** A request the test answers by hand. */
function heldRequest() {
  let succeed!: (document: NavShortcutsDocument | null) => void
  let fail!: () => void
  const promise = new Promise((resolve, reject) => {
    succeed = document =>
      resolve({ success: true, message: 'ok', ...(document && { nav_shortcuts: document }) })
    fail = () => reject(new Error('refused'))
  })
  return { promise, succeed, fail }
}

function setup(stored: NavShortcutsDocument | null) {
  const client = clientStoring(stored)
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
  const { result } = renderHook(() => useWriteNavShortcuts(), { wrapper })
  const write = (document: NavShortcutsDocument | null) => act(() => result.current.mutate(document))
  return { client, write }
}

/** Two writes, one after the other, with both requests held. */
async function twoWritesInFlight() {
  const first = heldRequest()
  const second = heldRequest()
  apiRequest.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
  const { client, write } = setup(ORIGINAL)
  write(FIRST)
  await waitFor(() => expect(cachedShortcuts(client)).toEqual(FIRST))
  write(SECOND)
  await waitFor(() => expect(cachedShortcuts(client)).toEqual(SECOND))
  return { client, write, first, second }
}

beforeEach(() => {
  apiRequest.mockReset()
  apiRequest.mockImplementation(answerAsServer)
})

describe('useWriteNavShortcuts', () => {
  it('shows the change in the profile cache before the request answers', async () => {
    const request = heldRequest()
    apiRequest.mockReturnValueOnce(request.promise)
    const { client, write } = setup(ORIGINAL)

    write(FIRST)

    await waitFor(() => expect(cachedShortcuts(client)).toEqual(FIRST))
    await waitFor(() => expect(apiRequest).toHaveBeenCalledTimes(1))
    expect(savedRequests(apiRequest)).toEqual([{ method: 'PUT', document: FIRST }])

    await act(async () => request.succeed(FIRST))
    expect(cachedShortcuts(client)).toEqual(FIRST)
  })

  it('deletes the stored document when given none', async () => {
    const { client, write } = setup(ORIGINAL)

    write(null)

    await waitFor(() => expect(apiRequest).toHaveBeenCalledTimes(1))
    expect(savedRequests(apiRequest)).toEqual([{ method: 'DELETE', document: undefined }])
    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toBeNull()
  })

  it('sends one request at a time, in the order the changes were made', async () => {
    const { client, first, second } = await twoWritesInFlight()

    // The second change is on screen, but its request waits for the first.
    expect(savedRequests(apiRequest)).toEqual([{ method: 'PUT', document: FIRST }])

    await act(async () => first.succeed(FIRST))
    await waitFor(() => expect(apiRequest).toHaveBeenCalledTimes(2))
    expect(savedRequests(apiRequest)[1]).toEqual({ method: 'PUT', document: SECOND })
    // The first answer did not undo the change made after it.
    expect(cachedShortcuts(client)).toEqual(SECOND)

    await act(async () => second.succeed(SECOND))
    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(SECOND)
  })

  it('goes back to the first change when only the second fails', async () => {
    const { client, first, second } = await twoWritesInFlight()

    await act(async () => first.succeed(FIRST))
    await waitFor(() => expect(apiRequest).toHaveBeenCalledTimes(2))
    await act(async () => second.fail())

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(FIRST)
  })

  it('goes back to what the account stored when both fail', async () => {
    const { client, first, second } = await twoWritesInFlight()

    await act(async () => first.fail())
    // The first failure leaves the later change on screen: its request is still to come.
    await waitFor(() => expect(apiRequest).toHaveBeenCalledTimes(2))
    expect(cachedShortcuts(client)).toEqual(SECOND)
    await act(async () => second.fail())

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(ORIGINAL)
  })

  it('keeps the second change when only the first fails', async () => {
    const { client, first, second } = await twoWritesInFlight()

    await act(async () => first.fail())
    await waitFor(() => expect(apiRequest).toHaveBeenCalledTimes(2))
    await act(async () => second.succeed(SECOND))

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(SECOND)
  })

  it('writes nothing into the profile of another account when a request outlives its session', async () => {
    const request = heldRequest()
    apiRequest.mockReturnValueOnce(request.promise)
    const { client, write } = setup(ORIGINAL)
    write(FIRST)
    await waitFor(() => expect(cachedShortcuts(client)).toEqual(FIRST))

    const nextAccount = { success: true, user: { id: 8, preferences: { nav_shortcuts: null } } }
    act(() => client.setQueryData(queryKeys.auth.profile, nextAccount))
    await act(async () => request.fail())

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(client.getQueryData(queryKeys.auth.profile)).toEqual(nextAccount)
  })

  // A sign-out clears the caches with the second write still queued behind
  // the first, and a queued write that is cleared never settles.
  it.each([
    { accountId: 7, who: 'the same account, signed in again' },
    { accountId: 8, who: 'another account' },
  ])('goes back to what the account stores when a write fails after a sign-out left one queued: $who', async ({ accountId }) => {
    const { client, write, first, second } = await twoWritesInFlight()
    const nowStored: NavShortcutsDocument = { version: 1, top_bar: ['home', 'atlas'] }

    act(() => client.clear())
    act(() =>
      client.setQueryData(queryKeys.auth.profile, {
        success: true,
        user: { id: accountId, preferences: { nav_shortcuts: nowStored } },
      })
    )
    // The request of the session that ended answers late.
    await act(async () => first.succeed(FIRST))
    expect(cachedShortcuts(client)).toEqual(nowStored)

    // The queued write was never sent, so the next request is the new write's.
    write({ version: 1, top_bar: ['home'] })
    await waitFor(() => expect(apiRequest).toHaveBeenCalledTimes(2))
    await act(async () => second.fail())

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(nowStored)
  })
})
