import { describe, it, expect, vi, beforeEach, onTestFinished } from 'vitest'
import { Activity } from 'react'
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import { deferred } from '@/test/inflightOrdering'
import {
  BUILD_VERSIONS_BODY,
  NEWER_VERSIONS_BODY,
  publishLegalVersionsInTurn as publishInTurn,
  publishedVersions as versionsBody,
  versionsUnavailable as unavailable,
} from '@/test/consentVersions'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/mocks/server'
import { TEST_API_BASE } from '@/test/mocks/handlers'
import { CURRENT_PRIVACY_VERSION, CURRENT_TERMS_VERSION } from '@/lib/legal'
import { AuthError, AuthErrorCode } from '@/lib/errors'
import {
  CONSENT_RETRY_NOTICE,
  CONSENT_VERSIONS_CHANGED,
  CONSENT_VERSIONS_UNAVAILABLE,
} from './_components/consent-versions-notice'
import {
  DATE_OF_BIRTH_INVALID_MESSAGE,
  DATE_OF_BIRTH_MISSING_MESSAGE,
} from './_components/date-of-birth-field'
import AuthPage from './page'
import { ADULT_DATE_OF_BIRTH, fillDateOfBirth } from '@/test/dateOfBirth'

const TERMS_CHECKBOX = /Terms of Service/
const AGE_REFUSAL_HEADING = "We can't create an account for you."

// --- Mocks ---

const mockPush = vi.fn()
let mockSearch = ''
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: mockPush }),
  useSearchParams: () => new URLSearchParams(mockSearch),
  usePathname: () => '/auth',
}))

const mockRegisterMutate = vi.fn()
// The callbacks the form hands `useRegister` on its latest render.
let registerCallbacks: {
  onSuccess: (data: unknown, variables: unknown) => void
  onError: (error: unknown) => void
}
// The error the register mutation reports, as a refused sign-up leaves it.
let mockRegisterError: Error | null = null
vi.mock('@/features/auth', () => ({
  useRegister: (callbacks: typeof registerCallbacks) => {
    registerCallbacks = callbacks
    return {
      mutate: mockRegisterMutate,
      isPending: false,
      error: mockRegisterError,
    }
  },
  useLogin: () => ({
    mutate: vi.fn(),
    isPending: false,
    error: null as Error | null,
  }),
  useRequestPasswordReset: () => ({ mutate: vi.fn(), mutateAsync: vi.fn(), isPending: false }),
  useSendMagicLink: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  // Pulled in by the check-your-inbox interstitial (PSY-1900).
  useSendVerificationEmail: () => ({
    mutate: vi.fn(),
    isPending: false,
    isSuccess: false,
    isError: false,
    error: null as Error | null,
  }),
}))

// Mutable so a test can flip the viewer to authenticated mid-signup, which is
// what the real `useRegister` does when it awaits a profile refetch.
let mockAuthState: {
  setUser: ReturnType<typeof vi.fn>
  authStatus: 'pending' | 'anonymous' | 'authenticated'
} = {
  setUser: vi.fn(),
  authStatus: 'anonymous',
}

vi.mock('@/lib/context/AuthContext', async () => {
  const { deriveMockAuthSignals } = await import('@/test/authFixture')
  return { useAuthContext: () => deriveMockAuthSignals(mockAuthState) }
})

vi.mock('@/app/auth/_components/passkey-login', () => ({
  PasskeyLoginButton: (): null => null,
}))

const passkeySignupProps = vi.fn()
vi.mock('@/app/auth/_components/passkey-signup', () => ({
  PasskeySignupButton: (props: unknown): null => {
    passkeySignupProps(props)
    return null
  },
}))

const googleOAuthProps = vi.fn()
vi.mock('@/app/auth/_components/google-oauth-button', () => ({
  GoogleOAuthButton: (props: unknown): null => {
    googleOAuthProps(props)
    return null
  },
}))

function latestButtonProps(props: ReturnType<typeof vi.fn>) {
  return props.mock.calls.at(-1)?.[0]
}

// --- Helpers ---

async function renderSignupForm() {
  const user = userEvent.setup()
  const rendered = renderWithProviders(<AuthPage />)

  // Switch to the signup tab (Radix unmounts inactive tab content)
  await user.click(screen.getByRole('tab', { name: 'Create account' }))

  return { user, rerender: () => rendered.rerender(<AuthPage />) }
}

// --- Tests ---

describe('SignupForm deferred validation', () => {
  beforeEach(() => {
    vi.mocked(Element.prototype.scrollIntoView).mockClear()
    mockPush.mockReset()
    mockRegisterMutate.mockReset()
    mockRegisterError = null
    mockAuthState = {
      setUser: vi.fn(),
      authStatus: 'anonymous',
    }
  })

  it('renders form fields without validation errors initially', async () => {
    await renderSignupForm()

    expect(screen.queryAllByRole('alert')).toHaveLength(0)
    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: TERMS_CHECKBOX })).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: TERMS_CHECKBOX })).toHaveAccessibleName(
      'I agree to the Terms of Service and I acknowledge the Privacy Policy'
    )
    expect(screen.getByRole('group', { name: 'Date of birth' })).toBeInTheDocument()
    for (const label of ['Month', 'Day', 'Year']) {
      expect(screen.getByLabelText(label)).toHaveValue('')
    }
    expect(screen.queryByRole('checkbox', { name: /years old/ })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Create account' })).toBeEnabled()
  })

  // The Label primitive is a flex row, which makes each text run and link of
  // a multi-part label its own column at 390px. A block label wraps as one
  // run of text.
  it('lays the terms label out as one run of text, not flex columns', async () => {
    await renderSignupForm()

    const label = document.querySelector('label[for="terms"]')
    expect(label).toHaveClass('block')
    expect(label).not.toHaveClass('flex')
  })

  it('does not show errors while typing invalid input before submit', async () => {
    const { user } = await renderSignupForm()

    await user.type(screen.getByLabelText('Email'), 'bur')
    await user.type(screen.getByLabelText('Password'), 'ab')

    expect(screen.queryAllByRole('alert')).toHaveLength(0)
  })

  it('shows validation errors on submit with empty fields', async () => {
    const { user } = await renderSignupForm()

    await user.click(screen.getByRole('button', { name: 'Create account' }))

    await waitFor(() => {
      // Email + password + terms + date of birth = 4 error alerts
      expect(screen.getAllByRole('alert')).toHaveLength(4)
    })
    expect(screen.getByText(/Please enter a valid email address/)).toBeInTheDocument()
    expect(screen.getByText(/Password must be at least 12 characters/)).toBeInTheDocument()
    expect(screen.getByText(/You must agree to the Terms of Service/)).toBeInTheDocument()
    expect(screen.getByText(DATE_OF_BIRTH_MISSING_MESSAGE)).toBeInTheDocument()
  })

  it('shows only email error when other fields are valid', async () => {
    const { user } = await renderSignupForm()

    // Leave email empty, fill password and accept terms + age
    await user.type(screen.getByLabelText('Password'), 'validPassword123!')
    await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
    await fillDateOfBirth(user)
    await user.click(screen.getByRole('button', { name: 'Create account' }))

    await waitFor(() => {
      expect(screen.getByText(/Please enter a valid email address/)).toBeInTheDocument()
    })
    // Only email error: no terms, date of birth, or password errors
    expect(screen.queryByText(/You must agree to the Terms of Service/)).not.toBeInTheDocument()
    expect(screen.queryByText(DATE_OF_BIRTH_MISSING_MESSAGE)).not.toBeInTheDocument()
    expect(mockRegisterMutate).not.toHaveBeenCalled()
  })

  // Create account stays enabled whatever the fields hold; pressing it with
  // invalid fields shows every field's error and focuses the first of them.
  describe('invalid submit', () => {
    it('focuses Email, the first field, when every field is empty', async () => {
      const { user } = await renderSignupForm()
      const submit = screen.getByRole('button', { name: 'Create account' })
      expect(submit).toBeEnabled()

      await user.click(submit)

      await waitFor(() => {
        expect(screen.getByLabelText('Email')).toHaveFocus()
      })
      expect(screen.getAllByRole('alert')).toHaveLength(4)
      expect(screen.getByLabelText('Email')).toHaveAttribute('aria-invalid', 'true')
      const scroll = vi.mocked(Element.prototype.scrollIntoView).mock
      expect(scroll.contexts.at(-1)).toBe(screen.getByLabelText('Email'))
      expect(scroll.calls.at(-1)).toEqual([{ block: 'center' }])
      expect(screen.getByRole('button', { name: 'Create account' })).toBeEnabled()
      expect(mockRegisterMutate).not.toHaveBeenCalled()
    })

    it('focuses Password when a short password is the only invalid field', async () => {
      const { user } = await renderSignupForm()

      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'abc')
      await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
      await fillDateOfBirth(user)
      const submit = screen.getByRole('button', { name: 'Create account' })
      expect(submit).toBeEnabled()
      await user.click(submit)

      await waitFor(() => {
        expect(screen.getByLabelText('Password')).toHaveFocus()
      })
      expect(screen.getByText(/Password must be at least 12 characters/)).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Create account' })).toBeEnabled()
      expect(mockRegisterMutate).not.toHaveBeenCalled()
    })

    it('focuses Month when the date of birth is the only field left', async () => {
      const { user } = await renderSignupForm()

      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'validPassword123!')
      await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
      await user.click(screen.getByRole('button', { name: 'Create account' }))

      await waitFor(() => {
        expect(screen.getByLabelText('Month')).toHaveFocus()
      })
      expect(screen.getByRole('button', { name: 'Create account' })).toBeEnabled()
    })

    it('focuses the first part of the date in the error state', async () => {
      const { user } = await renderSignupForm()

      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'validPassword123!')
      await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
      await user.type(screen.getByLabelText('Month'), '2')
      await user.type(screen.getByLabelText('Day'), '30')
      await user.type(screen.getByLabelText('Year'), '2004')
      await user.click(screen.getByRole('button', { name: 'Create account' }))

      await waitFor(() => {
        expect(screen.getByLabelText('Day')).toHaveFocus()
      })
      expect(screen.getByText(DATE_OF_BIRTH_INVALID_MESSAGE)).toBeInTheDocument()
      expect(screen.getByLabelText('Day')).toHaveAttribute('aria-invalid', 'true')
      expect(screen.getByLabelText('Month')).toHaveAttribute('aria-invalid', 'false')
      expect(screen.getByLabelText('Year')).toHaveAttribute('aria-invalid', 'false')
      expect(mockRegisterMutate).not.toHaveBeenCalled()
    })

    it('focuses the terms checkbox when it is the first invalid field', async () => {
      const { user } = await renderSignupForm()

      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'validPassword123!')
      await fillDateOfBirth(user)
      await user.click(screen.getByRole('button', { name: 'Create account' }))

      await waitFor(() => {
        expect(screen.getByRole('checkbox', { name: TERMS_CHECKBOX })).toHaveFocus()
      })
    })

    // A second press while the errors from the first still show takes the
    // form's early exit, which reports the same invalid submit.
    it('focuses the first invalid field again on a second press', async () => {
      const { user } = await renderSignupForm()
      const submit = screen.getByRole('button', { name: 'Create account' })

      await user.click(submit)
      await waitFor(() => {
        expect(screen.getByLabelText('Email')).toHaveFocus()
      })

      await user.click(submit)

      await waitFor(() => {
        expect(screen.getByLabelText('Email')).toHaveFocus()
      })
      expect(document.activeElement).not.toBe(document.body)
      expect(mockRegisterMutate).not.toHaveBeenCalled()
    })

    // The page an arrival names reaches every way of signing up.
    it.each([
      ['returnTo=%2Fshows%2Fsome-band%3Fref%3Dx', '/shows/some-band'],
      ['tab=signup', '/'],
      ['', undefined],
    ])('hands the page of arrival "%s" to every sign-up', async (search, page) => {
      mockSearch = search
      onTestFinished(() => {
        mockSearch = ''
      })
      const { user } = await renderSignupForm()

      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'validPassword123!')
      await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
      await fillDateOfBirth(user)
      await user.click(screen.getByRole('button', { name: 'Create account' }))

      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))
      expect(mockRegisterMutate.mock.calls[0][0].promptingPage).toBe(page)
      expect(latestButtonProps(googleOAuthProps).promptingPage).toBe(page)
      expect(latestButtonProps(passkeySignupProps).promptingPage).toBe(page)
    })

    it('submits a valid form once', async () => {
      const { user } = await renderSignupForm()

      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'validPassword123!')
      await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
      await fillDateOfBirth(user)
      await user.click(screen.getByRole('button', { name: 'Create account' }))

      await waitFor(() => {
        expect(mockRegisterMutate).toHaveBeenCalledTimes(1)
      })
    })
  })

  it('takes down an earlier message when the form is submitted', async () => {
    const { user } = await renderSignupForm()
    act(() => {
      latestButtonProps(passkeySignupProps).onError('Failed to start passkey signup')
    })
    expect(screen.getByText('Failed to start passkey signup')).toBeInTheDocument()

    await user.type(screen.getByLabelText('Email'), 'test@example.com')
    await user.type(screen.getByLabelText('Password'), 'validPassword123!')
    await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
    await fillDateOfBirth(user)
    await user.click(screen.getByRole('button', { name: 'Create account' }))

    await waitFor(() => {
      expect(mockRegisterMutate).toHaveBeenCalledTimes(1)
    })
    expect(screen.queryByText('Failed to start passkey signup')).not.toBeInTheDocument()
  })

  // The alert is already up with another message when the sign-up is refused.
  it('brings the alert into view again when a refusal replaces its message', async () => {
    const { user, rerender } = await renderSignupForm()
    act(() => {
      latestButtonProps(passkeySignupProps).onError('Failed to start passkey signup')
    })
    const first = screen
      .getByText('Failed to start passkey signup')
      .closest('[role="alert"]')
    await user.click(screen.getByLabelText('Email'))
    vi.mocked(Element.prototype.scrollIntoView).mockClear()

    mockRegisterError = new Error('Email already registered')
    rerender()

    const alert = screen.getByText('Email already registered').closest('[role="alert"]')
    expect(alert).not.toBe(first)
    expect(vi.mocked(Element.prototype.scrollIntoView).mock.contexts[0]).toBe(alert)
  })

  // The alert announces itself, so focus stays on the control; the alert is
  // scrolled to first and the focused control after it, so the control
  // stays in view when both do not fit.
  it('brings a refused sign-up\'s alert into view and leaves focus on the field', async () => {
    const { user, rerender } = await renderSignupForm()
    const email = screen.getByLabelText('Email')
    await user.click(email)

    mockRegisterError = new Error('Email already registered')
    rerender()

    const alert = screen.getByText('Email already registered').closest('[role="alert"]')
    expect(alert).not.toBeNull()
    expect(vi.mocked(Element.prototype.scrollIntoView).mock.contexts).toEqual([alert, email])
    expect(vi.mocked(Element.prototype.scrollIntoView).mock.calls).toEqual([
      [{ block: 'nearest' }],
      [{ block: 'nearest' }],
    ])
    expect(email).toHaveFocus()
  })

  it('shows terms error on submit without checking terms', async () => {
    const { user } = await renderSignupForm()

    await user.type(screen.getByLabelText('Email'), 'test@example.com')
    await user.type(screen.getByLabelText('Password'), 'validPassword123!')
    await user.click(screen.getByRole('button', { name: 'Create account' }))

    await waitFor(() => {
      expect(screen.getByText(/You must agree to the Terms of Service/)).toBeInTheDocument()
    })
  })

  // Submit is blocked, and the mutation never fires, without a date of birth,
  // even with email, password, and terms all valid.
  it('asks for the date of birth and blocks submit without one', async () => {
    const { user } = await renderSignupForm()

    await user.type(screen.getByLabelText('Email'), 'test@example.com')
    await user.type(screen.getByLabelText('Password'), 'validPassword123!')
    await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
    await user.click(screen.getByRole('button', { name: 'Create account' }))

    await waitFor(() => {
      expect(screen.getByText(DATE_OF_BIRTH_MISSING_MESSAGE)).toBeInTheDocument()
    })
    expect(mockRegisterMutate).not.toHaveBeenCalled()
  })

  it('blocks a date that is in the future', async () => {
    const { user } = await renderSignupForm()

    await user.type(screen.getByLabelText('Email'), 'test@example.com')
    await user.type(screen.getByLabelText('Password'), 'validPassword123!')
    await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
    await user.type(screen.getByLabelText('Month'), '1')
    await user.type(screen.getByLabelText('Day'), '1')
    // Two years ahead: next year's January 1 is already today somewhere from
    // December 31 at 10:00 UTC.
    await user.type(screen.getByLabelText('Year'), String(new Date().getUTCFullYear() + 2))
    await user.click(screen.getByRole('button', { name: 'Create account' }))

    await waitFor(() => {
      expect(screen.getByText(DATE_OF_BIRTH_INVALID_MESSAGE)).toBeInTheDocument()
    })
    expect(screen.getByLabelText('Year')).toHaveFocus()
    expect(mockRegisterMutate).not.toHaveBeenCalled()
  })

  it('clears errors in real-time after failed submit', async () => {
    const { user } = await renderSignupForm()

    // Submit empty form to trigger errors (email + password + terms + date of birth)
    await user.click(screen.getByRole('button', { name: 'Create account' }))
    await waitFor(() => {
      expect(screen.getAllByRole('alert')).toHaveLength(4)
    })

    // Type valid email → email error clears
    await user.type(screen.getByLabelText('Email'), 'test@example.com')
    await waitFor(() => {
      expect(screen.queryByText(/Please enter a valid email address/)).not.toBeInTheDocument()
    })

    // Type valid password → password error clears
    await user.type(screen.getByLabelText('Password'), 'validPassword123!')
    await waitFor(() => {
      expect(screen.queryByText(/Password must be at least 12 characters/)).not.toBeInTheDocument()
    })

    // Check terms → terms error clears
    await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
    await waitFor(() => {
      expect(screen.queryByText(/You must agree to the Terms of Service/)).not.toBeInTheDocument()
    })

    // Fill the date of birth → its error clears
    await fillDateOfBirth(user)
    await waitFor(() => {
      expect(screen.queryByText(DATE_OF_BIRTH_MISSING_MESSAGE)).not.toBeInTheDocument()
    })
  })

  it('calls register mutation on valid submit', async () => {
    const { user } = await renderSignupForm()

    await user.type(screen.getByLabelText('Email'), 'test@example.com')
    await user.type(screen.getByLabelText('Password'), 'validPassword123!')
    await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
    await fillDateOfBirth(user)
    await user.click(screen.getByRole('button', { name: 'Create account' }))

    await waitFor(() => {
      expect(mockRegisterMutate).toHaveBeenCalledWith(
        {
          email: 'test@example.com',
          password: 'validPassword123!',
          terms_accepted: true,
          terms_version: CURRENT_TERMS_VERSION,
          privacy_version: CURRENT_PRIVACY_VERSION,
          date_of_birth: ADULT_DATE_OF_BIRTH.sent,
          signal: expect.any(AbortSignal),
          onRegistered: expect.any(Function),
        }
      )
    })
  })

  // PSY-1900: a successful signup no longer navigates. It swaps the card for
  // the check-your-inbox interstitial, which is the only place the new account
  // learns a verification email is already waiting.
  describe('post-signup handoff', () => {
    async function submitValidSignup() {
      const { user, rerender } = await renderSignupForm()

      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'validPassword123!')
      await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
      await fillDateOfBirth(user)
      await user.click(screen.getByRole('button', { name: 'Create account' }))

      await waitFor(() => {
        expect(mockRegisterMutate).toHaveBeenCalled()
      })

      return {
        rerender,
        callbacks: registerCallbacks,
        variables: mockRegisterMutate.mock.calls[0][0] as unknown,
      }
    }

    it('shows the interstitial for the registered address instead of navigating', async () => {
      const { callbacks, variables } = await submitValidSignup()

      act(() => {
        callbacks.onSuccess(
          { user: { id: '1', email: 'registered@example.com' } },
          variables
        )
      })

      expect(
        await screen.findByRole('heading', { name: 'Check your inbox.' })
      ).toBeInTheDocument()
      expect(screen.getByText('registered@example.com')).toBeInTheDocument()
      expect(mockPush).not.toHaveBeenCalled()
    })

    it('falls back to the submitted address when the response user has none', async () => {
      const { callbacks, variables } = await submitValidSignup()

      act(() => {
        callbacks.onSuccess({ user: { id: '1', email: '' } }, variables)
      })

      expect(
        await screen.findByRole('heading', { name: 'Check your inbox.' })
      ).toBeInTheDocument()
      expect(screen.getByText('test@example.com')).toBeInTheDocument()
    })

    // The redirect race this closes is real: `useRegister` awaits a full
    // profile refetch inside its own onSuccess, so the viewer is already
    // authenticated before this component's onSuccess ever runs. Claiming the
    // page at submit rather than at success is what keeps the redirect from
    // firing in that window.
    it('holds back the already-authenticated redirect while the request is in flight', async () => {
      const { rerender } = await submitValidSignup()

      // The session now exists, but the register callback has not run yet.
      mockAuthState = {
        setUser: vi.fn(),
        authStatus: 'authenticated',
      }
      act(() => {
        rerender()
      })

      await waitFor(() => {
        expect(mockRegisterMutate).toHaveBeenCalled()
      })
      expect(mockPush).not.toHaveBeenCalled()
    })

    it('releases the page back to the redirect when registration fails', async () => {
      const { callbacks, rerender } = await submitValidSignup()

      act(() => {
        callbacks.onError(new Error('Email already registered'))
      })
      mockAuthState = {
        setUser: vi.fn(),
        authStatus: 'authenticated',
      }
      act(() => {
        rerender()
      })

      await waitFor(() => {
        expect(mockPush).toHaveBeenCalledWith('/')
      })
    })

    // Documents pre-existing behavior rather than endorsing it: a `success`
    // response with no user leaves the form untouched with no error shown.
    // Worth fixing, but it predates the interstitial and is not this change.
    it('leaves the form in place when the response carries no user', async () => {
      const { callbacks, variables } = await submitValidSignup()

      act(() => {
        callbacks.onSuccess({ success: true }, variables)
      })

      expect(
        screen.queryByRole('heading', { name: 'Check your inbox.' })
      ).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Create account' })).toBeInTheDocument()
    })
  })

  it('shows email error on submit with syntactically invalid email', async () => {
    const { user } = await renderSignupForm()

    await user.type(screen.getByLabelText('Email'), 'not-an-email')
    await user.type(screen.getByLabelText('Password'), 'validPassword123!')
    await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
    await fillDateOfBirth(user)
    await user.click(screen.getByRole('button', { name: 'Create account' }))

    await waitFor(() => {
      expect(screen.getByText(/Please enter a valid email address/)).toBeInTheDocument()
    })
    expect(mockRegisterMutate).not.toHaveBeenCalled()
  })

  it('does not show duplicate error messages', async () => {
    const { user } = await renderSignupForm()

    await user.click(screen.getByRole('button', { name: 'Create account' }))

    await waitFor(() => {
      expect(screen.getAllByRole('alert').length).toBeGreaterThanOrEqual(1)
    })

    // Find the email error alert and verify it has no duplicated text
    const emailError = screen.getByText('Please enter a valid email address')
    expect(emailError.textContent).toBe('Please enter a valid email address')
  })

  // Every registration sends the versions GET /legal/versions publishes,
  // never the build constants, and a consent refusal of those versions is
  // retried once with versions read again past every cache.
  describe('consent versions', () => {
    const PUBLISHED = BUILD_VERSIONS_BODY
    const CONSENT_REFUSAL = new AuthError(
      'Please accept the Terms of Service and Privacy Policy before creating an account.',
      AuthErrorCode.TERMS_ACCEPTANCE_REQUIRED
    )

    async function submitFilledForm() {
      const { user, rerender } = await renderSignupForm()
      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'validPassword123!')
      await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
      await fillDateOfBirth(user)
      await user.click(screen.getByRole('button', { name: 'Create account' }))
      return { user, rerender }
    }

    // The form has one registration in flight at a time, and the callbacks it
    // hands `useRegister` settle that one, so they stand for the latest call's.
    function registerCall(index: number) {
      const [request] = mockRegisterMutate.mock.calls[index] as [
        { terms_version: string; privacy_version: string },
      ]
      return { request, callbacks: registerCallbacks }
    }

    it('registers once the route confirms this build\'s versions', async () => {
      const versions = publishInTurn(() => versionsBody(PUBLISHED))

      await submitFilledForm()

      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))
      expect(versions.reads()).toBeGreaterThan(0)
      expect(registerCall(0).request).toMatchObject({
        terms_version: CURRENT_TERMS_VERSION,
        privacy_version: CURRENT_PRIVACY_VERSION,
      })
      expect(screen.queryByText(CONSENT_VERSIONS_CHANGED)).not.toBeInTheDocument()
    })

    // Google is the same entry as on Sign in and gathers no consent here, so
    // it stays usable: the step after Google reads the versions itself.
    it('asks for a reload, and blocks every control that records consent, when the route publishes other versions', async () => {
      publishInTurn(() => versionsBody(NEWER_VERSIONS_BODY))
      const { user } = await renderSignupForm()

      expect(await screen.findByText(CONSENT_VERSIONS_CHANGED)).toBeInTheDocument()
      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'validPassword123!')
      await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
      await fillDateOfBirth(user)

      expect(screen.getByRole('button', { name: 'Create account' })).toBeDisabled()
      expect(latestButtonProps(googleOAuthProps)).not.toHaveProperty('disabled')
      expect(latestButtonProps(passkeySignupProps)).toMatchObject({ versionsChanged: true })
      expect(mockRegisterMutate).not.toHaveBeenCalled()
    })

    it('neither retries nor registers when the re-read after a refusal finds other versions', async () => {
      publishInTurn(() => versionsBody(PUBLISHED), () => versionsBody(NEWER_VERSIONS_BODY))
      await submitFilledForm()
      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))

      act(() => {
        registerCall(0).callbacks.onError(CONSENT_REFUSAL)
      })

      expect(await screen.findByText(CONSENT_VERSIONS_CHANGED)).toBeInTheDocument()
      expect(screen.queryByText(CONSENT_RETRY_NOTICE)).not.toBeInTheDocument()
      expect(screen.queryByText(CONSENT_VERSIONS_UNAVAILABLE)).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Create account' })).toBeDisabled()
      expect(mockRegisterMutate).toHaveBeenCalledTimes(1)
    })

    it('does not register, and says why, when the versions cannot be read', async () => {
      publishInTurn(unavailable)

      await submitFilledForm()

      expect(await screen.findByText(CONSENT_VERSIONS_UNAVAILABLE)).toBeInTheDocument()
      expect(mockRegisterMutate).not.toHaveBeenCalled()
    })

    it('retries once, with a notice, after a refusal of the published versions', async () => {
      const republished = deferred<Response>()
      const versions = publishInTurn(
        () => versionsBody(PUBLISHED),
        () => republished.promise
      )
      const { rerender } = await submitFilledForm()
      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))
      const readsBeforeRefusal = versions.reads()

      // The mutation reports the refusal, as the real one does.
      mockRegisterError = CONSENT_REFUSAL
      act(() => {
        registerCall(0).callbacks.onError(CONSENT_REFUSAL)
      })
      act(() => {
        rerender()
      })

      expect(await screen.findByText(CONSENT_RETRY_NOTICE)).toBeInTheDocument()
      expect(screen.queryByText(CONSENT_REFUSAL.message)).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: /Creating account/ })).toBeDisabled()
      await waitFor(() => expect(versions.reads()).toBe(readsBeforeRefusal + 1))

      republished.resolve(versionsBody(PUBLISHED))

      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(2))
      expect(registerCall(1).request).toMatchObject({
        terms_version: CURRENT_TERMS_VERSION,
        privacy_version: CURRENT_PRIVACY_VERSION,
      })
      // The notice ends once the retried request is out.
      await waitFor(() => {
        expect(screen.queryByText(CONSENT_RETRY_NOTICE)).not.toBeInTheDocument()
      })
    })

    it('drops a retry, and leaves the form usable, when the page is hidden during the re-read', async () => {
      const republished = deferred<Response>()
      publishInTurn(() => versionsBody(PUBLISHED), () => republished.promise)
      const user = userEvent.setup()
      const page = (mode: 'visible' | 'hidden') => (
        <Activity mode={mode}>
          <AuthPage />
        </Activity>
      )
      const rendered = renderWithProviders(page('visible'))
      await user.click(screen.getByRole('tab', { name: 'Create account' }))
      await user.type(screen.getByLabelText('Email'), 'test@example.com')
      await user.type(screen.getByLabelText('Password'), 'validPassword123!')
      await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
      await fillDateOfBirth(user)
      await user.click(screen.getByRole('button', { name: 'Create account' }))
      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))
      act(() => {
        registerCall(0).callbacks.onError(CONSENT_REFUSAL)
      })
      expect(await screen.findByText(CONSENT_RETRY_NOTICE)).toBeInTheDocument()

      rendered.rerender(page('hidden'))
      await act(async () => {
        republished.resolve(versionsBody(PUBLISHED))
      })
      rendered.rerender(page('visible'))
      // A shown page reopens on its arrival's tab.
      await user.click(screen.getByRole('tab', { name: 'Create account' }))

      expect(screen.queryByText(CONSENT_RETRY_NOTICE)).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Create account' })).toBeEnabled()
      expect(mockRegisterMutate).toHaveBeenCalledTimes(1)
    })

    it('shows only the latest of the form errors', async () => {
      publishInTurn(unavailable)
      await submitFilledForm()
      expect(await screen.findByText(CONSENT_VERSIONS_UNAVAILABLE)).toBeInTheDocument()

      // Submitting again with the versions readable clears it.
      publishInTurn(() => versionsBody(PUBLISHED))
      await userEvent.setup().click(screen.getByRole('button', { name: 'Create account' }))

      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))
      expect(screen.queryByText(CONSENT_VERSIONS_UNAVAILABLE)).not.toBeInTheDocument()
    })

    it('shows a second refusal instead of retrying again', async () => {
      publishInTurn(() => versionsBody(PUBLISHED), () => versionsBody(PUBLISHED))
      const { rerender } = await submitFilledForm()
      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))
      act(() => {
        registerCall(0).callbacks.onError(CONSENT_REFUSAL)
      })
      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(2))

      mockRegisterError = CONSENT_REFUSAL
      act(() => {
        registerCall(1).callbacks.onError(CONSENT_REFUSAL)
      })
      act(() => {
        rerender()
      })

      expect(await screen.findByText(CONSENT_REFUSAL.message)).toBeInTheDocument()
      expect(screen.queryByText(CONSENT_RETRY_NOTICE)).not.toBeInTheDocument()
      expect(mockRegisterMutate).toHaveBeenCalledTimes(2)
      expect(screen.getByRole('button', { name: 'Create account' })).toBeEnabled()
    })

    it('does not retry a refusal of anything other than consent', async () => {
      const versions = publishInTurn(() => versionsBody(PUBLISHED))
      await submitFilledForm()
      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))
      const readsBeforeRefusal = versions.reads()

      act(() => {
        registerCall(0).callbacks.onError(
          new AuthError('Email already registered', AuthErrorCode.USER_EXISTS)
        )
      })

      expect(screen.queryByText(CONSENT_RETRY_NOTICE)).not.toBeInTheDocument()
      expect(mockRegisterMutate).toHaveBeenCalledTimes(1)
      expect(versions.reads()).toBe(readsBeforeRefusal)
    })

    it('does not retry when the versions for the retry cannot be read', async () => {
      publishInTurn(() => versionsBody(PUBLISHED), unavailable)
      await submitFilledForm()
      await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))

      act(() => {
        registerCall(0).callbacks.onError(CONSENT_REFUSAL)
      })

      expect(await screen.findByText(CONSENT_VERSIONS_UNAVAILABLE)).toBeInTheDocument()
      expect(screen.queryByText(CONSENT_RETRY_NOTICE)).not.toBeInTheDocument()
      expect(mockRegisterMutate).toHaveBeenCalledTimes(1)
    })
  })
})

describe('Under-age refusal', () => {
  beforeEach(() => {
    mockPush.mockReset()
    mockRegisterMutate.mockReset()
    mockRegisterError = null
    passkeySignupProps.mockReset()
    mockAuthState = { setUser: vi.fn(), authStatus: 'anonymous' }
  })

  it('replaces the whole page with the refusal, heading focused, when registration is refused for its age', async () => {
    const { user } = await renderSignupForm()
    await user.type(screen.getByLabelText('Email'), 'test@example.com')
    await user.type(screen.getByLabelText('Password'), 'validPassword123!')
    await user.click(screen.getByRole('checkbox', { name: TERMS_CHECKBOX }))
    await fillDateOfBirth(user)
    await user.click(screen.getByRole('button', { name: 'Create account' }))
    await waitFor(() => expect(mockRegisterMutate).toHaveBeenCalledTimes(1))

    act(() => {
      registerCallbacks.onError(
        new AuthError(
          'Your account was not created. Psychic Homily accounts are for people 16 and over.',
          AuthErrorCode.AGE_CONFIRMATION_REQUIRED
        )
      )
    })

    const heading = await screen.findByRole('heading', { name: AGE_REFUSAL_HEADING, level: 1 })
    expect(heading).toHaveFocus()
    expect(screen.getByRole('link', { name: 'Browse upcoming shows' })).toHaveAttribute('href', '/shows')
    expect(screen.queryByRole('tab')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Email')).not.toBeInTheDocument()
    expect(mockRegisterMutate).toHaveBeenCalledTimes(1)
  })

  it('replaces the page when the passkey path reports the refusal', async () => {
    await renderSignupForm()

    act(() => {
      latestButtonProps(passkeySignupProps).onAgeRefused()
    })

    expect(await screen.findByRole('heading', { name: AGE_REFUSAL_HEADING })).toHaveFocus()
    expect(screen.queryByRole('tab')).not.toBeInTheDocument()
  })

  it('shows the refusal in place of the forms on Create account while the marker lasts, and leaves Sign in alone', async () => {
    server.use(
      http.get(`${TEST_API_BASE}/auth/oauth/pending-signup`, () =>
        HttpResponse.json({ status: 'age_refused' })
      )
    )
    const { user } = await renderSignupForm()

    // Under the page's own h1, so an h2.
    const heading = await screen.findByRole('heading', { name: AGE_REFUSAL_HEADING, level: 2 })
    // Not a reply to anything the viewer did on this page, so focus stays put.
    expect(heading).not.toHaveFocus()
    expect(screen.queryByLabelText('Email')).not.toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Date of birth' })).not.toBeInTheDocument()

    await user.click(screen.getByRole('tab', { name: 'Sign in' }))
    expect(await screen.findByLabelText('Email')).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: AGE_REFUSAL_HEADING })).not.toBeInTheDocument()
  })

  it('shows the forms when the marker read fails', async () => {
    let reads = 0
    server.use(
      http.get(`${TEST_API_BASE}/auth/oauth/pending-signup`, () => {
        reads++
        return HttpResponse.json({ message: 'unavailable' }, { status: 503 })
      })
    )
    await renderSignupForm()

    await waitFor(() => expect(reads).toBe(1))
    expect(screen.getByRole('group', { name: 'Date of birth' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: AGE_REFUSAL_HEADING })).not.toBeInTheDocument()
  })

  it('reads the marker only once Create account is shown', async () => {
    let reads = 0
    server.use(
      http.get(`${TEST_API_BASE}/auth/oauth/pending-signup`, () => {
        reads++
        return HttpResponse.json({ status: 'expired' })
      })
    )
    const user = userEvent.setup()
    renderWithProviders(<AuthPage />)
    await screen.findByLabelText('Email')
    // A pending read would have been sent by now; Sign in sends none.
    await new Promise(resolve => setTimeout(resolve, 50))
    expect(reads).toBe(0)

    await user.click(screen.getByRole('tab', { name: 'Create account' }))
    await waitFor(() => expect(reads).toBe(1))
  })

  it('shows the forms when the browser carries no marker', async () => {
    let reads = 0
    server.use(
      http.get(`${TEST_API_BASE}/auth/oauth/pending-signup`, () => {
        reads++
        return HttpResponse.json({ status: 'expired' })
      })
    )
    await renderSignupForm()

    await waitFor(() => expect(reads).toBe(1))
    expect(screen.getByRole('group', { name: 'Date of birth' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: AGE_REFUSAL_HEADING })).not.toBeInTheDocument()
  })
})
