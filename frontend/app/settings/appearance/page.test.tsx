import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import AppearanceSettingsPage from './page'
import { NAV_MODE_ATTRIBUTE } from '@/lib/nav-mode'
import { resetNavMode } from '@/test/navMode'

// next/navigation: redirect() for the auth gate, mocked non-throwing so a
// gated render can still be asserted on.
const mockRedirect = vi.fn()
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  usePathname: () => '/settings/appearance',
  redirect: (url: string) => mockRedirect(url),
}))

// AuthContext: mutable so each test sets the auth/loading state and the saved
// nav_mode the switch seeds from.
let mockAuthState: {
  authStatus: 'pending' | 'anonymous' | 'authenticated'
  user: { nav_mode?: string } | null
  isLoading?: boolean
}
vi.mock('@/lib/context/AuthContext', async () => {
  const { deriveMockAuthSignals } = await import('@/test/authFixture')
  return { useAuthContext: () => deriveMockAuthSignals(mockAuthState) }
})

const mockMutateAsync = vi.fn()
let mockIsPending = false
vi.mock('@/features/auth', () => ({
  useUpdateProfile: () => ({
    mutateAsync: mockMutateAsync,
    isPending: mockIsPending,
  }),
}))

// The bar editors read the profile. None has been read here, so they draw
// the default bars and save nothing. A stub and not a query: a query leaves
// its cache timer behind on unmount, which the timer test below counts.
vi.mock('@/features/auth/hooks/useAuth', () => ({
  useProfile: () => ({ data: undefined }),
}))

describe('AppearanceSettingsPage', () => {
  beforeEach(() => {
    mockRedirect.mockClear()
    mockMutateAsync.mockReset()
    mockMutateAsync.mockResolvedValue({ success: true })
    mockIsPending = false
    mockAuthState = {
      authStatus: 'authenticated',
      user: { nav_mode: 'top' },
    }
    resetNavMode()
  })

  it('shows a loading state and does not redirect while auth is unsettled', () => {
    // 'pending' is a signed-in viewer whose profile has not arrived as often
    // as it is anyone else, and this guard cannot tell them apart.
    // TERMINAL pending: `isLoading` false while the status is still
    // unsettled, which is the window an `isLoading` gate cannot see and the
    // one this guard exists for.
    mockAuthState = { authStatus: 'pending', user: null, isLoading: false }
    renderWithProviders(<AppearanceSettingsPage />)
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(mockRedirect).not.toHaveBeenCalled()
  })

  it('redirects settled-anonymous users to /auth with a returnTo', () => {
    mockAuthState = { authStatus: 'anonymous', user: null }
    renderWithProviders(<AppearanceSettingsPage />)
    expect(mockRedirect).toHaveBeenCalledWith(
      '/auth?returnTo=%2Fsettings%2Fappearance'
    )
  })

  it('seeds the switch from the saved account preference (side → checked)', () => {
    mockAuthState = {
      authStatus: 'authenticated',
      user: { nav_mode: 'side' },
    }
    renderWithProviders(<AppearanceSettingsPage />)
    expect(screen.getByRole('switch')).toBeChecked()
  })

  it('seeds the switch from the saved account preference (top → unchecked)', () => {
    renderWithProviders(<AppearanceSettingsPage />)
    expect(screen.getByRole('switch')).not.toBeChecked()
  })

  it('toggling on saves nav_mode=side, then moves the layout and writes the cookie', async () => {
    const user = userEvent.setup()
    renderWithProviders(<AppearanceSettingsPage />)

    await user.click(screen.getByRole('switch'))

    expect(mockMutateAsync).toHaveBeenCalledWith({ nav_mode: 'side' })
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    expect(document.documentElement.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
    expect(screen.getByRole('switch')).toBeChecked()
  })

  it('toggling off returns the layout to the top bar and rewrites the cookie', async () => {
    mockAuthState = { authStatus: 'authenticated', user: { nav_mode: 'side' } }
    document.documentElement.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    document.cookie = 'nav_mode=side; path=/'
    const user = userEvent.setup()
    renderWithProviders(<AppearanceSettingsPage />)

    await user.click(screen.getByRole('switch'))

    expect(mockMutateAsync).toHaveBeenCalledWith({ nav_mode: 'top' })
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    expect(document.documentElement.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
    expect(document.cookie).toContain('nav_mode=top')
  })

  // The layout must not move ahead of the account: while the save is open the
  // switch shows the choice, and the chrome and the cookie still show the old
  // one.
  it('does not move the layout or write the cookie while the save is in flight', async () => {
    let resolveSave: (value: unknown) => void = () => {}
    mockMutateAsync.mockReturnValue(
      new Promise(resolve => {
        resolveSave = resolve
      })
    )
    const user = userEvent.setup()
    renderWithProviders(<AppearanceSettingsPage />)

    await user.click(screen.getByRole('switch'))

    expect(screen.getByRole('switch')).toBeChecked()
    expect(document.documentElement.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
    expect(document.cookie).not.toContain('nav_mode=side')

    resolveSave({ success: true })
    await waitFor(() =>
      expect(document.documentElement.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    )
  })

  it('holds the editor of each bar, on either side of the navigation style', () => {
    renderWithProviders(<AppearanceSettingsPage />)
    const titles = screen
      .getAllByText(/^(Bottom bar|Navigation style|Top bar)$/)
      .map(title => title.textContent)
    expect(titles).toEqual(['Bottom bar', 'Navigation style', 'Top bar'])
  })

  it('tells the top bar editor the side navigation is on only while the account and the switch both say so', async () => {
    const line = 'Side navigation is on, so these links are hidden for now.'
    const user = userEvent.setup()
    const { rerender } = renderWithProviders(<AppearanceSettingsPage />)
    expect(screen.queryByText(line)).not.toBeInTheDocument()

    // Switched on and not yet the account's: the layout has not moved.
    await user.click(screen.getByRole('switch'))
    expect(screen.getByRole('switch')).toBeChecked()
    expect(screen.queryByText(line)).not.toBeInTheDocument()

    // The account has taken the choice.
    mockAuthState = { ...mockAuthState, user: { nav_mode: 'side' } }
    rerender(<AppearanceSettingsPage />)
    expect(screen.getByText(line)).toBeInTheDocument()

    // Switched off: the line goes with the switch, ahead of the save.
    await user.click(screen.getByRole('switch'))
    expect(screen.getByRole('switch')).not.toBeChecked()
    expect(screen.queryByText(line)).not.toBeInTheDocument()
  })

  it('says where the side navigation shows', () => {
    renderWithProviders(<AppearanceSettingsPage />)
    expect(
      screen.getByText(
        /The side navigation shows on screens 1280px and wider\. Smaller screens keep the bottom bar\./
      )
    ).toBeInTheDocument()
  })

  it('reverts the optimistic switch, leaves the layout and the cookie alone, and surfaces an error when the save fails', async () => {
    mockMutateAsync.mockRejectedValue(new Error('Something went wrong'))
    const user = userEvent.setup()
    renderWithProviders(<AppearanceSettingsPage />)

    const toggle = screen.getByRole('switch')
    await user.click(toggle)

    await waitFor(() => expect(toggle).not.toBeChecked())
    expect(screen.getByText('Something went wrong')).toBeInTheDocument()
    // The layout moves and the cookie is written only on a successful save, so
    // a failed save leaves this page as it was and no 'side' cookie behind to
    // paint the side layout on the next load.
    expect(document.documentElement.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
    expect(document.cookie).not.toContain('nav_mode=side')
  })

  it('follows the saved account preference when it changes (cross-device / refetch re-seed)', () => {
    const { rerender } = renderWithProviders(<AppearanceSettingsPage />)
    expect(screen.getByRole('switch')).not.toBeChecked() // account 'top'

    // The saved preference changes underneath (another device, or a profile
    // refetch) — the control must follow account-as-source-of-truth.
    mockAuthState = {
      ...mockAuthState,
      user: { nav_mode: 'side' },
    }
    rerender(<AppearanceSettingsPage />)

    expect(screen.getByRole('switch')).toBeChecked()
  })

  it('keeps the in-flight optimistic choice when an unrelated profile refetch arrives', async () => {
    // Hold the save open so the optimistic override is still active.
    let resolveSave: (value: unknown) => void = () => {}
    mockMutateAsync.mockReturnValue(
      new Promise((resolve) => {
        resolveSave = resolve
      })
    )
    const user = userEvent.setup()
    const { rerender } = renderWithProviders(<AppearanceSettingsPage />)

    await user.click(screen.getByRole('switch'))
    expect(screen.getByRole('switch')).toBeChecked() // optimistic 'side'

    // An unrelated profile refetch lands (same nav_mode, new object reference).
    // Because the control derives from `optimistic ?? accountMode` (value-keyed,
    // not reference-keyed), it must NOT snap back to 'top' mid-save.
    mockAuthState = {
      ...mockAuthState,
      user: { nav_mode: 'top' },
    }
    rerender(<AppearanceSettingsPage />)
    expect(screen.getByRole('switch')).toBeChecked()

    // Let the save resolve so its post-success work flushes inside the test.
    resolveSave({ success: true })
    expect(await screen.findByText('Saved')).toBeInTheDocument()
  })

  it('drops the optimistic override once the saved account catches up (convergence)', async () => {
    const user = userEvent.setup()
    const { rerender } = renderWithProviders(<AppearanceSettingsPage />)

    // Toggle on → optimistic 'side' (account still 'top' in the static mock).
    await user.click(screen.getByRole('switch'))
    expect(screen.getByRole('switch')).toBeChecked()

    // The PATCH's profile refetch lands: account is now 'side'. The
    // adjust-during-render clear should drop the override (accountMode ===
    // optimistic), leaving the control driven purely by the account.
    mockAuthState = { ...mockAuthState, user: { nav_mode: 'side' } }
    rerender(<AppearanceSettingsPage />)
    expect(screen.getByRole('switch')).toBeChecked()

    // Prove the override is GONE, not merely shadowing the same value: flip the
    // account back to 'top'. The control follows ONLY if the override was
    // cleared — a lingering 'side' override would keep it checked.
    mockAuthState = { ...mockAuthState, user: { nav_mode: 'top' } }
    rerender(<AppearanceSettingsPage />)
    expect(screen.getByRole('switch')).not.toBeChecked()
  })

  // The "Saved" confirmation used to arm an untracked `setTimeout`, so it still
  // fired ~3s after the page unmounted and called `setState` into a torn-down
  // React DOM (under vitest that lands after jsdom teardown and fails the whole
  // run). No timer may survive unmount; the symptom itself is not reproducible
  // from inside a test.
  it('leaves no pending saved-confirmation timer behind on unmount', async () => {
    vi.useFakeTimers()
    try {
      const { unmount } = renderWithProviders(<AppearanceSettingsPage />)

      // The timer is armed in the awaited mutation's continuation, so the click
      // has to be flushed inside act() before the timer exists.
      await act(async () => {
        fireEvent.click(screen.getByRole('switch'))
      })
      expect(vi.getTimerCount()).toBeGreaterThan(0)

      unmount()
      expect(vi.getTimerCount()).toBe(0)
    } finally {
      vi.useRealTimers()
    }
  })
})
