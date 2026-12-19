import { describe, it, expect } from 'vitest'
import { Bell, Library } from 'lucide-react'
import {
  NAV_VIEWERS, PROFILE_CLAIM_HREF, accountNavItems, activeNavHref, browseGroups,
  buildDestinationIndex, composeBrowseMenu, composeBrowseSheet, contributeItems, editorialItems,
  navDestination, profileHref, sidebarAccountItems, sidebarGroups, visibleNavItems,
} from './navData'
import type { NavViewer } from './navData'

describe('profileHref', () => {
  it('deep-links to the public identity view when the user has a username', () => {
    expect(profileHref({ username: 'reggie' })).toBe('/users/reggie')
  })

  it('routes to the claim-username self view without one', () => {
    expect(profileHref({})).toBe(PROFILE_CLAIM_HREF)
    expect(profileHref(null)).toBe(PROFILE_CLAIM_HREF)
  })
})

describe('accountNavItems', () => {
  it('is the canonical account set, in menu order, with Admin flagged last', () => {
    const items = accountNavItems(null)
    expect(items.map(i => i.label)).toEqual([
      'Notifications', 'Library', 'Profile', 'Settings', 'Appearance', 'Admin',
    ])
    // Admin last is load-bearing: UserMenu renders the adminOnly partition
    // after a separator while the mobile sheet renders in list order — a
    // non-admin entry after Admin would order differently per surface.
    expect(items.at(-1)?.adminOnly).toBe(true)
    expect(items.filter(i => i.adminOnly)).toHaveLength(1)
  })

  it('resolves the Profile href through the username rule', () => {
    const profile = accountNavItems({ username: 'reggie' }).find(i => i.label === 'Profile')
    expect(profile?.href).toBe('/users/reggie')
  })

  it('keeps Notification Filters desktop-only (PSY-1821 decision)', () => {
    // The rail carries it; the account menus do not — mobile reaches it via
    // the link on /notifications. Changing this is a product decision, not a
    // refactor.
    const hrefs = accountNavItems(null).map(i => i.href)
    expect(hrefs).not.toContain('/settings/notification-filters')
    expect(sidebarAccountItems(null).map(i => i.href)).toContain(
      '/settings/notification-filters'
    )
  })
})

describe('composeBrowseSheet', () => {
  const discover = (viewer: NavViewer, barHrefs: string[]) =>
    composeBrowseSheet(viewer, new Set(barHrefs))
      .groups.find(g => g.label === 'Discover')!
      .items.map(i => i.label)

  // The default bars: a signed-in viewer's Library tab takes the place Radio
  // holds for a visitor, so Radio leads that viewer's Discover group.
  it('lists in Discover whichever of its destinations the bar does not hold', () => {
    expect(discover('signed-in', ['/', '/shows', '/library'])).toEqual(['Radio', 'Graph', 'Atlas'])
    expect(discover('signed-out', ['/', '/shows', '/radio'])).toEqual(['Graph', 'Atlas'])
  })

  it('follows a bar a person filled themselves', () => {
    expect(discover('signed-in', ['/', '/atlas', '/radio', '/tags'])).toEqual([
      'Shows', 'Library', 'Graph',
    ])
  })

  // Library needs an account.
  it('lists Library only for a signed-in viewer', () => {
    expect(discover('signed-in', ['/'])).toContain('Library')
    expect(discover('signed-out', ['/'])).not.toContain('Library')
  })

  // The reachability rule behind every bar a person can build: a page with no
  // menu of its own is on the bar or in the sheet, never in neither.
  it('never leaves a Discover destination in neither the bar nor the sheet', () => {
    const all = composeBrowseSheet('signed-in', new Set()).groups[0].items.map(i => i.href)
    for (const onBar of all) {
      const { hrefs } = composeBrowseSheet('signed-in', new Set(['/', onBar]))
      for (const href of all) {
        expect(href === onBar || hrefs.includes(href), `${href} with ${onBar} on the bar`).toBe(true)
      }
    }
  })

  it('lists the menu groups whole, whatever the bar holds', () => {
    const { groups } = composeBrowseSheet('signed-in', new Set(['/', '/artists', '/tags', '/blog']))
    const labels = (group: string) => groups.find(g => g.label === group)!.items.map(i => i.label)
    expect(labels('Catalog')).toContain('Artists')
    expect(labels('Curation')).toContain('Tags')
    expect(labels('Editorial')).toContain('Blog')
  })

  it('renders a destination two menus share once, under the first group that claims it', () => {
    const { groups } = composeBrowseSheet('signed-in', new Set())
    const owners = groups.filter(g => g.items.some(i => i.href === '/community/leaderboard'))
    expect(owners.map(g => g.label)).toEqual(['Curation'])
  })

  it('leaves external links out of the routes that light the Browse tab', () => {
    const { groups, hrefs } = composeBrowseSheet('signed-out', new Set())
    expect(groups.flatMap(g => g.items).some(i => i.external)).toBe(true)
    expect(hrefs.every(href => href.startsWith('/'))).toBe(true)
  })
})

describe('composeBrowseMenu', () => {
  const TABLE_HEADINGS = ['Catalog', 'Curation', 'Scenes']
  const headings = (shownBarHrefs: string[]) =>
    composeBrowseMenu(new Set(shownBarHrefs)).groups.map(group => group.label)
  // The Discover column's rows, or none when the menu has no such column.
  const discover = (shownBarHrefs: string[]) => {
    const [first] = composeBrowseMenu(new Set(shownBarHrefs)).groups
    return first.label === 'Discover' ? first.items.map(item => item.label) : []
  }

  it('is the three tables alone for a bar showing Shows, Radio, Graph and Atlas', () => {
    expect(headings(['/shows', '/radio', '/artists', '/graph', '/atlas'])).toEqual(TABLE_HEADINGS)
  })

  it('leads with a Discover column of whichever of the four the bar is not showing, in their own order', () => {
    expect(headings(['/atlas', '/tags', '/shows'])).toEqual(['Discover', ...TABLE_HEADINGS])
    expect(discover(['/atlas', '/tags', '/shows'])).toEqual(['Radio', 'Graph'])
    expect(discover(['/graph'])).toEqual(['Shows', 'Radio', 'Atlas'])
  })

  it('lists all four for a bar with no links', () => {
    expect(discover([])).toEqual(['Shows', 'Radio', 'Graph', 'Atlas'])
  })

  // A page beneath one of the four is its own link, not that page.
  it('does not take a page beneath one of the four for the page itself', () => {
    expect(discover(['/shows/submit', '/radio', '/graph', '/atlas'])).toEqual(['Shows'])
  })

  it('names every page it lists as one the trigger stands for', () => {
    const menu = composeBrowseMenu(new Set(['/shows']))
    expect(menu.hrefs).toEqual(menu.groups.flatMap(group => group.items.map(item => item.href)))
    expect(menu.hrefs).toContain('/radio')
    expect(menu.hrefs).not.toContain('/shows')
  })

  // The column takes the pages no table lists. A page in both would be listed
  // twice in the menu, and the nearest-menu rule for the trigger would have
  // two answers.
  it('puts no page in its Discover column that a menu table lists', () => {
    const tableHrefs = new Set(
      [...browseGroups.flatMap(group => group.items), ...contributeItems, ...editorialItems].map(
        item => item.href
      )
    )
    const [column] = composeBrowseMenu(new Set()).groups
    expect(column.items.filter(item => tableHrefs.has(item.href))).toEqual([])
  })

  // One rule on both devices: a page the desktop column can list, the phone
  // sheet's Discover group can list too, for either viewer.
  it.each(NAV_VIEWERS)('lists no page the %s phone sheet leaves out', viewer => {
    const [column] = composeBrowseMenu(new Set()).groups
    const [sheetGroup] = composeBrowseSheet(viewer, new Set()).groups
    const sheetHrefs = sheetGroup.items.map(item => item.href)
    expect(sheetGroup.label).toBe(column.label)
    for (const item of column.items) expect(sheetHrefs, item.label).toContain(item.href)
  })
})

describe('activeNavHref', () => {
  it('picks the link the path sits at or under', () => {
    expect(activeNavHref('/shows/123', ['/', '/shows', '/radio'])).toBe('/shows')
    expect(activeNavHref('/', ['/', '/shows'])).toBe('/')
  })

  // A bar a person filled can hold a page and a page beneath it.
  it('picks the nearest link when two both hold the path, in either order', () => {
    expect(activeNavHref('/shows/submit', ['/shows', '/shows/submit'])).toBe('/shows/submit')
    expect(activeNavHref('/shows/submit', ['/shows/submit', '/shows'])).toBe('/shows/submit')
    expect(activeNavHref('/scenes/phoenix-az', ['/scenes', '/scenes/phoenix-az'])).toBe('/scenes/phoenix-az')
    expect(activeNavHref('/shows/123', ['/shows', '/shows/submit'])).toBe('/shows')
  })

  it('picks none for a path no link holds, and Home only for the home page', () => {
    expect(activeNavHref('/help', ['/', '/shows'])).toBeUndefined()
    expect(activeNavHref('/showsomething', ['/shows'])).toBeUndefined()
    expect(activeNavHref('/shows', [])).toBeUndefined()
  })
})

describe('visibleNavItems', () => {
  const admin = { email: 'a@test.com', is_admin: true }
  const member = { email: 'm@test.com', is_admin: false }

  it('gates adminOnly entries on the viewer, one way for every surface', () => {
    for (const items of [accountNavItems(null), sidebarAccountItems(null)]) {
      expect(visibleNavItems(items, admin).map(i => i.label)).toContain('Admin')
      expect(visibleNavItems(items, member).map(i => i.label)).not.toContain('Admin')
      expect(visibleNavItems(items, null).map(i => i.label)).not.toContain('Admin')
    }
  })

  it('gates authOnly entries on any signed-in viewer', () => {
    const community = sidebarGroups.find(g => g.label === 'Community')!
    expect(visibleNavItems(community.items, null).map(i => i.label)).not.toContain(
      'My Submissions'
    )
    expect(visibleNavItems(community.items, member).map(i => i.label)).toContain(
      'My Submissions'
    )
  })
})

describe('buildDestinationIndex', () => {
  const entry = { href: '/x', label: 'X', icon: Bell }

  it('collapses equal duplicates', () => {
    expect(buildDestinationIndex([[entry], [{ ...entry }]]).size).toBe(1)
  })

  it('throws on conflicting duplicates, gating flags included', () => {
    expect(() =>
      buildDestinationIndex([[entry], [{ ...entry, label: 'Y' }]])
    ).toThrow(/conflicting definitions/)
    expect(() =>
      buildDestinationIndex([[entry], [{ ...entry, icon: Library }]])
    ).toThrow(/conflicting definitions/)
    expect(() =>
      buildDestinationIndex([[entry], [{ ...entry, authOnly: true }]])
    ).toThrow(/conflicting definitions/)
    expect(() =>
      buildDestinationIndex([[entry], [{ ...entry, adminOnly: true }]])
    ).toThrow(/conflicting definitions/)
  })
})

describe('sidebarGroups', () => {
  it('has Discover and Community groups', () => {
    expect(sidebarGroups.map(g => g.label)).toEqual(['Discover', 'Community'])
  })

  it('Discover keeps the rail order of catalog + discovery destinations', () => {
    const discover = sidebarGroups.find(g => g.label === 'Discover')!
    expect(discover.items.map(i => i.label)).toEqual([
      'Shows', 'Festivals', 'Artists', 'Venues', 'Graph', 'Releases', 'Labels',
      'Tags', 'Scenes', 'Atlas', 'Collections', 'Charts', 'Radio',
    ])
  })

  it('Community keeps the rail order of contribute + editorial destinations', () => {
    const community = sidebarGroups.find(g => g.label === 'Community')!
    expect(community.items.map(i => i.label)).toEqual([
      'Contribute', 'Leaderboard', 'Requests', 'Blog', 'DJ Sets', 'Substack',
      'Submit a Show', 'My Submissions',
    ])
  })

  it('only Substack is external', () => {
    const external = sidebarGroups.flatMap(g => g.items).filter(i => i.external)
    expect(external.map(i => i.label)).toEqual(['Substack'])
  })
})

describe('composition integrity', () => {
  it('every rail entry matches its canonical definition (modulo declared label overrides)', () => {
    for (const item of [...sidebarGroups.flatMap(g => g.items), ...sidebarAccountItems(null)]) {
      expect(item.href, `${item.href} shape`).toMatch(/^(\/|https?:\/\/)/)
      if (item.href === PROFILE_CLAIM_HREF) continue // Profile: href resolved per-user
      const canonical = navDestination(item.href)
      expect(item.icon, `${item.href} icon`).toBe(canonical.icon)
      expect(!!item.external, `${item.href} external`).toBe(!!canonical.external)
    }
  })

  it('no two destinations within a rendered group share an icon (the double-Orbit defect class)', () => {
    // The mobile Scenes group is excluded: its city entries share MapPin on
    // purpose (same icon = same kind of destination).
    const blocks = [
      ...sidebarGroups.map(g => g.items),
      sidebarAccountItems(null),
      accountNavItems(null),
      ...NAV_VIEWERS.flatMap(viewer =>
        composeBrowseSheet(viewer, new Set())
          .groups.filter(g => g.label !== 'Scenes')
          .map(g => g.items)
      ),
    ]
    for (const items of blocks) {
      const icons = items.map(i => i.icon)
      expect(new Set(icons).size, items.map(i => i.label).join(',')).toBe(icons.length)
    }
  })
})

describe('navDestination', () => {
  it('throws on an unknown href so a typo fails at module load, not as a dead link', () => {
    expect(() => navDestination('/no-such-route')).toThrow(/unknown nav destination/)
  })

  it('applies per-surface label overrides without touching the canonical entry', () => {
    // Asserts the mechanism only — deliberately independent of what the
    // canonical copy actually says, so a pure copy edit can't fail it.
    const canonical = navDestination('/scenes').label
    expect(navDestination('/scenes', { label: 'Zzz' }).label).toBe('Zzz')
    expect(navDestination('/scenes').label).toBe(canonical)
  })
})
