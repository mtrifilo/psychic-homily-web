import { venueLocalDateKey } from '@/lib/utils/showTiming'
import { isOutsideFestivalDates, type FestivalCancelledDay, type FestivalDetail } from './types'

const WEEK = 7
const DAY_MS = 24 * 60 * 60 * 1000

const NUMBER_WORDS = [
  'zero', 'one', 'two', 'three', 'four', 'five', 'six', 'seven', 'eight', 'nine',
]

/** A count as prose writes it: a word below ten, digits from there. */
function countWord(count: number): string {
  return NUMBER_WORDS[count] ?? count.toLocaleString('en-US')
}

function capitalize(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

function joinWithAnd(items: string[]): string {
  if (items.length < 2) return items.join('')
  return `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`
}

/**
 * The festival's length in days, or null when the dates do not say it. Past a
 * week the span can hold days with no festival (two weekends), and a cancelled
 * day outside the dates means one of the two is wrong.
 */
function knownLength(
  festival: Pick<FestivalDetail, 'start_date' | 'end_date'>,
  cancelledDays: readonly FestivalCancelledDay[]
): number | null {
  const { start_date: start, end_date: end } = festival
  if (cancelledDays.some(({ day_date }) => isOutsideFestivalDates(day_date, festival))) {
    return null
  }
  const days = Math.round((Date.parse(end) - Date.parse(start)) / DAY_MS) + 1
  return days <= WEEK ? days : null
}

export interface CancellationNoticeText {
  title: string
  body: string | null
  /** Null when no source was recorded, or when the days have different ones. */
  sourceUrl: string | null
}

/**
 * The notice for the cancelled days of an edition that otherwise took place.
 * `hasActs` is whether the lineup has acts on those days.
 */
export function cancelledDaysNotice(
  festival: Pick<FestivalDetail, 'start_date' | 'end_date'>,
  cancelledDays: readonly FestivalCancelledDay[],
  hasActs: boolean
): CancellationNoticeText {
  const count = cancelledDays.length
  const length = knownLength(festival, cancelledDays)
  const cancelled = capitalize(countWord(count))
  const verb = count === 1 ? 'was' : 'were'
  // A weekday names one day only within a week.
  const names = cancelledDays.map(({ day_date }) =>
    new Date(`${day_date}T00:00:00`).toLocaleDateString(
      'en-US',
      length !== null ? { weekday: 'long' } : { month: 'long', day: 'numeric' }
    )
  )
  const sources = new Set(cancelledDays.map((day) => day.source_url))

  return {
    title:
      length !== null
        ? `${cancelled} of the ${countWord(length)} days ${verb} cancelled`
        : `${cancelled} ${count === 1 ? 'day' : 'days'} ${verb} cancelled`,
    body: [
      `${joinWithAnd(names)} did not take place.`,
      hasActs &&
        `The acts announced for ${count === 1 ? 'that day' : 'those days'} are kept below and marked.`,
    ]
      .filter(Boolean)
      .join(' '),
    sourceUrl: sources.size === 1 ? cancelledDays[0].source_url : null,
  }
}

/**
 * Whether the festival's last day is over where it is held, by the calendar-day
 * boundary `isShowPast` draws. A festival stores no timezone, so its state
 * decides the zone, with that function's limit outside the US.
 */
export function hasFestivalEnded(
  festival: Pick<FestivalDetail, 'end_date' | 'state'>,
  now: Date
): boolean {
  const today = venueLocalDateKey({ eventDate: now.toISOString(), state: festival.state })
  return today !== null && today > festival.end_date
}

/**
 * The notice for a cancelled edition. That it did not take place can be said
 * only once its last day is over (`ended`).
 */
export function cancelledEditionNotice(
  sourceUrl: string | null,
  actCount: number,
  ended: boolean
): CancellationNoticeText {
  return {
    title: ended ? 'This edition did not take place' : 'This edition is cancelled',
    body:
      actCount === 0
        ? null
        : actCount === 1
          ? 'One act had been announced before it was called off. It is kept below as announced.'
          : `${capitalize(countWord(actCount))} acts had been announced before it was called off. They are kept below as announced.`,
    sourceUrl,
  }
}
