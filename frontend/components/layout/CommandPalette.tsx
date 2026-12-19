'use client'

import { useCallback, useMemo, useRef, useState } from 'react'
import { useRouter, usePathname } from 'next/navigation'
import { Command as CommandPrimitive, defaultFilter } from 'cmdk'
import {
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
// PSY-1019: rows are icon-less in the editorial re-skin (Figma 539:5) — the
// group headings carry the wayfinding, so names sit flush-left.
// The Recent clock is the one deliberate exception: in the no-query state it
// distinguishes "something you searched before" from a live result. The X on
// the clear-recent action row (PSY-1071) marks it as an action, not a result.
import { Search, Clock, X, Loader2 } from 'lucide-react'
import { adminNavGroups, adminTabHref } from '@/components/layout/adminNav'
import type { AdminTab } from '@/components/layout/adminNav'
import { useAuthContext } from '@/lib/context/AuthContext'
import {
  useCommandPalette,
  recentSearchKey,
} from '@/lib/hooks/common/useCommandPalette'
import type { RecentSearch } from '@/lib/hooks/common/useCommandPalette'
import {
  useEntitySearch,
  ENTITY_SEARCH_UNAVAILABLE_MESSAGE,
} from '@/lib/hooks/common/useEntitySearch'
import type {
  EntitySearchResult,
  RadioSearchResult,
} from '@/lib/hooks/common/useEntitySearch'
import { GRAPH_HASH } from '@/lib/hooks/common/useUrlHash'
import { TagOfficialIndicator } from '@/features/tags/components/TagOfficialIndicator'
import { InlineErrorBanner } from '@/components/shared/InlineErrorBanner'

interface RouteItem {
  label: string
  href: string
  keywords: string[]
  requireAuth?: boolean
  requireAdmin?: boolean
  /**
   * Labels this route was saved under before a rename. A page's recent is
   * stored as its label, so one under a former label still resolves here.
   */
  formerLabels?: string[]
}

// Forked destination list — canonical entries live in nav/navData.ts; folding
// this table into composition from them (keywords keyed by href) is tracked
// follow-up work. Keep labels aligned with the canonical table meanwhile.
const routes: RouteItem[] = [
  {
    label: 'Shows',
    href: '/shows',
    keywords: ['shows', 'concerts', 'events', 'live', 'music', 'gigs'],
  },
  {
    label: 'Festivals',
    href: '/festivals',
    keywords: ['festivals', 'fests', 'lineup', 'multi-day', 'outdoor', 'music festival'],
  },
  {
    label: 'Artists',
    href: '/artists',
    keywords: ['artists', 'bands', 'musicians', 'performers', 'graph', 'explore', 'network', 'visualize', 'related', 'similar'],
  },
  {
    label: 'Venues',
    href: '/venues',
    keywords: ['venues', 'locations', 'places', 'bars', 'clubs', 'graph', 'explore', 'network', 'visualize', 'co-bill'],
  },
  {
    label: 'Releases',
    href: '/releases',
    keywords: ['releases', 'albums', 'records', 'eps', 'singles', 'discography', 'music'],
  },
  {
    label: 'Labels',
    href: '/labels',
    keywords: ['labels', 'record labels', 'imprints', 'roster', 'catalog'],
  },
  {
    label: 'Tags',
    href: '/tags',
    keywords: ['tags', 'genres', 'moods', 'styles', 'categories', 'tagging'],
  },
  {
    label: 'Scenes',
    href: '/scenes',
    keywords: ['scenes', 'cities', 'city', 'local', 'geographic', 'phoenix', 'music scene', 'graph', 'explore', 'network', 'visualize'],
  },
  {
    label: 'Atlas',
    href: '/atlas',
    keywords: ['atlas', 'globe', 'map', 'world', 'scenes', 'cities', 'geographic', 'discover', 'spin'],
  },
  {
    label: 'Collections',
    href: '/collections',
    keywords: ['collections', 'curated', 'lists', 'playlists', 'graph', 'explore', 'network', 'visualize'],
  },
  {
    // PSY-366: Phoenix scene graph deep-link. Phoenix is the only scene with
    // dense-enough data for the graph viz today (memory: ≤11 artists in every
    // other scene). Re-evaluate when a second city hits scene-scale density.
    label: 'Phoenix scene graph',
    href: `/scenes/phoenix-az${GRAPH_HASH}`,
    keywords: ['graph', 'explore', 'network', 'visualize', 'phoenix', 'scene', 'arizona', 'az'],
  },
  {
    label: 'Charts',
    href: '/charts',
    keywords: ['charts', 'trending', 'popular', 'top', 'hot', 'rankings', 'leaderboard'],
  },
  {
    label: 'Radio',
    href: '/radio',
    keywords: ['radio', 'stations', 'shows', 'playlists', 'kexp', 'broadcast', 'fm', 'stream'],
  },
  {
    label: 'Contribute',
    href: '/contribute',
    keywords: ['contribute', 'help', 'data quality', 'missing', 'opportunities', 'improve'],
  },
  {
    label: 'Leaderboard',
    href: '/community/leaderboard',
    keywords: ['leaderboard', 'top', 'contributors', 'rankings', 'community', 'competition'],
  },
  {
    label: 'Requests',
    href: '/requests',
    keywords: ['requests', 'request', 'wanted', 'missing', 'suggest', 'ask'],
  },
  {
    label: 'Blog',
    href: '/blog',
    keywords: ['blog', 'posts', 'articles', 'writing', 'news'],
  },
  {
    label: 'DJ Sets',
    href: '/dj-sets',
    keywords: ['dj', 'sets', 'mixes', 'electronic'],
  },
  {
    label: 'Submit a Show',
    href: '/shows/submit',
    keywords: ['submit', 'add', 'new show', 'submission', 'submit a show'],
  },
  {
    label: 'My Submissions',
    href: '/submissions',
    keywords: ['submissions', 'pending', 'edits', 'my submissions', 'my edits', 'my pending edits'],
    requireAuth: true,
  },
  {
    label: 'Library',
    href: '/library',
    formerLabels: ['My Library'],
    // Keeps the retired name as a keyword: someone who learned it still needs
    // to find the page by typing it.
    keywords: ['library', 'my library', 'saved', 'bookmarks', 'favorites', 'following', 'my stuff', 'personal', 'my shows', 'my collection', 'submissions', 'my submissions'],
    requireAuth: true,
  },
  {
    label: 'Notifications',
    href: '/notifications',
    keywords: ['notifications', 'inbox', 'bell', 'replies', 'mentions', 'unread'],
    requireAuth: true,
  },
  {
    label: 'Custom alerts',
    href: '/settings/notification-filters',
    formerLabels: ['Notification Filters'],
    // Keeps the retired vocabulary as keywords: someone who learned the old
    // name still needs to find the page by typing it.
    keywords: ['custom alerts', 'notification filters', 'notify', 'filters', 'alerts', 'subscribe', 'show alerts'],
    requireAuth: true,
  },
  {
    label: 'Appearance',
    href: '/settings/appearance',
    keywords: ['appearance', 'nav', 'navigation', 'navigation style', 'sidebar', 'side bar', 'top bar', 'layout', 'display'],
    requireAuth: true,
  },
  {
    label: 'Settings',
    href: '/profile',
    keywords: ['settings', 'profile', 'account', 'preferences', 'email'],
    requireAuth: true,
  },
  {
    // /users/me redirects to /users/<username> when one is set, and renders
    // the claim-username self view otherwise — so this static entry works for
    // every authed user without needing the username here (PSY-1045).
    label: 'Profile',
    href: '/users/me',
    formerLabels: ['My Profile'],
    keywords: ['my profile', 'profile', 'public profile', 'identity', 'me'],
    requireAuth: true,
  },
]

/**
 * Cmd-K search keywords per admin section, keyed by AdminTab so a new section
 * (added to VALID_TABS in adminNav.ts) is a compile error here until it gets
 * search terms — the palette can never silently ship a keyword-less admin entry.
 * 'admin' is prepended to every entry by the derivation below, so it's omitted here.
 */
const ADMIN_ROUTE_KEYWORDS: Record<AdminTab, string[]> = {
  dashboard: ['dashboard', 'overview', 'stats'],
  moderation: ['moderation', 'queue', 'review', 'pending', 'edits', 'reports', 'moderate', 'venue'],
  'pending-shows': ['pending', 'shows', 'approve', 'review', 'moderate'],
  'unverified-venues': ['unverified', 'venues', 'verify'],
  reports: ['reports', 'flags', 'flagged', 'issues'],
  'import-show': ['import', 'show', 'add', 'upload'],
  releases: ['releases', 'albums', 'manage'],
  labels: ['labels', 'record labels', 'manage'],
  festivals: ['festivals', 'manage'],
  collections: ['collections', 'manage', 'featured'],
  tags: ['tags', 'manage', 'genres'],
  'data-quality': ['data', 'quality', 'health', 'issues'],
  analytics: ['analytics', 'metrics', 'growth', 'engagement'],
  'artists-admin': ['artists', 'manage', 'merge', 'aliases'],
  radio: ['radio', 'stations', 'matching', 'kexp', 'wfmu', 'nts', 'manage'],
  discovery: ['discovery', 'triage', 'links', 'bandcamp', 'spotify', 'streaming', 'candidates'],
  'streaming-worklist': ['streaming', 'worklist', 'links', 'bandcamp', 'spotify', 'triage', 'discovery'],
  users: ['users', 'accounts', 'manage'],
  'audit-log': ['audit', 'log', 'history', 'actions'],
}

// PSY-934: derive the admin palette entries from the nav SSOT (adminNavGroups +
// adminTabHref in adminNav.ts) rather than maintaining a third hardcoded copy of
// the admin route list. The prior copy carried a dead `?tab=pending-venue-edits`
// link (not a valid section — pending edits live under Moderation) and was
// MISSING the Radio section. Deriving from the SSOT makes a stale/missing tab a
// compile error and keeps coverage in lockstep with the sidebar.
// adminNav.test.ts asserts the derived hrefs ⊆ VALID_TABS.
// Exported for the parity test (adminNav hrefs ⊆ VALID_TABS) in
// CommandPalette.test.tsx — not consumed elsewhere.
export const adminRoutes: RouteItem[] = adminNavGroups.flatMap(group =>
  group.items.map(item => ({
    label: `Admin: ${item.label}`,
    href: adminTabHref(item.tab),
    keywords: ['admin', ...ADMIN_ROUTE_KEYWORDS[item.tab]],
    requireAdmin: true,
  }))
)

const allRoutes = [...routes, ...adminRoutes]

/** The route a recent label names, under its current label or a former one. */
function routeForRecent(label: string): RouteItem | undefined {
  const wanted = label.toLowerCase()
  return allRoutes.find(
    r =>
      r.label.toLowerCase() === wanted ||
      r.formerLabels?.some(former => former.toLowerCase() === wanted)
  )
}

/**
 * The page a recent names. Only a recent without a path can name one: an
 * entity that shares a page's label (a band called Shows) is not that page.
 */
function pageOfRecent(recent: RecentSearch): RouteItem | undefined {
  return recent.href === undefined ? routeForRecent(recent.label) : undefined
}

/**
 * Labels of the Explore group's entries. Each names the page it is offered
 * on ("this artist"), not a destination, so it means nothing as a recent:
 * picking one saves nothing, and one saved by an earlier version of the
 * palette is neither shown nor kept.
 */
const EXPLORE_GRAPH_LABELS = {
  artist: 'Explore graph for this artist',
  collection: 'Explore graph for this collection',
  scene: 'Explore graph for this scene',
  venue: 'Explore graph for this venue',
  station: 'Explore graph for this station',
} as const

const exploreGraphLabels: ReadonlySet<string> = new Set(
  Object.values(EXPLORE_GRAPH_LABELS)
)

function isExploreEntryRecent(recent: RecentSearch): boolean {
  return recent.href === undefined && exploreGraphLabels.has(recent.label)
}

/**
 * Recents as the palette shows them: a page's recent under a former label
 * reads as its current label, and a page recent under both appears once, in
 * its most recent position. An Explore entry saved as a recent is left out.
 * Every other recent passes through unchanged.
 */
function recentsAsShown(recents: RecentSearch[]): RecentSearch[] {
  const shown = new Map<string, RecentSearch>()
  for (const recent of recents) {
    if (isExploreEntryRecent(recent)) continue
    const page = pageOfRecent(recent)
    const current = page ? { label: page.label } : recent
    const key = recentSearchKey(current)
    if (!shown.has(key)) shown.set(key, current)
  }
  return [...shown.values()]
}

/**
 * The groups a search can show, in display order (Figma 2478:1256), each with
 * its heading. Shows have no group: the palette offers them only through the
 * Shows page.
 */
const SEARCH_GROUPS = [
  { type: 'artist', heading: 'Artists' },
  { type: 'venue', heading: 'Venues' },
  { type: 'radio', heading: 'Radio' },
  { type: 'release', heading: 'Releases' },
  { type: 'label', heading: 'Labels' },
  { type: 'festival', heading: 'Festivals' },
  { type: 'tag', heading: 'Tags' },
] as const

type EntityGroupType = Exclude<(typeof SEARCH_GROUPS)[number]['type'], 'radio'>

type SearchGroup =
  | { type: 'radio'; heading: string; rows: RadioSearchResult[] }
  | { type: EntityGroupType; heading: string; rows: EntitySearchResult[] }

// What marks a row as a radio row to `scoreRow`: no other row's value starts
// with it.
const RADIO_ROW_VALUE_PREFIX = 'radio-'

const radioRowValue = (row: RadioSearchResult) =>
  `${RADIO_ROW_VALUE_PREFIX}${row.kind}-${row.id}-${row.name}`

/**
 * cmdk scores every row against what is typed, hides the rows that score 0 and
 * sorts each group's rows by score.
 *
 * The spaces around what is typed are left out, as they are from the search
 * request: cmdk matches a space only against a space, so one typed after the
 * last word a row can match would hide a row the search returned.
 *
 * Radio rows arrive ranked by the search endpoint, so every radio row that
 * still matches scores the same, and the group keeps the order it was given.
 */
const scoreRow: typeof defaultFilter = (value, search, keywords) => {
  const score = defaultFilter(value, search.trim(), keywords)
  return score > 0 && value.startsWith(RADIO_ROW_VALUE_PREFIX) ? 1 : score
}

// Group headings (Figma 2487:1257): sentence-case 12px bold labels in the
// foreground colour, so they do not share a colour with the row details.
// Applied per-group so tailwind-merge resolves it against CommandGroup's
// default heading styles on the same element (deterministic; padding comes
// from those defaults). The shared CommandGroup primitive stays untouched for
// CityFilters.
const groupHeadingClassName =
  '[&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:font-bold [&_[cmdk-group-heading]]:text-foreground'

// A rule above every group that has a visible group before it (the
// `after-visible-group` variant, app/globals.css). 8px of space on each side
// of the rule: above it, the previous group's bottom padding (CommandGroup's
// `p-1`) plus `mt-1`; below it, `pt-2` in place of `p-1`'s top padding. The
// rule carries the grouping, so it is `separator` (3:1 against the panel in
// both themes), not the fainter `border`.
const groupRuleClassName =
  'after-visible-group:mt-1 after-visible-group:border-t after-visible-group:border-separator after-visible-group:pt-2'

const groupClassName = `${groupHeadingClassName} ${groupRuleClassName}`

export function CommandPalette() {
  const router = useRouter()
  const pathname = usePathname()
  const { user, isAuthenticated } = useAuthContext()
  const {
    open,
    setOpen,
    getRecentSearches,
    addRecentSearch,
    clearRecentSearches,
  } = useCommandPalette()

  const [recentSearches, setRecentSearches] = useState<RecentSearch[]>([])
  const [search, setSearch] = useState('')
  const inputRef = useRef<HTMLInputElement>(null)

  // Entity search — only active when palette is open and query is 2+ chars.
  // PSY-372: `totalResults` from the hook now includes shows (which the
  // collection Add Items panel surfaces). The palette intentionally does not
  // render shows, so we derive a palette-local `hasEntityResults` from the
  // visible groups below instead of using the hook's total directly.
  // `searchError` is true only when every backing endpoint failed in the
  // latest fetch — distinct from "no results" so we can swap copy.
  const {
    data: entityResults,
    radio: radioResults,
    isSearching,
    searchError,
  } = useEntitySearch({
    query: search,
    enabled: open,
    includeRadio: true,
  })

  // Re-seed recent searches and clear the query each time the palette opens.
  // React 19.2: adjust state during render on the open false→true transition
  // via the canonical previous-value-guard idiom instead of a cascading
  // effect. `getRecentSearches` is a stable useCallback, so guarding on `open`
  // alone preserves the prior effect's semantics.
  const [prevOpen, setPrevOpen] = useState(open)
  if (open !== prevOpen) {
    setPrevOpen(open)
    if (open) {
      setRecentSearches(recentsAsShown(getRecentSearches()))
      setSearch('')
    }
  }

  const availableRoutes = useMemo(() => {
    return routes.filter(route => {
      if (route.requireAuth) return isAuthenticated
      return true
    })
  }, [isAuthenticated])

  // PSY-366: context-aware "Explore graph" entries based on current page.
  // When the palette opens on an entity page that has a graph view, surface
  // a deep-link to that entity's graph at the top of the list. Uses #graph
  // anchor so deep-links work without new routes — the destination page is
  // expected to have an `id="graph"` wrapper.
  const contextualRoutes = useMemo<RouteItem[]>(() => {
    if (!pathname) return []
    const items: RouteItem[] = []
    const artistMatch = pathname.match(/^\/artists\/([^/]+)/)
    if (artistMatch && artistMatch[1] !== '') {
      items.push({
        label: EXPLORE_GRAPH_LABELS.artist,
        href: `/artists/${artistMatch[1]}${GRAPH_HASH}`,
        keywords: ['graph', 'explore', 'network', 'visualize', 'related', 'similar'],
      })
    }
    const collectionMatch = pathname.match(/^\/collections\/([^/]+)/)
    if (collectionMatch && collectionMatch[1] !== '') {
      items.push({
        label: EXPLORE_GRAPH_LABELS.collection,
        href: `/collections/${collectionMatch[1]}${GRAPH_HASH}`,
        keywords: ['graph', 'explore', 'network', 'visualize'],
      })
    }
    const sceneMatch = pathname.match(/^\/scenes\/([^/]+)/)
    if (sceneMatch && sceneMatch[1] !== '') {
      items.push({
        label: EXPLORE_GRAPH_LABELS.scene,
        href: `/scenes/${sceneMatch[1]}${GRAPH_HASH}`,
        keywords: ['graph', 'explore', 'network', 'visualize'],
      })
    }
    const venueMatch = pathname.match(/^\/venues\/([^/]+)/)
    if (venueMatch && venueMatch[1] !== '') {
      items.push({
        label: EXPLORE_GRAPH_LABELS.venue,
        href: `/venues/${venueMatch[1]}${GRAPH_HASH}`,
        keywords: ['graph', 'explore', 'network', 'visualize', 'co-bill'],
      })
    }
    // PSY-1299: station pages are /radio/{slug} (flagship) or
    // /radio/{slug}/channel/{sub} (network sub-channel); one extra segment
    // without /channel/ is a SHOW page, and /radio/playlists +
    // /radio/new-releases are hub pages — none of those carry a graph.
    const stationMatch = pathname.match(/^(\/radio\/([^/]+)(?:\/channel\/[^/]+)?)$/)
    if (
      stationMatch &&
      !['playlists', 'new-releases'].includes(stationMatch[2])
    ) {
      items.push({
        label: EXPLORE_GRAPH_LABELS.station,
        href: `${stationMatch[1]}${GRAPH_HASH}`,
        keywords: ['graph', 'explore', 'network', 'visualize', 'airplay', 'radio'],
      })
    }
    return items
  }, [pathname])

  const availableAdminRoutes = useMemo(() => {
    if (!user?.is_admin) return []
    return adminRoutes
  }, [user?.is_admin])

  // Every save also drops the Explore entries an earlier version stored, so
  // none takes a place among the recents.
  const saveRecent = useCallback(
    (recent: RecentSearch, isSameEntry: (stored: RecentSearch) => boolean) =>
      addRecentSearch(
        recent,
        stored => isExploreEntryRecent(stored) || isSameEntry(stored)
      ),
    [addRecentSearch]
  )

  const openPage = useCallback(
    (href: string, label: string) => {
      saveRecent({ label }, stored => pageOfRecent(stored)?.href === href)
      setOpen(false)
      router.push(href)
    },
    [router, setOpen, saveRecent]
  )

  const openContextualRoute = useCallback(
    (href: string) => {
      setOpen(false)
      router.push(href)
    },
    [router, setOpen]
  )

  const openEntity = useCallback(
    (name: string, href: string) => {
      const label = name.trim()
      // A recent of the same name with no path, naming no page, is this
      // entity as it was saved before paths were stored.
      saveRecent(
        { label, href },
        stored =>
          stored.href === undefined &&
          stored.label === label &&
          !pageOfRecent(stored)
      )
      setOpen(false)
      router.push(href)
    },
    [router, setOpen, saveRecent]
  )

  const handleEntitySelect = useCallback(
    (result: EntitySearchResult) => openEntity(result.name, result.href),
    [openEntity]
  )

  const handleRecentSelect = useCallback(
    (recent: RecentSearch) => {
      if (recent.href !== undefined) {
        openEntity(recent.label, recent.href)
        return
      }
      const page = pageOfRecent(recent)
      if (page) {
        openPage(page.href, page.label)
        return
      }
      // A name with no path and no page is an entity saved before paths were
      // stored: the name is all there is to go on, so search for it.
      setSearch(recent.label)
      inputRef.current?.focus()
    },
    [openEntity, openPage]
  )

  const handleClearRecent = useCallback(() => {
    clearRecentSearches()
    setRecentSearches([])
  }, [clearRecentSearches])

  const showRecent = !search && recentSearches.length > 0
  const showEntityResults = search.trim().length >= 2

  // The groups that have rows, in display order.
  const searchGroups = useMemo(() => {
    const groups: SearchGroup[] = []
    for (const { type, heading } of SEARCH_GROUPS) {
      if (type === 'radio') {
        if (radioResults.length > 0) {
          groups.push({ type, heading, rows: radioResults })
        }
        continue
      }
      const rows = entityResults[`${type}s`]
      if (rows.length > 0) groups.push({ type, heading, rows })
    }
    return groups
  }, [entityResults, radioResults])

  // Derived from the visible groups so excluded entity types (shows) don't
  // flip the empty-state copy when they're the only thing that matched.
  const hasEntityResults = searchGroups.length > 0

  return (
    <CommandDialog open={open} onOpenChange={setOpen} filter={scoreRow}>
      <div className="flex items-center border-b border-border/50 px-3">
        <Search className="mr-2 h-4 w-4 shrink-0 opacity-50" />
        <CommandPrimitive.Input
          ref={inputRef}
          placeholder="Search entities or go to page..."
          className="flex h-11 w-full bg-transparent py-3 text-[15px] outline-none placeholder:text-muted-foreground"
          value={search}
          onValueChange={setSearch}
        />
        {isSearching && (
          <Loader2 className="ml-2 h-3.5 w-3.5 animate-spin text-muted-foreground" />
        )}
        {search && !isSearching && (
          <button
            onClick={() => setSearch('')}
            className="ml-2 rounded-sm p-1 text-muted-foreground hover:text-foreground"
            aria-label="Clear search"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        )}
      </div>

      <CommandList className="max-h-[400px] p-2">
        <CommandEmpty>
          {showEntityResults && !hasEntityResults && !isSearching && !searchError
            ? 'No matching entities or pages.'
            : 'No matching pages.'}
        </CommandEmpty>

        {/* Total search outage — every backing endpoint rejected. Show
            before any other groups so users see why their results
            collapsed instead of retyping against a dead backend. */}
        {showEntityResults && searchError && (
          <InlineErrorBanner
            className="mx-2 my-2"
            testId="entity-search-error-banner"
          >
            {ENTITY_SEARCH_UNAVAILABLE_MESSAGE}
          </InlineErrorBanner>
        )}

        {showRecent && (
          <CommandGroup className={groupClassName} heading="Recent">
            {recentSearches.map(recent => {
              const page = pageOfRecent(recent)
              const key = recentSearchKey(recent)
              return (
                <CommandItem
                  key={key}
                  value={`recent-${key}`}
                  onSelect={() => handleRecentSelect(recent)}
                  className="gap-3 rounded-sm px-2 py-2.5 text-[15px]"
                  keywords={[recent.label]}
                >
                  <Clock className="h-4 w-4 text-muted-foreground" />
                  <span>{recent.label}</span>
                  {page && (
                    <span className="ml-auto font-data text-xs text-muted-foreground">
                      {page.href}
                    </span>
                  )}
                </CommandItem>
              )
            })}
            {/* PSY-1071: Clear lives as a row, not in the group heading —
                cmdk renders headings aria-hidden, so a button there is
                invisible to AT (WCAG 4.1.2). As a CommandItem it rides the
                existing arrow-key model and is announced as an option.
                Muted styling marks it as an action, not a destination. */}
            <CommandItem
              value="clear-recent"
              onSelect={handleClearRecent}
              className="gap-3 rounded-sm px-2 py-2.5 text-[13px] text-muted-foreground"
            >
              <X className="h-4 w-4" />
              <span>Clear recent searches</span>
            </CommandItem>
          </CommandGroup>
        )}

        {/* Search results, shown once two characters are typed: the name
            flush left, what tells the row apart at the right (Figma 539:5).
            The row opens its page. */}
        {showEntityResults && searchGroups.map(group => (
          <CommandGroup
            key={group.type}
            className={groupClassName}
            heading={group.heading}
          >
            {group.type === 'radio'
              ? group.rows.map(row => (
                  <CommandItem
                    key={`${row.kind}-${row.id}`}
                    value={radioRowValue(row)}
                    onSelect={() => openEntity(row.name, row.href)}
                    className="gap-3 rounded-sm px-2 py-2.5 text-[15px]"
                    // The host is a keyword so that cmdk keeps a show found
                    // by its host's name alone.
                    keywords={row.hostName ? [row.name, row.hostName] : [row.name]}
                  >
                    {/* One run, cut at its end: on a narrow screen the host
                        goes before the show's name does (Figma 2478:1256).
                        The space is real text, so the name and the host are
                        two words to a screen reader as well. */}
                    <span className="min-w-0 truncate">
                      {row.name}
                      {row.hostName && (
                        <>
                          {' '}
                          <span className="ml-1 text-[13px] text-muted-foreground">
                            w/ {row.hostName}
                          </span>
                        </>
                      )}
                    </span>
                    <span className="ml-auto shrink-0 text-[13px] text-muted-foreground">
                      {row.subtitle}
                    </span>
                  </CommandItem>
                ))
              : group.rows.map(result => (
                  <CommandItem
                    key={`entity-${group.type}-${result.id}`}
                    value={`entity-${group.type}-${result.id}-${result.name}`}
                    onSelect={() => handleEntitySelect(result)}
                    className="gap-3 rounded-sm px-2 py-2.5 text-[15px]"
                    keywords={[result.name]}
                  >
                    <span className="inline-flex min-w-0 items-center gap-1.5">
                      <span className="truncate">{result.name}</span>
                      {result.entityType === 'tag' && result.isOfficial && (
                        <TagOfficialIndicator size="sm" tagName={result.name} />
                      )}
                    </span>
                    {result.subtitle && (
                      <span className="ml-auto shrink-0 text-[13px] text-muted-foreground">
                        {result.subtitle}
                      </span>
                    )}
                  </CommandItem>
                ))}
          </CommandGroup>
        ))}

        {/* PSY-366: context-aware graph entry points. Only rendered when the
            palette opens on an entity page that has a graph view. */}
        {contextualRoutes.length > 0 && (
          <CommandGroup className={groupClassName} heading="Explore">
            {contextualRoutes.map(route => (
              <CommandItem
                key={route.href}
                value={route.label}
                onSelect={() => openContextualRoute(route.href)}
                keywords={route.keywords}
                className="gap-3 rounded-sm px-2 py-2.5 text-[15px]"
              >
                <span>{route.label}</span>
                <span className="ml-auto font-data text-xs text-muted-foreground">
                  {route.href}
                </span>
              </CommandItem>
            ))}
          </CommandGroup>
        )}

        <CommandGroup className={groupClassName} heading="Pages">
          {availableRoutes.map(route => (
            <CommandItem
              key={route.href}
              value={route.label}
              onSelect={() => openPage(route.href, route.label)}
              keywords={route.keywords}
              className="gap-3 rounded-sm px-2 py-2.5 text-[15px]"
            >
              <span>{route.label}</span>
              <span className="ml-auto font-data text-xs text-muted-foreground">
                {route.href}
              </span>
            </CommandItem>
          ))}
        </CommandGroup>

        {availableAdminRoutes.length > 0 && (
          <CommandGroup className={groupClassName} heading="Admin">
            {availableAdminRoutes.map(route => (
              <CommandItem
                key={route.href}
                value={route.label}
                onSelect={() => openPage(route.href, route.label)}
                keywords={route.keywords}
                className="gap-3 rounded-sm px-2 py-2.5 text-[15px]"
              >
                <span>{route.label}</span>
                <span className="ml-auto font-data text-xs text-muted-foreground">
                  /admin
                </span>
              </CommandItem>
            ))}
          </CommandGroup>
        )}
      </CommandList>

      {/* Keyboard hints as plain text; the <kbd> elements render in the code face
          through preflight's default, with no boxed-kbd chrome (Figma 539:5). */}
      <div className="flex items-center gap-4 border-t border-border/50 px-4 py-2.5 font-data text-xs text-muted-foreground">
        <span className="flex items-center gap-1.5">
          <kbd>&uarr;&darr;</kbd>
          navigate
        </span>
        <span className="flex items-center gap-1.5">
          <kbd>&crarr;</kbd>
          select
        </span>
        <span className="flex items-center gap-1.5">
          <kbd>esc</kbd>
          close
        </span>
      </div>
    </CommandDialog>
  )
}
