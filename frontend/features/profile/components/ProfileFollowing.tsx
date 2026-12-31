'use client'

import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import Link from 'next/link'
import { useQueryClient } from '@tanstack/react-query'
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
import { queryKeys } from '@/lib/queryClient'
import { nextPageCount, pluralize, uniqueBy } from '@/lib/pagedList'
import { cn } from '@/lib/utils'

interface ProfileFollowingProps {
  username: string
  /** Owner sees a "Manage" action linking to their follows page. */
  isOwner?: boolean
}

// Following lists artists/venues/labels/festivals/scenes/tags. Shows use the
// save action rather than follow, so they do not appear here. The plural is
// also the first segment of the type's pages.
const TYPE_ROWS = {
  artist: { label: 'Artists', plural: 'artists' },
  venue: { label: 'Venues', plural: 'venues' },
  label: { label: 'Labels', plural: 'labels' },
  festival: { label: 'Festivals', plural: 'festivals' },
  scene: { label: 'Scenes', plural: 'scenes' },
  tag: { label: 'Tags', plural: 'tags' },
} satisfies Record<ProfileFollowingType, { label: string; plural: string }>

function isListedType(type: string): type is ProfileFollowingType {
  return Object.hasOwn(TYPE_ROWS, type)
}

/**
 * One entity type: its label, the names as a wrapping run, and the true total.
 *
 * The most recently followed names, then "Show all N" opens the first 100 in
 * place and "Show next N" pages on from there. A follow made between two reads
 * shifts the pages, so a later one can repeat a name; repeats are dropped.
 */
function FollowingTypeNames({
  username,
  type,
  group,
}: {
  username: string
  type: ProfileFollowingType
  group: FollowingTypeGroup
}) {
  const { label, plural } = TYPE_ROWS[type]
  const queryClient = useQueryClient()
  const [expanded, setExpanded] = useState(false)
  const opened = useUserFollowingExpanded(username, type, expanded)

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
  const totalLabel = pluralize(total, type, plural)
  // Pending, not loading: offline, the read waits for the connection.
  const isOpening = expanded && opened.isPending
  // A failed open puts "Show all" back, which retries.
  const openFailed = expanded && opened.isLoadingError

  const canOpen = !showingOpened && total > names.length
  const hasNextPage = showingOpened && opened.hasNextPage
  const hasControl = canOpen || hasNextPage
  const isWaiting = isOpening || opened.isFetchingNextPage

  const hrefs = names.map(entity => entityHref(`/${plural}`, entity.slug))
  const namesRef = useRef<HTMLElement>(null)
  const controlsRef = useRef<HTMLElement>(null)
  // The name count when the visitor asked for more, until the answer is in.
  const namesBeforeRequest = useRef<number | null>(null)
  // A keyboard user goes on at the first new name. An answer that brings none
  // and takes the control away leaves them at the last one instead.
  useLayoutEffect(() => {
    const firstNew = namesBeforeRequest.current
    // After a failed open the request stands: a reconnect can still answer it.
    if (firstNew === null || isWaiting || openFailed) return
    namesBeforeRequest.current = null
    if (names.length <= firstNew && hasControl) return
    // A visitor who moved on while the names loaded keeps their place.
    const active = document.activeElement
    if (active && active !== document.body && !controlsRef.current?.contains(active)) return
    // A name without a page of its own cannot take the focus.
    const next = hrefs.findIndex((href, i) => i >= firstNew && href !== null)
    focusListRow(namesRef.current, next >= 0 ? next : hrefs.findLastIndex(href => href !== null))
  }, [isWaiting, openFailed, names.length, hasControl, hrefs])

  const open = () => {
    if (isOpening) return
    namesBeforeRequest.current = names.length
    if (expanded) {
      void opened.refetch()
      return
    }
    // A list kept from an earlier visit would stand in for the answer, and
    // hide a failed read behind older names.
    void queryClient.resetQueries({
      queryKey: queryKeys.contributor.followingExpanded(username, type),
      exact: true,
    })
    setExpanded(true)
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

  return (
    <div className="flex flex-wrap items-baseline gap-x-3 text-sm">
      <dt className="w-20 shrink-0 text-xs text-muted-foreground">{label}</dt>
      <dd ref={namesRef} className="min-w-0 flex-1 leading-relaxed">
        {names.map((entity, i) => {
          const href = hrefs[i]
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
      {hasControl && (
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
                aria-label={isOpening ? `Loading ${plural}` : undefined}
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
                {openFailed ? `Couldn't load more ${plural}. Try again.` : null}
              </p>
            </>
          )}
          {hasNextPage && (
            <div className="pt-1 sm:space-y-1 sm:pb-1.5">
              <ShowNextPage
                shown={names.length}
                totalLabel={totalLabel}
                noun={plural}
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
  const groups = (data.types ?? []).flatMap(group =>
    isListedType(group.entity_type) ? [{ type: group.entity_type, group }] : []
  )
  const isEmpty = !isCountOnly && groups.length === 0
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
          {groups.map(({ type, group }) => (
            <FollowingTypeNames key={`${username}-${type}`} username={username} type={type} group={group} />
          ))}
        </dl>
      )}
    </section>
  )
}
