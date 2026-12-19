import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { BrowseMenu } from './BrowseMenu'
import { browseGroups } from './navData'
import { resolveNavShortcuts } from './navShortcuts'

let mockPathname = '/'
vi.mock('next/navigation', () => ({
  usePathname: () => mockPathname,
  useRouter: () => ({ prefetch: () => {} }),
}))

// Anonymous viewer by default. BrowseMenu gates any authOnly/adminOnly
// entries through visibleNavItems (none exist in browseGroups today), and
// its last row on there being an account.
let mockUser: { email: string } | null = null
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ isAuthenticated: mockUser !== null, user: mockUser }),
}))

// What the default top bar shows, read from the defaults themselves: all
// four pages the Discover column can list, so the menu has its three columns.
const DEFAULT_BAR = new Set(
  resolveNavShortcuts('signed-out', undefined).topBar.map(link => link.destination.href)
)

// Must stay in lockstep with useHoverIntentMenu.ts open/close delays.
const OPEN_DELAY_MS = 50
const CLOSE_DELAY_MS = 200

const browseTrigger = () => screen.getByRole('button', { name: 'Browse the catalog' })
const menuOpen = () => screen.queryByRole('menuitem', { name: 'Artists' }) !== null

describe('BrowseMenu', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/'
    mockUser = null
  })

  // Product Designs XakQQ0nYGqnt77PrHKO9IE, board 2421:7718.
  describe('the row that opens the top bar editor', () => {
    it('ends a signed-in viewer\'s menu, under the columns', async () => {
      mockUser = { email: 'viewer@example.test' }
      const user = userEvent.setup()
      render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
      await user.click(browseTrigger())
      await screen.findByRole('menuitem', { name: 'Artists' })

      const rows = screen.getAllByRole('menuitem')
      const last = rows[rows.length - 1]
      expect(last).toHaveAccessibleName('Customize top bar')
      expect(last).toHaveAttribute('href', '/settings/appearance#top-bar')
      // Not a page of any column: the columns are what they were.
      expect(last.closest('[role="group"]')).toBeNull()
      expect(screen.getAllByRole('group').map(group => group.firstElementChild?.textContent)).toEqual([
        'Catalog', 'Curation', 'Scenes',
      ])
    })

    it('is not offered to a visitor, who has no links of their own to choose', async () => {
      const user = userEvent.setup()
      render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
      await user.click(browseTrigger())
      await screen.findByRole('menuitem', { name: 'Artists' })

      expect(screen.queryByRole('menuitem', { name: 'Customize top bar' })).not.toBeInTheDocument()
      expect(screen.queryByRole('separator')).not.toBeInTheDocument()
    })

    // The card the row leads to takes focus on arrival, and the menu hands
    // focus back to its trigger a moment after it has left the page.
    it('leaves focus with what took it while the menu closed, and gives it back to the trigger otherwise', async () => {
      mockUser = { email: 'viewer@example.test' }
      const user = userEvent.setup()
      render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
      const destination = document.createElement('div')
      destination.tabIndex = -1
      document.body.append(destination)

      await user.click(browseTrigger())
      fireEvent.click(await screen.findByRole('menuitem', { name: 'Customize top bar' }))
      destination.focus()
      await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
      await act(() => new Promise(resolve => setTimeout(resolve, 0)))
      expect(destination).toHaveFocus()

      await user.click(browseTrigger())
      await screen.findByRole('menuitem', { name: 'Artists' })
      await user.keyboard('{Escape}')
      await waitFor(() => expect(browseTrigger()).toHaveFocus())
      destination.remove()
    })
  })

  it('opens on click and renders the three scent-rich column headers', async () => {
    const user = userEvent.setup()
    render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
    await user.click(screen.getByRole('button', { name: 'Browse the catalog' }))
    // Column headers carry no role; assert their text is present once open.
    expect(await screen.findByText('Catalog')).toBeInTheDocument()
    expect(screen.getByText('Curation')).toBeInTheDocument()
    expect(screen.getByText('Scenes')).toBeInTheDocument()
  })

  // Product Designs XakQQ0nYGqnt77PrHKO9IE, boards 2447:1170 and 2448:1184.
  describe('Discover column', () => {
    /** The menu's column headings, in column order. */
    const columnHeadings = () =>
      screen.getAllByRole('group').map(group => group.firstElementChild?.textContent)

    it('is absent while the bar shows Shows, Radio, Graph and Atlas', async () => {
      const user = userEvent.setup()
      render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
      await user.click(browseTrigger())
      await screen.findByRole('menuitem', { name: 'Artists' })
      expect(columnHeadings()).toEqual(['Catalog', 'Curation', 'Scenes'])
      for (const name of ['Shows', 'Radio', 'Graph', 'Atlas']) {
        expect(screen.queryByRole('menuitem', { name })).not.toBeInTheDocument()
      }
    })

    it('leads the menu with the pages the bar is not showing, as links', async () => {
      const user = userEvent.setup()
      render(<BrowseMenu shownBarHrefs={new Set(['/atlas', '/shows', '/tags'])} />)
      await user.click(browseTrigger())
      await screen.findByRole('menuitem', { name: 'Artists' })

      expect(columnHeadings()).toEqual(['Discover', 'Catalog', 'Curation', 'Scenes'])
      const discover = screen.getAllByRole('group')[0]
      const rows = Array.from(discover.querySelectorAll('[role="menuitem"]'))
      expect(rows.map(row => [row.textContent, row.getAttribute('href')])).toEqual([
        ['Radio', '/radio'],
        ['Graph', '/graph'],
      ])
      expect(screen.queryByRole('menuitem', { name: 'Shows' })).not.toBeInTheDocument()
      expect(screen.queryByRole('menuitem', { name: 'Atlas' })).not.toBeInTheDocument()
    })

    // The keyboard walks the columns in document order: opening the menu
    // from the keyboard lands on the first Discover row, and the arrow goes
    // on into Catalog.
    it('puts its rows first in the keyboard order', async () => {
      const user = userEvent.setup()
      render(<BrowseMenu shownBarHrefs={new Set(['/shows', '/radio', '/graph'])} />)
      browseTrigger().focus()
      await user.keyboard('{Enter}')
      const atlas = await screen.findByRole('menuitem', { name: 'Atlas' })
      await waitFor(() => expect(atlas).toHaveFocus())
      await user.keyboard('{ArrowDown}')
      expect(screen.getByRole('menuitem', { name: 'Artists' })).toHaveFocus()
    })

    it('lights the trigger on a page the column lists', () => {
      mockPathname = '/radio/wfmu'
      render(<BrowseMenu shownBarHrefs={new Set(['/shows'])} />)
      expect(browseTrigger().className).toContain('font-semibold')
    })

    // Submit a Show sits under Shows and is the Contribute menu's page. With
    // Shows in the column, the nearer page's menu is the one lit.
    it('leaves the trigger unlit on a page under one of its own that the Contribute menu lists', () => {
      mockPathname = '/shows/submit'
      render(<BrowseMenu shownBarHrefs={new Set(['/atlas'])} />)
      expect(browseTrigger().className).not.toContain('font-semibold')
    })

    it('lights the trigger on a page under one of its own that no other menu lists', () => {
      mockPathname = '/shows/the-rebel-lounge-2026-12-31'
      render(<BrowseMenu shownBarHrefs={new Set(['/atlas'])} />)
      expect(browseTrigger().className).toContain('font-semibold')
    })

    it('leaves the trigger unlit on a page the bar still shows', () => {
      mockPathname = '/radio/wfmu'
      render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
      expect(browseTrigger().className).not.toContain('font-semibold')
    })
  })

  it('every catalog + curation item is a real link to its route', async () => {
    const user = userEvent.setup()
    render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
    await user.click(screen.getByRole('button', { name: 'Browse the catalog' }))

    const cases: Array<[string, string]> = [
      ['Artists', '/artists'],
      ['Venues', '/venues'],
      ['Releases', '/releases'],
      ['Labels', '/labels'],
      ['Festivals', '/festivals'],
      ['Collections', '/collections'],
      ['Charts', '/charts'],
      ['Tags', '/tags'],
      ['Leaderboard', '/community/leaderboard'],
    ]
    for (const [name, href] of cases) {
      expect(await screen.findByRole('menuitem', { name })).toHaveAttribute('href', href)
    }
  })

  it('renders Browse → Scenes shortcuts from navData (href wiring)', async () => {
    const user = userEvent.setup()
    render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
    await user.click(screen.getByRole('button', { name: 'Browse the catalog' }))

    // Wiring only — HTTP 200 resolution was verified manually against stage
    // (2026-07-22), not by this unit test. Lock the curated set so a silent
    // navData edit still fails here.
    const scenes = browseGroups.find(g => g.label === 'Scenes')!.items
    expect(scenes.map(i => i.href)).toEqual([
      '/scenes/phoenix-az',
      '/scenes/tucson-az',
      '/scenes/los-angeles-ca',
      '/scenes/denver-co',
      '/scenes',
    ])
    for (const item of scenes) {
      expect(await screen.findByRole('menuitem', { name: item.label })).toHaveAttribute(
        'href',
        item.href
      )
    }
  })

  it('opens via keyboard (Enter on the focused trigger) — APG menu pattern', async () => {
    const user = userEvent.setup()
    render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
    const triggerEl = screen.getByRole('button', { name: 'Browse the catalog' })
    triggerEl.focus()
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('menuitem', { name: 'Artists' })).toBeInTheDocument()
  })

  // The menu is not modal, so a click elsewhere closes it and leaves focus
  // where the click put it. The menu remembers such a close only until its
  // content has left the page, so the next close from the keyboard still
  // gives focus back to the trigger.
  it('gives focus back to the trigger on Escape after an earlier close by a click elsewhere', async () => {
    const user = userEvent.setup()
    render(
      <>
        <BrowseMenu shownBarHrefs={DEFAULT_BAR} />
        <input aria-label="Search" />
      </>
    )
    const search = screen.getByRole('textbox', { name: 'Search' })

    await user.click(browseTrigger())
    await screen.findByRole('menuitem', { name: 'Artists' })
    await user.click(search)
    await waitFor(() => expect(menuOpen()).toBe(false))
    // The hand-back runs a task after the menu has left the page.
    await act(() => new Promise(resolve => setTimeout(resolve, 0)))
    expect(search).toHaveFocus()

    browseTrigger().focus()
    await user.keyboard('{Enter}')
    await screen.findByRole('menuitem', { name: 'Artists' })
    // Focus has to be in the menu for its return to mean anything.
    await waitFor(() => expect(browseTrigger()).not.toHaveFocus())
    await user.keyboard('{Escape}')
    await waitFor(() => expect(menuOpen()).toBe(false))
    await waitFor(() => expect(browseTrigger()).toHaveFocus())
  })

  it('Escape closes the menu and returns focus to the trigger', async () => {
    const user = userEvent.setup()
    render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
    const triggerEl = screen.getByRole('button', { name: 'Browse the catalog' })
    await user.click(triggerEl)
    expect(await screen.findByRole('menuitem', { name: 'Artists' })).toBeInTheDocument()

    await user.keyboard('{Escape}')
    expect(screen.queryByRole('menuitem', { name: 'Artists' })).not.toBeInTheDocument()
    expect(triggerEl).toHaveFocus()
  })

  it('marks the trigger active when on a destination route', () => {
    mockPathname = '/venues'
    render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
    // navItemClassName sets the active weight. (The foreground colour is no
    // test: an inactive item names it too, for hover.)
    expect(screen.getByRole('button', { name: 'Browse the catalog' }).className).toContain(
      'font-semibold'
    )
  })

  // Hover-intent path: fireEvent + fake timers only — userEvent + fake timers
  // can deadlock (see pattern_userevent_blur_timer_flake).
  describe('hover-intent timing', () => {
    beforeEach(() => {
      vi.useFakeTimers()
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it('opens after the open delay, not before', () => {
      render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
      fireEvent.pointerEnter(browseTrigger())

      act(() => {
        vi.advanceTimersByTime(OPEN_DELAY_MS - 1)
      })
      expect(menuOpen()).toBe(false)

      act(() => {
        vi.advanceTimersByTime(1)
      })
      expect(menuOpen()).toBe(true)
    })

    it('closes after the close delay when leaving the trigger without entering the panel', () => {
      render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
      fireEvent.pointerEnter(browseTrigger())
      act(() => {
        vi.advanceTimersByTime(OPEN_DELAY_MS)
      })
      expect(menuOpen()).toBe(true)

      fireEvent.pointerLeave(browseTrigger())
      act(() => {
        vi.advanceTimersByTime(CLOSE_DELAY_MS - 1)
      })
      expect(menuOpen()).toBe(true)

      act(() => {
        vi.advanceTimersByTime(1)
      })
      expect(menuOpen()).toBe(false)
    })

    it('cancels a pending close when the pointer enters the panel (diagonal-travel grace)', () => {
      render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
      fireEvent.pointerEnter(browseTrigger())
      act(() => {
        vi.advanceTimersByTime(OPEN_DELAY_MS)
      })
      expect(menuOpen()).toBe(true)

      // Leaving the trigger arms the close timer; entering the panel clears it.
      fireEvent.pointerLeave(browseTrigger())
      fireEvent.pointerEnter(screen.getByRole('menu'))
      act(() => {
        vi.advanceTimersByTime(CLOSE_DELAY_MS)
      })
      expect(menuOpen()).toBe(true)
    })

    it('clears a pending open timer on unmount (no state update after unmount)', () => {
      const clearTimeoutSpy = vi.spyOn(globalThis, 'clearTimeout')
      const { unmount } = render(<BrowseMenu shownBarHrefs={DEFAULT_BAR} />)
      fireEvent.pointerEnter(browseTrigger())
      // Unmount effect must clearTimeout the pending open so setOpen never fires.
      const clearsBeforeUnmount = clearTimeoutSpy.mock.calls.length
      unmount()
      expect(clearTimeoutSpy.mock.calls.length).toBeGreaterThan(clearsBeforeUnmount)

      expect(() => {
        act(() => {
          vi.runOnlyPendingTimers()
        })
      }).not.toThrow()
      expect(screen.queryByRole('menuitem', { name: 'Artists' })).not.toBeInTheDocument()
      clearTimeoutSpy.mockRestore()
    })
  })
})
