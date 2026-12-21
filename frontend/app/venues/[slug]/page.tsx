import { Suspense, cache } from 'react'
import { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { Loader2 } from 'lucide-react'
import { HydrationBoundary } from '@tanstack/react-query'
import { VenueDetail } from '@/features/venues'
import { JsonLd } from '@/components/seo/JsonLd'
import { generateMusicVenueSchema, generateBreadcrumbSchema } from '@/lib/seo/jsonld'
import { queryKeys } from '@/lib/queryClient'
import { prefetchEntity, seedFirstScreen } from '@/lib/query-hydration'
import { archiveData, getArchiveYears, getVenue } from '@/features/venues/archiveApi'
import type { VenueShowsResponse } from '@/features/venues/types'
import {
  VENUE_UPCOMING_SHOWS_REQUEST,
  venueUpcomingShowsUrl,
} from '@/features/venues/api'
import { CURRENT_PERIOD_REVALIDATE } from '@/features/scenes/scenePeriodApi'
import { fetchListPayload } from '@/lib/ssr/fetchListPayload'
import { withoutPassedShows } from '@/lib/ssr/withoutPassedShows'
import {
  statedUpcomingCount,
  venueNextShowFrom,
  venueSnippet,
  withoutEndedShows,
} from '@/lib/seo/entitySnippets'
import { showYearInZone } from '@/lib/utils/showDateBadge'

interface VenuePageProps {
  params: Promise<{ slug: string }>
}

/**
 * The venue's upcoming shows, wrapped with `React.cache()` so
 * `generateMetadata` (the description's count and next show) and the page body
 * (the list's server seed) share ONE backend fetch per request. The fetch
 * carries an abort signal, which opts it out of Next's own request dedupe, so
 * this wrapper is what keeps the two callers to one request.
 *
 * Revalidated every `CURRENT_PERIOD_REVALIDATE` because each row carries
 * cancelled and sold-out state; that window does not bound the age of what a
 * render receives (see `withoutPassedShows`). Null on a failed read.
 */
const getUpcomingShows = cache((slug: string) =>
  fetchListPayload<VenueShowsResponse>({
    url: venueUpcomingShowsUrl(slug),
    collection: 'shows',
    service: 'venue-page-upcoming-shows',
    pathFamily: '/venues/{slug}/shows',
    notFoundIsAnswer: true,
    revalidateSeconds: CURRENT_PERIOD_REVALIDATE,
  })
)

/**
 * The upcoming payload as both the description and the list use it: without
 * the rows that have provably passed since the read (`withoutPassedShows`), or
 * null when the read failed or answered for another venue.
 */
function upcomingFor(
  read: VenueShowsResponse | null,
  venueId: number
): VenueShowsResponse | null {
  return read?.venue_id === venueId ? withoutPassedShows(read) : null
}

export async function generateMetadata({ params }: VenuePageProps): Promise<Metadata> {
  const { slug } = await params
  // All three reads are the page body's own, request-cached, so the
  // description adds no backend request.
  const [venueRead, upcomingRead, pastYearsRead] = await Promise.all([
    getVenue(slug),
    getUpcomingShows(slug),
    getArchiveYears(slug),
  ])
  const venue = archiveData(venueRead)

  if (venue) {
    const listed = upcomingFor(upcomingRead, venue.id)
    const upcoming = listed
      ? withoutEndedShows(
          listed,
          row => ({ state: row.state ?? venue.state, timezone: venue.timezone }),
          new Date(),
        )
      : null
    const pastYears = archiveData(pastYearsRead)
    const { title, description } = venueSnippet({
      name: venue.name,
      city: venue.city,
      state: venue.state,
      address: venue.address,
      nextShow: upcoming
        ? venueNextShowFrom(upcoming.shows, {
            state: venue.state,
            timezone: venue.timezone,
          })
        : null,
      upcomingCount: statedUpcomingCount(upcoming),
      pastRecord: pastYears?.venue_id === venue.id ? pastYears : null,
      currentYear: showYearInZone(new Date().toISOString(), venue.state, venue.timezone),
    })
    return {
      title,
      description,
      alternates: {
        canonical: `https://psychichomily.com/venues/${slug}`,
      },
      openGraph: {
        title,
        description,
        type: 'website',
        url: `/venues/${slug}`,
      },
    }
  }

  return {
    title: 'Venue',
    description: 'View venue details and upcoming shows',
  }
}

function VenueLoadingFallback() {
  return (
    <div className="flex min-h-[60vh] items-center justify-center">
      <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
    </div>
  )
}

/**
 * Two boundaries, both with the venue spinner as fallback, and both needed.
 *
 * The map iframe in `VenueDetail` must be moved into place exactly once while
 * the HTML streams: moving an iframe reloads it, which cancels the map's first
 * embed request, and the e2e request-failure check fails on that cancelled
 * request. A streamed segment that finishes after its boundary's other content
 * is moved twice, once into its placeholder and again with its boundary.
 *
 * `app/venues/loading.tsx` above this route is not enough. A page that awaits
 * at its top level suspends inside that outer boundary, and the venue tree then
 * streams as such a late segment: a venue with no upcoming shows had its map
 * moved twice on every visit. From Next 16.5, `next dev` also reports those
 * awaits ("encountered uncached data during prerendering or a navigation")
 * with that `loading.tsx` in place. So this page awaits nothing, and its own
 * boundary holds the body. Invariant: `VenuePageBody` does ALL of its awaiting
 * (params, every read, `seedFirstScreen` and its `connection()`) before it
 * returns, and no async server component is nested inside what it returns.
 *
 * The inner boundary around `VenueDetail` gives the map's subtree a boundary
 * of its own. Without it, a venue with upcoming shows can stream the map in a
 * nested segment that is moved twice.
 */
export default function VenuePage({ params }: VenuePageProps) {
  return (
    <Suspense fallback={<VenueLoadingFallback />}>
      <VenuePageBody params={params} />
    </Suspense>
  )
}

async function VenuePageBody({ params }: VenuePageProps) {
  const { slug } = await params

  if (!slug) {
    notFound()
  }

  // Every read takes the slug from `params`, so none waits on another. The
  // histogram and the upcoming rows are thrown away for a venue that turns out
  // not to exist, which the proxy's existence check already filters before this
  // route renders.
  const [venueRead, pastYearsRead, upcomingShows] = await Promise.all([
    getVenue(slug),
    // The past-shows year strip, server-side (PSY-1756).
    //
    // Without it the archive section renders nothing until its first client
    // fetch, so the links to a venue's year archives were in no served HTML and
    // a crawler could only reach them through the sitemap. One row per year, so
    // it is the cheapest thing that turns the venue page into the hub of its
    // own archive.
    //
    // Null on a failed read. The strip then behaves exactly as it did before
    // this ticket — it appears after the client fetch — instead of taking the
    // venue page down with it.
    getArchiveYears(slug),
    // NO month-histogram read here, deliberately (PSY-1769). This route does not
    // seed `initialShows`, so the archive renders its spinner server-side and no
    // pager reaches this document — a seeded histogram would buy nothing for the
    // HTML and cost a full-history aggregate on every render, for every venue,
    // including the majority whose archive fits on one page and shows no pager
    // at all. The client fetches it, gated on there being a pager to label. The
    // year-archive route DOES seed it, because there the pager is in the HTML.
    //
    // The upcoming rows, so the calendar is in the served HTML. Null on a
    // failed read, which leaves the list to its client fetch.
    getUpcomingShows(slug),
  ])

  // Unchanged from before this ticket: ANY failed venue read is a not-found
  // here, indeterminate or not. Narrowing that to a positive 404 would be a
  // change to a shipped route's failure semantics, which is not this ticket's
  // to make.
  const venueData = archiveData(venueRead)
  const pastYears = archiveData(pastYearsRead)

  if (!venueData) {
    notFound()
  }

  const dehydratedState = await prefetchEntity(
    queryKeys.venues.detail(slug),
    venueData,
  )

  // Keyed on the NUMERIC id, which is what `VenueDetail` hands
  // `VenueShowsList` and so what `useVenueShows` registers;
  // `VENUE_UPCOMING_SHOWS_REQUEST` is the one spelling of the rest of the key.
  //
  // Stamped stale (`seedFirstScreen`), unlike the detail above: the rows paint
  // from the server and the browser then re-asks the live endpoint on mount,
  // so a Data Cache entry older than a show mutation is corrected after paint,
  // and a stale stamp never overwrites a fresher entry the client already holds.
  // Rows that have provably left the upcoming window since the read are dropped
  // (`withoutPassedShows`). No seed when the read failed or answered for another
  // venue; the list then fetches for itself behind its loader.
  const upcoming = upcomingFor(upcomingShows, venueData.id)
  const upcomingShowsState = await seedFirstScreen(
    upcoming
      ? [
          {
            queryKey: queryKeys.venues.showsPage(
              venueData.id,
              VENUE_UPCOMING_SHOWS_REQUEST,
            ),
            data: upcoming,
          },
        ]
      : [],
  )

  return (
    <>
      <JsonLd data={generateMusicVenueSchema({
        name: venueData.name,
        address: venueData.address ?? undefined,
        city: venueData.city,
        state: venueData.state,
        slug: venueData.slug || slug,
      })} />
      <JsonLd data={generateBreadcrumbSchema([
        { name: 'Home', url: 'https://psychichomily.com' },
        { name: 'Venues', url: 'https://psychichomily.com/venues' },
        { name: venueData.name, url: `https://psychichomily.com/venues/${venueData.slug || slug}` },
      ])} />
      <HydrationBoundary state={dehydratedState}>
        <HydrationBoundary state={upcomingShowsState}>
          <Suspense fallback={<VenueLoadingFallback />}>
            <VenueDetail venueId={slug} initialPastYears={pastYears ?? undefined} />
          </Suspense>
        </HydrationBoundary>
      </HydrationBoundary>
    </>
  )
}
