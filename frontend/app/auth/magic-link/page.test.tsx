import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { Activity } from 'react'
import { renderWithProviders, waitFor, screen } from '@/test/utils'
import { act } from '@testing-library/react'
import { AuthError, AuthErrorCode } from '@/lib/errors'
import type { ApiError } from '@/lib/api'
import {
  ACCOUNT_RECOVERABLE_LINK_TEXT,
  ACCOUNT_RECOVERABLE_MESSAGE,
} from '@/app/auth/_components/account-recoverable-message'
import MagicLinkPage from './page'

const mockPush = vi.fn()
const mockReplace = vi.fn()
const mockSetUser = vi.fn()
const mockVerify = vi.fn()

let mockSearchParams = new URLSearchParams('token=magic-token')
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: mockPush, replace: mockReplace }),
  useSearchParams: () => mockSearchParams,
}))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({
    setUser: mockSetUser,
  }),
}))

vi.mock('@/features/auth', () => ({
  useVerifyMagicLink: () => ({ mutateAsync: mockVerify }),
}))

const SIGNED_IN_USER = {
  id: 1,
  email: 'magic@example.com',
  first_name: 'Magic',
  last_name: 'User',
  is_admin: false,
}

describe('MagicLinkPage', () => {
  beforeEach(() => {
    mockPush.mockReset()
    mockReplace.mockReset()
    mockSetUser.mockReset()
    mockVerify.mockReset()
    mockSearchParams = new URLSearchParams('token=magic-token')
    // Unanswered unless a test answers it.
    mockVerify.mockImplementation(() => new Promise(() => {}))
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('verifies magic link only once per token across re-renders', async () => {
    const { rerender } = renderWithProviders(<MagicLinkPage />)

    await waitFor(() => {
      expect(mockVerify).toHaveBeenCalledTimes(1)
      expect(mockVerify).toHaveBeenCalledWith('magic-token')
    })

    rerender(<MagicLinkPage />)

    await waitFor(() => {
      expect(mockVerify).toHaveBeenCalledTimes(1)
    })
    expect(screen.getByText('Signing you in...')).toBeInTheDocument()
  })

  // The redirect replaces the spent link in history, so Back never returns to
  // it and its token is never sent again.
  it('redirects after successful verification, replacing the link page', async () => {
    vi.useFakeTimers()
    mockVerify.mockResolvedValue({ user: SIGNED_IN_USER })

    renderWithProviders(<MagicLinkPage />)

    await act(async () => {})
    expect(mockVerify).toHaveBeenCalledTimes(1)
    expect(mockSetUser).toHaveBeenCalledWith(SIGNED_IN_USER)
    expect(screen.getByText('Welcome back!')).toBeInTheDocument()

    await act(async () => {
      vi.advanceTimersByTime(1500)
    })

    expect(mockReplace).toHaveBeenCalledWith('/')
    expect(mockPush).not.toHaveBeenCalled()
  })

  // StrictMode's mount, unmount, mount runs effect cleanups after the request
  // starts. The token is single-use, so it is sent once, and the answer must
  // still reach the page and its redirect.
  it('signs in once and lands the result under StrictMode', async () => {
    vi.useFakeTimers()
    mockVerify.mockResolvedValue({ success: true, user: SIGNED_IN_USER, return_to: '/library' })

    renderWithProviders(<MagicLinkPage />, { reactStrictMode: true })

    await act(async () => {})
    expect(mockVerify).toHaveBeenCalledTimes(1)
    expect(screen.getByText('Welcome back!')).toBeInTheDocument()

    await act(async () => {
      vi.advanceTimersByTime(1500)
    })
    expect(mockReplace).toHaveBeenCalledTimes(1)
    expect(mockReplace).toHaveBeenCalledWith('/library')
  })

  it('lands a refused link under StrictMode', async () => {
    mockVerify.mockRejectedValue(
      new AuthError('This magic link has expired or is invalid.', 'TOKEN_INVALID', {
        status: 401,
      })
    )

    renderWithProviders(<MagicLinkPage />, { reactStrictMode: true })

    expect(await screen.findByText('Link Expired')).toBeInTheDocument()
    expect(mockVerify).toHaveBeenCalledTimes(1)
  })

  // A page the reader left stays mounted in a hidden Activity: its effects
  // are torn down and run again when it is shown. A sign-in that settles while
  // hidden must still be on the page, and redirect, when it is shown again.
  it('shows and follows a sign-in that settled while the page was hidden', async () => {
    let answer: (value: unknown) => void = () => {}
    mockVerify.mockImplementation(
      () => new Promise(resolve => { answer = resolve })
    )
    const page = <MagicLinkPage />
    // StrictMode also re-runs effects when a hidden Activity is shown again.
    const { rerender } = renderWithProviders(
      <Activity mode="visible">{page}</Activity>,
      { reactStrictMode: true }
    )
    await waitFor(() => {
      expect(mockVerify).toHaveBeenCalledTimes(1)
    })

    rerender(<Activity mode="hidden">{page}</Activity>)
    await act(async () => {
      answer({ success: true, user: SIGNED_IN_USER })
    })
    vi.useFakeTimers()
    rerender(<Activity mode="visible">{page}</Activity>)

    expect(screen.getByText('Welcome back!')).toBeInTheDocument()
    expect(mockSetUser).toHaveBeenCalledWith(SIGNED_IN_USER)
    await act(async () => {
      vi.advanceTimersByTime(1500)
    })
    expect(mockReplace).toHaveBeenCalledWith('/')
    expect(mockVerify).toHaveBeenCalledTimes(1)
  })

  // Leaving within the success card's delay clears the redirect timer; showing
  // the page again re-arms it, and it fires once.
  it('redirects once when the page is hidden before its redirect fired', async () => {
    vi.useFakeTimers()
    mockVerify.mockResolvedValue({ success: true, user: SIGNED_IN_USER, return_to: '/library' })
    const page = <MagicLinkPage />
    const { rerender } = renderWithProviders(
      <Activity mode="visible">{page}</Activity>,
      { reactStrictMode: true }
    )
    await act(async () => {})
    expect(screen.getByText('Welcome back!')).toBeInTheDocument()
    await act(async () => {
      vi.advanceTimersByTime(1000)
    })

    rerender(<Activity mode="hidden">{page}</Activity>)
    await act(async () => {
      vi.advanceTimersByTime(3000)
    })
    expect(mockReplace).not.toHaveBeenCalled()
    expect(mockPush).not.toHaveBeenCalled()

    rerender(<Activity mode="visible">{page}</Activity>)
    await act(async () => {
      vi.advanceTimersByTime(1500)
    })
    expect(mockReplace).toHaveBeenCalledTimes(1)
    expect(mockReplace).toHaveBeenCalledWith('/library')
  })

  // The page stays mounted (hidden) after its redirect; if it is ever shown
  // again, the redirect must not fire a second time.
  it('does not redirect again when the page is shown after its redirect', async () => {
    vi.useFakeTimers()
    mockVerify.mockResolvedValue({ success: true, user: SIGNED_IN_USER })
    const page = <MagicLinkPage />
    const { rerender } = renderWithProviders(
      <Activity mode="visible">{page}</Activity>
    )
    await act(async () => {})
    await act(async () => {
      vi.advanceTimersByTime(1500)
    })
    expect(mockReplace).toHaveBeenCalledTimes(1)

    rerender(<Activity mode="hidden">{page}</Activity>)
    rerender(<Activity mode="visible">{page}</Activity>)
    await act(async () => {
      vi.advanceTimersByTime(3000)
    })

    expect(mockReplace).toHaveBeenCalledTimes(1)
    expect(mockPush).not.toHaveBeenCalled()
    expect(mockVerify).toHaveBeenCalledTimes(1)
  })

  // A link that connected Google signs in and lands where the Google sign-in
  // that started it was headed; a destination that fails the sanitizer lands
  // on the root.
  it.each([
    ['/shows?city=phoenix', '/shows?city=phoenix'],
    ['//evil.example.com', '/'],
  ])('lands a Google-connecting link on its return_to (%s)', async (returnTo, expected) => {
    vi.useFakeTimers()
    mockVerify.mockResolvedValue({ success: true, user: { id: 1 }, return_to: returnTo })

    renderWithProviders(<MagicLinkPage />)
    await act(async () => {})
    await act(async () => {
      vi.advanceTimersByTime(1500)
    })

    expect(mockReplace).toHaveBeenCalledWith(expected)
  })

  // A plain sign-in link lands where the page that asked for it was headed,
  // as the verify response names it from the signed link. The emailed URL is
  // the one part of the link its reader can edit, so a destination added to
  // it changes nothing: the page sends only the token and lands where the
  // response says.
  it.each([
    ['no URL destination, with a response destination', 'token=magic-token', '/library?tab=shows', '/library?tab=shows'],
    ['returnTo, with a response destination', 'token=magic-token&returnTo=%2Fvenues', '/library', '/library'],
    ['return_to, with a response destination', 'token=magic-token&return_to=%2Fvenues', '/library', '/library'],
    ['returnTo, with no response destination', 'token=magic-token&returnTo=%2Fvenues', undefined, '/'],
    ['an off-site returnTo, with no response destination', 'token=magic-token&returnTo=https%3A%2F%2Fevil.example', undefined, '/'],
  ])('lands on the response destination alone (%s)', async (_name, query, returnTo, expected) => {
    vi.useFakeTimers()
    mockSearchParams = new URLSearchParams(query)
    mockVerify.mockResolvedValue({ success: true, user: { id: 1 }, return_to: returnTo })

    renderWithProviders(<MagicLinkPage />)
    await act(async () => {})
    expect(mockVerify).toHaveBeenCalledWith('magic-token')
    await act(async () => {
      vi.advanceTimersByTime(1500)
    })

    expect(mockReplace).toHaveBeenCalledWith(expected)
  })

  it('renders "Link Expired" for a body-encoded INVALID_TOKEN error', async () => {
    // PSY-875/PSY-881: the invalid/expired-token path returns HTTP 200 +
    // { success: false, error_code: 'INVALID_TOKEN' }, which the hook
    // re-throws as an AuthError with status 401. A new link is the correct
    // remedy, so this stays on the "Link Expired" pane.
    const bodyError = new AuthError(
      'This magic link has expired or is invalid.',
      'TOKEN_INVALID',
      { status: 401 }
    )
    mockVerify.mockRejectedValue(bodyError)

    renderWithProviders(<MagicLinkPage />)

    await waitFor(() => {
      expect(screen.getByText('Link Expired')).toBeInTheDocument()
    })
    expect(
      screen.getByRole('button', { name: /back to sign in/i })
    ).toBeInTheDocument()
    expect(screen.queryByText('Something went wrong')).not.toBeInTheDocument()
  })

  // Verify answers a refused account in the HTTP 200 envelope, which the hook
  // throws as an AuthError carrying the response's error_code.
  function verifyRefusedWith(error: AuthError) {
    mockVerify.mockRejectedValue(error)
  }

  it('offers account recovery for ACCOUNT_RECOVERABLE, in its own words', async () => {
    verifyRefusedWith(
      new AuthError(
        'Server copy for the recoverable refusal',
        AuthErrorCode.ACCOUNT_RECOVERABLE,
        { status: 401 }
      )
    )

    renderWithProviders(<MagicLinkPage />)

    const link = await screen.findByRole('link', { name: ACCOUNT_RECOVERABLE_LINK_TEXT })
    expect(link).toHaveAttribute('href', '/auth/recover')
    expect(screen.getByText('Account deleted')).toHaveAttribute('data-slot', 'card-title')
    expect(screen.getByText(ACCOUNT_RECOVERABLE_MESSAGE, { exact: false })).toBeInTheDocument()
    expect(
      screen.queryByText('Server copy for the recoverable refusal')
    ).not.toBeInTheDocument()
    expect(screen.queryByText('Link Expired')).not.toBeInTheDocument()
    expect(screen.queryByText('Something went wrong')).not.toBeInTheDocument()

    screen.getByRole('button', { name: /back to sign in/i }).click()
    expect(mockPush).toHaveBeenCalledWith('/auth')
  })

  // A new link would not help an account that may not sign in, so the card
  // says so in the page's own words, offers no link and no recovery.
  it('says it cannot sign the reader in for ACCOUNT_INACTIVE, in its own words', async () => {
    verifyRefusedWith(
      new AuthError('Server copy for the inactive refusal', AuthErrorCode.ACCOUNT_INACTIVE, {
        status: 401,
      })
    )

    renderWithProviders(<MagicLinkPage />)

    expect(await screen.findByText("Can't sign you in")).toHaveAttribute(
      'data-slot',
      'card-title'
    )
    expect(
      screen.getByText('Account unavailable. Please contact support.')
    ).toBeInTheDocument()
    expect(screen.queryByText('Server copy for the inactive refusal')).not.toBeInTheDocument()
    expect(screen.queryByText('Link Expired')).not.toBeInTheDocument()
    expect(screen.queryByText(/request a new/i)).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: ACCOUNT_RECOVERABLE_LINK_TEXT })
    ).not.toBeInTheDocument()
    expect(screen.getAllByRole('button')).toHaveLength(1)

    screen.getByRole('button', { name: 'Back to Sign In' }).click()
    expect(mockPush).toHaveBeenCalledWith('/auth')
  })

  // Every other sub-500 refusal keeps the token-refusal card.
  it('keeps any other sub-500 refusal on the Link Expired card', async () => {
    verifyRefusedWith(
      new AuthError('This account is not active', AuthErrorCode.UNAUTHORIZED, { status: 401 })
    )

    renderWithProviders(<MagicLinkPage />)

    expect(await screen.findByText('Link Expired')).toBeInTheDocument()
    expect(screen.queryByText("Can't sign you in")).not.toBeInTheDocument()
  })

  it('renders the retry pane (not "Link Expired") for a 5xx error', async () => {
    // PSY-875 flipped the JWT-mint failure from a silent HTTP 200 to a real
    // 5xx (ApiError with status >= 500). Requesting a new link can't fix a
    // backend outage, so this renders the server-error + retry pane.
    const serverError: ApiError = Object.assign(
      new Error('HTTP 500: Internal Server Error'),
      { status: 500 }
    )
    mockVerify.mockRejectedValueOnce(serverError)

    renderWithProviders(<MagicLinkPage />)

    await waitFor(() => {
      expect(screen.getByText('Something went wrong')).toBeInTheDocument()
    })
    expect(screen.queryByText('Link Expired')).not.toBeInTheDocument()

    const retryButton = screen.getByRole('button', { name: /try again/i })
    expect(retryButton).toBeInTheDocument()
    // There is no request-new-link CTA on the server-error pane.
    expect(
      screen.queryByRole('button', { name: /back to sign in/i })
    ).not.toBeInTheDocument()

    // Retry sends the same token again and shows the new answer.
    mockVerify.mockResolvedValueOnce({ success: true, user: SIGNED_IN_USER })
    await act(async () => {
      retryButton.click()
    })
    expect(mockVerify).toHaveBeenCalledTimes(2)
    expect(mockVerify).toHaveBeenLastCalledWith('magic-token')
    expect(await screen.findByText('Welcome back!')).toBeInTheDocument()
  })

  it('renders the retry pane for a status-less network failure', async () => {
    // A network outage re-throws the raw fetch error (a TypeError with no
    // `status`). That is also a "try again" situation, not "link expired".
    const networkError = new TypeError('Failed to fetch')
    mockVerify.mockRejectedValue(networkError)

    renderWithProviders(<MagicLinkPage />)

    await waitFor(() => {
      expect(screen.getByText('Something went wrong')).toBeInTheDocument()
    })
    expect(screen.queryByText('Link Expired')).not.toBeInTheDocument()
  })

  it('cleans up scheduled redirect on unmount', async () => {
    vi.useFakeTimers()
    mockVerify.mockResolvedValue({ user: SIGNED_IN_USER })

    const { unmount } = renderWithProviders(<MagicLinkPage />)

    await act(async () => {})
    expect(mockVerify).toHaveBeenCalledTimes(1)

    unmount()
    await act(async () => {
      vi.advanceTimersByTime(1500)
    })

    expect(mockReplace).not.toHaveBeenCalled()
    expect(mockPush).not.toHaveBeenCalled()
  })
})
