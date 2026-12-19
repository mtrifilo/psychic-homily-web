import type { components } from '@/types/api'
import { ATLAS_PATHNAME } from '@/lib/atlasMapReady'
import { navDestination } from './navData'
import type { NavDestination, NavViewer } from './navData'

// Nav shortcuts: the tabs a signed-in person chose for the phone's bottom bar
// and the links they chose for the desktop top bar.
//
// The account stores two lists of destination ids. This module is the one
// list of what an id means and the one place a stored list becomes the
// destinations a bar renders. The server checks only the lists' shape, so
// anything it stored may name a page this build does not know.
//
// Isomorphic: nothing here touches the document, so the server render and the
// browser resolve one stored document to the same bars.

/** The stored document, as the profile carries it at `preferences.nav_shortcuts`. */
export type NavShortcutsDocument = components['schemas']['NavShortcuts']

/** The only document version this build reads. */
const NAV_SHORTCUTS_VERSION = 1

/** The bottom bar's tabs between the fixed Home and Account. */
export const BOTTOM_BAR_SLOT_COUNT = 3

/** The most links the top bar holds. */
export const TOP_BAR_MAX_LINKS = 6

/** The bottom bar's Browse tab. It opens a sheet, so it is not a page and the top bar cannot hold it. */
export const BROWSE_SHORTCUT_ID = 'browse'

/** Home's id. The bottom bar always leads with Home, so its three slots cannot hold it again. */
export const HOME_SHORTCUT_ID = 'home'

/**
 * Every page a person can put on a bar, by its stored id: the in-site pages
 * of the menus and nothing else.
 *
 * An id is permanent, because accounts store it. Never rename one, and never
 * give a retired id to another page. A page that leaves the menus leaves this
 * table; a stored list naming it then falls back to that bar's default.
 *
 * Ids are names, not paths, so a route can move without stranding a saved
 * choice. The API accepts lowercase letters, digits and underscores, 40 bytes
 * at most.
 */
const SHORTCUT_HREF_BY_ID = {
  home: '/',
  shows: '/shows',
  radio: '/radio',
  library: '/library',
  graph: '/graph',
  atlas: ATLAS_PATHNAME,
  artists: '/artists',
  venues: '/venues',
  releases: '/releases',
  labels: '/labels',
  festivals: '/festivals',
  collections: '/collections',
  charts: '/charts',
  tags: '/tags',
  leaderboard: '/community/leaderboard',
  scene_phoenix_az: '/scenes/phoenix-az',
  scene_tucson_az: '/scenes/tucson-az',
  scene_los_angeles_ca: '/scenes/los-angeles-ca',
  scene_denver_co: '/scenes/denver-co',
  scenes: '/scenes',
  submit_show: '/shows/submit',
  requests: '/requests',
  show_submissions: '/contribute/submissions',
  my_submissions: '/submissions',
  contribute: '/contribute',
  blog: '/blog',
  dj_sets: '/dj-sets',
} as const satisfies Record<string, string>

/** The id of a page that can sit on a bar. */
export type ShortcutPageId = keyof typeof SHORTCUT_HREF_BY_ID

// A Map, not the object above, for lookups by a stored string: `constructor`
// fits the id format and is a key of every object.
const destinationById: ReadonlyMap<string, NavDestination> = new Map(
  Object.entries(SHORTCUT_HREF_BY_ID).map(([id, href]) => [id, navDestination(href)])
)

/** Every page id, in table order. */
export const SHORTCUT_PAGE_IDS: readonly string[] = [...destinationById.keys()]

/** The page an id names, or undefined for an id this build does not know. */
export function shortcutDestination(id: string): NavDestination | undefined {
  return destinationById.get(id)
}

/** The tab that leads every bottom bar. It is not one of the three a person chooses. */
export const bottomBarHome: NavDestination = navDestination(SHORTCUT_HREF_BY_ID[HOME_SHORTCUT_ID])

/** One of the bottom bar's three tabs: a page, or the Browse sheet. */
export type BottomBarSlot =
  | { kind: 'link'; id: string; destination: NavDestination }
  | { kind: 'browse'; id: typeof BROWSE_SHORTCUT_ID }

/** One of the top bar's links. */
export interface TopBarLink {
  id: string
  destination: NavDestination
}

/**
 * The bars one viewer sees. Every entry carries its stored id, defaults
 * included, so a bar as shown can be saved back as a list of ids.
 */
export interface NavShortcuts {
  /** The tabs between Home and Account, in bar order. Always three. */
  bottomBar: readonly BottomBarSlot[]
  /** The top bar's links, in bar order, before the Browse and Contribute menus. */
  topBar: readonly TopBarLink[]
}

/**
 * The pages a bottom bar's own tabs link to, Home included. A route at or
 * under one of them lights that tab, and the Browse sheet's Discover group
 * leaves them out.
 */
export function bottomBarHrefs(bottomBar: readonly BottomBarSlot[]): ReadonlySet<string> {
  const hrefs = new Set([bottomBarHome.href])
  for (const slot of bottomBar) {
    if (slot.kind === 'link') hrefs.add(slot.destination.href)
  }
  return hrefs
}

/**
 * What one of the bottom bar's three slots shows for an id, or undefined for
 * an id a slot cannot hold. The one test of what may sit in a slot: a list
 * holding an id this refuses is not shown at all, so anything that offers
 * choices for the bottom bar must offer only ids this accepts.
 */
export function bottomBarSlot(id: string): BottomBarSlot | undefined {
  if (id === BROWSE_SHORTCUT_ID) return { kind: 'browse', id: BROWSE_SHORTCUT_ID }
  // Home already leads the bar; a second Home tab would be the same tab twice.
  if (id === HOME_SHORTCUT_ID) return undefined
  const destination = shortcutDestination(id)
  return destination && { kind: 'link', id, destination }
}

/**
 * The top bar link an id names, or undefined for an id the top bar cannot
 * hold (Browse is a sheet, not a page). The one test of what may sit on the
 * top bar, with the same consequence as `bottomBarSlot` for a list that
 * breaks it.
 */
export function topBarLink(id: string): TopBarLink | undefined {
  const destination = shortcutDestination(id)
  return destination && { id, destination }
}

/**
 * A stored list as ids, or undefined when it is not a list of distinct
 * strings. What reaches here came over the network, so its shape is checked
 * rather than trusted.
 */
function distinctIds(list: unknown): string[] | undefined {
  if (!Array.isArray(list)) return undefined
  if (!list.every((id): id is string => typeof id === 'string')) return undefined
  return new Set(list).size === list.length ? list : undefined
}

/** The slots a stored bottom list names, or undefined when it cannot fill the bar as stored. */
function bottomBarFromStored(list: unknown): BottomBarSlot[] | undefined {
  const ids = distinctIds(list)
  if (!ids || ids.length !== BOTTOM_BAR_SLOT_COUNT) return undefined
  const slots = ids.map(bottomBarSlot)
  return slots.every(slot => slot !== undefined) ? slots : undefined
}

/** The links a stored top list names (an empty list is a choice of no links), or undefined when it cannot be shown as stored. */
function topBarFromStored(list: unknown): TopBarLink[] | undefined {
  const ids = distinctIds(list)
  if (!ids || ids.length > TOP_BAR_MAX_LINKS) return undefined
  const links = ids.map(topBarLink)
  return links.every(link => link !== undefined) ? links : undefined
}

function bottomBarOf(ids: readonly string[]): BottomBarSlot[] {
  const slots = bottomBarFromStored(ids)
  if (!slots) throw new Error(`navShortcuts: bad default bottom bar "${ids.join(', ')}"`)
  return slots
}

function topBarOf(ids: readonly ShortcutPageId[]): TopBarLink[] {
  const links = topBarFromStored(ids)
  if (!links) throw new Error(`navShortcuts: bad default top bar "${ids.join(', ')}"`)
  return links
}

// The top bar every viewer starts with. Shows is the site's own ground; Graph
// and Atlas are the two discovery surfaces no menu table carries.
const DEFAULT_TOP_BAR = topBarOf(['home', 'shows', 'radio', 'artists', 'graph', 'atlas'])

/**
 * Whether a resolved top bar shows the default links in the default order.
 * True for every viewer whose account stores no top bar list this build can
 * show, and for a stored list that names those same links in that order: the
 * answer is about what the bar shows, not about where the list came from, so
 * saving a bar unchanged does not change how it behaves.
 */
export function isDefaultTopBar(topBar: NavShortcuts['topBar']): boolean {
  return (
    topBar.length === DEFAULT_TOP_BAR.length &&
    topBar.every((link, index) => link.id === DEFAULT_TOP_BAR[index].id)
  )
}

// The bars a viewer sees until they choose their own. A signed-in viewer's
// Library takes the tab Radio holds for a visitor, who has no library.
//
// A signed-out viewer has no stored list, so these defaults are the only bars
// one ever sees: the signed-out pair must hold nothing that needs an account.
// A page that does reaches a bar only through a signed-in account's own list.
const DEFAULT_NAV_SHORTCUTS: Readonly<Record<NavViewer, NavShortcuts>> = {
  'signed-out': {
    bottomBar: bottomBarOf(['shows', 'radio', BROWSE_SHORTCUT_ID]),
    topBar: DEFAULT_TOP_BAR,
  },
  'signed-in': {
    bottomBar: bottomBarOf(['shows', 'library', BROWSE_SHORTCUT_ID]),
    topBar: DEFAULT_TOP_BAR,
  },
}

/** One of the two lists an account stores: the phone's bottom bar tabs, or the desktop top bar's links. */
export type NavShortcutsBar = 'bottom_bar' | 'top_bar'

const BAR_EDITOR_ANCHOR: Readonly<Record<NavShortcutsBar, string>> = {
  bottom_bar: 'bottom-bar',
  top_bar: 'top-bar',
}

/**
 * The fragment of the Appearance settings page that holds a bar's editor. The
 * editor's card carries it as its id.
 */
export function barEditorAnchor(bar: NavShortcutsBar): string {
  return BAR_EDITOR_ANCHOR[bar]
}

/** Where a person changes a bar: its editor on the Appearance settings page. */
export function barEditorHref(bar: NavShortcutsBar): string {
  return `/settings/appearance#${BAR_EDITOR_ANCHOR[bar]}`
}

/**
 * The stored document when this build reads it, or undefined when there is
 * none to read: nothing is stored, or what is stored is of another version.
 */
function readableDocument(
  stored: NavShortcutsDocument | null | undefined
): NavShortcutsDocument | undefined {
  if (stored == null || typeof stored !== 'object') return undefined
  return stored.version === NAV_SHORTCUTS_VERSION ? stored : undefined
}

/**
 * The list an account stores for one bar, or undefined when it stores none.
 * A document of another version stores nothing this build reads, and a list
 * that is not distinct ids is no list: the server would refuse it back.
 */
export function storedBarIds(
  stored: NavShortcutsDocument | null | undefined,
  bar: NavShortcutsBar
): readonly string[] | undefined {
  const document = readableDocument(stored)
  return document && distinctIds(document[bar])
}

/**
 * Whether a change may be built on what the account stores. Not before the
 * stored document has been read (`undefined`), and not on a document of
 * another version: a write replaces the whole document, in this build's
 * version, and would drop whatever the build that wrote it stored there.
 */
export function canEditNavShortcuts(stored: NavShortcutsDocument | null | undefined): boolean {
  if (stored === undefined) return false
  if (stored === null || typeof stored !== 'object') return true
  return readableDocument(stored) !== undefined
}

/**
 * The document to store once one bar's list is `ids`, or null when that
 * leaves the account no list at all: the stored document is then deleted.
 * `ids` of null takes the bar back to its default by dropping its list, not
 * by storing a copy of the default, so a later change of the defaults still
 * reaches the person.
 *
 * The other bar's list is carried over exactly as stored, whether or not this
 * build can show it: a write replaces the whole document, and a page this
 * build does not know may be one a newer build stored.
 */
export function navShortcutsWithBar(
  stored: NavShortcutsDocument | null | undefined,
  bar: NavShortcutsBar,
  ids: readonly string[] | null
): NavShortcutsDocument | null {
  const other: NavShortcutsBar = bar === 'bottom_bar' ? 'top_bar' : 'bottom_bar'
  const otherIds = storedBarIds(stored, other)
  if (!ids && !otherIds) return null
  return {
    version: NAV_SHORTCUTS_VERSION,
    ...(ids && { [bar]: [...ids] }),
    ...(otherIds && { [other]: [...otherIds] }),
  }
}

/**
 * The bars for a viewer and the document their account stores, if any.
 *
 * Only a signed-in viewer has shortcuts of their own. Each bar is resolved by
 * itself: an absent list is that bar's default, and so is a list this build
 * cannot show exactly as stored (an id it does not know, a repeat, the wrong
 * count, Home in a bottom slot, Browse on the top bar). A bar is never shown
 * part-filled or with a dead tab. A document of another version is not read
 * at all.
 *
 * Returns the same object for the same default, so a caller may compare by
 * identity.
 */
export function resolveNavShortcuts(
  viewer: NavViewer,
  stored: NavShortcutsDocument | null | undefined
): NavShortcuts {
  const defaults = DEFAULT_NAV_SHORTCUTS[viewer]
  const document = viewer === 'signed-in' ? readableDocument(stored) : undefined
  if (!document) return defaults

  const bottomBar = bottomBarFromStored(document.bottom_bar)
  const topBar = topBarFromStored(document.top_bar)
  if (!bottomBar && !topBar) return defaults
  return {
    bottomBar: bottomBar ?? defaults.bottomBar,
    topBar: topBar ?? defaults.topBar,
  }
}
