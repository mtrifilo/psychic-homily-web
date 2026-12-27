import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import { ChangePassword, formatChangePasswordError } from './change-password'
import { ApiError, AuthError, AuthErrorCode } from '@/lib/errors'

// --- Mocks ---

const mockMutate = vi.fn()
let mockMutationState = {
  isPending: false,
  isError: false,
  error: null as Error | null,
}

vi.mock('@/features/auth', () => ({
  useChangePassword: () => ({
    mutate: mockMutate,
    ...mockMutationState,
  }),
}))

// --- Helpers ---

function renderForm() {
  const user = userEvent.setup()
  renderWithProviders(<ChangePassword />)
  return { user }
}

// --- Tests ---

describe('ChangePassword', () => {
  beforeEach(() => {
    mockMutate.mockReset()
    mockMutationState = { isPending: false, isError: false, error: null }
  })

  it('renders all 3 fields and submit button without errors initially', () => {
    renderForm()

    expect(screen.getByLabelText('Current password')).toBeInTheDocument()
    expect(screen.getByLabelText('New password')).toBeInTheDocument()
    expect(screen.getByLabelText('Confirm new password')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Update password' })).toBeEnabled()
    expect(screen.queryAllByRole('alert')).toHaveLength(0)
  })

  it('shows currentPassword error on submit with empty fields', async () => {
    const { user } = renderForm()

    await user.click(screen.getByRole('button', { name: 'Update password' }))

    await waitFor(() => {
      expect(screen.getByText('Current password is required')).toBeInTheDocument()
    })
  })

  it('shows newPassword error for password shorter than 12 chars', async () => {
    const { user } = renderForm()

    await user.type(screen.getByLabelText('Current password'), 'oldpassword123')
    await user.type(screen.getByLabelText('New password'), 'short')
    await user.type(screen.getByLabelText('Confirm new password'), 'short')
    await user.click(screen.getByRole('button', { name: 'Update password' }))

    await waitFor(() => {
      expect(screen.getByText(/Password must be at least 12 characters/)).toBeInTheDocument()
    })
  })

  it('shows confirmPassword error (role="alert") when confirm is empty on submit', async () => {
    const { user } = renderForm()

    // Submit empty form — all 3 field errors should appear
    await user.click(screen.getByRole('button', { name: 'Update password' }))

    await waitFor(() => {
      expect(screen.getByText('Please confirm your new password')).toBeInTheDocument()
    })
    // The error should be in an element with role="alert"
    const alerts = screen.getAllByRole('alert')
    const confirmAlert = alerts.find(el => el.textContent?.includes('Please confirm your new password'))
    expect(confirmAlert).toBeDefined()
  })

  it('shows "Passwords do not match" Zod error when passwords differ', async () => {
    const { user } = renderForm()

    await user.type(screen.getByLabelText('Current password'), 'oldpassword123')
    await user.type(screen.getByLabelText('New password'), 'newSecurePassword123!')
    await user.type(screen.getByLabelText('Confirm new password'), 'differentPassword456!')
    await user.click(screen.getByRole('button', { name: 'Update password' }))

    await waitFor(() => {
      expect(screen.getByText('Passwords do not match')).toBeInTheDocument()
    })
  })

  it('shows "New password must be different from current password" error', async () => {
    const { user } = renderForm()
    const samePassword = 'samePassword123!'

    await user.type(screen.getByLabelText('Current password'), samePassword)
    await user.type(screen.getByLabelText('New password'), samePassword)
    await user.type(screen.getByLabelText('Confirm new password'), samePassword)
    await user.click(screen.getByRole('button', { name: 'Update password' }))

    await waitFor(() => {
      expect(screen.getByText('New password must be different from current password')).toBeInTheDocument()
    })
  })

  it('shows PasswordStrengthMeter for new password field', async () => {
    const { user } = renderForm()

    await user.type(screen.getByLabelText('New password'), 'abc')

    // The strength meter renders its section heading when password is non-empty
    await waitFor(() => {
      expect(screen.getByText('Password strength')).toBeInTheDocument()
    })
  })

  it('shows password match indicator when confirm field has value and no errors', async () => {
    const { user } = renderForm()

    await user.type(screen.getByLabelText('Current password'), 'oldpassword123')
    await user.type(screen.getByLabelText('New password'), 'newSecurePassword123!')
    await user.type(screen.getByLabelText('Confirm new password'), 'newSecurePassword123!')

    await waitFor(() => {
      expect(screen.getByText('Passwords match')).toBeInTheDocument()
    })
  })

  it('does not show duplicate error messages', async () => {
    const { user } = renderForm()

    await user.click(screen.getByRole('button', { name: 'Update password' }))

    await waitFor(() => {
      expect(screen.getAllByRole('alert').length).toBeGreaterThanOrEqual(1)
    })

    // Each alert text should appear exactly once
    const alerts = screen.getAllByRole('alert')
    const texts = alerts.map(el => el.textContent)
    const unique = [...new Set(texts)]
    expect(texts).toEqual(unique)
  })

  it('calls mutation with correct payload on valid submit', async () => {
    const { user } = renderForm()

    await user.type(screen.getByLabelText('Current password'), 'oldpassword123')
    await user.type(screen.getByLabelText('New password'), 'newSecurePassword123!')
    await user.type(screen.getByLabelText('Confirm new password'), 'newSecurePassword123!')
    await user.click(screen.getByRole('button', { name: 'Update password' }))

    await waitFor(() => {
      expect(mockMutate).toHaveBeenCalledWith(
        { current_password: 'oldpassword123', new_password: 'newSecurePassword123!' },
        expect.any(Object),
      )
    })
  })

  it('shows success message after successful mutation', async () => {
    mockMutate.mockImplementation((_data: unknown, opts: { onSuccess: (d: { message: string }) => void }) => {
      opts.onSuccess({ message: 'Password changed successfully' })
    })
    const { user } = renderForm()

    await user.type(screen.getByLabelText('Current password'), 'oldpassword123')
    await user.type(screen.getByLabelText('New password'), 'newSecurePassword123!')
    await user.type(screen.getByLabelText('Confirm new password'), 'newSecurePassword123!')
    await user.click(screen.getByRole('button', { name: 'Update password' }))

    await waitFor(() => {
      expect(screen.getByText('Password changed successfully')).toBeInTheDocument()
    })
  })

  it('shows mutation error message on failure', () => {
    mockMutationState = {
      isPending: false,
      isError: true,
      error: new Error('Current password is incorrect'),
    }
    renderForm()

    expect(screen.getByText('Current password is incorrect')).toBeInTheDocument()
  })

  it('toggles show/hide for current password field', async () => {
    const { user } = renderForm()

    const input = screen.getByLabelText('Current password')
    expect(input).toHaveAttribute('type', 'password')

    const toggleButtons = screen.getAllByRole('button', { name: 'Show password' })
    await user.click(toggleButtons[0])

    expect(input).toHaveAttribute('type', 'text')
    expect(screen.getAllByRole('button', { name: 'Hide password' }).length).toBeGreaterThanOrEqual(1)
  })

  it('toggles show/hide for new password field', async () => {
    const { user } = renderForm()

    const input = screen.getByLabelText('New password')
    expect(input).toHaveAttribute('type', 'password')

    // Second toggle button is for new password
    const toggleButtons = screen.getAllByRole('button', { name: 'Show password' })
    await user.click(toggleButtons[1])

    expect(input).toHaveAttribute('type', 'text')
  })

  it('toggles show/hide for confirm password field', async () => {
    const { user } = renderForm()

    const input = screen.getByLabelText('Confirm new password')
    expect(input).toHaveAttribute('type', 'password')

    // Third toggle button is for confirm password
    const toggleButtons = screen.getAllByRole('button', { name: 'Show password' })
    await user.click(toggleButtons[2])

    expect(input).toHaveAttribute('type', 'text')
  })

  it('shows "Changing password..." label while the mutation is pending', () => {
    mockMutationState = { isPending: true, isError: false, error: null }
    renderForm()

    // The submit-button label switches from "Update password" to the pending
    // copy whenever mutation.isPending is true (independent of form-validity).
    expect(screen.getByText('Changing password...')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Update password' })
    ).not.toBeInTheDocument()
  })

  it('keeps the submit button disabled when the mutation is pending even with valid inputs', async () => {
    mockMutationState = { isPending: true, isError: false, error: null }
    const { user } = renderForm()

    // Fill in valid form values so canSubmit isn't the reason the button is
    // disabled — the disabled state must be driven by mutation.isPending alone.
    await user.type(screen.getByLabelText('Current password'), 'oldpassword123')
    await user.type(screen.getByLabelText('New password'), 'newSecurePassword123!')
    await user.type(screen.getByLabelText('Confirm new password'), 'newSecurePassword123!')

    const submitButton = screen.getByText('Changing password...').closest('button')
    expect(submitButton).toBeDisabled()
  })

  it('clears the password fields after a successful change', async () => {
    mockMutate.mockImplementation((_data: unknown, opts: { onSuccess: (d: { message: string }) => void }) => {
      opts.onSuccess({ message: 'Password changed successfully' })
    })
    const { user } = renderForm()

    await user.type(screen.getByLabelText('Current password'), 'oldpassword123')
    await user.type(screen.getByLabelText('New password'), 'newSecurePassword123!')
    await user.type(screen.getByLabelText('Confirm new password'), 'newSecurePassword123!')
    await user.click(screen.getByRole('button', { name: 'Update password' }))

    // After success, form.reset() empties the inputs.
    await waitFor(() => {
      expect(screen.getByText('Password changed successfully')).toBeInTheDocument()
    })
    expect(screen.getByLabelText('Current password')).toHaveValue('')
    expect(screen.getByLabelText('New password')).toHaveValue('')
    expect(screen.getByLabelText('Confirm new password')).toHaveValue('')
  })

  it('falls back to generic error copy when mutation error has no message', () => {
    mockMutationState = {
      isPending: false,
      isError: true,
      error: new Error(''),
    }
    renderForm()

    expect(screen.getByText('Failed to change password')).toBeInTheDocument()
  })

  it('renders throttle copy with the wait in seconds when Retry-After is readable', () => {
    const error = new ApiError('Rate limit exceeded.', {
      status: 429,
      retryAfter: 42,
    })
    mockMutationState = { isPending: false, isError: true, error }
    renderForm()

    expect(
      screen.getByText('Too many password attempts. Try again in 42s.')
    ).toBeInTheDocument()
  })

  it('renders throttle copy naming the window when Retry-After is absent', () => {
    const error = new ApiError('Rate limit exceeded.', { status: 429 })
    mockMutationState = { isPending: false, isError: true, error }
    renderForm()

    expect(
      screen.getByText('Too many password attempts. Try again in a minute.')
    ).toBeInTheDocument()
  })
})

// Set a password hands its confirmation to this card when the two swap, and
// the line stays until this form is used.
describe('ChangePassword notice', () => {
  beforeEach(() => {
    mockMutate.mockReset()
    mockMutationState = { isPending: false, isError: false, error: null }
  })

  it('shows the handed-over line until the form submits', async () => {
    const user = userEvent.setup()
    const notice = 'Password set. You can now also sign in with your email and password.'
    renderWithProviders(<ChangePassword notice={notice} />)

    expect(screen.getByText(notice)).toBeInTheDocument()

    await user.type(screen.getByLabelText('Current password'), 'oldpassword123')
    await user.type(screen.getByLabelText('New password'), 'newSecurePassword123!')
    await user.type(screen.getByLabelText('Confirm new password'), 'newSecurePassword123!')
    await user.click(screen.getByRole('button', { name: 'Update password' }))

    await waitFor(() => expect(mockMutate).toHaveBeenCalled())
    expect(screen.queryByText(notice)).toBeNull()
  })
})

// The branches of the shared formatter are pinned in
// password-confirm-errors.test.ts; what is this surface's own is the copy it
// binds.
describe('formatChangePasswordError', () => {
  it('binds this form fallback, and passes the throttle and message branches through', () => {
    const throttled = new ApiError('Rate limit exceeded.', {
      status: 429,
    })
    expect(formatChangePasswordError(throttled)).toBe(
      'Too many password attempts. Try again in a minute.'
    )
    expect(formatChangePasswordError(null)).toBe('Failed to change password')
    // The wrong-current-password reply, which is what this surface answers most
    // often.
    const wrongPassword = new AuthError('Current password is incorrect', AuthErrorCode.INVALID_CREDENTIALS, { status: 400 })
    expect(formatChangePasswordError(wrongPassword)).toBe(
      'Current password is incorrect'
    )
  })
})
