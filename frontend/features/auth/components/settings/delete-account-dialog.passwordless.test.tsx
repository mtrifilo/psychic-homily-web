import { useState } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { QueryClientProvider } from '@tanstack/react-query'
import * as Sentry from '@sentry/nextjs'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { API_ENDPOINTS } from '@/lib/api'
import {
  ApiError,
  AuthError,
  AuthErrorCode,
  REAUTH_REQUIRED_MESSAGE,
} from '@/lib/errors'
import { clientWithAppDefaults, deferred } from '@/test/inflightOrdering'
import { DeleteAccountDialog } from './delete-account-dialog'
import { takeDeleteAccountReturn } from './delete-account-return'

// An account with no password, through the real query and mutation hooks: which
// confirm step the server's answers lead to, and what every refusal leaves the
// person able to do.

vi.mock('next/navigation', () => ({ useRouter: () => ({ push: vi.fn() }) }))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: { id: '7' }, forgetSession: () => {} }),
}))

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  }
})

type Reply = () => Promise<unknown>
let summaryReply: Reply
let deleteReply: Reply

function summary(overrides: Record<string, unknown> = {}) {
  return {
    success: true,
    message: '',
    account_id: 7,
    email: 'me@example.com',
    shows_count: 0,
    saved_shows_count: 0,
    saved_releases_count: 0,
    passkeys_count: 1,
    comments_count: 0,
    has_edits: false,
    has_password: false,
    recent_sign_in: true,
    ...overrides,
  }
}
const RECENT = () => Promise.resolve(summary())
const STALE = () => Promise.resolve(summary({ recent_sign_in: false }))

const callsTo = (endpoint: string) =>
  mockApiRequest.mock.calls.filter(([url]) => url === endpoint)
const summaryRequests = () =>
  callsTo(API_ENDPOINTS.AUTH.DELETION_SUMMARY).length
const deleteCalls = () => callsTo(API_ENDPOINTS.AUTH.DELETE_ACCOUNT)

const onClosed = vi.fn()

function Page({ returningAccount }: { returningAccount: number | null }) {
  const [open, setOpen] = useState(true)
  return (
    <DeleteAccountDialog
      open={open}
      returningAccount={open ? returningAccount : null}
      onOpenChange={next => {
        setOpen(next)
        if (!next) onClosed()
      }}
    />
  )
}

function renderPage({ returningAccount = null as number | null } = {}) {
  return render(
    <QueryClientProvider client={clientWithAppDefaults()}>
      <Page returningAccount={returningAccount} />
    </QueryClientProvider>
  )
}

const press = async (name: string) =>
  fireEvent.click(await screen.findByRole('button', { name }))
const tick = () => screen.findByRole('checkbox')
const deleteButton = () =>
  screen.getByRole('button', { name: 'Delete My Account' })

async function openForm() {
  renderPage()
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()
  )
  await press('Continue')
  await tick()
}

async function confirmAndDelete() {
  fireEvent.click(await tick())
  fireEvent.click(deleteButton())
}

function expectSignInAgainStep() {
  expect(screen.getByRole('alert')).toHaveTextContent(
    "For security, sign in again before making this change.We'll bring you back here to finish. Nothing is deleted until you confirm."
  )
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Delete My Account' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Back' })).toBeEnabled()
}

const LOST_REPLY =
  'The connection dropped before we heard back. Your account may already be closed. Reload the page to check.'
const sessionGone = () =>
  Promise.reject(
    new AuthError('Invalid token', AuthErrorCode.TOKEN_INVALID, { status: 401 })
  )

let testDone: AbortController
afterEach(() => testDone.abort())

beforeEach(() => {
  testDone = new AbortController()
  vi.clearAllMocks()
  summaryReply = RECENT
  deleteReply = () =>
    Promise.resolve({ success: true, deletion_date: '2026-04-06T12:00:00Z' })
  mockApiRequest.mockImplementation((url: string) => {
    if (url === API_ENDPOINTS.AUTH.DELETION_SUMMARY) return summaryReply()
    if (url === API_ENDPOINTS.AUTH.DELETE_ACCOUNT) return deleteReply()
    return Promise.reject(new Error(`unexpected request: ${url}`))
  })
})

describe('DeleteAccountDialog, no password, signed in recently', () => {
  it('asks for the tick and no password, then deletes', async () => {
    await openForm()

    expect(
      screen.getByText(
        'Confirm that you want to delete the account for me@example.com.'
      )
    ).toBeInTheDocument()
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument()
    expect(screen.queryByText("You're signed in again.")).not.toBeInTheDocument()
    expect(screen.queryByText(/coming soon/)).not.toBeInTheDocument()
    expect(deleteButton()).toBeDisabled()

    fireEvent.change(screen.getByLabelText('Why are you leaving? (optional)'), {
      target: { value: 'moving on' },
    })
    await confirmAndDelete()

    expect(
      await screen.findByText('Account Scheduled for Deletion')
    ).toBeInTheDocument()
    expect(deleteCalls()).toHaveLength(1)
    expect(JSON.parse(deleteCalls()[0][1].body)).toEqual({
      account_id: 7,
      reason: 'moving on',
    })
  })

  it('names no account that has no address', async () => {
    summaryReply = () => Promise.resolve(summary({ email: undefined }))
    await openForm()

    expect(
      screen.getByText('Confirm that you want to delete your account.')
    ).toBeInTheDocument()
  })

  it('sends an account that has no address to support on both steps', async () => {
    summaryReply = () => Promise.resolve(summary({ email: undefined }))
    renderPage()
    expect(
      await screen.findByText(/You can recover your account by contacting support during this period\./)
    ).toBeInTheDocument()
    await press('Continue')
    await confirmAndDelete()

    expect(
      await screen.findByText(
        'If you change your mind, contact support to recover your account before the deletion date.'
      )
    ).toBeInTheDocument()
  })

  it('shows the outcome of a success that names no date', async () => {
    deleteReply = () => Promise.resolve({ success: true })
    await openForm()
    await confirmAndDelete()

    expect(await screen.findByText('30 days from now')).toBeInTheDocument()
  })
})

describe('DeleteAccountDialog, no password, signed in a while ago', () => {
  it('asks for another sign-in that comes back to this step', async () => {
    summaryReply = STALE
    renderPage()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()
    )
    await press('Continue')

    const link = await screen.findByRole('link', { name: 'Sign in again' })
    expectSignInAgainStep()
    const href = new URL(link.getAttribute('href')!, 'https://example.test')
    expect(href.pathname).toBe('/auth')
    expect(href.searchParams.get('reason')).toBe('REAUTH_REQUIRED')
    expect(href.searchParams.get('returnTo')).toBe(
      '/profile?tab=settings&reopen=delete-account'
    )
  })

  it('trusts the answer asked for at this step, not the first step\u2019s', async () => {
    renderPage()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()
    )
    const late = deferred<unknown>()
    summaryReply = () => late.promise
    await press('Continue')

    // The first step's answer said recent, and is not used.
    expect(await screen.findByLabelText('Loading')).toBeInTheDocument()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    expect(summaryRequests()).toBe(2)

    late.resolve(summary({ recent_sign_in: false }))
    await screen.findByRole('link', { name: 'Sign in again' })
    expectSignInAgainStep()
  })

  it('closes on the way to the sign-in page, and stays for a new tab', async () => {
    summaryReply = STALE
    renderPage({ returningAccount: 7 })
    const link = await screen.findByRole('link', { name: 'Sign in again' })
    // jsdom cannot navigate. On window, so it runs after React's handlers.
    window.addEventListener('click', event => event.preventDefault(), {
      signal: testDone.signal,
    })

    fireEvent.click(link, { metaKey: true })
    expect(onClosed).not.toHaveBeenCalled()
    expect(takeDeleteAccountReturn()).toBeNull()

    fireEvent.click(link)
    expect(onClosed).toHaveBeenCalledOnce()
    expect(takeDeleteAccountReturn()).toBe(7)
  })
})

describe('DeleteAccountDialog back from signing in again', () => {
  it('opens at the form with nothing ticked and sends nothing', async () => {
    renderPage({ returningAccount: 7 })

    expect(await tick()).not.toBeChecked()
    expect(screen.getByRole('status')).toHaveTextContent(
      "You're signed in again.You can delete your account now."
    )
    expect(deleteButton()).toBeDisabled()
    fireEvent.click(deleteButton())
    expect(deleteCalls()).toHaveLength(0)
  })

  it('does not say signed in again when the sign-in is old', async () => {
    summaryReply = STALE
    renderPage({ returningAccount: 7 })

    await screen.findByRole('link', { name: 'Sign in again' })
    expectSignInAgainStep()
    expect(screen.queryByText("You're signed in again.")).not.toBeInTheDocument()
  })

  it('asks an account that has a password for it', async () => {
    summaryReply = () => Promise.resolve(summary({ has_password: true }))
    renderPage({ returningAccount: 7 })

    expect(await screen.findByLabelText('Password')).toHaveValue('')
    expect(screen.queryByText("You're signed in again.")).not.toBeInTheDocument()
    fireEvent.click(await tick())
    expect(deleteButton()).toBeDisabled()
  })

  it('goes back to the first step', async () => {
    renderPage({ returningAccount: 7 })
    await tick()

    await press('Back')

    expect(screen.getByText('Delete Account')).toBeInTheDocument()
  })
})

describe('DeleteAccountDialog when the sign-in cannot be checked', () => {
  it('offers another try and a way back', async () => {
    summaryReply = () => Promise.reject(new ApiError('down', { status: 503 }))
    renderPage({ returningAccount: 7 })

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Failed to load account data. Please try again.'
    )
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Back' })).toBeEnabled()

    summaryReply = RECENT
    await press('Try again')
    expect(await tick()).not.toBeChecked()
  })

  it('asks for a sign-in when the session is gone', async () => {
    summaryReply = () =>
      Promise.reject(
        new AuthError('Invalid token', AuthErrorCode.TOKEN_INVALID, {
          status: 401,
        })
      )
    renderPage({ returningAccount: 7 })

    await screen.findByRole('link', { name: 'Sign in again' })
    expectSignInAgainStep()
  })
})

describe('DeleteAccountDialog when the delete is refused', () => {
  it.each([
    ['the sign-in got too old', AuthErrorCode.REAUTH_REQUIRED, 403],
    ['the session was revoked', AuthErrorCode.TOKEN_INVALID, 401],
  ])('asks for another sign-in when %s', async (_, code, status) => {
    deleteReply = () =>
      Promise.reject(new AuthError('refused', code, { status }))
    await openForm()
    await confirmAndDelete()

    await screen.findByRole('link', { name: 'Sign in again' })
    expectSignInAgainStep()
    expect(screen.getByRole('alert')).toHaveTextContent(REAUTH_REQUIRED_MESSAGE)
    expect(Sentry.captureException).not.toHaveBeenCalled()

    // Signed in again in another tab: the earlier tick is not kept.
    await press('Back')
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()
    )
    await press('Continue')
    expect(await tick()).not.toBeChecked()
  })

  const refusal = (message: string, error_code: string) => () =>
    Promise.resolve({ success: false, message, error_code })

  it.each<[string, Reply, string]>([
    [
      'an API token',
      () =>
        Promise.reject(
          new AuthError(
            'Sign in to do this.',
            'SESSION_CREDENTIAL_REQUIRED' as never,
            { status: 403 }
          )
        ),
      'Sign in to do this.',
    ],
    [
      'the wrong origin',
      () =>
        Promise.reject(
          new AuthError(
            'Delete your account from Settings',
            AuthErrorCode.UNAUTHORIZED,
            { status: 403 }
          )
        ),
      'Delete your account from Settings',
    ],
    [
      'a closed account',
      refusal(
        'Account unavailable. Please contact support.',
        'ACCOUNT_INACTIVE'
      ),
      'Account unavailable. Please contact support.',
    ],
    [
      'a throttle',
      () =>
        Promise.reject(
          new ApiError('Rate limit exceeded.', { status: 429, retryAfter: 42 })
        ),
      'Too many attempts. Try again in 42s.',
    ],
    [
      'a server failure',
      () =>
        Promise.reject(
          new ApiError('Service temporarily unavailable.', { status: 503 })
        ),
      'Service temporarily unavailable.',
    ],
    [
      'a lost reply',
      () => Promise.reject(new TypeError('Failed to fetch')),
      LOST_REPLY,
    ],
    [
      'a different account signed in',
      () =>
        Promise.reject(
          new AuthError('Nothing was deleted.', 'ACCOUNT_MISMATCH' as never, {
            status: 403,
          })
        ),
      'Nothing was deleted.',
    ],
  ])('shows %s and can be tried again', async (_, reply, line) => {
    deleteReply = reply
    await openForm()
    await confirmAndDelete()

    expect(await screen.findByRole('alert')).toHaveTextContent(line)
    expect(screen.getByRole('button', { name: 'Back' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Close' })).toBeEnabled()

    deleteReply = () => Promise.resolve({ success: true })
    fireEvent.click(deleteButton())
    expect(
      await screen.findByText('Account Scheduled for Deletion')
    ).toBeInTheDocument()
  })

  it('asks for the password of an account that gained one', async () => {
    deleteReply = refusal('Password is required', 'VALIDATION_FAILED')
    await openForm()
    summaryReply = () => Promise.resolve(summary({ has_password: true }))
    await confirmAndDelete()

    const password = await screen.findByLabelText('Password')
    expect(screen.getByRole('alert')).toHaveTextContent('Password is required')
    fireEvent.change(password, { target: { value: 'pw' } })
    deleteReply = refusal('Password is incorrect', 'INVALID_CREDENTIALS')
    fireEvent.click(deleteButton())
    await waitFor(() =>
      expect(screen.getByRole('alert')).toHaveTextContent(
        'Password is incorrect'
      )
    )
    expect(JSON.parse(deleteCalls()[1][1].body)).toEqual({
      account_id: 7,
      password: 'pw',
    })
  })
})

// A confirmation belongs to the account it was given for. Signing in again can
// be to another one, in this tab or in the next.
describe('DeleteAccountDialog when another account is signed in', () => {
  const OTHER = () =>
    Promise.resolve(
      summary({ account_id: 8, email: 'other@example.com', shows_count: 31 })
    )
  async function expectOthersFirstStep() {
    expect(await screen.findByText('31')).toBeInTheDocument()
    expect(screen.getByText('Delete Account')).toBeInTheDocument()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    expect(screen.queryByText("You're signed in again.")).not.toBeInTheDocument()
  }

  it('comes back to that account\u2019s own first step', async () => {
    summaryReply = OTHER
    renderPage({ returningAccount: 7 })

    await expectOthersFirstStep()
    await press('Continue')
    expect(await tick()).not.toBeChecked()
    expect(
      screen.getByText(
        'Confirm that you want to delete the account for other@example.com.'
      )
    ).toBeInTheDocument()
    expect(screen.queryByText("You're signed in again.")).not.toBeInTheDocument()
  })

  it('does not carry a tick over to it', async () => {
    // This refusal makes the dialog read the summary again.
    deleteReply = () =>
      Promise.resolve({
        success: false,
        message: 'Password is required',
        error_code: 'VALIDATION_FAILED',
      })
    await openForm()
    summaryReply = OTHER
    await confirmAndDelete()

    await expectOthersFirstStep()
    await press('Continue')
    expect(await tick()).not.toBeChecked()
    expect(deleteCalls()).toHaveLength(1)
  })
})

describe('DeleteAccountDialog after a lost reply', () => {
  // Through the real apiRequest, which decides what each of these throws.
  const answered = (body: string, status: number) => async () => {
    vi.stubGlobal('fetch', () => Promise.resolve(new Response(body, { status })))
    const { apiRequest } =
      await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
    return apiRequest(API_ENDPOINTS.AUTH.DELETE_ACCOUNT, { method: 'POST' })
  }
  afterEach(() => vi.unstubAllGlobals())

  it.each<[string, Reply]>([
    ['no answer', () => Promise.reject(new TypeError('Failed to fetch'))],
    ['a success cut short', answered('{"success":tr', 200)],
    ['a 502', answered('{"message":"Bad gateway"}', 502)],
    ['a 504', answered('{"message":"Gateway timeout"}', 504)],
  ])(
    'does not claim after %s that nothing was deleted',
    async (_, lostReply) => {
      deleteReply = lostReply
      await openForm()
      await confirmAndDelete()
      expect((await screen.findByRole('alert')).textContent).toBe(LOST_REPLY)

      deleteReply = sessionGone
      summaryReply = sessionGone
      fireEvent.click(deleteButton())
      await waitFor(() => expect(deleteCalls()).toHaveLength(2))
      await waitFor(() =>
        expect(screen.getByRole('alert')).toHaveTextContent(LOST_REPLY)
      )
      expect(await tick()).not.toBeChecked()
      expect(screen.queryByText(/Nothing is deleted/)).not.toBeInTheDocument()

      await press('Back')
      await waitFor(() =>
        expect(screen.getByRole('alert')).toHaveTextContent(LOST_REPLY)
      )
    }
  )
})

describe('DeleteAccountDialog with a summary that names no account', () => {
  it.each([
    ['opened by a click', null],
    ['back from signing in again', 7],
  ])('says it failed to load, %s', async (_, returningAccount) => {
    summaryReply = () => Promise.resolve(summary({ account_id: undefined }))
    renderPage({ returningAccount })

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Failed to load account data. Please try again.'
    )
    expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeEnabled()
  })
})
