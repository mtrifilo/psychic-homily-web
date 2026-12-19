import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { BottomTabBar } from './BottomTabBar'
import { NAV_VIEWERS, composeBrowseSheet, legalSheetRows, sidebarGroups } from './navData'
import { BOTTOM_BAR_SLOT_COUNT, bottomBarHrefs, resolveNavShortcuts } from './navShortcuts'
import {
  BOTTOM_TAB_BAR_BOX,
  BOTTOM_TAB_BAR_DISPLAY,
  displayUtilities,
} from '@/test/layoutContracts'
import type { AuthStatus } from '@/lib/context/AuthContext'
import { makeAuthFixture, type MockAuthContextValue } from '@/test/authFixture'
import { installMatchMedia } from '@/test/mocks/matchMedia'
import { setPendingLinkHref } from '@/test/mocks/nextLink'
import { PROFILE_VIEWER_ID, setStoredNavShortcuts } from '@/test/mocks/authProfile'

let mockPathname = '/'
const mockRouter = vi.hoisted(() => ({ prefetch: vi.fn() }))
vi.mock('next/navigation', () => ({
  usePathname: () => mockPathname,
  useRouter: () => mockRouter,
}))

// next/link stands in as a plain anchor so the sheet rows' prefetch posture is
// assertable. SheetClose wraps these rows in a Radix Slot, which passes a ref
// down; the shared stub spreads it onto the anchor.
vi.mock('next/link', () => import('@/test/mocks/nextLink'))

const mockLogout = vi.fn()
type MockUser = { id?: string; email: string; username?: string; is_admin: boolean }

// The same shared builder TopBar.test.tsx uses (test/authFixture.ts), because
// the two bars gate the Account affordance on the same signal and must be
// described in the same terms.
const authFixture = makeAuthFixture<MockUser>(mockLogout)

const mockAuthContext = vi.fn<() => MockAuthContextValue<MockUser>>(() =>
  authFixture()
)
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => mockAuthContext(),
}))

// The profile query, for the one thing the bar reads from it: the account's
// stored tabs. Each test states the document it exercises.
vi.mock('@/features/auth/hooks/useAuth', () => import('@/test/mocks/authProfile'))

// The unread badge's data source (PSY-1819). Mocked rather than provided via a
// QueryClient so these tests state the COUNT they exercise; the hook's own
// auth-gating and cache-sharing are covered in features/notifications/hooks.
const mockUnreadCount = vi.fn(() => 0)
vi.mock('@/features/notifications/hooks', () => ({
  useUnreadNotificationCount: () => mockUnreadCount(),
}))

// The Account sheet's Cookie preferences row calls the same openPreferences
// the footer and the banner call; BottomTabBar.legalRows.test.tsx runs it
// against the real provider and dialog.
const mockOpenPreferences = vi.fn()
vi.mock('@/lib/context/CookieConsentContext', () => ({
  useCookieConsent: () => ({ openPreferences: mockOpenPreferences }),
}))

// No `theme` field on purpose: the sheet reads useThemeToggle, which keys off
// resolvedTheme alone. Advertising a `theme` the tree cannot observe is what
// made the removed theme="system" duplicate here look meaningful; that rule is
// pinned once, in mode-toggle.test.tsx.
const mockResolvedTheme = 'dark'
const mockSetTheme = vi.fn()
vi.mock('next-themes', () => ({
  useTheme: () => ({
    resolvedTheme: mockResolvedTheme,
    setTheme: mockSetTheme,
  }),
}))

/** The bar's tab row: the grid whose children are the five cells. */
function barGrid(container: HTMLElement): Element | null {
  return container.querySelector('nav[aria-label="Mobile navigation"] > div')
}

// The signed-in viewer is the account the stand-in profile names, as the
// context and the profile are for one session.
function authedAs(user: MockUser) {
  mockAuthContext.mockReturnValue(
    authFixture({ user: { id: PROFILE_VIEWER_ID, ...user }, authStatus: 'authenticated' })
  )
}

describe('BottomTabBar', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/'
    mockUnreadCount.mockReturnValue(0)
    mockAuthContext.mockReturnValue(authFixture())
    setStoredNavShortcuts(undefined)
  })

  // Mobile-reachability guard for the default bars, per viewer. The top bar's
  // default links and the side rail compose from the same canonical tables the
  // mobile surfaces render, and a destination with no menu of its own that a
  // viewer's bar does not hold (Radio, once signed in) is in that viewer's
  // Discover group by construction (navData's composeBrowseSheet). What this
  // still fences: an inline literal added to either desktop list, a rail entry
  // composed from the account tables (which the mobile sheets don't render),
  // or a default top bar link with no menu table that is missing from
  // Discover.
  it.each(NAV_VIEWERS)(
    'keeps every default top bar link + rail destination reachable on mobile for a %s viewer',
    viewer => {
      const { bottomBar, topBar } = resolveNavShortcuts(viewer, undefined)
      const barHrefs = bottomBarHrefs(bottomBar)
      const mobile = [...barHrefs, ...composeBrowseSheet(viewer, barHrefs).hrefs]
      const desktop = [...topBar.map(link => link.destination), ...sidebarGroups.flatMap(g => g.items)]
      for (const link of desktop) {
        if (link.external) continue
        expect(mobile).toContain(link.href)
      }
    }
  )

  // Five equal cells whatever fills the middle three: Home, the viewer's
  // tabs, Account. The cell count is coupled to the bar's literal grid-cols-N;
  // a sixth child would wrap Account onto a second row outside the fixed bar
  // height.
  it.each(NAV_VIEWERS)(
    'pins the bar grid to Home + the three tabs + Account for a %s viewer',
    viewer => {
      if (viewer === 'signed-in') authedAs({ email: 'user@test.com', is_admin: false })
      const { container } = render(<BottomTabBar />)
      const grid = barGrid(container)
      const columns = BOTTOM_BAR_SLOT_COUNT + 2
      expect(grid?.className).toContain(`grid-cols-${columns}`)
      expect(grid?.children).toHaveLength(columns)
    }
  )

  // The bar hides exactly where a desktop nav appears: PrimaryNav in the top
  // layout, the side rail in the side layout. The three display lists are
  // built from one breakpoint in layoutContracts, so changing the bar's alone
  // fails here instead of leaving tablets with two navs or none.
  it('hides from the breakpoint the desktop nav displays at, and carries no other display utility', () => {
    const { container } = render(<BottomTabBar />)
    const bar = container.querySelector('nav[aria-label="Mobile navigation"]')
    expect(displayUtilities(bar!)).toEqual(BOTTOM_TAB_BAR_DISPLAY)
  })

  // Floating overlays that must stay clear of the bar (the first-save hint)
  // find it by this attribute; FirstSaveHint.test pins what they do with it.
  it('carries the hook floating overlays measure', () => {
    const { container } = render(<BottomTabBar />)
    expect(
      container.querySelector('nav[aria-label="Mobile navigation"]')
    ).toHaveAttribute('data-bottom-tab-bar')
  })

  // PSY-1820 geometry contract. The bar must RENDER exactly the height every
  // other surface RESERVES for it, or page content slides under the bar.
  //
  // What these tests actually prove, precisely: that the two components still
  // spell the same expression. They do NOT evaluate it — jsdom computes no
  // layout, and env()/calc() never resolve here. The arithmetic itself (that
  // the expression yields the bar's true box) was checked in a real engine and
  // has to be re-checked in one; do not read a green suite as proof of the
  // pixels.
  describe('geometry', () => {
    // BOTTOM_TAB_BAR_BOX is the shared copy AppShell.test.tsx asserts from the
    // other side as `pb-[…]`, so editing one component's class text without the
    // other fails here rather than silently shipping.
    it('renders at exactly the height AppShell reserves for it', () => {
      const { container } = render(<BottomTabBar />)
      expect(container.querySelector('nav[aria-label="Mobile navigation"]')).toHaveClass(
        `h-[${BOTTOM_TAB_BAR_BOX}]`
      )
    })

    // --bottom-tab-bar-height INCLUDES the border, and the box is border-box,
    // so the row must derive its height from the bar (h-full). Any restated
    // height — the old h-[var(--bottom-tab-bar-height)], h-14, h-[3.5rem] —
    // renders taller than the reservation, which is the bug this exists to
    // prevent. h-full is the only spelling that cannot drift, so assert it
    // positively rather than blacklisting one wrong spelling.
    it('derives the tab row from the bar box instead of restating a height', () => {
      const { container } = render(<BottomTabBar />)
      const grid = barGrid(container)
      expect(grid).toHaveClass('h-full')
    })

    // --bottom-tab-bar-height hardcodes this border as `+ 1px`, and CSS cannot
    // read a Tailwind class back. `border-t` is Tailwind's 1px default, so
    // swapping it for border-t-2 (or dropping it for a shadow) silently makes
    // every subtractor in the app wrong again — the exact PSY-1820 defect.
    // Pinning the class is what makes that edit fail here instead of on a
    // phone. If you change it, change the var in globals.css in the same edit.
    it('keeps the 1px border the height variable reserves for it', () => {
      const { container } = render(<BottomTabBar />)
      expect(container.querySelector('nav[aria-label="Mobile navigation"]')).toHaveClass(
        'border-t'
      )
    })

    // viewport-fit=cover makes the left/right insets nonzero in landscape, so
    // the outermost tabs would otherwise sit under the notch / rounded corner.
    // Padding (not an inset-x offset) so the background still reaches both
    // screen edges.
    it('insets its tabs from the landscape notch band', () => {
      const { container } = render(<BottomTabBar />)
      expect(container.querySelector('nav[aria-label="Mobile navigation"]')).toHaveClass(
        'pl-[env(safe-area-inset-left)]',
        'pr-[env(safe-area-inset-right)]'
      )
    })
  })

  describe('tabs', () => {
    it('renders the three primary link tabs with their destinations', () => {
      render(<BottomTabBar />)
      expect(screen.getByRole('link', { name: 'Home' })).toHaveAttribute('href', '/')
      expect(screen.getByRole('link', { name: 'Shows' })).toHaveAttribute('href', '/shows')
      expect(screen.getByRole('link', { name: 'Radio' })).toHaveAttribute('href', '/radio')
      expect(screen.queryByRole('link', { name: 'Library' })).not.toBeInTheDocument()
    })

    // Product Designs P1a (2076:26 / 2077:22).
    it('gives a signed-in viewer Library in the third tab, in place of Radio', () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      const { container } = render(<BottomTabBar />)
      const grid = barGrid(container)!
      const links = [...grid.querySelectorAll(':scope > a')]
      expect(links.map(a => a.textContent)).toEqual(['Home', 'Shows', 'Library'])
      expect(screen.getByRole('link', { name: 'Library' })).toHaveAttribute('href', '/library')
      expect(screen.queryByRole('link', { name: 'Radio' })).not.toBeInTheDocument()
    })

    // An unsettled viewer gets the bar that names nobody, as the Account cell
    // does: a backend failure must not hand out a signed-in bar it cannot back.
    it('keeps Radio in the bar while auth is unsettled', () => {
      mockAuthContext.mockReturnValue(authFixture({ authStatus: 'pending' }))
      render(<BottomTabBar />)
      expect(screen.getByRole('link', { name: 'Radio' })).toHaveAttribute('href', '/radio')
      expect(screen.queryByRole('link', { name: 'Library' })).not.toBeInTheDocument()
    })

    // /library is both the signed-in bar's tab and an Account-sheet row; the
    // tab takes it so exactly one tab lights up.
    it('lights Library, not Account, on /library when signed in', () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      mockPathname = '/library'
      render(<BottomTabBar />)
      expect(screen.getByRole('link', { name: 'Library' })).toHaveAttribute('aria-current', 'page')
      expect(screen.getByRole('button', { name: 'Account' })).not.toHaveAttribute('aria-current')
      expect(screen.getByRole('button', { name: 'Browse' })).not.toHaveAttribute('aria-current')
    })

    // Radio is a Browse-sheet destination once signed in, so its routes light
    // Browse.
    it('lights Browse on a Radio route when signed in', () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      mockPathname = '/radio/kexp'
      render(<BottomTabBar />)
      expect(screen.getByRole('button', { name: 'Browse' })).toHaveAttribute('aria-current', 'page')
    })

    // On /atlas the tab bar's links are the primary destinations that re-arm
    // their prefetch once the map is up; the sheet rows never prefetch.
    it('re-arms the tab links on /atlas once the map is up, and only them', async () => {
      // A fresh module graph, so releasing this copy of the page-load signal
      // leaves the rest of the file's BottomTabBar untouched.
      vi.resetModules()
      const { markAtlasMapReady } = await import('@/lib/atlasMapReady')
      const { BottomTabBar: FreshTabBar } = await import('./BottomTabBar')
      mockPathname = '/atlas'
      const tabNames = ['Home', 'Shows', 'Radio']
      const user = userEvent.setup()
      const { rerender } = render(<FreshTabBar />)
      for (const name of tabNames) {
        expect(screen.getByRole('link', { name })).toHaveAttribute('data-prefetch', 'false')
      }
      act(() => markAtlasMapReady())
      rerender(<FreshTabBar />)
      for (const name of tabNames) {
        expect(screen.getByRole('link', { name })).toHaveAttribute('data-prefetch', 'default')
      }
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      const sheet = await screen.findByRole('dialog')
      for (const row of within(sheet).getAllByRole('link')) {
        expect(row).toHaveAttribute('data-prefetch', 'false')
      }
    })

    it('renders the Browse tab as a sheet trigger', () => {
      render(<BottomTabBar />)
      expect(screen.getByRole('button', { name: 'Browse' })).toBeInTheDocument()
    })

    it('marks the tab matching the current route with aria-current', () => {
      mockPathname = '/shows'
      render(<BottomTabBar />)
      expect(screen.getByRole('link', { name: 'Shows' })).toHaveAttribute('aria-current', 'page')
      expect(screen.getByRole('link', { name: 'Home' })).not.toHaveAttribute('aria-current')
    })

    it('marks Home active only on the exact root route', () => {
      mockPathname = '/radio/kexp'
      render(<BottomTabBar />)
      expect(screen.getByRole('link', { name: 'Home' })).not.toHaveAttribute('aria-current')
      expect(screen.getByRole('link', { name: 'Radio' })).toHaveAttribute('aria-current', 'page')
    })

    it('lights Browse for a long-tail destination route', () => {
      mockPathname = '/artists/some-artist'
      render(<BottomTabBar />)
      expect(screen.getByRole('button', { name: 'Browse' })).toHaveAttribute('aria-current', 'page')
    })

    it('gives Shows (not Browse) the shared /shows/submit route', () => {
      // /shows/submit is both a Shows descendant and a Browse-sheet destination;
      // primary tabs win so exactly one tab lights up.
      mockPathname = '/shows/submit'
      render(<BottomTabBar />)
      expect(screen.getByRole('link', { name: 'Shows' })).toHaveAttribute('aria-current', 'page')
      expect(screen.getByRole('button', { name: 'Browse' })).not.toHaveAttribute('aria-current')
    })
  })

  // Product Designs XakQQ0nYGqnt77PrHKO9IE, board 2417:59.
  describe('chosen tabs', () => {
    const signedIn = () => authedAs({ email: 'user@test.com', is_admin: false })
    const cellNames = (container: HTMLElement) =>
      Array.from(barGrid(container)!.children).map(cell => cell.textContent)

    it('shows a signed-in person their own tabs between Home and Account, in their order', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['atlas', 'browse', 'radio'] })
      const { container } = render(<BottomTabBar />)
      expect(cellNames(container)).toEqual(['Home', 'Atlas', 'Browse', 'Radio', 'Account'])
      expect(screen.getByRole('link', { name: 'Atlas' })).toHaveAttribute('href', '/atlas')
      expect(screen.getByRole('button', { name: 'Browse' })).toHaveAttribute(
        'aria-haspopup',
        'dialog'
      )
    })

    it('lets Browse leave the bar', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['shows', 'atlas', 'radio'] })
      const { container } = render(<BottomTabBar />)
      expect(cellNames(container)).toEqual(['Home', 'Shows', 'Atlas', 'Radio', 'Account'])
      expect(screen.queryByRole('button', { name: 'Browse' })).not.toBeInTheDocument()
    })

    // The stored tabs are an account's. A viewer the bar cannot name gets the
    // bar that names nobody, whatever the profile cache still holds.
    it.each<AuthStatus>(['anonymous', 'pending'])(
      'keeps the default tabs for a viewer whose auth is %s',
      authStatus => {
        mockAuthContext.mockReturnValue(authFixture({ authStatus }))
        setStoredNavShortcuts({ version: 1, bottom_bar: ['atlas', 'tags', 'charts'] })
        const { container } = render(<BottomTabBar />)
        expect(cellNames(container)).toEqual(['Home', 'Shows', 'Radio', 'Browse', 'Account'])
      }
    )

    it('keeps the default tabs when a stored tab is one this build does not know', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['atlas', 'no_such_page', 'browse'] })
      const { container } = render(<BottomTabBar />)
      expect(cellNames(container)).toEqual(['Home', 'Shows', 'Library', 'Browse', 'Account'])
    })

    it('swaps the tabs in place when the person saves different ones', () => {
      signedIn()
      const { container, rerender } = render(<BottomTabBar />)
      expect(cellNames(container)).toEqual(['Home', 'Shows', 'Library', 'Browse', 'Account'])
      setStoredNavShortcuts({ version: 1, bottom_bar: ['radio', 'atlas', 'browse'] })
      rerender(<BottomTabBar />)
      expect(cellNames(container)).toEqual(['Home', 'Radio', 'Atlas', 'Browse', 'Account'])
    })

    // After a sign-in to another account whose profile read failed, the
    // profile query still holds the previous account's payload.
    it('ignores tabs stored for a different account than the one signed in', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['atlas', 'browse', 'radio'] }, '8')
      const { container } = render(<BottomTabBar />)
      expect(cellNames(container)).toEqual(['Home', 'Shows', 'Library', 'Browse', 'Account'])
    })

    // With Shows off the bar the sheet lists it, beside Submit a Show.
    it('marks one Browse sheet row, the nearest, on a route under two of them', async () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['atlas', 'radio', 'browse'] })
      mockPathname = '/shows/submit'
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      const sheet = await screen.findByRole('dialog', { name: 'Browse' })
      expect(within(sheet).getByRole('link', { name: 'Submit a Show' })).toHaveClass('bg-accent')
      expect(within(sheet).getByRole('link', { name: 'Shows' })).not.toHaveClass('bg-accent')
    })

    // A bar a person filled can hold a page and a page beneath it; only the
    // nearer one is where they are.
    it('lights the nearest tab when the bar holds a page and a page beneath it', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['shows', 'submit_show', 'browse'] })
      mockPathname = '/shows/submit'
      const { unmount } = render(<BottomTabBar />)
      expect(screen.getByRole('link', { name: 'Submit a Show' })).toHaveAttribute(
        'aria-current',
        'page'
      )
      expect(screen.getByRole('link', { name: 'Shows' })).not.toHaveAttribute('aria-current')
      unmount()

      mockPathname = '/shows/some-show'
      render(<BottomTabBar />)
      expect(screen.getByRole('link', { name: 'Shows' })).toHaveAttribute('aria-current', 'page')
      expect(screen.getByRole('link', { name: 'Submit a Show' })).not.toHaveAttribute(
        'aria-current'
      )
    })

    it('lights Account on /library once Library is off the bar', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['shows', 'atlas', 'browse'] })
      mockPathname = '/library'
      render(<BottomTabBar />)
      expect(screen.getByRole('button', { name: 'Account' })).toHaveAttribute(
        'aria-current',
        'page'
      )
      expect(screen.getByRole('button', { name: 'Browse' })).not.toHaveAttribute('aria-current')
    })

    it('lists in the Browse sheet the Discover pages the chosen tabs dropped', async () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['atlas', 'tags', 'browse'] })
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      const sheet = await screen.findByRole('dialog', { name: 'Browse' })
      const rows = within(sheet).getAllByRole('link').map(a => a.textContent)
      expect(rows.slice(0, 4)).toEqual(['Shows', 'Radio', 'Library', 'Graph'])
      // Atlas is on the bar, so Discover leaves it out. Tags is a menu page:
      // its group lists it bar or no bar.
      expect(rows).not.toContain('Atlas')
      expect(rows).toContain('Tags')
    })

    // jsdom lays nothing out, so the wrap itself is checked in a browser. This
    // pins what makes it possible: the name sits in its own two-line box, and
    // the tab's name for assistive tech is still the plain label.
    it('sets each tab name in a box that wraps onto two lines', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['show_submissions', 'leaderboard', 'browse'] })
      render(<BottomTabBar />)
      for (const name of ['Show Submissions', 'Leaderboard']) {
        const label = within(screen.getByRole('link', { name })).getByText(name)
        const classes = label.className.split(/\s+/)
        // From 390px: the clamp box, where a word too wide for its tab breaks.
        expect(classes).toContain('min-[390px]:line-clamp-2')
        expect(classes).toContain('min-[390px]:wrap-anywhere')
        // Hyphenation would also split a name that wraps cleanly between
        // its words, in browsers the test Chromium cannot stand in for.
        expect(label.className).not.toContain('hyphens-auto')
      }
      const browse = within(screen.getByRole('button', { name: 'Browse' })).getByText('Browse')
      expect(browse.className.split(/\s+/)).toContain('min-[390px]:line-clamp-2')
    })

    // Under 390px a tab is narrower than some single words. What the browser
    // spec measures comes from these classes: the word-breaking rule and the
    // clamp box stop below 390px, where the label is a plain block two lines
    // tall that ends a too-wide word in an ellipsis.
    it('under 390px keeps words whole and ends a too-wide word in an ellipsis', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['show_submissions', 'leaderboard', 'browse'] })
      render(<BottomTabBar />)
      const labels = [
        within(screen.getByRole('link', { name: 'Show Submissions' })).getByText('Show Submissions'),
        within(screen.getByRole('link', { name: 'Leaderboard' })).getByText('Leaderboard'),
        within(screen.getByRole('button', { name: 'Browse' })).getByText('Browse'),
        within(screen.getByRole('link', { name: 'Home' })).getByText('Home'),
      ]
      for (const label of labels) {
        const classes = label.className.split(/\s+/)
        expect(classes).toEqual(
          expect.arrayContaining([
            'max-[390px]:block',
            'max-[390px]:max-h-[30px]',
            'max-[390px]:overflow-hidden',
            'max-[390px]:text-ellipsis',
          ])
        )
        // Unprefixed, either would apply under 390px too and split a word.
        expect(classes).not.toContain('wrap-anywhere')
        expect(classes).not.toContain('line-clamp-2')
      }
    })

    it('under 390px tightens only a name with a word of ten letters or more', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['show_submissions', 'collections', 'shows'] })
      render(<BottomTabBar />)
      const tightened = (role: 'link' | 'button', name: string) =>
        within(screen.getByRole(role, { name }))
          .getByText(name)
          .className.split(/\s+/)
          .includes('max-[390px]:tracking-[-0.04em]')
      // "Submissions" and "Collections" have eleven letters.
      expect(tightened('link', 'Show Submissions')).toBe(true)
      expect(tightened('link', 'Collections')).toBe(true)
      expect(tightened('link', 'Shows')).toBe(false)
      expect(tightened('link', 'Home')).toBe(false)
      expect(tightened('button', 'Account')).toBe(false)
    })

    // "Contribute" has exactly ten letters: the shortest word that sets its
    // name tighter.
    it('counts a word of exactly ten letters as long', () => {
      signedIn()
      setStoredNavShortcuts({ version: 1, bottom_bar: ['contribute', 'festivals', 'shows'] })
      render(<BottomTabBar />)
      const classesOf = (name: string) =>
        within(screen.getByRole('link', { name })).getByText(name).className.split(/\s+/)
      expect(classesOf('Contribute hub')).toContain('max-[390px]:tracking-[-0.04em]')
      // "Festivals" has nine.
      expect(classesOf('Festivals')).not.toContain('max-[390px]:tracking-[-0.04em]')
    })
  })

  // Product Designs XakQQ0nYGqnt77PrHKO9IE, board 2419:6890.
  describe('Browse row in the Account sheet', () => {
    const openAccountWithoutBrowseTab = async () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      setStoredNavShortcuts({ version: 1, bottom_bar: ['shows', 'atlas', 'radio'] })
      const user = userEvent.setup()
      const view = render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Account' }))
      const sheet = await screen.findByRole('dialog', { name: 'Account' })
      return { user, sheet, ...view }
    }

    it('leads the sheet when Browse is off the bar', async () => {
      const { sheet } = await openAccountWithoutBrowseTab()
      const nav = within(sheet).getByRole('navigation', { name: 'Account' })
      const first = nav.firstElementChild!
      expect(first.tagName).toBe('BUTTON')
      expect(first).toHaveTextContent('Browse')
      expect(within(sheet).getByRole('link', { name: 'Notifications' })).toBeInTheDocument()
    })

    it('is absent while Browse has its tab', async () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Account' }))
      const sheet = await screen.findByRole('dialog', { name: 'Account' })
      expect(within(sheet).queryByRole('button', { name: 'Browse' })).not.toBeInTheDocument()
    })

    it('turns the open sheet into the Browse list, with every page the bar does not hold', async () => {
      const { user, sheet } = await openAccountWithoutBrowseTab()
      await user.click(within(sheet).getByRole('button', { name: 'Browse' }))

      const browse = await screen.findByRole('dialog', { name: 'Browse' })
      expect(screen.queryByRole('dialog', { name: 'Account' })).not.toBeInTheDocument()
      expect(within(browse).getByRole('navigation', { name: 'Browse' })).toBeInTheDocument()
      // The account's own rows and its email line are gone.
      expect(within(browse).queryByRole('link', { name: 'Notifications' })).not.toBeInTheDocument()
      expect(within(browse).queryByText('user@test.com')).not.toBeInTheDocument()
      expect(within(browse).queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument()
      // Discover holds what the bar dropped; the menu groups follow.
      const rows = within(browse).getAllByRole('link').map(a => a.textContent)
      expect(rows.slice(0, 2)).toEqual(['Library', 'Graph'])
      expect(within(browse).getByRole('link', { name: 'Festivals' })).toHaveAttribute(
        'href',
        '/festivals'
      )
      expect(within(browse).getByText('Catalog')).toBeInTheDocument()
    })

    // With Browse off the bar this list is the only Browse list there is, so
    // the way to the bar's editor is here too.
    it('carries the row that opens the bottom bar editor', async () => {
      const { user, sheet } = await openAccountWithoutBrowseTab()
      await user.click(within(sheet).getByRole('button', { name: 'Browse' }))
      const browse = await screen.findByRole('dialog', { name: 'Browse' })
      expect(within(browse).getByRole('link', { name: 'Customize bottom bar' })).toHaveAttribute(
        'href',
        '/settings/appearance#bottom-bar'
      )
    })

    it('keeps the Account tab as the one that is open, and closes on a destination', async () => {
      const { user, sheet } = await openAccountWithoutBrowseTab()
      await user.click(within(sheet).getByRole('button', { name: 'Browse' }))
      const browse = await screen.findByRole('dialog', { name: 'Browse' })
      await user.click(within(browse).getByRole('link', { name: 'Festivals' }))
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    })

    it('starts at the account rows again the next time the sheet opens', async () => {
      const { user, sheet } = await openAccountWithoutBrowseTab()
      await user.click(within(sheet).getByRole('button', { name: 'Browse' }))
      await screen.findByRole('dialog', { name: 'Browse' })
      await user.keyboard('{Escape}')
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

      await user.click(screen.getByRole('button', { name: 'Account' }))
      const reopened = await screen.findByRole('dialog', { name: 'Account' })
      expect(within(reopened).getByRole('link', { name: 'Notifications' })).toBeInTheDocument()
    })

    // The routes of the Browse list light no tab once Browse has none: the
    // Account tab opens that list but is not where those pages live.
    it('lights no tab on a Browse-only route', async () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      setStoredNavShortcuts({ version: 1, bottom_bar: ['shows', 'atlas', 'radio'] })
      mockPathname = '/artists/some-artist'
      const { container } = render(<BottomTabBar />)
      expect(container.querySelector('[aria-current]')).toBeNull()
    })

    it('is not offered to a signed-out visitor, whose bar always has Browse', async () => {
      setStoredNavShortcuts({ version: 1, bottom_bar: ['shows', 'atlas', 'radio'] })
      const user = userEvent.setup()
      render(<BottomTabBar />)
      expect(screen.getByRole('button', { name: 'Browse' })).toBeInTheDocument()
      await user.click(screen.getByRole('button', { name: 'Account' }))
      const sheet = await screen.findByRole('dialog', { name: 'Account' })
      expect(within(sheet).queryByRole('button', { name: 'Browse' })).not.toBeInTheDocument()
    })
  })

  // Product Designs XakQQ0nYGqnt77PrHKO9IE, boards 1955:76/1955:104 (idle)
  // and 1955:90/1955:118 (pending). jsdom computes no :has() styles, so these
  // pin the markers the bar's pending rules select on; the colours themselves
  // are checked in a browser (PR screenshots).
  describe('pending tab', () => {
    afterEach(() => {
      setPendingLinkHref(null)
    })

    it('renders every tab icon and no pending marker while idle', () => {
      mockPathname = '/atlas'
      const { container } = render(<BottomTabBar />)
      expect(container.querySelector('[data-tab-pending]')).toBeNull()
      for (const name of ['Home', 'Shows', 'Radio']) {
        expect(screen.getByRole('link', { name }).querySelector('svg.lucide')).not.toBeNull()
      }
      for (const name of ['Browse', 'Account']) {
        expect(screen.getByRole('button', { name }).querySelector('svg.lucide')).not.toBeNull()
      }
    })

    it('swaps the tapped tab icon for the spinner until its destination commits', () => {
      mockPathname = '/atlas'
      setPendingLinkHref('/shows')
      render(<BottomTabBar />)

      const shows = screen.getByRole('link', { name: 'Shows' })
      const marker = shows.querySelector('[data-tab-pending]')
      expect(marker).not.toBeNull()
      expect(marker!.querySelector('svg.animate-spin')).not.toBeNull()
      expect(shows.querySelector('svg.lucide')).toBeNull()
      // The label stays, and the page has not changed yet.
      expect(shows).toHaveTextContent('Shows')
      expect(shows).not.toHaveAttribute('aria-current')

      for (const tab of [
        ...['Home', 'Radio'].map(name => screen.getByRole('link', { name })),
        screen.getByRole('button', { name: 'Account' }),
      ]) {
        expect(tab.querySelector('[data-tab-pending]')).toBeNull()
        expect(tab.querySelector('svg.lucide')).not.toBeNull()
      }
    })

    it('gives every tab, links and sheet triggers alike, the rules that light the pending tab and mute the rest', () => {
      mockPathname = '/atlas'
      render(<BottomTabBar />)
      expect(screen.getByRole('navigation', { name: 'Mobile navigation' })).toHaveClass(
        'group/tabbar'
      )
      const tabs = [
        ...['Home', 'Shows', 'Radio'].map(name => screen.getByRole('link', { name })),
        ...['Browse', 'Account'].map(name => screen.getByRole('button', { name })),
      ]
      for (const tab of tabs) {
        expect(tab).toHaveClass('has-[[data-tab-pending]]:text-link')
        expect(tab).toHaveClass(
          'group-has-[[data-tab-pending]]/tabbar:not-has-[[data-tab-pending]]:text-muted-foreground'
        )
      }
    })
  })

  describe('on a coarse pointer', () => {
    let matchMedia: ReturnType<typeof installMatchMedia>
    beforeEach(() => {
      matchMedia = installMatchMedia({ '(pointer: coarse)': true })
    })
    afterEach(() => {
      matchMedia.restore()
    })

    it('never prefetches a tab on viewport entry, and prefetches the tab a touch lands on', async () => {
      vi.resetModules()
      const { markAtlasMapReady } = await import('@/lib/atlasMapReady')
      const { BottomTabBar: FreshTabBar } = await import('./BottomTabBar')
      mockPathname = '/atlas'
      const { rerender } = render(<FreshTabBar />)
      act(() => markAtlasMapReady())
      rerender(<FreshTabBar />)
      for (const name of ['Home', 'Shows', 'Radio']) {
        expect(screen.getByRole('link', { name })).toHaveAttribute('data-prefetch', 'false')
      }
      expect(mockRouter.prefetch).not.toHaveBeenCalled()

      fireEvent.touchStart(screen.getByRole('link', { name: 'Radio' }))

      expect(mockRouter.prefetch).toHaveBeenCalledExactlyOnceWith('/radio')
    })

    it('never prefetches a sheet row on viewport entry, and prefetches the row a touch lands on', async () => {
      mockRouter.prefetch.mockClear()
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      const graph = await screen.findByRole('link', { name: 'Graph' })
      const rows = [...document.querySelectorAll('[data-slot="sheet-content"] a')]
      expect(rows.length).toBeGreaterThan(10)
      expect(rows.every(a => a.getAttribute('data-prefetch') === 'false')).toBe(true)
      expect(mockRouter.prefetch).not.toHaveBeenCalled()

      // The open sheet's scroll lock reads the event's first changed touch.
      fireEvent.touchStart(graph, { changedTouches: [{ clientX: 0, clientY: 0 }] })

      expect(mockRouter.prefetch).toHaveBeenCalledExactlyOnceWith('/graph')
    })
  })

  describe('Browse sheet', () => {
    it('opens the long-tail sheet with grouped destinations, incl. Graph + Atlas', async () => {
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      // Graph/Atlas only live here on mobile (desktop carries them in PrimaryNav).
      expect(await screen.findByRole('link', { name: 'Graph' })).toHaveAttribute('href', '/graph')
      expect(screen.getByRole('link', { name: 'Atlas' })).toHaveAttribute('href', '/atlas')
      expect(screen.getByRole('link', { name: 'Festivals' })).toHaveAttribute('href', '/festivals')
      expect(screen.getByRole('link', { name: /Substack/ })).toHaveAttribute(
        'href',
        'https://psychichomily.substack.com/'
      )
      expect(screen.getByText('Catalog')).toBeInTheDocument()
      expect(screen.getByText('Curation')).toBeInTheDocument()
    })

    // The default sheet lists a page and a page above it too: a scene under
    // All scenes. One row is where the person is.
    it('marks one row, the nearest, when the open page sits under two of its rows', async () => {
      mockPathname = '/scenes/phoenix-az'
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      const sheet = await screen.findByRole('dialog', { name: 'Browse' })
      expect(within(sheet).getByRole('link', { name: 'Phoenix' })).toHaveClass('bg-accent')
      expect(within(sheet).getByRole('link', { name: 'All scenes' })).not.toHaveClass('bg-accent')
    })

    // Opening the sheet mounts every destination at once, so on a fine pointer
    // every ROW opts out of Next's prefetch while the always-visible TAB links
    // keep theirs (the coarse-pointer rule is pinned above). Asserted as a
    // partition (all rows opted out, no tab opted out) rather than by naming
    // routes, so adding a destination cannot quietly reintroduce the burst.
    it('opts sheet rows out of prefetch while the primary tabs keep it', async () => {
      const user = userEvent.setup()
      const { container } = render(<BottomTabBar />)

      const tabs = [...container.querySelectorAll('nav[aria-label="Mobile navigation"] a')]
      expect(tabs.length).toBeGreaterThan(0)
      expect(tabs.every(a => a.getAttribute('data-prefetch') !== 'false')).toBe(true)

      await user.click(screen.getByRole('button', { name: 'Browse' }))
      await screen.findByRole('link', { name: 'Graph' })

      const rows = [...document.querySelectorAll('[data-slot="sheet-content"] a')]
      expect(rows.length).toBeGreaterThan(10)
      expect(rows.every(a => a.getAttribute('data-prefetch') === 'false')).toBe(true)

      // The sheet's one target="_blank" row (Substack) carries the
      // reverse-tabnabbing guard. Asserted here because these anchors are
      // already in hand and nothing else in the repo pins it — the mock added
      // for the prefetch assertion is what made it observable at all.
      const external = rows.find(a => a.getAttribute('target') === '_blank')
      expect(external).toBeDefined()
      expect(external).toHaveAttribute('rel', 'noopener noreferrer')
    })

    it('leads Discover with Radio for a signed-in viewer, whose bar has no Radio tab', async () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      const sheet = await screen.findByRole('dialog', { name: 'Browse' })
      const radio = within(sheet).getByRole('link', { name: 'Radio' })
      expect(radio).toHaveAttribute('href', '/radio')
      expect(within(sheet).getAllByRole('link')[0]).toBe(radio)
    })

    it('leaves Radio out of the sheet for a viewer whose bar carries it', async () => {
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      const sheet = await screen.findByRole('dialog', { name: 'Browse' })
      expect(within(sheet).queryByRole('link', { name: 'Radio' })).not.toBeInTheDocument()
      expect(within(sheet).getAllByRole('link')[0]).toHaveAccessibleName('Graph')
    })

    // The sheet's rows differ per viewer, so it is keyed apart like the
    // Account cell: a settle closes it rather than inserting a row above the
    // viewer's finger.
    it('closes an open Browse sheet when auth settles signed in', async () => {
      mockAuthContext.mockReturnValue(authFixture({ authStatus: 'pending' }))
      const user = userEvent.setup()
      const { rerender } = render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      await screen.findByRole('dialog', { name: 'Browse' })
      authedAs({ email: 'user@test.com', is_admin: false })
      rerender(<BottomTabBar />)
      await waitFor(() =>
        expect(screen.queryByRole('dialog', { name: 'Browse' })).not.toBeInTheDocument()
      )
      expect(screen.getByRole('link', { name: 'Library' })).toHaveAttribute('href', '/library')
    })

    it('hides auth-only destinations from anonymous visitors', async () => {
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      await screen.findByRole('link', { name: 'Graph' })
      expect(screen.queryByRole('link', { name: 'My Submissions' })).not.toBeInTheDocument()
    })

    it('shows auth-only destinations when signed in', async () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      expect(await screen.findByRole('link', { name: 'My Submissions' })).toHaveAttribute(
        'href',
        '/submissions'
      )
      // The hamburger sheet's Show Submissions link, re-homed here (its old
      // TopBar test was deleted with that surface).
      expect(screen.getByRole('link', { name: 'Show Submissions' })).toHaveAttribute(
        'href',
        '/contribute/submissions'
      )
    })

    it('renders each destination once — Leaderboard is in two desktop menus but ONE sheet', async () => {
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      // getByRole throws on multiple matches, so this is the dedup guard.
      expect(await screen.findByRole('link', { name: 'Leaderboard' })).toHaveAttribute(
        'href',
        '/community/leaderboard'
      )
    })

    it('keeps the accent CTA treatment on Submit a Show (Figma 460:3)', async () => {
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      expect(await screen.findByRole('link', { name: 'Submit a Show' })).toHaveClass(
        'text-link'
      )
    })

    it('closes when a destination is clicked', async () => {
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      await user.click(await screen.findByRole('link', { name: 'Festivals' }))
      expect(screen.queryByRole('link', { name: 'Graph' })).not.toBeInTheDocument()
    })

    it('closes on a route change it did not cause — Android Back must land on a visible page', async () => {
      const user = userEvent.setup()
      const { rerender } = render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      await screen.findByRole('link', { name: 'Graph' })
      mockPathname = '/shows'
      rerender(<BottomTabBar />)
      await waitFor(() =>
        expect(screen.queryByRole('link', { name: 'Graph' })).not.toBeInTheDocument()
      )
    })

    // PSY-1818: the flip and the theme="system" regression it used to re-pin
    // here belong to useThemeToggle, covered once in mode-toggle.test.tsx.
    // This sheet's own contract is that the row is present, is labelled by the
    // ACTION, and is wired to that hook.
    it('carries the theme toggle (migrated from the retired hamburger sheet)', async () => {
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Browse' }))
      await user.click(await screen.findByRole('button', { name: 'Light mode' }))
      expect(mockSetTheme).toHaveBeenCalledWith('light')
    })

    // Product Designs XakQQ0nYGqnt77PrHKO9IE, board 2419:6993.
    describe('the row that opens the bottom bar editor', () => {
      it('ends a signed-in viewer\'s sheet, and closes the sheet when followed', async () => {
        authedAs({ email: 'user@test.com', is_admin: false })
        const user = userEvent.setup()
        render(<BottomTabBar />)
        await user.click(screen.getByRole('button', { name: 'Browse' }))
        const sheet = await screen.findByRole('dialog', { name: 'Browse' })

        const links = within(sheet).getAllByRole('link')
        const row = links[links.length - 1]
        expect(row).toHaveAccessibleName('Customize bottom bar')
        expect(row).toHaveAttribute('href', '/settings/appearance#bottom-bar')
        // Under the theme row: something the sheet does, after the places it lists.
        expect(within(sheet).getByRole('button', { name: 'Light mode' }).nextElementSibling).toBe(row)
        // Opened to go somewhere else far more often than here.
        expect(row).toHaveAttribute('data-prefetch', 'false')

        await user.click(row)
        await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
      })

      it('is not offered to a visitor, who has no tabs of their own to choose', async () => {
        const user = userEvent.setup()
        render(<BottomTabBar />)
        await user.click(screen.getByRole('button', { name: 'Browse' }))
        await screen.findByRole('button', { name: 'Light mode' })
        expect(screen.queryByRole('link', { name: 'Customize bottom bar' })).not.toBeInTheDocument()
      })

      // The card the row leads to takes focus on arrival, and the sheet
      // hands focus back to its tab a moment after it has left the page.
      it('leaves focus with what took it while the sheet closed, and gives it back to the tab otherwise', async () => {
        authedAs({ email: 'user@test.com', is_admin: false })
        const user = userEvent.setup()
        render(<BottomTabBar />)
        const tab = screen.getByRole('button', { name: 'Browse' })
        const destination = document.createElement('div')
        destination.tabIndex = -1
        document.body.append(destination)

        await user.click(tab)
        const sheet = await screen.findByRole('dialog', { name: 'Browse' })
        fireEvent.click(within(sheet).getByRole('link', { name: 'Customize bottom bar' }))
        destination.focus()
        await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
        await act(() => new Promise(resolve => setTimeout(resolve, 0)))
        expect(destination).toHaveFocus()

        await user.click(tab)
        await screen.findByRole('dialog', { name: 'Browse' })
        await user.keyboard('{Escape}')
        await waitFor(() => expect(tab).toHaveFocus())
        destination.remove()
      })
    })
  })

  describe('Account tab', () => {
    it('opens a signed-out sheet whose Sign in row links back to the page the viewer is on', async () => {
      mockPathname = '/artists/calexico'
      const user = userEvent.setup()
      render(<BottomTabBar />)
      expect(screen.queryByRole('link', { name: 'Account' })).not.toBeInTheDocument()
      await user.click(screen.getByRole('button', { name: 'Account' }))
      const sheet = await screen.findByRole('dialog', { name: 'Account' })
      const signIn = within(sheet).getByRole('link', { name: 'Sign in' })
      expect(signIn).toHaveAttribute('href', '/auth?returnTo=%2Fartists%2Fcalexico')
      // A per-page sign-in URL is not one for crawlers to follow.
      expect(signIn).toHaveAttribute('rel', 'nofollow')
      // The sheet names no viewer: no subtitle, no account destinations.
      expect(within(sheet).queryByText(/@/)).not.toBeInTheDocument()
      expect(within(sheet).queryByRole('link', { name: 'Notifications' })).not.toBeInTheDocument()
      expect(within(sheet).queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument()
    })

    it('lights up on /auth when anonymous', () => {
      mockPathname = '/auth'
      render(<BottomTabBar />)
      expect(screen.getByRole('button', { name: 'Account' })).toHaveAttribute('aria-current', 'page')
    })

    it('deep-links Profile to /users/<username> when the user has one (PSY-1045 rule)', async () => {
      authedAs({ email: 'reg@test.com', username: 'reggie', is_admin: false })
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Account' }))
      expect(await screen.findByRole('link', { name: 'Profile' })).toHaveAttribute(
        'href',
        '/users/reggie'
      )
    })

    it('lights the Account tab on the username profile route', () => {
      authedAs({ email: 'reg@test.com', username: 'reggie', is_admin: false })
      mockPathname = '/users/reggie'
      render(<BottomTabBar />)
      expect(screen.getByRole('button', { name: 'Account' })).toHaveAttribute(
        'aria-current',
        'page'
      )
    })

    // PSY-1986. Two pending windows that differ only in `isLoading`: the
    // profile is in flight (true), or a non-definitive failure (5xx, 429,
    // network, 403) has left the query errored without settling the viewer
    // (false). The cell opens the signed-out sheet in both, so a gate written
    // on `isLoading` fails one window or the other.
    it.each([
      ['while the profile is in flight', true],
      ['after the profile failed without settling', false],
    ])('opens the signed-out sheet %s', async (_label, isLoading) => {
      mockPathname = '/auth'
      mockAuthContext.mockReturnValue(authFixture({ authStatus: 'pending', isLoading }))
      const user = userEvent.setup()
      render(<BottomTabBar />)
      const tab = screen.getByRole('button', { name: 'Account' })
      // `accountActive` falls to `isActive('/auth')` on this arm.
      expect(tab).toHaveAttribute('aria-current', 'page')
      await user.click(tab)
      const sheet = await screen.findByRole('dialog', { name: 'Account' })
      // Bare: `buildAuthHref` omits a destination the auth page would discard,
      // and the viewer is already on `/auth`.
      expect(within(sheet).getByRole('link', { name: 'Sign in' })).toHaveAttribute('href', '/auth')
      expect(within(sheet).queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument()
    })

    // The two arms are keyed apart, so a settle closes an open sheet instead
    // of swapping its rows under the viewer's finger.
    it.each<[string, () => void, () => void]>([
      [
        'pending to signed in',
        () => mockAuthContext.mockReturnValue(authFixture({ authStatus: 'pending' })),
        () => authedAs({ email: 'user@test.com', is_admin: false }),
      ],
      [
        'signed in to anonymous',
        () => authedAs({ email: 'user@test.com', is_admin: false }),
        () => mockAuthContext.mockReturnValue(authFixture({ authStatus: 'anonymous' })),
      ],
    ])('closes an open Account sheet when auth settles %s', async (_label, before, after) => {
      before()
      const user = userEvent.setup()
      const { rerender } = render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Account' }))
      await screen.findByRole('dialog', { name: 'Account' })
      after()
      rerender(<BottomTabBar />)
      await waitFor(() =>
        expect(screen.queryByRole('dialog', { name: 'Account' })).not.toBeInTheDocument()
      )
      expect(screen.getByRole('button', { name: 'Account' })).toBeInTheDocument()
    })

    // A logout in flight is 'authenticated' with `isLoading` true: the profile
    // payload is still cached, so the context still names this viewer until
    // the mutation resolves and clears it. The old `isLoading` gate went inert
    // here; the cell now keeps the sheet, which is what the desktop bar has
    // always done in the same window.
    it('keeps the signed-in account sheet while a logout is in flight', async () => {
      mockAuthContext.mockReturnValue(
        authFixture({
          user: { email: 'user@test.com', is_admin: false },
          authStatus: 'authenticated',
          isLoading: true,
        })
      )
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Account' }))
      const sheet = await screen.findByRole('dialog', { name: 'Account' })
      expect(within(sheet).getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
      expect(within(sheet).queryByRole('link', { name: 'Sign in' })).not.toBeInTheDocument()
    })

    // The pending and settled-anonymous cells are the SAME markup, which is
    // what keeps the tab row from changing shape when a pending read settles
    // to anonymous. Two things are compared, because either alone passes a
    // reflow: the cell's whole subtree (a spacer or spinner rendered beside
    // the trigger would differ) and the grid's child count (a sixth child in a
    // `grid-cols-5` row wraps Account outside the fixed bar height). Account
    // is the grid's last child in both arms. The
    // trigger's aria-controls is a per-mount generated id, so it is masked.
    it('renders the pending cell identically to the settled-anonymous cell', () => {
      const cellOf = (authStatus: AuthStatus) => {
        mockAuthContext.mockReturnValue(authFixture({ authStatus }))
        const { container, unmount } = render(<BottomTabBar />)
        const grid = barGrid(container)
        const shape = {
          gridChildren: grid?.children.length,
          account: grid?.lastElementChild?.outerHTML.replace(
            /aria-controls="[^"]*"/,
            'aria-controls="(id)"'
          ),
        }
        unmount()
        return shape
      }
      const pending = cellOf('pending')
      expect(pending.gridChildren).toBe(BOTTOM_BAR_SLOT_COUNT + 2)
      expect(pending.account).toMatch(/^<button[^>]*aria-haspopup="dialog"/)
      expect(pending).toEqual(cellOf('anonymous'))
    })

    it('opens the account sheet with the UserMenu-mirror entries when signed in', async () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Account' }))
      const sheet = await screen.findByRole('dialog', { name: 'Account' })
      expect(within(sheet).getByRole('link', { name: 'Notifications' })).toHaveAttribute(
        'href',
        '/notifications'
      )
      // The sheet keeps its Library row beside the bar's Library tab (P1a).
      expect(within(sheet).getByRole('link', { name: 'Library' })).toHaveAttribute('href', '/library')
      expect(screen.getByRole('link', { name: 'Profile' })).toHaveAttribute('href', '/users/me')
      expect(screen.getByRole('link', { name: 'Settings' })).toHaveAttribute('href', '/profile')
      expect(screen.getByText('user@test.com')).toBeInTheDocument()
      expect(screen.queryByRole('link', { name: 'Admin' })).not.toBeInTheDocument()
    })

    it('adds the Admin entry for admins and signs out via the sheet', async () => {
      authedAs({ email: 'admin@test.com', is_admin: true })
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Account' }))
      expect(await screen.findByRole('link', { name: 'Admin' })).toHaveAttribute('href', '/admin')
      await user.click(screen.getByRole('button', { name: 'Sign out' }))
      expect(mockLogout).toHaveBeenCalledTimes(1)
    })

    it('lights up on account routes when signed in', () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      mockPathname = '/notifications'
      render(<BottomTabBar />)
      expect(screen.getByRole('button', { name: 'Account' })).toHaveAttribute('aria-current', 'page')
    })
  })

  // The legal block (Figma Product Designs 1957:6 / 1957:46): after Sign out,
  // a separator and three quiet rows, from navData's legalSheetRows.
  describe('Account sheet legal rows', () => {
    async function openAccountSheet() {
      authedAs({ email: 'user@test.com', is_admin: false })
      return openSheet()
    }

    async function openSheet() {
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Account' }))
      const sheet = await screen.findByRole('dialog', { name: 'Account' })
      return { user, sheet }
    }

    const legalRow = (sheet: HTMLElement, row: (typeof legalSheetRows)[number]) =>
      within(sheet).getByRole(row.kind === 'link' ? 'link' : 'button', { name: row.label })

    it('renders Cookie preferences, Privacy and Terms after Sign out, in list order', async () => {
      const { sheet } = await openAccountSheet()
      const rows = legalSheetRows.map(row => legalRow(sheet, row))
      expect(rows.map(r => r.textContent)).toEqual([
        'Cookie preferences',
        'Privacy',
        'Terms',
      ])
      const sequence = [within(sheet).getByRole('button', { name: 'Sign out' }), ...rows]
      for (let i = 1; i < sequence.length; i++) {
        expect(
          sequence[i - 1].compareDocumentPosition(sequence[i]) &
            Node.DOCUMENT_POSITION_FOLLOWING
        ).toBeTruthy()
      }
    })

    // The board's quiet treatment: a separator of its own above the block,
    // 36px muted rows, a trailing chevron as the only glyph.
    it('renders the block as quiet rows under their own separator', async () => {
      const { sheet } = await openAccountSheet()
      const rows = legalSheetRows.map(row => legalRow(sheet, row))
      const separator = (rows[0].closest('[data-slot]') ?? rows[0]).previousElementSibling
      expect(separator).toHaveClass('border-t')
      expect(separator?.textContent).toBe('')
      for (const row of rows) {
        expect(row).toHaveClass('h-9', 'text-sm', 'text-muted-foreground')
        const glyphs = row.querySelectorAll('svg')
        expect(glyphs).toHaveLength(1)
        expect(row.lastElementChild).toBe(glyphs[0])
      }
    })

    it('links Privacy to /privacy and Terms to /terms without prefetching', async () => {
      const { sheet } = await openAccountSheet()
      const privacy = within(sheet).getByRole('link', { name: 'Privacy' })
      const terms = within(sheet).getByRole('link', { name: 'Terms' })
      expect(privacy).toHaveAttribute('href', '/privacy')
      expect(terms).toHaveAttribute('href', '/terms')
      expect(privacy).toHaveAttribute('data-prefetch', 'false')
      expect(terms).toHaveAttribute('data-prefetch', 'false')
    })

    it('makes Cookie preferences a button that opens the preferences and closes the sheet', async () => {
      const { user, sheet } = await openAccountSheet()
      const row = within(sheet).getByRole('button', { name: 'Cookie preferences' })
      expect(row).toHaveAttribute('type', 'button')
      await user.click(row)
      expect(mockOpenPreferences).toHaveBeenCalledTimes(1)
      await waitFor(() =>
        expect(screen.queryByRole('dialog', { name: 'Account' })).not.toBeInTheDocument()
      )
    })

    it('closes the sheet when Privacy is tapped', async () => {
      const { user, sheet } = await openAccountSheet()
      await user.click(within(sheet).getByRole('link', { name: 'Privacy' }))
      await waitFor(() =>
        expect(screen.queryByRole('dialog', { name: 'Account' })).not.toBeInTheDocument()
      )
    })

    // A viewer not settled as signed in gets the same block under the Sign
    // in row, so every viewer reaches it from the tab bar.
    it.each<AuthStatus>(['anonymous', 'pending'])(
      'renders the rows under Sign in and its own separator when %s',
      async authStatus => {
        mockAuthContext.mockReturnValue(authFixture({ authStatus }))
        const { user, sheet } = await openSheet()
        const rows = legalSheetRows.map(row => legalRow(sheet, row))
        const signIn = within(sheet).getByRole('link', { name: 'Sign in' })
        const separator = (rows[0].closest('[data-slot]') ?? rows[0]).previousElementSibling
        expect(separator).toHaveClass('border-t')
        expect(
          signIn.compareDocumentPosition(separator!) & Node.DOCUMENT_POSITION_FOLLOWING
        ).toBeTruthy()
        await user.click(within(sheet).getByRole('button', { name: 'Cookie preferences' }))
        expect(mockOpenPreferences).toHaveBeenCalledTimes(1)
        await waitFor(() =>
          expect(screen.queryByRole('dialog', { name: 'Account' })).not.toBeInTheDocument()
        )
      }
    )

    // The rows are route-independent: the routes that hide the site footer
    // below `xl` (footerVisibility.ts) get them exactly as every other route.
    it.each(['/', '/atlas', '/shows', '/privacy', '/admin', '/users/me'])(
      'renders the rows on %s',
      async pathname => {
        mockPathname = pathname
        const { sheet } = await openAccountSheet()
        for (const row of legalSheetRows) {
          expect(legalRow(sheet, row)).toBeInTheDocument()
        }
      }
    )
  })

  // PSY-1819. Below `sm` the top bar hides the notification bell, so before
  // this the unread count was unreachable on a phone. It rides the Account tab
  // (visible with nothing open) AND the sheet's Notifications row (so it stays
  // attached to the destination that clears it once the sheet covers the bar).
  describe('unread badge', () => {
    it('badges the Account tab with the count, and announces it in the tab name', () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      mockUnreadCount.mockReturnValue(3)
      render(<BottomTabBar />)
      const tab = screen.getByRole('button', { name: 'Account (3 unread)' })
      expect(within(tab).getByTestId('unread-count-badge')).toHaveTextContent('3')
    })

    it('keeps the plain "Account" name at zero unread, with no badge', () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      render(<BottomTabBar />)
      expect(screen.getByRole('button', { name: 'Account' })).toBeInTheDocument()
      expect(screen.queryByTestId('unread-count-badge')).not.toBeInTheDocument()
    })

    it('badges the sheet Notifications row too, and no other row', async () => {
      authedAs({ email: 'user@test.com', is_admin: false })
      mockUnreadCount.mockReturnValue(7)
      const user = userEvent.setup()
      render(<BottomTabBar />)
      await user.click(screen.getByRole('button', { name: 'Account (7 unread)' }))
      const row = await screen.findByRole('link', { name: 'Notifications (7 unread)' })
      expect(row).toHaveAttribute('href', '/notifications')
      expect(within(row).getByTestId('unread-count-badge')).toHaveTextContent('7')
      // The Library row keeps its bare name: the badge is scoped to its destination.
      const sheet = screen.getByRole('dialog', { name: 'Account' })
      expect(within(sheet).getByRole('link', { name: 'Library' })).toBeInTheDocument()
      // Tab + row, and nothing else in the tree.
      expect(screen.getAllByTestId('unread-count-badge')).toHaveLength(2)
    })

    // The signed-out arm is badge-less by construction, not just because the hook
    // happens to return 0, so force a non-zero count and assert nothing
    // renders, for both statuses that reach it.
    it('never badges an anonymous visitor', () => {
      mockUnreadCount.mockReturnValue(5)
      render(<BottomTabBar />)
      expect(screen.queryByTestId('unread-count-badge')).not.toBeInTheDocument()
    })

    it('never badges the Account tab while auth is unsettled', () => {
      mockAuthContext.mockReturnValue(authFixture({ authStatus: 'pending' }))
      mockUnreadCount.mockReturnValue(5)
      render(<BottomTabBar />)
      expect(screen.queryByTestId('unread-count-badge')).not.toBeInTheDocument()
    })
  })
})
