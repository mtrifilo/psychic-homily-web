import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createWrapper } from '@/test/utils'
import type { NotificationLogEntry } from '@/features/notifications'

const mockApiRequest = vi.fn()

vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))
vi.mock('@/lib/context/AuthContext', async () => {
  const { deriveMockAuthSignals } = await import('@/test/authFixture')
  return {
    useAuthContext: () =>
      deriveMockAuthSignals({ authStatus: 'authenticated', user: { id: 1 } }),
  }
})
vi.mock('next/navigation', async importOriginal => ({
  ...(await importOriginal<object>()),
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  usePathname: () => '/notifications',
}))

import NotificationInboxPage from './page'

/** The server's inbox, newest first; the row's id is also its commenter. */
let inbox: NotificationLogEntry[]
let failOffsets: Set<number>

function row(id: number, read: boolean): NotificationLogEntry {
  return {
    id,
    entity_type: 'comment_reply',
    entity_id: id,
    channel: 'in_app',
    sent_at: new Date(Date.UTC(2026, 0, 1) + id * 1000).toISOString(),
    read_at: read ? '2026-06-01T00:00:00Z' : null,
    commenter_name: `reader-${id}`,
    comment_excerpt: 'reply',
    comment_url: `/shows/x#comment-${id}`,
    comment_entity_type: 'show',
    comment_entity_id: 1,
    comment_entity_name: 'A Show',
  }
}

/** `count` rows, ids count..1, unread where `unread` says so. */
function fillInbox(count: number, unread: (id: number) => boolean = () => false) {
  inbox = Array.from({ length: count }, (_, i) => row(count - i, !unread(count - i)))
}

function serve(url: string, init?: { body?: string }) {
  if (url.includes('mark-read')) {
    const { ids } = JSON.parse(init!.body!) as { ids: number[] }
    inbox = inbox.map(entry =>
      ids.includes(entry.id) ? { ...entry, read_at: '2026-06-01T00:00:00Z' } : entry
    )
    return Promise.resolve({ updated_count: ids.length, unread_count: 0 })
  }
  const params = new URL(url, 'http://x').searchParams
  const limit = Number(params.get('limit'))
  const offset = Number(params.get('offset'))
  if (failOffsets.has(offset)) return Promise.reject(new Error('boom'))
  return Promise.resolve({
    notifications: inbox.slice(offset, offset + limit),
    unread_count: inbox.filter(entry => entry.read_at == null).length,
    has_more: inbox.length > offset + limit,
  })
}

const listedRow = (id: number) => screen.queryByText(`reader-${id}`)?.closest('li') ?? null
const loadMoreButton = () => screen.queryByRole('button', { name: 'Load more' })

async function openInbox() {
  render(<NotificationInboxPage />, { wrapper: createWrapper() })
  await waitFor(() => expect(listedRow(inbox[0].id)).toBeInTheDocument())
}

describe('/notifications [Load more]', () => {
  beforeEach(() => {
    failOffsets = new Set()
    mockApiRequest.mockReset()
    mockApiRequest.mockImplementation(serve)
  })

  it('shows no control when everything fits', async () => {
    fillInbox(50)
    await openInbox()
    expect(loadMoreButton()).not.toBeInTheDocument()
  })

  it('adds the next 50, moves focus to the first new row, and goes away at the end', async () => {
    fillInbox(60)
    await openInbox()
    expect(listedRow(10)).toBeNull()

    await userEvent.click(loadMoreButton()!)

    await waitFor(() => expect(listedRow(10)).toBeInTheDocument())
    expect(listedRow(1)).toBeInTheDocument()
    expect(loadMoreButton()).not.toBeInTheDocument()
    expect(listedRow(10)).toContainElement(document.activeElement as HTMLElement)
  })

  it('moves focus to the first Earlier row when the load brings that group', async () => {
    fillInbox(60, id => id > 10)
    await openInbox()
    await userEvent.click(loadMoreButton()!)
    await waitFor(() => expect(listedRow(10)).toBeInTheDocument())
    expect(listedRow(10)).toContainElement(document.activeElement as HTMLElement)
  })

  it('reads [Loading…] while it works and keeps focus', async () => {
    fillInbox(60)
    await openInbox()
    let answer: () => void = () => {}
    mockApiRequest.mockImplementation(
      (url: string) => new Promise(resolve => (answer = () => resolve(serve(url))))
    )

    await userEvent.click(loadMoreButton()!)

    const loading = await screen.findByRole('button', { name: 'Loading…' })
    expect(loading).toHaveAttribute('aria-disabled', 'true')
    expect(loading).toHaveFocus()
    await act(async () => answer())
  })

  it('shows a row once when a new arrival pushed it onto the next page', async () => {
    fillInbox(60)
    await openInbox()
    inbox = [row(61, false), ...inbox]

    await userEvent.click(loadMoreButton()!)

    await waitFor(() => expect(listedRow(1)).toBeInTheDocument())
    expect(screen.getAllByText('reader-11')).toHaveLength(1)
    expect(screen.getByText('1 unread')).toBeInTheDocument()
  })

  it('keeps the loaded rows and says so when the next page fails, then retries', async () => {
    fillInbox(60)
    await openInbox()
    failOffsets.add(50)

    await userEvent.click(loadMoreButton()!)

    expect(await screen.findByText("Couldn't load more. Try again.")).toBeInTheDocument()
    expect(listedRow(60)).toBeInTheDocument()

    failOffsets.clear()
    await userEvent.click(loadMoreButton()!)
    await waitFor(() => expect(listedRow(1)).toBeInTheDocument())
    expect(screen.queryByText("Couldn't load more. Try again.")).not.toBeInTheDocument()
  })

  it('puts an older unread row in the unread group and, once marked read, back in Earlier', async () => {
    fillInbox(60, id => id === 5)
    await openInbox()
    expect(screen.getByText('1 unread')).toBeInTheDocument()

    await userEvent.click(loadMoreButton()!)
    await waitFor(() => expect(listedRow(5)).toBeInTheDocument())
    // The row at the top is new too, but the reader goes on where they were.
    expect(listedRow(10)).toContainElement(document.activeElement as HTMLElement)

    await userEvent.click(within(listedRow(5)!).getByRole('button', { name: '[mark read]' }))

    await waitFor(() => expect(screen.queryByText('1 unread')).not.toBeInTheDocument())
    expect(listedRow(5)).toBeInTheDocument()
    expect(listedRow(1)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '[mark read]' })).not.toBeInTheDocument()
  })

  /** Holds back log reads that `hold` picks, until `release()`. */
  function holdReads(hold: (offset: number) => boolean) {
    const waiting: Array<() => void> = []
    let open = false
    mockApiRequest.mockImplementation((url: string, init?: { body?: string }) => {
      const offset = Number(new URL(url, 'http://x').searchParams.get('offset'))
      if (open || url.includes('mark-read') || !hold(offset)) return serve(url, init)
      return new Promise((resolve, reject) =>
        waiting.push(() => serve(url, init).then(resolve, reject))
      )
    })
    return {
      waiting,
      release: () =>
        act(async () => {
          open = true
          waiting.forEach(answer => answer())
        }),
    }
  }

  it('still brings the rows when a mark-read drops the load', async () => {
    fillInbox(60, id => id === 55)
    await openInbox()
    const reads = holdReads(offset => offset === 50)
    await userEvent.click(loadMoreButton()!)
    await waitFor(() => expect(reads.waiting).toHaveLength(1))

    await userEvent.click(within(listedRow(55)!).getByRole('button', { name: '[mark read]' }))
    await waitFor(() => expect(screen.queryByText('1 unread')).not.toBeInTheDocument())
    await reads.release()

    await waitFor(() => expect(listedRow(1)).toBeInTheDocument())
  })

  it('still brings the rows when a mark-read drops the retry of a failed load', async () => {
    fillInbox(60, id => id === 55)
    await openInbox()
    failOffsets.add(50)
    await userEvent.click(loadMoreButton()!)
    await screen.findByText("Couldn't load more. Try again.")
    failOffsets.clear()
    const reads = holdReads(offset => offset === 50)
    await userEvent.click(loadMoreButton()!)
    await waitFor(() => expect(reads.waiting).toHaveLength(1))

    await userEvent.click(within(listedRow(55)!).getByRole('button', { name: '[mark read]' }))
    await waitFor(() => expect(screen.queryByText('1 unread')).not.toBeInTheDocument())
    await reads.release()

    await waitFor(() => expect(listedRow(1)).toBeInTheDocument())
  })

  it('lets the read after a mark-read finish before it loads', async () => {
    fillInbox(60, id => id === 55)
    await openInbox()
    const reads = holdReads(offset => offset === 0)
    await userEvent.click(within(listedRow(55)!).getByRole('button', { name: '[mark read]' }))
    await waitFor(() => expect(reads.waiting).toHaveLength(1))

    await userEvent.click(loadMoreButton()!)
    const loadingButton = () => screen.getByRole('button', { name: 'Loading…' })
    expect(loadingButton()).toBeInTheDocument()
    // The row it marks joins the Earlier group above the control meanwhile.
    loadingButton().focus()
    await reads.release()

    await waitFor(() => expect(listedRow(1)).toBeInTheDocument())
    expect(screen.queryByRole('button', { name: '[mark read]' })).not.toBeInTheDocument()
    expect(listedRow(10)).toContainElement(document.activeElement as HTMLElement)
  })
})
