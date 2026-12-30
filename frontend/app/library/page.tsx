'use client'

import { Suspense, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import Link from 'next/link'
import { useRouter, useSearchParams } from 'next/navigation'
import { redirect } from 'next/navigation'
import { Loader2 } from 'lucide-react'
import { useIsMutating } from '@tanstack/react-query'
import { useAuthContext } from '@/lib/context/AuthContext'
import { useAuthRouteGuard } from '@/lib/hooks/common/useAuthRouteGuard'
import {
  SAVED_SHOWS_COLLAPSED_COUNT,
  SAVED_SHOWS_PAGE_SIZE,
  useInfiniteSavedShows,
  useUnsaveShow,
} from '@/features/shows'
import type { SavedShowResponse } from '@/features/shows'
import {
  useSavedReleases,
  type SavedReleaseResponse,
} from '@/features/releases'
import { getSavedReleasePageBounds } from '@/features/releases/savedReleasePagination'
import {
  useLibraryFollowing,
  useLibraryFollowingCounts,
  useUnfollow,
} from '@/lib/hooks/common/useFollow'
import type { FollowingEntity } from '@/lib/types/follow'
import { formatRelativeTime } from '@/lib/formatRelativeTime'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsTrigger } from '@/components/ui/tabs'
import { BracketLink, ReleaseSaveButton } from '@/components/shared'
import { focusListRow } from '@/components/shared/focusListRow'
import { ScrollingTabsList } from '@/components/shared/ScrollingTabsList'
import { FollowAlertsMenu } from '@/components/shared/FollowAlertsMenu'
import { LibraryAlertsBar } from '@/components/shared/LibraryAlertsBar'
import {
  followAlertHasScopeAxis,
  type HomeMetroState,
} from '@/components/shared/followAlertChoices'
import { useHomeMetroState } from '@/features/auth/hooks/useAlertPreferences'
import { useCalendarFeedStatus } from '@/features/auth/hooks/useCalendarFeed'
// Concrete module path, not the collections barrel.
import { SavedShowsCalendarLink } from '@/features/collections/components/saved-shows-calendar/SavedShowsCalendarLink'
import {
  LibraryTasteSidebar,
  LibraryViewToggle,
  LibraryWallGrid,
  useLibraryView,
  type LibraryView,
} from '@/features/library'
import { SavedShowRow } from '@/features/shows/components/SavedShowRow'
import { unsaveShowMutationKey } from '@/features/shows/hooks/useSavedShows'
import { uniqueById } from '@/lib/pagedList'
import { cn } from '@/lib/utils'

// ---------------------------------------------------------------------------
// Tab definitions
// ---------------------------------------------------------------------------

const LIBRARY_TABS = [
  'shows',
  'artists',
  'venues',
  'scenes',
  'labels',
  'festivals',
  'tags',
  'releases',
] as const
type LibraryTab = (typeof LIBRARY_TABS)[number]

function isLibraryTab(value: string | null): value is LibraryTab {
  return value !== null && LIBRARY_TABS.includes(value as LibraryTab)
}

// ---------------------------------------------------------------------------
// Shared empty-state component
// ---------------------------------------------------------------------------

// Dense editorial empty state (Library board D): left-aligned title + one-line
// muted hint + a small outline browse CTA, with optional bracket-style data-face
// discovery links. No giant centered icon.
function EmptyState({
  title,
  description,
  browseHref,
  browseLabel,
  discoveryLinks,
}: {
  title: string
  description: string
  browseHref: string
  browseLabel: string
  discoveryLinks?: { label: string; href: string }[]
}) {
  return (
    <div className="pb-6 pt-12">
      <p className="font-medium text-foreground">{title}</p>
      <p className="mt-2 text-sm text-muted-foreground">{description}</p>
      <div className="mt-5 flex flex-wrap items-center gap-x-5 gap-y-2">
        <Button asChild variant="outline" size="sm">
          <Link href={browseHref}>{browseLabel}</Link>
        </Button>
        {discoveryLinks?.map(link => (
          <BracketLink
            key={link.href}
            label={link.label}
            href={link.href}
            className="font-data text-xs"
          />
        ))}
      </div>
    </div>
  )
}

// ---------------------------------------------------------------------------
// Shows tab — the user's saved shows
// ---------------------------------------------------------------------------

/** A footer control: a 44px tall tap target on phones. */
const FOOTER_LINK_CLASS = 'min-h-11 items-center md:min-h-0'

/**
 * One date bucket of saved shows, as rows or as the wall. It opens on a few
 * rows; "Load more" fills it to one page, then adds a page at a time, and
 * "Show fewer" closes it again. Rows already loaded are shown without a
 * request.
 */
function SavedShowsSection({
  title,
  shows,
  total,
  isPast,
  view,
  onViewChange,
  showHeaderControls,
  query,
  onLoadNextPage,
  onRemove,
  removingShowId,
  isRemovalPending,
}: {
  title: 'Upcoming' | 'Past'
  shows: SavedShowResponse[]
  total: number
  isPast: boolean
  view: LibraryView
  onViewChange: (view: LibraryView) => void
  /** The view toggle and the calendar link, which govern the whole tab. */
  showHeaderControls: boolean
  /** The state of the bucket's paging. */
  query: Pick<
    ReturnType<typeof useInfiniteSavedShows>,
    'hasNextPage' | 'isFetchingNextPage' | 'isFetchNextPageError'
  >
  /** Fetches one more page; resolves to whether it arrived. */
  onLoadNextPage: () => Promise<boolean>
  onRemove: (showId: number) => void
  removingShowId?: number
  isRemovalPending: boolean
}) {
  const { hasNextPage, isFetchingNextPage, isFetchNextPageError } = query
  const [rowLimit, setRowLimit] = useState(SAVED_SHOWS_COLLAPSED_COUNT)
  const wallMode = view === 'wall'
  const visibleShows = shows.slice(0, rowLimit)
  const hasMoreRows = visibleShows.length < shows.length || hasNextPage
  const canCollapse = visibleShows.length > SAVED_SHOWS_COLLAPSED_COUNT
  const isLoadMoreError = isFetchNextPageError && !isFetchingNextPage
  const countLabel = `${total} ${total === 1 ? 'show' : 'shows'}`
  const orderLabel = isPast ? 'most recent first' : 'soonest first'
  const headingId = `saved-shows-${title.toLowerCase()}`

  const sectionRef = useRef<HTMLElement>(null)
  const footerRef = useRef<HTMLDivElement>(null)
  const loadMoreRef = useRef<HTMLButtonElement>(null)
  // The row count when more rows were asked for, until they are on screen.
  const rowsBeforeLoad = useRef<number | null>(null)

  // A keyboard user goes on at the first new row: "Load more" has moved below
  // all of them, or is gone.
  useLayoutEffect(() => {
    const firstNew = rowsBeforeLoad.current
    if (firstNew === null || visibleShows.length <= firstNew) return
    rowsBeforeLoad.current = null
    // A visitor who moved on while the rows loaded keeps their place.
    const active = document.activeElement
    if (
      active &&
      active !== document.body &&
      !footerRef.current?.contains(active)
    ) {
      return
    }
    // The rows and the wall's tiles are both articles, siblings in one list.
    const list = sectionRef.current?.querySelector('article')?.parentElement
    focusListRow(list ?? null, firstNew)
  }, [visibleShows.length])

  // Unsaving can leave fewer rows than the first view holds while the server
  // still has more: refill it, so the list never looks shorter than it is.
  const needsRefill =
    shows.length < SAVED_SHOWS_COLLAPSED_COUNT &&
    hasNextPage &&
    !isFetchNextPageError &&
    !isRemovalPending
  // Once per total, which every unsave lowers, so an answer that brings no
  // rows cannot make this ask again and again.
  const refilledAtTotal = useRef<number | null>(null)
  useEffect(() => {
    if (!needsRefill || refilledAtTotal.current === total) return
    refilledAtTotal.current = total
    void onLoadNextPage()
  }, [needsRefill, total, onLoadNextPage])

  const loadMore = async () => {
    if (isRemovalPending) return
    const nextLimit =
      rowLimit < SAVED_SHOWS_PAGE_SIZE
        ? SAVED_SHOWS_PAGE_SIZE
        : rowLimit + SAVED_SHOWS_PAGE_SIZE
    rowsBeforeLoad.current = visibleShows.length
    if (visibleShows.length < shows.length) {
      setRowLimit(nextLimit)
      return
    }
    if (await onLoadNextPage()) setRowLimit(nextLimit)
    else rowsBeforeLoad.current = null
  }

  const showFewer = () => {
    flushSync(() => setRowLimit(SAVED_SHOWS_COLLAPSED_COUNT))
    loadMoreRef.current?.focus()
  }

  return (
    <section ref={sectionRef} aria-labelledby={headingId}>
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 border-b border-border pb-2">
        <h2 id={headingId} className="text-base font-semibold">
          {title}
        </h2>
        <p className="min-w-0 flex-1 font-data text-xs text-muted-foreground">
          {countLabel} · {orderLabel}
          {isPast && (
            <span className="hidden md:inline">
              {' '}
              · saved shows move here automatically when the date passes
            </span>
          )}
        </p>
        {showHeaderControls && (
          <>
            <LibraryViewToggle
              view={view}
              onViewChange={onViewChange}
              className="ml-auto"
            />
            <SavedShowsCalendarLink placement="section-header" focusesFromHash />
          </>
        )}
        {isPast && (
          <p className="w-full font-data text-xs text-muted-foreground md:hidden">
            Saved shows move here automatically when the date passes.
          </p>
        )}
      </div>

      {total === 0 ? (
        <p className="py-4 text-sm text-muted-foreground">
          No {title.toLowerCase()} saved shows.
        </p>
      ) : wallMode ? (
        <div className="pt-3">
          <LibraryWallGrid
            shows={visibleShows}
            onRemove={onRemove}
            removingShowId={removingShowId}
            isRemovalPending={isRemovalPending}
          />
        </div>
      ) : (
        <div>
          {visibleShows.map(show => (
            <SavedShowRow
              key={show.id}
              show={show}
              isPast={isPast}
              disabled={isRemovalPending}
            />
          ))}
        </div>
      )}

      {(hasMoreRows || canCollapse) && (
        <div
          ref={footerRef}
          className="flex min-h-11 flex-wrap items-center gap-x-3 md:mt-3 md:min-h-0"
        >
          {hasMoreRows && (
            <BracketLink
              ref={loadMoreRef}
              label={isFetchingNextPage ? 'Loading…' : 'Load more'}
              // Held, not `disabled`: it stays focusable, so a keyboard user's
              // place survives a load, a failure and a refetch.
              aria-disabled={isRemovalPending || undefined}
              onClick={loadMore}
              className={cn(
                FOOTER_LINK_CLASS,
                isRemovalPending && 'opacity-50'
              )}
            />
          )}
          {canCollapse && !isFetchingNextPage && !isLoadMoreError && (
            <BracketLink
              label="Show fewer"
              onClick={showFewer}
              className={FOOTER_LINK_CLASS}
            />
          )}
          {/* Mounted for as long as the footer is, so a new count or a failure
              is announced. */}
          <span
            role="status"
            className={cn(
              'font-data text-xs tabular-nums',
              isLoadMoreError ? 'text-destructive' : 'text-muted-foreground'
            )}
          >
            {isLoadMoreError
              ? "Couldn't load more. Try again."
              : hasMoreRows
                ? `Showing ${visibleShows.length} of ${total}`
                : null}
          </span>
        </div>
      )}
    </section>
  )
}

function ShowsTab({ currentUserId }: { currentUserId?: string }) {
  const { view, setView } = useLibraryView()
  const upcoming = useInfiniteSavedShows(
    'upcoming',
    currentUserId,
    currentUserId !== undefined
  )
  const past = useInfiniteSavedShows(
    'past',
    currentUserId,
    currentUserId !== undefined
  )
  // The header's calendar link reads this status, but mounts only once the
  // lists settle; started here, alongside them, it is usually in by then, so
  // the link rarely shows the no-calendar label before the real one.
  useCalendarFeedStatus(currentUserId !== undefined)
  const unsaveShow = useUnsaveShow({
    syncMode: 'patch-infinite',
    userId: currentUserId,
  })

  // Each show once: the list can move between two requests (a date passes, a
  // save in another tab), so a later page can repeat a row.
  const upcomingShows = uniqueById(
    upcoming.data?.pages.map(page => page.shows) ?? []
  )
  const pastShows = uniqueById(past.data?.pages.map(page => page.shows) ?? [])
  const upcomingTotal = upcoming.data?.pages.at(-1)?.total ?? 0
  const pastTotal = past.data?.pages.at(-1)?.total ?? 0
  const isInitialLoading =
    (upcoming.isLoading && !upcoming.data) || (past.isLoading && !past.data)
  // A failed later page or refetch leaves the loaded rows on screen; only a
  // list that never loaded has nothing to show.
  const error =
    (upcoming.data ? null : upcoming.error) ?? (past.data ? null : past.error)
  const isEmpty = upcomingTotal + pastTotal === 0
  // Every unsave, the wall's and each table row's heart alike, serializes with
  // every read of these lists: a next page AND a refetch of the loaded ones,
  // which re-derives each later page's offset as it goes. See
  // `unsaveShowMutationKey`.
  const isUnsavePending =
    useIsMutating({ mutationKey: unsaveShowMutationKey }) > 0
  const hasShowBuckets = !isInitialLoading && !error && !isEmpty
  const isSavedShowActionPending =
    isUnsavePending || upcoming.isFetching || past.isFetching

  const loadNextPage = async (
    query: typeof upcoming | typeof past
  ): Promise<boolean> => {
    const result = await query.fetchNextPage()
    if (result.isFetchNextPageError) return false
    // An unsave here patches every page's total alike, so totals that differ
    // mean the list changed elsewhere between two requests and the offset may
    // have passed over a row. Reading the pages again closes the gap; both
    // lists, because a show whose date passed left one for the other.
    const totals = new Set(result.data?.pages.map(page => page.total))
    if (totals.size > 1) {
      void upcoming.refetch()
      void past.refetch()
    }
    return true
  }

  return (
    <div className="space-y-7">
      {hasShowBuckets ? (
        <SavedShowsSection
          title="Upcoming"
          shows={upcomingShows}
          total={upcomingTotal}
          isPast={false}
          view={view}
          onViewChange={setView}
          showHeaderControls
          query={upcoming}
          onLoadNextPage={() => loadNextPage(upcoming)}
          onRemove={unsaveShow.mutate}
          removingShowId={
            unsaveShow.isPending ? unsaveShow.variables : undefined
          }
          isRemovalPending={isSavedShowActionPending}
        />
      ) : isInitialLoading ? (
        <div className="flex justify-center py-12">
          <Loader2 className="h-8 w-8 animate-spin text-primary" />
        </div>
      ) : error ? (
        <div className="py-12 text-center text-destructive">
          <p>Failed to load your shows. Please try again later.</p>
        </div>
      ) : (
        <EmptyState
          title="Nothing saved yet."
          description="Save a show and it lands here — upcoming shows first, past ones kept as your record."
          browseHref="/shows"
          browseLabel="Browse shows"
          discoveryLinks={[
            { label: 'explore the graph', href: '/graph' },
            { label: 'the atlas', href: '/atlas' },
            { label: 'show submissions', href: '/contribute/submissions' },
          ]}
        />
      )}

      {hasShowBuckets && (
        <SavedShowsSection
          title="Past"
          shows={pastShows}
          total={pastTotal}
          isPast
          view={view}
          onViewChange={setView}
          showHeaderControls={false}
          query={past}
          onLoadNextPage={() => loadNextPage(past)}
          onRemove={unsaveShow.mutate}
          removingShowId={
            unsaveShow.isPending ? unsaveShow.variables : undefined
          }
          isRemovalPending={isSavedShowActionPending}
        />
      )}
    </div>
  )
}

// ---------------------------------------------------------------------------
// Releases tab — the user's saved releases
// ---------------------------------------------------------------------------

function SavedReleaseCard({ release }: { release: SavedReleaseResponse }) {
  const hasArtists = release.artists.length > 0

  return (
    <article className="border-b border-border py-3 first:border-t">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
        <div className="min-w-0 flex-1">
          <Link
            href={`/releases/${release.slug || release.id}`}
            className="block truncate text-[15px] font-medium leading-tight transition-colors hover:text-link"
          >
            {release.title}
          </Link>
          <div className="mt-1 flex min-w-0 flex-wrap items-baseline text-[13px] text-muted-foreground">
            {release.artists.map((artist, index) => (
              <span key={artist.id}>
                {index > 0 ? ' · ' : null}
                <Link
                  href={`/artists/${artist.slug || artist.id}`}
                  className="text-link hover:underline"
                >
                  {artist.name}
                </Link>
              </span>
            ))}
            {release.release_year != null ? (
              <span>
                {hasArtists ? ' · ' : null}
                {release.release_year}
              </span>
            ) : null}
            {release.label_name ? (
              <span>
                {hasArtists || release.release_year != null ? ' · ' : null}
                {release.label_slug ? (
                  <Link
                    href={`/labels/${release.label_slug}`}
                    className="transition-colors hover:text-foreground"
                  >
                    {release.label_name}
                  </Link>
                ) : (
                  release.label_name
                )}
              </span>
            ) : null}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-2 font-data text-xs text-muted-foreground">
          <span className="whitespace-nowrap">
            saved {formatRelativeTime(release.saved_at, { short: true })}
          </span>
          <ReleaseSaveButton
            releaseId={release.id}
            saveData={{ save_count: 0, is_saved: true }}
            variant="text"
            actionLabel="✕ remove"
            actionAriaLabel={`Remove ${release.title} from saved releases`}
          />
        </div>
      </div>
    </article>
  )
}

const SAVED_RELEASES_PAGE_SIZE = 50

function ReleasesTab({ userId }: { userId?: string }) {
  const router = useRouter()
  const searchParams = useSearchParams()
  const rawPage = Number.parseInt(searchParams.get('release_page') ?? '1', 10)
  const { page } = getSavedReleasePageBounds(
    rawPage,
    0,
    SAVED_RELEASES_PAGE_SIZE
  )
  const offset = (page - 1) * SAVED_RELEASES_PAGE_SIZE
  const { data, isLoading, error } = useSavedReleases(
    SAVED_RELEASES_PAGE_SIZE,
    offset,
    userId
  )
  const savedReleases = data?.releases ?? []
  const { totalPages, targetPage } = getSavedReleasePageBounds(
    page,
    data?.total ?? 0,
    SAVED_RELEASES_PAGE_SIZE
  )

  useEffect(() => {
    if (!data || page === targetPage) return
    const params = new URLSearchParams(searchParams.toString())
    if (targetPage <= 1) params.delete('release_page')
    else params.set('release_page', String(targetPage))
    const query = params.toString()
    router.replace(query ? `/library?${query}` : '/library', { scroll: false })
  }, [data, page, router, searchParams, targetPage])

  const changePage = (nextPage: number) => {
    const params = new URLSearchParams(searchParams.toString())
    if (nextPage <= 1) params.delete('release_page')
    else params.set('release_page', String(nextPage))
    const query = params.toString()
    router.replace(query ? `/library?${query}` : '/library', { scroll: false })
  }

  if (isLoading) {
    return (
      <div className="flex justify-center py-12">
        <Loader2 className="h-8 w-8 animate-spin text-primary" />
      </div>
    )
  }

  if (error && !data) {
    return (
      <div className="py-12 text-center text-destructive">
        <p>Failed to load your releases. Please try again later.</p>
      </div>
    )
  }

  if (data && page > totalPages) {
    return (
      <div className="flex justify-center py-12">
        <Loader2 className="h-8 w-8 animate-spin text-primary" />
      </div>
    )
  }

  if (savedReleases.length === 0) {
    return (
      <EmptyState
        title="No releases saved yet."
        description="Save releases to see them here."
        browseHref="/releases"
        browseLabel="Browse releases"
      />
    )
  }

  return (
    <div>
      <section className="w-full">
        {savedReleases.map(release => (
          <SavedReleaseCard key={release.id} release={release} />
        ))}
      </section>
      {totalPages > 1 ? (
        <div className="mt-6 flex items-center justify-center gap-3">
          <Button
            variant="outline"
            size="sm"
            disabled={page <= 1}
            onClick={() => changePage(page - 1)}
          >
            Previous
          </Button>
          <span className="text-xs text-muted-foreground">
            Page {page} of {totalPages}
          </span>
          <Button
            variant="outline"
            size="sm"
            disabled={page >= totalPages}
            onClick={() => changePage(page + 1)}
          >
            Next
          </Button>
        </div>
      ) : null}
    </div>
  )
}

// ---------------------------------------------------------------------------
// Following entity card (reused for Artists, Labels, Festivals tabs)
// ---------------------------------------------------------------------------

const entityTypeInfo: Record<
  string,
  { plural: string; label: string; href: (slug: string) => string }
> = {
  artist: {
    plural: 'artists',
    label: 'Artist',
    href: slug => `/artists/${slug}`,
  },
  venue: { plural: 'venues', label: 'Venue', href: slug => `/venues/${slug}` },
  scene: { plural: 'scenes', label: 'Scene', href: slug => `/scenes/${slug}` },
  label: { plural: 'labels', label: 'Label', href: slug => `/labels/${slug}` },
  festival: {
    plural: 'festivals',
    label: 'Festival',
    href: slug => `/festivals/${slug}`,
  },
  tag: {
    plural: 'tags',
    label: 'Tag',
    href: slug => `/tags/${slug}`,
  },
}

function FollowingEntityCard({
  entity,
  hasHomeMetro,
}: {
  entity: FollowingEntity
  /**
   * Decides whether the row's alerts menu offers "Near me". `undefined` while
   * the account preferences are still unknown, which is NOT the same as the
   * viewer having no home area.
   */
  hasHomeMetro: HomeMetroState
}) {
  const unfollow = useUnfollow()
  const info = entityTypeInfo[entity.entity_type]

  const handleUnfollow = (e: React.MouseEvent) => {
    e.preventDefault()
    e.stopPropagation()
    if (!info || unfollow.isPending) return
    unfollow.mutate({
      entityType: info.plural,
      entityId: entity.entity_type === 'scene' ? entity.slug : entity.entity_id,
    })
  }

  const href = info?.href(entity.slug) ?? '#'
  const followedDate = new Date(entity.followed_at)
  const formattedDate = followedDate.toLocaleDateString(undefined, {
    month: 'short',
    year: 'numeric',
  })

  return (
    <article className="border-b border-border py-3 first:border-t">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
        <Link
          href={href}
          className="min-w-0 truncate text-[15px] font-medium leading-tight transition-colors hover:text-link"
        >
          {entity.name}
        </Link>

        <div className="flex shrink-0 items-center gap-2 font-data text-xs text-muted-foreground">
          <span className="whitespace-nowrap">followed {formattedDate}</span>
          {/* Renders only for follow types that carry a subscription, and only
              from the copy the row was served with (PSY-1893). No request per row. */}
          {info && (
            <FollowAlertsMenu
              entityType={info.plural}
              entityId={entity.entity_id}
              entityName={entity.name}
              alerts={entity.alerts}
              hasHomeMetro={hasHomeMetro}
            />
          )}
          <BracketLink
            label={unfollow.isPending ? 'unfollowing…' : 'unfollow'}
            ariaLabel={`${unfollow.isPending ? 'Unfollowing' : 'Unfollow'} ${entity.name}`}
            onClick={handleUnfollow}
            disabled={unfollow.isPending || !info}
          />
        </div>
      </div>
      {unfollow.isError && (
        <p className="mt-2 text-xs text-destructive" role="alert">
          Couldn&apos;t unfollow {entity.name}. Try again.
        </p>
      )}
    </article>
  )
}

// ---------------------------------------------------------------------------
// Generic following list for a single entity type
// ---------------------------------------------------------------------------

function FollowingList({
  type,
  emptyTitle,
  emptyDescription,
  browseHref,
  browseLabel,
}: {
  type: string
  emptyTitle: string
  emptyDescription: string
  browseHref: string
  browseLabel: string
}) {
  const {
    data,
    isLoading,
    error,
    isFetching,
    hasNextPage,
    fetchNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
  } = useLibraryFollowing(type)
  const following = data?.pages.flatMap(page => page.following) ?? []

  // The server says which follows carry an alert subscription by serving the
  // row's resolved `alerts` (PSY-1893), so the tab reads that rather than
  // re-asserting a list of types. On a Labels or Tags tab the context bar
  // would explain a control that is not there.
  const showsAlerts = following.some(entity => entity.alerts)
  const pluralType = entityTypeInfo[type]?.plural ?? type
  const hasScopeAxis = followAlertHasScopeAxis(pluralType)
  // UNKNOWN, not false, until the read resolves: guessing "no home area" here
  // relabels a near-me follow's bracket as "everywhere" for a whole round
  // trip, overstating the reach of a subscription the server scopes. Gated on
  // the scope axis too, so a Venues tab does not fetch an account preference
  // that every code path on it discards.
  const hasHomeMetro = useHomeMetroState(showsAlerts && hasScopeAxis)

  if (isLoading && !data) {
    return (
      <div className="flex justify-center py-12">
        <Loader2 className="h-8 w-8 animate-spin text-primary" />
      </div>
    )
  }

  if (error && !data) {
    return (
      <div className="text-center text-destructive py-12">
        <p>Failed to load. Please try again later.</p>
      </div>
    )
  }

  if (following.length === 0) {
    return (
      <EmptyState
        title={emptyTitle}
        description={emptyDescription}
        browseHref={browseHref}
        browseLabel={browseLabel}
      />
    )
  }

  return (
    <div
      className={
        isFetching && !isFetchingNextPage
          ? 'opacity-60 transition-opacity duration-75'
          : 'transition-opacity duration-75'
      }
    >
      {showsAlerts && <LibraryAlertsBar entityType={pluralType} />}
      <section className="w-full">
        {following.map(entity => (
          <FollowingEntityCard
            key={`${entity.entity_type}-${entity.entity_id}`}
            entity={entity}
            hasHomeMetro={hasHomeMetro}
          />
        ))}
      </section>
      {hasNextPage && (
        <div className="mt-4 flex items-center gap-3">
          <BracketLink
            label={isFetchingNextPage ? 'Loading…' : 'Load more'}
            disabled={isFetchingNextPage}
            onClick={() => fetchNextPage()}
          />
          {isFetchNextPageError && (
            <span className="font-data text-xs text-destructive">
              Couldn&apos;t load more. Try again.
            </span>
          )}
        </div>
      )}
    </div>
  )
}

// ---------------------------------------------------------------------------
// Main page content
// ---------------------------------------------------------------------------

const TAB_LABELS: Record<LibraryTab, string> = {
  shows: 'Shows',
  artists: 'Artists',
  venues: 'Venues',
  scenes: 'Scenes',
  releases: 'Releases',
  labels: 'Labels',
  festivals: 'Festivals',
  tags: 'Tags',
}

function useFollowingTabCounts(): Partial<Record<LibraryTab, number>> {
  const { data } = useLibraryFollowingCounts()

  return {
    artists: data?.artists,
    venues: data?.venues,
    scenes: data?.scenes,
    labels: data?.labels,
    festivals: data?.festivals,
    tags: data?.tags,
  }
}

function LibraryTabStrip({
  currentTab,
  tabCounts,
}: {
  currentTab: LibraryTab
  tabCounts: Partial<Record<LibraryTab, number>>
}) {
  const tabCountSignature = LIBRARY_TABS.map(tab => tabCounts[tab] ?? '').join(
    ':'
  )

  return (
    <ScrollingTabsList
      activeTab={currentTab}
      labelSignature={tabCountSignature}
      className="mb-6 border-border"
    >
      {LIBRARY_TABS.map(tab => {
        const count = tabCounts[tab]
        return (
          <TabsTrigger
            key={tab}
            value={tab}
            aria-label={
              count === undefined
                ? TAB_LABELS[tab]
                : tab === 'releases'
                  ? `${TAB_LABELS[tab]}, ${count} saved`
                  : `${TAB_LABELS[tab]}, ${count} followed`
            }
            className="flex-none rounded-none border-0 border-b-2 border-b-transparent bg-transparent px-3 py-2 text-muted-foreground shadow-none data-[state=active]:border-b-primary data-[state=active]:bg-transparent data-[state=active]:text-foreground data-[state=active]:shadow-none dark:data-[state=active]:border-b-primary dark:data-[state=active]:bg-transparent"
          >
            {TAB_LABELS[tab]}
            {/* The visible count is dropped at zero; the accessible name
                above still states it. */}
            {count !== undefined && count > 0 && (
              <span aria-hidden> · {count}</span>
            )}
          </TabsTrigger>
        )
      })}
    </ScrollingTabsList>
  )
}

function LibraryContent() {
  const searchParams = useSearchParams()
  const rawTab = searchParams.get('tab')

  if (rawTab === 'submissions') {
    const nextParams = new URLSearchParams(searchParams.toString())
    nextParams.delete('tab')
    const queryString = nextParams.toString()
    redirect(
      queryString
        ? `/contribute/submissions?${queryString}`
        : '/contribute/submissions'
    )
    return null
  }

  return <ActiveLibraryContent searchParams={searchParams} />
}

function ActiveLibraryContent({
  searchParams,
}: {
  searchParams: ReturnType<typeof useSearchParams>
}) {
  const router = useRouter()
  const { user } = useAuthContext()
  const gate = useAuthRouteGuard('redirect')
  const followingTabCounts = useFollowingTabCounts()
  // The context id verbatim. Every viewer-scoped saved-shows and
  // saved-releases key on this page and on the cards it renders is built from
  // it, and a conversion here would scope this tab's cache entries to a
  // different key than the SaveButton inside its own rows writes.
  //
  // `|| undefined`, not the id alone: an empty id names no viewer (see
  // toAuthUser), and the tabs below read `undefined` as "no viewer yet" to
  // hold their queries closed.
  const currentUserId = user?.id || undefined
  const savedReleaseCount = useSavedReleases(1, 0, currentUserId)
  const tabCounts: Partial<Record<LibraryTab, number>> = {
    ...followingTabCounts,
    releases: savedReleaseCount.data?.total,
  }
  const rawTab = searchParams.get('tab')
  const currentTab: LibraryTab = isLibraryTab(rawTab) ? rawTab : 'shows'

  // Keep unrelated invalid tab values on Library's existing normalization path.
  useEffect(() => {
    if (rawTab && !isLibraryTab(rawTab)) {
      const nextParams = new URLSearchParams(searchParams.toString())
      nextParams.delete('tab')
      const queryString = nextParams.toString()
      router.replace(queryString ? `/library?${queryString}` : '/library', {
        scroll: false,
      })
    }
  }, [rawTab, router, searchParams])

  const handleTabChange = (tab: string) => {
    if (!isLibraryTab(tab)) return
    const params = new URLSearchParams()
    if (tab !== 'shows') {
      params.set('tab', tab)
    }
    const queryString = params.toString()
    router.replace(queryString ? `/library?${queryString}` : '/library', {
      scroll: false,
    })
  }

  // Only 'loading' and 'ready' reach here: 'redirect' mode throws.
  if (gate !== 'ready') {
    return (
      <div className="flex justify-center items-center min-h-screen">
        <Loader2 className="h-8 w-8 animate-spin text-primary" />
      </div>
    )
  }

  return (
    <div className="container mx-auto max-w-6xl px-4 py-5 md:py-10">
      {/* PSY-1429: main (~792) + gap-10 (40) + sidebar (320) inside max-w-6xl */}
      <div className="flex flex-col gap-10 lg:flex-row lg:items-start">
        <div className="min-w-0 flex-1" data-testid="library-main">
          {/* Header (Library board A / G): plain editorial title, no icon */}
          <header className="mb-4 md:mb-7">
            <h1 className="text-2xl font-semibold tracking-tight md:text-[28px]">
              Library
            </h1>
            <p className="mt-1.5 hidden text-sm text-muted-foreground md:block">
              Everything you&apos;ve saved and everyone you follow.
            </p>
          </header>

          {/* Tabs — underline style per the Library design direction (board A),
              horizontally scrollable on small screens instead of wrapping (board F) */}
          <Tabs
            value={currentTab}
            onValueChange={handleTabChange}
            className="w-full"
          >
            <LibraryTabStrip currentTab={currentTab} tabCounts={tabCounts} />

            <TabsContent value="shows">
              <ShowsTab currentUserId={currentUserId} />
            </TabsContent>

            <TabsContent value="artists">
              <FollowingList
                type="artist"
                emptyTitle="No artists followed."
                emptyDescription="Follow artists to keep up with their shows and releases."
                browseHref="/artists"
                browseLabel="Browse artists"
              />
            </TabsContent>

            <TabsContent value="venues">
              <FollowingList
                type="venue"
                emptyTitle="No venues followed."
                emptyDescription="Follow venues to keep up with their upcoming shows."
                browseHref="/venues"
                browseLabel="Browse venues"
              />
            </TabsContent>

            <TabsContent value="scenes">
              <FollowingList
                type="scene"
                emptyTitle="No scenes followed."
                emptyDescription="Follow scenes to keep up with the places you care about."
                browseHref="/atlas"
                browseLabel="Explore scenes"
              />
            </TabsContent>

            <TabsContent value="releases">
              <ReleasesTab userId={currentUserId} />
            </TabsContent>

            <TabsContent value="labels">
              <FollowingList
                type="label"
                emptyTitle="No labels followed."
                emptyDescription="Follow labels to discover new releases and roster updates."
                browseHref="/labels"
                browseLabel="Browse labels"
              />
            </TabsContent>

            <TabsContent value="festivals">
              <FollowingList
                type="festival"
                emptyTitle="No festivals followed."
                emptyDescription="Follow festivals to get lineup and schedule updates."
                browseHref="/festivals"
                browseLabel="Browse festivals"
              />
            </TabsContent>

            <TabsContent value="tags">
              <FollowingList
                type="tag"
                emptyTitle="No tags followed."
                emptyDescription="Follow tags to surface them on your profile Following row."
                browseHref="/tags"
                browseLabel="Browse tags"
              />
            </TabsContent>
          </Tabs>
        </div>

        <LibraryTasteSidebar />
      </div>
    </div>
  )
}

function LibraryLoading() {
  return (
    <div className="flex justify-center items-center min-h-screen">
      <Loader2 className="h-8 w-8 animate-spin text-primary" />
    </div>
  )
}

export default function LibraryPage() {
  return (
    <Suspense fallback={<LibraryLoading />}>
      <LibraryContent />
    </Suspense>
  )
}
