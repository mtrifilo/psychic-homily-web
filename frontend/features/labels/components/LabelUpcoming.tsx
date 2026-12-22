'use client'

import { Fragment, useMemo, useState } from 'react'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
// Deep imports, not the barrels: `@/components/shared` and `@/features/shows`
// pull every shared component and the show mutation graph into this route.
import { BracketLink } from '@/components/shared/BracketLink'
import { DenseTable, DenseTableGroupHeader } from '@/components/shared/DenseTable'
import { SectionHeader } from '@/components/shared/SectionHeader'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { buildCitiesParam } from '@/components/filters/cityParamsFormat'
import { ShowBill } from '@/features/shows/components/ShowBill'
import { useHomeShowCitySelection } from '@/features/shows/hooks/useHomeShowCitySelection'
import { NotifyMeButton } from '@/features/notifications'
import { formatLocation, LOCATION_UNKNOWN } from '@/lib/formatLocation'
import { formatShowDate, formatShowMonthParts } from '@/lib/utils/formatters'
import { cn } from '@/lib/utils'
import {
  useLabelUpcomingExpanded,
  useLabelUpcomingSummary,
} from '../hooks/useLabelPage'
import {
  LABEL_EXPANDED_PAGE_SIZE,
  LABEL_SUMMARY_ROWS,
  LABEL_UPCOMING_PHONE_ROWS,
  nearGroupTitle,
  pluralize,
  uniqueById,
} from '../labelPage'
import type { LabelShow, LabelShowsPage } from '../types'

/** Date, Artist, Venue, City. Group headings span all four. */
const COLUMN_COUNT = 4

/** The words of the alert control wherever this page offers it. */
export const LABEL_ALERT_LABEL = 'Alert me to shows'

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
 * columns are hidden and the artist cell carries them as a second line, so the
 * row reads date, then who, then where, as the phone board draws it.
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
      <td className="max-sm:hidden">{venueName}</td>
      <td className="whitespace-nowrap text-muted-foreground max-sm:hidden">{place ?? ''}</td>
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
          <th className="max-sm:hidden">Venue</th>
          <th className="max-sm:hidden sm:w-[170px]">City</th>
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
 * The visitor's cities are favourites, then the anonymous IP-geo city, as the
 * home page resolves them. Until that answer settles the section shows the
 * no-city list the server rendered, so the lead section is never blank.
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
  const selection = useHomeShowCitySelection()
  const nearCities = selection.isSettled ? selection.effectiveCities : []
  const cities = buildCitiesParam(nearCities)
  const [expanded, setExpanded] = useState(false)

  const summary = useLabelUpcomingSummary({ labelIdOrSlug, cities })
  const opened = useLabelUpcomingExpanded({ labelIdOrSlug, cities, enabled: expanded })

  const expandedRows = useMemo(() => {
    const pages: LabelShowsPage[] = opened.data?.pages ?? []
    if (pages.length === 0) return null
    const near = pages[0].near.shows ?? []
    const everywhere = uniqueById(
      pages.map(page => page.everywhere.shows),
      new Set(near.map(show => show.id))
    )
    return { near, everywhere }
  }, [opened.data])

  const data = summary.data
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
  const near = showingExpanded ? expandedRows.near : summaryNear
  const everywhere = showingExpanded ? expandedRows.everywhere : summaryEverywhere

  const desktopShown = summaryNear.length + summaryEverywhere.length
  const phoneShown = Math.min(desktopShown, LABEL_UPCOMING_PHONE_ROWS)
  const moreOnDesktop = data.total_shows > desktopShown
  const moreOnPhone = data.total_shows > phoneShown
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
        nearTotal={data.near.total}
        everywhere={everywhere}
        everywhereDetail={`${pluralize(data.total_shows, 'show', 'shows')} in ${pluralize(data.total_cities, 'city', 'cities')}`}
        phoneRows={showingExpanded ? null : LABEL_UPCOMING_PHONE_ROWS}
      />
      {!expanded && moreOnPhone && (
        <button
          type="button"
          onClick={() => setExpanded(true)}
          className={cn(
            'mt-2 text-sm font-medium text-link hover:underline underline-offset-2',
            !moreOnDesktop && 'sm:hidden'
          )}
        >
          Show all {pluralize(data.total_shows, 'show', 'shows')} →
        </button>
      )}
      {expanded && !showingExpanded && (
        <div className="flex justify-center py-3">
          <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
        </div>
      )}
      {showingExpanded && opened.hasNextPage && (
        <div className="mt-2 space-y-1">
          <p className="font-data text-xs text-muted-foreground">
            Showing {shownCount.toLocaleString('en-US')} of{' '}
            {pluralize(data.total_shows, 'show', 'shows')}
          </p>
          <BracketLink
            label={`Show next ${Math.min(LABEL_EXPANDED_PAGE_SIZE, data.total_shows - shownCount)} →`}
            onClick={() => void opened.fetchNextPage()}
            disabled={opened.isFetchingNextPage}
          />
        </div>
      )}
      <p className="mt-2 text-xs text-muted-foreground">
        Get an alert when a {labelName} artist books a show. {alert}
      </p>
    </div>
  )
}
