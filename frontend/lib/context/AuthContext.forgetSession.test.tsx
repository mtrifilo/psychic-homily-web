import { act, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { API_ENDPOINTS } from '@/lib/api'
import { AuthError, AuthErrorCode } from '@/lib/errors'
import { clientWithAppDefaults } from '@/test/inflightOrdering'
import { AuthProvider, useAuthContext } from './AuthContext'

// The real profile query and cache: what makes a tab go on naming an account
// whose session the server has ended is how the two behave together.

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  }
})

const VIEWER = { id: '7', email: 'me@example.com', email_verified: true }
let signedIn: boolean

beforeEach(() => {
  signedIn = true
  mockApiRequest.mockReset()
  mockApiRequest.mockImplementation((url: string) => {
    if (!url.startsWith(API_ENDPOINTS.AUTH.PROFILE))
      return Promise.reject(new Error(`unexpected request: ${url}`))
    return signedIn
      ? Promise.resolve({ success: true, user: VIEWER })
      : Promise.reject(
          new AuthError('No session', AuthErrorCode.TOKEN_MISSING, {
            status: 401,
          })
        )
  })
})

describe('forgetSession', () => {
  it.each([
    ['signed in on this tab', true],
    ['known from the profile alone', false],
  ])('stops naming a viewer %s', async (_, claimed) => {
    const client = clientWithAppDefaults()
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>
        <AuthProvider>{children}</AuthProvider>
      </QueryClientProvider>
    )
    const { result } = renderHook(() => useAuthContext(), { wrapper })
    await waitFor(() =>
      expect(result.current.authStatus).toBe('authenticated')
    )
    // Repeated, because React may render once more for a state set to the value
    // it already has, and that would hide a missing render below.
    for (let i = 0; i < 3; i++)
      act(() => result.current.setUser(claimed ? VIEWER : null))
    client.setQueryData(['savedShows'], ['theirs'])
    const { forgetSession } = result.current

    signedIn = false
    act(() => forgetSession())

    expect(result.current.user).toBeNull()
    await waitFor(() => expect(result.current.authStatus).toBe('anonymous'))
    expect(client.getQueryData(['savedShows'])).toBeUndefined()
    expect(result.current.forgetSession).toBe(forgetSession)
  })
})
