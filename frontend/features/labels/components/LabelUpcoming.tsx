'use client'

import { Fragment, useMemo, useState } from 'react'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
// Deep imports, not the barrels: `@/components/shared` and `@/features/shows`
// pull every shared component and the show mutation graph into this route.
import { BracketLink } from '@/components/shared/BracketLink'
import { DenseTable, DenseTableGroupHeader } from '@/components/shared/DenseTable'
import { SectionHeader } from '@/components/shared/SectionHeader'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { STACKED_OFF_LINE } from '@/components/shared/stackedTable'
import { buildCitiesParam } from '@/components/filters/cityParamsFormat'
import { ShowBill } from '@/features/shows/components/ShowBill'
import { useHomeShowCitySelection } from '@/features/shows/hooks/useHomeShowCitySelection'
import { NotifyMeButton } from '@/features/notifications'
import { formatLocation, LOCATION_UNKNOWN } from '@/lib/formatLocation'
import { formatShowDate, formatShowMonthParts } from '@/lib/utils/formatters'
import { cn } from '@/lib/utils'
import { labelQueryKeys } from '../api'
import {
  useLabelUpcomingExpanded,
  useLabelUpcomingSummary,
} from '../hooks/useLabelPage'
import {
  LABEL_ALERT_ACTIVE_LABEL,
  LABEL_ALERT_LABEL,
  LABEL_ALERT_NOUN,
  LABEL_SUMMARY_ROWS,
  LABEL_UPCOMING_PHONE_ROWS,
  NO_NEAR_CITIES,
  nearGroupTitle,
  nextPageCount,
  pluralize,
  uniqueById,
} from '../labelPage'
import type { LabelShow, LabelShowsPage } from '../types'
import { SHOW_ALL_LINK_CLASS } from './showAllLink'

/** Date, Artist, Venue, City. Group headings span all four. */
const COLUMN_COUNT = 4

interface LabelUpcomingProps {
  labelIdOrSlug: string | number
  labelId: number
  labelName: string
}

function placeOf(show: LabelShow): string | null {
  const venue = show.venues?.[0]
  const place = formatLocation({
    city: venue?.city ?? show.city,
    state: venue?.state ?? show.state,
  })
  return place === LOCATION_UNKNOWN ? null : place
}

/**
 * One show. A real table row at every width: on a phone the venue and city
 * cells are visually hidden (still read by assistive tech) and the artist cell
 * carries them as a second line, so the row reads date, then who, then where.
 */
function ShowRow({ show, hiddenOnPhone }: { show: LabelShow; hiddenOnPhone: boolean }) {
  const venue = show.venues?.[0]
  const timezone = venue?.timezone ?? null
  const day = formatShowDate(show.event_date, show.state, false, timezone)
  const { year } = formatShowMonthParts(show.event_date, show.state, timezone)
  const place = placeOf(show)
  const venueName = venue ? (
    venue.slug ? (
      <Link href={`/venues/${venue.slug}`} className={ENTITY_LINK_CLASS.restrained}>
        {venue.name}
      </Link>
    ) : (
      venue.name
    )
  ) : (
    'Venue TBA'
  )

  return (
    <tr className={cn(hiddenOnPhone && 'max-sm:hidden')}>
      <td className="whitespace-nowrap font-data text-[13px]">
        <Link href={`/shows/${show.slug || show.id}`} className={ENTITY_LINK_CLASS.restrained}>
          {day}
          <span className="max-sm:block">
            <span className="max-sm:hidden">, </span>
            {year}
          </span>
        </Link>
      </td>
      <td>
        <ShowBill
          artists={show.artists ?? []}
          isCancelled={show.is_cancelled}
          isSoldOut={show.is_sold_out}
          linkTreatment="restrained"
        />
        {/* The phone's second line. Hidden from assistive tech, which reads the
            same facts from the Venue and City cells. */}
        <span aria-hidden="true" className="mt-0.5 block text-[13px] text-muted-foreground sm:hidden">
          {venue?.name ?? 'Venue TBA'}
          {place && ` · ${place}`}
        </span>
      </td>
      <td className={STACKED_OFF_LINE}>{venueName}</td>
      <td className={cn('whitespace-nowrap text-muted-foreground', STACKED_OFF_LINE)}>{place ?? ''}</td>
    </tr>
  )
}

function UpcomingTable({
  near,
  nearTitle,
  nearTotal,
  everywhere,
  everywhereDetail,
  phoneRows,
}: {
  near: LabelShow[]
  nearTitle: string
  nearTotal: number
  everywhere: LabelShow[]
  everywhereDetail: string
  /** Rows shown on a phone, counted across both groups; null shows them all. */
  phoneRows: number | null
}) {
  const everywherePhoneRows = phoneRows === null ? null : Math.max(phoneRows - near.length, 0)
  return (
    <DenseTable aria-label="Upcoming shows">
      <thead className="max-sm:sr-only">
        <tr>
          <th className="sm:w-[150px]">Date</th>
          <th className="sm:w-[210px]">Artist</th>
          <th className={STACKED_OFF_LINE}>Venue</th>
          <th className={cn('sm:w-[170px]', STACKED_OFF_LINE)}>City</th>
        </tr>
      </thead>
      <tbody>
        {near.length > 0 && (
          <>
            <DenseTableGroupHeader
              title={nearTitle}
              colSpan={COLUMN_COUNT}
              detail={pluralize(nearTotal, 'show', 'shows')}
            />
            {near.map(show => (
              <ShowRow key={show.id} show={show} hiddenOnPhone={false} />
            ))}
          </>
        )}
        {everywhere.length > 0 && (
          <Fragment>
            <DenseTableGroupHeader
              title="Everywhere"
              colSpan={COLUMN_COUNT}
              detail={everywhereDetail}
            />
            {everywhere.map((show, index) => (
              <ShowRow
                key={show.id}
                show={show}
                hiddenOnPhone={everywherePhoneRows !== null && index >= everywherePhoneRows}
              />
            ))}
          </Fragment>
        )}
      </tbody>
    </DenseTable>
  )
}

/**
 * "Upcoming from {label}": the roster's upcoming shows, the visitor's own
 * cities first.
 *
 * The visitor's cities are favourites, else the approximate IP-geo city for
 * signed-in and signed-out visitors alike. Never the liveliest city: "near you"
 * must not name a place picked by show count. While that answer is pending the server's
 * no-city list stands in unrefreshed, and one read then follows, for the
 * settled cities.
 *
 * One summary response serves both widths: a phone shows its first
 * `LABEL_UPCOMING_PHONE_ROWS` rows and a desktop all `LABEL_SUMMARY_ROWS`, by
 * CSS, so the server HTML is the same for every viewport. "Show all" then opens
 * the list in place, a page of 100 at a time: there is no label-filtered shows
 * list to link to.
 *
 * With no shows at all the section is one line, not a titled empty box.
 */
export function LabelUpcoming({ labelIdOrSlug, labelId, labelName }: LabelUpcomingProps) {
  const selection = useHomeShowCitySelection({ geoForSignedIn: true })
  const nearCities = selection.isSettled ? selection.effectiveCities : []
  const cities = nearCities.length > 0 ? buildCitiesParam(nearCities) : NO_NEAR_CITIES
  const [expanded, setExpanded] = useState(false)

  const queryClient = useQueryClient()
  const summary = useLabelUpcomingSummary({
    labelIdOrSlug,
    cities,
    cityPending: !selection.isSettled,
  })
  const opened = useLabelUpcomingExpanded({ labelIdOrSlug, cities, enabled: expanded })

  const expandedRows = useMemo(() => {
    const pages: LabelShowsPage[] = opened.data?.pages ?? []
    if (pages.length === 0) return null
    const near = pages[0].near.shows ?? []
    const everywhere = uniqueById(
      pages.map(page => page.everywhere.shows),
      new Set(near.map(show => show.id))
    )
    const latest = pages[pages.length - 1]
    return {
      near,
      nearTotal: pages[0].near.total,
      everywhere,
      totalShows: latest.total_shows,
      nextCount: nextPageCount(pages.length, latest.everywhere.total),
    }
  }, [opened.data])

  // A failed read for the visitor's cities falls back to the no-city list the
  // server rendered rather than taking the page's lead section away.
  const data =
    summary.data ??
    (summary.isError
      ? queryClient.getQueryData<LabelShowsPage>(
          labelQueryKeys.upcomingSummary(labelIdOrSlug, NO_NEAR_CITIES)
        )
      : undefined)
  if (!data) {
    if (summary.isError) return null
    return (
      <div className="flex justify-center py-6">
        <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
      </div>
    )
  }

  const alert = (
    <NotifyMeButton
      entityType="label"
      entityId={labelId}
      entityName={labelName}
      variant="bracket"
      bracketLabel={LABEL_ALERT_LABEL}
      bracketActiveLabel={LABEL_ALERT_ACTIVE_LABEL}
      noun={LABEL_ALERT_NOUN}
    />
  )

  if (data.total_shows === 0) {
    return (
      <p className="text-sm text-muted-foreground" data-testid="label-upcoming-empty">
        No {labelName} artists have shows booked. {alert}
      </p>
    )
  }

  const summaryNear = data.near.shows ?? []
  const summaryEverywhere = (data.everywhere.shows ?? []).slice(
    0,
    Math.max(LABEL_SUMMARY_ROWS - summaryNear.length, 0)
  )
  const showingExpanded = expanded && expandedRows !== null
  // A failed open puts the summary and its "Show all" back, which retries.
  const openFailed = expanded && !showingExpanded && opened.isError
  const near = showingExpanded ? expandedRows.near : summaryNear
  const everywhere = showingExpanded ? expandedRows.everywhere : summaryEverywhere

  const desktopShown = summaryNear.length + summaryEverywhere.length
  const phoneShown = Math.min(desktopShown, LABEL_UPCOMING_PHONE_ROWS)
  // The Near heading counts every near show, so a Near group cut by its cap
  // needs a way to open even when every show is on screen under Everywhere.
  const nearCut = data.near.total > summaryNear.length
  const moreOnDesktop = nearCut || data.total_shows > desktopShown
  const moreOnPhone = nearCut || data.total_shows > phoneShown
  const shownCount = near.length + everywhere.length

  return (
    <div>
      <SectionHeader
        title={`Upcoming from ${labelName}`}
        count={data.total_shows}
        as="h2"
        size="md"
      />
      <UpcomingTable
        near={near}
        nearTitle={nearGroupTitle(nearCities)}
        nearTotal={showingExpanded ? expandedRows.nearTotal : data.near.total}
        everywhere={everywhere}
        everywhereDetail={`${pluralize(data.total_shows, 'show', 'shows')} in ${pluralize(data.total_cities, 'city', 'cities')}`}
        phoneRows={showingExpanded ? null : LABEL_UPCOMING_PHONE_ROWS}
      />
      {(!expanded || openFailed) && moreOnPhone && (
        <button
          type="button"
          onClick={() => (openFailed ? void opened.refetch() : setExpanded(true))}
          className={cn('mt-2', SHOW_ALL_LINK_CLASS, !moreOnDesktop && 'sm:hidden')}
        >
          Show all {pluralize(data.total_shows, 'show', 'shows')} →
        </button>
      )}
      {expanded && !showingExpanded && !openFailed && (
        <div className="flex justify-center py-3">
          <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
        </div>
      )}
      {showingExpanded && opened.hasNextPage && (
        <div className="mt-2 space-y-1">
          <p className="font-data text-xs text-muted-foreground">
            Showing {shownCount.toLocaleString('en-US')} of{' '}
            {pluralize(expandedRows.totalShows, 'show', 'shows')}
          </p>
          <BracketLink
            label={`Show next ${expandedRows.nextCount} →`}
            onClick={() => void opened.fetchNextPage()}
            disabled={opened.isFetchingNextPage}
          />
          <p role="status" className="text-xs text-muted-foreground">
            {opened.isFetchNextPageError && !opened.isFetchingNextPage
              ? "Couldn't load more shows. Try again."
              : null}
          </p>
        </div>
      )}
      <p className="mt-2 text-xs text-muted-foreground">
        Get an alert when an artist on {labelName} books a show. {alert}
      </p>
    </div>
  )
}
