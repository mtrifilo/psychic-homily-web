'use client'

import { useCallback, useMemo, useRef, useState } from 'react'
import { Loader2 } from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
import { SectionHeader } from '@/components/shared/SectionHeader'
import { ShowAllInPlace } from '@/components/shared/ShowAllInPlace'
import { ShowNextPage } from '@/components/shared/ShowNextPage'
import { SHOW_ALL_LINK_CLASS } from '@/components/shared/showAllLink'
import { buildCitiesParam } from '@/components/filters/cityParamsFormat'
import { useHomeShowCitySelection } from '@/features/shows/hooks/useHomeShowCitySelection'
import { nextPageCount, pluralize, uniqueById } from '@/lib/pagedList'
import { cn } from '@/lib/utils'
import { labelQueryKeys } from '../api'
import {
  useLabelUpcomingExpanded,
  useLabelUpcomingSummary,
} from '../hooks/useLabelPage'
import {
  LABEL_SUMMARY_ROWS,
  LABEL_UPCOMING_PHONE_ROWS,
  NO_NEAR_CITIES,
  nearGroupTitle,
} from '../labelPage'
import type { LabelShowsPage, LabelTouring } from '../types'
import { LabelShowTable } from './LabelShowTable'
import { LabelTouringTable } from './LabelTouringTable'

interface LabelUpcomingProps {
  labelIdOrSlug: string | number
  labelName: string
}

/**
 * "Upcoming from {label}": one row per touring artist, the visitor's own cities
 * first, and the same shows by date one press away.
 *
 * The visitor's cities are favourites, else the approximate IP-geo city for
 * signed-in and signed-out visitors alike. Never the liveliest city: "near you"
 * must not name a place picked by show count. While that answer is pending the server's
 * no-city list stands in unrefreshed, and one read then follows, for the
 * settled cities.
 *
 * "Show all ... by date" opens the list of shows in place, a page of 100 at a
 * time: there is no label-filtered shows list to link to.
 *
 * With no shows at all the section is one line, not a titled empty box.
 */
export function LabelUpcoming({ labelIdOrSlug, labelName }: LabelUpcomingProps) {
  const selection = useHomeShowCitySelection({ geoForSignedIn: true })
  const nearCities = selection.isSettled ? selection.effectiveCities : []
  const cities = nearCities.length > 0 ? buildCitiesParam(nearCities) : NO_NEAR_CITIES
  const [byDate, setByDate] = useState(false)

  // Each of the two controls removes itself, which would drop a keyboard
  // user's focus; it moves to the other one as that mounts. The press asks for
  // the move and the mount uses the request up, since a page kept mounted
  // attaches its refs again on each visit and must not take focus then.
  const focusRequested = useRef(false)
  const focusOtherControl = useCallback((node: HTMLElement | null) => {
    if (!node || !focusRequested.current) return
    focusRequested.current = false
    if (document.activeElement && document.activeElement !== document.body) return
    node.querySelector('button')?.focus({ preventScroll: true })
  }, [])

  const queryClient = useQueryClient()
  const summary = useLabelUpcomingSummary({
    labelIdOrSlug,
    cities,
    cityPending: !selection.isSettled,
  })
  const opened = useLabelUpcomingExpanded({ labelIdOrSlug, cities, enabled: byDate })

  const shows = useMemo(() => {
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
      ? queryClient.getQueryData<LabelTouring>(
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

  if (data.total_shows === 0) {
    return (
      <p className="text-sm text-muted-foreground" data-testid="label-upcoming-empty">
        No {labelName} artists have shows booked.
      </p>
    )
  }

  const near = data.near.artists
  const everywhere = data.everywhere.slice(0, Math.max(LABEL_SUMMARY_ROWS - near.length, 0))
  // Pending, not loading: offline, the read waits for the connection.
  const isOpening = byDate && opened.isPending
  const openFailed = byDate && opened.isLoadingError

  const desktopArtists = near.length + everywhere.length
  const phoneArtists = Math.min(desktopArtists, LABEL_UPCOMING_PHONE_ROWS)
  // With one show per artist and every artist on screen in their own group, the
  // list by date would bring nothing new.
  const moreEverywhere =
    data.near.total_artists > near.length || [...near, ...everywhere].some(artist => artist.other_show_count > 0)
  const moreOnDesktop = moreEverywhere || data.total_artists > desktopArtists
  const moreOnPhone = moreEverywhere || data.total_artists > phoneArtists

  const showing = byDate ? shows : null
  const everywhereDetail = `${pluralize(data.total_shows, 'show', 'shows')} in ${pluralize(data.total_cities, 'city', 'cities')}`

  return (
    <div>
      <SectionHeader
        title={`Upcoming from ${labelName}`}
        count={data.total_shows}
        as="h2"
        size="md"
        action={
          showing ? (
            <div ref={focusOtherControl}>
              <button
                type="button"
                onClick={() => {
                  focusRequested.current = true
                  setByDate(false)
                }}
                className={cn(SHOW_ALL_LINK_CLASS, 'text-[13px]')}
              >
                Show by artist
              </button>
            </div>
          ) : undefined
        }
      />
      {showing ? (
        <LabelShowTable
          near={showing.near}
          nearTitle={nearGroupTitle(nearCities)}
          nearTotal={showing.nearTotal}
          everywhere={showing.everywhere}
          everywhereDetail={everywhereDetail}
        />
      ) : (
        <LabelTouringTable
          labelIdOrSlug={labelIdOrSlug}
          near={near}
          nearTitle={nearGroupTitle(nearCities)}
          nearShows={data.near.total_shows}
          everywhere={everywhere}
          everywhereDetail={everywhereDetail}
        />
      )}
      {!showing && moreOnPhone && (
        <div ref={focusOtherControl} className={cn('mt-2', !moreOnDesktop && 'sm:hidden')}>
          <ShowAllInPlace
            totalLabel={`${pluralize(data.total_shows, 'show', 'shows')} by date`}
            noun="shows"
            onOpen={() => {
              focusRequested.current = true
              if (byDate) void opened.refetch()
              else setByDate(true)
            }}
            isOpening={isOpening}
            openFailed={openFailed}
          />
        </div>
      )}
      {showing && opened.hasNextPage && (
        <div className="mt-2 space-y-1">
          <ShowNextPage
            shown={showing.near.length + showing.everywhere.length}
            totalLabel={pluralize(showing.totalShows, 'show', 'shows')}
            nextCount={showing.nextCount}
            onShowNext={() => void opened.fetchNextPage()}
            isFetching={opened.isFetchingNextPage}
            isError={opened.isFetchNextPageError}
          />
        </div>
      )}
    </div>
  )
}
