import { describe, it, expect } from 'vitest'
import {
  NAV_VIEWERS, accountNavItems, browseGroups, composeBrowseMenu, composeBrowseSheet,
  contributeItems, editorialItems, navDestination, visibleNavItems,
} from './navData'
import {
  BOTTOM_BAR_SLOT_COUNT, BROWSE_SHORTCUT_ID, SHORTCUT_PAGE_IDS, TOP_BAR_MAX_LINKS,
  barEditorAnchor, barEditorHref, bottomBarHome, bottomBarHrefs, bottomBarSlot, canEditNavShortcuts,
  isDefaultTopBar, navShortcutsWithBar, resolveNavShortcuts, shortcutDestination, storedBarIds, topBarLink,
} from './navShortcuts'
import type { NavShortcuts, NavShortcutsDocument } from './navShortcuts'

const bottomIds = (bars: NavShortcuts) => bars.bottomBar.map(slot => slot.id)
const topIds = (bars: NavShortcuts) => bars.topBar.map(link => link.id)
const topLabels = (bars: NavShortcuts) => bars.topBar.map(link => link.destination.label)

const signedIn = (stored: unknown) =>
  resolveNavShortcuts('signed-in', stored as NavShortcutsDocument)

describe('the shortcut catalog', () => {
  // The owner's rule is "everything in today's menus": a page added to a menu
  // must be given an id here, and a page with an id must be in a menu.
  it('names exactly the in-site pages of the menus and the bars', () => {
    const menuHrefs = new Set(
      [
        navDestination('/'),
        ...composeBrowseSheet('signed-in', new Set()).groups.flatMap(g => g.items),
      ]
        .filter(item => !item.external)
        .map(item => item.href)
    )
    const catalogHrefs = new Set(SHORTCUT_PAGE_IDS.map(id => shortcutDestination(id)!.href))
    expect(catalogHrefs).toEqual(menuHrefs)
    expect(SHORTCUT_PAGE_IDS).toHaveLength(27)
  })

  it('gives every page one id, and Browse an id no page has', () => {
    const hrefs = SHORTCUT_PAGE_IDS.map(id => shortcutDestination(id)!.href)
    expect(new Set(hrefs).size).toBe(hrefs.length)
    expect(SHORTCUT_PAGE_IDS).not.toContain(BROWSE_SHORTCUT_ID)
    expect(shortcutDestination(BROWSE_SHORTCUT_ID)).toBeUndefined()
  })

  // The API rejects any other id, so one that broke the format could be
  // picked and never saved.
  it('uses only ids the API accepts', () => {
    for (const id of [...SHORTCUT_PAGE_IDS, BROWSE_SHORTCUT_ID]) {
      expect(id, id).toMatch(/^[a-z][a-z0-9_]*$/)
      expect(new TextEncoder().encode(id).length, id).toBeLessThanOrEqual(40)
    }
  })

  // A page only an admin can open would be a dead tab for everyone else.
  it('holds no admin-only page', () => {
    for (const id of SHORTCUT_PAGE_IDS) {
      expect(shortcutDestination(id)!.adminOnly, id).toBeFalsy()
    }
  })

  it('does not look an id up on the object prototype', () => {
    expect(shortcutDestination('constructor')).toBeUndefined()
    expect(shortcutDestination('toString')).toBeUndefined()
  })

  it('covers every menu table the catalog is checked against', () => {
    // Guards the first test's source list: if a menu table stopped feeding the
    // Browse sheet, that test would pass while the catalog fell behind it.
    const sheetHrefs = composeBrowseSheet('signed-in', new Set()).hrefs
    const menus = [...browseGroups.flatMap(g => g.items), ...contributeItems, ...editorialItems]
    for (const item of menus.filter(i => !i.external)) {
      expect(sheetHrefs).toContain(item.href)
    }
  })
})

describe('what a bar can hold', () => {
  it('lets a bottom slot hold Browse and any page but Home', () => {
    for (const id of SHORTCUT_PAGE_IDS) {
      expect(bottomBarSlot(id) !== undefined, id).toBe(id !== 'home')
    }
    expect(bottomBarSlot(BROWSE_SHORTCUT_ID)).toEqual({ kind: 'browse', id: 'browse' })
    expect(bottomBarSlot('no_such_page')).toBeUndefined()
  })

  it('lets the top bar hold any page, and not Browse', () => {
    for (const id of SHORTCUT_PAGE_IDS) {
      expect(topBarLink(id), id).toEqual({ id, destination: shortcutDestination(id) })
    }
    expect(topBarLink(BROWSE_SHORTCUT_ID)).toBeUndefined()
    expect(topBarLink('no_such_page')).toBeUndefined()
  })

  // The desktop counterpart of the phone's rule: a page a person leaves off
  // their top bar is still one click from it. The logo goes home, the account
  // menu and the two menus list their own pages, and the Browse menu's
  // Discover column takes the rest. A page added to the catalog with no such
  // second link fails here.
  it('leaves every page a link from the top bar when the bar holds none of them', () => {
    const fromTheBar = new Set(
      [
        navDestination('/'),
        ...accountNavItems(null),
        ...composeBrowseMenu(new Set()).groups.flatMap(g => g.items),
        ...contributeItems,
        ...editorialItems,
      ].map(item => item.href)
    )
    for (const id of SHORTCUT_PAGE_IDS) {
      expect(fromTheBar.has(shortcutDestination(id)!.href), id).toBe(true)
    }
  })

  // A bar as shown has to be savable as a list of ids, its defaults included,
  // and nothing else maps a destination back to the id that names it.
  it('gives every entry of a bar the id that names it', () => {
    for (const viewer of NAV_VIEWERS) {
      const { bottomBar, topBar } = resolveNavShortcuts(viewer, undefined)
      for (const slot of bottomBar) expect(bottomBarSlot(slot.id), slot.id).toEqual(slot)
      for (const link of topBar) expect(topBarLink(link.id), link.id).toEqual(link)
    }
    expect(topIds(signedIn({ version: 1, top_bar: ['tags', 'home'] }))).toEqual(['tags', 'home'])
  })
})

describe('the default bars', () => {
  it('are the bars every viewer had before shortcuts', () => {
    expect(bottomIds(resolveNavShortcuts('signed-in', undefined))).toEqual([
      'shows', 'library', 'browse',
    ])
    expect(bottomIds(resolveNavShortcuts('signed-out', undefined))).toEqual([
      'shows', 'radio', 'browse',
    ])
    for (const viewer of NAV_VIEWERS) {
      expect(topLabels(resolveNavShortcuts(viewer, undefined))).toEqual([
        'Home', 'Shows', 'Radio', 'Artists', 'Graph', 'Atlas',
      ])
    }
  })

  // The Browse tab links nowhere: it opens a sheet.
  it('count Home and the link tabs, not Browse, as the pages the bottom bar links to', () => {
    expect([...bottomBarHrefs(resolveNavShortcuts('signed-in', undefined).bottomBar)]).toEqual([
      '/', '/shows', '/library',
    ])
    expect([
      ...bottomBarHrefs(signedIn({ version: 1, bottom_bar: ['atlas', 'radio', 'tags'] }).bottomBar),
    ]).toEqual(['/', '/atlas', '/radio', '/tags'])
  })

  it('lead the bottom bar with Home, outside its three slots', () => {
    expect(bottomBarHome).toEqual(navDestination('/'))
    for (const viewer of NAV_VIEWERS) {
      const slots = resolveNavShortcuts(viewer, undefined).bottomBar
      expect(slots.some(slot => slot.kind === 'link' && slot.destination.href === '/')).toBe(false)
    }
  })

  // A signed-out viewer never has a stored list, so the signed-out defaults
  // are the only bars one sees: nothing on them may need an account.
  it('hold nothing a signed-out viewer cannot open', () => {
    const open = [
      '/',
      ...composeBrowseSheet('signed-out', new Set()).groups.flatMap(group =>
        visibleNavItems(group.items, null).map(item => item.href)
      ),
    ]
    const { bottomBar, topBar } = resolveNavShortcuts('signed-out', undefined)
    const shown = [
      ...bottomBar.flatMap(slot => (slot.kind === 'link' ? [slot.destination] : [])),
      ...topBar.map(link => link.destination),
    ]
    expect(shown.length).toBeGreaterThan(0)
    for (const destination of shown) expect(open, destination.label).toContain(destination.href)
  })

  it('fill the bottom bar and fit the top bar', () => {
    for (const viewer of NAV_VIEWERS) {
      const bars = resolveNavShortcuts(viewer, null)
      expect(bars.bottomBar).toHaveLength(BOTTOM_BAR_SLOT_COUNT)
      expect(bars.topBar.length).toBeLessThanOrEqual(TOP_BAR_MAX_LINKS)
    }
  })

  // A stored document is an account's. A viewer who is not settled as signed
  // in has none, whatever a stale cache entry holds.
  it('are what a signed-out viewer gets whatever document is passed', () => {
    const stored = { version: 1, bottom_bar: ['atlas', 'radio', 'tags'], top_bar: [] }
    expect(resolveNavShortcuts('signed-out', stored)).toBe(
      resolveNavShortcuts('signed-out', undefined)
    )
  })
})

describe('isDefaultTopBar', () => {
  it('is true for every viewer with no stored top list', () => {
    for (const viewer of NAV_VIEWERS) {
      expect(isDefaultTopBar(resolveNavShortcuts(viewer, undefined).topBar)).toBe(true)
    }
    // A stored bottom list leaves the top bar the default one.
    const bottomOnly = signedIn({ version: 1, bottom_bar: ['shows', 'atlas', 'radio'] })
    expect(bottomIds(bottomOnly)).toEqual(['shows', 'atlas', 'radio'])
    expect(isDefaultTopBar(bottomOnly.topBar)).toBe(true)
  })

  it('is true when the stored top list cannot be shown', () => {
    expect(isDefaultTopBar(signedIn({ version: 1, top_bar: ['no_such_page'] }).topBar)).toBe(true)
  })

  // What the bar shows decides it, not where the list came from: a bar saved
  // back unchanged is still the default bar.
  it('is true for a stored list naming the default links in the default order', () => {
    const defaultIds = topIds(resolveNavShortcuts('signed-in', undefined))
    const sameLinks = signedIn({ version: 1, top_bar: defaultIds })
    expect(sameLinks.topBar).not.toBe(resolveNavShortcuts('signed-in', undefined).topBar)
    expect(isDefaultTopBar(sameLinks.topBar)).toBe(true)
  })

  it('is false for any other stored top list', () => {
    const defaultIds = topIds(resolveNavShortcuts('signed-in', undefined))
    const stored = (top_bar: string[]) => signedIn({ version: 1, top_bar }).topBar
    const reordered = [...defaultIds].reverse()
    expect(stored(reordered).map(link => link.id)).toEqual(reordered)
    expect(isDefaultTopBar(stored(reordered))).toBe(false)
    expect(isDefaultTopBar(stored(defaultIds.slice(0, -1)))).toBe(false)
    expect(isDefaultTopBar(stored([...defaultIds.slice(0, -1), 'leaderboard']))).toBe(false)
    expect(isDefaultTopBar(stored([]))).toBe(false)
  })
})

describe('resolveNavShortcuts for a signed-in viewer', () => {
  const defaults = resolveNavShortcuts('signed-in', undefined)

  it('shows the stored bottom tabs in stored order', () => {
    const bars = signedIn({ version: 1, bottom_bar: ['atlas', 'browse', 'shows'] })
    expect(bottomIds(bars)).toEqual(['atlas', 'browse', 'shows'])
    expect(bars.bottomBar[0]).toMatchObject({ kind: 'link', destination: { href: '/atlas' } })
    expect(bars.bottomBar[1]).toEqual({ kind: 'browse', id: 'browse' })
  })

  it('lets Browse leave the bottom bar', () => {
    const bars = signedIn({ version: 1, bottom_bar: ['shows', 'atlas', 'radio'] })
    expect(bars.bottomBar.every(slot => slot.kind === 'link')).toBe(true)
  })

  it('shows the stored top links in stored order', () => {
    const bars = signedIn({ version: 1, top_bar: ['atlas', 'show_submissions', 'home'] })
    expect(topLabels(bars)).toEqual(['Atlas', 'Show Submissions', 'Home'])
  })

  it('reads an empty top list as a choice of no links, not as no choice', () => {
    expect(signedIn({ version: 1, top_bar: [] }).topBar).toEqual([])
  })

  it('resolves each bar by itself', () => {
    const onlyBottom = signedIn({ version: 1, bottom_bar: ['atlas', 'radio', 'browse'] })
    expect(bottomIds(onlyBottom)).toEqual(['atlas', 'radio', 'browse'])
    expect(onlyBottom.topBar).toBe(defaults.topBar)

    const onlyTop = signedIn({ version: 1, top_bar: ['tags'] })
    expect(topLabels(onlyTop)).toEqual(['Tags'])
    expect(onlyTop.bottomBar).toBe(defaults.bottomBar)

    // A bad list does not take the good one down with it.
    const oneBad = signedIn({ version: 1, bottom_bar: ['atlas', 'radio'], top_bar: ['tags'] })
    expect(oneBad.bottomBar).toBe(defaults.bottomBar)
    expect(topLabels(oneBad)).toEqual(['Tags'])
  })

  it('reads null lists and a document naming neither bar as both defaults', () => {
    expect(signedIn({ version: 1 })).toBe(defaults)
    expect(signedIn({ version: 1, bottom_bar: null, top_bar: null })).toBe(defaults)
    expect(signedIn(null)).toBe(defaults)
  })

  it.each([
    ['an id this build does not know', ['shows', 'no_such_page', 'browse']],
    ['a repeated id', ['shows', 'shows', 'browse']],
    ['too few tabs', ['shows', 'browse']],
    ['too many tabs', ['shows', 'radio', 'atlas', 'browse']],
    ['no tabs', []],
    ['a value that is not a string', ['shows', 7, 'browse']],
    ['a value that is not a list', 'shows,radio,browse'],
    ['an id that is a key of every object', ['shows', 'constructor', 'browse']],
    // Home leads every bottom bar already.
    ['Home, which the bar shows without being asked', ['home', 'shows', 'browse']],
  ])('falls back to the default bottom bar for %s', (_case, bottom_bar) => {
    expect(signedIn({ version: 1, bottom_bar }).bottomBar).toBe(defaults.bottomBar)
  })

  it.each([
    ['an id this build does not know', ['home', 'no_such_page']],
    ['a repeated id', ['home', 'home']],
    ['more links than the bar holds', ['home', 'shows', 'radio', 'artists', 'graph', 'atlas', 'tags']],
    ['Browse, which is a sheet and not a page', ['home', 'browse']],
    ['a value that is not a list', { 0: 'home' }],
  ])('falls back to the default top bar for %s', (_case, top_bar) => {
    expect(signedIn({ version: 1, top_bar }).topBar).toBe(defaults.topBar)
  })

  it('does not read a document of another version', () => {
    const lists = { bottom_bar: ['atlas', 'radio', 'browse'], top_bar: ['tags'] }
    expect(signedIn({ version: 2, ...lists })).toBe(defaults)
    expect(signedIn(lists)).toBe(defaults)
    expect(signedIn('not a document')).toBe(defaults)
  })

  it('lets the top bar hold Home, which only the bottom bar fixes in place', () => {
    expect(topLabels(signedIn({ version: 1, top_bar: ['shows', 'home'] }))).toEqual(['Shows', 'Home'])
  })

  it('accepts the most links the top bar holds', () => {
    const top_bar = ['tags', 'charts', 'labels', 'venues', 'blog', 'dj_sets']
    expect(top_bar).toHaveLength(TOP_BAR_MAX_LINKS)
    expect(signedIn({ version: 1, top_bar }).topBar).toHaveLength(TOP_BAR_MAX_LINKS)
  })
})

describe('storedBarIds', () => {
  const stored = { version: 1, bottom_bar: ['atlas', 'radio', 'browse'], top_bar: ['tags', 'home'] }

  it('is the list the account stores for that bar, in stored order', () => {
    expect(storedBarIds(stored, 'bottom_bar')).toEqual(['atlas', 'radio', 'browse'])
    expect(storedBarIds(stored, 'top_bar')).toEqual(['tags', 'home'])
  })

  it('is undefined for a bar the account stores no list for', () => {
    expect(storedBarIds(null, 'top_bar')).toBeUndefined()
    expect(storedBarIds(undefined, 'top_bar')).toBeUndefined()
    expect(storedBarIds({ version: 1, bottom_bar: stored.bottom_bar }, 'top_bar')).toBeUndefined()
    expect(storedBarIds({ version: 1, top_bar: null }, 'top_bar')).toBeUndefined()
  })

  it('reads an empty top list as a list: a choice of no links', () => {
    expect(storedBarIds({ version: 1, top_bar: [] }, 'top_bar')).toEqual([])
  })

  it('is the stored list even when this build cannot show it', () => {
    expect(storedBarIds({ version: 1, top_bar: ['a_page_from_later'] }, 'top_bar')).toEqual([
      'a_page_from_later',
    ])
  })

  it('is undefined for a document of another version, and for a list that repeats an id', () => {
    expect(storedBarIds({ ...stored, version: 2 }, 'top_bar')).toBeUndefined()
    expect(storedBarIds({ version: 1, top_bar: ['tags', 'tags'] }, 'top_bar')).toBeUndefined()
    expect(storedBarIds('not a document' as unknown as NavShortcutsDocument, 'top_bar')).toBeUndefined()
  })
})

describe('canEditNavShortcuts', () => {
  it('is false until the stored document has been read', () => {
    expect(canEditNavShortcuts(undefined)).toBe(false)
  })

  it('is true for an account that stores nothing, or a document of the version this build reads', () => {
    expect(canEditNavShortcuts(null)).toBe(true)
    expect(canEditNavShortcuts({ version: 1 })).toBe(true)
    expect(canEditNavShortcuts({ version: 1, top_bar: ['home', 'a_page_from_later'] })).toBe(true)
  })

  it('is false for a document of another version, which a write would replace whole', () => {
    expect(canEditNavShortcuts({ version: 2, top_bar: ['home'] })).toBe(false)
  })
})

describe('navShortcutsWithBar', () => {
  it('stores the bar and carries the other bar over as stored', () => {
    const stored = { version: 1, bottom_bar: ['atlas', 'radio', 'browse'], top_bar: ['tags'] }
    expect(navShortcutsWithBar(stored, 'top_bar', ['home', 'graph'])).toEqual({
      version: 1,
      bottom_bar: ['atlas', 'radio', 'browse'],
      top_bar: ['home', 'graph'],
    })
    expect(navShortcutsWithBar(stored, 'bottom_bar', ['shows', 'library', 'atlas'])).toEqual({
      version: 1,
      bottom_bar: ['shows', 'library', 'atlas'],
      top_bar: ['tags'],
    })
  })

  it('names only the bar it was given when the account stored nothing', () => {
    expect(navShortcutsWithBar(null, 'top_bar', ['home'])).toEqual({ version: 1, top_bar: ['home'] })
    expect(navShortcutsWithBar(undefined, 'bottom_bar', ['shows', 'library', 'atlas'])).toEqual({
      version: 1,
      bottom_bar: ['shows', 'library', 'atlas'],
    })
  })

  // The default is not copied into the document: a later change of the
  // defaults has to reach a person who reset their bar.
  it('drops a bar taken back to its default, and keeps the other', () => {
    const stored = { version: 1, bottom_bar: ['atlas', 'radio', 'browse'], top_bar: ['tags'] }
    expect(navShortcutsWithBar(stored, 'bottom_bar', null)).toEqual({ version: 1, top_bar: ['tags'] })
    expect(navShortcutsWithBar(stored, 'top_bar', null)).toEqual({
      version: 1,
      bottom_bar: ['atlas', 'radio', 'browse'],
    })
  })

  it('is null, the stored document deleted, when no list is left', () => {
    expect(navShortcutsWithBar({ version: 1, top_bar: ['tags'] }, 'top_bar', null)).toBeNull()
    expect(navShortcutsWithBar(null, 'bottom_bar', null)).toBeNull()
  })

  it('stores an empty top list as a list, not as the default', () => {
    expect(navShortcutsWithBar(null, 'top_bar', [])).toEqual({ version: 1, top_bar: [] })
  })

  // A write replaces the whole document, so a page a newer build stored on
  // the other bar must survive a save from this one.
  it('carries over a list of the other bar that this build cannot show', () => {
    const stored = { version: 1, bottom_bar: ['atlas', 'a_page_from_later', 'browse'] }
    expect(navShortcutsWithBar(stored, 'top_bar', ['home'])).toEqual({
      version: 1,
      bottom_bar: ['atlas', 'a_page_from_later', 'browse'],
      top_bar: ['home'],
    })
  })

  it('hands back lists of its own, not the ones it was given', () => {
    const stored = { version: 1, bottom_bar: ['atlas', 'radio', 'browse'] }
    const ids = ['home']
    const next = navShortcutsWithBar(stored, 'top_bar', ids)
    expect(next?.top_bar).not.toBe(ids)
    expect(next?.bottom_bar).not.toBe(stored.bottom_bar)
  })
})

describe('the way to a bar editor', () => {
  it('is the Appearance settings page, at the fragment the editor card carries as its id', () => {
    expect(barEditorHref('bottom_bar')).toBe(`/settings/appearance#${barEditorAnchor('bottom_bar')}`)
    expect(barEditorHref('top_bar')).toBe(`/settings/appearance#${barEditorAnchor('top_bar')}`)
    expect(barEditorAnchor('bottom_bar')).not.toBe(barEditorAnchor('top_bar'))
  })
})
