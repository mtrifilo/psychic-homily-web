import { formatLocation, LOCATION_UNKNOWN } from '@/lib/formatLocation'
import { entityHref } from '@/lib/entity-slug'
import { googleMapsSearchUrl } from '@/lib/maps'
import type { TicketOffer } from '@/lib/tickets/ticketVendors'
import { showTimingInput } from '../utils'
import { startTimeFactSegment } from './showStatusStripeCopy'
import type { ShowResponse, VenueResponse } from '../types'

/**
 * The layout rules of the show page header, kept apart from its components so
 * each can be tested as a table without a DOM.
 *
 * The header reads in one order at every width: information first (the bill,
 * when and where, what it costs), then actions in two labelled rows, then
 * history. A rule here decides which parts the header lays out and in what
 * order; a control may still refuse on its own terms beside the thing it
 * governs (the calendar verb on a past show, Share without a way to share).
 */

/**
 * The show's venue-local start time in the page's one clock register (`8PM`),
 * or null when the page will not print one.
 *
 * The status stripe prints a date alone for the common show with no announced
 * doors or music, so this is then the only clock on the page. It renders
 * through the stripe's own register and refusal rules
 * ({@link startTimeFactSegment}): a venue whose timezone is a guess gets no
 * confidently wrong hour here either.
 */
export function showStartTime(show: ShowResponse): string | null {
  const timing = showTimingInput(show)
  return startTimeFactSegment({
    eventDate: show.event_date,
    state: timing.state,
    timezone: timing.timezone,
  })
}

/** The lead line under the bill: `8PM at Last Exit Live`, or either half. */
export interface ShowLeadLine {
  startTime: string | null
  /** The venue the line names, present only when it has a name to print. */
  venue: VenueResponse | null
}

/**
 * The lead line's parts, or null when it has nothing to say.
 *
 * Four forms: time and venue, the venue alone (no hour the page will print),
 * the time alone (no venue, or a venue with a blank name), and no line at all.
 * A blank venue name is a modelled case in this codebase; the line drops it
 * rather than printing `8PM at` with nothing after it.
 */
export function showLeadLine(show: ShowResponse): ShowLeadLine | null {
  const startTime = showStartTime(show)
  const firstVenue = show.venues[0]
  const venue = firstVenue?.name.trim() ? firstVenue : null
  if (!startTime && !venue) return null
  return { startTime, venue }
}

/** The address line under the lead line, as the two slots it prints. */
export interface VenueAddressParts {
  address: string | null
  /**
   * What follows the address: `Phoenix, AZ`, the state alone when the address
   * already ends with the city, or null when it ends with both or there is
   * nothing to add.
   */
  cityState: string | null
}

/**
 * Lower case, with every run of commas, periods and spaces folded to one
 * space, then a trailing US country name and a trailing US ZIP removed, so
 * `St. Louis, MO 63101, USA` and `st louis mo` compare equal. Only for
 * comparing; never printed.
 */
function comparablePlace(text: string): string {
  return withoutZip(foldPlace(text))
}

/**
 * The comparison fold before the ZIP is removed: lower case, dotted
 * abbreviations joined (`D.C.` and `dc`, `U.S.A.` and `usa` compare equal),
 * commas, periods and spaces folded to one space, a trailing US country name
 * removed.
 */
function foldPlace(text: string): string {
  return text
    .toLowerCase()
    .replace(/\b([a-z])\.(?=[a-z]\b)/g, '$1')
    .replace(/[\s,.]+/g, ' ')
    .trim()
    .replace(/ (usa|us|united states)$/, '')
}

function withoutZip(folded: string): string {
  return folded.replace(/ \d{5}(-\d{4})?$/, '')
}

/**
 * Whether `address` ends with `place` on a word boundary, after both are made
 * comparable. A suffix, not a substring: `Mesa, AZ` inside `100 Mesa, AZ Rd`
 * is part of a street, not the place.
 */
function addressEndsWith(address: string, place: string): boolean {
  const comparableAddress = comparablePlace(address)
  const comparableTail = comparablePlace(place)
  if (!comparableTail) return false
  return (
    comparableAddress === comparableTail ||
    comparableAddress.endsWith(` ${comparableTail}`)
  )
}

/**
 * `Phoenix, AZ`, or null when the venue has neither.
 *
 * Composed INTO a line, so the location helper's stand-alone placeholder is
 * recognised and dropped: "1357 N Elston Ave, Location Unknown" states
 * something this line was not asked to state.
 */
function venueCityState(venue: VenueResponse): string | null {
  const formatted = formatLocation({ city: venue.city, state: venue.state })
  return formatted === LOCATION_UNKNOWN ? null : formatted
}

/**
 * The venue's address line, printing the city and state once, or null when
 * there is nothing to print.
 *
 * Ingested addresses often carry the whole postal line, and appending the
 * city and state to one printed `717 S Central Ave, Phoenix, AZ 85003,
 * Phoenix, AZ`. So: an address that already ends with the city and state
 * (a ZIP or a US country name after them allowed) gets nothing appended; one
 * that ends with the city alone gets the state only, unless a ZIP follows
 * the city; any other gets both.
 *
 * The address is trimmed once: the API can hand back a whitespace-only value,
 * which would otherwise pass a truthiness check and print a stray comma. An
 * unverified venue's street address arrives redacted server-side, and the line
 * then says less.
 */
export function venueAddressParts(
  venue: VenueResponse
): VenueAddressParts | null {
  const address = venue.address?.trim() || null
  const cityState = venueCityState(venue)
  if (!address && !cityState) return null
  if (!address || !cityState) return { address, cityState }
  if (addressEndsWith(address, cityState)) {
    return { address, cityState: null }
  }
  const city = venue.city?.trim()
  if (city && addressEndsWith(address, city)) {
    // The state goes after the city only when no ZIP follows the city: a ZIP
    // closes the postal line, and `Phoenix 85003, AZ` is the wrong order, so
    // that address is printed as stored (the state is then not named).
    const endsWithZip = withoutZip(foldPlace(address)) !== foldPlace(address)
    return { address, cityState: endsWithZip ? null : venue.state?.trim() || null }
  }
  return { address, cityState }
}

/**
 * The Google Maps search for a venue, or null when the page must not offer
 * directions.
 *
 * VERIFIED venues only. The venue's own page refuses to map an unverified
 * venue at all (city/state text, no directions, no embed) because a
 * name + city map search narrows a house show to a door; server-side address
 * redaction is only half that policy, and this affordance is the other half.
 * Two surfaces, one rule. Also requires something to actually search for:
 * blank venue names are a modelled case, and a [Directions] bracket pointing
 * at an empty maps query is a dead verb.
 */
export function venueDirectionsUrl(venue: VenueResponse): string | null {
  if (!venue.verified) return null
  const address = venue.address?.trim()
  const hasLocatableQuery = Boolean(
    venue.name.trim() || address || venueCityState(venue)
  )
  if (!hasLocatableQuery) return null
  return googleMapsSearchUrl({
    name: venue.name,
    address,
    city: venue.city,
    state: venue.state,
  })
}

/** The venue's scene page as a `More shows in {city}` link, or null. */
export interface ShowSceneLink {
  href: string
  city: string
}

/**
 * `show.scene` belongs to `venues[0]`, the venue the header names, so the
 * link is the venue's own scene. Null without a scene or a usable slug.
 */
export function showSceneLink(show: ShowResponse): ShowSceneLink | null {
  const href = entityHref('/scenes', show.scene?.slug)
  if (!show.scene || !href) return null
  return { href, city: show.scene.city }
}

/** Which of the two labelled history groups render. */
export interface ShowHistoryGroups {
  onThisTour: boolean
  lastTimeHere: boolean
}

/**
 * A label hides with its content: ON THIS TOUR only when the headliner has a
 * date on either side of this one, LAST TIME HERE only when the last-played
 * line has a line to print. Both are false while the archive read is in
 * flight, so neither label paints ahead of what it labels.
 *
 * The header reads this before rendering either group, to place the scene
 * link and to drop the history block's spacing when both are absent. It
 * hands each group the same inputs it judged here (the neighbours, the
 * lines), so a group cannot render where this says it is absent.
 */
export function showHistoryGroups({
  hasPreviousOrNext,
  recurrenceLineCount,
}: {
  hasPreviousOrNext: boolean
  recurrenceLineCount: number
}): ShowHistoryGroups {
  return {
    onThisTour: hasPreviousOrNext,
    lastTimeHere: recurrenceLineCount > 0,
  }
}

/** The verbs of the THIS SHOW row, in the order they render. */
export type ShowActionId = 'buy' | 'save' | 'calendar' | 'collection' | 'share'

/** The verbs of THE VENUE row, in the order they render. */
export type VenueActionId = 'directions' | 'follow' | 'more-at' | 'scene'

export interface ShowActionRows {
  show: ShowActionId[]
  /** Empty for a venue-less show, which hides the row and its label. */
  venue: VenueActionId[]
}

/**
 * Which verb goes in which row.
 *
 * THIS SHOW: Buy Tickets first when there is a link the page may render, then
 * Save, Add to calendar, Add to collection, Share. `buy` reads the offer's
 * `linked`, not its presence: an unpaid referral withholds the anchor and the
 * status line names the vendor instead. The calendar and share verbs are
 * listed whenever the row renders; each refuses on its own terms (a past show,
 * a browser with no way to share) beside the thing it governs, so a refusal
 * added here would apply to this mount alone.
 *
 * THE VENUE: Directions, Follow venue, More at {venue}, then the venue's scene
 * when the history below has no LAST TIME HERE group to carry it. The scene
 * link closes that group when the group renders; without it, the link is the
 * venue row's last item, so it is on the page for every show the archive
 * knows nothing about, and on it exactly once.
 *
 * `More at {venue}` needs a name to say as well as a slug to link: a blank
 * venue name is a modelled case, and `More at →` names nothing.
 */
export function showActionRows({
  show,
  offer,
  sceneInHistory,
}: {
  show: ShowResponse
  offer: TicketOffer | null
  sceneInHistory: boolean
}): ShowActionRows {
  const showRow: ShowActionId[] = [
    ...(offer?.linked ? (['buy'] as const) : []),
    'save',
    'calendar',
    'collection',
    'share',
  ]
  const venue = show.venues[0]
  if (!venue) return { show: showRow, venue: [] }

  const venueRow: VenueActionId[] = []
  if (venueDirectionsUrl(venue)) venueRow.push('directions')
  venueRow.push('follow')
  if (venue.name.trim() && entityHref('/venues', venue.slug)) {
    venueRow.push('more-at')
  }
  if (!sceneInHistory && showSceneLink(show)) venueRow.push('scene')
  return { show: showRow, venue: venueRow }
}

/**
 * Whether the header has a right column at all: only when there is a flyer
 * or a player to put in it. With neither, the details take the full width
 * rather than sharing it with an empty column.
 */
export function showHeaderHasAside({
  hasFlyer,
  hasPlayers,
}: {
  hasFlyer: boolean
  hasPlayers: boolean
}): boolean {
  return hasFlyer || hasPlayers
}
