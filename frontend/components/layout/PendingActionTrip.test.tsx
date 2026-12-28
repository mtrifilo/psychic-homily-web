import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, waitFor } from '@testing-library/react'
import { QueryClient } from '@tanstack/react-query'
import { AuthProvider, useAuthContext } from '@/lib/context/AuthContext'
import { AuthError, AuthErrorCode } from '@/lib/errors'
import {
  hasPendingAction,
  recordPendingAction,
  type GatedActionReference,
} from '@/lib/hooks/common/pendingGatedAction'
import { queryKeys } from '@/lib/queryClient'
import { createWrapperWithClient } from '@/test/utils'
import { PendingActionTrip } from './PendingActionTrip'

// With the real auth context and profile query: what is under test is the
// order in which their answers arrive.

let pathname = '/'
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  usePathname: () => pathname,
}))

const { apiRequest } = vi.hoisted(() => ({ apiRequest: vi.fn() }))
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))

const SAVE: GatedActionReference = {
  verb: 'save',
  entityType: 'show',
  entityId: 7,
  path: '/shows/quiet-meridian',
}
const VIEWER = { id: '42', email: 'viewer@test.local' }
const isStored = () => window.sessionStorage.length > 0
const expired = () =>
  new AuthError('No session', AuthErrorCode.TOKEN_EXPIRED, { status: 401 })

let auth: ReturnType<typeof useAuthContext>
function Page() {
  auth = useAuthContext()
  return <PendingActionTrip />
}

describe('PendingActionTrip after a session that expired in this tab', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    window.sessionStorage.clear()
  })

  /**
   * Presses Save with an expired session, signs in with a passkey, and arrives
   * back while the profile is still being read. Returns the answer to that
   * read.
   */
  async function returnBeforeTheProfile() {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    client.setQueryData(queryKeys.auth.profile, { success: true, user: VIEWER })
    apiRequest.mockRejectedValueOnce(expired())
    const Wrapper = createWrapperWithClient(client)
    const tree = () => (
      <Wrapper>
        <AuthProvider>
          <Page />
        </AuthProvider>
      </Wrapper>
    )
    pathname = SAVE.path
    const { rerender } = render(tree())
    await act(() => client.refetchQueries({ queryKey: queryKeys.auth.profile }))
    await waitFor(() => expect(auth.authStatus).toBe('anonymous'))

    recordPendingAction(SAVE, SAVE.path)
    pathname = '/auth'
    rerender(tree())

    const answer = Promise.withResolvers<unknown>()
    apiRequest.mockReturnValueOnce(answer.promise)
    await act(async () => {
      auth.setUser(VIEWER as Parameters<typeof auth.setUser>[0])
      void client.refetchQueries({ queryKey: queryKeys.auth.profile })
    })
    pathname = SAVE.path
    rerender(tree())
    await act(async () => {})
    expect(auth.authStatus).toBe('anonymous')
    expect(isStored()).toBe(true)
    return answer
  }

  it('keeps the action until the profile names the viewer', async () => {
    const answer = await returnBeforeTheProfile()
    answer.resolve({ success: true, user: VIEWER })

    await waitFor(() => expect(auth.authStatus).toBe('authenticated'))
    expect(hasPendingAction(SAVE)).toBe(true)
  })

  it('forgets it once the profile says there is no session', async () => {
    const answer = await returnBeforeTheProfile()
    answer.reject(expired())

    await waitFor(() => expect(isStored()).toBe(false))
    expect(auth.authStatus).toBe('anonymous')
  })
})
