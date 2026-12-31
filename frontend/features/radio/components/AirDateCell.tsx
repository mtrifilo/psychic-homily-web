import { useHydrated } from '@/lib/hooks/common/useHydrated'
import {
  formatLocalAirDate,
  formatLocalTimeRange,
  formatShortAirDate,
} from '../lib/stationOverview'

interface AirDateCellContentProps {
  // string | null models the current API; undefined is tolerated contractually
  // for deploy skew (frontend ships first → cached/old rows lack the keys).
  startsAt: string | null | undefined
  endsAt: string | null | undefined
  airDate: string
  /** Year on the date line — archive surfaces span years (PSY-1306). */
  withYear?: boolean
}

/**
 * Text pair for the stacked date + viewer-local air-time cell (PSY-1298).
 * ONE validation decides both lines: the date derives from starts_at (fully
 * viewer-local, locked design decision) only when the window is VALID enough
 * to also render a time block — a rejected window (degenerate, one-sided,
 * unparsable) falls back to the station air_date for the date line too, so a
 * corrupt window can never shift the date while silently dropping the time
 * that would explain the shift. Also the single source for accessible names:
 * aria-labels must compose from this, never re-derive from the helpers
 * (label-in-name — visible text and accessible name may not diverge).
 */
export function airDateCellText(
  startsAt: string | null | undefined,
  endsAt: string | null | undefined,
  airDate: string,
  opts: { withYear?: boolean } = {}
): { dateLine: string; timeBlock: string } {
  const timeBlock = formatLocalTimeRange(startsAt, endsAt)
  const formatted = timeBlock
    ? formatLocalAirDate(startsAt, airDate, opts)
    : opts.withYear
      ? formatLocalAirDate(null, airDate, opts)
      : formatShortAirDate(airDate)
  // Never render an empty date line: an unparsable air_date falls back to the
  // raw string (visible + greppable) rather than a blank cell and an empty
  // accessible name — clamped so a long corrupt value can't stretch the
  // whitespace-nowrap data-face cells (a real date is 10 chars).
  const dateLine = formatted || airDate.slice(0, 16)
  return { dateLine, timeBlock }
}

/**
 * Stacked viewer-local date + air-time block for the latest-playlists tables
 * (PSY-1298) — the shared definition of the cell content for the station feed
 * and the dial-wide hub table. Renders inside the tables' font-data/uppercase
 * DATE td; the time line opts back out of the uppercase transform so any
 * future lowercase copy renders as designed. Windowless rows (null starts_at)
 * get the date line only.
 *
 * The server does not know the viewer's zone, so its HTML and the hydration
 * render carry the station's own date, with the time line's space held.
 */
export function AirDateCellContent({
  startsAt,
  endsAt,
  airDate,
  withYear,
}: AirDateCellContentProps) {
  const hydrated = useHydrated()
  const local = airDateCellText(startsAt, endsAt, airDate, { withYear })
  const { dateLine, timeBlock } = hydrated
    ? local
    : {
        ...airDateCellText(null, null, airDate, { withYear }),
        timeBlock: local.timeBlock && '\u00a0',
      }
  return (
    <>
      <span className="block">{dateLine}</span>
      {timeBlock && (
        <span className="block text-xs normal-case text-muted-foreground/85">
          {timeBlock}
        </span>
      )}
    </>
  )
}
