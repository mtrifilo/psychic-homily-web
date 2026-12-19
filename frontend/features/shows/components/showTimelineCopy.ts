import { formatShowMonth, resolveShowTimezone } from '@/lib/utils/formatters'
import { formatInTimezone } from '@/lib/utils/timeUtils'
import { markGuessedShowDay } from '../showPageDate'
import type { ShowTimelineRecurrence } from '../types'

/**
 * The copy rules for the gig-timeline spine and the last-played line.
 *
 * Separated from the components because these are the assertions the modules
 * make in words, and they are worth testing without a DOM.
 *
 * EVERY date here is read on ITS OWN stop's zone. The stops name rooms in
 * different zones, and a spine that dated all three on the subject's clock
 * would print the wrong day for a neighbour across a date line, which is the
 * one thing a date-ordered module must not do.
 */

/**
 * One dated stop on a timeline: when it happened, on whose clock that date is
 * read, and where.
 *
 * Structural rather than `ShowTimelineEntry` so the show BEING READ is
 * formatted by the same rules as its neighbours without being dressed up as an
 * archive row it is not. `ShowTimelineEntry` satisfies it as-is.
 */
export interface TimelineStop {
  /** ISO instant. */
  event_date: string
  /**
   * The IANA zone the stop's room is on, or null when the room supplies none.
   *
   * A null does not by itself mean the date is a guess: the date is then read on
   * `state` through `resolveShowTimezone`, and only a `state` the US map cannot
   * answer for leaves the label marked. Never hand this field to
   * `formatInTimezone` directly, because `Intl` raises on a null zone.
   */
  timezone: string | null
  venue_name?: string | null
  city?: string | null
  /**
   * The room's state, read alongside `timezone` by the same
   * `resolveShowTimezone` precedence every other surface dates a show on, and by
   * the marking rule. Also the place label's second half for a room with no
   * name on record.
   */
  state?: string | null
}

/**
 * ONE stop type, but each helper takes only the fields it reads: the place
 * label has no business demanding a date, and a caller with only a place should
 * not have to invent one to ask for its label.
 */
type StopDate = Pick<TimelineStop, 'event_date' | 'timezone' | 'state'>
type StopPlace = Pick<TimelineStop, 'venue_name' | 'city' | 'state'>

/** The clock one stop's date is read on: its own zone, then the state map. */
function stopZone(stop: StopDate): string {
  return resolveShowTimezone(stop.state, stop.timezone)
}

/** Venue-local calendar year, for deciding whether a date needs one. */
export function timelineYear(stop: StopDate): string {
  return formatInTimezone(stop.event_date, stopZone(stop), { year: 'numeric' })
}

/**
 * `AUG 9`, or `AUG 9 2025` when the stop falls in a different venue-local year
 * than the show being read.
 *
 * The spine is stamped, uppercase and tracked, so the month arrives already
 * capitalised rather than being cased in CSS: `text-transform` is a paint, and
 * a copy helper that returns the string the reader sees is testable.
 *
 * The year is conditional because on a tour leg it would be three redundant
 * repetitions of the year in the heading. An archive spine reaching back across
 * a New Year is the case that needs it, and there the year is the whole point.
 *
 * MARKED `~AUG 9` when the stop's zone is the fallback rather than one its room
 * supplies, in the same register the header a few lines above uses. One mark per
 * date, ahead of the whole label, so a stop carrying a year is marked once.
 */
export function timelineDateLabel(
  stop: StopDate,
  subjectYear: string,
): string {
  const date = formatInTimezone(stop.event_date, stopZone(stop), {
    month: 'short',
    day: 'numeric',
  }).toUpperCase()
  const year = timelineYear(stop)
  const label = year === subjectYear ? date : `${date} ${year}`
  return markGuessedShowDay(label, stop.state, stop.timezone)
}

/**
 * Where a stop happened: `METRO, CHICAGO`, or `CHICAGO, IL` for a room with no
 * name on record.
 *
 * The room first and the city after it, because the room is the specific fact
 * and the city is the one a reader scanning a tour route groups by. A stop with
 * neither returns "", and the caller renders the date alone rather than a
 * dangling separator.
 *
 * Hand-joined rather than delegating to `formatLocation`: that helper's rule
 * turns on the COUNTRY, which a timeline stop does not carry, and its
 * "Location Unknown" placeholder is designed to stand alone in a location field
 * rather than inside a dateline.
 */
export function timelinePlaceLabel(stop: StopPlace): string {
  const parts = stop.venue_name?.trim()
    ? [stop.venue_name, stop.city]
    : [stop.city, stop.state]
  return parts
    .map(part => part?.trim())
    .filter(Boolean)
    .join(', ')
    .toUpperCase()
}

/**
 * The same label for the stop the reader is ALREADY on: `SALT SHED`, the room
 * and nothing else.
 *
 * No city, unlike the neighbours. The city is what distinguishes one stop on a
 * route from another, and for this stop the reader has the lead line and the
 * address above it carrying the full place. The locked mock states it this
 * way.
 *
 * A room with no name on record still needs to say where it is, so it falls
 * through to the neighbour rule.
 */
export function timelineCurrentPlaceLabel(stop: StopPlace): string {
  const venue = stop.venue_name?.trim()
  return venue ? venue.toUpperCase() : timelinePlaceLabel(stop)
}

/**
 * `Nov 2023, Aragon Ballroom`: when and where an act last played here.
 *
 * Month resolution through the same `formatShowMonth` the month-grouped
 * archives head their sections with, so "Nov 2023" here and the "Nov 2023"
 * heading a reader lands on after following the link are one string.
 *
 * UNMARKED, unlike the spine. A month is a weaker claim than a day: the
 * fallback's reading of a date can name the wrong day, but only a set within
 * the last hours of a month can land it in the wrong month, and these lines
 * read as prose rather than as a dateline. The header's decided marking list
 * does not reach them.
 *
 * Sentence case, unlike the spine: each line leads with a band name in the
 * bill's register, and the detail after it reads in the same case.
 */
export function lastPlayedLabel(
  stop: StopDate & Pick<TimelineStop, 'venue_name'>,
): string {
  const month = formatShowMonth(stop.event_date, stop.state, stop.timezone)
  const venue = stop.venue_name?.trim()
  return venue ? `${month}, ${venue}` : month
}

/** The bill fields the LAST TIME HERE lines need: a name to say, keyed by id. */
export interface RecurrenceBillArtist {
  id: number
  name: string
}

/**
 * One act's line in LAST TIME HERE, keyed for a stable render list:
 * `Modest Mouse · Chicago, Nov 2023, Aragon Ballroom`. The name and the detail
 * are separate fields because they are printed in different registers, the
 * name in the bill's and the detail muted after a decorative middot.
 */
export interface RecurrenceSegment {
  id: number
  name: string
  detail: string
}

/**
 * The LAST TIME HERE lines, one per act in bill order, or NONE when the group
 * has no recurrence story to tell.
 *
 * Every act in the group is one of two kinds. A PRIOR-DATE line says where and
 * when an act last played this place. A HOMETOWN line says the act lives here,
 * and WINS over a prior date: "Califone last played Chicago" is true of every
 * Chicago band and says nothing, so living here is the fact stated.
 *
 * ALL-LOCAL BILLS RENDER NOTHING. A group whose every line is a hometown line
 * repeats one phrase per act and adds nothing to the bill above it, which
 * already carries a hometown label on each of those acts. A prior date is the
 * recurrence story this group exists to tell, so ONE prior-date line is what
 * turns the group on, and the hometown lines then ride along beside it.
 *
 * The test runs over the lines that would RENDER, not over the bill. An act
 * that contributes no line is neither local nor touring here: an act with no
 * hometown claim and no prior date on record, and an entry naming an act the
 * bill cannot name, are both invisible to this group and so cannot turn it on.
 *
 * The city named is the one on the ENTRY, never the show's own. The backend
 * matches prior dates across a whole metro, so an entry can name a neighbouring
 * city, and naming the show's city would claim a date in a city the act did not
 * play.
 *
 * Names come from the BILL, so these lines and the heading above them cannot
 * disagree about what an act is called.
 */
export function billRecurrenceSegments(
  recurrence: ShowTimelineRecurrence[],
  artists: RecurrenceBillArtist[],
): RecurrenceSegment[] {
  const nameById = new Map(artists.map(artist => [artist.id, artist.name]))

  const clauses = recurrence.flatMap(entry => {
    const name = nameById.get(entry.artist_id)
    if (!name) return []
    if (entry.is_hometown) {
      return [
        { id: entry.artist_id, name, detail: 'hometown show', hometown: true },
      ]
    }
    if (!entry.last_played) return []
    // A room with no city on record leaves the line no place to name, so it
    // states what it still has: when, and which room.
    const city = entry.last_played.city?.trim()
    const when = lastPlayedLabel(entry.last_played)
    return [
      {
        id: entry.artist_id,
        name,
        detail: city ? `${city}, ${when}` : when,
        hometown: false,
      },
    ]
  })

  if (!clauses.some(clause => !clause.hometown)) return []
  return clauses.map(({ id, name, detail }) => ({ id, name, detail }))
}
