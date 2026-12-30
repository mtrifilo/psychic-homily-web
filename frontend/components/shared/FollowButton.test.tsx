import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createWrapper } from '@/test/utils'
import { deferred } from '@/test/inflightOrdering'

const mockPush = vi.fn()
const mockFollowMutate = vi.fn()
const mockUnfollowMutate = vi.fn()
// Single source of truth for the mocked auth state, mirroring the real
// AuthContext's invariant that `isAuthenticated` is DERIVED from `authStatus`.
// Driving both from one variable is what keeps these tests from asserting
// against a viewer that cannot exist (e.g. authenticated-but-anonymous), while
// still letting a test reproduce the one combination that matters here:
// 'pending', where a signed-in viewer legitimately reads isAuthenticated=false.
let mockAuthStatus: 'pending' | 'authenticated' | 'anonymous' = 'authenticated'
let mockFollowStatusData:
  | { follower_count: number; is_following: boolean }
  | undefined

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: mockPush }),
  usePathname: () => '/artists/test-artist',
}))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({
    authStatus: mockAuthStatus,
    isAuthenticated: mockAuthStatus === 'authenticated',
    user: mockAuthStatus === 'authenticated' ? { id: 42 } : null,
  }),
}))

// Hoist `mockApiRequest` so the `@/lib/api` mock below can reference it
// without TDZ issues when the partial-mock factory runs.
const { mockApiRequest } = vi.hoisted(() => ({
  mockApiRequest: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  }
})

// Two strategies live in this file:
// 1. Most tests fully mock `@/lib/hooks/common/useFollow` so they can drive the
//    UI directly via state setters. Fast, hermetic.
// 2. The "optimistic-update + rollback" suite uses the REAL hook against a
//    fresh QueryClient seeded with cached follow status, and intercepts only
//    the network layer via `mockApiRequest`. That's the only level at which
//    the optimistic-then-rollback behavior actually flows through the
//    component, so it's the only level where the assertion is meaningful.
const useMockedFollowHooks = vi.hoisted(() => ({ value: true }))
// Records the last useFollowStatus invocation so tests can assert the
// component's fetch-gating (the bracket variant must pass enabled=false for
// SETTLED-anonymous viewers, and enabled=true while auth is still pending).
const followStatusCall = vi.hoisted(() => ({
  last: undefined as undefined | { entityType: string; enabled: boolean },
}))

vi.mock('@/lib/hooks/common/useFollow', async () => {
  const actual = await vi.importActual<
    typeof import('@/lib/hooks/common/useFollow')
  >('@/lib/hooks/common/useFollow')
  return {
    ...actual,
    useFollowStatus: (entityType: string, entityId: number, enabled = true) => {
      followStatusCall.last = { entityType, enabled }
      // Model the REAL hook, in the two places the obvious mock lied.
      //
      // 1. `data` is returned whether or not the query is enabled. A disabled
      //    TanStack v5 observer does not clear its key; it reports whatever is
      //    cached there. Returning `undefined` when disabled made the
      //    anonymous-skip tests assert the mock's behavior instead of the
      //    component's, and hid the case where a cached entry is painted.
      // 2. `isLoading` is DERIVED, not stipulated. It is true exactly when an
      //    enabled query has no data yet, which is the real chain the
      //    pending-window safety argument depends on. Letting a test set it by
      //    hand meant `expect(bracket).toBeDisabled()` proved only "the mock
      //    said loading", so the bracket could ship enabled to a signed-in,
      //    profile-pending viewer with the suite fully green.
      return useMockedFollowHooks.value
        ? {
            data: mockFollowStatusData,
            isLoading: enabled && mockFollowStatusData === undefined,
          }
        : actual.useFollowStatus(entityType, entityId, enabled)
    },
    useFollow: () =>
      useMockedFollowHooks.value
        ? { mutate: mockFollowMutate, isPending: false }
        : actual.useFollow(),
    useUnfollow: () =>
      useMockedFollowHooks.value
        ? { mutate: mockUnfollowMutate, isPending: false }
        : actual.useUnfollow(),
  }
})

import { FollowButton } from './FollowButton'

describe('FollowButton', () => {
  beforeEach(() => {
    window.sessionStorage.clear()
    window.history.replaceState({}, '', '/')
    vi.clearAllMocks()
    useMockedFollowHooks.value = true
    mockAuthStatus = 'authenticated'
    mockFollowStatusData = { follower_count: 10, is_following: false }
  })

  it('renders "Follow" text in non-compact mode when not following', () => {
    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    expect(screen.getByText('Follow')).toBeInTheDocument()
  })

  it('renders "Following" text when following', () => {
    mockFollowStatusData = { follower_count: 10, is_following: true }

    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    expect(screen.getByText('Following')).toBeInTheDocument()
  })

  it('renders follower count when > 0', () => {
    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    expect(screen.getByText('10')).toBeInTheDocument()
  })

  it('calls follow.mutate when clicking while not following', async () => {
    const user = userEvent.setup()
    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    await user.click(screen.getByRole('button'))
    expect(mockFollowMutate).toHaveBeenCalledWith({
      entityType: 'artists',
      entityId: 1,
    })
  })

  it('calls unfollow.mutate when clicking while following', async () => {
    const user = userEvent.setup()
    mockFollowStatusData = { follower_count: 10, is_following: true }

    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    await user.click(screen.getByRole('button'))
    expect(mockUnfollowMutate).toHaveBeenCalledWith({
      entityType: 'artists',
      entityId: 1,
    })
  })

  it('redirects to /auth when not authenticated', async () => {
    const user = userEvent.setup()
    mockAuthStatus = 'anonymous'
    window.history.replaceState({}, '', '/?window=all_time')

    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    await user.click(screen.getByRole('button'))
    expect(mockPush).toHaveBeenCalledWith(
      '/auth?returnTo=%2Fartists%2Ftest-artist%3Fwindow%3Dall_time&intent=follow'
    )
    expect(mockFollowMutate).not.toHaveBeenCalled()
  })

  // The click only routes to /auth, so a slow or failing count must not hold it.
  it('is usable signed out while the follow status is still loading', async () => {
    const user = userEvent.setup()
    mockAuthStatus = 'anonymous'
    mockFollowStatusData = undefined

    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    const button = screen.getByRole('button', { name: 'Follow' })
    expect(button).toBeEnabled()
    await user.click(button)
    expect(mockPush).toHaveBeenCalledWith(expect.stringMatching(/^\/auth\?/))
  })

  it('uses followData prop over fetched data', () => {
    mockFollowStatusData = { follower_count: 10, is_following: false }

    render(
      <FollowButton
        entityType="artists"
        entityId={1}
        entityName="Calexico"
        followData={{ follower_count: 42, is_following: true }}
      />,
      { wrapper: createWrapper() }
    )

    expect(screen.getByText('42')).toBeInTheDocument()
    expect(screen.getByText('Following')).toBeInTheDocument()
  })

  it('renders compact mode with aria-label', () => {
    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" compact />, {
      wrapper: createWrapper(),
    })

    const button = screen.getByRole('button', { name: 'Follow' })
    expect(button).toBeInTheDocument()
  })

  it('renders loading spinner when status is loading and no followData', () => {
    mockFollowStatusData = undefined

    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    // In non-compact mode, should show "Follow" text with a spinner
    expect(screen.getByText('Follow')).toBeInTheDocument()
  })

  // The name and the caller's sizing must hold from the loading state on, or
  // the control changes size when the status lands.
  it('keeps the subject and className through every not-following state', () => {
    mockFollowStatusData = undefined
    const ui = (
      <FollowButton entityType="scenes" entityId="chicago-il" entityName="Chicago, IL" subject="Chicago" className="h-11" />
    )
    const { rerender } = render(ui, { wrapper: createWrapper() })
    const button = () => screen.getByRole('button', { name: 'Follow Chicago' })
    expect(button()).toBeDisabled()
    expect(button()).toHaveClass('h-11')

    mockFollowStatusData = { follower_count: 0, is_following: false }
    rerender(
      <FollowButton entityType="scenes" entityId="chicago-il" entityName="Chicago, IL" subject="Chicago" className="h-11" />
    )
    expect(button()).toBeEnabled()
    expect(button()).toHaveClass('h-11')
  })

  it('shows only "Following" once followed, and still names the subject', () => {
    mockFollowStatusData = { follower_count: 0, is_following: true }

    render(
      <FollowButton entityType="scenes" entityId="chicago-il" entityName="Chicago, IL" subject="Chicago" />,
      { wrapper: createWrapper() }
    )

    expect(screen.getByRole('button', { name: 'Following Chicago' })).toBeInTheDocument()
    expect(screen.getByText('Chicago')).toHaveClass('sr-only')
  })

  it('does not show loading spinner when followData is provided', () => {
    mockFollowStatusData = undefined

    render(
      <FollowButton
        entityType="artists"
        entityId={1}
        entityName="Calexico"
        followData={{ follower_count: 5, is_following: false }}
      />,
      { wrapper: createWrapper() }
    )

    expect(screen.getByText('Follow')).toBeInTheDocument()
    expect(screen.getByText('5')).toBeInTheDocument()
  })

  it('shows the Unfollow affordance on hover while following', async () => {
    const user = userEvent.setup()
    mockFollowStatusData = { follower_count: 10, is_following: true }

    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    // Before hover — "Following" label.
    expect(screen.getByText('Following')).toBeInTheDocument()
    expect(screen.queryByText('Unfollow')).not.toBeInTheDocument()

    // On hover — the same button flips to "Unfollow" + destructive variant.
    await user.hover(screen.getByRole('button'))
    expect(await screen.findByText('Unfollow')).toBeInTheDocument()
    expect(screen.queryByText('Following')).not.toBeInTheDocument()

    // Unhover — back to "Following".
    await user.unhover(screen.getByRole('button'))
    expect(await screen.findByText('Following')).toBeInTheDocument()
  })

  it('keeps the subject for screen readers only while the mouse is over it', async () => {
    const user = userEvent.setup()
    mockFollowStatusData = { follower_count: 0, is_following: true }
    render(<FollowButton entityType="scenes" entityId="chicago-il" entityName="Chicago, IL" subject="Chicago" />, {
      wrapper: createWrapper(),
    })

    await user.hover(screen.getByRole('button'))

    expect(screen.getByRole('button', { name: 'Unfollow Chicago' })).toBeInTheDocument()
    expect(screen.getByText('Chicago')).toHaveClass('sr-only')
  })

  it('still says "Following" after a tap, which never leaves the button', async () => {
    const user = userEvent.setup()
    mockFollowStatusData = { follower_count: 0, is_following: true }
    render(<FollowButton entityType="artists" entityId={1} entityName="Calexico" />, { wrapper: createWrapper() })

    await user.pointer({ keys: '[TouchA]', target: screen.getByRole('button') })

    expect(screen.getByText('Following')).toBeInTheDocument()
  })
})

describe('FollowButton — bracket variant (PSY-641)', () => {
  beforeEach(() => {
    window.sessionStorage.clear()
    vi.clearAllMocks()
    useMockedFollowHooks.value = true
    mockAuthStatus = 'authenticated'
    mockFollowStatusData = { follower_count: 10, is_following: false }
  })

  it('renders [Follow] as a bracket link when not following', () => {
    render(
      <FollowButton entityType="artists" entityId={1} entityName="Calexico" variant="bracket" />,
      { wrapper: createWrapper() }
    )
    const btn = screen.getByRole('button', { name: 'Follow' })
    expect(btn).toBeInTheDocument()
    expect(btn).not.toHaveAttribute('aria-pressed')
  })

  it('renders [Following] with aria-pressed when following', () => {
    mockFollowStatusData = { follower_count: 10, is_following: true }
    render(
      <FollowButton entityType="artists" entityId={1} entityName="Calexico" variant="bracket" />,
      { wrapper: createWrapper() }
    )
    const btn = screen.getByRole('button', { name: 'Following' })
    expect(btn).toHaveAttribute('aria-pressed', 'true')
  })

  it('calls follow mutation when the bracket link is clicked', async () => {
    const user = userEvent.setup()
    render(
      <FollowButton entityType="artists" entityId={1} entityName="Calexico" variant="bracket" />,
      { wrapper: createWrapper() }
    )
    await user.click(screen.getByRole('button', { name: 'Follow' }))
    expect(mockFollowMutate).toHaveBeenCalledWith({
      entityType: 'artists',
      entityId: 1,
    })
  })

  it('renders a disabled [Follow] while follow status is loading', () => {
    mockFollowStatusData = undefined
    render(
      <FollowButton entityType="artists" entityId={1} entityName="Calexico" variant="bracket" />,
      { wrapper: createWrapper() }
    )
    expect(screen.getByRole('button', { name: 'Follow' })).toBeDisabled()
  })

  // The show page's venue module renders [Follow venue] so the bracket
  // cannot be read as following the show; the followed state shows
  // [Following] and keeps the subject in its accessible name.
  it('names the subject in both bracket states and shows it in the first', () => {
    const { rerender } = render(
      <FollowButton
        entityType="venues"
        entityId={1}
        entityName="Calexico"
        variant="bracket"
        subject="venue"
      />,
      { wrapper: createWrapper() }
    )
    expect(
      screen.getByRole('button', { name: 'Follow venue' })
    ).toBeInTheDocument()

    mockFollowStatusData = { follower_count: 10, is_following: true }
    rerender(
      <FollowButton
        entityType="venues"
        entityId={1}
        entityName="Calexico"
        variant="bracket"
        subject="venue"
      />
    )
    expect(
      screen.getByRole('button', { name: 'Following venue' })
    ).toHaveTextContent(/^\[Following\]$/)
  })

  // ── Anonymous fetch skip + the window it must not touch (PSY-1867) ──
  //
  // The pin below is the PSY-1686 pin, kept at its INTENT rather than its
  // original literal. What PSY-1686 proved unsafe was a skip predicated on
  // `isAuthenticated`/`isLoading`: both read false for a signed-in viewer
  // whose profile has not landed, so the skip fires in that window and ships
  // an enabled bracket whose replayed pre-hydration click bounces an
  // already-logged-in user to /auth. The naive skip is still forbidden, and
  // this test still fails if it is reintroduced — because the naive predicate
  // cannot tell 'pending' from 'anonymous', and here they must differ.

  it('keeps the status fetch enabled, and the bracket DISABLED, while auth is unsettled', () => {
    // The exact trap window: signed in, profile still in flight, so
    // `isAuthenticated` reads false. A skip gated on that would fire here.
    mockAuthStatus = 'pending'
    mockFollowStatusData = undefined

    render(
      <FollowButton entityType="venues" entityId={1} entityName="Calexico" variant="bracket" />,
      { wrapper: createWrapper() }
    )

    expect(followStatusCall.last?.enabled).toBe(true)
    expect(screen.getByRole('button', { name: 'Follow' })).toBeDisabled()
  })

  // The actual guarantee, asserted directly instead of through a proxy.
  //
  // This test was wrong twice in opposite directions, which is worth recording
  // because both failures looked like passes. Version one clicked a DISABLED
  // bracket; React suppresses onClick there, so the handler never ran and the
  // assertions merely restated `toBeDisabled()`. Version two supplied
  // `followData` to get an enabled bracket, but the render gate added in the
  // same commit returns early on 'pending' regardless of `followData`. Same
  // tautology, new disguise.
  //
  // What settled it is that the guarantee itself changed: 'pending' is now part
  // of `isDisabled`, so NO variant renders an actionable control while auth is
  // unsettled. `handleClick`'s own pending guard is therefore unreachable by
  // construction and kept only as defence in depth. So this asserts the
  // property that is actually true and load-bearing, across both variants, rather than
  // reaching for a handler the component correctly refuses to wire up.
  it.each(['bracket', undefined] as const)(
    'never presents an actionable control while auth is unsettled (variant=%s)',
    variant => {
      mockAuthStatus = 'pending'

      render(
        <FollowButton
          entityType="venues"
          entityId={1}
          entityName="Calexico"
          variant={variant}
          followData={{ follower_count: 3, is_following: false }}
        />,
        { wrapper: createWrapper() }
      )

      const control = screen.getByRole('button', { name: /Follow/ })
      expect(control).toBeDisabled()
      // fireEvent, not userEvent: a raw dispatch is what `consumePendingReplay`
      // does, so it is the closer analogue of a replayed click, and unlike
      // userEvent it is not stopped by `pointer-events: none`.
      fireEvent.click(control)

      expect(mockPush).not.toHaveBeenCalled()
      expect(mockFollowMutate).not.toHaveBeenCalled()
    }
  )

  // AC2: "no enabled bracket ever ships while the viewer's auth state is
  // unsettled", including down the `followData` path, which the fetch gate
  // never touches. On the charts pages `useBatchFollowStatus` gets an empty id
  // list while auth is pending, so it is disabled, its `isLoading` is false,
  // and the caller passes a truthy zeroed fallback. That combination shipped an
  // enabled bracket in exactly the window this ticket exists to protect.
  it('renders the bracket DISABLED while auth is unsettled even when followData is supplied', () => {
    mockAuthStatus = 'pending'

    render(
      <FollowButton
        entityType="venues"
        entityId={1}
        entityName="Calexico"
        variant="bracket"
        followData={{ follower_count: 0, is_following: false }}
      />,
      { wrapper: createWrapper() }
    )

    expect(screen.getByRole('button', { name: 'Follow' })).toBeDisabled()
  })

  // A disabled TanStack observer still reports whatever is CACHED under its
  // key, so the skip reads a cache it does not refresh. That is safe only
  // because `useFollowStatus` keeps the viewer-less key to anonymous data (it
  // refuses to fetch while auth is 'pending', which is the window in which a
  // signed-in viewer would otherwise write their own state to it). This pins
  // the read side of that contract: cached data is used, not discarded.
  it('paints a cached anonymous-key entry without re-fetching', () => {
    mockAuthStatus = 'anonymous'
    mockFollowStatusData = { follower_count: 7, is_following: false }

    render(
      <FollowButton entityType="venues" entityId={1} entityName="Calexico" variant="bracket" />,
      { wrapper: createWrapper() }
    )

    expect(followStatusCall.last?.enabled).toBe(false)
    const bracket = screen.getByRole('button', { name: 'Follow' })
    expect(bracket).toBeEnabled()
    // The bracket paints no count in either direction.
    expect(screen.queryByText('7')).toBeNull()
  })

  it('skips the status fetch for a SETTLED anonymous viewer', () => {
    mockAuthStatus = 'anonymous'

    render(
      <FollowButton entityType="venues" entityId={1} entityName="Calexico" variant="bracket" />,
      { wrapper: createWrapper() }
    )

    expect(followStatusCall.last?.enabled).toBe(false)
  })

  it('renders an ENABLED bracket for a settled anonymous viewer that routes to /auth', async () => {
    const user = userEvent.setup()
    mockAuthStatus = 'anonymous'
    window.history.replaceState({}, '', '/')

    render(
      <FollowButton entityType="venues" entityId={1} entityName="Calexico" variant="bracket" />,
      { wrapper: createWrapper() }
    )

    const bracket = screen.getByRole('button', { name: 'Follow' })
    expect(bracket).toBeEnabled()

    await user.click(bracket)
    expect(mockPush).toHaveBeenCalledWith(
      '/auth?returnTo=%2Fartists%2Ftest-artist&intent=follow'
    )
    expect(mockFollowMutate).not.toHaveBeenCalled()
  })

  // The skip is bracket-only, and deliberately so: the BUTTON variants paint
  // the follower count, which is public and which an anonymous viewer sees.
  // Widening the skip to them would silently blank that count.
  it('still fetches for a settled anonymous viewer on the button variant', () => {
    mockAuthStatus = 'anonymous'

    render(<FollowButton entityType="venues" entityId={1} entityName="Calexico" />, {
      wrapper: createWrapper(),
    })

    expect(followStatusCall.last?.enabled).toBe(true)
    expect(screen.getByText('10')).toBeInTheDocument()
  })

  // Actually loops the three states, rather than naming them and exercising
  // one. The enabled-ness deliberately differs by state, and asserting that
  // difference is the point: only 'pending' may withhold the control.
  it.each([
    ['authenticated', false],
    ['anonymous', false],
    ['pending', true],
  ] as const)(
    'skips the fetch when followData is supplied (authStatus=%s), and disables the bracket only while unsettled',
    (status, expectDisabled) => {
      mockAuthStatus = status

      render(
        <FollowButton
          entityType="venues"
          entityId={1}
          entityName="Calexico"
          variant="bracket"
          followData={{ follower_count: 3, is_following: true }}
        />,
        { wrapper: createWrapper() }
      )

      expect(followStatusCall.last?.enabled).toBe(false)

      // While unsettled the label falls back to the neutral one: showing
      // "Following" would assert a relationship we cannot attribute to a
      // viewer we have not identified.
      const bracket = screen.getByRole('button', {
        name: expectDisabled ? 'Follow' : 'Following',
      })
      if (expectDisabled) {
        expect(bracket).toBeDisabled()
      } else {
        expect(bracket).toBeEnabled()
      }
    }
  )
})

// ── Optimistic update + rollback (real hooks, network mocked) ───────
//
// The optimistic-update + rollback contract lives in the `useFollow` /
// `useUnfollow` hooks (see their `onMutate` / `onError`). The component
// is a thin consumer that reads `useFollowStatus`'s cache. To prove the
// follower count *flips first*, then *rolls back on error*, we need the
// real hooks against a shared QueryClient. We mock ONLY the network
// (`apiRequest`) — and we hold the request open with a deferred promise
// so the optimistic UI is observable BEFORE the mutation resolves.
//
// The Wave 3 false-coverage failure mode this guards against: asserting
// only the POST-success UI state means the test passes even if the
// optimistic-update path was deleted. We assert the optimistic state
// while the mutation is still in-flight to lock that in.
describe('FollowButton — optimistic update + rollback (real hooks)', () => {
  // queryKeys.follows.entity(entityType, entityId) — mirrors lib/queryClient
  // (kept inline so this test isn't load-bearing on internal key shape).
  const ENTITY_TYPE = 'artists'
  const ENTITY_ID = 7
  const FOLLOW_KEY = ['follows', ENTITY_TYPE, 42, ENTITY_ID]

  function makeClient() {
    return new QueryClient({
      defaultOptions: {
        queries: { retry: false, gcTime: Infinity, staleTime: Infinity },
        mutations: { retry: false },
      },
    })
  }

  function Wrapper({
    client,
    children,
  }: {
    client: QueryClient
    children: React.ReactNode
  }) {
    return <QueryClientProvider client={client}>{children}</QueryClientProvider>
  }

  beforeEach(() => {
    window.sessionStorage.clear()
    vi.clearAllMocks()
    useMockedFollowHooks.value = false
    mockAuthStatus = 'authenticated'
    mockApiRequest.mockReset()
  })

  // The real `useFollowStatus` query hits `apiRequest(GET …/follow/followers/…)`.
  // We don't want the optimistic-update tests to depend on a network round-trip,
  // so we satisfy the GET from the seeded cache value (mockApiRequest returns
  // it) and reserve a separate mock implementation for the mutation call.
  function mockGetThenMutation(
    cached: { follower_count: number; is_following: boolean },
    mutationCall: ReturnType<typeof deferred>
  ) {
    mockApiRequest.mockImplementation(
      (_endpoint: string, init?: RequestInit) => {
        const method = init?.method ?? 'GET'
        if (method === 'GET') return Promise.resolve(cached)
        // The follow / unfollow POST / DELETE both go through this branch.
        return mutationCall.promise
      }
    )
  }

  // We use the `compact` variant because its `aria-label` toggles cleanly
  // on `isFollowing` ("Follow" ↔ "Unfollow"), with no hover-state coupling
  // that would change the rendered text when userEvent.click implicitly
  // moves the pointer over the button. The non-compact display swaps
  // "Following" ↔ "Unfollow" on `onMouseEnter`, and userEvent.click fires
  // pointerEnter alongside the click — so a non-compact assertion of
  // "Following" right after click would race the hover-induced "Unfollow"
  // and flake. compact keeps the assertion focused on the actual state
  // change (the follower count + the aria-label).

  it('shows optimistic +1 follower count BEFORE follow mutation resolves, then keeps it on success', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    // Seed the follow-status cache so the optimistic-update path has a
    // base snapshot to bump from. The component will also receive the
    // same value if `useFollowStatus` queries against this key.
    const initial = { follower_count: 10, is_following: false }
    client.setQueryData(FOLLOW_KEY, initial)

    // Hold the POST open so the optimistic state is observable BEFORE
    // the mutation resolves.
    const inFlight = deferred()
    mockGetThenMutation(initial, inFlight)

    render(
      <Wrapper client={client}>
        <FollowButton entityType={ENTITY_TYPE} entityId={ENTITY_ID} entityName="Calexico" compact />
      </Wrapper>
    )

    expect(await screen.findByText('10')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Follow' })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Follow' }))

    // OPTIMISTIC: count flips to 11 + the button's aria-label flips to
    // "Unfollow" (the compact-variant label for is_following=true) BEFORE
    // the network request resolves.
    expect(await screen.findByText('11')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Unfollow' })).toBeInTheDocument()

    // Resolve the mutation so any pending promises settle cleanly. The
    // success path is exercised; the test's load-bearing assertion is
    // the optimistic state ABOVE this line (asserted with a still-pending
    // network request).
    inFlight.resolve({ success: true, message: 'ok' })
  })

  it('rolls back follower count when the follow mutation REJECTS', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    const initial = { follower_count: 10, is_following: false }
    client.setQueryData(FOLLOW_KEY, initial)

    const inFlight = deferred()
    mockGetThenMutation(initial, inFlight)
    // Silence the expected rejection log; we WANT the mutation to fail.
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})

    render(
      <Wrapper client={client}>
        <FollowButton entityType={ENTITY_TYPE} entityId={ENTITY_ID} entityName="Calexico" compact />
      </Wrapper>
    )

    expect(await screen.findByText('10')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Follow' }))

    // OPTIMISTIC flip first.
    expect(await screen.findByText('11')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Unfollow' })).toBeInTheDocument()

    // Reject — onError rolls the cache back to the snapshot.
    inFlight.reject(new Error('500 boom'))

    // ROLLBACK: count returns to 10 and aria-label flips back to "Follow".
    await waitFor(() => {
      expect(screen.getByText('10')).toBeInTheDocument()
    })
    expect(screen.getByRole('button', { name: 'Follow' })).toBeInTheDocument()

    errorSpy.mockRestore()
  })

  it('rolls back follower count when the unfollow mutation REJECTS', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    // Seed as already following with 11 followers.
    const initial = { follower_count: 11, is_following: true }
    client.setQueryData(FOLLOW_KEY, initial)

    const inFlight = deferred()
    mockGetThenMutation(initial, inFlight)
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})

    render(
      <Wrapper client={client}>
        <FollowButton entityType={ENTITY_TYPE} entityId={ENTITY_ID} entityName="Calexico" compact />
      </Wrapper>
    )

    expect(
      await screen.findByRole('button', { name: 'Unfollow' })
    ).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Unfollow' }))

    // OPTIMISTIC: drops to 10 + aria-label flips to "Follow".
    expect(await screen.findByText('10')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Follow' })).toBeInTheDocument()

    // Reject — rollback.
    inFlight.reject(new Error('409 conflict'))

    await waitFor(() => {
      expect(screen.getByText('11')).toBeInTheDocument()
    })
    expect(screen.getByRole('button', { name: 'Unfollow' })).toBeInTheDocument()

    errorSpy.mockRestore()
  })
})
