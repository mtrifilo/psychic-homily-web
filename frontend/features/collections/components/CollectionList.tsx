'use client'

import { useState, useMemo } from 'react'
import { Plus, Search, Library, Star, Clock, TrendingUp, User, X } from 'lucide-react'
import { useCollections, useMyCollections } from '../hooks'
import { CollectionCard } from './CollectionCard'
import { useCreateCollectionDrawer } from './CreateCollectionDrawer'
import { LoadingSpinner } from '@/components/shared'
import { ListPagination } from '@/components/shared/ListPagination'
import { LIST_PAGE_SIZE } from '@/components/shared/paginationChrome'
import { ScrollingTabsList } from '@/components/shared/ScrollingTabsList'
import { badgeVariants } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Tabs, TabsContent, TabsTrigger } from '@/components/ui/tabs'
import { useAuthContext } from '@/lib/context/AuthContext'
import { useSearchParams } from 'next/navigation'
import { useDismissTimer } from '@/lib/hooks/common'
import { useLastPageRedirect, useListPage } from '@/lib/hooks/common/useListPage'
import {
  COLLECTION_ENTITY_TYPES,
  getEntityTypeLabel,
  type Collection,
  type CollectionEntityType,
} from '../types'
import { cn } from '@/lib/utils'

// PSY-586: tab values are URL-routable via `?tab=<value>`. Unknown values
// fall back to `all` silently (no redirect). The `yours` tab is auth-gated;
// `?tab=yours` from a logged-out user also coerces to `all` since the tab
// isn't rendered (Radix would otherwise highlight nothing).
const BROWSE_TABS = ['all', 'popular', 'recent', 'featured', 'yours'] as const
type BrowseTab = (typeof BROWSE_TABS)[number]

function isBrowseTab(value: string | null): value is BrowseTab {
  return value !== null && (BROWSE_TABS as readonly string[]).includes(value)
}

// How long typing settles before the search is written to the URL.
const SEARCH_DEBOUNCE_MS = 300

function isEntityType(value: string | null): value is CollectionEntityType {
  return value !== null && (COLLECTION_ENTITY_TYPES as readonly string[]).includes(value)
}

function resolveActiveTab(
  rawTab: string | null,
  isAuthenticated: boolean
): BrowseTab {
  if (!isBrowseTab(rawTab)) return 'all'
  if (rawTab === 'yours' && !isAuthenticated) return 'all'
  return rawTab
}

export function CollectionList() {
  const { isAuthenticated } = useAuthContext()
  const searchParams = useSearchParams()
  const { openCreateDrawer } = useCreateCollectionDrawer()

  const activeTab = resolveActiveTab(searchParams.get('tab'), isAuthenticated)

  const { page, offset, pageHref } = useListPage('/collections')

  // Every filter lives in the URL, so a page link carries the list it pages
  // through. Changing one starts that list over, so it drops `page`; every
  // param this function is not asked about survives. The history API and the
  // address bar, not the router and the rendered params: the write is done when
  // this returns, so quick changes add up and none lands late over another.
  const changeFilters = (
    method: 'pushState' | 'replaceState',
    changes: Record<string, string | null>
  ) => {
    const params = new URLSearchParams(window.location.search)
    params.delete('page')
    for (const [name, value] of Object.entries(changes)) {
      if (value) params.set(name, value)
      else params.delete(name)
    }
    const qs = params.toString()
    const search = qs ? `?${qs}` : ''
    // A tab reports one click twice, on press and on focus: one history entry.
    if (search === window.location.search) return
    window.history[method](null, '', `/collections${search}`)
  }

  const handleTabChange = (next: string) => {
    if (!isBrowseTab(next)) return
    // PSY-586: push (not replace) so back/forward restores the previous
    // tab. Omit `tab=all` from the URL since it's the default.
    changeFilters('pushState', { tab: next === 'all' ? null : next })
  }

  const searchTerm = (searchParams.get('search') ?? '').trim()
  const [searchInput, setSearchInput] = useState(searchTerm)
  // The box follows a search that came from elsewhere (Back, a link), not the
  // one it wrote itself: the visitor may have typed on by the time that lands.
  const [prevSearchTerm, setPrevSearchTerm] = useState(searchTerm)
  const [writtenSearch, setWrittenSearch] = useState(searchTerm)
  if (searchTerm !== prevSearchTerm) {
    setPrevSearchTerm(searchTerm)
    if (searchTerm !== writtenSearch) {
      setWrittenSearch(searchTerm)
      setSearchInput(searchTerm)
    }
  }
  const writeSearch = () => {
    // Back moves the address before this page is hidden, and hiding it can blur
    // the box: the address is another page's by then.
    if (window.location.pathname !== '/collections') return
    const term = searchInput.trim()
    const current = new URLSearchParams(window.location.search).get('search') ?? ''
    if (term === current.trim()) return
    setWrittenSearch(term)
    // Replace: a history entry for every pause in typing helps nobody.
    changeFilters('replaceState', { search: term })
  }
  const { schedule: scheduleSearch, cancel: cancelSearch } = useDismissTimer(
    writeSearch,
    SEARCH_DEBOUNCE_MS
  )

  const typeParam = searchParams.get('type')
  const entityTypeFilter = isEntityType(typeParam) ? typeParam : 'all'
  const setEntityTypeFilter = (type: CollectionEntityType | 'all') =>
    changeFilters('pushState', { type: type === 'all' ? null : type })

  // Determine whether to filter featured on the backend
  const isFeaturedTab = activeTab === 'featured'

  // PSY-354: URL-driven tag filter. The chip on collection cards links to
  // `/collections?tag=<slug>`; reading from the URL keeps the filter
  // shareable + back-button-restorable. Single-tag for the MVP.
  const tagFilter = searchParams.get('tag') ?? ''

  // Clear the active tag pill: rewrite the URL without `tag=`. Replace, so
  // the back button doesn't bounce back into the
  // filtered view (the filter clear is part of the same navigation
  // intent, not a separate history entry).
  const handleClearTag = () => {
    changeFilters('replaceState', { tag: null })
  }

  // Fetch public collections (with search + featured + entity-type filters)
  const isYoursTab = activeTab === 'yours'
  const publicList = useCollections({
    search: searchTerm || undefined,
    featured: isFeaturedTab || undefined,
    entityType: entityTypeFilter === 'all' ? undefined : entityTypeFilter,
    sort: activeTab === 'popular' || activeTab === 'recent' ? activeTab : undefined,
    tag: tagFilter || undefined,
    limit: LIST_PAGE_SIZE,
    offset,
  }, { enabled: !isYoursTab })
  const {
    data: publicData,
    isLoading: publicLoading,
    error: publicError,
    refetch: publicRefetch,
    isFetching: publicFetching,
    isPlaceholderData: publicIsPlaceholder,
  } = publicList

  // `?page=` pages the public tabs; the Yours tab does not read it.
  const total = isYoursTab ? 0 : (publicData?.total ?? 0)
  const pastTheEnd = useLastPageRedirect(page, isYoursTab ? null : publicList, pageHref)

  // Fetch the user's own collections. The hook self-gates on authentication,
  // so an anonymous visitor to this public page fires nothing (PSY-1779).
  //
  // The search term is forwarded ONLY on the Yours tab. `myList` keys on
  // `search`, so passing it from a public tab would mint a fresh cache entry
  // per debounced keystroke and fire a `/auth/collections?search=` the tab
  // never renders — and that request is the expensive one (PSY-355 expands the
  // match across title / description / item notes / tag names+aliases). Left
  // unsearched, the bare key stays warm from any tab, so switching to Yours is
  // still instant for one request per session.
  //
  // Trade-off: arriving on Yours WITH a search term active is a cache miss,
  // and `keepPreviousData` fills that round trip with the unsearched library
  // while the search box already reads the term. `isPlaceholderData` says
  // exactly "these rows answer a different query", so the list dims for the
  // duration via the house treatment (see `isUpdating` below).
  // PSY-580: on the Yours tab the term matches what the public-browse hook
  // receives, so both tabs filter identically. Empty / whitespace short-
  // circuits inside the hook.
  const {
    data: myData,
    isLoading: myLoading,
    error: myError,
    isFetching: myFetching,
    isPlaceholderData: myIsPlaceholder,
    refetch: myRefetch,
  } = useMyCollections({
    search: isYoursTab ? searchTerm || undefined : undefined,
  })

  // Determine which data to use based on active tab
  const isLoading = isYoursTab ? myLoading : publicLoading || pastTheEnd

  // Dim only while the rows on screen belong to a DIFFERENT query than the one
  // being awaited — `isPlaceholderData` says exactly that, where raw
  // `isFetching` would also dim a same-key background revalidation. Mirrors
  // ShowList / VenueList / ArtistList.
  const isUpdating = isYoursTab
    ? myFetching && myIsPlaceholder
    : publicFetching && publicIsPlaceholder
  const error = isYoursTab ? myError : publicError
  const rawCollections = isYoursTab
    ? myData?.collections
    : publicData?.collections

  // The server orders every public tab. The Yours tab applies an entity-type
  // filter client-side.
  const collections = useMemo(() => {
    const items = rawCollections ?? []
    return isYoursTab && entityTypeFilter !== 'all'
      ? items.filter(c => (c.entity_type_counts?.[entityTypeFilter] ?? 0) > 0)
      : items
  }, [rawCollections, isYoursTab, entityTypeFilter])

  // Available tabs (Yours only for authenticated users)
  const tabs: { value: BrowseTab; label: string; icon: React.ReactNode }[] = [
    { value: 'all', label: 'All', icon: <Library className="h-4 w-4" /> },
    { value: 'popular', label: 'Popular', icon: <TrendingUp className="h-4 w-4" /> },
    { value: 'recent', label: 'Recent', icon: <Clock className="h-4 w-4" /> },
    { value: 'featured', label: 'Featured', icon: <Star className="h-4 w-4" /> },
    ...(isAuthenticated
      ? [
          {
            value: 'yours' as BrowseTab,
            label: 'Yours',
            icon: <User className="h-4 w-4" />,
          },
        ]
      : []),
  ]

  return (
    <section className="w-full max-w-6xl">
      {/* Actions bar */}
      <div className="flex items-center justify-between gap-4 mb-6">
        {/* Search input */}
        <div className="relative flex-1 max-w-sm">
          <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
          <Input
            placeholder="Search collections..."
            value={searchInput}
            onChange={(e) => {
              setSearchInput(e.target.value)
              scheduleSearch()
            }}
            // Leaving the box ends the wait, so the search is in the URL
            // before whatever is clicked next navigates.
            onBlur={() => {
              cancelSearch()
              writeSearch()
            }}
            className="pl-9"
            aria-label="Search collections"
          />
        </div>

        {/* PSY-961: the Create drawer is now an app-level component
            (CreateCollectionDrawerProvider, mounted at the root) so it can be
            opened from entity pages too — this button just opens it. */}
        {isAuthenticated && (
          <Button size="sm" onClick={() => openCreateDrawer()}>
            <Plus className="h-4 w-4 mr-1.5" />
            Create Collection
          </Button>
        )}
      </div>

      {/* Tabs — PSY-895 D1 (implemented in PSY-905): mode tabs read as
          NAVIGATION, not pills. Underline-active style (DS TabTrigger
          pattern, matching PSY-898's detail-page anchor nav) replaces the
          boxed pill row so the tabs sit a clear hierarchy level above the
          entity-type refinement chips below.
          NOTE for the future cross-browse cohesion ticket: when this
          underline pattern propagates to other browse pages, extract these
          overrides into a `variant="underline"` on ui/tabs.tsx instead of
          copy-pasting this string — see PSY-895's flagged follow-ups. */}
      <Tabs
        value={activeTab}
        onValueChange={handleTabChange}
        className="w-full"
      >
        {/* Keyed on the session: signing in adds the Yours tab. */}
        <ScrollingTabsList
          key={isAuthenticated ? 'signed-in' : 'visitor'}
          activeTab={activeTab}
          className="mb-4 border-border/50"
          listClassName="text-muted-foreground sm:overflow-x-visible"
        >
          {/* border-0 drops the primitive's selected boundary box; border-b-2
              keeps the underline. */}
          {tabs.map((tab) => (
            <TabsTrigger
              key={tab.value}
              value={tab.value}
              className="h-10 flex-none gap-1.5 rounded-none border-0 border-b-2 border-transparent px-3 text-muted-foreground hover:text-foreground data-[state=active]:border-b-primary data-[state=active]:bg-transparent data-[state=active]:text-foreground data-[state=active]:shadow-none dark:data-[state=active]:border-b-primary dark:data-[state=active]:bg-transparent"
            >
              {tab.icon}
              {tab.label}
            </TabsTrigger>
          ))}
        </ScrollingTabsList>

        {/* Entity type filter chips */}
        <div className="mb-3 flex flex-wrap gap-1.5" role="group" aria-label="Filter by entity type">
          <TypeChip
            active={entityTypeFilter === 'all'}
            onClick={() => setEntityTypeFilter('all')}
            label="All types"
          />
          {COLLECTION_ENTITY_TYPES.map(type => (
            <TypeChip
              key={type}
              active={entityTypeFilter === type}
              onClick={() => setEntityTypeFilter(type)}
              label={`${getEntityTypeLabel(type)}s`}
            />
          ))}
        </div>

        {/* PSY-354: active tag-filter chip. Distinct from the entity-type
            chips above (those are toggleable filters; this is a "you are
            currently filtering" indicator with an X-to-clear). Empty when
            ?tag=<slug> isn't present in the URL. PSY-905: squared to match
            the entity-type chips (rounded-full is DS-banned). */}
        {tagFilter && (
          <div
            className="mb-6 flex flex-wrap items-center gap-2 text-sm"
            role="status"
            aria-live="polite"
            data-testid="collection-tag-filter-pill"
          >
            <span className="text-muted-foreground">Tagged with</span>
            <span
              className={cn(
                'inline-flex items-center gap-1.5 rounded-md border px-2.5 py-0.5',
                'border-primary/40 bg-primary/10 text-link'
              )}
            >
              <span className="font-medium">{tagFilter}</span>
              <button
                type="button"
                onClick={handleClearTag}
                aria-label={`Clear tag filter (${tagFilter})`}
                className="rounded-md p-0.5 hover:bg-primary/20 focus:outline-none focus:ring-2 focus:ring-ring"
                data-testid="collection-tag-filter-clear"
              >
                <X className="h-3 w-3" />
              </button>
            </span>
          </div>
        )}

        {/* All tab content areas render the same grid — content differs by data source */}
        {tabs.map((tab) => (
          <TabsContent key={tab.value} value={tab.value}>
            <div
              data-testid="collection-grid-wrapper"
              className={cn(
                'min-w-0',
                isUpdating
                  ? 'opacity-60 transition-opacity duration-75'
                  : 'transition-opacity duration-75'
              )}
            >
              <CollectionGrid
                collections={collections}
                isLoading={isLoading}
                error={error}
                onRetry={() => (isYoursTab ? myRefetch() : publicRefetch())}
                emptyState={
                  <EmptyState
                    tab={tab.value}
                    hasSearch={!!searchTerm}
                    isAuthenticated={isAuthenticated}
                    onCreateClick={() => openCreateDrawer()}
                  />
                }
              />
              <ListPagination
                page={page}
                total={total}
                pageHref={pageHref}
                ariaLabel="Collections pagination"
                previousLabel="Previous"
                nextLabel="Next"
              />
            </div>
          </TabsContent>
        ))}
      </Tabs>
    </section>
  )
}

// ──────────────────────────────────────────────
// Entity Type Filter Chip
// ──────────────────────────────────────────────

/**
 * PSY-895 D1 (implemented in PSY-905): entity-type chips use the DS Badge
 * shape — square-ish (`rounded-md`), not pills (`rounded-full` is banned by
 * the DS editorial direction). Active state is a subtle Secondary fill, NOT
 * the previous solid primary that out-shouted the mode tabs above; the chips
 * read as a refinement level below the tabs' navigation level.
 */
function TypeChip({
  active,
  onClick,
  label,
}: {
  active: boolean
  onClick: () => void
  label: string
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={cn(
        badgeVariants({ variant: active ? 'secondary' : 'outline' }),
        // py-1 restores the pre-redesign tap-target height (≥24px, WCAG
        // 2.5.8) — the Badge primitive's py-0.5 is sized for non-interactive
        // chips.
        'py-1',
        !active &&
          'border-border/60 text-muted-foreground hover:border-border hover:text-foreground'
      )}
    >
      {label}
    </button>
  )
}

// ──────────────────────────────────────────────
// Collection Grid
// ──────────────────────────────────────────────

function CollectionGrid({
  collections,
  isLoading,
  error,
  onRetry,
  emptyState,
}: {
  collections: Collection[]
  isLoading: boolean
  error: Error | null
  onRetry: () => void
  emptyState: React.ReactNode
}) {
  if (isLoading && collections.length === 0) {
    return (
      <div className="flex justify-center items-center py-12">
        <LoadingSpinner />
      </div>
    )
  }

  if (error) {
    return (
      <div className="text-center py-12 text-destructive">
        <p>Failed to load collections. Please try again later.</p>
        <Button variant="outline" className="mt-4" onClick={onRetry}>
          Retry
        </Button>
      </div>
    )
  }

  if (collections.length === 0) {
    return <>{emptyState}</>
  }

  return (
    <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
      {collections.map((collection) => (
        <CollectionCard key={collection.id} collection={collection} />
      ))}
    </div>
  )
}

// ──────────────────────────────────────────────
// Empty States
// ──────────────────────────────────────────────

function EmptyState({
  tab,
  hasSearch,
  isAuthenticated,
  onCreateClick,
}: {
  tab: BrowseTab
  hasSearch: boolean
  isAuthenticated: boolean
  onCreateClick: () => void
}) {
  if (hasSearch) {
    return (
      <div className="text-center py-12 text-muted-foreground">
        <Search className="h-12 w-12 mx-auto mb-3 text-muted-foreground/30" />
        <p className="text-lg mb-1">No collections found</p>
        <p className="text-sm">
          Try a different search term or browse all collections.
        </p>
      </div>
    )
  }

  if (tab === 'yours') {
    return (
      <div className="text-center py-12 text-muted-foreground">
        <Library className="h-12 w-12 mx-auto mb-3 text-muted-foreground/30" />
        <p className="text-lg mb-1">You haven&apos;t created any collections yet</p>
        <p className="text-sm mb-4">
          Collections are curated lists of shows, artists, releases, and more.
        </p>
        <Button size="sm" onClick={onCreateClick}>
          <Plus className="h-4 w-4 mr-1.5" />
          Create Collection
        </Button>
      </div>
    )
  }

  if (tab === 'featured') {
    return (
      <div className="text-center py-12 text-muted-foreground">
        <Star className="h-12 w-12 mx-auto mb-3 text-muted-foreground/30" />
        <p className="text-lg mb-1">No featured collections yet</p>
        <p className="text-sm">
          Featured collections are curated by the community and highlighted by moderators.
        </p>
      </div>
    )
  }

  return (
    <div className="text-center py-12 text-muted-foreground">
      <Library className="h-12 w-12 mx-auto mb-3 text-muted-foreground/30" />
      <p className="text-lg mb-1">No collections yet</p>
      {isAuthenticated ? (
        <>
          <p className="text-sm mb-4">Be the first to create one!</p>
          <Button size="sm" onClick={onCreateClick}>
            <Plus className="h-4 w-4 mr-1.5" />
            Create Collection
          </Button>
        </>
      ) : (
        <p className="text-sm">
          Sign in to create and curate your own collections.
        </p>
      )}
    </div>
  )
}
