import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { PrimaryNav } from './PrimaryNav'
import { PRIMARY_NAV_DISPLAY, displayUtilities } from '@/test/layoutContracts'
import { PROFILE_VIEWER_ID, setStoredNavShortcuts } from '@/test/mocks/authProfile'
import { useTopBarLinksClipped } from './topBarFit'

let mockPathname = '/'
vi.mock('next/navigation', () => ({
  usePathname: () => mockPathname,
  useRouter: () => ({ prefetch: () => {} }),
}))

// Mirrors the real AuthContext contract: user is non-null exactly when
// authenticated (visibleNavItems keys authOnly off user presence), and
// authStatus is 'authenticated' exactly then (the links key off it).
type MockAuth = {
  isAuthenticated: boolean
  authStatus: 'authenticated' | 'anonymous' | 'pending'
  user: { id: string; email: string; is_admin: boolean } | null
}
// The account the stand-in profile names, as the context and the profile are
// for one session.
const authedUser = { id: PROFILE_VIEWER_ID, email: 'test@test.com', is_admin: false }
const signedOut: MockAuth = { isAuthenticated: false, authStatus: 'anonymous', user: null }
const signedIn: MockAuth = { isAuthenticated: true, authStatus: 'authenticated', user: authedUser }
const mockAuth = vi.fn<() => MockAuth>(() => signedOut)
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => mockAuth(),
}))

// The profile query, for the one thing the nav reads from it: the account's
// stored links. Each test states the document it exercises.
vi.mock('@/features/auth/hooks/useAuth', () => import('@/test/mocks/authProfile'))

/** The top bar's links, in bar order: every anchor before the two menus. */
function barLinks(): HTMLAnchorElement[] {
  const nav = screen.getByRole('navigation', { name: 'Primary' })
  return Array.from(nav.querySelectorAll('a'))
}

describe('PrimaryNav', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/'
    mockAuth.mockReturnValue(signedOut)
    setStoredNavShortcuts(undefined)
  })

  // The layout switch is CSS only, and jsdom loads none, so the classes are
  // the contract: hidden by default, displayed from `xl` in the top bar layout.
  it('displays only from xl and only in the top bar layout', () => {
    render(<PrimaryNav />)
    const nav = screen.getByRole('navigation', { name: 'Primary' })
    expect(displayUtilities(nav)).toEqual(PRIMARY_NAV_DISPLAY)
  })

  it('renders the explicit primary destinations with correct hrefs', () => {
    render(<PrimaryNav />)
    expect(screen.getByRole('link', { name: 'Home' })).toHaveAttribute('href', '/')
    expect(screen.getByRole('link', { name: 'Graph' })).toHaveAttribute('href', '/graph')
    expect(screen.getByRole('link', { name: 'Shows' })).toHaveAttribute('href', '/shows')
    expect(screen.getByRole('link', { name: 'Artists' })).toHaveAttribute('href', '/artists')
    // PSY-1057: Radio is a plain link to the Dial hub, not a popover trigger.
    expect(screen.getByRole('link', { name: 'Radio' })).toHaveAttribute('href', '/radio')
    // PSY-1219: Atlas globe promoted to the top bar.
    expect(screen.getByRole('link', { name: 'Atlas' })).toHaveAttribute('href', '/atlas')
  })

  // PSY-1498: Radio sits immediately after Shows in the desktop primary row.
  it('orders primary links Home → Shows → Radio → Artists → Graph → Atlas', () => {
    render(<PrimaryNav />)
    const nav = screen.getByRole('navigation', { name: 'Primary' })
    const labels = Array.from(nav.querySelectorAll('a')).map(a => a.textContent)
    expect(labels).toEqual(['Home', 'Shows', 'Radio', 'Artists', 'Graph', 'Atlas'])
  })

  it('marks Home active on the home route only', () => {
    mockPathname = '/'
    render(<PrimaryNav />)
    expect(screen.getByRole('link', { name: 'Home' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('link', { name: 'Shows' })).not.toHaveAttribute('aria-current')
  })

  it('marks Shows active on a shows sub-route', () => {
    mockPathname = '/shows/some-show'
    render(<PrimaryNav />)
    expect(screen.getByRole('link', { name: 'Shows' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('link', { name: 'Home' })).not.toHaveAttribute('aria-current')
  })

  it('marks Graph active on the Observatory route', () => {
    mockPathname = '/graph'
    render(<PrimaryNav />)
    expect(screen.getByRole('link', { name: 'Graph' })).toHaveAttribute('aria-current', 'page')
  })

  it('renders the Browse and Contribute menu triggers (Radio is a plain link)', () => {
    render(<PrimaryNav />)
    expect(screen.getByRole('button', { name: 'Browse the catalog' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Contribute' })).toBeInTheDocument()
    // The D2 Radio popover retired in PSY-1057 — no Radio button remains.
    expect(screen.queryByRole('button', { name: 'Radio' })).not.toBeInTheDocument()
  })

  it('marks Radio active on radio sub-routes', () => {
    mockPathname = '/radio/wfmu/some-show/2026-06-02'
    render(<PrimaryNav />)
    expect(screen.getByRole('link', { name: 'Radio' })).toHaveAttribute('aria-current', 'page')
  })

  it('opens Browse and reaches the catalog (sidebar destinations stay reachable)', async () => {
    const user = userEvent.setup()
    render(<PrimaryNav />)
    await user.click(screen.getByRole('button', { name: 'Browse the catalog' }))
    expect(await screen.findByRole('menuitem', { name: 'Venues' })).toHaveAttribute('href', '/venues')
    expect(screen.getByRole('menuitem', { name: 'Labels' })).toHaveAttribute('href', '/labels')
    expect(screen.getByRole('menuitem', { name: 'Collections' })).toHaveAttribute('href', '/collections')
  })

  it('hides the auth-only Contribute item when signed out', async () => {
    const user = userEvent.setup()
    render(<PrimaryNav />)
    await user.click(screen.getByRole('button', { name: 'Contribute' }))
    expect(await screen.findByRole('menuitem', { name: '+ Submit a show' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Show Submissions' })).not.toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'My Submissions' })).not.toBeInTheDocument()
  })

  it('shows the auth-only Contribute item when signed in', async () => {
    mockAuth.mockReturnValue(signedIn)
    const user = userEvent.setup()
    render(<PrimaryNav />)
    await user.click(screen.getByRole('button', { name: 'Contribute' }))
    expect(await screen.findByRole('menuitem', { name: 'Show Submissions' })).toHaveAttribute('href', '/contribute/submissions')
    expect(await screen.findByRole('menuitem', { name: 'My Submissions' })).toHaveAttribute('href', '/submissions')
  })

  it('renders the Contribute panel: primary Submit CTA, Participate + Editorial links', async () => {
    const user = userEvent.setup()
    render(<PrimaryNav />)
    await user.click(screen.getByRole('button', { name: 'Contribute' }))
    // Primary call-to-action (lives in the menu, not a standalone bar CTA).
    expect(await screen.findByRole('menuitem', { name: '+ Submit a show' })).toHaveAttribute(
      'href',
      '/shows/submit'
    )
    // Participate group destinations.
    expect(screen.getByRole('menuitem', { name: 'Requests' })).toHaveAttribute('href', '/requests')
    expect(screen.getByRole('menuitem', { name: 'Leaderboard' })).toHaveAttribute(
      'href',
      '/community/leaderboard'
    )
    expect(screen.getByRole('menuitem', { name: 'Contribute hub →' })).toHaveAttribute(
      'href',
      '/contribute'
    )
    // Editorial group destinations.
    expect(screen.getByRole('menuitem', { name: 'Blog' })).toHaveAttribute('href', '/blog')
    expect(screen.getByRole('menuitem', { name: 'DJ Sets' })).toHaveAttribute('href', '/dj-sets')
    const substack = screen.getByRole('menuitem', { name: 'Substack ↗' })
    expect(substack).toHaveAttribute('href', 'https://psychichomily.substack.com/')
    expect(substack).toHaveAttribute('target', '_blank')
    expect(substack).toHaveAttribute('rel', 'noopener noreferrer')
  })

  // Product Designs XakQQ0nYGqnt77PrHKO9IE, boards 2420:7066 and 2420:7203.
  describe('chosen links', () => {
    it('shows a signed-in person their own links, in their order, before the two menus', () => {
      mockAuth.mockReturnValue(signedIn)
      setStoredNavShortcuts({ version: 1, top_bar: ['atlas', 'show_submissions', 'home'] })
      render(<PrimaryNav />)
      expect(barLinks().map(a => a.textContent)).toEqual(['Atlas', 'Show Submissions', 'Home'])
      expect(screen.getByRole('link', { name: 'Show Submissions' })).toHaveAttribute(
        'href',
        '/contribute/submissions'
      )
      const nav = screen.getByRole('navigation', { name: 'Primary' })
      const order = Array.from(nav.querySelectorAll('a, button')).map(el => el.textContent)
      expect(order.slice(-2)).toEqual(['Browse', 'Contribute'])
    })

    // All six are the person's, Home included: the wordmark still goes home.
    it('lets Home leave the bar', () => {
      mockAuth.mockReturnValue(signedIn)
      setStoredNavShortcuts({ version: 1, top_bar: ['shows', 'atlas'] })
      render(<PrimaryNav />)
      expect(screen.queryByRole('link', { name: 'Home' })).not.toBeInTheDocument()
    })

    it('renders the two menus alone when the person chose no links', () => {
      mockAuth.mockReturnValue(signedIn)
      setStoredNavShortcuts({ version: 1, top_bar: [] })
      render(<PrimaryNav />)
      expect(barLinks()).toEqual([])
      expect(screen.getByRole('button', { name: 'Browse the catalog' })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Contribute' })).toBeInTheDocument()
    })

    it.each<[string, MockAuth]>([
      ['signed out', signedOut],
      ['unsettled', { isAuthenticated: false, authStatus: 'pending', user: null }],
    ])('keeps the default links for a %s viewer', (_viewer, auth) => {
      mockAuth.mockReturnValue(auth)
      setStoredNavShortcuts({ version: 1, top_bar: ['tags'] })
      render(<PrimaryNav />)
      expect(barLinks().map(a => a.textContent)).toEqual([
        'Home', 'Shows', 'Radio', 'Artists', 'Graph', 'Atlas',
      ])
    })

    // After a sign-in to another account whose profile read failed, the
    // profile query still holds the previous account's payload.
    it('ignores links stored for a different account than the one signed in', () => {
      mockAuth.mockReturnValue(signedIn)
      setStoredNavShortcuts({ version: 1, top_bar: ['atlas'] }, '8')
      render(<PrimaryNav />)
      expect(barLinks().map(a => a.textContent)).toEqual([
        'Home', 'Shows', 'Radio', 'Artists', 'Graph', 'Atlas',
      ])
    })

    it('keeps the default links when a stored link is one this build does not know', () => {
      mockAuth.mockReturnValue(signedIn)
      setStoredNavShortcuts({ version: 1, top_bar: ['atlas', 'no_such_page'] })
      render(<PrimaryNav />)
      expect(barLinks().map(a => a.textContent)).toEqual([
        'Home', 'Shows', 'Radio', 'Artists', 'Graph', 'Atlas',
      ])
    })

    // A bar a person filled can hold a page and a page beneath it.
    it('marks only the nearest link when the bar holds a page and a page beneath it', () => {
      mockAuth.mockReturnValue(signedIn)
      setStoredNavShortcuts({ version: 1, top_bar: ['shows', 'submit_show', 'scenes', 'scene_phoenix_az'] })
      mockPathname = '/scenes/phoenix-az'
      render(<PrimaryNav />)
      const current = barLinks().filter(a => a.getAttribute('aria-current') === 'page')
      expect(current.map(a => a.getAttribute('href'))).toEqual(['/scenes/phoenix-az'])
    })

    // Shows, Radio, Graph and Atlas are in neither menu's own tables, so the
    // Browse menu lists the ones the bar is not showing.
    describe('pages off the bar', () => {
      /** The Browse menu's Discover rows, or none when it has no such column. */
      async function discoverRows(user: ReturnType<typeof userEvent.setup>) {
        await user.click(screen.getByRole('button', { name: 'Browse the catalog' }))
        await screen.findByRole('menuitem', { name: 'Artists' })
        const column = screen
          .getAllByRole('group')
          .find(group => group.firstElementChild?.textContent === 'Discover')
        return Array.from(column?.querySelectorAll('[role="menuitem"]') ?? []).map(
          row => row.textContent
        )
      }

      it('adds no Discover column for the default links', async () => {
        render(<PrimaryNav />)
        expect(await discoverRows(userEvent.setup())).toEqual([])
      })

      it('lists in Browse the pages a person left off their links', async () => {
        mockAuth.mockReturnValue(signedIn)
        setStoredNavShortcuts({ version: 1, top_bar: ['atlas', 'tags', 'shows'] })
        render(<PrimaryNav />)
        expect(await discoverRows(userEvent.setup())).toEqual(['Radio', 'Graph'])
      })

      it('lists all four when a person chose no links', async () => {
        mockAuth.mockReturnValue(signedIn)
        setStoredNavShortcuts({ version: 1, top_bar: [] })
        render(<PrimaryNav />)
        expect(await discoverRows(userEvent.setup())).toEqual([
          'Shows', 'Radio', 'Graph', 'Atlas',
        ])
      })

      // A link clipped off the end of a narrow bar is not shown, whatever the
      // saved list says.
      it('lists a page whose link wrapped off the bar', async () => {
        mockAuth.mockReturnValue(signedIn)
        setStoredNavShortcuts({
          version: 1,
          top_bar: ['shows', 'radio', 'show_submissions', 'graph', 'atlas'],
        })
        const wrapped = new Set(['Graph', 'Atlas'])
        const offsetTop = vi
          .spyOn(HTMLElement.prototype, 'offsetTop', 'get')
          .mockImplementation(function (this: HTMLElement) {
            return wrapped.has(this.textContent ?? '') ? 40 : 0
          })
        try {
          render(<PrimaryNav />)
          expect(await discoverRows(userEvent.setup())).toEqual(['Graph', 'Atlas'])
        } finally {
          offsetTop.mockRestore()
        }
      })

      it('lights Browse on a page that is only in its Discover column', () => {
        mockAuth.mockReturnValue(signedIn)
        setStoredNavShortcuts({ version: 1, top_bar: ['home', 'atlas'] })
        mockPathname = '/shows'
        render(<PrimaryNav />)
        expect(screen.getByRole('button', { name: 'Browse the catalog' }).className).toContain(
          'font-semibold'
        )
      })

      // A clipped link is not on the bar: it is not the lit link, and Browse,
      // which lists its page while it is clipped, is.
      it('lights Browse, and no link, on the page of a link that wrapped off the bar', () => {
        mockAuth.mockReturnValue(signedIn)
        setStoredNavShortcuts({
          version: 1,
          top_bar: ['shows', 'radio', 'show_submissions', 'graph', 'atlas'],
        })
        mockPathname = '/graph'
        const wrapped = new Set(['Graph', 'Atlas'])
        const offsetTop = vi
          .spyOn(HTMLElement.prototype, 'offsetTop', 'get')
          .mockImplementation(function (this: HTMLElement) {
            return wrapped.has(this.textContent ?? '') ? 40 : 0
          })
        try {
          render(<PrimaryNav />)
          expect(barLinks().filter(a => a.hasAttribute('aria-current'))).toEqual([])
          expect(screen.getByRole('button', { name: 'Browse the catalog' }).className).toContain(
            'font-semibold'
          )
        } finally {
          offsetTop.mockRestore()
        }
      })

      // The lit link is the nearest one the bar is showing: with Submit a
      // Show clipped, its page lights Shows, the page above it.
      it('lights the nearest link that is showing when a nearer one wrapped off the bar', () => {
        mockAuth.mockReturnValue(signedIn)
        setStoredNavShortcuts({ version: 1, top_bar: ['shows', 'radio', 'submit_show'] })
        mockPathname = '/shows/submit'
        const offsetTop = vi
          .spyOn(HTMLElement.prototype, 'offsetTop', 'get')
          .mockImplementation(function (this: HTMLElement) {
            return this.textContent === 'Submit a Show' ? 40 : 0
          })
        try {
          render(<PrimaryNav />)
          expect(
            barLinks().filter(a => a.getAttribute('aria-current') === 'page').map(a => a.textContent)
          ).toEqual(['Shows'])
        } finally {
          offsetTop.mockRestore()
        }
      })
    })

    // jsdom lays nothing out: every link sits at offsetTop 0, so none has
    // wrapped. The wrapped case is the stubbed-offset test below.
    it('leaves every link reachable when all of them fit', () => {
      render(<PrimaryNav />)
      for (const link of barLinks()) expect(link).not.toHaveAttribute('inert')
    })

    // A link the bar has no room for wraps below the one line the list shows,
    // where it is clipped. It must leave the tab order and the accessibility
    // tree with it.
    it('makes the links that wrapped off the bar inert, and only those', () => {
      mockAuth.mockReturnValue(signedIn)
      setStoredNavShortcuts({
        version: 1,
        top_bar: ['home', 'shows', 'show_submissions', 'my_submissions'],
      })
      const wrapped = new Set(['Show Submissions', 'My Submissions'])
      const offsetTop = vi
        .spyOn(HTMLElement.prototype, 'offsetTop', 'get')
        .mockImplementation(function (this: HTMLElement) {
          return wrapped.has(this.textContent ?? '') ? 40 : 0
        })
      try {
        render(<PrimaryNav />)
        expect(barLinks().filter(a => a.hasAttribute('inert')).map(a => a.textContent)).toEqual([
          'Show Submissions', 'My Submissions',
        ])
      } finally {
        offsetTop.mockRestore()
      }
    })

    // The top bar's editor, elsewhere on the page, says so while links are
    // clipped. The bar is the one that knows.
    describe('what it tells the top bar editor', () => {
      function Reader() {
        return <output>{useTopBarLinksClipped() ? 'clipped' : 'all fit'}</output>
      }

      it('says nothing is clipped while every link fits', () => {
        render(
          <>
            <PrimaryNav />
            <Reader />
          </>
        )
        expect(screen.getByRole('status')).toHaveTextContent('all fit')
      })

      it('says links are clipped while some are, and stops once the bar has left the page', () => {
        mockAuth.mockReturnValue(signedIn)
        setStoredNavShortcuts({ version: 1, top_bar: ['home', 'shows', 'show_submissions'] })
        const offsetTop = vi
          .spyOn(HTMLElement.prototype, 'offsetTop', 'get')
          .mockImplementation(function (this: HTMLElement) {
            return this.textContent === 'Show Submissions' ? 40 : 0
          })
        try {
          const { rerender } = render(
            <>
              <PrimaryNav />
              <Reader />
            </>
          )
          expect(screen.getByRole('status')).toHaveTextContent('clipped')

          rerender(<Reader />)
          expect(screen.getByRole('status')).toHaveTextContent('all fit')
        } finally {
          offsetTop.mockRestore()
        }
      })
    })
  })
})
