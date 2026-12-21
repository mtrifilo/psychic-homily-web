import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { TopBar } from './TopBar'
import type { AuthStatus } from '@/lib/context/AuthContext'
import { makeAuthFixture, type MockAuthContextValue } from '@/test/authFixture'
import { PROFILE_VIEWER_ID, setStoredNavShortcuts } from '@/test/mocks/authProfile'

let mockPathname = '/'
vi.mock('next/navigation', () => ({
  usePathname: () => mockPathname,
  useRouter: () => ({ prefetch: () => {} }),
}))

vi.mock('next/image', () => ({
  default: (props: Record<string, unknown>) => {
    const { priority, ...rest } = props
    return <img {...rest} data-priority={priority ? 'true' : undefined} />
  },
}))

const mockLogout = vi.fn()
type MockUser = {
  id?: string
  email: string
  username?: string
  first_name?: string
  last_name?: string
  is_admin: boolean
}

// The shared builder (test/authFixture.ts) states the coupling this suite
// relies on: `isAuthenticated` derives from `authStatus` and is not
// overridable, while `isLoading` is, because the two pending cells below
// differ in it.
const authFixture = makeAuthFixture<MockUser>(mockLogout)

const mockAuthContext = vi.fn<() => MockAuthContextValue<MockUser>>(() =>
  authFixture()
)
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => mockAuthContext(),
}))

// Constant: the flip's direction is useThemeToggle's, covered in
// mode-toggle.test.tsx. TopBar's test only needs one settled theme to click in.
const mockTheme = 'dark'
const mockSetTheme = vi.fn()
// The profile query, for the one thing the bars read from it: the account's
// stored nav shortcuts.
vi.mock('@/features/auth/hooks/useAuth', () => import('@/test/mocks/authProfile'))

vi.mock('next-themes', () => ({
  useTheme: () => ({ theme: mockTheme, resolvedTheme: mockTheme, setTheme: mockSetTheme }),
}))

// The mark is a chunk of its own, covered by HomeBarMark.test.tsx; this suite
// checks only where the bar puts it, the width rule it gives it, and what the
// bar does when the mark throws (as a rejected import of its chunk does).
let mockBarMarkFails = false
vi.mock('@/features/home/components/HomeBarMark', () => ({
  HomeBarMark: ({ className }: { className?: string }) => {
    if (mockBarMarkFails) throw new Error('Failed to load chunk')
    return <div role="img" aria-label="Psychic Homily" data-testid="home-bar-mark" className={className} />
  },
}))

const mockCaptureException = vi.fn()
vi.mock('@sentry/nextjs', () => ({
  captureException: (...args: unknown[]) => mockCaptureException(...args),
}))

vi.mock('@/features/notifications/components/NotificationBell', () => ({
  NotificationBell: () => <button data-testid="notification-bell">Bell</button>,
}))

// SearchTrigger opens the global CommandPalette directly; assert the call.
const mockOpenCommandPalette = vi.fn()
vi.mock('@/lib/hooks/common/useCommandPalette', () => ({
  openCommandPalette: () => mockOpenCommandPalette(),
}))

describe('TopBar', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/'
    mockBarMarkFails = false
    mockAuthContext.mockReturnValue(authFixture())
    setStoredNavShortcuts(undefined)
  })

  describe('brand', () => {
    it('renders the brand link to home with the logo', () => {
      render(<TopBar />)
      const brand = screen.getByRole('link', { name: /psychic homily/i })
      expect(brand).toHaveAttribute('href', '/')
      expect(brand.querySelector('img')).toBeInTheDocument()
      expect(screen.getByText('Psychic Homily')).toBeInTheDocument()
    })

    const signedIn = () =>
      authFixture({
        user: { email: 'test@test.com', is_admin: false },
        authStatus: 'authenticated',
      })
    // jsdom applies no stylesheet: the breakpoint classes are the contract.
    const eyeCell = (brand: HTMLElement) => brand.querySelector('img')!.parentElement!

    it('puts the dot wordmark in the eye cell below sm on the signed-in Home tab, and keeps the bar as shipped from sm', async () => {
      mockAuthContext.mockReturnValue(signedIn())
      render(<TopBar />)

      const brand = screen.getByRole('link', { name: 'Psychic Homily, home' })
      const wordmark = await within(brand).findByRole('img', { name: 'Psychic Homily' })
      expect(wordmark).toHaveAttribute('data-testid', 'home-bar-mark')
      // Below a 390px viewport the mark narrows rather than push search out.
      expect(wordmark).toHaveClass('max-w-[calc(100vw-5.25rem)]', 'sm:hidden')
      expect(eyeCell(brand)).toHaveClass('hidden', 'sm:block')
      expect(within(brand).getByText('Psychic Homily')).toHaveClass('hidden', 'sm:inline')
      expect(within(brand).queryByRole('heading')).not.toBeInTheDocument()
    })

    it('shows the eye on the signed-in Home tab when the mark fails to load, and reports it', async () => {
      mockBarMarkFails = true
      vi.spyOn(console, 'error').mockImplementation(() => {})
      mockAuthContext.mockReturnValue(signedIn())
      render(<TopBar />)

      const brand = screen.getByRole('link', { name: 'Psychic Homily, home' })
      // The chunk may still be loading on the first render: wait for the outcome.
      await waitFor(() => expect(eyeCell(brand)).not.toHaveClass('hidden'))
      expect(brand).toHaveAttribute('href', '/')
      expect(within(brand).queryByRole('img', { name: 'Psychic Homily' })).not.toBeInTheDocument()
      expect(mockCaptureException).toHaveBeenCalledWith(expect.any(Error), {
        tags: { section: 'home-bar-mark' },
      })
      vi.mocked(console.error).mockRestore()
    })

    it('keeps the eye on every other route for a signed-in viewer', () => {
      mockAuthContext.mockReturnValue(signedIn())
      mockPathname = '/shows'
      render(<TopBar />)

      const brand = screen.getByRole('link', { name: 'Psychic Homily, home' })
      expect(within(brand).queryByRole('img', { name: 'Psychic Homily' })).not.toBeInTheDocument()
      expect(eyeCell(brand)).not.toHaveClass('hidden')
      expect(within(brand).getByText('Psychic Homily')).toHaveClass('hidden', 'sm:inline')
    })

    it.each<AuthStatus>(['anonymous', 'pending'])(
      'keeps the eye on Home for a viewer not settled as signed in (%s)',
      authStatus => {
        mockAuthContext.mockReturnValue(authFixture({ authStatus }))
        render(<TopBar />)

        const brand = screen.getByRole('link', { name: 'Psychic Homily, home' })
        expect(within(brand).queryByRole('img', { name: 'Psychic Homily' })).not.toBeInTheDocument()
        expect(eyeCell(brand)).not.toHaveClass('hidden')
      }
    )
  })

  describe('search', () => {
    it('renders the search field with placeholder + shortcut', () => {
      render(<TopBar />)
      expect(screen.getByText(/Search shows, artists, labels/)).toBeInTheDocument()
      expect(screen.getByText('⌘K')).toBeInTheDocument()
    })

    it('opens the command palette when the search field is clicked', async () => {
      const user = userEvent.setup()
      render(<TopBar />)
      await user.click(screen.getByRole('button', { name: 'Search shows, artists, labels' }))
      expect(mockOpenCommandPalette).toHaveBeenCalledTimes(1)
    })

    // PSY-1818: below `sm` the field condenses to an icon-only tap target
    // (PSY-1020), but as a responsive form of the SAME button — not a second
    // one. The forked icon button this replaced was always in the DOM beside
    // the field with its own accessible name ("Search"), so assistive tech and
    // tests saw two search controls at every width.
    it('renders exactly one search trigger, under one accessible name', () => {
      render(<TopBar />)
      expect(
        screen.getAllByRole('button', { name: 'Search shows, artists, labels' })
      ).toHaveLength(1)
      expect(screen.queryByRole('button', { name: 'Search' })).not.toBeInTheDocument()
    })

    // Collapsing the two nodes into one split the responsive contract across
    // two files: this bar owns the BOX WIDTH, SearchTrigger owns the CHROME
    // that fills it, and both must switch at the same breakpoint. Diverge and
    // there is a viewport band rendering field chrome inside a 36px box, or a
    // 220px box holding a centred bare icon — CSS-only, so no other test here
    // can see it. Asserts the RELATIONSHIP (same prefix), not the literal `sm`,
    // so moving both together still passes.
    it('grows the search box and the trigger chrome at the same breakpoint', () => {
      const { container } = render(<TopBar />)
      const box = container.querySelector('[role="search"]') as HTMLElement
      const trigger = box.querySelector('button') as HTMLElement
      const breakpointOf = (className: string, utility: string) =>
        className.split(/\s+/).find(c => c.endsWith(`:${utility}`))?.split(':')[0]

      const widthGrowsAt = breakpointOf(box.className, 'w-[220px]')
      const chromeAppearsAt = breakpointOf(trigger.className, 'border')
      expect(widthGrowsAt).toBeDefined()
      expect(chromeAppearsAt).toBe(widthGrowsAt)
    })
  })

  describe('primary nav', () => {
    it('renders the explicit links (incl. Radio, PSY-1057) + the two menus', () => {
      render(<TopBar />)
      expect(screen.getByRole('link', { name: 'Home' })).toHaveAttribute('href', '/')
      expect(screen.getByRole('link', { name: 'Graph' })).toHaveAttribute('href', '/graph')
      expect(screen.getByRole('link', { name: 'Radio' })).toHaveAttribute('href', '/radio')
      expect(screen.getByRole('button', { name: 'Browse the catalog' })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Contribute' })).toBeInTheDocument()
    })

    // The bar has one markup for both nav layouts: the primary nav is always
    // in it and hides itself by CSS in the side layout (PrimaryNav.test.tsx
    // pins the classes).
    it('holds the primary nav landmark', () => {
      render(<TopBar />)
      const bar = screen.getByRole('banner')
      expect(within(bar).getByRole('navigation', { name: 'Primary' })).toBeInTheDocument()
    })
  })

  // Which of the two width rules the bar is under is CSS only, and jsdom
  // loads none, so it is read off the classes. The browser spec
  // (nav-shortcuts-bars) measures both rules laid out.
  describe('which links may drop', () => {
    const signInAsProfileViewer = () =>
      mockAuthContext.mockReturnValue(
        authFixture({
          user: { id: PROFILE_VIEWER_ID, email: 'test@test.com', is_admin: false },
          authStatus: 'authenticated',
        })
      )
    const widthClasses = (container: HTMLElement) => {
      const search = container.querySelector('[role="search"]') as HTMLElement
      const linkGroup = screen.getByRole('navigation', { name: 'Primary' })
        .parentElement as HTMLElement
      return {
        search: search.className.split(/\s+/),
        linkGroup: linkGroup.className.split(/\s+/),
      }
    }

    it('never narrows the default links: the search field has no floor to stop at', () => {
      signInAsProfileViewer()
      const { container } = render(<TopBar />)
      const { search, linkGroup } = widthClasses(container)
      expect(search).toContain('xl:w-[320px]')
      expect(search).not.toContain('xl:min-w-[160px]')
      expect(linkGroup).toContain('shrink-0')
      expect(linkGroup).not.toContain('xl:shrink')
    })

    it("keeps a saved copy of the default links on the default rule", () => {
      signInAsProfileViewer()
      setStoredNavShortcuts({
        version: 1,
        top_bar: ['home', 'shows', 'radio', 'artists', 'graph', 'atlas'],
      })
      const { container } = render(<TopBar />)
      const { search, linkGroup } = widthClasses(container)
      expect(search).toContain('xl:w-[320px]')
      expect(linkGroup).not.toContain('xl:shrink')
    })

    it("lets a person's own links narrow once the search field is at its floor", () => {
      signInAsProfileViewer()
      setStoredNavShortcuts({ version: 1, top_bar: ['atlas', 'shows'] })
      const { container } = render(<TopBar />)
      const { search, linkGroup } = widthClasses(container)
      expect(search).toContain('xl:min-w-[160px]')
      expect(search).not.toContain('xl:w-[320px]')
      expect(linkGroup).toContain('xl:shrink')
    })

    it('keeps a signed-out viewer on the default rule whatever a stale profile stores', () => {
      setStoredNavShortcuts({ version: 1, top_bar: ['atlas', 'shows'] })
      const { container } = render(<TopBar />)
      const { search, linkGroup } = widthClasses(container)
      expect(search).toContain('xl:w-[320px]')
      expect(linkGroup).not.toContain('xl:shrink')
    })
  })

  // PSY-1818: the flip itself (both directions, the theme="system" regression,
  // the undefined-during-hydration case) belongs to useThemeToggle and is
  // covered once, in mode-toggle.test.tsx. What is TopBar's own is that its
  // button is wired to that hook at all.
  describe('theme toggle', () => {
    it('renders a bare sun/moon toggle', () => {
      render(<TopBar />)
      expect(screen.getByRole('button', { name: 'Toggle theme' })).toBeInTheDocument()
    })

    it('flips the theme through useThemeToggle when clicked', async () => {
      const user = userEvent.setup()
      render(<TopBar />)
      await user.click(screen.getByRole('button', { name: 'Toggle theme' }))
      expect(mockSetTheme).toHaveBeenCalledTimes(1)
      expect(mockSetTheme).toHaveBeenCalledWith('light')
    })
  })

  describe('account cluster', () => {
    it('shows the login link and no Submit CTA when unauthenticated', () => {
      render(<TopBar />)
      expect(screen.getAllByText('login / sign-up').length).toBeGreaterThanOrEqual(1)
      // + Submit is an authenticated-only CTA; anon keeps Submit in the
      // Contribute menu (OQ-2).
      expect(screen.queryByRole('link', { name: '+ Submit' })).not.toBeInTheDocument()
    })

    it('shows the + Submit CTA, avatar, and notification bell when authenticated', () => {
      mockAuthContext.mockReturnValue(
        authFixture({ user: { email: 'test@test.com', first_name: 'John', last_name: 'Doe', is_admin: false }, authStatus: 'authenticated' })
      )
      render(<TopBar />)
      expect(screen.getByRole('button', { name: 'User menu' })).toBeInTheDocument()
      expect(screen.getByText('JD')).toBeInTheDocument()
      expect(screen.getByTestId('notification-bell')).toBeInTheDocument()
      expect(screen.getByRole('link', { name: '+ Submit' })).toHaveAttribute('href', '/shows/submit')
    })

    // PSY-1986. Two pending cells that differ only in `isLoading`: the profile
    // is in flight (true), or a non-definitive failure (5xx, 429, network,
    // 403) has left the query errored without settling the viewer (false).
    // Nothing under test reads `isLoading`, which is the point: the bar keeps
    // the /auth route and suppresses every control that names a viewer in
    // both, so a gate written on `isLoading` fails one cell or the other.
    it.each([
      ['while the profile is in flight', true],
      ['after the profile failed without settling', false],
    ])('keeps the login link and asserts no identity %s', (_label, isLoading) => {
      mockAuthContext.mockReturnValue(authFixture({ authStatus: 'pending', isLoading }))
      render(<TopBar />)
      expect(screen.getByText('login / sign-up')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'User menu' })).not.toBeInTheDocument()
      expect(screen.queryByRole('link', { name: '+ Submit' })).not.toBeInTheDocument()
      expect(screen.queryByTestId('notification-bell')).not.toBeInTheDocument()
      // No spinner either. Lucide's Loader2 renders a bare svg with no role,
      // so the class is what this assertion has to look for.
      expect(document.querySelector('.animate-spin')).toBeNull()
    })

    // PSY-2002. The link carries the page the viewer is on, so signing in
    // from the bar returns them to it rather than to the site root. Built
    // during render, so it carries the pathname without the query string:
    // there is no browser location in the markup this also produces.
    it.each(['pending', 'anonymous'] as const)(
      'sends the %s viewer back to the page they were on',
      authStatus => {
        mockPathname = '/artists/calexico'
        mockAuthContext.mockReturnValue(authFixture({ authStatus }))
        render(<TopBar />)
        expect(
          screen.getByRole('link', { name: 'login / sign-up' })
        ).toHaveAttribute('href', '/auth?returnTo=%2Fartists%2Fcalexico')
      }
    )

    // Every page's link names that page, so a crawler following them would
    // request one sign-in URL per page it reads.
    it.each(['pending', 'anonymous'] as const)(
      'marks the %s viewer\'s sign-in link nofollow',
      authStatus => {
        mockPathname = '/artists/calexico'
        mockAuthContext.mockReturnValue(authFixture({ authStatus }))
        render(<TopBar />)
        const rel = screen.getByRole('link', { name: 'login / sign-up' }).getAttribute('rel')
        expect(rel?.split(' ')).toContain('nofollow')
      }
    )

    // The pending and settled-anonymous slots are the SAME markup, which is
    // what keeps the row from reflowing when a pending read settles to
    // anonymous. The comparison is of the whole SLOT, not of the link alone:
    // a pending branch that rendered this link beside a spacer or a spinner
    // would reflow and would still match on the link.
    it('renders the pending slot identically to the settled-anonymous slot', () => {
      const slotOf = (authStatus: AuthStatus) => {
        mockAuthContext.mockReturnValue(authFixture({ authStatus }))
        const { unmount } = render(<TopBar />)
        const slot = screen.getByText('login / sign-up').parentElement
        const html = slot?.innerHTML
        unmount()
        return html
      }
      expect(slotOf('pending')).toEqual(slotOf('anonymous'))
    })

    // The override built at login makes the viewer authenticated before the
    // profile query resolves, with `isLoading` still true. Gating on that
    // would hold the signed-in cluster back until the profile landed.
    it('shows the authenticated cluster as soon as auth settles, even mid-fetch', () => {
      mockAuthContext.mockReturnValue(
        authFixture({
          user: { email: 'test@test.com', first_name: 'John', last_name: 'Doe', is_admin: false },
          authStatus: 'authenticated',
          isLoading: true,
        })
      )
      render(<TopBar />)
      expect(screen.getByRole('button', { name: 'User menu' })).toBeInTheDocument()
      expect(screen.getByRole('link', { name: '+ Submit' })).toBeInTheDocument()
    })

    it('opens the account dropdown with profile, admin, and sign out for an admin', async () => {
      mockAuthContext.mockReturnValue(
        authFixture({ user: { email: 'admin@test.com', first_name: 'Ada', last_name: 'Min', is_admin: true }, authStatus: 'authenticated' })
      )
      const user = userEvent.setup()
      render(<TopBar />)
      await user.click(screen.getByRole('button', { name: 'User menu' }))
      expect(await screen.findByRole('menuitem', { name: 'Profile' })).toBeInTheDocument()
      expect(screen.getByRole('menuitem', { name: 'Admin' })).toBeInTheDocument()
      expect(screen.getByText('Ada Min')).toBeInTheDocument()
      expect(screen.getByText('admin@test.com')).toBeInTheDocument()
      await user.click(screen.getByRole('menuitem', { name: 'Sign out' }))
      expect(mockLogout).toHaveBeenCalledTimes(1)
    })

    it('does not show the Admin item for a non-admin', async () => {
      mockAuthContext.mockReturnValue(
        authFixture({ user: { email: 'user@test.com', first_name: 'Reg', is_admin: false }, authStatus: 'authenticated' })
      )
      const user = userEvent.setup()
      render(<TopBar />)
      await user.click(screen.getByRole('button', { name: 'User menu' }))
      expect(await screen.findByRole('menuitem', { name: 'Profile' })).toBeInTheDocument()
      expect(screen.queryByRole('menuitem', { name: 'Admin' })).not.toBeInTheDocument()
    })

    // PSY-1025: "Profile" lands the user on their OWN public identity view,
    // not the settings form.
    it('points "Profile" at the user public identity page when they have a username', async () => {
      mockAuthContext.mockReturnValue(
        authFixture({ user: { email: 'user@test.com', username: 'reggie', is_admin: false }, authStatus: 'authenticated' })
      )
      const user = userEvent.setup()
      render(<TopBar />)
      await user.click(screen.getByRole('button', { name: 'User menu' }))
      const profileItem = await screen.findByRole('menuitem', { name: 'Profile' })
      expect(profileItem).toHaveAttribute('href', '/users/reggie')
    })

    it('falls back "Profile" to /users/me (claim-username self view) when the user has no username', async () => {
      // PSY-1045: previously fell back to /profile (settings); now lands on
      // the claim-username self view so the user still gets the profile
      // experience before picking a handle.
      mockAuthContext.mockReturnValue(
        authFixture({ user: { email: 'user@test.com', is_admin: false }, authStatus: 'authenticated' })
      )
      const user = userEvent.setup()
      render(<TopBar />)
      await user.click(screen.getByRole('button', { name: 'User menu' }))
      const profileItem = await screen.findByRole('menuitem', { name: 'Profile' })
      expect(profileItem).toHaveAttribute('href', '/users/me')
    })

    // PSY-1486: desktop UserMenu Settings → /profile (parity with the retired hamburger sheet).
    it('points "Settings" at the /profile editor', async () => {
      mockAuthContext.mockReturnValue(
        authFixture({ user: { email: 'user@test.com', username: 'reggie', is_admin: false }, authStatus: 'authenticated' })
      )
      const user = userEvent.setup()
      render(<TopBar />)
      await user.click(screen.getByRole('button', { name: 'User menu' }))
      const settingsItem = await screen.findByRole('menuitem', { name: 'Settings' })
      expect(settingsItem).toHaveAttribute('href', '/profile')
    })
  })

  // The top bar is public chrome: it must carry no admin-only surface for ANY
  // user on ANY route, which is what these guard. The admin drawer lives in
  // app/admin/layout.tsx (PSY-1817) — its behavior is covered by
  // AdminMobileDrawer.test.tsx and its mount by app/admin/layout.test.tsx.
  describe('no admin chrome (PSY-1817)', () => {
    it('renders no hamburger for the public', () => {
      render(<TopBar />)
      expect(screen.queryByRole('button', { name: 'Open admin menu' })).not.toBeInTheDocument()
    })

    it('renders no admin drawer trigger even for an admin on /admin', () => {
      mockPathname = '/admin'
      mockAuthContext.mockReturnValue(
        authFixture({ user: { email: 'admin@test.com', is_admin: true }, authStatus: 'authenticated' })
      )
      render(<TopBar />)
      expect(screen.queryByRole('button', { name: 'Open admin menu' })).not.toBeInTheDocument()
    })
  })
})
