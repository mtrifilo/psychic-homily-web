import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import * as Sentry from '@sentry/nextjs'
import { renderWithProviders } from '@/test/utils'
import {
  DeleteAccountDialog,
  formatDeleteAccountError,
} from './delete-account-dialog'
import { ApiError, AuthError, AuthErrorCode } from '@/lib/errors'

// --- Mocks ---

const mockRouterPush = vi.fn()
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: mockRouterPush }),
}))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: { id: '7' }, forgetSession }),
}))
const { forgetSession } = vi.hoisted(() => ({ forgetSession: vi.fn() }))

let mockDeletionSummaryState = {
  data: null as {
    account_id: number
    email?: string
    shows_count: number
    saved_shows_count: number
    saved_releases_count: number
    passkeys_count: number
    comments_count: number
    has_edits: boolean
    has_password: boolean
    recent_sign_in: boolean
  } | null,
  isLoading: false,
  isError: false,
}

const mockDeleteMutateAsync = vi.fn()
let mockDeleteMutationState = {
  isPending: false,
  isError: false,
  error: null as Error | null,
  reset: vi.fn(),
}

vi.mock('@/features/auth', () => ({
  useDeletionSummary: () => ({
    ...mockDeletionSummaryState,
  }),
  useDeleteAccount: () => ({
    mutateAsync: mockDeleteMutateAsync,
    ...mockDeleteMutationState,
  }),
}))

// --- Helpers ---

function renderDialog(open = true) {
  const onOpenChange = vi.fn()
  const user = userEvent.setup()
  renderWithProviders(
    <DeleteAccountDialog open={open} onOpenChange={onOpenChange} />
  )
  return { user, onOpenChange }
}

// --- Tests ---

describe('DeleteAccountDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockDeletionSummaryState = {
      data: {
        account_id: 7,
        email: 'me@example.com',
        shows_count: 5,
        saved_shows_count: 12,
        saved_releases_count: 4,
        passkeys_count: 2,
        comments_count: 0,
        has_edits: false,
        has_password: true,
        recent_sign_in: false,
      },
      isLoading: false,
      isError: false,
    }
    mockDeleteMutationState = {
      isPending: false,
      isError: false,
      error: null,
      reset: vi.fn(),
    }
    mockDeleteMutateAsync.mockReset()
    mockRouterPush.mockReset()
  })

  it('does not render when open is false', () => {
    renderDialog(false)
    expect(screen.queryByText('Delete Account')).not.toBeInTheDocument()
  })

  it('renders warning step with title and description when open', () => {
    renderDialog()

    expect(screen.getByText('Delete Account')).toBeInTheDocument()
    expect(
      screen.getByText(
        'This action will schedule your account for permanent deletion.'
      )
    ).toBeInTheDocument()
  })

  it('shows data summary counts on warning step', () => {
    renderDialog()

    expect(screen.getByText('5')).toBeInTheDocument()
    expect(screen.getByText(/shows you submitted/)).toBeInTheDocument()
    expect(screen.getByText('12')).toBeInTheDocument()
    expect(screen.getByText(/saved shows/)).toBeInTheDocument()
    expect(screen.getByText('4')).toBeInTheDocument()
    expect(screen.getByText(/saved releases/)).toBeInTheDocument()
    expect(screen.getByText('2')).toBeInTheDocument()
    expect(screen.getByText(/passkeys/)).toBeInTheDocument()
  })

  it('shows 30-day grace period notice', () => {
    renderDialog()

    expect(screen.getByText('30-Day Grace Period')).toBeInTheDocument()
    expect(
      screen.getByText(/You can recover your account from the sign-in page during this period\./)
    ).toBeInTheDocument()
    expect(
      screen.getByText(/Your account will be deactivated immediately/)
    ).toBeInTheDocument()
  })

  describe('what stays on the site', () => {
    const COMMENTS =
      'Your comments stay up and will show [deleted] in place of your name.'
    const EDITS = 'Edits you made to the site stay too, without your name.'
    const REMOVAL =
      'To have your comments removed, email hello@psychichomily.com.'

    it.each([
      ['comments and edits', 3, true, `${COMMENTS} ${EDITS} ${REMOVAL}`],
      ['comments alone', 1, false, `${COMMENTS} ${EDITS} ${REMOVAL}`],
      [
        'edits alone',
        0,
        true,
        'Edits you made to the site stay up, without your name.',
      ],
    ])('says it for %s', (_, comments_count, has_edits, line) => {
      mockDeletionSummaryState = {
        ...mockDeletionSummaryState,
        data: { ...mockDeletionSummaryState.data!, comments_count, has_edits },
      }
      renderDialog()

      expect(screen.getByText(/Edits you made/)).toHaveTextContent(line, {
        normalizeWhitespace: true,
      })
      expect(screen.getByText(/Edits you made/).textContent?.trim()).toBe(line)
      const address = screen.queryByRole('link', {
        name: 'hello@psychichomily.com',
      })
      if (comments_count > 0) {
        expect(address).toHaveAttribute(
          'href',
          'mailto:hello@psychichomily.com'
        )
      } else {
        expect(address).not.toBeInTheDocument()
      }
    })

    it('says nothing to an account with neither', () => {
      renderDialog()

      expect(screen.queryByText(/without your name/)).not.toBeInTheDocument()
      expect(screen.queryByText(/\[deleted\]/)).not.toBeInTheDocument()
    })
  })

  it('shows loading state when deletion summary is loading', () => {
    mockDeletionSummaryState = {
      ...mockDeletionSummaryState,
      data: null,
      isLoading: true,
    }
    renderDialog()

    // Continue button should be disabled while loading
    const continueButton = screen.getByRole('button', { name: /Continue/ })
    expect(continueButton).toBeDisabled()
  })

  it('shows error state when deletion summary fails', () => {
    mockDeletionSummaryState = {
      ...mockDeletionSummaryState,
      data: null,
      isLoading: false,
      isError: true,
    }
    renderDialog()

    expect(
      screen.getByText('Failed to load account data. Please try again.')
    ).toBeInTheDocument()

    const continueButton = screen.getByRole('button', { name: /Continue/ })
    expect(continueButton).toBeDisabled()
  })

  it('navigates to confirm step when Continue is clicked', async () => {
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    expect(screen.getByText('Confirm Account Deletion')).toBeInTheDocument()
  })

  it('shows password field on confirm step when user has password', async () => {
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    // The visible label names the field; it carries no instruction placeholder.
    expect(screen.getByLabelText('Password')).not.toHaveAttribute('placeholder')
    expect(
      screen.getByText(
        'Confirm that you want to delete the account for me@example.com.'
      )
    ).toBeInTheDocument()
  })

  it('shows reason textarea on confirm step', async () => {
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    expect(
      screen.getByLabelText('Why are you leaving? (optional)')
    ).toBeInTheDocument()
  })

  it('shows confirmation checkbox on confirm step', async () => {
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    expect(
      screen.getByText(/I understand that my account will be deactivated/)
    ).toBeInTheDocument()
  })

  it('disables Delete button until checkbox is checked and password entered', async () => {
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    const deleteButton = screen.getByRole('button', {
      name: 'Delete My Account',
    })
    expect(deleteButton).toBeDisabled()

    // Enter password
    await user.type(screen.getByLabelText('Password'), 'mypassword123')
    expect(deleteButton).toBeDisabled()

    // Check confirmation checkbox
    await user.click(screen.getByRole('checkbox'))
    expect(deleteButton).toBeEnabled()
  })

  it('navigates back to warning step when Back is clicked', async () => {
    const { user } = renderDialog()

    // Go to confirm step
    await user.click(screen.getByRole('button', { name: /Continue/ }))
    expect(screen.getByText('Confirm Account Deletion')).toBeInTheDocument()

    // Go back
    await user.click(screen.getByRole('button', { name: /Back/ }))
    expect(screen.getByText('Delete Account')).toBeInTheDocument()
  })

  it('toggles password visibility on confirm step', async () => {
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    const passwordInput = screen.getByLabelText('Password')
    expect(passwordInput).toHaveAttribute('type', 'password')

    await user.click(screen.getByRole('button', { name: 'Show password' }))
    expect(passwordInput).toHaveAttribute('type', 'text')

    await user.click(screen.getByRole('button', { name: 'Hide password' }))
    expect(passwordInput).toHaveAttribute('type', 'password')
  })

  it('calls deleteAccount mutation on submit', async () => {
    mockDeleteMutateAsync.mockResolvedValue({
      success: true,
      deletion_date: '2026-04-06T00:00:00Z',
    })
    const { user } = renderDialog()

    // Navigate to confirm step
    await user.click(screen.getByRole('button', { name: /Continue/ }))

    // Fill in required fields
    await user.type(screen.getByLabelText('Password'), 'mypassword123')
    await user.click(screen.getByRole('checkbox'))

    // Submit
    await user.click(screen.getByRole('button', { name: 'Delete My Account' }))

    expect(mockDeleteMutateAsync).toHaveBeenCalledWith({
      account_id: 7,
      password: 'mypassword123',
      reason: undefined,
    })
  })

  it('sends an account without an email address to support on both steps', async () => {
    mockDeletionSummaryState.data!.email = undefined
    mockDeleteMutateAsync.mockResolvedValue({
      success: true,
      deletion_date: '2026-04-06T00:00:00Z',
    })
    const { user } = renderDialog()

    expect(
      screen.getByText(/You can recover your account by contacting support during this period\./)
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /Continue/ }))
    await user.type(screen.getByLabelText('Password'), 'mypassword123')
    await user.click(screen.getByRole('checkbox'))
    await user.click(screen.getByRole('button', { name: 'Delete My Account' }))

    expect(
      await screen.findByText(
        'If you change your mind, contact support to recover your account before the deletion date.'
      )
    ).toBeInTheDocument()
    expect(screen.queryByText(/sign-in page/)).not.toBeInTheDocument()
  })

  it('shows success step after successful deletion', async () => {
    mockDeleteMutateAsync.mockResolvedValue({
      success: true,
      deletion_date: '2026-04-06T00:00:00Z',
    })
    const { user } = renderDialog()

    // Navigate to confirm step
    await user.click(screen.getByRole('button', { name: /Continue/ }))

    // Fill in required fields
    await user.type(screen.getByLabelText('Password'), 'mypassword123')
    await user.click(screen.getByRole('checkbox'))

    // Submit
    await user.click(screen.getByRole('button', { name: 'Delete My Account' }))

    await waitFor(() => {
      expect(
        screen.getByText('Account Scheduled for Deletion')
      ).toBeInTheDocument()
    })

    // Date displayed depends on local timezone; just check the year is present
    expect(screen.getByText(/2026/)).toBeInTheDocument()
    expect(
      screen.getByText(
        'If you change your mind, you can recover your account from the sign-in page before that date.'
      )
    ).toBeInTheDocument()
    expect(screen.getByText('Redirecting to home page...')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Go to Home' })
    ).toBeInTheDocument()
  })

  it('shows mutation error on confirm step', async () => {
    mockDeleteMutationState = {
      ...mockDeleteMutationState,
      isError: true,
      error: new AuthError(
        'Incorrect password',
        AuthErrorCode.INVALID_CREDENTIALS,
        { status: 400 }
      ),
    }
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    expect(screen.getByText('Incorrect password')).toBeInTheDocument()
  })

  it('calls onOpenChange when Cancel is clicked on warning step', async () => {
    const { user, onOpenChange } = renderDialog()

    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('includes a non-empty reason in the deleteAccount payload', async () => {
    mockDeleteMutateAsync.mockResolvedValue({
      success: true,
      deletion_date: '2026-04-06T00:00:00Z',
    })
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    await user.type(screen.getByLabelText('Password'), 'mypassword123')
    await user.type(
      screen.getByLabelText('Why are you leaving? (optional)'),
      'Moving to another service.'
    )
    await user.click(screen.getByRole('checkbox'))
    await user.click(screen.getByRole('button', { name: 'Delete My Account' }))

    expect(mockDeleteMutateAsync).toHaveBeenCalledWith({
      account_id: 7,
      password: 'mypassword123',
      reason: 'Moving to another service.',
    })
  })

  it('renders the Go to Home button + auto-redirect copy on the success step', async () => {
    mockDeleteMutateAsync.mockResolvedValue({
      success: true,
      deletion_date: '2026-04-06T00:00:00Z',
    })
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))
    await user.type(screen.getByLabelText('Password'), 'mypassword123')
    await user.click(screen.getByRole('checkbox'))
    await user.click(screen.getByRole('button', { name: 'Delete My Account' }))

    await waitFor(() => {
      expect(
        screen.getByText('Redirecting to home page...')
      ).toBeInTheDocument()
    })

    // Clicking "Go to Home" triggers the router.push('/') side effect.
    await user.click(screen.getByRole('button', { name: 'Go to Home' }))
    expect(mockRouterPush).toHaveBeenCalledWith('/')
  })

  it('falls back to generic error copy when mutation error has no message', async () => {
    mockDeleteMutationState = {
      ...mockDeleteMutationState,
      isError: true,
      error: new ApiError('', { status: 500 }),
    }
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    expect(
      screen.getByText('Failed to delete account. Please try again.')
    ).toBeInTheDocument()
  })

  it('renders throttle copy with the wait in seconds when Retry-After is readable', async () => {
    mockDeleteMutationState = {
      ...mockDeleteMutationState,
      isError: true,
      error: new ApiError('Rate limit exceeded.', {
        status: 429,
        retryAfter: 42,
      }),
    }
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    // Read the text, then require it to sit in a live region: this dialog has a
    // second role="alert" on the warning step, so a bare getByRole would go
    // ambiguous the day both can render at once.
    const line = screen.getByText(
      'Too many password attempts. Try again in 42s.'
    )
    expect(line.closest('[role="alert"]')).not.toBeNull()
  })

  it('renders throttle copy naming the window when Retry-After is absent', async () => {
    mockDeleteMutationState = {
      ...mockDeleteMutationState,
      isError: true,
      error: new ApiError('Rate limit exceeded.', { status: 429 }),
    }
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))

    expect(
      screen.getByText('Too many password attempts. Try again in a minute.')
    ).toBeInTheDocument()
  })

  it('does not report a throttled deletion to Sentry', async () => {
    mockDeleteMutateAsync.mockRejectedValue(
      new ApiError('Rate limit exceeded.', { status: 429 })
    )
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))
    await user.type(screen.getByLabelText('Password'), 'wrong-password')
    await user.click(
      screen.getByLabelText(/I understand that my account will be deactivated/)
    )
    await user.click(screen.getByRole('button', { name: 'Delete My Account' }))

    // The catch runs in the promise chain the click started, so the assertion
    // has to come after that chain settles rather than after the call: waiting
    // on rendered state would not do it, because the mutation state this test
    // renders from is a static mock. The paired 503 case is the control that
    // this synchronization can observe a capture at all.
    await waitFor(() => expect(mockDeleteMutateAsync).toHaveBeenCalled())
    await act(async () => {
      await Promise.resolve()
    })
    expect(vi.mocked(Sentry.captureException)).not.toHaveBeenCalled()
  })

  it('reports a deletion failure that is not a throttle to Sentry', async () => {
    mockDeleteMutateAsync.mockRejectedValue(
      new ApiError('Service unavailable', { status: 503 })
    )
    const { user } = renderDialog()

    await user.click(screen.getByRole('button', { name: /Continue/ }))
    await user.type(screen.getByLabelText('Password'), 'wrong-password')
    await user.click(
      screen.getByLabelText(/I understand that my account will be deactivated/)
    )
    await user.click(screen.getByRole('button', { name: 'Delete My Account' }))

    await waitFor(() =>
      expect(vi.mocked(Sentry.captureException)).toHaveBeenCalled()
    )
  })
})

// The branches of the shared formatter are pinned in
// password-confirm-errors.test.ts; what is this surface's own is the copy it
// binds.
describe('formatDeleteAccountError', () => {
  it('binds this dialog fallback, and passes the throttle and message branches through', () => {
    const throttled = new ApiError('Rate limit exceeded.', {
      status: 429,
    })
    expect(formatDeleteAccountError(throttled)).toBe(
      'Too many password attempts. Try again in a minute.'
    )
    expect(formatDeleteAccountError(throttled, false)).toBe(
      'Too many attempts. Try again in a minute.'
    )
    expect(formatDeleteAccountError(null)).toBe(
      'Failed to delete account. Please try again.'
    )
    expect(formatDeleteAccountError(new TypeError('Failed to fetch'))).toBe(
      'The connection dropped before we heard back. Your account may already be closed. Reload the page to check.'
    )
    // The wrong-password reply, which is what this surface answers most often.
    const wrongPassword = new AuthError('Password is incorrect', AuthErrorCode.INVALID_CREDENTIALS, {
      status: 400,
    })
    expect(formatDeleteAccountError(wrongPassword)).toBe(
      'Password is incorrect'
    )
  })
})
