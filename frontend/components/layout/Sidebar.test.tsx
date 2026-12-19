import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Sidebar } from './Sidebar'
import {
  XL_BOTTOM_BAND,
  SIDE_NAV_RAIL_DISPLAY,
  displayUtilities,
} from '@/test/layoutContracts'

const mockPathname = vi.fn(() => '/shows')
vi.mock('next/navigation', () => ({
  usePathname: () => mockPathname(),
  useRouter: () => ({ prefetch: () => {} }),
}))

// Return type widened so individual tests can override `user`/`isAuthenticated`
// without TS narrowing from the default-null literal.
type MockAuthContextValue = {
  user: { email: string; username?: string; is_admin: boolean } | null
  isAuthenticated: boolean
  isLoading: boolean
  logout: () => void
}
const mockAuthContext = vi.fn<() => MockAuthContextValue>(() => ({
  user: null,
  isAuthenticated: false,
  isLoading: false,
  logout: vi.fn(),
}))
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => mockAuthContext(),
}))

// The rail's destination tables (sidebarGroups) moved to navData with
// PSY-1821 — their order/membership/composition tests live in
// nav/navData.test.ts now. This file tests the component.
describe('Sidebar', () => {
  const onToggleCollapse = vi.fn()

  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname.mockReturnValue('/shows')
    mockAuthContext.mockReturnValue({
      user: null,
      isAuthenticated: false,
      isLoading: false,
      logout: vi.fn(),
    })
  })

  // The layout switch is CSS only, and jsdom loads none, so the classes are
  // the contract: hidden by default, displayed from `xl` in the side layout.
  it.each([false, true])(
    'displays only from xl and only in the side layout (collapsed: %s)',
    collapsed => {
      const { container } = render(
        <Sidebar collapsed={collapsed} onToggleCollapse={onToggleCollapse} />
      )
      const rail = container.querySelector('aside') as HTMLElement
      expect(displayUtilities(rail)).toEqual(SIDE_NAV_RAIL_DISPLAY)
    }
  )

  // At `xl` the cookie banner is fixed to the viewport's bottom edge above the
  // rail, so the rail must end where the banner begins or its Collapse button
  // sits under it. The height subtracts the band AppShell reserves as its
  // `xl` bottom padding, and has no narrower variant because the rail never
  // displays below `xl`.
  it('ends above the home-indicator inset or the cookie banner, whichever is taller', () => {
    const { container } = render(
      <Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />
    )
    const rail = container.querySelector('aside') as HTMLElement
    const heights = rail.className.split(/\s+/).filter(c => /(^|:)h-\[/.test(c))
    expect(heights).toEqual([
      `h-[calc(100vh-var(--topbar-height)-${XL_BOTTOM_BAND})]`,
    ])
  })

  it('renders group headers when expanded', () => {
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByText('Discover')).toBeInTheDocument()
    expect(screen.getByText('Community')).toBeInTheDocument()
  })

  it('renders all nav item labels when expanded', () => {
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByText('Shows')).toBeInTheDocument()
    expect(screen.getByText('Festivals')).toBeInTheDocument()
    expect(screen.getByText('Artists')).toBeInTheDocument()
    expect(screen.getByText('Venues')).toBeInTheDocument()
    expect(screen.getByText('Blog')).toBeInTheDocument()
    expect(screen.getByText('DJ Sets')).toBeInTheDocument()
    expect(screen.getByText('Substack')).toBeInTheDocument()
  })

  // PSY-1821: the rail now honors authOnly through the shared visibleNavItems
  // gate, matching the Browse sheet and Contribute menu (it previously showed
  // My Submissions to anonymous visitors, who just bounced to /auth).
  it('hides authOnly destinations from anonymous visitors', () => {
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.queryByText('My Submissions')).not.toBeInTheDocument()
  })

  it('shows authOnly destinations when signed in', () => {
    mockAuthContext.mockReturnValue({
      user: { email: 'test@test.com', is_admin: false },
      isAuthenticated: true,
      isLoading: false,
      logout: vi.fn(),
    })
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByText('My Submissions')).toBeInTheDocument()
  })

  // While auth hydrates, user is null, so gated entries render fail-closed
  // (hidden) and appear once auth settles: the same posture BottomTabBar
  // takes with its inert Account placeholder. Pinned so the brief
  // absence-then-appearance reads as intended, not as a flicker bug.
  it('renders fail-closed (no authOnly entries) while auth is hydrating', () => {
    mockAuthContext.mockReturnValue({
      user: null,
      isAuthenticated: false,
      isLoading: true,
      logout: vi.fn(),
    })
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByText('Shows')).toBeInTheDocument()
    expect(screen.queryByText('My Submissions')).not.toBeInTheDocument()
  })

  it('hides group headers when collapsed', () => {
    render(<Sidebar collapsed={true} onToggleCollapse={onToggleCollapse} />)
    expect(screen.queryByText('Discover')).not.toBeInTheDocument()
    expect(screen.queryByText('Community')).not.toBeInTheDocument()
  })

  it('hides item labels when collapsed', () => {
    render(<Sidebar collapsed={true} onToggleCollapse={onToggleCollapse} />)
    expect(screen.queryByText('Shows')).not.toBeInTheDocument()
    expect(screen.queryByText('Artists')).not.toBeInTheDocument()
  })

  it('shows "Collapse" button when expanded', () => {
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByText('Collapse')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Collapse sidebar' })).toBeInTheDocument()
  })

  it('shows expand button when collapsed', () => {
    render(<Sidebar collapsed={true} onToggleCollapse={onToggleCollapse} />)
    expect(screen.queryByText('Collapse')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Expand sidebar' })).toBeInTheDocument()
  })

  it('calls onToggleCollapse when collapse button clicked', async () => {
    const user = userEvent.setup()
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    await user.click(screen.getByRole('button', { name: 'Collapse sidebar' }))
    expect(onToggleCollapse).toHaveBeenCalledOnce()
  })

  it('does not show Library/Profile when unauthenticated', () => {
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.queryByText('Library')).not.toBeInTheDocument()
    expect(screen.queryByText('Show Submissions')).not.toBeInTheDocument()
    expect(screen.queryByText('Profile')).not.toBeInTheDocument()
  })

  it('shows Library, show submissions, and Profile when authenticated', () => {
    mockAuthContext.mockReturnValue({
      user: { email: 'test@test.com', is_admin: false },
      isAuthenticated: true,
      isLoading: false,
      logout: vi.fn(),
    })
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByText('Library')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Show Submissions' })).toHaveAttribute(
      'href',
      '/contribute/submissions'
    )
    expect(screen.getByText('Profile')).toBeInTheDocument()
  })

  // PSY-1486 / PSY-1025: Sidebar Profile → public identity view, not /profile.
  it('points Profile at the user public identity page when they have a username', () => {
    mockAuthContext.mockReturnValue({
      user: { email: 'test@test.com', username: 'reggie', is_admin: false },
      isAuthenticated: true,
      isLoading: false,
      logout: vi.fn(),
    })
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByRole('link', { name: 'Profile' })).toHaveAttribute(
      'href',
      '/users/reggie'
    )
  })

  it('falls back Profile to /users/me when the user has no username', () => {
    mockAuthContext.mockReturnValue({
      user: { email: 'test@test.com', is_admin: false },
      isAuthenticated: true,
      isLoading: false,
      logout: vi.fn(),
    })
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByRole('link', { name: 'Profile' })).toHaveAttribute(
      'href',
      '/users/me'
    )
  })

  it('does not show a standalone Collection entry in auth section', () => {
    mockAuthContext.mockReturnValue({
      user: { email: 'test@test.com', is_admin: false },
      isAuthenticated: true,
      isLoading: false,
      logout: vi.fn(),
    })
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.queryByText('Collection')).not.toBeInTheDocument()
    expect(screen.getByText('Collections')).toBeInTheDocument()
  })

  it('does not show My Shows or Following entries', () => {
    mockAuthContext.mockReturnValue({
      user: { email: 'test@test.com', is_admin: false },
      isAuthenticated: true,
      isLoading: false,
      logout: vi.fn(),
    })
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.queryByText('My Shows')).not.toBeInTheDocument()
    expect(screen.queryByText('Following')).not.toBeInTheDocument()
  })

  it('shows Admin link for admin users', () => {
    mockAuthContext.mockReturnValue({
      user: { email: 'admin@test.com', is_admin: true },
      isAuthenticated: true,
      isLoading: false,
      logout: vi.fn(),
    })
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByText('Admin')).toBeInTheDocument()
  })

  it('does not show Admin link for non-admin users', () => {
    mockAuthContext.mockReturnValue({
      user: { email: 'user@test.com', is_admin: false },
      isAuthenticated: true,
      isLoading: false,
      logout: vi.fn(),
    })
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.queryByText('Admin')).not.toBeInTheDocument()
  })

  it('sets target="_blank" on external links', () => {
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    const link = screen.getByText('Substack').closest('a')!
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
  })

  it('does not set target="_blank" on internal links', () => {
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    const link = screen.getByText('Shows').closest('a')!
    expect(link).not.toHaveAttribute('target')
  })

  // Active state: the current route should get the active class; siblings
  // should NOT. We match on the exact active token (with surrounding whitespace)
  // to avoid colliding with hover utility `bg-sidebar-accent/50`.
  const ACTIVE_TOKEN = 'bg-sidebar-accent text-sidebar-accent-foreground'

  it('marks the current route as active when pathname matches exactly', () => {
    mockPathname.mockReturnValue('/shows')
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    const showsLink = screen.getByText('Shows').closest('a')!
    expect(showsLink.className).toContain(ACTIVE_TOKEN)
    expect(showsLink.className).not.toContain('text-sidebar-foreground/70')
  })

  it('does NOT mark sibling routes as active', () => {
    mockPathname.mockReturnValue('/shows')
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    const venuesLink = screen.getByText('Venues').closest('a')!
    expect(venuesLink.className).toContain('text-sidebar-foreground/70')
    expect(venuesLink.className).not.toContain(ACTIVE_TOKEN)
  })

  it('marks a route active for sub-paths (pathname.startsWith(href + "/"))', () => {
    mockPathname.mockReturnValue('/artists/sunn-o')
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    const artistsLink = screen.getByText('Artists').closest('a')!
    expect(artistsLink.className).toContain(ACTIVE_TOKEN)
  })

  it('does NOT mark external links as active even on a matching pathname', () => {
    mockPathname.mockReturnValue('https://psychichomily.substack.com/')
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    const substack = screen.getByText('Substack').closest('a')!
    expect(substack.className).not.toContain(ACTIVE_TOKEN)
  })

  it('collapse button toggles aria-label between collapsed/expanded states', () => {
    const { rerender } = render(
      <Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />
    )
    expect(screen.getByRole('button', { name: 'Collapse sidebar' })).toBeInTheDocument()

    rerender(<Sidebar collapsed={true} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByRole('button', { name: 'Expand sidebar' })).toBeInTheDocument()
  })

  it('collapsed mode keeps nav links present (icons-only) — labels hidden', () => {
    mockPathname.mockReturnValue('/shows')
    render(<Sidebar collapsed={true} onToggleCollapse={onToggleCollapse} />)
    expect(screen.queryByText('Shows')).not.toBeInTheDocument()
    const links = document.querySelectorAll('a')
    const showsLink = Array.from(links).find(a => a.getAttribute('href') === '/shows')
    expect(showsLink).toBeTruthy()
  })

  it('collapse button calls onToggleCollapse exactly once per click', async () => {
    const user = userEvent.setup()
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    await user.click(screen.getByRole('button', { name: 'Collapse sidebar' }))
    expect(onToggleCollapse).toHaveBeenCalledTimes(1)
  })

  // Note: the global Sidebar is now purely the public Discover/Community nav.
  // The PSY-933 admin context-swap was retired in PSY-1116 — the admin area's
  // rail is owned by AdminSidebar (app/admin/layout.tsx), and SideNavShell
  // suppresses this sidebar under /admin to avoid a double rail.
  it('renders the public Discover nav even on /admin (no admin swap)', () => {
    mockAuthContext.mockReturnValue({
      user: { email: 'admin@test.com', is_admin: true },
      isAuthenticated: true,
      isLoading: false,
      logout: vi.fn(),
    })
    mockPathname.mockReturnValue('/admin')
    render(<Sidebar collapsed={false} onToggleCollapse={onToggleCollapse} />)
    expect(screen.getByText('Discover')).toBeInTheDocument()
  })
})
