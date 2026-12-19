import type { ReactNode } from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { queryKeys } from '@/lib/queryClient'
import type { NavShortcutsDocument } from '@/components/layout/nav/navShortcuts'
import { useWriteNavShortcuts } from './useWriteNavShortcuts'
import type { NavShortcutsBarChange } from './useWriteNavShortcuts'
import {
  answerAsServer, cachedShortcuts, clientStoring, savedOnAnotherDevice, savedRequests, sessionBecomes,
} from '@/test/navShortcutsEditor'

const apiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))

const ORIGINAL: NavShortcutsDocument = { version: 1, bottom_bar: ['shows', 'library', 'browse'] }
const FIRST: NavShortcutsDocument = { version: 1, bottom_bar: ['library', 'shows', 'browse'] }
const SECOND: NavShortcutsDocument = { version: 1, bottom_bar: ['library', 'browse', 'shows'] }
const TOP_LIST = ['home', 'atlas']

/** A save the test answers by hand. */
function heldSave() {
  let succeed!: (document: NavShortcutsDocument | null) => void
  let fail!: () => void
  const promise = new Promise((resolve, reject) => {
    succeed = document =>
      resolve({ success: true, message: 'ok', ...(document && { nav_shortcuts: document }) })
    fail = () => reject(new Error('refused'))
  })
  return { promise, succeed, fail }
}

/** Answer the next saves by hand, oldest first. Every other request is answered as the server does. */
function holdSaves(...held: Array<{ promise: Promise<unknown> }>) {
  const waiting = [...held]
  apiRequest.mockImplementation((endpoint: string, options: { method: string; body?: string }) => {
    const next = options.method === 'GET' ? undefined : waiting.shift()
    return next ? next.promise : answerAsServer(endpoint, options)
  })
}

function setup(stored: NavShortcutsDocument | null) {
  const client = clientStoring(stored)
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
  const { result } = renderHook(() => useWriteNavShortcuts(), { wrapper })
  const change = (barChange: NavShortcutsBarChange) => act(() => result.current.mutate(barChange))
  /** Change the bottom bar to the list `document` holds for it, or reset it. */
  const write = (document: NavShortcutsDocument | null) =>
    change({ bar: 'bottom_bar', ids: document?.bottom_bar ?? null })
  return { client, change, write }
}

/** Two writes, one after the other, with both saves held. */
async function twoWritesInFlight() {
  const first = heldSave()
  const second = heldSave()
  holdSaves(first, second)
  const { client, change, write } = setup(ORIGINAL)
  write(FIRST)
  await waitFor(() => expect(cachedShortcuts(client)).toEqual(FIRST))
  write(SECOND)
  await waitFor(() => expect(cachedShortcuts(client)).toEqual(SECOND))
  return { client, change, write, first, second }
}

const savesSent = (count: number) =>
  waitFor(() => expect(savedRequests(apiRequest)).toHaveLength(count))

beforeEach(() => {
  apiRequest.mockReset()
  apiRequest.mockImplementation(answerAsServer)
})

describe('useWriteNavShortcuts', () => {
  it('shows the change in the profile cache before the save answers', async () => {
    const save = heldSave()
    holdSaves(save)
    const { client, write } = setup(ORIGINAL)

    write(FIRST)

    await waitFor(() => expect(cachedShortcuts(client)).toEqual(FIRST))
    await savesSent(1)
    expect(savedRequests(apiRequest)).toEqual([{ method: 'PUT', document: FIRST }])

    await act(async () => save.succeed(FIRST))
    expect(cachedShortcuts(client)).toEqual(FIRST)
  })

  it('deletes the stored document when the change leaves the account no list', async () => {
    const { client, write } = setup(ORIGINAL)

    write(null)

    await savesSent(1)
    expect(savedRequests(apiRequest)).toEqual([{ method: 'DELETE', document: undefined }])
    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toBeNull()
  })

  it('sends one save at a time, in the order the changes were made', async () => {
    const { client, first, second } = await twoWritesInFlight()

    // The second change is on screen, but its save waits for the first.
    await savesSent(1)
    expect(savedRequests(apiRequest)).toEqual([{ method: 'PUT', document: FIRST }])

    await act(async () => first.succeed(FIRST))
    await savesSent(2)
    expect(savedRequests(apiRequest)[1]).toEqual({ method: 'PUT', document: SECOND })
    // The first answer did not undo the change made after it.
    expect(cachedShortcuts(client)).toEqual(SECOND)

    await act(async () => second.succeed(SECOND))
    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(SECOND)
  })

  it('goes back to the first change when only the second fails', async () => {
    const { client, first, second } = await twoWritesInFlight()

    await savesSent(1)
    await act(async () => first.succeed(FIRST))
    await savesSent(2)
    await act(async () => second.fail())

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(FIRST)
  })

  it('goes back to what the account stored when both fail', async () => {
    const { client, first, second } = await twoWritesInFlight()

    await savesSent(1)
    await act(async () => first.fail())
    // The first failure leaves the later change on screen: its save is still to come.
    await savesSent(2)
    expect(cachedShortcuts(client)).toEqual(SECOND)
    await act(async () => second.fail())

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(ORIGINAL)
  })

  it('keeps the second change when only the first fails', async () => {
    const { client, first, second } = await twoWritesInFlight()

    await savesSent(1)
    await act(async () => first.fail())
    await savesSent(2)
    await act(async () => second.succeed(SECOND))

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(SECOND)
  })

  // A save replaces the whole document, and the bar not being changed is the
  // one the person sets on their other device.
  // A page mounting or the session poll can read the profile while a save is
  // out. The server answers that read from before the save, and the answer
  // can arrive after the save has settled.
  describe('a profile read that starts during a save', () => {
    const PROFILE_BEFORE_THE_SAVE = {
      success: true,
      user: { id: 7, preferences: { nav_shortcuts: ORIGINAL } },
    }

    /**
     * A read of the profile, started now. `answer` gives it the server's
     * answer and waits long enough for that answer to reach the cache if it
     * is going to.
     */
    function startProfileRead(client: ReturnType<typeof setup>['client']) {
      let resolve!: (profile: unknown) => void
      const answered = new Promise(done => {
        resolve = done
      })
      // A read that is dropped settles too, with what the cache held.
      const settled = client
        .fetchQuery({ queryKey: queryKeys.auth.profile, queryFn: () => answered, staleTime: 0 })
        .catch(() => undefined)
      const answer = async (profile: unknown) => {
        resolve(profile)
        await settled
        await act(() => new Promise(done => setTimeout(done, 0)))
      }
      return { answer }
    }

    it('does not put the old bar back when it answers after the save', async () => {
      const save = heldSave()
      holdSaves(save)
      const { client, write } = setup(ORIGINAL)

      write(FIRST)
      await savesSent(1)
      const read = startProfileRead(client)
      await act(async () => save.succeed(FIRST))
      await waitFor(() => expect(client.isMutating()).toBe(0))
      await read.answer(PROFILE_BEFORE_THE_SAVE)

      expect(cachedShortcuts(client)).toEqual(FIRST)
      // The next natural read re-validates the entry.
      expect(client.getQueryState(queryKeys.auth.profile)?.isInvalidated).toBe(true)
    })

    it('does not put the unsaved bar back when it answers after a save that failed', async () => {
      const save = heldSave()
      holdSaves(save)
      const { client, write } = setup(ORIGINAL)

      write(FIRST)
      await savesSent(1)
      const read = startProfileRead(client)
      await act(async () => save.fail())
      await waitFor(() => expect(client.isMutating()).toBe(0))
      // What the tab showed while the save was out, which the account never held.
      await read.answer({ success: true, user: { id: 7, preferences: { nav_shortcuts: FIRST } } })

      expect(cachedShortcuts(client)).toEqual(ORIGINAL)
    })

    // An earlier save settling must not make the profile look due for a read
    // while a later one is still out: a page mounting then would start one.
    it('is not invited by an earlier save while a later one is out', async () => {
      const { client, first, second } = await twoWritesInFlight()

      await act(async () => first.succeed(FIRST))
      await savesSent(2)
      expect(client.getQueryState(queryKeys.auth.profile)?.isInvalidated).toBe(false)

      await act(async () => second.succeed(SECOND))
      await waitFor(() => expect(client.isMutating()).toBe(0))
      expect(cachedShortcuts(client)).toEqual(SECOND)
      expect(client.getQueryState(queryKeys.auth.profile)?.isInvalidated).toBe(true)
    })
  })

  describe('the bar that is not being changed', () => {
    const fromAnotherDevice = ['atlas', 'browse', 'radio']

    it('is saved as the account holds it now, not as this tab last read it', async () => {
      const { client, change } = setup(ORIGINAL)
      savedOnAnotherDevice({ version: 1, bottom_bar: fromAnotherDevice })

      change({ bar: 'top_bar', ids: TOP_LIST })

      const saved = { version: 1, top_bar: TOP_LIST, bottom_bar: fromAnotherDevice }
      await savesSent(1)
      expect(savedRequests(apiRequest)).toEqual([{ method: 'PUT', document: saved }])
      await waitFor(() => expect(client.isMutating()).toBe(0))
      // The tab has the other device's list from then on.
      expect(cachedShortcuts(client)).toEqual(saved)
    })

    it('is kept when this bar is reset in a tab that knew of no list for it', async () => {
      const { client, change } = setup({ version: 1, top_bar: TOP_LIST })
      savedOnAnotherDevice({ version: 1, top_bar: TOP_LIST, bottom_bar: fromAnotherDevice })

      change({ bar: 'top_bar', ids: null })

      const saved = { version: 1, bottom_bar: fromAnotherDevice }
      await savesSent(1)
      expect(savedRequests(apiRequest)).toEqual([{ method: 'PUT', document: saved }])
      await waitFor(() => expect(client.isMutating()).toBe(0))
      expect(cachedShortcuts(client)).toEqual(saved)
    })

    it('is not brought back when another device reset it', async () => {
      const { client, change } = setup(ORIGINAL)
      savedOnAnotherDevice(null)

      change({ bar: 'top_bar', ids: TOP_LIST })

      const saved = { version: 1, top_bar: TOP_LIST }
      await savesSent(1)
      expect(savedRequests(apiRequest)).toEqual([{ method: 'PUT', document: saved }])
      await waitFor(() => expect(client.isMutating()).toBe(0))
      expect(cachedShortcuts(client)).toEqual(saved)
    })
  })

  it.each([
    {
      why: 'the account now holds a document of another version',
      arrange: () => savedOnAnotherDevice({ version: 2, bottom_bar: ['atlas', 'browse', 'radio'] }),
    },
    { why: "the session has become another account's", arrange: () => sessionBecomes(8) },
    {
      why: 'the account cannot be read',
      arrange: () => apiRequest.mockRejectedValueOnce(new Error('offline')),
    },
  ])('saves nothing and puts the bar back when $why', async ({ arrange }) => {
    const { client, write } = setup(ORIGINAL)
    arrange()

    write(FIRST)

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(savedRequests(apiRequest)).toEqual([])
    expect(cachedShortcuts(client)).toEqual(ORIGINAL)
  })

  it('writes nothing into the profile of another account when a save outlives its session', async () => {
    const save = heldSave()
    holdSaves(save)
    const { client, write } = setup(ORIGINAL)
    write(FIRST)
    await waitFor(() => expect(cachedShortcuts(client)).toEqual(FIRST))
    await savesSent(1)

    const nextAccount = { success: true, user: { id: 8, preferences: { nav_shortcuts: null } } }
    act(() => client.setQueryData(queryKeys.auth.profile, nextAccount))
    await act(async () => save.fail())

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(client.getQueryData(queryKeys.auth.profile)).toEqual(nextAccount)
  })

  // Dropping a profile read is for this account's entry only. After a
  // sign-out the entry is the next session's, and its first read, dropped,
  // would leave that session with no answer about who is signed in.
  it('leaves the next session\'s first profile read alone when a save outlives its session', async () => {
    const save = heldSave()
    holdSaves(save)
    const { client, write } = setup(ORIGINAL)
    write(FIRST)
    await savesSent(1)

    act(() => client.clear())
    const nextAccount = { success: true, user: { id: 8, preferences: { nav_shortcuts: null } } }
    let answer!: (profile: unknown) => void
    const read = client.fetchQuery({
      queryKey: queryKeys.auth.profile,
      queryFn: () =>
        new Promise(resolve => {
          answer = resolve
        }),
    })
    // The sign-out emptied the mutation cache, so there is no pending count
    // to wait on: a task is long enough for the save to settle.
    await act(async () => save.succeed(FIRST))
    await act(() => new Promise(done => setTimeout(done, 0)))
    answer(nextAccount)

    await expect(read).resolves.toEqual(nextAccount)
    expect(client.getQueryData(queryKeys.auth.profile)).toEqual(nextAccount)
  })

  // The tab can come to show another account with no sign-out here to clear
  // the queue: a sign-in in another tab, then a profile refetch in this one.
  it('does not send a save that waited in line once the tab and the session are another account\'s', async () => {
    const { client, first } = await twoWritesInFlight()
    await savesSent(1)
    const nextAccount = { success: true, user: { id: 8, preferences: { nav_shortcuts: null } } }
    act(() => client.setQueryData(queryKeys.auth.profile, nextAccount))
    sessionBecomes(8)
    savedOnAnotherDevice(null)

    await act(async () => first.succeed(FIRST))

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(savedRequests(apiRequest)).toHaveLength(1)
    expect(client.getQueryData(queryKeys.auth.profile)).toEqual(nextAccount)
  })

  // A sign-out clears the caches with the second write still queued behind
  // the first, and a queued write that is cleared never settles.
  it.each([
    { accountId: 7, who: 'the same account, signed in again' },
    { accountId: 8, who: 'another account' },
  ])('goes back to what the account stores when a write fails after a sign-out left one queued: $who', async ({ accountId }) => {
    const { client, change, first, second } = await twoWritesInFlight()
    await savesSent(1)
    const nowStored: NavShortcutsDocument = { version: 1, top_bar: ['home', 'atlas'] }

    act(() => client.clear())
    act(() =>
      client.setQueryData(queryKeys.auth.profile, {
        success: true,
        user: { id: accountId, preferences: { nav_shortcuts: nowStored } },
      })
    )
    sessionBecomes(accountId)
    savedOnAnotherDevice(nowStored)
    // The save of the session that ended answers late.
    await act(async () => first.succeed(FIRST))
    expect(cachedShortcuts(client)).toEqual(nowStored)

    // The queued write was never sent, so the next save is the new write's.
    change({ bar: 'top_bar', ids: ['home'] })
    await savesSent(2)
    await act(async () => second.fail())

    await waitFor(() => expect(client.isMutating()).toBe(0))
    expect(cachedShortcuts(client)).toEqual(nowStored)
  })
})
