'use client'

import { useEffect, useMemo, useState } from 'react'
import { Loader2, Plus } from 'lucide-react'
import { formatCount, SectionHeader } from '@/components/shared'
import { Button } from '@/components/ui/button'
import { useAuthContext } from '@/lib/context/AuthContext'
import { ShowForm } from '@/features/shows'
import { useUrlHash } from '@/lib/hooks/common/useUrlHash'
import { useVenueAnnouncedShows, useVenueShows } from '../hooks/useVenues'
import { VENUE_UPCOMING_SHOWS_REQUEST } from '../api'
import {
  keepVisitAlertDay,
  venueAlertCaption,
  visitAlertDay,
} from '../alertDay'
import { VenuePastShows } from './VenuePastShows'
import { VenueShowsTable } from './VenueShowsTable'
import { useShowSaveColumn } from '@/features/shows/components/ShowSaveColumn'
import type { VenueShowYearsResponse, VenueShowZone } from '../types'
import { NoSnippet } from '@/components/shared/NoSnippet'

interface VenueShowsListProps {
  venueId: number
  venueSlug: string
  venueName: string
  venueCity: string
  venueState: string
  venueTimezone?: string | null
  venueAddress?: string | null
  venueVerified?: boolean
  /**
   * The venue detail's `has_calendar_source`. Only `false` switches the empty
   * line to the no-calendar-source sentence; `true` and `undefined` (not
   * determined) render "No upcoming shows yet.".
   */
  venueHasCalendarSource?: boolean
  /**
   * The past-show year histogram the ROUTE already fetched, so the archive's
   * year strip is in the served HTML instead of appearing after the first
   * client fetch (PSY-1756). Passed straight through to `VenuePastShows`.
   */
  initialPastYears?: VenueShowYearsResponse
  className?: string
  onShowAdded?: () => void
}

function ShowsLoader() {
  return (
    <div className="flex justify-center py-6">
      <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
    </div>
  )
}

/**
 * A venue's shows: everything booked ahead, then the archive behind it.
 *
 * The two sections answer different questions and are paged differently, so
 * they own their own requests rather than slicing one. Upcoming is bounded by
 * booking horizons and comes down in a single request; the past is unbounded
 * and lives in `VenuePastShows`, which pages it by year (PSY-1753).
 */
export function VenueShowsList({
  venueId,
  venueSlug,
  venueName,
  venueCity,
  venueState,
  venueTimezone,
  venueAddress,
  venueVerified,
  venueHasCalendarSource,
  initialPastYears,
  className,
  onShowAdded,
}: VenueShowsListProps) {
  const [isAddingShow, setIsAddingShow] = useState(false)
  const { isAuthenticated } = useAuthContext()

  // The venue route seeds this exact request's cache entry server-side, so
  // the rows are in the served HTML and the loader shows only without a seed.
  const upcoming = useVenueShows({
    venueId,
    ...VENUE_UPCOMING_SHOWS_REQUEST,
  })

  // No `dedupVenueShows` here, and none in the past archive either (PSY-1753).
  // The duplicate class it filtered — same headliner, same instant, at this
  // venue — is enforced impossible by the PSY-576 structural unique index,
  // verified clean on stage and on prod. Filtering rows after the fact is also
  // actively wrong once a list is paged server-side: it would render fewer rows
  // than the pager's own "Showing 51-100 of 161" claims, and `total` and the
  // year histogram would still count what the page dropped. The Atlas venue
  // panel still dedups because it fetches one unpaged page.
  const upcomingShows = upcoming.data?.shows ?? []
  const upcomingTotal = upcoming.data?.total ?? upcomingShows.length
  const saveColumn = useShowSaveColumn(upcomingShows)
  // Stable identity: `VenueShowsTable` memoizes its rows and compares `zone`
  // by reference, so a fresh object here would re-render every row on every
  // save toggle.
  const zone: VenueShowZone = useMemo(
    () => ({ venueState, venueTimezone }),
    [venueState, venueTimezone]
  )

  // Opened from a venue alert, the address names the alert's day, and the
  // Upcoming rows the venue announced that day are tagged New. The fragment is
  // read on the client only (the server snapshot is ""), so the served HTML is
  // the same for every visitor. Rows outside Upcoming, a day that matches none
  // of them, and a failed read all leave the section exactly as it is without
  // the day. The day lasts while the reader pages this venue's past archive
  // (`visitAlertDay`).
  const hash = useUrlHash()
  const alertDay = visitAlertDay(venueId, hash)
  useEffect(() => {
    // A page the router shows again first runs its effects with the address
    // of its last render, which can be another page's; only the address it is
    // actually under decides what the visit keeps.
    if (window.location.hash === hash) keepVisitAlertDay(venueId, hash)
  }, [venueId, hash])
  const announced = useVenueAnnouncedShows(venueId, alertDay)
  const markedNew = useMemo(() => {
    const announcedIds = new Set(announced.data?.show_ids ?? [])
    const rows = upcoming.data?.shows ?? []
    return new Set(
      rows.filter(show => announcedIds.has(show.id)).map(show => show.id)
    )
  }, [announced.data, upcoming.data])
  const markedCaption =
    alertDay !== null && markedNew.size > 0
      ? venueAlertCaption(markedNew.size, alertDay)
      : null

  return (
    <div className={className}>
      <section>
        <SectionHeader
          title="Upcoming shows"
          as="h2"
          size="md"
          action={
            upcomingShows.length > 0 ? (
              <span className="font-data text-xs text-muted-foreground">
                {formatCount(upcomingTotal)}
              </span>
            ) : undefined
          }
        />
        {upcoming.isPending ? (
          <ShowsLoader />
        ) : upcoming.error && !upcoming.data ? (
          // Gated on `!data`: a failed refresh of rows already on screen
          // (seeded server-side, then revalidated on mount) keeps the rows.
          <p className="py-3 text-sm text-destructive">Failed to load shows</p>
        ) : upcomingShows.length === 0 ? (
          // See ArtistShowsList: the [Notify me] bracket that sat here
          // duplicated the header's Follow control, which now subscribes on
          // its own (PSY-1893 / PSY-1905).
          <p className="py-2 text-sm text-muted-foreground">
            <NoSnippet>
              {venueHasCalendarSource === false
                ? "We don't follow this room's calendar, so upcoming shows may be missing."
                : 'No upcoming shows yet.'}
            </NoSnippet>
          </p>
        ) : (
          <>
            {markedCaption && (
              <p className="mb-2 text-xs text-muted-foreground">
                {markedCaption}
              </p>
            )}
            <VenueShowsTable
              shows={upcomingShows}
              zone={zone}
              ariaLabel="Upcoming shows"
              saveColumn={saveColumn}
              markedNew={markedNew}
            />
            {/* Only when the backend cap actually bit. A venue booked further
                out than `VENUE_UPCOMING_SHOWS_LIMIT` is hypothetical today, but
                a silently truncated list would read as the whole calendar. */}
            {upcomingTotal > upcomingShows.length && (
              <p className="mt-2 text-xs text-muted-foreground">
                Showing the next {formatCount(upcomingShows.length)} of{' '}
                {formatCount(upcomingTotal)} announced shows.
              </p>
            )}
          </>
        )}
      </section>

      <VenuePastShows
        venueId={venueId}
        venueSlug={venueSlug}
        venueName={venueName}
        venueState={venueState}
        venueTimezone={venueTimezone}
        initialYears={initialPastYears}
        className="mt-8"
      />

      {isAuthenticated && (
        <div className="mt-6 pt-4 border-t border-border/50">
          {isAddingShow ? (
            <ShowForm
              mode="create"
              prefilledVenue={{
                id: venueId,
                slug: venueSlug,
                name: venueName,
                city: venueCity,
                state: venueState,
                address: venueAddress || undefined,
                timezone: venueTimezone,
                verified: venueVerified,
              }}
              onSuccess={() => {
                setIsAddingShow(false)
                onShowAdded?.()
              }}
              onCancel={() => setIsAddingShow(false)}
              redirectOnCreate={false}
            />
          ) : (
            <Button
              variant="outline"
              onClick={() => setIsAddingShow(true)}
              className="w-full"
            >
              <Plus className="h-4 w-4 mr-2" />
              Add a show at {venueName}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
