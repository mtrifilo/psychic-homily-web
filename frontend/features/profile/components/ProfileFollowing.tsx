'use client'

import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { focusListRow } from '@/components/shared/focusListRow'
import { formatCount } from '@/components/shared/paginationChrome'
import { SectionHeader } from '@/components/shared/SectionHeader'
import { PHONE_TAP_TARGET_CLASS, SHOW_ALL_LINK_CLASS } from '@/components/shared/showAllLink'
import { ShowNextPage } from '@/components/shared/ShowNextPage'
import { ProfileEmptyPrompt } from './ProfileEmptyPrompt'
import { ProfileSectionAction } from './ProfileSectionAction'
import { useUserFollowingExpanded, useUserFollowingSummary } from '@/features/auth'
import type { FollowingTypeGroup, ProfileFollowingType } from '@/features/auth'
import { entityHref } from '@/lib/entity-slug'
import { getErrorStatus } from '@/lib/errors'
import { nextPageCount, pluralize, uniqueBy } from '@/lib/pagedList'
import { cn } from '@/lib/utils'

interface ProfileFollowingProps {
  username: string
  /** Owner sees a "Manage" action linking to their follows page. */
  isOwner?: boolean
}

interface FollowingTypeRow {
  type: ProfileFollowingType
  label: string
  /** The plural in a sentence, and the first segment of the type's pages. */
  plural: string
}

// Following lists artists/venues/labels/festivals/scenes/tags. Shows use the
// save action rather than follow, so they do not appear here.
const TYPE_ROWS: FollowingTypeRow[] = [
  { type: 'artist', label: 'Artists', plural: 'artists' },
  { type: 'venue', label: 'Venues', plural: 'venues' },
  { type: 'label', label: 'Labels', plural: 'labels' },
  { type: 'festival', label: 'Festivals', plural: 'festivals' },
  { type: 'scene', label: 'Scenes', plural: 'scenes' },
  { type: 'tag', label: 'Tags', plural: 'tags' },
]

/**
 * One entity type: its label, the names as a wrapping run, and the true total.
 *
 * The most recently followed names, then "Show all N" opens the first 100 in
 * place and "Show next N" pages on from there. A follow made between two reads
 * shifts the pages, so a later one can repeat a name; repeats are dropped.
 */
function FollowingTypeNames({
  username,
  row,
  group,
}: {
  username: string
  row: FollowingTypeRow
  group: FollowingTypeGroup
}) {
  const [expanded, setExpanded] = useState(false)
  const opened = useUserFollowingExpanded(username, row.type, expanded)

  const openedNames = useMemo(
    () =>
      opened.data
        ? uniqueBy(opened.data.pages.map(page => page.following), entity => entity.entity_id)
        : null,
    [opened.data]
  )
  const showingOpened = expanded && openedNames !== null
  const names = showingOpened ? openedNames : (group.following ?? [])
  const total = (showingOpened ? opened.data?.pages.at(-1)?.total : undefined) ?? group.total
  const totalLabel = pluralize(total, row.type, row.plural)
  // Pending, not loading: offline, the read waits for the connection.
  const isOpening = expanded && opened.isPending
  // A failed open puts "Show all" back, which retries.
  const openFailed = expanded && opened.isLoadingError

  const namesRef = useRef<HTMLElement>(null)
  const controlsRef = useRef<HTMLElement>(null)
  // The name count when the visitor asked for more, until they arrive.
  const namesBeforeRequest = useRef<number | null>(null)
  useLayoutEffect(() => {
    const firstNew = namesBeforeRequest.current
    if (firstNew === null || names.length <= firstNew) return
    namesBeforeRequest.current = null
    // A visitor who moved on while the names loaded keeps their place.
    const active = document.activeElement
    if (active && active !== document.body && !controlsRef.current?.contains(active)) return
    focusListRow(namesRef.current, firstNew)
  }, [names.length])

  const open = () => {
    if (isOpening) return
    namesBeforeRequest.current = names.length
    if (expanded) void opened.refetch()
    else setExpanded(true)
  }
  const showNext = async () => {
    namesBeforeRequest.current = names.length
    const result = await opened.fetchNextPage()
    // Totals that differ mean the list changed between two reads, and after an
    // unfollow the offset has passed over a name. Reading the pages again
    // closes the gap.
    const totals = new Set(result.data?.pages.map(page => page.total))
    if (!result.isError && totals.size > 1) void opened.refetch()
  }

  const canOpen = !showingOpened && total > names.length
  const hasNextPage = showingOpened && opened.hasNextPage

  return (
    <div className="flex flex-wrap items-baseline gap-x-3 text-sm">
      <dt className="w-20 shrink-0 text-xs text-muted-foreground">{row.label}</dt>
      <dd ref={namesRef} className="min-w-0 flex-1 leading-relaxed">
        {names.map((entity, i) => {
          const href = entityHref(`/${row.plural}`, entity.slug)
          return (
            <span key={entity.entity_id}>
              {i > 0 && <span className="text-muted-foreground"> · </span>}
              {href ? (
                <Link href={href} className="hover:text-link hover:underline">
                  {entity.name}
                </Link>
              ) : (
                entity.name
              )}
            </span>
          )
        })}
      </dd>
      <dd className="shrink-0 text-xs text-muted-foreground tabular-nums">{formatCount(total)}</dd>
      {(canOpen || hasNextPage) && (
        // Under the names: past the label column and its gap.
        <dd ref={controlsRef} className="basis-full pl-23">
          {canOpen && (
            <>
              {/* One button through the wait: the spinner takes the label's
                  place and a keyboard user's focus stays on it. */}
              <button
                type="button"
                onClick={open}
                aria-disabled={isOpening || undefined}
                aria-label={isOpening ? `Loading ${row.plural}` : undefined}
                className={cn('sm:mt-0.5 sm:mb-1.5 sm:h-5', PHONE_TAP_TARGET_CLASS, SHOW_ALL_LINK_CLASS)}
              >
                {isOpening ? (
                  <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin text-muted-foreground" />
                ) : (
                  <>Show all {totalLabel} →</>
                )}
              </button>
              {/* Mounted before it has text: a live region that arrives with
                  its message is not announced everywhere. */}
              <p role="status" className="sr-only">
                {openFailed ? `Couldn't load more ${row.plural}. Try again.` : null}
              </p>
            </>
          )}
          {hasNextPage && (
            <div className="pt-1 sm:space-y-1 sm:pb-1.5">
              <ShowNextPage
                shown={names.length}
                totalLabel={totalLabel}
                noun={row.plural}
                nextCount={nextPageCount(opened.data?.pages.length ?? 0, total)}
                onShowNext={() => void showNext()}
                isFetching={opened.isFetchingNextPage}
                isError={opened.isFetchNextPageError}
                controlClassName="max-sm:min-h-11 max-sm:items-center"
              />
            </div>
          )}
        </dd>
      )}
    </div>
  )
}

/**
 * The "Following" section of the public profile: the entities a user follows,
 * grouped by type as dense inline rows.
 *
 * Privacy shapes (server-gated by the `following` setting):
 * - visible → grouped rows
 * - count_only → total, `names_hidden` → single count line, no names
 * - hidden → 404 → section omitted entirely
 */
export function ProfileFollowing({
  username,
  isOwner = false,
}: ProfileFollowingProps) {
  const { data, error } = useUserFollowingSummary(username)

  // Nothing loaded → omit (the section pops in). A failed refresh keeps the
  // names on screen, unless it is the 404 of a member who has now hidden them.
  if (!data || getErrorStatus(error) === 404) return null

  const isCountOnly = data.names_hidden && data.total > 0
  const groups = new Map((data.types ?? []).map(group => [group.entity_type, group]))
  const isEmpty = !isCountOnly && groups.size === 0
  // Visitors with zero follows: omit. Owners get an empty CTA.
  if (isEmpty && !isOwner) return null

  return (
    <section aria-label="Following">
      <SectionHeader
        title="Following"
        as="h2"
        size="md"
        variant="title"
        action={
          isOwner && !isEmpty ? (
            <ProfileSectionAction
              label="Manage"
              href="/library?tab=artists"
              ariaLabel="Manage who you follow"
            />
          ) : undefined
        }
      />
      {isEmpty ? (
        <ProfileEmptyPrompt
          message="Shape your taste graph and get show alerts — follow artists, venues & labels."
          ctaLabel="Browse"
          ctaHref="/artists"
        />
      ) : isCountOnly ? (
        <p className="text-sm text-muted-foreground mt-2">
          Follows{' '}
          <span className="text-foreground font-medium tabular-nums">
            {data.total}
          </span>{' '}
          {data.total === 1 ? 'artist, venue or label' : 'artists, venues & labels'}{' '}
          — lists hidden by this member.
        </p>
      ) : (
        <dl className="mt-2 space-y-1.5">
          {TYPE_ROWS.map(row => {
            const group = groups.get(row.type)
            if (!group) return null
            return <FollowingTypeNames key={row.type} username={username} row={row} group={group} />
          })}
        </dl>
      )}
    </section>
  )
}
