import { Activity, useState } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { onlineManager, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { API_ENDPOINTS } from '@/lib/api'
import { clientWithAppDefaults, deferred } from '@/test/inflightOrdering'
import { DeleteAccountDialog } from './delete-account-dialog'

// The dialog with its real query and mutation hooks over a mocked API, on the
// app's own query defaults: the summary must stay fresh in spite of the app's
// long staleTime, which a client with test defaults would not show.

const mockRouterPush = vi.fn()
const mockRouter = { push: mockRouterPush }
vi.mock('next/navigation', () => ({ useRouter: () => mockRouter }))

const forgetSession = vi.fn()
const mockAuth = { user: { id: '7' }, forgetSession }
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => mockAuth,
}))

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  }
})

const REDIRECT_MS = 3000

type Reply = () => Promise<unknown>

let summaryReply: Reply
let deleteReply: Reply

function summaryWith(showsCount: number) {
  return {
    success: true,
    message: '',
    account_id: 7,
    shows_count: showsCount,
    saved_shows_count: 0,
    saved_releases_count: 0,
    passkeys_count: 0,
    comments_count: 0,
    has_edits: false,
    has_password: true,
    recent_sign_in: false,
  }
}

const DELETED = {
  success: true,
  message: '',
  deletion_date: '2026-04-06T12:00:00Z',
}

function requestsTo(endpoint: string) {
  return mockApiRequest.mock.calls.filter(([url]) => url === endpoint).length
}
const summaryRequests = () => requestsTo(API_ENDPOINTS.AUTH.DELETION_SUMMARY)
const deleteRequests = () => requestsTo(API_ENDPOINTS.AUTH.DELETE_ACCOUNT)

function advance(ms: number) {
  return act(() => vi.advanceTimersByTimeAsync(ms))
}

function Page() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <button onClick={() => setOpen(true)}>Open dialog</button>
      <DeleteAccountDialog open={open} onOpenChange={setOpen} />
    </>
  )
}

function renderPage() {
  const queryClient = clientWithAppDefaults()
  // One element for every render, so hiding and showing re-renders nothing by
  // itself, as with a page the router keeps mounted.
  const page = <Page />
  const tree = (mode: 'visible' | 'hidden') => (
    <QueryClientProvider client={queryClient}>
      <Activity mode={mode}>{page}</Activity>
    </QueryClientProvider>
  )
  const view = render(tree('visible'))

  const click = async (name: string | RegExp) => {
    fireEvent.click(screen.getByRole('button', { name }))
    await advance(0)
  }
  return {
    click,
    unmount: view.unmount,
    hide: () => view.rerender(tree('hidden')),
    show: () => view.rerender(tree('visible')),
    open: () => click('Open dialog'),
    async fillConfirmStep() {
      await click(/Continue/)
      fireEvent.change(screen.getByLabelText('Password'), {
        target: { value: 'pw' },
      })
      fireEvent.click(screen.getByRole('checkbox'))
    },
  }
}

const successTitle = () => screen.queryByText('Account Scheduled for Deletion')

beforeEach(() => {
  vi.useFakeTimers()
  mockRouterPush.mockReset()
  forgetSession.mockReset()
  mockApiRequest.mockReset()
  summaryReply = () => Promise.resolve(summaryWith(5))
  deleteReply = () => Promise.resolve(DELETED)
  mockApiRequest.mockImplementation((url: string) => {
    if (url === API_ENDPOINTS.AUTH.DELETION_SUMMARY) return summaryReply()
    if (url === API_ENDPOINTS.AUTH.DELETE_ACCOUNT) return deleteReply()
    return Promise.reject(new Error(`unexpected request: ${url}`))
  })
})

afterEach(() => {
  vi.useRealTimers()
})

describe('DeleteAccountDialog deletion summary', () => {
  it('asks the server when the dialog opens, and not before', async () => {
    const { open } = renderPage()
    await advance(0)
    expect(summaryRequests()).toBe(0)

    await open()

    expect(summaryRequests()).toBe(1)
    expect(screen.getByText('5')).toBeInTheDocument()
  })

  it('asks again on every reopen, however recent the last answer is', async () => {
    const { open, click } = renderPage()
    await open()
    await click('Cancel')
    summaryReply = () => Promise.resolve(summaryWith(9))

    await open()

    expect(summaryRequests()).toBe(2)
    expect(screen.getByText('9')).toBeInTheDocument()
    expect(screen.queryByText('5')).not.toBeInTheDocument()
  })

  it('joins a refresh still in flight when reopened', async () => {
    const { open, click } = renderPage()
    await open()
    await click('Cancel')
    const refresh = deferred<unknown>()
    summaryReply = () => refresh.promise
    await open()
    await click('Cancel')

    await open()
    expect(summaryRequests()).toBe(2)
    refresh.resolve(summaryWith(9))
    await advance(0)

    expect(screen.getByText('9')).toBeInTheDocument()
  })

  it('does not ask again when the network reconnects', async () => {
    const { open } = renderPage()
    await open()

    act(() => {
      onlineManager.setOnline(false)
      onlineManager.setOnline(true)
    })
    await advance(0)

    expect(summaryRequests()).toBe(1)
  })

  it('asks again on the way back from the confirm step', async () => {
    const { open, click } = renderPage()
    await open()
    await click(/Continue/)
    expect(summaryRequests()).toBe(1)

    await click(/Back/)

    expect(summaryRequests()).toBe(2)
  })

  it('blocks Continue when the summary fails, and asks again on reopen', async () => {
    summaryReply = () => Promise.reject(new Error('down'))
    const { open, click } = renderPage()
    await open()

    expect(
      screen.getByText('Failed to load account data. Please try again.')
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Continue/ })).toBeDisabled()

    await click('Cancel')
    summaryReply = () => Promise.resolve(summaryWith(5))
    await open()

    expect(screen.getByText('5')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Continue/ })).toBeEnabled()
  })

  it('blocks Continue when a reopen cannot refresh an earlier summary', async () => {
    const { open, click } = renderPage()
    await open()
    await click('Cancel')
    summaryReply = () => Promise.reject(new Error('down'))

    await open()

    expect(
      screen.getByText('Failed to load account data. Please try again.')
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Continue/ })).toBeDisabled()
  })
})

describe('DeleteAccountDialog after the account is deleted', () => {
  async function renderDeleted() {
    const page = renderPage()
    await page.open()
    await page.fillConfirmStep()
    await page.click('Delete My Account')
    expect(successTitle()).toBeInTheDocument()
    return page
  }

  it('closes and goes home once, 3 seconds later, asking for no new summary', async () => {
    await renderDeleted()

    await advance(REDIRECT_MS - 100)
    expect(mockRouterPush).not.toHaveBeenCalled()
    expect(successTitle()).toBeInTheDocument()

    await advance(100)
    expect(mockRouterPush).toHaveBeenCalledExactlyOnceWith('/')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    await advance(REDIRECT_MS * 2)
    expect(mockRouterPush).toHaveBeenCalledTimes(1)
    expect(summaryRequests()).toBe(1)
  })

  it('goes home once when the person closes the dialog', async () => {
    const { click } = await renderDeleted()

    await click('Close')
    await advance(REDIRECT_MS * 2)

    expect(mockRouterPush).toHaveBeenCalledExactlyOnceWith('/')
  })

  // Settings turns a signed-out viewer away, so forgetting the session any
  // earlier would take the outcome off the screen or beat the way home.
  it.each(['hide', 'unmount'] as const)(
    'forgets the session when the page is left (%s), not before',
    async leave => {
      const page = await renderDeleted()
      await page.click('Go to Home')
      expect(mockRouterPush).toHaveBeenCalledOnce()
      expect(forgetSession).not.toHaveBeenCalled()

      page[leave]()
      expect(forgetSession).toHaveBeenCalledOnce()
    }
  )

  it('goes home once when the person does not wait for the redirect', async () => {
    const { click } = await renderDeleted()

    await click('Go to Home')
    await advance(REDIRECT_MS * 2)

    expect(mockRouterPush).toHaveBeenCalledExactlyOnceWith('/')
  })

  it('does not redirect after unmounting', async () => {
    const { unmount } = await renderDeleted()

    unmount()
    await advance(REDIRECT_MS * 2)

    expect(mockRouterPush).not.toHaveBeenCalled()
  })

  it('holds the redirect while the page is hidden and restarts it when shown', async () => {
    const { hide, show } = await renderDeleted()
    await advance(1000)

    hide()
    await advance(REDIRECT_MS * 2)
    expect(mockRouterPush).not.toHaveBeenCalled()

    show()
    await advance(REDIRECT_MS - 100)
    expect(successTitle()).toBeInTheDocument()
    expect(mockRouterPush).not.toHaveBeenCalled()
    await advance(100)
    expect(mockRouterPush).toHaveBeenCalledExactlyOnceWith('/')
  })
})

describe('DeleteAccountDialog while the delete is in flight', () => {
  async function renderDeleting() {
    const reply = deferred<unknown>()
    deleteReply = () => reply.promise
    const page = renderPage()
    await page.open()
    await page.fillConfirmStep()
    return {
      ...page,
      async settle() {
        reply.resolve(DELETED)
        await advance(0)
      },
    }
  }

  it('sends one request and redirects once on a double click', async () => {
    const { click, settle } = await renderDeleting()

    await click('Delete My Account')
    await click(/Deleting/)
    await settle()
    await advance(REDIRECT_MS * 2)

    expect(deleteRequests()).toBe(1)
    expect(mockRouterPush).toHaveBeenCalledExactlyOnceWith('/')
  })

  it('does not redirect when the page unmounted before the answer', async () => {
    const { click, unmount, settle } = await renderDeleting()
    await click('Delete My Account')

    unmount()
    expect(forgetSession).not.toHaveBeenCalled()
    await settle()
    await advance(REDIRECT_MS * 2)

    expect(mockRouterPush).not.toHaveBeenCalled()
    expect(forgetSession).toHaveBeenCalledOnce()
  })

  it('shows the outcome and redirects on return when the answer came while hidden', async () => {
    const { click, hide, show, settle } = await renderDeleting()
    await click('Delete My Account')

    hide()
    await settle()
    await advance(REDIRECT_MS * 2)
    expect(mockRouterPush).not.toHaveBeenCalled()

    show()
    await advance(0)
    expect(successTitle()).toBeInTheDocument()
    await advance(REDIRECT_MS)
    expect(mockRouterPush).toHaveBeenCalledExactlyOnceWith('/')
  })

  it('still goes home when the dialog was closed before the answer', async () => {
    const { click, settle } = await renderDeleting()
    await click('Delete My Account')
    await click('Close')

    await settle()
    await advance(REDIRECT_MS)

    expect(mockRouterPush).toHaveBeenCalledExactlyOnceWith('/')
  })
})
