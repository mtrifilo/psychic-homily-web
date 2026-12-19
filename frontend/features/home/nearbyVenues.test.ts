import { describe, it, expect } from 'vitest'
import type { VenueWithShowCount } from '@/features/venues/types'
import { venueFixture } from '@/test/venueFixture'
import {
  BUSIEST_CLUSTER_RADIUS_KM,
  allRoomRows,
  allRoomsListLabel,
  allRoomsToggleLabel,
  NEARBY_VENUES_LIST_ROWS,
  busiestRooms,
  chooseVenueCity,
  claimsProximity,
  initialVenueCity,
  nearbyVenuesHeading,
  nearbyVenuesMapSummary,
  nearbyVenuesRead,
  nearbyVenuesSubline,
  shownVenueCity,
  nextShowLine,
  openingBounds,
  placeRooms,
  roomCardCopy,
  stackCardCopy,
  venueMarks,
  venuesDirectoryHref,
  type StackMark,
} from './nearbyVenues'

const PHOENIX = { city: 'Phoenix', state: 'AZ' }
const PHOENIX_CENTRE = { latitude: 33.4484, longitude: -112.074 }
const MESA_CENTRE = { latitude: 33.4152, longitude: -111.8315 }

let nextId = 1
function room(overrides: Partial<VenueWithShowCount> = {}): VenueWithShowCount {
  return venueFixture(overrides.id ?? nextId++, overrides)
}

/** A room the API served a street position for. */
function streetRoom(lat: number, lng: number, overrides: Partial<VenueWithShowCount> = {}) {
  return room({ street_latitude: lat, street_longitude: lng, ...overrides })
}
/** One kilometre of longitude at Phoenix's latitude, in degrees. */
const KM_LNG = 1 / (111.32 * Math.cos((33.45 * Math.PI) / 180))

describe('initialVenueCity', () => {
  it.each([
    ['no city resolved', [], null],
    ['one city', [PHOENIX], PHOENIX],
    ['several favourites: the first in stored order', [{ city: 'Tucson', state: 'AZ' }, PHOENIX], { city: 'Tucson', state: 'AZ' }],
  ] as const)('%s', (_name, cities, expected) => {
    expect(initialVenueCity(cities)).toEqual(expected)
  })
})

describe('chooseVenueCity', () => {
  const TUCSON = { city: 'Tucson', state: 'AZ' }
  const MESA = { city: 'Mesa', state: 'AZ' }
  const shownPhoenix = { city: PHOENIX, source: 'favorites' } as const
  type Case = [
    name: string,
    input: Parameters<typeof chooseVenueCity>[0],
    expected: ReturnType<typeof chooseVenueCity>,
  ]
  it.each<Case>([
    [
      'first load, unsettled: pending, reading no city yet',
      { pickedCity: null, effectiveCities: [PHOENIX], source: 'liveliest', isSettled: false, shown: null },
      { city: PHOENIX, source: 'liveliest', pending: true },
    ],
    [
      'first load, settled',
      { pickedCity: null, effectiveCities: [PHOENIX], source: 'favorites', isSettled: true, shown: null },
      { city: PHOENIX, source: 'favorites', pending: false },
    ],
    [
      'first load, settled on no city',
      { pickedCity: null, effectiveCities: [], source: 'none', isSettled: true, shown: null },
      { city: null, source: 'none', pending: false },
    ],
    [
      'shown, then unsettled on no city (favorites cleared, geo pending): keeps the shown city and its source',
      { pickedCity: null, effectiveCities: [], source: 'none', isSettled: false, shown: shownPhoenix },
      { city: PHOENIX, source: 'favorites', pending: false },
    ],
    [
      'shown, then unsettled on another city: keeps the shown city',
      { pickedCity: null, effectiveCities: [TUCSON], source: 'liveliest', isSettled: false, shown: shownPhoenix },
      { city: PHOENIX, source: 'favorites', pending: false },
    ],
    [
      'shown, then settled on the same city: the settled source',
      { pickedCity: null, effectiveCities: [PHOENIX], source: 'geo', isSettled: true, shown: shownPhoenix },
      { city: PHOENIX, source: 'geo', pending: false },
    ],
    [
      'shown, then settled on another city: moves on, not pending',
      { pickedCity: null, effectiveCities: [TUCSON], source: 'geo', isSettled: true, shown: shownPhoenix },
      { city: TUCSON, source: 'geo', pending: false },
    ],
    [
      'shown, then settled on no city: no city, as on a first load',
      { pickedCity: null, effectiveCities: [], source: 'none', isSettled: true, shown: shownPhoenix },
      { city: null, source: 'none', pending: false },
    ],
    [
      'a pick here wins over an unsettled selection and a shown city',
      { pickedCity: MESA, effectiveCities: [TUCSON], source: 'liveliest', isSettled: false, shown: shownPhoenix },
      { city: MESA, source: 'liveliest', pending: false },
    ],
  ])('%s', (_name, input, expected) => {
    expect(chooseVenueCity(input)).toEqual(expected)
  })
})

describe('shownVenueCity', () => {
  const shownPhoenix = { city: PHOENIX, source: 'favorites' } as const
  it.each([
    ['nothing on screen, nothing held', null, null, null],
    ['a map arrives', null, shownPhoenix, shownPhoenix],
    ['the map leaves (another city loading, or nothing)', shownPhoenix, null, null],
    ['another city’s map', shownPhoenix, { city: { city: 'Tucson', state: 'AZ' }, source: 'geo' }, { city: { city: 'Tucson', state: 'AZ' }, source: 'geo' }],
    ['the same city, named by another source', shownPhoenix, { city: PHOENIX, source: 'geo' }, { city: PHOENIX, source: 'geo' }],
  ] as const)('%s', (_name, current, onScreen, expected) => {
    expect(shownVenueCity(current, onScreen)).toEqual(expected)
  })

  it('returns the held value itself when nothing changed, so the caller sets no state', () => {
    // A distinct object for the same city: equal by key, not by identity.
    expect(shownVenueCity(shownPhoenix, { city: { ...PHOENIX }, source: 'favorites' })).toBe(shownPhoenix)
  })
})

describe('nearbyVenuesRead', () => {
  const venues = [room({ name: 'Crescent Ballroom' })]
  type Case = [
    name: string,
    input: Parameters<typeof nearbyVenuesRead>[0],
    expected: ReturnType<typeof nearbyVenuesRead>,
  ]
  it.each<Case>([
    ['in flight', { pending: false, venues: undefined, isPlaceholderData: false, isError: false }, { state: 'loading' }],
    ['the rooms', { pending: false, venues, isPlaceholderData: false, isError: false }, { state: 'rooms', venues }],
    [
      'a failed refetch keeps the rooms already read',
      { pending: false, venues, isPlaceholderData: false, isError: true },
      { state: 'rooms', venues },
    ],
    ['a first read that failed', { pending: false, venues: undefined, isPlaceholderData: false, isError: true }, { state: 'failed' }],
    ['another city’s rooms, kept as a placeholder', { pending: false, venues, isPlaceholderData: true, isError: false }, { state: 'loading' }],
    ['rooms the cache holds for a pending city', { pending: true, venues, isPlaceholderData: false, isError: false }, { state: 'loading' }],
    ['an error the cache holds for a pending city', { pending: true, venues: undefined, isPlaceholderData: false, isError: true }, { state: 'loading' }],
  ])('%s', (_name, input, expected) => {
    expect(nearbyVenuesRead(input)).toEqual(expected)
  })
})

describe('heading', () => {
  it.each([
    ['user', false, true],
    ['favorites', false, true],
    ['geo', false, true],
    ['liveliest', false, false],
    ['none', false, false],
    ['liveliest', true, true],
  ] as const)('source %s, picked here %s: claims proximity %s', (source, picked, expected) => {
    expect(claimsProximity(source, picked)).toBe(expected)
  })

  it.each([
    [PHOENIX, 'favorites', false, 'Venues near you'],
    [PHOENIX, 'geo', false, 'Venues near you'],
    [PHOENIX, 'liveliest', false, 'Venues in Phoenix'],
    [PHOENIX, 'liveliest', true, 'Venues near you'],
    [null, 'none', false, 'Venues'],
  ] as const)('%o from %s (picked %s) reads %s', (city, source, picked, expected) => {
    expect(nearbyVenuesHeading(city, source, picked)).toBe(expected)
  })
})

describe('nearbyVenuesSubline', () => {
  it.each([
    [18, 9, false, 'Phoenix, AZ · 18 rooms · 9 with shows coming up'],
    [1, 0, false, 'Phoenix, AZ · 1 room · 0 with shows coming up'],
    [18, 9, true, 'Phoenix, AZ · 18 rooms · 9 with shows coming up · the liveliest scene right now'],
  ])('%i rooms, %i booked, guessed %s', (rooms, booked, guessed, expected) => {
    expect(nearbyVenuesSubline(PHOENIX, rooms, booked, guessed)).toBe(expected)
  })
})

describe('venuesDirectoryHref', () => {
  it('filters the Venues page to the one city', () => {
    expect(venuesDirectoryHref({ city: 'Los Angeles', state: 'CA' })).toBe(
      '/venues?cities=Los%20Angeles%2CCA',
    )
  })
})

describe('placeRooms', () => {
  it('places a room only where the privacy gate puts it', () => {
    const street = streetRoom(33.45, -112.07)
    const centroid = room()
    const nowhere = room({ latitude: undefined, longitude: undefined })
    const placed = placeRooms([street, centroid, nowhere])
    expect(placed.map((p) => [p.venue.id, p.atStreet, p.lat])).toEqual([
      [street.id, true, 33.45],
      [centroid.id, false, PHOENIX_CENTRE.latitude],
    ])
  })
})

describe('venueMarks', () => {
  it('draws a lone street room as a dot, named only when booked', () => {
    const booked = streetRoom(33.45, -112.07, { name: 'Crescent Ballroom', upcoming_show_count: 64 })
    const quiet = streetRoom(33.5, -112.1, { name: 'Linger Longer Lounge' })
    const [a, b] = venueMarks(placeRooms([booked, quiet]))
    expect(a).toMatchObject({ kind: 'room', id: booked.id, label: 'Crescent Ballroom', upcoming: 64 })
    expect(b).toMatchObject({ kind: 'room', id: quiet.id, label: null, upcoming: 0 })
  })

  it('counts every city-centre room of a city in one mark, a lone one included', () => {
    const lastExit = room({ name: 'Last Exit Live', upcoming_show_count: 12 })
    const mesaA = room({ name: 'Mesa Arts Center', city: 'Mesa', ...MESA_CENTRE })
    const mesaB = room({ name: 'The Rock', city: 'Mesa', ...MESA_CENTRE })
    const marks = venueMarks(placeRooms([lastExit, mesaA, mesaB]))
    expect(marks).toHaveLength(2)
    expect(marks[0]).toMatchObject({ kind: 'stack', atCityCentre: true, label: '1 · city centre' })
    expect(marks[1]).toMatchObject({ kind: 'stack', atCityCentre: true, label: null, upcoming: 0 })
    expect((marks[1] as StackMark).rooms).toHaveLength(2)
  })

  it('counts two rooms at one street address in one mark, named for the busier', () => {
    const theatre = streetRoom(33.41, -111.83, { name: 'The Nile Theater', upcoming_show_count: 36 })
    const underground = streetRoom(33.41, -111.83, { name: 'The Nile Underground', upcoming_show_count: 15 })
    const [mark] = venueMarks(placeRooms([underground, theatre]))
    expect(mark).toMatchObject({
      kind: 'stack',
      atCityCentre: false,
      label: 'The Nile Theater',
      upcoming: 51,
      id: -Math.min(theatre.id, underground.id),
    })
    expect((mark as StackMark).rooms.map((r) => r.venue.name)).toEqual([
      'The Nile Theater',
      'The Nile Underground',
    ])
  })
})

describe('openingBounds', () => {
  const base = { lat: 33.45, lng: -112.07 }

  it('fits the neighbourhood holding the most shows, quiet rooms in it included', () => {
    const downtownA = streetRoom(base.lat, base.lng, { upcoming_show_count: 64 })
    const downtownB = streetRoom(base.lat, base.lng + 1 * KM_LNG, { upcoming_show_count: 52 })
    const downtownQuiet = streetRoom(base.lat, base.lng + 2 * KM_LNG)
    // 20 km east: busier than any one downtown room, quieter than downtown.
    const tempe = streetRoom(base.lat, base.lng + 20 * KM_LNG, { upcoming_show_count: 100 })
    const bounds = openingBounds(placeRooms([tempe, downtownA, downtownB, downtownQuiet]))
    expect(bounds).toEqual([
      [base.lng, base.lat],
      [base.lng + 2 * KM_LNG, base.lat],
    ])
  })

  it('reaches exactly the named radius', () => {
    const seed = streetRoom(base.lat, base.lng, { upcoming_show_count: 10 })
    const inside = streetRoom(base.lat, base.lng + (BUSIEST_CLUSTER_RADIUS_KM - 0.1) * KM_LNG)
    const outside = streetRoom(base.lat, base.lng + (BUSIEST_CLUSTER_RADIUS_KM + 0.1) * KM_LNG)
    const bounds = openingBounds(placeRooms([seed, inside, outside]))!
    expect(bounds[1][0]).toBeCloseTo(inside.street_longitude as number, 6)
  })

  it('breaks a tie in shows by more rooms, then by the lower id', () => {
    const lone = streetRoom(base.lat, base.lng, { id: 900, upcoming_show_count: 10 })
    const pairA = streetRoom(base.lat, base.lng + 20 * KM_LNG, { id: 901, upcoming_show_count: 10 })
    const pairQuiet = streetRoom(base.lat, base.lng + 21 * KM_LNG, { id: 902 })
    const bounds = openingBounds(placeRooms([lone, pairA, pairQuiet]))!
    expect(bounds[0][0]).toBeCloseTo(pairA.street_longitude as number, 6)

    const lowId = streetRoom(base.lat, base.lng, { id: 950, upcoming_show_count: 5 })
    const highId = streetRoom(base.lat, base.lng + 20 * KM_LNG, { id: 951, upcoming_show_count: 5 })
    expect(openingBounds(placeRooms([highId, lowId]))![0][0]).toBeCloseTo(base.lng, 6)
  })

  it('takes no seed or member from a city-centre room', () => {
    const centreBusy = room({ upcoming_show_count: 500, ...MESA_CENTRE })
    const street = streetRoom(base.lat, base.lng, { upcoming_show_count: 1 })
    expect(openingBounds(placeRooms([centreBusy, street]))).toEqual([
      [base.lng, base.lat],
      [base.lng, base.lat],
    ])
  })

  it('fits every mark when no street-placed room is booked', () => {
    const quietStreet = streetRoom(base.lat, base.lng)
    const centre = room({ upcoming_show_count: 3, ...MESA_CENTRE })
    expect(openingBounds(placeRooms([quietStreet, centre]))).toEqual([
      [base.lng, MESA_CENTRE.latitude],
      [MESA_CENTRE.longitude, base.lat],
    ])
  })

  it('has nothing to fit with no rooms', () => {
    expect(openingBounds([])).toBeNull()
  })
})

describe('room card copy', () => {
  it.each([
    [
      'a bill longer than three acts',
      { next_show_artists: ['Beartooth', 'Don Broco', 'Magnolia Park', 'Windwaker'] },
      'Next: Wed, Dec 16 · Beartooth, Don Broco, Magnolia Park +1 more',
    ],
    ['one act', { next_show_artists: ['Venna'] }, 'Next: Wed, Dec 16 · Venna'],
    ['a real title', { next_show_title: 'Holiday Bash', next_show_artists: ['Venna'] }, 'Next: Wed, Dec 16 · Holiday Bash'],
    ['no title and no acts', { next_show_artists: [] }, 'Next: Wed, Dec 16'],
  ])('%s', (_name, overrides, expected) => {
    expect(
      nextShowLine(room({ upcoming_show_count: 3, next_show_date: '2026-12-16', ...overrides })),
    ).toBe(expected)
  })

  it('reads a booked room', () => {
    const venue = room({
      name: 'Crescent Ballroom',
      slug: 'crescent-ballroom-phoenix-az',
      upcoming_show_count: 64,
      next_show_date: '2026-12-15',
      next_show_artists: ['Venna'],
    })
    expect(roomCardCopy(venue)).toEqual({
      name: 'Crescent Ballroom',
      href: '/venues/crescent-ballroom-phoenix-az',
      next: 'Next: Tue, Dec 15 · Venna',
      count: '64 shows coming up',
      quiet: null,
    })
  })

  it('counts one show in the singular', () => {
    expect(roomCardCopy(room({ upcoming_show_count: 1 })).count).toBe('1 show coming up')
  })

  it('says a quiet room has nothing booked, and offers only its page', () => {
    expect(roomCardCopy(room({ upcoming_show_count: 0 }))).toMatchObject({
      next: null,
      count: null,
      quiet: 'Nothing booked right now',
    })
  })
})

describe('stack card copy', () => {
  it('names a city-centre stack and why it sits there', () => {
    const [mark] = venueMarks(
      placeRooms([
        room({ name: 'Mesa Arts Center', city: 'Mesa', ...MESA_CENTRE }),
        room({ name: 'The Rock', city: 'Mesa', ...MESA_CENTRE, upcoming_show_count: 12, next_show_date: '2026-12-17' }),
      ]),
    )
    const copy = stackCardCopy(mark as StackMark)
    expect(copy.title).toBe('2 rooms at the Mesa city centre')
    expect(copy.note).toBe('No street position on file, so they sit at the city centre.')
    expect(copy.rows.map((r) => [r.name, r.next, r.count])).toEqual([
      ['The Rock', 'Next: Thu, Dec 17', '12 upcoming'],
      ['Mesa Arts Center', null, 'Nothing booked'],
    ])
  })

  it('names a lone city-centre room in the singular', () => {
    const [mark] = venueMarks(placeRooms([room({ name: 'Last Exit Live' })]))
    const copy = stackCardCopy(mark as StackMark)
    expect(copy.title).toBe('1 room at the Phoenix city centre')
    expect(copy.note).toBe('No street position on file, so it sits at the city centre.')
  })

  it('names a same-address stack without a note', () => {
    const [mark] = venueMarks(
      placeRooms([streetRoom(33.41, -111.83), streetRoom(33.41, -111.83)]),
    )
    expect(stackCardCopy(mark as StackMark)).toMatchObject({
      title: '2 rooms at this address',
      note: null,
    })
  })
})

describe('busiestRooms', () => {
  it('lists the busiest booked rooms, naming a city only outside the section city', () => {
    const venues = [
      streetRoom(33.45, -112.07, { name: 'Crescent Ballroom', upcoming_show_count: 64, next_show_date: '2026-12-15' }),
      streetRoom(33.42, -111.94, { name: 'Yucca Tap Room', city: 'Tempe', upcoming_show_count: 58, next_show_date: '2026-12-15' }),
      streetRoom(33.5, -112.1, { name: 'Quiet Room' }),
      room({ name: 'Last Exit Live', upcoming_show_count: 12, next_show_date: '2026-12-17' }),
    ]
    const marks = venueMarks(placeRooms(venues))
    const rows = busiestRooms(marks, PHOENIX)
    expect(rows.map((r) => [r.name, r.meta, r.count])).toEqual([
      ['Crescent Ballroom', 'Next: Tue, Dec 15', '64 upcoming'],
      ['Yucca Tap Room', 'Tempe · Next: Tue, Dec 15', '58 upcoming'],
      ['Last Exit Live', 'Next: Thu, Dec 17', '12 upcoming'],
    ])
    // A room inside a counted mark hovers that mark.
    expect(rows[2].markId).toBe(-venues[3].id)
  })

  it('stops at the list length', () => {
    const venues = Array.from({ length: 8 }, (_, i) =>
      streetRoom(33.45 + i / 100, -112.07, { upcoming_show_count: 10 + i }),
    )
    expect(busiestRooms(venueMarks(placeRooms(venues)), PHOENIX)).toHaveLength(
      NEARBY_VENUES_LIST_ROWS,
    )
  })
})

describe('nearbyVenuesMapSummary', () => {
  it('says how many rooms the map holds, and where the list of every room is', () => {
    expect(nearbyVenuesMapSummary(18, 18, PHOENIX)).toBe(
      'Map of 18 rooms in the Phoenix, AZ area. The button after the map lists every room.',
    )
  })

  it('names both counts when the area holds rooms the map cannot place', () => {
    expect(nearbyVenuesMapSummary(17, 18, PHOENIX)).toBe(
      'Map of 17 of the 18 rooms in the Phoenix, AZ area. The button after the map lists every room.',
    )
  })
})

describe('allRoomsToggleLabel', () => {
  it('counts every room in the area, a lone room in the singular', () => {
    expect(allRoomsToggleLabel(18)).toBe('List all 18 rooms in this area')
    expect(allRoomsToggleLabel(1)).toBe('List the 1 room in this area')
  })
})

describe('allRoomsListLabel', () => {
  it('names the opened list by its area', () => {
    expect(allRoomsListLabel(PHOENIX)).toBe('Rooms in the Phoenix, AZ area')
  })
})

describe('allRoomRows', () => {
  it('lists every room read, busiest first, naming a city outside the section city', () => {
    const rows = allRoomRows(
      [
        room({ id: 501, name: 'Quiet Downtown', street_latitude: 33.45, street_longitude: -112.07 }),
        room({ id: 502, name: 'Yucca Tap Room', city: 'Tempe', upcoming_show_count: 58, street_latitude: 33.42, street_longitude: -111.94 }),
        room({ id: 503, name: 'Mesa Arts Center', city: 'Mesa', ...MESA_CENTRE }),
        room({ id: 504, name: 'Last Exit Live', upcoming_show_count: 12 }),
        room({ id: 505, name: 'Nowhere Room', latitude: undefined, longitude: undefined }),
      ],
      PHOENIX,
    )
    expect(rows.map((r) => [r.name, r.locality, r.count, r.href])).toEqual([
      ['Yucca Tap Room', 'Tempe', '58 upcoming', '/venues/v-502'],
      ['Last Exit Live', '', '12 upcoming', '/venues/v-504'],
      ['Mesa Arts Center', 'Mesa', 'Nothing booked', '/venues/v-503'],
      ['Nowhere Room', '', 'Nothing booked', '/venues/v-505'],
      ['Quiet Downtown', '', 'Nothing booked', '/venues/v-501'],
    ])
  })
})
