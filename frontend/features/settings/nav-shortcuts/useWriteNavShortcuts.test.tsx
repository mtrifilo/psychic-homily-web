import type { ReactNode } from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClientProvider, useQuery } from '@tanstack/react-query'
import type { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/lib/queryClient'
import type { NavShortcutsDocument } from '@/components/layout/nav/navShortcuts'
import { useWriteNavShortcuts } from './useWriteNavShortcuts'
import type { NavShortcutsBarChange } from './useWriteNavShortcuts'
import {
  answerAsServer, cachedShortcuts, clientStoring, savedOnAnotherDevice, savedRequests, sessionBecomes,
  withClient,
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

  // Every page shows the profile, so in the app its query has an observer and
  // asks the server when told to. The tab in these tests has one too.
  describe('profile reads a save gets in the way of', () => {
    /** A profile as the server answers it: the bar it holds, and a name to tell one answer from another. */
    const profileHolding = (document: NavShortcutsDocument | null, name: string) => ({
      success: true,
      user: { id: 7, first_name: name, preferences: { nav_shortcuts: document } },
    })

    const cachedName = (client: QueryClient) =>
      (client.getQueryData(queryKeys.auth.profile) as { user?: { first_name?: string } })?.user
        ?.first_name

    /** An answer the test gives by hand. */
    function heldAnswer() {
      let give!: (profile: unknown) => void
      const promise = new Promise(resolve => {
        give = resolve
      })
      return { promise, give }
    }

    /** The hook on a page that shows the profile. The page's reads are answered by `answers`, oldest first. */
    function setupOnAPage(...answers: Array<() => Promise<unknown>>) {
      const readProfile = vi.fn(() => {
        const answer = answers.shift()
        return answer ? answer() : Promise.reject(new Error('a profile read the test did not expect'))
      })
      const client = clientStoring(ORIGINAL)
      const { result } = renderHook(
        () => {
          useQuery({ queryKey: queryKeys.auth.profile, queryFn: readProfile, staleTime: Infinity })
          return useWriteNavShortcuts()
        },
        { wrapper: withClient(client) }
      )
      const write = (document: NavShortcutsDocument) =>
        act(() => result.current.mutate({ bar: 'bottom_bar', ids: document.bottom_bar ?? null }))
      /** Ask for the profile, as a page mounting, the session poll or a profile edit does. */
      const askForProfile = () => {
        void client.refetchQueries({ queryKey: queryKeys.auth.profile })
      }
      return { client, write, askForProfile, readProfile }
    }

    // The server answers a read that is out during a save from before the
    // save, and the answer can arrive after the save has settled.
    it('makes a read again that is out when the save settles, so its old answer cannot put the bar back', async () => {
      const save = heldSave()
      holdSaves(save)
      const fromBeforeTheSave = heldAnswer()
      const { client, write, askForProfile, readProfile } = setupOnAPage(
        () => fromBeforeTheSave.promise,
        async () => profileHolding(FIRST, 'after the save')
      )

      write(FIRST)
      await savesSent(1)
      askForProfile()
      await waitFor(() => expect(readProfile).toHaveBeenCalledTimes(1))
      await act(async () => save.succeed(FIRST))
      await waitFor(() => expect(client.isMutating()).toBe(0))
      await act(async () => fromBeforeTheSave.give(profileHolding(ORIGINAL, 'before the save')))

      await waitFor(() => expect(cachedName(client)).toBe('after the save'))
      expect(cachedShortcuts(client)).toEqual(FIRST)
    })

    // A read out when a change begins would paint the bar as stored over the
    // change, so the change drops it. Whoever asked for it still needs the
    // answer: a profile edit waits on that read to show the new name.
    it('makes a read again that the change dropped when it began', async () => {
      const save = heldSave()
      holdSaves(save)
      const dropped = heldAnswer()
      const { client, write, askForProfile, readProfile } = setupOnAPage(
        () => dropped.promise,
        async () => profileHolding(FIRST, 'after the save')
      )

      askForProfile()
      await waitFor(() => expect(readProfile).toHaveBeenCalledTimes(1))
      write(FIRST)
      await savesSent(1)
      // Not while the save is out: that answer would be from before it.
      expect(readProfile).toHaveBeenCalledTimes(1)
      await act(async () => save.succeed(FIRST))

      await waitFor(() => expect(cachedName(client)).toBe('after the save'))
      expect(cachedShortcuts(client)).toEqual(FIRST)
    })

    // lib/queryClient.ts answers a save refused for a dead session by asking
    // who is signed in, before the save's own handlers run. The tab here is
    // given the same reply. A network answer never arrives sooner than the
    // next task, so the question is still out when the save settles.
    it('still learns the session has ended from a save that was refused for it', async () => {
      const save = heldSave()
      holdSaves(save)
      const refused = () =>
        new Promise((_resolve, reject) => setTimeout(() => reject(new Error('401')), 0))
      const { client, write } = setupOnAPage(refused, refused)
      client.getMutationCache().config.onError = () => {
        void client.invalidateQueries({ queryKey: queryKeys.auth.profile })
      }

      write(FIRST)
      await savesSent(1)
      await act(async () => save.fail())

      await waitFor(() =>
        expect(client.getQueryState(queryKeys.auth.profile)?.status).toBe('error')
      )
    })

    // An earlier save settling must not make the profile look due for a read
    // while a later one is still out: a page mounting then would start one.
    it('are not invited by an earlier save while a later one is out', async () => {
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

  // A save replaces the whole document, and the bar not being changed is the
  // one the person sets on their other device.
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

  // A save that outlives its session leaves the next session's profile reads
  // alone. Dropped, the first read after a sign-out would leave that session
  // with no answer about who is signed in.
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

  // The same when the tab already shows the next account: a read of its
  // profile that is out keeps its answer.
  it('leaves a read of another account\'s profile alone when a save outlives its session', async () => {
    const save = heldSave()
    holdSaves(save)
    const { client, write } = setup(ORIGINAL)
    write(FIRST)
    await savesSent(1)

    const nextAccount = { success: true, user: { id: 8, preferences: { nav_shortcuts: null } } }
    const itsLatest = { success: true, user: { id: 8, preferences: { nav_shortcuts: SECOND } } }
    act(() => client.setQueryData(queryKeys.auth.profile, nextAccount))
    let answer!: (profile: unknown) => void
    const read = client.fetchQuery({
      queryKey: queryKeys.auth.profile,
      queryFn: () =>
        new Promise(resolve => {
          answer = resolve
        }),
      staleTime: 0,
    })
    await act(async () => save.succeed(FIRST))
    await waitFor(() => expect(client.isMutating()).toBe(0))
    answer(itsLatest)

    await expect(read).resolves.toEqual(itsLatest)
    expect(client.getQueryData(queryKeys.auth.profile)).toEqual(itsLatest)
  })

  // Writing an entry, even with what it already holds, marks it freshly read
  // and clears its error. The next account's entry may be saying that its
  // own read failed.
  it('does not write to another account\'s profile entry when a save outlives its session', async () => {
    const save = heldSave()
    holdSaves(save)
    const { client, write } = setup(ORIGINAL)
    write(FIRST)
    await savesSent(1)

    const nextAccount = { success: true, user: { id: 8, preferences: { nav_shortcuts: null } } }
    act(() => client.setQueryData(queryKeys.auth.profile, nextAccount))
    await client
      .fetchQuery({
        queryKey: queryKeys.auth.profile,
        queryFn: () => Promise.reject(new Error('401')),
        staleTime: 0,
      })
      .catch(() => undefined)
    expect(client.getQueryState(queryKeys.auth.profile)?.status).toBe('error')

    await act(async () => save.succeed(FIRST))
    await waitFor(() => expect(client.isMutating()).toBe(0))

    expect(client.getQueryState(queryKeys.auth.profile)?.status).toBe('error')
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
