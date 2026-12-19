/**
 * The "Venues near you" home section's view model: which city it opens on,
 * which marks the map draws, where the camera opens, and the copy of the
 * card, the stack card, the list and the header.
 *
 * Pure (no React, no MapLibre) so every rule table-tests without WebGL, and a
 * leaf import so the section can ask what to render without pulling the map
 * library into the home page.
 */

import type { CityState } from '@/components/filters/CityFilters'
import { buildCitiesParam, cityKey, cityLabel } from '@/components/filters/cityParams'
import {
  CITY_VENUE_FETCH_LIMIT,
  formatNextShowDate,
  venueLocalityLabel,
  venuePinPointKey,
} from '@/features/scenes/cityView'
import { plural } from '@/features/scenes/sceneCalendar'
import { venuePinPosition } from '@/features/scenes/venuePinPosition'
import type { HomeShowCitySource } from '@/features/shows/hooks/useHomeShowCitySelection'
import type { VenueWithShowCount } from '@/features/venues/types'
import { type MiniAtlasBounds, miniAtlasBounds } from '@/features/venues/venueMiniAtlas'
import { haversineDistanceKm } from '@/lib/haversine'
import { UNTITLED_SHOW, showDisplayTitle } from '@/lib/utils/showDisplayTitle'

/**
 * The section's GET: the city's whole metro, with the rail's next-show
 * fields, at the Atlas city view's cap (the largest metro fits under it).
 */
export const NEARBY_VENUES_FETCH_LIMIT = CITY_VENUE_FETCH_LIMIT

/**
 * How far from a busy room its neighbourhood reaches when choosing where the
 * map opens. Wide enough to hold a downtown (Phoenix's six downtown rooms sit
 * within about 2 km of each other), narrow enough that the neighbourhood is
 * one part of a metro rather than all of it.
 */
export const BUSIEST_CLUSTER_RADIUS_KM = 3

/** The closest the opening view may zoom: a block or two, not a building. */
export const OPENING_MAX_ZOOM = 14

/** Acts named on a card's next-show line before "+N more". */
export const CARD_BILL_CAP = 3

/** Rows in the desktop list beside the map. */
export const NEARBY_VENUES_LIST_ROWS = 5

// ── City ──────────────────────────────────────────────────────────────────

/**
 * The city the home's city selection names for this section now: the first
 * of the cities it resolves (the viewer's favourites in stored order, else
 * their location, else the liveliest city; never the Shows section's pick,
 * which is that section's own state). One city, because a map of rooms is
 * one metro. Null when nothing resolved.
 */
export function initialVenueCity(
  effectiveCities: readonly CityState[],
): CityState | null {
  return effectiveCities[0] ?? null
}

/** A city whose map the section has shown, with the source that named it. */
export interface ShownVenueCity {
  city: CityState
  source: HomeShowCitySource
}

/** The city the section reads and names this render. */
export interface VenueCityChoice {
  city: CityState | null
  source: HomeShowCitySource
  /**
   * True while a later answer may still name or swap the city and no map is
   * held: the section stays in its one loading state and reads no rooms.
   */
  pending: boolean
}

/**
 * Which city the section reads and names, given the viewer's pick in this
 * section, the home's city selection, and the last city whose map it showed.
 *
 * A load goes loading to map, or loading to nothing, never through a second
 * loading state: until the selection settles the section reads no city, and
 * while a city's map is on screen (`shown`, see shownVenueCity) an unsettled
 * selection keeps that city and the source that named it, so the heading
 * holds too. A settled selection moves it on, and the viewer's own pick
 * always wins.
 */
export function chooseVenueCity({
  pickedCity,
  effectiveCities,
  source,
  isSettled,
  shown,
}: {
  pickedCity: CityState | null
  effectiveCities: readonly CityState[]
  source: HomeShowCitySource
  isSettled: boolean
  shown: ShownVenueCity | null
}): VenueCityChoice {
  if (pickedCity) return { city: pickedCity, source, pending: false }
  if (shown && !isSettled) return { ...shown, pending: false }
  return { city: initialVenueCity(effectiveCities), source, pending: !isSettled }
}

/**
 * What the section holds as `shown` after a render: the city whose map is on
 * screen, with the source that named it, or null when no map is (loading
 * another city, or nothing). Returns `current` itself when that already
 * matches, so the caller sets state only on a real change. Tracking exactly
 * what is on screen keeps the latch from bringing back a city the section has
 * already left.
 */
export function shownVenueCity(
  current: ShownVenueCity | null,
  onScreen: ShownVenueCity | null,
): ShownVenueCity | null {
  if (onScreen === null) return null
  const unchanged =
    current !== null &&
    cityKey(current.city) === cityKey(onScreen.city) &&
    current.source === onScreen.source
  return unchanged ? current : onScreen
}

/** What the section has of its city's rooms. */
export type NearbyVenuesRead =
  | { state: 'loading' }
  | { state: 'failed' }
  | { state: 'rooms'; venues: VenueWithShowCount[] }

/**
 * The section's view of its venues read.
 *
 * Rooms or an error the cache holds for a pending city are not that city's
 * yet, and placeholder rooms are another city's: both are loading. A failed
 * refetch keeps the rooms already read for the same city (React Query keeps
 * `data` and sets `isError`), so the viewer sees nothing change; only a read
 * that failed with no rooms at all is a failure.
 */
export function nearbyVenuesRead({
  pending,
  venues,
  isPlaceholderData,
  isError,
}: {
  pending: boolean
  venues: VenueWithShowCount[] | undefined
  isPlaceholderData: boolean
  isError: boolean
}): NearbyVenuesRead {
  if (pending || isPlaceholderData) return { state: 'loading' }
  if (venues) return { state: 'rooms', venues }
  if (isError) return { state: 'failed' }
  return { state: 'loading' }
}

/**
 * Whether the heading may claim the city is near the viewer: only when the
 * viewer chose it, follows it, or is in it. A city this section's own control
 * picked is the viewer's choice too.
 */
export function claimsProximity(
  source: HomeShowCitySource,
  pickedHere: boolean,
): boolean {
  if (pickedHere) return true
  return source === 'user' || source === 'favorites' || source === 'geo'
}

/** The section's heading. */
export function nearbyVenuesHeading(
  city: CityState | null,
  source: HomeShowCitySource,
  pickedHere: boolean,
): string {
  if (claimsProximity(source, pickedHere)) return 'Venues near you'
  if (city && source === 'liveliest') return `Venues in ${city.city}`
  // No city yet: the claim is held until one resolves.
  return 'Venues'
}

/** "Phoenix, AZ · 18 rooms · 9 with shows coming up", plus the guess note. */
export function nearbyVenuesSubline(
  city: CityState,
  roomCount: number,
  bookedCount: number,
  isGuessedCity: boolean,
): string {
  const parts = [cityLabel(city), plural(roomCount, 'room'), `${bookedCount} with shows coming up`]
  if (isGuessedCity) parts.push('the liveliest scene right now')
  return parts.join(' · ')
}

/** The venues directory for one city, as the Venues page spells its filter. */
export function venuesDirectoryHref(city: CityState): string {
  return `/venues?cities=${encodeURIComponent(buildCitiesParam([city]))}`
}

// ── Marks ─────────────────────────────────────────────────────────────────

/** One room on the map, at the position the privacy gate gave it. */
export interface PlacedRoom {
  venue: VenueWithShowCount
  lng: number
  lat: number
  /** A street geocode, or only the city centre (venuePinPosition). */
  atStreet: boolean
}

/** A dot for one room. Its id is the room's. */
export interface RoomMark {
  kind: 'room'
  id: number
  lng: number
  lat: number
  room: PlacedRoom
  upcoming: number
  /** The name drawn beside it; null for a quiet room, which carries none. */
  label: string | null
}

/**
 * One counted mark for rooms that share a point: the rooms placed only at
 * their city's centre (one mark per city, however many), or two or more
 * rooms at one street address. Its id is the negated lowest room id, so it
 * never collides with a room's and survives a refetch.
 */
export interface StackMark {
  kind: 'stack'
  id: number
  lng: number
  lat: number
  /** Busiest first. */
  rooms: PlacedRoom[]
  /** Every member sits at its city centre rather than at a street address. */
  atCityCentre: boolean
  upcoming: number
  /** The caption drawn by it; null when nothing in it is booked. */
  label: string | null
}

export type VenueMark = RoomMark | StackMark

function busiestFirst(a: PlacedRoom, b: PlacedRoom): number {
  return (
    b.venue.upcoming_show_count - a.venue.upcoming_show_count ||
    a.venue.name.localeCompare(b.venue.name) ||
    a.venue.id - b.venue.id
  )
}

/**
 * Every room the API returned that has a position, placed by
 * `venuePinPosition` and nothing else: a room the API served no street point
 * for sits at its city centre, never at a point derived from its address.
 */
export function placeRooms(
  venues: readonly VenueWithShowCount[],
): PlacedRoom[] {
  const placed: PlacedRoom[] = []
  for (const venue of venues) {
    const position = venuePinPosition(venue)
    if (!position) continue
    placed.push({
      venue,
      lng: position.lng,
      lat: position.lat,
      atStreet: position.precision === 'street',
    })
  }
  return placed
}

/**
 * The marks the map draws, in a stable order (first-seen point order).
 *
 * - A room alone at its street point is a dot.
 * - Rooms at their city's centre are one counted mark per city, even a lone
 *   one: a dot there would claim a street position the room does not have.
 * - Two or more rooms at one street point are one counted mark, as on the
 *   Atlas, so neither hides under the other.
 *
 * Labels: a booked room carries its name; a counted mark at a city centre is
 * captioned "N · city centre", and one at a street address carries its
 * busiest room's name, but only when something in it is booked, so quiet
 * marks stay unlabelled.
 */
export function venueMarks(rooms: readonly PlacedRoom[]): VenueMark[] {
  const groups = new Map<string, PlacedRoom[]>()
  for (const room of rooms) {
    const key = venuePinPointKey(room.lng, room.lat)
    const group = groups.get(key)
    if (group) group.push(room)
    else groups.set(key, [room])
  }

  const marks: VenueMark[] = []
  for (const group of groups.values()) {
    const upcoming = group.reduce((sum, r) => sum + r.venue.upcoming_show_count, 0)
    const atCityCentre = group.every((r) => !r.atStreet)
    if (group.length === 1 && !atCityCentre) {
      const room = group[0]
      marks.push({
        kind: 'room',
        id: room.venue.id,
        lng: room.lng,
        lat: room.lat,
        room,
        upcoming,
        label: upcoming > 0 ? room.venue.name : null,
      })
      continue
    }
    const sorted = [...group].sort(busiestFirst)
    let label: string | null = null
    if (upcoming > 0) {
      label = atCityCentre ? `${group.length} · city centre` : sorted[0].venue.name
    }
    marks.push({
      kind: 'stack',
      id: -Math.min(...group.map((r) => r.venue.id)),
      lng: group[0].lng,
      lat: group[0].lat,
      rooms: sorted,
      atCityCentre,
      upcoming,
      label,
    })
  }
  return marks
}

/** A south-west / north-east corner pair, in [lng, lat]. */
export type LngLatBounds = MiniAtlasBounds

/**
 * Where the map opens: the busiest cluster.
 *
 * Among street-placed rooms with upcoming shows, the one whose neighbourhood
 * (every street-placed room within BUSIEST_CLUSTER_RADIUS_KM of it, itself
 * included) holds the most upcoming shows in total wins; ties go to the
 * neighbourhood with more rooms, then to the lower room id. The view fits
 * every street-placed room in that neighbourhood, quiet ones included. With
 * no street-placed room booked, it fits every mark. Null with no marks.
 *
 * City-centre rooms take no part in choosing: a centroid is not where a room
 * is, so it cannot say where the shows are concentrated.
 */
export function openingBounds(
  rooms: readonly PlacedRoom[],
  radiusKm: number = BUSIEST_CLUSTER_RADIUS_KM,
): LngLatBounds | null {
  const street = rooms.filter((r) => r.atStreet)
  const seeds = street.filter((r) => r.venue.upcoming_show_count > 0)
  if (seeds.length === 0) return miniAtlasBounds(rooms)

  let best: { members: PlacedRoom[]; total: number; seedId: number } | null = null
  for (const seed of seeds) {
    const members = street.filter(
      (r) => haversineDistanceKm(seed.lat, seed.lng, r.lat, r.lng) <= radiusKm,
    )
    const total = members.reduce((sum, r) => sum + r.venue.upcoming_show_count, 0)
    const better =
      best === null ||
      total > best.total ||
      (total === best.total && members.length > best.members.length) ||
      (total === best.total &&
        members.length === best.members.length &&
        seed.venue.id < best.seedId)
    if (better) best = { members, total, seedId: seed.venue.id }
  }
  return miniAtlasBounds(best!.members)
}

// ── Card copy ─────────────────────────────────────────────────────────────

/** A room's count where rooms are listed together: "12 upcoming", or "Nothing booked". */
function roomCountLabel(upcoming: number): string {
  return upcoming > 0 ? `${upcoming} upcoming` : 'Nothing booked'
}

/** A room's page; by id when the room has no slug, as the Atlas panel does. */
function venueHref(venue: VenueWithShowCount): string {
  return `/venues/${venue.slug || venue.id}`
}

/** What a mark is called: its room's name, or its counted mark's title. */
export function markTitle(mark: VenueMark): string {
  return mark.kind === 'room' ? mark.room.venue.name : stackCardCopy(mark).title
}

/** The card for one room. */
export interface RoomCardCopy {
  name: string
  href: string
  /** "Next: Tue, Dec 15 · Venna"; null for a quiet room. */
  next: string | null
  /** "64 shows coming up"; null for a quiet room. */
  count: string | null
  /** "Nothing booked right now" for a quiet room, else null. */
  quiet: string | null
}

/**
 * The next show's line: its date, then its bill (acts capped at
 * CARD_BILL_CAP, then "+N more"). A show is named by its bill, never by an
 * empty title; with neither title nor acts, the date stands alone.
 */
export function nextShowLine(venue: VenueWithShowCount): string | null {
  const date = formatNextShowDate(venue.next_show_date)
  if (!date) return null
  const bill = showDisplayTitle(venue.next_show_title, venue.next_show_artists, {
    cap: CARD_BILL_CAP,
  })
  return bill === UNTITLED_SHOW ? `Next: ${date}` : `Next: ${date} · ${bill}`
}

export function roomCardCopy(venue: VenueWithShowCount): RoomCardCopy {
  const href = venueHref(venue)
  const upcoming = venue.upcoming_show_count
  if (upcoming <= 0) {
    return { name: venue.name, href, next: null, count: null, quiet: 'Nothing booked right now' }
  }
  return {
    name: venue.name,
    href,
    next: nextShowLine(venue),
    count: `${plural(upcoming, 'show')} coming up`,
    quiet: null,
  }
}

/** The card for a counted mark. */
export interface StackCardCopy {
  title: string
  /** Why the rooms share a point; only a city-centre stack needs saying. */
  note: string | null
  rows: {
    id: number
    name: string
    href: string
    /** "Next: Thu, Dec 17" under the name, for a booked room. */
    next: string | null
    /** "12 upcoming", or "Nothing booked". */
    count: string
  }[]
}

export function stackCardCopy(stack: StackMark): StackCardCopy {
  const n = stack.rooms.length
  const city = stack.rooms[0].venue.city
  return {
    title: stack.atCityCentre
      ? `${plural(n, 'room')} at the ${city} city centre`
      : `${n} rooms at this address`,
    note: stack.atCityCentre
      ? n === 1
        ? 'No street position on file, so it sits at the city centre.'
        : 'No street position on file, so they sit at the city centre.'
      : null,
    rows: stack.rooms.map(({ venue }) => {
      const date = formatNextShowDate(venue.next_show_date)
      return {
        id: venue.id,
        name: venue.name,
        href: venueHref(venue),
        next: venue.upcoming_show_count > 0 && date ? `Next: ${date}` : null,
        count: roomCountLabel(venue.upcoming_show_count),
      }
    }),
  }
}

// ── Desktop list ──────────────────────────────────────────────────────────

export interface ListRow {
  id: number
  name: string
  href: string
  /** "Tempe · Next: Tue, Dec 15": the city only when it is not the section's. */
  meta: string
  count: string
  /** The mark that draws this room (a room's own id, or its stack's). */
  markId: number
}

/**
 * The busiest booked rooms, at most NEARBY_VENUES_LIST_ROWS, busiest first.
 * A row names its city only when the room is outside the section's city,
 * as the Atlas rail does.
 */
export function busiestRooms(
  marks: readonly VenueMark[],
  city: CityState,
  limit: number = NEARBY_VENUES_LIST_ROWS,
): ListRow[] {
  const entries: { room: PlacedRoom; markId: number }[] = []
  for (const mark of marks) {
    if (mark.kind === 'room') entries.push({ room: mark.room, markId: mark.id })
    else for (const room of mark.rooms) entries.push({ room, markId: mark.id })
  }
  return entries
    .filter((e) => e.room.venue.upcoming_show_count > 0)
    .sort((a, b) => busiestFirst(a.room, b.room))
    .slice(0, limit)
    .map(({ room: { venue }, markId }) => {
      const locality = venueLocalityLabel(venue, city.city)
      const date = formatNextShowDate(venue.next_show_date)
      const next = date ? `Next: ${date}` : ''
      return {
        id: venue.id,
        name: venue.name,
        href: venueHref(venue),
        meta: [locality, next].filter(Boolean).join(' · '),
        count: `${venue.upcoming_show_count} upcoming`,
        markId,
      }
    })
}

/**
 * What a screen reader hears in place of the map. It counts what the map
 * draws; when the area holds rooms the map cannot place, it names both counts,
 * since the list behind the button holds every room.
 */
export function nearbyVenuesMapSummary(
  placedCount: number,
  roomCount: number,
  city: CityState,
): string {
  const drawn =
    placedCount === roomCount
      ? plural(placedCount, 'room')
      : `${placedCount} of the ${plural(roomCount, 'room')}`
  return `Map of ${drawn} in the ${cityLabel(city)} area. The button after the map lists every room.`
}

/** The button that opens the list of every room, the unplaced ones included. */
export function allRoomsToggleLabel(roomCount: number): string {
  return roomCount === 1
    ? 'List the 1 room in this area'
    : `List all ${roomCount} rooms in this area`
}

/** The accessible name of the opened list of every room. */
export function allRoomsListLabel(city: CityState): string {
  return `Rooms in the ${cityLabel(city)} area`
}

// ── The full list ─────────────────────────────────────────────────────────

/** One room in the list of every room the section holds. */
export interface AllRoomsRow {
  id: number
  name: string
  href: string
  /** The room's city when it is not the section's; '' otherwise. */
  locality: string
  /** "12 upcoming", or "Nothing booked". */
  count: string
}

/**
 * Every room the section read, the whole metro and not only what the map can
 * place, busiest first: the route to each room for a reader who cannot use
 * the map.
 */
export function allRoomRows(
  venues: readonly VenueWithShowCount[],
  city: CityState,
): AllRoomsRow[] {
  return [...venues]
    .sort(
      (a, b) =>
        b.upcoming_show_count - a.upcoming_show_count ||
        a.name.localeCompare(b.name) ||
        a.id - b.id,
    )
    .map((venue) => ({
      id: venue.id,
      name: venue.name,
      href: venueHref(venue),
      locality: venueLocalityLabel(venue, city.city),
      count: roomCountLabel(venue.upcoming_show_count),
    }))
}
