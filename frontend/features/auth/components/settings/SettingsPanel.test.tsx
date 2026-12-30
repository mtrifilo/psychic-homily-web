import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import { rememberDeleteAccountReturn } from './delete-account-return'
import { SettingsPanel } from './SettingsPanel'
import {
  CALENDAR_FEED_SETTINGS_ANCHOR,
  CALENDAR_FEED_SETTINGS_HREF,
} from './calendar-feed-anchor'
import {
  ApiError,
  AuthError,
  AuthErrorCode,
  REAUTH_REQUIRED_MESSAGE,
} from '@/lib/errors'
import { HOME_LAYOUT_SETTINGS_ANCHOR, HOME_SECTIONS } from '@/features/home/sections'

// --- Mocks ---

let mockUser: {
  email: string
  email_verified: boolean
  is_admin?: boolean
} | null = null

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({
    user: mockUser,
  }),
}))

const mockSendVerificationMutateAsync = vi.fn()
let mockSendVerificationState = {
  isPending: false,
  isError: false,
  isSuccess: false,
  error: null as Error | null,
}

const mockExportMutateAsync = vi.fn()
let mockExportState = {
  isPending: false,
  isError: false,
  isSuccess: false,
  error: null as Error | null,
}

const mockGenerateCLITokenMutateAsync = vi.fn()
let mockGenerateCLITokenState = {
  isPending: false,
  isError: false,
  error: null as Error | null,
}

vi.mock('@/features/auth', () => ({
  useSendVerificationEmail: () => ({
    mutateAsync: mockSendVerificationMutateAsync,
    ...mockSendVerificationState,
  }),
  useExportData: () => ({
    mutateAsync: mockExportMutateAsync,
    ...mockExportState,
  }),
  useGenerateCLIToken: () => ({
    mutateAsync: mockGenerateCLITokenMutateAsync,
    ...mockGenerateCLITokenState,
  }),
  useProfile: () => ({ data: null as unknown }),
}))

// The "Home page" card (PSY-2104) renders for real, so the card's presence and
// its rows are asserted here rather than against a stand-in. Its list reads the
// profile through the CONCRETE hook module, which the `@/features/auth` barrel
// mock above does not cover; a live query would leave TanStack's timers behind
// and break the fake-timer unmount assertion below.
let mockHomeLayout: unknown = null
vi.mock('@/features/auth/hooks/useAuth', async importOriginal => ({
  ...(await importOriginal<object>()),
  useProfile: () => ({
    data: {
      success: true,
      user: { id: 7, preferences: { home_layout: mockHomeLayout } },
    },
  }),
}))

vi.mock('./change-password', () => ({
  ChangePassword: () => <div data-testid="change-password">ChangePassword</div>,
}))

vi.mock('./delete-account-dialog', () => ({
  DeleteAccountDialog: ({
    open,
    returningAccount,
    onOpenChange,
  }: {
    open: boolean
    returningAccount: number | null
    onOpenChange: (open: boolean) => void
  }) =>
    open ? (
      <div data-testid="delete-dialog" data-returning={String(returningAccount)}>
        <button onClick={() => onOpenChange(false)}>Close delete dialog</button>
      </div>
    ) : null,
}))

let mockSearchParams = new URLSearchParams('tab=settings')
vi.mock('next/navigation', async importOriginal => ({
  ...(await importOriginal<object>()),
  useSearchParams: () => mockSearchParams,
}))

vi.mock('./oauth-accounts', () => ({
  OAuthAccounts: () => <div data-testid="oauth-accounts">OAuthAccounts</div>,
}))

vi.mock('./passkey-management', () => ({
  PasskeyManagement: () => (
    <div data-testid="passkey-management">PasskeyManagement</div>
  ),
}))

vi.mock('./sessions', () => ({
  SessionsSettings: () => <div data-testid="sessions-settings">SessionsSettings</div>,
}))

vi.mock('./api-token-management', () => ({
  APITokenManagement: () => (
    <div data-testid="api-token-management">APITokenManagement</div>
  ),
}))

vi.mock('./favorite-cities', () => ({
  FavoriteCitiesSettings: () => (
    <div data-testid="favorite-cities">FavoriteCitiesSettings</div>
  ),
}))

vi.mock('./alert-settings', () => ({
  AlertSettings: () => <div data-testid="alert-settings">AlertSettings</div>,
}))

vi.mock('./notification-settings', () => ({
  NotificationSettings: () => (
    <div data-testid="notification-settings">NotificationSettings</div>
  ),
}))

vi.mock('./reply-permission-settings', () => ({
  ReplyPermissionSettings: () => (
    <div data-testid="reply-permission-settings">ReplyPermissionSettings</div>
  ),
}))

vi.mock(
  '@/features/collections/components/saved-shows-calendar/SettingsCalendarCard',
  () => ({
    SettingsCalendarCard: ({
      id,
      anchorRef,
    }: {
      id: string
      anchorRef?: React.Ref<HTMLDivElement>
    }) => (
      <div ref={anchorRef} id={id} tabIndex={-1} data-testid="settings-calendar-card">
        SettingsCalendarCard
      </div>
    ),
  })
)

// --- Tests ---

describe('SettingsPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockUser = {
      email: 'user@example.com',
      email_verified: false,
    }
    mockSendVerificationState = {
      isPending: false,
      isError: false,
      isSuccess: false,
      error: null,
    }
    mockExportState = {
      isPending: false,
      isError: false,
      isSuccess: false,
      error: null,
    }
    mockGenerateCLITokenState = {
      isPending: false,
      isError: false,
      error: null,
    }
    mockSendVerificationMutateAsync.mockReset()
    mockExportMutateAsync.mockReset()
    mockGenerateCLITokenMutateAsync.mockReset()
  })

  it('renders FavoriteCitiesSettings component', () => {
    renderWithProviders(<SettingsPanel />)
    expect(screen.getByTestId('favorite-cities')).toBeInTheDocument()
  })

  it('renders the Home page card with the same rows as the home popover', () => {
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('Home page')).toBeInTheDocument()
    for (const section of HOME_SECTIONS) {
      expect(
        screen.getByRole('checkbox', { name: section.title })
      ).toBeChecked()
      expect(
        screen.getByRole('button', { name: `Move ${section.title} up` })
      ).toBeInTheDocument()
    }
  })

  // Asserting the DEFAULT layout here would pass for a card that ignored the
  // stored document entirely, which is the whole thing the mirror promises.
  it('renders the Home page card in the viewer\'s STORED order, not the default', () => {
    mockHomeLayout = {
      version: 1,
      sections: [
        { id: 'radio_shows', visible: true },
        { id: 'saved_shows', visible: true },
        { id: 'nearby_shows', visible: false },
        { id: 'community_stats', visible: true },
        { id: 'city_graph', visible: true },
      ],
    }

    renderWithProviders(<SettingsPanel />)

    const rows = screen
      .getByRole('list', { name: 'Home sections' })
      .querySelectorAll('li')
    expect(rows[0]).toHaveTextContent('Latest radio shows')
    // A section shipped after the document was written (library_updates)
    // joins it at its default index, slot 2.
    expect(rows[1]).toHaveTextContent('From your library')
    expect(rows[2]).toHaveTextContent('Your upcoming shows')
    expect(
      screen.getByRole('checkbox', { name: 'Shows near you this week' })
    ).not.toBeChecked()
  })

  it('renders NotificationSettings component', () => {
    renderWithProviders(<SettingsPanel />)
    expect(screen.getByTestId('notification-settings')).toBeInTheDocument()
  })

  it('renders ReplyPermissionSettings component', () => {
    renderWithProviders(<SettingsPanel />)
    expect(screen.getByTestId('reply-permission-settings')).toBeInTheDocument()
  })

  it('leaves out the reply permission card while no comment feature is on', () => {
    vi.stubEnv('NEXT_PUBLIC_DISCUSSIONS_ENABLED', '')
    vi.stubEnv('NEXT_PUBLIC_FIELD_NOTES_ENABLED', '')
    try {
      renderWithProviders(<SettingsPanel />)
      expect(screen.getByTestId('notification-settings')).toBeInTheDocument()
      expect(screen.queryByTestId('reply-permission-settings')).toBeNull()
    } finally {
      vi.unstubAllEnvs()
    }
  })

  // The Sessions card's, the password reset's and the panel's "Manage in
  // Settings" links land here.
  it('renders one calendar card on its Settings fragment', () => {
    renderWithProviders(<SettingsPanel />)
    const cards = screen.getAllByTestId('settings-calendar-card')
    expect(cards).toHaveLength(1)
    expect(document.getElementById(CALENDAR_FEED_SETTINGS_ANCHOR)).toBe(cards[0])
  })

  it('lands the calendar card address on the card', () => {
    const scrollIntoView = vi.fn()
    Element.prototype.scrollIntoView = scrollIntoView
    window.history.replaceState(null, '', CALENDAR_FEED_SETTINGS_HREF)
    try {
      renderWithProviders(<SettingsPanel />)
      const card = screen.getByTestId('settings-calendar-card')
      expect(scrollIntoView.mock.contexts).toContain(card)
      expect(card).toHaveFocus()
    } finally {
      window.history.replaceState(null, '', '/')
    }
  })

  it('renders OAuthAccounts component', () => {
    renderWithProviders(<SettingsPanel />)
    expect(screen.getByTestId('oauth-accounts')).toBeInTheDocument()
  })

  it('renders PasskeyManagement component', () => {
    renderWithProviders(<SettingsPanel />)
    expect(screen.getByTestId('passkey-management')).toBeInTheDocument()
  })

  it('renders ChangePassword component', () => {
    renderWithProviders(<SettingsPanel />)
    expect(screen.getByTestId('change-password')).toBeInTheDocument()
  })

  // --- Account (email + verification fold) ---

  it('renders Account card with board J copy', () => {
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('Account')).toBeInTheDocument()
    expect(
      screen.getByText('Your sign-in email. Verification unlocks contributions.')
    ).toBeInTheDocument()
  })

  it('shows user email', () => {
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('user@example.com')).toBeInTheDocument()
  })

  it('shows "Unverified" badge when email is not verified', () => {
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('Unverified')).toBeInTheDocument()
  })

  it('shows "Verified" badge when email is verified', () => {
    mockUser = { email: 'user@example.com', email_verified: true }
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('Verified')).toBeInTheDocument()
  })

  it('shows "Verified" badge when user is admin (even without email_verified)', () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: false,
      is_admin: true,
    }
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('Verified')).toBeInTheDocument()
  })

  it('shows Resend verification button for unverified users', () => {
    renderWithProviders(<SettingsPanel />)

    expect(
      screen.getByRole('button', { name: /Resend verification/ })
    ).toBeInTheDocument()
  })

  it('does not show Resend verification button for verified users', () => {
    mockUser = { email: 'user@example.com', email_verified: true }
    renderWithProviders(<SettingsPanel />)

    expect(
      screen.queryByRole('button', { name: /Resend verification/ })
    ).not.toBeInTheDocument()
  })

  it('shows admin notice for admin users', () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: false,
      is_admin: true,
    }
    renderWithProviders(<SettingsPanel />)

    expect(
      screen.getByText(/Admin accounts can contribute without email verification/)
    ).toBeInTheDocument()
  })

  // The resend failure line is owned by the click handler, not by the mutation's
  // own error state: a 429 leaves `isError` latched true, and rendering off it
  // would flash "that failed" over a control that is merely waiting. It also
  // kept leaking backend wording ("Email service is not configured") to readers.
  it('does not render the mutation error state as a failure line', () => {
    mockSendVerificationState = {
      isPending: false,
      isError: true,
      isSuccess: false,
      error: new Error('Email service is not configured'),
    }
    renderWithProviders(<SettingsPanel />)

    expect(
      screen.queryByText('Email service is not configured')
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('shows generic copy when a resend genuinely fails', async () => {
    mockSendVerificationMutateAsync.mockRejectedValueOnce(
      new ApiError('Email service is not configured', {
        status: 500,
      })
    )
    const user = userEvent.setup()
    renderWithProviders(<SettingsPanel />)

    await user.click(screen.getByRole('button', { name: /Resend verification/ }))

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(
        'We could not send that email just now. Please try again in a moment.'
      )
    })
    expect(
      screen.queryByText('Email service is not configured')
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Resend verification/ })
    ).toBeEnabled()
  })

  it('tells a reader whose session died to sign in again', async () => {
    mockSendVerificationMutateAsync.mockRejectedValueOnce(
      Object.assign(new Error('unauthorized'), { status: 401 })
    )
    const user = userEvent.setup()
    renderWithProviders(<SettingsPanel />)

    await user.click(screen.getByRole('button', { name: /Resend verification/ }))

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(
        'Your session has expired. Sign in again to resend.'
      )
    })
    expect(
      screen.queryByText(/We could not send that email just now/)
    ).not.toBeInTheDocument()
  })

  it('renders a throttled resend as a cooldown, not an error', async () => {
    mockSendVerificationMutateAsync.mockRejectedValueOnce(
      new ApiError('Rate limit exceeded.', {
        status: 429,
        retryAfter: 45,
      })
    )
    const user = userEvent.setup()
    renderWithProviders(<SettingsPanel />)

    await user.click(screen.getByRole('button', { name: /Resend verification/ }))

    await waitFor(() => {
      expect(screen.getByText('Again in 45s')).toBeInTheDocument()
    })
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByText(/Rate limit exceeded/)).not.toBeInTheDocument()
    expect(screen.queryByText(/^Sent/)).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Resend verification/ })
    ).toBeDisabled()
  })

  // --- Data Export Section ---

  it('renders data export section with board J copy', () => {
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('Export your data')).toBeInTheDocument()
    expect(
      screen.getByText(
        /Download everything tied to your account — profile, contributions, collections, saved shows — as JSON\./
      )
    ).toBeInTheDocument()
  })

  it('shows Export JSON button', () => {
    renderWithProviders(<SettingsPanel />)

    expect(
      screen.getByRole('button', { name: /Export JSON/ })
    ).toBeInTheDocument()
  })

  it('shows export error when export fails', () => {
    mockExportState = {
      isPending: false,
      isError: true,
      isSuccess: false,
      error: new Error('Export failed'),
    }
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('Export failed')).toBeInTheDocument()
  })

  it('shows export success message', () => {
    mockExportState = {
      isPending: false,
      isError: false,
      isSuccess: true,
      error: null,
    }
    renderWithProviders(<SettingsPanel />)

    expect(
      screen.getByText(
        'Data exported successfully! Check your downloads folder.'
      )
    ).toBeInTheDocument()
  })

  // --- Admin-Only Sections ---

  it('does not show API Token Management for non-admin users', () => {
    renderWithProviders(<SettingsPanel />)

    expect(
      screen.queryByTestId('api-token-management')
    ).not.toBeInTheDocument()
  })

  it('shows API Token Management for admin users', () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByTestId('api-token-management')).toBeInTheDocument()
  })

  it('renders the Sessions card for an account that is not an admin', () => {
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByTestId('sessions-settings')).toBeInTheDocument()
  })

  it('places the Sessions card after Password and before API tokens', () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    const { container } = renderWithProviders(<SettingsPanel />)

    const all = Array.from(container.querySelectorAll('[data-testid]'))
    const position = (id: string) =>
      all.findIndex(el => el.getAttribute('data-testid') === id)
    const sessions = position('sessions-settings')
    expect(position('change-password')).toBeGreaterThanOrEqual(0)
    expect(sessions).toBeGreaterThan(position('change-password'))
    expect(position('api-token-management')).toBeGreaterThan(sessions)
  })

  it('does not show CLI authentication for non-admin users', () => {
    renderWithProviders(<SettingsPanel />)

    expect(
      screen.queryByText('CLI authentication')
    ).not.toBeInTheDocument()
  })

  it('shows CLI authentication section for admin users', () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('CLI authentication')).toBeInTheDocument()
    expect(
      screen.getByText(
        'Generate a token for the ph command-line tool.'
      )
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Generate CLI token/ })
    ).toBeInTheDocument()
  })

  it('renders the sign-in-again copy when the CLI mint refuses a stale session', () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    mockGenerateCLITokenState = {
      isPending: false,
      isError: true,
      error: new AuthError('refused', AuthErrorCode.REAUTH_REQUIRED, {
        status: 403,
      }),
    }
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByRole('alert').textContent).toContain(
      REAUTH_REQUIRED_MESSAGE
    )
  })

  // --- Danger Zone ---

  it('renders danger zone section', () => {
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('Danger zone')).toBeInTheDocument()
    expect(
      screen.getByText(/Deleting your account removes your profile and sign-in/)
    ).toBeInTheDocument()
  })

  it('shows Delete account button', () => {
    renderWithProviders(<SettingsPanel />)

    expect(
      screen.getByRole('button', { name: /Delete account/ })
    ).toBeInTheDocument()
  })

  describe('reopened from the address', () => {
    const REOPEN = 'tab=settings&reopen=delete-account'

    const scrolledTo = vi.fn()
    beforeEach(() => {
      scrolledTo.mockReset()
      Element.prototype.scrollIntoView = function () {
        scrolledTo(this)
      }
    })
    afterEach(() => {
      window.sessionStorage.clear()
      mockSearchParams = new URLSearchParams('tab=settings')
      window.history.replaceState(null, '', '/')
    })

    it('opens the delete dialog for nobody in particular when only the address asks', () => {
      mockSearchParams = new URLSearchParams(REOPEN)
      renderWithProviders(<SettingsPanel />)

      expect(screen.getByTestId('delete-dialog')).toHaveAttribute(
        'data-returning',
        'null'
      )
    })

    it('names the account this tab left to sign in again for, once', () => {
      rememberDeleteAccountReturn(7)
      mockSearchParams = new URLSearchParams(REOPEN)
      const { rerender } = renderWithProviders(<SettingsPanel />)
      const returning = () =>
        screen.getByTestId('delete-dialog').getAttribute('data-returning')
      expect(returning()).toBe('7')

      fireEvent.click(screen.getByText('Close delete dialog'))
      mockSearchParams = new URLSearchParams('tab=settings')
      rerender(<SettingsPanel />)
      mockSearchParams = new URLSearchParams(REOPEN)
      rerender(<SettingsPanel />)
      expect(returning()).toBe('null')
    })

    it('leaves the record alone when the dialog is opened by a click', () => {
      rememberDeleteAccountReturn(7)
      renderWithProviders(<SettingsPanel />)
      fireEvent.click(screen.getByRole('button', { name: /Delete account/ }))

      expect(screen.getByTestId('delete-dialog')).toHaveAttribute(
        'data-returning',
        'null'
      )
      expect(scrolledTo).not.toHaveBeenCalled()
    })

    it('scrolls to the danger zone behind the dialog', () => {
      mockSearchParams = new URLSearchParams(REOPEN)
      renderWithProviders(<SettingsPanel />)

      expect(scrolledTo).toHaveBeenCalledOnce()
      expect(scrolledTo.mock.calls[0][0]).toHaveTextContent(/^Danger zone/)
    })

    it('closes at once, clears the address, and opens on the next arrival', () => {
      window.history.replaceState(null, '', `/profile?${REOPEN}`)
      mockSearchParams = new URLSearchParams(REOPEN)
      const { rerender } = renderWithProviders(<SettingsPanel />)

      // useSearchParams still holds the old address here, as it does until the
      // router catches up.
      fireEvent.click(screen.getByText('Close delete dialog'))
      expect(screen.queryByTestId('delete-dialog')).not.toBeInTheDocument()
      expect(window.location.search).toBe('?tab=settings')

      mockSearchParams = new URLSearchParams('tab=settings')
      rerender(<SettingsPanel />)
      expect(screen.queryByTestId('delete-dialog')).not.toBeInTheDocument()

      mockSearchParams = new URLSearchParams(REOPEN)
      rerender(<SettingsPanel />)
      expect(screen.getByTestId('delete-dialog')).toBeInTheDocument()
    })

    it('mounts a new dialog on arrival instead of reusing the one left open', () => {
      const { rerender } = renderWithProviders(<SettingsPanel />)
      fireEvent.click(screen.getByRole('button', { name: /Delete account/ }))
      const left = screen.getByTestId('delete-dialog')

      mockSearchParams = new URLSearchParams(REOPEN)
      rerender(<SettingsPanel />)
      expect(screen.getByTestId('delete-dialog')).not.toBe(left)
      expect(left).not.toBeInTheDocument()
    })
  })

  it('names the author of what stays as [deleted]', () => {
    renderWithProviders(<SettingsPanel />)
    expect(
      screen.getByText(/re-attributed to \u201c\[deleted\]\u201d/)
    ).toBeInTheDocument()
  })

  it('opens delete account dialog when Delete account is clicked', async () => {
    const user = userEvent.setup()
    renderWithProviders(<SettingsPanel />)

    expect(screen.queryByTestId('delete-dialog')).not.toBeInTheDocument()

    await user.click(
      screen.getByRole('button', { name: /Delete account/ })
    )

    expect(screen.getByTestId('delete-dialog')).toBeInTheDocument()
  })

  // --- CLI Token Section ---

  it('generates CLI token when button is clicked', async () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    mockGenerateCLITokenMutateAsync.mockResolvedValue({
      token: 'test-token-abc123',
    })
    const user = userEvent.setup()
    renderWithProviders(<SettingsPanel />)

    await user.click(
      screen.getByRole('button', { name: /Generate CLI token/ })
    )

    expect(mockGenerateCLITokenMutateAsync).toHaveBeenCalled()
  })

  it('shows CLI token error when generation fails', () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    mockGenerateCLITokenState = {
      isPending: false,
      isError: true,
      error: new Error('Token generation failed'),
    }
    renderWithProviders(<SettingsPanel />)

    expect(screen.getByText('Token generation failed')).toBeInTheDocument()
  })

  it('confirms a sent verification email and parks the control on a cooldown', async () => {
    mockSendVerificationMutateAsync.mockResolvedValueOnce(undefined)
    mockSendVerificationState = {
      isPending: false,
      isError: false,
      isSuccess: true,
      error: null,
    }
    const user = userEvent.setup()
    renderWithProviders(<SettingsPanel />)

    await user.click(
      screen.getByRole('button', { name: /Resend verification/ })
    )

    expect(mockSendVerificationMutateAsync).toHaveBeenCalled()
    await waitFor(() => {
      expect(screen.getByText('Sent · Again in 60s')).toBeInTheDocument()
    })
    // The control stays on the row so the state reads as a wait, not a vanish.
    expect(
      screen.getByRole('button', { name: /Resend verification/ })
    ).toBeDisabled()
  })

  it('triggers data-export download flow when Export JSON is clicked', async () => {
    const exportPayload = { profile: { email: 'user@example.com' } }
    mockExportMutateAsync.mockResolvedValueOnce(exportPayload)

    const createObjectURL = vi.fn().mockReturnValue('blob:fake-url')
    const revokeObjectURL = vi.fn()
    const originalCreateObjectURL = URL.createObjectURL
    const originalRevokeObjectURL = URL.revokeObjectURL
    URL.createObjectURL = createObjectURL
    URL.revokeObjectURL = revokeObjectURL

    try {
      const user = userEvent.setup()
      renderWithProviders(<SettingsPanel />)

      await user.click(screen.getByRole('button', { name: /Export JSON/ }))

      expect(mockExportMutateAsync).toHaveBeenCalled()
      await waitFor(() => {
        expect(createObjectURL).toHaveBeenCalled()
        expect(revokeObjectURL).toHaveBeenCalledWith('blob:fake-url')
      })
    } finally {
      URL.createObjectURL = originalCreateObjectURL
      URL.revokeObjectURL = originalRevokeObjectURL
    }
  })

  it('renders the issued CLI token and a Copy button after generation succeeds', async () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    mockGenerateCLITokenMutateAsync.mockResolvedValueOnce({
      token: 'cli-token-xyz-789',
      expires_in: 5_184_000,
    })

    const user = userEvent.setup()
    renderWithProviders(<SettingsPanel />)

    await user.click(
      screen.getByRole('button', { name: /Generate CLI token/ })
    )

    await waitFor(() => {
      expect(screen.getByText('cli-token-xyz-789')).toBeInTheDocument()
    })
    expect(
      screen.getByText(/This token expires in 60 days\. Copy it now/)
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Generate new token/ })
    ).toBeInTheDocument()
  })

  it('omits the lifetime sentence when the mint reports no expires_in', async () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    mockGenerateCLITokenMutateAsync.mockResolvedValueOnce({
      token: 'cli-token-no-lifetime',
    })

    const user = userEvent.setup()
    renderWithProviders(<SettingsPanel />)

    await user.click(
      screen.getByRole('button', { name: /Generate CLI token/ })
    )

    await waitFor(() => {
      expect(screen.getByText('cli-token-no-lifetime')).toBeInTheDocument()
    })
    expect(screen.queryByText(/This token expires in/)).not.toBeInTheDocument()
    expect(screen.getByText(/Copy it now/)).toBeInTheDocument()
  })

  it('copies the issued CLI token to the clipboard when Copy is clicked', async () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    mockGenerateCLITokenMutateAsync.mockResolvedValueOnce({
      token: 'cli-copyable-token',
    })

    const user = userEvent.setup()
    const writeTextSpy = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)

    renderWithProviders(<SettingsPanel />)

    await user.click(
      screen.getByRole('button', { name: /Generate CLI token/ })
    )

    await waitFor(() => {
      expect(screen.getByText('cli-copyable-token')).toBeInTheDocument()
    })

    const tokenCodeEl = screen.getByText('cli-copyable-token')
    const copyBtn = tokenCodeEl.parentElement?.querySelector('button')
    expect(copyBtn).toBeTruthy()
    await user.click(copyBtn!)

    await waitFor(() => {
      expect(writeTextSpy).toHaveBeenCalledWith('cli-copyable-token')
    })

    writeTextSpy.mockRestore()
  })

  // The "copied ✓" confirmation used to arm an untracked `setTimeout`, so it
  // still fired ~2s after the panel unmounted and called `setState` into a
  // torn-down React DOM (under vitest that lands after jsdom teardown and fails
  // the whole run). No timer may survive unmount; the symptom itself is not
  // reproducible from inside a test.
  it('leaves no pending copied-confirmation timer behind on unmount', async () => {
    mockUser = {
      email: 'admin@example.com',
      email_verified: true,
      is_admin: true,
    }
    mockGenerateCLITokenMutateAsync.mockResolvedValueOnce({
      token: 'cli-unmount-token',
    })

    // fireEvent (not userEvent) means no userEvent clipboard stub, so install
    // one directly and restore the original descriptor afterwards.
    const originalClipboard = navigator.clipboard
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: vi.fn().mockResolvedValue(undefined) },
    })
    vi.useFakeTimers()
    try {
      const { unmount } = renderWithProviders(<SettingsPanel />)

      // Issue a token first so the Copy button mounts. Both the generation and
      // the copy arm their state from awaited continuations, so each click has
      // to be flushed inside act().
      await act(async () => {
        fireEvent.click(
          screen.getByRole('button', { name: /Generate CLI token/ })
        )
      })
      const copyBtn = screen
        .getByText('cli-unmount-token')
        .parentElement?.querySelector('button')
      expect(copyBtn).toBeTruthy()

      await act(async () => {
        fireEvent.click(copyBtn!)
      })
      expect(vi.getTimerCount()).toBeGreaterThan(0)

      unmount()
      expect(vi.getTimerCount()).toBe(0)
    } finally {
      vi.useRealTimers()
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: originalClipboard,
      })
    }
  })

  it('renders board J vertical order: account → … → oauth → passkeys → change password', () => {
    const { container } = renderWithProviders(<SettingsPanel />)

    const texts = [
      'Account',
      'favorite-cities',
      // PSY-2104 put the Home page card directly after Favorite cities.
      HOME_LAYOUT_SETTINGS_ANCHOR,
      // PSY-1905 inserted the Alerts matrix ahead of the account-email card,
      // because the reminder and digest rows moved out of that card into it.
      'alert-settings',
      'notification-settings',
      'settings-calendar-card',
      'reply-permission-settings',
      'oauth-accounts',
      'passkey-management',
      'change-password',
    ]

    // Account is a CardTitle text node; the rest are mocked testids.
    const accountIdx = Array.from(container.querySelectorAll('*')).findIndex(
      el => el.textContent === 'Account' && el.children.length === 0
    )
    expect(accountIdx).toBeGreaterThanOrEqual(0)

    // The Home page card is real, so it is found by its id; every other entry
    // is a mocked stand-in found by its testid. One ordered walk over all
    // elements covers both.
    const all = Array.from(container.querySelectorAll('*'))
    const positions = texts
      .slice(1)
      .map(id =>
        all.findIndex(
          el => el.getAttribute('data-testid') === id || el.id === id
        )
      )
    expect(positions.every(p => p !== -1)).toBe(true)
    for (let i = 1; i < positions.length; i++) {
      expect(positions[i]).toBeGreaterThan(positions[i - 1])
    }
  })
})
