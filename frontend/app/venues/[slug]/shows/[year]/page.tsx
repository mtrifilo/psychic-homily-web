import { Suspense } from 'react'
import type { Metadata } from 'next'
import { Loader2 } from 'lucide-react'
import {
  buildVenueYearArchiveMetadata,
  VenueYearArchiveContent,
  type ArchiveSearchParams,
  type VenueYearArchiveAddress,
} from '@/features/venues/yearArchivePage'
// Entity-agnostic since PSY-1754 — the artist archive validates its `?year=`
// with the same function, against the same bounds the backend enforces.
import { parseArchiveYear } from '@/features/shows/showArchive'

interface VenueYearArchiveProps {
  params: Promise<{ slug: string; year: string }>
  /**
   * Passed straight through to `VenueYearArchiveContent` and awaited THERE,
   * never here. Awaiting it in this body would make the whole route dynamic and
   * cost it the prerendered shell PSY-1753/1756 measured. `generateMetadata`
   * does not take it at all — that is what keeps every `?page=` of a year on one
   * canonical.
   */
  searchParams: ArchiveSearchParams
}

/**
 * The year segment as a number, or null if it is not a plausible calendar year.
 *
 * Two checks, not one. `parseArchiveYear` owns the RANGE (and is the same
 * function the archive has always validated `?year=` with), but it takes a
 * number, and `Number('2025abc')` is NaN while `Number(' 2025 ')` is 2025 — so
 * the literal four-digit shape is asserted first. A path segment is not a form
 * field: `/venues/x/shows/%202025%20` must be a 404, not a redirect-free alias
 * of the real archive, or the same rows answer at more than one URL.
 */
function parseYearSegment(segment: string): number | null {
  if (!/^\d{4}$/.test(segment)) return null
  return parseArchiveYear(Number(segment))
}

/**
 * The same spinner `app/venues/loading.tsx` shows, for the same wait.
 *
 * Declared here rather than imported from that file because a `loading.tsx`
 * default export is a route convention, not a component library — Next owns when
 * it renders, and importing it would tie this boundary to a file that exists to
 * be found by name.
 *
 * The cost of that is a copy nothing pins: restyle `app/venues/loading.tsx` and
 * this route's fallback silently stops matching its siblings. It is markup, so
 * the failure is cosmetic and visible; if it ever stops being either, lift both
 * into `components/shared` rather than importing the route file.
 */
function VenueYearArchiveLoading() {
  return (
    <div className="flex items-center justify-center min-h-[50vh]">
      <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
    </div>
  )
}

/**
 * Deliberately the params-only half of {@link VenueYearArchiveProps}. Next would
 * hand `generateMetadata` the search params too; not naming them is what makes
 * "every `?page=` of a year shares one canonical" a property of the signature
 * rather than of remembering.
 */
export async function generateMetadata({
  params,
}: Pick<VenueYearArchiveProps, 'params'>): Promise<Metadata> {
  const { slug, year } = await params
  const parsed = parseYearSegment(year)
  if (parsed === null) {
    return { title: 'Shows not found', robots: { index: false, follow: false } }
  }
  return buildVenueYearArchiveMetadata(slug, parsed)
}

/** The archive this URL names, or `null` when its segments name none. */
async function archiveAddress(
  params: VenueYearArchiveProps['params']
): Promise<VenueYearArchiveAddress | null> {
  const { slug, year } = await params
  const parsedYear = parseYearSegment(year)
  return !slug || parsedYear === null ? null : { slug, year: parsedYear }
}

/**
 * `/venues/{slug}/shows/{year}` (PSY-1756). See features/venues/yearArchivePage
 * for why the year is a path segment and the page is not.
 *
 * A year the venue has no PAST shows in is a 404 rather than an empty archive,
 * and that is the decision that keeps this route from being an infinite crawl
 * space: every four-digit segment from 1900 up is a URL, and the histogram is
 * the only thing that says which of them are documents. The same histogram
 * feeds the `venue_years` sitemap family and the proxy's existence branch, so
 * the set announced, the set that 200s and the set that renders are derived
 * from one source rather than kept in step by hand.
 *
 * This body awaits NOTHING, not even `params`. Every fetch, and every
 * `notFound()`, lives in `VenueYearArchiveContent` under the boundary below,
 * which is what lets the archive read `?page=` at all: awaiting `searchParams`
 * out here would make the whole route dynamic and cost it the prerendered
 * shell. The path-segment check waits there too, inside the promise this body
 * hands over, so a client navigation shows the spinner at once. A year segment
 * that cannot be a year never reaches the render: the venue-year branch of
 * `proxy.ts` answers it with a real 404 first.
 */
export default function VenueYearArchivePage({
  params,
  searchParams,
}: VenueYearArchiveProps) {
  return (
    // The fallback is a REAL affordance, not `null`, and that is a correction
    // rather than a flourish. `app/venues/loading.tsx` used to cover this route:
    // the body awaited its reads, so the segment stayed pending and that spinner
    // showed. Now the body returns at once, so the outer boundary settles
    // immediately and this inner one owns the whole wait — a `null`
    // here would leave the reader looking at an empty content region for the
    // full duration of three backend reads, which is worse than what the route
    // did before this ticket. Matching the venues spinner keeps the two
    // consistent. A crawler is unaffected either way: it receives shell plus
    // resume, not the fallback.
    <Suspense fallback={<VenueYearArchiveLoading />}>
      <VenueYearArchiveContent
        address={archiveAddress(params)}
        searchParams={searchParams}
      />
    </Suspense>
  )
}
