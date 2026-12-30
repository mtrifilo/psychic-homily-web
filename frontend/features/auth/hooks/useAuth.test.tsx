import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, waitFor, act } from '@testing-library/react'
import { createWrapper, createWrapperWithClient, createTestQueryClient } from '@/test/utils'
import { ApiError, AuthErrorCode, AuthError } from '@/lib/errors'
import {
  followPendingAction,
  hasPendingAction,
  recordPendingAction,
} from '@/lib/hooks/common/pendingGatedAction'
import { queryKeys } from '@/lib/queryClient'
import { SESSION_CHANGE_MUTATION_KEY } from './useAuth'
import {
  refetchFailedProfileOnly,
  useCompletePasswordReset,
} from './useAuth'

// Create a mock for apiRequest that we can control
const mockApiRequest = vi.fn()
const mockRefreshViewerTierQueries = vi.fn()
const mockResetViewerTierQueries = vi.fn()

// Mock the api module
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  API_ENDPOINTS: {
    AUTH: {
      LOGIN: '/auth/login',
      LOGOUT: '/auth/logout',
      REGISTER: '/auth/register',
      PROFILE: '/auth/profile',
      REFRESH: '/auth/refresh',
      VERIFY_EMAIL_SEND: '/auth/verify-email/send',
      VERIFY_EMAIL_CONFIRM: '/auth/verify-email/confirm',
      CHANGE_PASSWORD: '/auth/change-password',
      SET_PASSWORD: '/auth/password',
      SIGN_OUT_EVERYWHERE_ELSE: '/auth/sessions/sign-out-everywhere-else',
      MAGIC_LINK_SEND: '/auth/magic-link/send',
      MAGIC_LINK_VERIFY: '/auth/magic-link/verify',
      DELETION_SUMMARY: '/auth/account/deletion-summary',
      DELETE_ACCOUNT: '/auth/account/delete',
      EXPORT_DATA: '/auth/account/export',
      OAUTH_ACCOUNTS: '/auth/oauth/accounts',
      OAUTH_UNLINK: (provider: string) =>
        `/auth/oauth/accounts/${provider}`,
      RECOVER_ACCOUNT: '/auth/recover-account',
      RECOVER_ACCOUNT_REQUEST: '/auth/recover-account/request',
      RECOVER_ACCOUNT_CONFIRM: '/auth/recover-account/confirm',
      CLI_TOKEN: '/auth/cli-token',
      PASSKEY_CREDENTIAL: (id: number) => `/auth/passkey/credentials/${id}`,
    },
    ADMIN: {
      TOKENS: {
        LIST: '/admin/tokens',
        CREATE: '/admin/tokens',
        REVOKE: (id: number) => `/admin/tokens/${id}`,
      },
    },
  },
  API_BASE_URL: 'http://localhost:8080',
}))

// Mock the auth logger
vi.mock('@/lib/utils/authLogger', () => ({
  authLogger: {
    debug: vi.fn(),
    info: vi.fn(),
    warn: vi.fn(),
    error: vi.fn(),
    loginAttempt: vi.fn(),
    loginSuccess: vi.fn(),
    loginFailed: vi.fn(),
    logout: vi.fn(),
    profileFetch: vi.fn(),
    tokenRefresh: vi.fn(),
  },
}))

const mockReleaseExpiredSessionLatch = vi.fn()
const mockRefetchSignedInProfile = vi.fn()
const mockForgetRevokedCalendarLink = vi.fn()

// The calendar caches' own refresh is covered in useCalendarFeed.test.tsx;
// here it is a spy so these tests can assert which actions fire it.
vi.mock('./useCalendarFeed', () => ({
  forgetRevokedCalendarLink: (...args: unknown[]) =>
    mockForgetRevokedCalendarLink(...args),
}))

// Mock queryClient module
vi.mock('@/lib/queryClient', () => ({
  queryKeys: {
    auth: {
      profile: ['auth', 'profile'],
    },
    passkeys: {
      credentials: ['passkeys', 'credentials'],
    },
  },
  refetchSignedInProfile: (...args: unknown[]) =>
    mockRefetchSignedInProfile(...args),
  // PSY-1857: every transition into an authenticated session drops the caches
  // whose payload depends on the viewer's privilege tier. Behaviour against
  // the real implementation is covered in viewerTierCache.test.tsx; here it is
  // a spy so these tests can assert it fired.
  refreshViewerTierQueries: (...args: unknown[]) =>
    mockRefreshViewerTierQueries(...args),
  resetViewerTierQueries: (...args: unknown[]) =>
    mockResetViewerTierQueries(...args),
  // PSY-1946: the profile query re-arms the expiry re-mask whenever it
  // resolves to a payload naming a viewer. The latch itself is covered in
  // queryClient.test.ts.
  releaseExpiredSessionLatch: (...args: unknown[]) =>
    mockReleaseExpiredSessionLatch(...args),
}))

// Import hooks after mocks are set up
import {
  useLogin,
  useRegister,
  useLogout,
  useProfile,
  useUpdateProfile,
  useRenewSession,
  useSendVerificationEmail,
  useConfirmVerification,
  useChangePassword,
  useSetPassword,
  useSignOutEverywhereElse,
  useSendMagicLink,
  useVerifyMagicLink,
  useDeleteAccount,
  useExportData,
  useOAuthAccounts,
  useUnlinkOAuthAccount,
  useRecoverAccount,
  useRequestAccountRecovery,
  useConfirmAccountRecovery,
  useDeletePasskey,
} from './useAuth'


describe('useAuth hooks', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockApiRequest.mockReset()
  })

  describe('useLogin', () => {
    it('calls login endpoint with credentials', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Login successful',
        user: { id: '1', email: 'test@example.com' },
      })

      const { result } = renderHook(() => useLogin(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          email: 'test@example.com',
          password: 'password123',
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/login',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            email: 'test@example.com',
            password: 'password123',
          }),
          credentials: 'include',
        })
      )
    })

    it('throws AuthError when login response is not successful', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Invalid credentials',
        error_code: 'INVALID_CREDENTIALS',
        request_id: 'req-123',
      })

      const { result } = renderHook(() => useLogin(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          email: 'test@example.com',
          password: 'wrong',
        })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))

      expect((result.current.error as Error).name).toBe('AuthError')
      expect((result.current.error as unknown as { code: string }).code).toBe(
        AuthErrorCode.INVALID_CREDENTIALS
      )
    })

    it('succeeds on successful login', async () => {
      const queryClient = createTestQueryClient()

      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Login successful',
        user: { id: '1', email: 'test@example.com' },
      })

      const { result } = renderHook(() => useLogin(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        result.current.mutate({
          email: 'test@example.com',
          password: 'password123',
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
    })

    it('drops the viewer-tier caches the previous viewer filled', async () => {
      mockApiRequest.mockResolvedValue({
        success: true,
        message: 'Login successful',
        user: { id: '1', email: 'test@example.com' },
      })

      const { result } = renderHook(() => useLogin(), {
        wrapper: createWrapperWithClient(createTestQueryClient()),
      })

      await act(async () => {
        result.current.mutate({
          email: 'test@example.com',
          password: 'password123',
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockRefreshViewerTierQueries).toHaveBeenCalled()
    })

    it('does not touch the viewer-tier caches when login fails', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Invalid credentials',
        error_code: AuthErrorCode.INVALID_CREDENTIALS,
      })

      const { result } = renderHook(() => useLogin(), {
        wrapper: createWrapperWithClient(createTestQueryClient()),
      })

      await act(async () => {
        result.current.mutate({
          email: 'test@example.com',
          password: 'wrong',
        })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(mockRefreshViewerTierQueries).not.toHaveBeenCalled()
    })
  })

  describe('useRegister', () => {
    const REGISTER_VARIABLES = {
      email: 'new@example.com',
      password: 'password123',
      terms_accepted: true,
      terms_version: '2026-01-31',
      privacy_version: '2026-02-15',
      date_of_birth: '1990-06-15',
    }

    it('calls register endpoint with credentials', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Registration successful',
        user: { id: '1', email: 'new@example.com' },
      })

      const { result } = renderHook(() => useRegister(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          email: 'new@example.com',
          password: 'password123',
          first_name: 'John',
          last_name: 'Doe',
          terms_accepted: true,
          terms_version: '2026-01-31',
          privacy_version: '2026-02-15',
          date_of_birth: '1990-06-15',
        })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/register',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            email: 'new@example.com',
            password: 'password123',
            first_name: 'John',
            last_name: 'Doe',
            terms_accepted: true,
            terms_version: '2026-01-31',
            privacy_version: '2026-02-15',
            date_of_birth: '1990-06-15',
          }),
        })
      )
    })

    it('sends the prompting page in the query and keeps it out of the body', async () => {
      mockApiRequest.mockResolvedValueOnce({ success: true, message: 'ok' })
      const { result } = renderHook(() => useRegister(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ ...REGISTER_VARIABLES, promptingPage: '/shows/some-band' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/register?returnTo=%2Fshows%2Fsome-band',
        expect.objectContaining({ body: JSON.stringify(REGISTER_VARIABLES) })
      )
    })

    it('reports an accepted registration before the profile refetch starts', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Registration successful',
        user: { id: '1', email: 'new@example.com' },
      })
      const queryClient = createTestQueryClient()
      const refetchQueries = vi.spyOn(queryClient, 'refetchQueries')
      let refetchesWhenRegistered: number | undefined
      const onRegistered = vi.fn(() => {
        refetchesWhenRegistered = refetchQueries.mock.calls.length
      })

      const { result } = renderHook(() => useRegister(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        result.current.mutate({ ...REGISTER_VARIABLES, onRegistered })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(onRegistered).toHaveBeenCalledTimes(1)
      expect(refetchesWhenRegistered).toBe(0)
      expect(refetchQueries).toHaveBeenCalledWith({ queryKey: ['auth', 'profile'] })
      const [, options] = mockApiRequest.mock.calls[0] as [string, RequestInit]
      expect(JSON.parse(options.body as string)).toEqual(REGISTER_VARIABLES)
    })

    it('does not report a refused registration as accepted', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Email already exists',
        error_code: 'USER_EXISTS',
      })
      const onRegistered = vi.fn()

      const { result } = renderHook(() => useRegister(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ ...REGISTER_VARIABLES, onRegistered })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(onRegistered).not.toHaveBeenCalled()
    })

    it('throws AuthError when registration fails', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Email already exists',
        error_code: 'USER_EXISTS',
      })

      const { result } = renderHook(() => useRegister(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          email: 'existing@example.com',
          password: 'password123',
          terms_accepted: true,
          terms_version: '2026-01-31',
          privacy_version: '2026-02-15',
          date_of_birth: '1990-06-15',
        })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))

      expect((result.current.error as Error).name).toBe('AuthError')
      expect((result.current.error as unknown as { code: string }).code).toBe(
        AuthErrorCode.USER_EXISTS
      )
    })

    it('hands the signal to the request and keeps it out of the body', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Registration successful',
        user: { id: '1', email: 'new@example.com' },
      })
      const controller = new AbortController()

      const { result } = renderHook(() => useRegister(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ ...REGISTER_VARIABLES, signal: controller.signal })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      const [, options] = mockApiRequest.mock.calls[0] as [string, RequestInit]
      expect(options.signal).toBe(controller.signal)
      expect(JSON.parse(options.body as string)).toEqual(REGISTER_VARIABLES)
    })

    it('fails an aborted registration with the generic message', async () => {
      const controller = new AbortController()
      mockApiRequest.mockImplementationOnce(() => {
        controller.abort()
        return Promise.reject(
          new DOMException('The operation was aborted.', 'AbortError')
        )
      })

      const { result } = renderHook(() => useRegister(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ ...REGISTER_VARIABLES, signal: controller.signal })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(result.current.error).toBeInstanceOf(AuthError)
      expect(result.current.error?.message).toBe('Registration failed')
    })

    it('passes through a failure that is not an abort', async () => {
      const controller = new AbortController()
      mockApiRequest.mockRejectedValueOnce(new TypeError('Failed to fetch'))

      const { result } = renderHook(() => useRegister(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ ...REGISTER_VARIABLES, signal: controller.signal })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(result.current.error).toBeInstanceOf(TypeError)
      expect(result.current.error?.message).toBe('Failed to fetch')
    })

    describe('the callbacks handed to the hook', () => {
      function registerThenUnmount(answer: Promise<unknown>) {
        mockApiRequest.mockReturnValueOnce(answer)
        const queryClient = createTestQueryClient()
        const refetchQueries = vi.spyOn(queryClient, 'refetchQueries')
        const events: string[] = []
        const callbacks = {
          onSuccess: vi.fn(() => {
            events.push(`onSuccess after ${refetchQueries.mock.calls.length} refetch`)
          }),
          onError: vi.fn<(error: Error) => void>(() => {
            events.push('onError')
          }),
          onSettled: vi.fn(() => {
            events.push('onSettled')
          }),
        }
        const { result, unmount } = renderHook(() => useRegister(callbacks), {
          wrapper: createWrapperWithClient(queryClient),
        })
        act(() => {
          result.current.mutate(REGISTER_VARIABLES)
        })
        unmount()
        return { callbacks, events }
      }

      it('still run on success once the caller has unmounted, after the profile refetch', async () => {
        const registered = {
          success: true,
          message: 'Registration successful',
          user: { id: '1', email: 'new@example.com' },
        }
        const { callbacks, events } = registerThenUnmount(Promise.resolve(registered))

        await waitFor(() => expect(callbacks.onSettled).toHaveBeenCalledTimes(1))
        expect(callbacks.onSuccess).toHaveBeenCalledWith(registered, REGISTER_VARIABLES)
        expect(events).toEqual(['onSuccess after 1 refetch', 'onSettled'])
      })

      it('still run for a success that carries no user, without a profile refetch', async () => {
        const answered = { success: true, message: 'Registration successful' }
        const { callbacks, events } = registerThenUnmount(Promise.resolve(answered))

        await waitFor(() => expect(callbacks.onSettled).toHaveBeenCalledTimes(1))
        expect(callbacks.onSuccess).toHaveBeenCalledWith(answered, REGISTER_VARIABLES)
        expect(events).toEqual(['onSuccess after 0 refetch', 'onSettled'])
      })

      it('still run on failure once the caller has unmounted', async () => {
        const failure = new TypeError('Failed to fetch')
        const { callbacks, events } = registerThenUnmount(Promise.reject(failure))

        await waitFor(() => expect(callbacks.onSettled).toHaveBeenCalledTimes(1))
        expect(callbacks.onError.mock.calls[0]?.[0]).toBe(failure)
        expect(events).toEqual(['onError', 'onSettled'])
      })
    })
  })

  describe('useLogout', () => {
    it('calls logout endpoint', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Logged out',
      })

      const { result } = renderHook(() => useLogout(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/logout',
        expect.objectContaining({
          method: 'POST',
          credentials: 'include',
        })
      )
    })

    // Pressed before this session, so the next account to sign in on this tab
    // must not have it done for them.
    it('forgets an action still waiting to be finished', async () => {
      const action = {
        verb: 'save',
        entityType: 'show',
        entityId: 7,
        path: '/shows/quiet-meridian',
      } as const
      recordPendingAction(action, action.path)
      followPendingAction('/auth', 'anonymous')
      expect(hasPendingAction(action)).toBe(true)
      mockApiRequest.mockResolvedValueOnce({ success: true, message: '' })
      const { result } = renderHook(() => useLogout(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate()
      })
      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(hasPendingAction(action)).toBe(false)
    })

    it('clears query cache on success', async () => {
      const queryClient = createTestQueryClient()
      const clearSpy = vi.spyOn(queryClient, 'clear')

      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Logged out',
      })

      const { result } = renderHook(() => useLogout(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(clearSpy).toHaveBeenCalled()
      // PSY-1857: the viewer-tier reset has to run BEFORE the clear, or it
      // matches an already-empty cache and never re-drives a mounted panel.
      expect(mockResetViewerTierQueries).toHaveBeenCalled()
      expect(
        mockResetViewerTierQueries.mock.invocationCallOrder[0]
      ).toBeLessThan(clearSpy.mock.invocationCallOrder[0])
    })

    it('clears query cache even on error', async () => {
      const queryClient = createTestQueryClient()
      const clearSpy = vi.spyOn(queryClient, 'clear')

      mockApiRequest.mockRejectedValueOnce(new Error('Network error'))

      const { result } = renderHook(() => useLogout(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isError).toBe(true))

      expect(clearSpy).toHaveBeenCalled()
    })
  })

  describe('useProfile', () => {
    it('fetches user profile', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        user: {
          id: '1',
          email: 'test@example.com',
          is_admin: true,
          email_verified: true,
        },
      })

      const { result } = renderHook(() => useProfile(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
    })

    it('exposes the full user object (preserves is_admin, email_verified, user_tier)', async () => {
      // The header reads `is_admin` to render the admin link, the
      // verification banner reads `email_verified`, and trust-tier badges
      // read `user_tier`. Locking the shape here surfaces any future
      // contract drift in one place.
      const payload = {
        success: true,
        message: 'ok',
        user: {
          id: '1',
          email: 'test@example.com',
          username: 'testuser',
          is_admin: true,
          email_verified: true,
          user_tier: 'trusted_contributor',
          created_at: '2024-01-01T00:00:00Z',
          updated_at: '2025-01-01T00:00:00Z',
        },
      }
      mockApiRequest.mockResolvedValueOnce(payload)

      const { result } = renderHook(() => useProfile(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data).toEqual(payload)
    })

    it('does NOT retry on token-expired errors (short-circuits to login)', async () => {
      // Retrying on TOKEN_EXPIRED would burn extra refresh attempts and
      // delay the redirect-to-login. The hook explicitly bails on
      // shouldRedirectToLogin.
      const tokenError = new AuthError(
        'Token expired',
        AuthErrorCode.TOKEN_EXPIRED,
        { status: 401 }
      )
      mockApiRequest.mockRejectedValue(tokenError)

      const { result } = renderHook(() => useProfile(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledTimes(1)
    })

    it('does NOT retry on 403 forbidden', async () => {
      const forbiddenError = new AuthError(
        'Forbidden',
        AuthErrorCode.UNAUTHORIZED,
        { status: 403 }
      )
      mockApiRequest.mockRejectedValue(forbiddenError)

      const { result } = renderHook(() => useProfile(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledTimes(1)
    })

    it('caches profile across remount (uses 5-minute staleTime)', async () => {
      // The profile is read from multiple places (header, gated buttons,
      // settings) — they should share a single cache entry, not each
      // trigger an independent fetch.
      const queryClient = createTestQueryClient()
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        user: { id: '1', email: 'a@b.c' },
      })

      const { result, unmount } = renderHook(() => useProfile(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledTimes(1)

      unmount()

      const { result: result2 } = renderHook(() => useProfile(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      // Cached — still 1 call.
      expect(result2.current.data).toEqual({
        success: true,
        user: { id: '1', email: 'a@b.c' },
      })
      expect(mockApiRequest).toHaveBeenCalledTimes(1)
    })
  })

  describe('useRenewSession', () => {
    it('calls refresh endpoint', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Token refreshed',
      })

      const { result } = renderHook(() => useRenewSession(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/refresh',
        expect.objectContaining({
          method: 'POST',
          credentials: 'include',
        })
      )
    })

    it('marks the cached profile as no longer due on success, without refetching', async () => {
      // The backend renews a cookie session in Set-Cookie only, so there is
      // nothing to store; the cached profile just stops asking. A refetch
      // would be one more request per returning viewer for no new data.
      const queryClient = createTestQueryClient()
      // Nothing observes the profile in a bare hook render, and the test
      // client collects unobserved queries at once; keep this one so the
      // hook's write can be read back.
      queryClient.setQueryDefaults(queryKeys.auth.profile, { gcTime: Infinity })
      queryClient.setQueryData(queryKeys.auth.profile, {
        success: true,
        message: 'Profile retrieved',
        user: { id: 1 },
        session_renewal_due: true,
      })
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Token refreshed',
      })

      const { result } = renderHook(() => useRenewSession(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(
        (queryClient.getQueryData(queryKeys.auth.profile) as { session_renewal_due?: boolean })
          .session_renewal_due
      ).toBe(false)
    })

    it('a sign-out waits for a renewal in flight and aborts it, so its cookie cannot be put back', async () => {
      // The renewal hangs until aborted; the logout answers at once.
      mockApiRequest.mockImplementationOnce(
        (_url, init) =>
          new Promise((_resolve, reject) => {
            init?.signal?.addEventListener('abort', () =>
              reject(Object.assign(new Error('aborted'), { name: 'AbortError' }))
            )
          })
      )
      mockApiRequest.mockResolvedValueOnce({ success: true, message: 'Logged out' })
      const queryClient = createTestQueryClient()
      const { result: renew } = renderHook(() => useRenewSession(), {
        wrapper: createWrapperWithClient(queryClient),
      })
      const { result: logout } = renderHook(() => useLogout(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      act(() => {
        renew.current.mutate()
      })
      await waitFor(() => expect(mockApiRequest).toHaveBeenCalledTimes(1))

      await act(async () => {
        logout.current.mutate()
      })

      await waitFor(() => expect(mockApiRequest).toHaveBeenCalledTimes(2))
      expect(mockApiRequest.mock.calls[1][0]).toBe('/auth/logout')
      // The abandoned renewal settles before the logout is sent, and reads as
      // "nothing renewed" rather than as a failure.
      await waitFor(() => expect(renew.current.isPending).toBe(false))
      expect(renew.current.isError).toBe(false)
      expect(renew.current.data).toEqual(expect.objectContaining({ success: false }))
    })

    // Every mutation that changes which session the browser holds aborts a
    // renewal in flight and sends its own request only after the renewal has
    // settled, so the renewal's cookie can never land after the change's.
    const sessionChanges: Array<[string, () => { mutate: (v: never) => void }, unknown]> = [
      ['useLogout', useLogout, undefined],
      ['useLogin', useLogin, { email: 'a@example.com', password: 'pw' }],
      ['useRegister', () => useRegister(), { email: 'a@example.com', password: 'pw' }],
      ['useConfirmVerification', useConfirmVerification, 'token'],
      ['useChangePassword', useChangePassword, { current_password: 'old', new_password: 'new' }],
      ['useSetPassword', useSetPassword, 'new-password'],
      ['useSignOutEverywhereElse', useSignOutEverywhereElse, undefined],
      ['useVerifyMagicLink', useVerifyMagicLink, 'token'],
      ['useCompletePasswordReset', useCompletePasswordReset, { token: 't', newPassword: 'new' }],
      ['useDeleteAccount', useDeleteAccount, { password: 'pw' }],
      ['useRecoverAccount', useRecoverAccount, { email: 'a@example.com', token: 't' }],
      ['useConfirmAccountRecovery', useConfirmAccountRecovery, 'token'],
    ]
    it.each(sessionChanges)(
      '%s waits for a renewal in flight and aborts it before its own request',
      async (_name, useHook, args) => {
        const order: string[] = []
        mockApiRequest.mockImplementation((url, init) => {
          if (url === '/auth/refresh') {
            return new Promise((_resolve, reject) => {
              init?.signal?.addEventListener('abort', () => {
                order.push('renewal aborted')
                // A real abort settles the request a tick later, as the body
                // read fails; the change must wait for that, not for the abort.
                setTimeout(() => {
                  order.push('renewal settled')
                  reject(Object.assign(new Error('aborted'), { name: 'AbortError' }))
                }, 0)
              })
            })
          }
          order.push(`request ${url}`)
          return Promise.resolve({ success: true, message: 'ok', user: { id: 1 } })
        })
        const queryClient = createTestQueryClient()
        const { result: renew } = renderHook(() => useRenewSession(), {
          wrapper: createWrapperWithClient(queryClient),
        })
        const { result: change } = renderHook(() => useHook(), {
          wrapper: createWrapperWithClient(queryClient),
        })

        act(() => {
          renew.current.mutate()
        })
        await waitFor(() => expect(mockApiRequest).toHaveBeenCalledWith('/auth/refresh', expect.anything()))

        await act(async () => {
          change.current.mutate(args as never)
        })

        await waitFor(() => expect(order.length).toBeGreaterThanOrEqual(3))
        expect(order.slice(0, 2)).toEqual(['renewal aborted', 'renewal settled'])
        expect(order[2]).toMatch(/^request /)
        expect(order[2]).not.toBe('request /auth/refresh')
        await waitFor(() => expect(renew.current.isPending).toBe(false))
        expect(renew.current.isError).toBe(false)
      }
    )

    it('does not start a renewal while a session change is in flight', async () => {
      const queryClient = createTestQueryClient()
      let finishChange!: () => void
      const change = queryClient.getMutationCache().build(queryClient, {
        mutationKey: [...SESSION_CHANGE_MUTATION_KEY, 'logout'],
        mutationFn: () => new Promise<void>(resolve => (finishChange = resolve)),
      })
      void change.execute(undefined)
      await waitFor(() =>
        expect(queryClient.isMutating({ mutationKey: SESSION_CHANGE_MUTATION_KEY })).toBe(1)
      )
      const { result } = renderHook(() => useRenewSession(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isPending).toBe(false))
      expect(result.current.data).toEqual(expect.objectContaining({ success: false }))
      expect(mockApiRequest).not.toHaveBeenCalled()
      finishChange()
    })

    it('a second renewal aborts one still hanging, so none is left untracked', async () => {
      const aborted: boolean[] = []
      mockApiRequest.mockImplementation(
        (_url, init) =>
          new Promise((resolve, reject) => {
            const index = aborted.push(false) - 1
            init?.signal?.addEventListener('abort', () => {
              aborted[index] = true
              reject(Object.assign(new Error('aborted'), { name: 'AbortError' }))
            })
            if (index === 1) resolve({ success: true, message: 'Token refreshed' })
          })
      )
      const queryClient = createTestQueryClient()
      const first = renderHook(() => useRenewSession(), { wrapper: createWrapperWithClient(queryClient) })
      const second = renderHook(() => useRenewSession(), { wrapper: createWrapperWithClient(queryClient) })

      act(() => {
        first.result.current.mutate()
      })
      await waitFor(() => expect(mockApiRequest).toHaveBeenCalledTimes(1))
      act(() => {
        second.result.current.mutate()
      })

      await waitFor(() => expect(second.result.current.isSuccess).toBe(true))
      expect(aborted[0]).toBe(true)
      await waitFor(() => expect(first.result.current.isPending).toBe(false))
      expect(first.result.current.data).toEqual(expect.objectContaining({ success: false }))
    })

    it('leaves the profile marked due on a 200 with success=false', async () => {
      // The backend can answer 200 with success=false; nothing was renewed,
      // so the next page load should ask again.
      const queryClient = createTestQueryClient()
      queryClient.setQueryDefaults(queryKeys.auth.profile, { gcTime: Infinity })
      const profile = { success: true, message: 'Profile retrieved', user: { id: 1 }, session_renewal_due: true }
      queryClient.setQueryData(queryKeys.auth.profile, profile)
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Refresh token expired',
        error_code: 'TOKEN_EXPIRED',
      })

      const { result } = renderHook(() => useRenewSession(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(queryClient.getQueryData(queryKeys.auth.profile)).toEqual(profile)
    })

    it('leaves the cache alone on refresh failure', async () => {
      // The session the viewer holds still works until it expires; wiping
      // the cache would read as a sign-out for a request that only renews.
      const queryClient = createTestQueryClient()
      const clearSpy = vi.spyOn(queryClient, 'clear')
      const profile = { success: true, message: 'Profile retrieved', user: { id: 1 }, session_renewal_due: true }
      queryClient.setQueryDefaults(queryKeys.auth.profile, { gcTime: Infinity })
      queryClient.setQueryData(queryKeys.auth.profile, profile)

      mockApiRequest.mockRejectedValueOnce(new Error('Refresh failed'))

      const { result } = renderHook(() => useRenewSession(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isError).toBe(true))

      expect(clearSpy).not.toHaveBeenCalled()
      expect(queryClient.getQueryData(queryKeys.auth.profile)).toEqual(profile)
    })

    it('surfaces refresh error to the caller', async () => {
      const error = new Error('Network error')
      mockApiRequest.mockRejectedValueOnce(error)

      const { result } = renderHook(() => useRenewSession(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(result.current.error).toBe(error)
    })
  })

  // `useIsAuthenticated` moved to ./useIsAuthenticated when it stopped
  // deriving auth from this module's profile query; its cells live in
  // ./useIsAuthenticated.test.tsx.

  describe('useSendVerificationEmail', () => {
    it('calls send verification endpoint', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Verification email sent',
      })

      const { result } = renderHook(() => useSendVerificationEmail(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/verify-email/send',
        expect.objectContaining({
          method: 'POST',
          credentials: 'include',
        })
      )
    })

    it('throws AuthError when sending fails', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Too many requests',
        error_code: 'VALIDATION_FAILED',
      })

      const { result } = renderHook(() => useSendVerificationEmail(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isError).toBe(true))

      expect((result.current.error as Error).name).toBe('AuthError')
    })
  })

  describe('useConfirmVerification', () => {
    it('calls confirm verification endpoint with token', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Email verified',
      })

      const { result } = renderHook(() => useConfirmVerification(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate('verification-token-123')
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/verify-email/confirm',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ token: 'verification-token-123' }),
          credentials: 'include',
        })
      )
    })

    it('throws AuthError when verification fails', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Invalid token',
        error_code: 'TOKEN_INVALID',
      })

      const { result } = renderHook(() => useConfirmVerification(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate('bad-token')
      })

      await waitFor(() => expect(result.current.isError).toBe(true))

      expect((result.current.error as Error).name).toBe('AuthError')
    })

    it('succeeds on successful verification', async () => {
      const queryClient = createTestQueryClient()

      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Email verified',
      })

      const { result } = renderHook(() => useConfirmVerification(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        result.current.mutate('valid-token')
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
    })
  })

  describe('useUpdateProfile', () => {
    it('calls PATCH /auth/profile with the update body', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Profile updated',
        user: { id: '1', email: 'a@b.c', username: 'newname' },
      })

      const { result } = renderHook(() => useUpdateProfile(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({ username: 'newname', bio: 'hi' })
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/profile',
        expect.objectContaining({
          method: 'PATCH',
          body: JSON.stringify({ username: 'newname', bio: 'hi' }),
        })
      )
    })

    it('throws AuthError when update fails', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Username taken',
        error_code: 'VALIDATION_FAILED',
      })

      const { result } = renderHook(() => useUpdateProfile(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ username: 'taken' })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect((result.current.error as Error).name).toBe('AuthError')
    })
  })

  describe('useSetPassword', () => {
    it('sends the new password and refetches the profile on success', async () => {
      mockApiRequest.mockResolvedValueOnce({ success: true, message: 'Password set' })

      const { result } = renderHook(() => useSetPassword(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync('a-new-strong-password-1!')
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/password',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ new_password: 'a-new-strong-password-1!' }),
          credentials: 'include',
        })
      )
      // The profile carries has_password, which picks the Settings card.
      expect(mockRefetchSignedInProfile).toHaveBeenCalledTimes(1)
    })

    it('rejects a refusal with an AuthError carrying its code, and refetches nothing', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'This account already has a password. Reload the page to change it.',
        error_code: 'PASSWORD_ALREADY_SET',
      })

      const { result } = renderHook(() => useSetPassword(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate('a-new-strong-password-1!')
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      const error = result.current.error as AuthError
      expect(error).toBeInstanceOf(AuthError)
      expect(error.code).toBe('PASSWORD_ALREADY_SET')
      expect(mockRefetchSignedInProfile).not.toHaveBeenCalled()
    })
  })

  describe('useSignOutEverywhereElse', () => {
    beforeEach(() => {
      mockForgetRevokedCalendarLink.mockReset()
    })

    it('posts with the session cookie and refreshes only the calendar caches on success', async () => {
      mockApiRequest.mockResolvedValueOnce({ success: true })

      const { result } = renderHook(() => useSignOutEverywhereElse(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync()
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/sessions/sign-out-everywhere-else',
        { method: 'POST', credentials: 'include' }
      )
      expect(mockRefetchSignedInProfile).not.toHaveBeenCalled()
      // The same step deletes the calendar link.
      expect(mockForgetRevokedCalendarLink).toHaveBeenCalledTimes(1)
    })

    it('rejects a 200 that does not report success', async () => {
      mockApiRequest.mockResolvedValueOnce({ success: false })

      const { result } = renderHook(() => useSignOutEverywhereElse(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(result.current.error).toBeInstanceOf(AuthError)
      expect(mockForgetRevokedCalendarLink).not.toHaveBeenCalled()
    })
  })

  describe('useChangePassword', () => {
    it('sends current + new password to the change-password endpoint', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Password changed',
      })

      const { result } = renderHook(() => useChangePassword(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({
          current_password: 'old123',
          new_password: 'new456',
        })
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/change-password',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({
            current_password: 'old123',
            new_password: 'new456',
          }),
        })
      )
    })

    it('lets a 429 through unwrapped, so the form can read status and retryAfter', async () => {
      // The settings form picks its throttle copy from `status` and
      // `retryAfter`. apiRequest rejects a 429 with those set (pinned in
      // lib/api.test.ts); this pins that the hook passes the rejection along
      // rather than rewrapping it the way it rewraps a success:false body.
      const throttled = new ApiError('Rate limit exceeded.', {
        status: 429,
        retryAfter: 60,
      })
      mockApiRequest.mockRejectedValueOnce(throttled)

      const { result } = renderHook(() => useChangePassword(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          current_password: 'old123',
          new_password: 'new456',
        })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      const error = result.current.error as Error & {
        status?: number
        retryAfter?: number
      }
      expect(error.status).toBe(429)
      expect(error.retryAfter).toBe(60)
    })

    it('throws AuthError when current password is wrong', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Current password incorrect',
        error_code: 'INVALID_CREDENTIALS',
      })

      const { result } = renderHook(() => useChangePassword(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({
          current_password: 'wrong',
          new_password: 'new456',
        })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect((result.current.error as unknown as { code: string }).code).toBe(
        AuthErrorCode.INVALID_CREDENTIALS
      )
    })
  })

  describe('useSendMagicLink', () => {
    it('calls the magic-link send endpoint with email', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'If eligible, sent',
      })

      const { result } = renderHook(() => useSendMagicLink(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({ email: 'test@example.com' })
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/magic-link/send',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ email: 'test@example.com' }),
        })
      )
    })

    // The destination goes out as return_to; the fallback, like no
    // destination at all, sends { email } alone.
    it.each([
      ['a deep page', '/library?tab=shows', { email: 'test@example.com', return_to: '/library?tab=shows' }],
      ['the fallback', '/', { email: 'test@example.com' }],
      ['no destination', undefined, { email: 'test@example.com' }],
    ])('sends the destination for %s', async (_name, returnTo, body) => {
      mockApiRequest.mockResolvedValueOnce({ success: true, message: 'If eligible, sent' })

      const { result } = renderHook(() => useSendMagicLink(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({ email: 'test@example.com', returnTo })
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/magic-link/send',
        expect.objectContaining({ method: 'POST', body: JSON.stringify(body) })
      )
    })

    const statusError = (status: number) => new ApiError(`HTTP ${status}`, { status })

    // A backend whose send has no return_to field refuses the body with 422;
    // the link is then asked for without the destination.
    it('asks again without the destination when the backend refuses it with 422', async () => {
      mockApiRequest
        .mockRejectedValueOnce(statusError(422))
        .mockResolvedValueOnce({ success: true, message: 'If eligible, sent' })

      const { result } = renderHook(() => useSendMagicLink(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({ email: 'test@example.com', returnTo: '/library' })
      })

      expect(mockApiRequest).toHaveBeenCalledTimes(2)
      expect(mockApiRequest.mock.calls[0][1]).toEqual(
        expect.objectContaining({ body: JSON.stringify({ email: 'test@example.com', return_to: '/library' }) })
      )
      expect(mockApiRequest.mock.calls[1][1]).toEqual(
        expect.objectContaining({ body: JSON.stringify({ email: 'test@example.com' }) })
      )
      await waitFor(() => expect(result.current.data?.success).toBe(true))
    })

    it.each([
      ['a 422 for a request without a destination', 422, undefined],
      ['a 500 for a request with a destination', 500, '/library'],
    ])('does not ask again for %s', async (_name, status, returnTo) => {
      mockApiRequest.mockRejectedValueOnce(statusError(status))

      const { result } = renderHook(() => useSendMagicLink(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await expect(
          result.current.mutateAsync({ email: 'test@example.com', returnTo })
        ).rejects.toThrow(`HTTP ${status}`)
      })

      expect(mockApiRequest).toHaveBeenCalledTimes(1)
    })

    it('does NOT throw on success=false (enumeration-safe path)', async () => {
      // The backend returns 200 with success=false on cases like
      // EMAIL_NOT_VERIFIED to avoid leaking which addresses exist. The
      // hook must propagate this as a normal mutation result, not as
      // an error — UI inspects `data.error_code`.
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Email not verified',
        error_code: 'EMAIL_NOT_VERIFIED',
      })

      const { result } = renderHook(() => useSendMagicLink(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({ email: 'test@example.com' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data?.success).toBe(false)
      expect(result.current.data?.error_code).toBe('EMAIL_NOT_VERIFIED')
      expect(result.current.isError).toBe(false)
    })
  })

  describe('useVerifyMagicLink', () => {
    it('calls verify endpoint with token', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Logged in',
        user: { id: '1', email: 'a@b.c' },
      })

      const { result } = renderHook(() => useVerifyMagicLink(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync('magic-token-123')
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/magic-link/verify',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ token: 'magic-token-123' }),
        })
      )
    })

    it('throws AuthError on invalid/expired token', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Invalid or expired magic link',
        error_code: 'TOKEN_EXPIRED',
      })

      const { result } = renderHook(() => useVerifyMagicLink(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate('bad-token')
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect((result.current.error as Error).name).toBe('AuthError')
    })

    // The magic-link page decides its card from the refusal's code.
    it('carries the refusal code on the AuthError it throws', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Server copy for the recoverable refusal',
        error_code: 'ACCOUNT_RECOVERABLE',
      })

      const { result } = renderHook(() => useVerifyMagicLink(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate('token-for-a-deleted-account')
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(result.current.error).toMatchObject({
        code: 'ACCOUNT_RECOVERABLE',
        status: 401,
      })
    })
  })

  describe('useDeleteAccount', () => {
    it('sends password (and optional reason) to delete endpoint', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Account scheduled for deletion',
        deletion_date: '2026-06-01',
        grace_period_days: 7,
      })

      const { result } = renderHook(() => useDeleteAccount(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({
          account_id: 7,
          password: 'pw',
          reason: 'no longer needed',
        })
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/account/delete',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ account_id: 7, password: 'pw', reason: 'no longer needed' }),
        })
      )
    })

    it('clears query cache on successful deletion', async () => {
      const queryClient = createTestQueryClient()
      const clearSpy = vi.spyOn(queryClient, 'clear')

      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Account scheduled for deletion',
      })

      const { result } = renderHook(() => useDeleteAccount(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        await result.current.mutateAsync({ account_id: 7, password: 'pw' })
      })

      expect(clearSpy).toHaveBeenCalled()
    })

    it('throws AuthError on wrong password', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Incorrect password',
        error_code: 'INVALID_CREDENTIALS',
      })

      const { result } = renderHook(() => useDeleteAccount(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ account_id: 7, password: 'wrong' })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect((result.current.error as unknown as { code: string }).code).toBe(
        AuthErrorCode.INVALID_CREDENTIALS
      )
    })

    it('lets a 429 through unwrapped, so the dialog can read status and retryAfter', async () => {
      // The deletion dialog picks its throttle copy from `status` and
      // `retryAfter`. apiRequest rejects a 429 with those set (pinned in
      // lib/api.test.ts); this pins that the hook passes the rejection along
      // rather than rewrapping it the way it rewraps a success:false body.
      const throttled = new ApiError('Rate limit exceeded.', {
        status: 429,
        retryAfter: 60,
      })
      mockApiRequest.mockRejectedValueOnce(throttled)

      const { result } = renderHook(() => useDeleteAccount(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ account_id: 7, password: 'wrong' })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      const error = result.current.error as Error & {
        status?: number
        retryAfter?: number
      }
      expect(error.status).toBe(429)
      expect(error.retryAfter).toBe(60)
    })
  })

  describe('useExportData', () => {
    // The export document exactly as GET /auth/account/export serves it for a
    // seeded user: the raw document with no response envelope.
    const capturedExportDocument = {
      exported_at: '2026-09-23T19:59:29.50212Z',
      export_version: '1.0',
      profile: {
        id: 2,
        email: 'e2e-user-1@test.local',
        first_name: 'Test',
        last_name: 'User 1',
        email_verified: true,
        account_created_at: '2026-09-23T14:59:05.622876-05:00',
        last_updated_at: '2026-09-23T14:59:29.423923-05:00',
      },
      submitted_shows: [
        {
          show_id: 65,
          title: 'E2E My Submitted Show (e2e-user-1@test.local)',
          event_date: '2026-12-17T14:01:06.08237-06:00',
          status: 'approved',
          submitted_at: '2026-09-23T14:59:06.08237-05:00',
          venue: 'The Rebel Lounge',
          city: 'Phoenix',
          artists: ['Calexico'],
        },
      ],
    }

    it('resolves with the export document, which carries no success field', async () => {
      mockApiRequest.mockResolvedValueOnce(capturedExportDocument)

      const { result } = renderHook(() => useExportData(), {
        wrapper: createWrapper(),
      })

      let returned: unknown
      await act(async () => {
        returned = await result.current.mutateAsync()
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/account/export',
        expect.objectContaining({ method: 'GET' })
      )
      expect(returned).toEqual(capturedExportDocument)
      expect(returned).not.toHaveProperty('success')
      await waitFor(() => expect(result.current.isSuccess).toBe(true))
    })

    it.each([
      [
        // The handler's inline sad-path body, byte for byte: an HTTP 200
        // that carries an error instead of the document.
        'the handler inline error body',
        { success: false, error: 'unauthorized', message: 'User not found in context' },
        'User not found in context',
      ],
      [
        'a success envelope without the document',
        { success: true, message: 'Export ready' },
        'Failed to export data',
      ],
      ['a JSON null body', null, 'Failed to export data'],
      ['a 204 with no body', undefined, 'Failed to export data'],
    ])('throws AuthError on %s', async (_label, body, expectedMessage) => {
      mockApiRequest.mockResolvedValueOnce(body)

      const { result } = renderHook(() => useExportData(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      const error = result.current.error as AuthError
      expect(error).toBeInstanceOf(AuthError)
      expect(error.message).toBe(expectedMessage)
      expect(error.code).toBe(AuthErrorCode.UNKNOWN)
    })

    it('propagates the request error when the export fails with a 5xx', async () => {
      const serviceError = new ApiError('Service unavailable', {
        status: 503,
      })
      mockApiRequest.mockRejectedValueOnce(serviceError)

      const { result } = renderHook(() => useExportData(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate()
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(result.current.error).toBe(serviceError)
    })
  })

  describe('useOAuthAccounts (SSO state on page load)', () => {
    it('fetches connected OAuth accounts', async () => {
      // PSY-700 specifically called out "SSO state on page load" as a
      // critical behavior to cover. useOAuthAccounts is the GET that
      // populates the "Linked accounts" panel on settings — silent
      // failures here mean the user can't tell whether Google/GitHub
      // is actually linked.
      const response = {
        success: true,
        accounts: [
          {
            provider: 'google',
            email: 'test@gmail.com',
            connected_at: '2024-01-01T00:00:00Z',
          },
        ],
      }
      mockApiRequest.mockResolvedValueOnce(response)

      const { result } = renderHook(() => useOAuthAccounts(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/oauth/accounts',
        expect.objectContaining({ method: 'GET', credentials: 'include' })
      )
      expect(result.current.data).toEqual(response)
    })

    it('exposes the full list of connected providers', async () => {
      const response = {
        success: true,
        accounts: [
          { provider: 'google', connected_at: '2024-01-01T00:00:00Z' },
          { provider: 'github', connected_at: '2024-02-01T00:00:00Z' },
        ],
      }
      mockApiRequest.mockResolvedValueOnce(response)

      const { result } = renderHook(() => useOAuthAccounts(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data?.accounts).toHaveLength(2)
      expect(result.current.data?.accounts[0].provider).toBe('google')
      expect(result.current.data?.accounts[1].provider).toBe('github')
    })

    it('returns empty accounts array when no SSO is linked', async () => {
      mockApiRequest.mockResolvedValueOnce({ success: true, accounts: [] })

      const { result } = renderHook(() => useOAuthAccounts(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data?.accounts).toEqual([])
    })

    it('surfaces 401 errors (so the settings page can prompt re-login)', async () => {
      const error = new Error('Unauthorized')
      Object.assign(error, { status: 401 })
      mockApiRequest.mockRejectedValueOnce(error)

      const { result } = renderHook(() => useOAuthAccounts(), {
        wrapper: createWrapper(),
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(result.current.data).toBeUndefined()
    })
  })

  describe('useDeletePasskey', () => {
    it.each([
      ['succeeds', { success: true, message: 'Deleted' }],
      ['is refused', { success: false, message: 'Failed to delete passkey' }],
    ])('refetches the profile, which carries the passkey count, when the delete %s', async (_label, answer) => {
      mockApiRequest.mockResolvedValueOnce(answer)

      const { result } = renderHook(() => useDeletePasskey(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync(5).catch(() => {})
      })

      await waitFor(() => expect(mockRefetchSignedInProfile).toHaveBeenCalledTimes(1))
    })
  })

  describe('useUnlinkOAuthAccount', () => {
    it('calls DELETE on the provider-specific unlink endpoint', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Unlinked',
      })

      const { result } = renderHook(() => useUnlinkOAuthAccount(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync('google')
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/oauth/accounts/google',
        expect.objectContaining({ method: 'DELETE' })
      )
    })

    it('invalidates the oauth-accounts query on success', async () => {
      const queryClient = createTestQueryClient()
      const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')

      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Unlinked',
      })

      const { result } = renderHook(() => useUnlinkOAuthAccount(), {
        wrapper: createWrapperWithClient(queryClient),
      })

      await act(async () => {
        await result.current.mutateAsync('github')
      })

      expect(invalidateSpy).toHaveBeenCalledWith({
        queryKey: ['auth', 'oauth-accounts'],
      })
    })

    it('throws AuthError if unlink fails', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Cannot unlink — no other auth method',
      })

      const { result } = renderHook(() => useUnlinkOAuthAccount(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate('google')
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect((result.current.error as Error).name).toBe('AuthError')
    })
  })

  describe('useRecoverAccount', () => {
    it('calls recover endpoint with email + password', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Account recovered',
        user: { id: '1', email: 'a@b.c' },
      })

      const { result } = renderHook(() => useRecoverAccount(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({
          email: 'a@b.c',
          password: 'pw',
        })
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/recover-account',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ email: 'a@b.c', password: 'pw' }),
        })
      )
    })

    it('throws AuthError when recovery fails', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Account not eligible for recovery',
      })

      const { result } = renderHook(() => useRecoverAccount(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate({ email: 'a@b.c', password: 'pw' })
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
    })
  })

  describe('useRequestAccountRecovery (enumeration-safe)', () => {
    it('does NOT throw on success=false (enumeration-safe acknowledgement)', async () => {
      // Backend always returns a generic "if eligible, sent" body — the
      // hook must propagate it as success so the UI shows the same
      // neutral message regardless of account state.
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'If your account is eligible, an email was sent.',
      })

      const { result } = renderHook(() => useRequestAccountRecovery(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({ email: 'a@b.c' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.isError).toBe(false)
      expect(result.current.data?.message).toBe(
        'If your account is eligible, an email was sent.'
      )
    })

    it('returns the generic acknowledgement on success=true', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'If your account is eligible, an email was sent.',
      })

      const { result } = renderHook(() => useRequestAccountRecovery(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync({ email: 'a@b.c' })
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/recover-account/request',
        expect.objectContaining({ method: 'POST' })
      )
    })
  })

  describe('useConfirmAccountRecovery', () => {
    it('calls confirm endpoint with token', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: true,
        message: 'Recovered',
        user: { id: '1', email: 'a@b.c' },
      })

      const { result } = renderHook(() => useConfirmAccountRecovery(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        await result.current.mutateAsync('recovery-token-xyz')
      })

      expect(mockApiRequest).toHaveBeenCalledWith(
        '/auth/recover-account/confirm',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify({ token: 'recovery-token-xyz' }),
        })
      )
    })

    it('throws AuthError on invalid token', async () => {
      mockApiRequest.mockResolvedValueOnce({
        success: false,
        message: 'Invalid token',
      })

      const { result } = renderHook(() => useConfirmAccountRecovery(), {
        wrapper: createWrapper(),
      })

      await act(async () => {
        result.current.mutate('bad-token')
      })

      await waitFor(() => expect(result.current.isError).toBe(true))
      expect((result.current.error as Error).name).toBe('AuthError')
    })
  })

  // PSY-700 lists "multi-tab sync via BroadcastChannel" as a scenario to
  // cover. As of this PR there is NO BroadcastChannel implementation in
  // features/auth, frontend/lib, or anywhere else in the app code (only
  // node_modules). The auth flow today is driven by HTTP-only cookies +
  // TanStack Query — sibling tabs see updates on their next refetch
  // (window-focus refetch in dev; staleTime expiry otherwise). There is
  // nothing testable to assert here without first building the sync
  // mechanism, which is out of scope for a test-strengthening ticket.
  // Filing this as a documented gap; if a BroadcastChannel-based sync
  // ships later, the new code should land with its own tests.
})

// The profile query's recovery gate. It runs on both focus and reconnect, so a
// wrong answer either strands a viewer as unresolved (never true) or hammers a
// rate-limited endpoint during an incident (always true). Neither shows up in a
// component test.
describe('refetchFailedProfileOnly', () => {
  const errored = (errorUpdatedAt: number) => ({
    state: { status: 'error', errorUpdatedAt },
  })

  it('does not refetch a healthy query, matching the production default', () => {
    expect(
      refetchFailedProfileOnly({ state: { status: 'success', errorUpdatedAt: 0 } })
    ).toBe(false)
    expect(
      refetchFailedProfileOnly({ state: { status: 'pending', errorUpdatedAt: 0 } })
    ).toBe(false)
  })

  it('does not refetch an error younger than the floor', () => {
    expect(refetchFailedProfileOnly(errored(Date.now()))).toBe(false)
    expect(refetchFailedProfileOnly(errored(Date.now() - 5_000))).toBe(false)
  })

  it('refetches an error older than the floor', () => {
    expect(refetchFailedProfileOnly(errored(Date.now() - 31_000))).toBe(true)
  })
})
