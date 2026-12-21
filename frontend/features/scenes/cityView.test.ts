import { describe, it, expect } from 'vitest'
import type { VenueWithShowCount } from '@/features/venues/types'
import type { PlaceableScene, VenuePin } from './components/globeTypes'
import { altitudeForZoom } from './components/globeScale'
import {
  CITY_VIEW_MIN_ZOOM,
  labelledVenuePinIds,
  screenBoxesOverlap,
  cityContributionCounts,
  cityContributionSegments,
  cityDataUpdatedAt,
  cityAllAgesTagDetermined,
  cityGenreFamilies,
  cityHasAllAgesVenue,
  cityRailStats,
  emptyRailReason,
  filterCityVenues,
  NO_CITY_VENUE_FILTERS,
  formatNextShowDate,
  formatPanelShowDate,
  nextShowBill,
  resolveAtlasCityPov,
  resolveCityScene,
  venuePanelIdentityLine,
  venuePanelShowCount,
  venueLocalityLabel,
  venuesSpanMetro,
  venueProvenanceSegments,
  venueFieldNoteAttribution,
  mergeVenueConfirmation,
  ATLAS_SHEET_TOP_INSET_PX,
  countPinsInBounds,
  venuePinStacks,
  venueSheetPeekLine,
  venueSheetTitle,
  venueStackLabel,
  venueStackScopeLine,
  venuePinTooltipLines,
} from './cityView'

function scene(overrides: Partial<PlaceableScene> = {}): PlaceableScene {
  return {
    city: 'Austin',
    state: 'TX',
    slug: 'austin-tx',
    venue_count: 6,
    upcoming_show_count: 52,
    total_show_count: 300,
    shows_this_week: 9,
    latitude: 30.2672,
    longitude: -97.7431,
    ...overrides,
  } as PlaceableScene
}

function venue(overrides: Partial<VenueWithShowCount> = {}): VenueWithShowCount {
  return {
    id: 1,
    slug: 'mohawk-austin-tx',
    name: 'Mohawk',
    address: null,
    city: 'Austin',
    state: 'TX',
    verified: true,
    latitude: 30.2672,
    longitude: -97.7431,
    upcoming_show_count: 14,
    shows_this_week: 3,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-07-25T00:00:00Z',
    ...overrides,
  } as VenueWithShowCount
}

describe('resolveCityScene', () => {
  it('claims no city above the street-zoom threshold', () => {
    expect(
      resolveCityScene([scene()], {
        lat: 30.2672,
        lng: -97.7431,
        zoom: CITY_VIEW_MIN_ZOOM - 0.1,
      }),
    ).toBeNull()
  })

  it('claims the scene the camera is centred on at street zoom', () => {
    const austin = scene()
    expect(
      resolveCityScene([austin], { lat: 30.27, lng: -97.74, zoom: 13.2 }),
    ).toBe(austin)
  })

  it('picks the NEAREST scene when several are in range', () => {
    const austin = scene()
    const sanMarcos = scene({
      city: 'San Marcos',
      slug: 'san-marcos-tx',
      latitude: 29.8833,
      longitude: -97.9414,
    })
    expect(
      resolveCityScene([austin, sanMarcos], {
        lat: 29.89,
        lng: -97.94,
        zoom: 13,
      }),
    ).toBe(sanMarcos)
  })

  it('claims nothing when the camera is out in open country', () => {
    // ~500 km west of Austin, well past the claim radius.
    expect(
      resolveCityScene([scene()], { lat: 30.27, lng: -102.9, zoom: 13 }),
    ).toBeNull()
  })

  it('claims nothing when there are no scenes at all', () => {
    expect(
      resolveCityScene([], { lat: 30.27, lng: -97.74, zoom: 13 }),
    ).toBeNull()
  })
})

describe('resolveAtlasCityPov (?city= entry)', () => {
  const SCENES = [
    scene(),
    scene({ city: 'Phoenix', state: 'AZ', slug: 'phoenix-az', latitude: 33.4484, longitude: -112.074 }),
  ]

  it('opens on a city the scenes payload knows, close enough for city view', () => {
    const pov = resolveAtlasCityPov(SCENES, 'Phoenix,AZ')

    expect(pov).not.toBeNull()
    expect(pov?.lat).toBeCloseTo(33.4484)
    expect(pov?.lng).toBeCloseTo(-112.074)
    // The rail engages at CITY_VIEW_MIN_ZOOM and altitude falls as zoom rises,
    // so the entry altitude must be BELOW the one that threshold maps to.
    expect(pov!.altitude).toBeLessThan(
      altitudeForZoom(CITY_VIEW_MIN_ZOOM),
    )
  })

  it('matches case-insensitively on both halves', () => {
    expect(resolveAtlasCityPov(SCENES, 'phoenix,az')?.lat).toBeCloseTo(33.4484)
  })

  it('leaves today\u2019s behaviour alone for a city no scene knows', () => {
    expect(resolveAtlasCityPov(SCENES, 'Atlantis,ZZ')).toBeNull()
  })

  it('leaves today\u2019s behaviour alone with no param at all', () => {
    expect(resolveAtlasCityPov(SCENES, null)).toBeNull()
    expect(resolveAtlasCityPov(SCENES, '')).toBeNull()
  })

  it('refuses a malformed value rather than guessing at one', () => {
    expect(resolveAtlasCityPov(SCENES, 'Phoenix')).toBeNull()
    expect(resolveAtlasCityPov(SCENES, 'Phoenix,AZ,US')).toBeNull()
    // Several cities is not one place to open on.
    expect(resolveAtlasCityPov(SCENES, 'Phoenix,AZ|Austin,TX')).toBeNull()
  })
})

function pin(overrides: Partial<VenuePin> = {}): VenuePin {
  return {
    id: 1,
    name: 'Mohawk',
    lng: -97.7431,
    lat: 30.2672,
    upcomingShowCount: 14,
    nextShowLabel: '',
    ...overrides,
  }
}

/** A screen box `width` by `height` with its top-left corner at (left, top). */
function box(left: number, top: number, width = 60, height = 18) {
  return { left, top, right: left + width, bottom: top + height }
}

describe('screenBoxesOverlap', () => {
  it('is true for boxes that share area', () => {
    expect(screenBoxesOverlap(box(0, 0), box(59, 17))).toBe(true)
  })

  it('is false for boxes that only touch, along an edge or at a corner', () => {
    expect(screenBoxesOverlap(box(0, 0), box(60, 0))).toBe(false)
    expect(screenBoxesOverlap(box(0, 0), box(0, 18))).toBe(false)
    expect(screenBoxesOverlap(box(0, 0), box(60, 18))).toBe(false)
  })

  it('is false for boxes apart on either axis', () => {
    expect(screenBoxesOverlap(box(0, 0), box(100, 0))).toBe(false)
    expect(screenBoxesOverlap(box(0, 0), box(0, 40))).toBe(false)
  })
})

describe('labelledVenuePinIds', () => {
  it('names every venue whose boxes do not overlap, however close the pins', () => {
    // About 20 m apart on the ground: what decides is the screen, not distance.
    const ids = labelledVenuePinIds([
      { pin: pin({ id: 1, lat: 30.2672 }), box: box(0, 0) },
      { pin: pin({ id: 2, lat: 30.2674 }), box: box(0, 18) },
    ])
    expect([...ids].sort()).toEqual([1, 2])
  })

  it('keeps the busier name when two names overlap, whatever the order given', () => {
    const quiet = { pin: pin({ id: 1, lat: 30.2672, upcomingShowCount: 4 }), box: box(0, 0) }
    const busy = { pin: pin({ id: 2, lat: 30.28, upcomingShowCount: 11 }), box: box(30, 5) }
    expect([...labelledVenuePinIds([quiet, busy])]).toEqual([2])
    expect([...labelledVenuePinIds([busy, quiet])]).toEqual([2])
  })

  it('keeps the first given of two overlapping names with the same count', () => {
    const a = { pin: pin({ id: 1, lat: 30.2672 }), box: box(0, 0) }
    const b = { pin: pin({ id: 2, lat: 30.28 }), box: box(30, 5) }
    expect([...labelledVenuePinIds([a, b])]).toEqual([1])
    expect([...labelledVenuePinIds([b, a])]).toEqual([2])
  })

  it('names only the busiest of venues at the same point, even when their boxes measure nothing', () => {
    // Before layout a measured box can be empty, which overlaps nothing; pins
    // at one point must still never stamp their names on top of each other.
    const empty = { left: 10, top: 10, right: 10, bottom: 10 }
    const ids = labelledVenuePinIds([
      { pin: pin({ id: 1, upcomingShowCount: 4 }), box: empty },
      { pin: pin({ id: 2, upcomingShowCount: 11 }), box: empty },
      { pin: pin({ id: 3, upcomingShowCount: 0 }), box: empty },
    ])
    expect([...ids]).toEqual([2])
  })

  it('counts pins as one point when they share a stack key, beyond its six decimals', () => {
    const empty = { left: 10, top: 10, right: 10, bottom: 10 }
    const ids = labelledVenuePinIds([
      { pin: pin({ id: 1, lat: 33.44838, upcomingShowCount: 4 }), box: empty },
      { pin: pin({ id: 2, lat: 33.4483800001, upcomingShowCount: 11 }), box: empty },
    ])
    expect([...ids]).toEqual([2])
  })

  it('hides a name that overlaps a stack marker, however busy the venue', () => {
    const busy = { pin: pin({ id: 1, upcomingShowCount: 57 }), box: box(0, 0) }
    const clear = { pin: pin({ id: 2, lat: 30.3, upcomingShowCount: 1 }), box: box(0, 100) }
    const stackLabel = box(20, 10, 120, 18)
    expect([...labelledVenuePinIds([busy, clear], [stackLabel])]).toEqual([2])
  })

  it('keeps a name that only touches a stack marker', () => {
    const named = { pin: pin({ id: 1 }), box: box(0, 0) }
    expect([...labelledVenuePinIds([named], [box(0, 18, 24, 24)])]).toEqual([1])
  })

  it('lets a name hidden by a stack free its spot for a quieter neighbour', () => {
    // The busier name yields to the stack, so it claims nothing, and the
    // quieter name it would have overlapped is shown.
    const busy = { pin: pin({ id: 1, upcomingShowCount: 20 }), box: box(0, 0) }
    const quiet = { pin: pin({ id: 2, lat: 30.3, upcomingShowCount: 2 }), box: box(-40, 5) }
    expect([...labelledVenuePinIds([busy, quiet], [box(55, 0, 24, 24)])]).toEqual([2])
  })

  it('is empty for no venues', () => {
    expect(labelledVenuePinIds([]).size).toBe(0)
  })
})

describe('venueLocalityLabel (PSY-1574 metro members)', () => {
  it('labels a venue in a member city of the metro', () => {
    expect(venueLocalityLabel(venue({ city: 'Tempe' }), 'Phoenix')).toBe('Tempe')
  })

  it('omits the label for the principal city itself', () => {
    expect(venueLocalityLabel(venue({ city: 'Phoenix' }), 'Phoenix')).toBe('')
  })

  // The backend's fallback scope matches LOWER(TRIM(...)), so the rail must
  // agree — otherwise a "phoenix " row would be tagged as somewhere else.
  it('compares case-insensitively and ignores padding', () => {
    expect(venueLocalityLabel(venue({ city: ' phoenix ' }), 'Phoenix')).toBe('')
    expect(venueLocalityLabel(venue({ city: 'Phoenix' }), '  PHOENIX')).toBe('')
  })

  it('has nothing to say about a venue with no city', () => {
    expect(venueLocalityLabel(venue({ city: '' }), 'Phoenix')).toBe('')
    expect(
      venueLocalityLabel(
        venue({ city: undefined as unknown as string }),
        'Phoenix',
      ),
    ).toBe('')
  })
})

describe('venuesSpanMetro', () => {
  it('is true as soon as one venue sits outside the principal city', () => {
    expect(
      venuesSpanMetro(
        [venue({ city: 'Phoenix' }), venue({ city: 'Tempe' })],
        'Phoenix',
      ),
    ).toBe(true)
  })

  it('is false when every venue is in the principal city', () => {
    expect(
      venuesSpanMetro(
        [venue({ city: 'Phoenix' }), venue({ city: 'phoenix ' })],
        'Phoenix',
      ),
    ).toBe(false)
  })

  it('is false for an empty list', () => {
    expect(venuesSpanMetro([], 'Phoenix')).toBe(false)
  })
})

describe('filterCityVenues', () => {
  const mohawk = venue({ id: 1, name: 'Mohawk', shows_this_week: 3, dominant_genre: 'punk_hardcore' })
  const hotelVegas = venue({ id: 2, name: 'Hotel Vegas', shows_this_week: 0, dominant_genre: 'rock_indie' })
  const untinted = venue({ id: 3, name: 'Chess Club', shows_this_week: 1, dominant_genre: undefined })
  const all = [mohawk, hotelVegas, untinted]

  it('passes everything through with no filters', () => {
    expect(filterCityVenues(all, NO_CITY_VENUE_FILTERS)).toEqual(all)
  })

  it('drops venues with nothing booked in the next 7 days', () => {
    expect(
      filterCityVenues(all, { ...NO_CITY_VENUE_FILTERS, thisWeekOnly: true }),
    ).toEqual([mohawk, untinted])
  })

  it('narrows to one genre family', () => {
    expect(
      filterCityVenues(all, {
        ...NO_CITY_VENUE_FILTERS,
        genreFamily: 'rock_indie',
      }),
    ).toEqual([hotelVegas])
  })

  it('excludes untinted venues from any genre-family filter', () => {
    expect(
      filterCityVenues(all, {
        ...NO_CITY_VENUE_FILTERS,
        genreFamily: 'punk_hardcore',
      }),
    ).toEqual([mohawk])
  })

  it('applies both filters together', () => {
    expect(
      filterCityVenues(all, {
        ...NO_CITY_VENUE_FILTERS,
        thisWeekOnly: true,
        genreFamily: 'rock_indie',
      }),
    ).toEqual([])
  })

  it('treats a missing shows_this_week as zero', () => {
    const noField = venue({ id: 4, shows_this_week: undefined })
    expect(
      filterCityVenues([noField], {
        ...NO_CITY_VENUE_FILTERS,
        thisWeekOnly: true,
      }),
    ).toEqual([])
  })

  it('narrows to venues tagged for all-ages shows', () => {
    const tagged = venue({ id: 5, name: 'Rebel Lounge', hosts_all_ages: true })
    expect(
      filterCityVenues([...all, tagged], {
        ...NO_CITY_VENUE_FILTERS,
        allAgesOnly: true,
      }),
    ).toEqual([tagged])
  })

  it('treats a missing hosts_all_ages as untagged, not as all-ages', () => {
    // The tag has near-zero coverage, so "we don't know" is the common case.
    // Passing an unknown venue through would fill the chip with rooms nobody
    // has vouched for — the exact overpromise the tag's semantics forbid.
    const unknown = venue({ id: 6, hosts_all_ages: undefined })
    expect(
      filterCityVenues([unknown], {
        ...NO_CITY_VENUE_FILTERS,
        allAgesOnly: true,
      }),
    ).toEqual([])
  })

  it('applies the all-ages narrowing alongside the other chips', () => {
    const quiet = venue({ id: 7, shows_this_week: 0, hosts_all_ages: true })
    const busy = venue({ id: 8, shows_this_week: 2, hosts_all_ages: true })
    expect(
      filterCityVenues([quiet, busy], {
        ...NO_CITY_VENUE_FILTERS,
        thisWeekOnly: true,
        allAgesOnly: true,
      }),
    ).toEqual([busy])
  })
})

describe('cityHasAllAgesVenue', () => {
  it('is true when any venue carries the tag', () => {
    expect(
      cityHasAllAgesVenue([
        venue({ id: 1 }),
        venue({ id: 2, hosts_all_ages: true }),
      ]),
    ).toBe(true)
  })

  it('is false when the city is simply untagged', () => {
    // The distinction the rail's empty state turns on: nothing here says these
    // rooms are 21+, only that nobody has tagged them.
    expect(
      cityHasAllAgesVenue([
        venue({ id: 1, hosts_all_ages: false }),
        venue({ id: 2, hosts_all_ages: undefined }),
      ]),
    ).toBe(false)
  })

  it('is false for an empty list', () => {
    expect(cityHasAllAgesVenue([])).toBe(false)
  })
})

describe('cityAllAgesTagDetermined', () => {
  it('is true when every row carries an answer', () => {
    expect(
      cityAllAgesTagDetermined([
        venue({ id: 1, hosts_all_ages: false }),
        venue({ id: 2, hosts_all_ages: true }),
      ]),
    ).toBe(true)
  })

  it('is false when any row is undetermined', () => {
    // One absent field means the response did not answer the question, so the
    // whole list's answer is unknown.
    expect(
      cityAllAgesTagDetermined([
        venue({ id: 1, hosts_all_ages: false }),
        venue({ id: 2, hosts_all_ages: undefined }),
      ]),
    ).toBe(false)
  })
})

describe('emptyRailReason', () => {
  const base = {
    fetchFailed: false,
    cityEmpty: false,
    allAgesOnly: false,
    hasAllAgesVenue: false,
    tagDetermined: true,
    listTruncated: false,
  }

  it('reports a failed request ahead of everything else', () => {
    // A request that never landed leaves the same zero rows an empty city
    // does, and "no venues listed here yet" would then be a flat lie about the
    // place — the worst sentence in the set.
    expect(
      emptyRailReason({
        ...base,
        fetchFailed: true,
        cityEmpty: true,
        allAgesOnly: true,
      }),
    ).toBe('fetch-failed')
  })

  it('blames nothing but the city when nothing was fetched', () => {
    // Wins over every filter signal: no filter can be responsible for a list
    // that had no rows to begin with.
    expect(
      emptyRailReason({ ...base, cityEmpty: true, allAgesOnly: true }),
    ).toBe('city-empty')
  })

  it('names the tag when it is determined and uncarried here', () => {
    expect(emptyRailReason({ ...base, allAgesOnly: true })).toBe(
      'all-ages-unseeded',
    )
  })

  it('names the cap instead when the list is one truncated page', () => {
    expect(
      emptyRailReason({ ...base, allAgesOnly: true, listTruncated: true }),
    ).toBe('all-ages-unseeded-in-view')
  })

  it('says the check did not happen when the lookup is undetermined', () => {
    // Not 'filters': an undetermined tag makes filterCityVenues drop EVERY
    // row, so the rail and the map both go blank on a question we never got to
    // ask. Blaming the user's filters there leaves a broken-looking view.
    expect(
      emptyRailReason({ ...base, allAgesOnly: true, tagDetermined: false }),
    ).toBe('all-ages-undetermined')
  })

  it('ignores an undetermined tag when its chip is off', () => {
    // Nothing was filtered on it, so it cannot be the explanation.
    expect(emptyRailReason({ ...base, tagDetermined: false })).toBe('filters')
  })

  it('claims nothing about the tag when the city does carry it', () => {
    // Some other chip did the excluding.
    expect(
      emptyRailReason({ ...base, allAgesOnly: true, hasAllAgesVenue: true }),
    ).toBe('filters')
  })

  it('claims nothing about the tag when its chip is off', () => {
    expect(emptyRailReason(base)).toBe('filters')
  })

  it('still names the tag when other chips are also on', () => {
    // Deliberate: !hasAllAgesVenue proves the all-ages chip ALONE would have
    // emptied the list, so naming the tag stays accurate in combination.
    expect(emptyRailReason({ ...base, allAgesOnly: true })).toBe(
      'all-ages-unseeded',
    )
  })
})

describe('cityGenreFamilies', () => {
  it('offers only families present in this city, in legend order', () => {
    const families = cityGenreFamilies([
      venue({ id: 1, dominant_genre: 'electronic' }),
      venue({ id: 2, dominant_genre: 'punk_hardcore' }),
      venue({ id: 3, dominant_genre: 'punk_hardcore' }),
      venue({ id: 4, dominant_genre: undefined }),
    ])
    // GENRE_FAMILIES order is punk_hardcore, rock_indie, electronic, ...
    expect(families.map((f) => f.key)).toEqual(['punk_hardcore', 'electronic'])
  })

  it('is empty when nothing is tinted', () => {
    expect(cityGenreFamilies([venue({ dominant_genre: undefined })])).toEqual([])
  })
})

describe('cityRailStats', () => {
  it('sums the rows it is given, so the header cannot contradict the list', () => {
    expect(
      cityRailStats([
        venue({ id: 1, upcoming_show_count: 14, shows_this_week: 3 }),
        venue({ id: 2, upcoming_show_count: 11, shows_this_week: 0 }),
      ]),
    ).toEqual({ venueCount: 2, upcomingCount: 25, thisWeekCount: 3 })
  })

  it('zeroes out on an empty city', () => {
    expect(cityRailStats([])).toEqual({
      venueCount: 0,
      upcomingCount: 0,
      thisWeekCount: 0,
    })
  })
})

describe('cityDataUpdatedAt', () => {
  it('reports the most recently touched venue row', () => {
    expect(
      cityDataUpdatedAt([
        venue({ id: 1, updated_at: '2026-07-20T00:00:00Z' }),
        venue({ id: 2, updated_at: '2026-07-25T12:00:00Z' }),
        venue({ id: 3, updated_at: '2026-07-01T00:00:00Z' }),
      ]),
    ).toBe('2026-07-25T12:00:00Z')
  })

  it('is null with nothing to report', () => {
    expect(cityDataUpdatedAt([])).toBeNull()
  })

  it('ignores unparseable timestamps rather than reporting one', () => {
    expect(cityDataUpdatedAt([venue({ updated_at: 'not-a-date' })])).toBeNull()
  })
})

describe('nextShowBill', () => {
  it('prefers the show title when it has one', () => {
    expect(
      nextShowBill(
        venue({
          next_show_title: 'Levitation pre-party',
          next_show_artists: ['Some Band'],
        }),
      ),
    ).toBe('Levitation pre-party')
  })

  it('composes the bill when the show is titleless (the common case)', () => {
    expect(
      nextShowBill(
        venue({
          next_show_title: '',
          next_show_artists: ['Gouge Away', 'Militarie Gun'],
        }),
      ),
    ).toBe('Gouge Away / Militarie Gun')
  })

  it('is empty when the venue has neither', () => {
    expect(nextShowBill(venue())).toBe('')
  })
})

describe('formatNextShowDate', () => {
  it('renders the date the backend resolved, with no zone shift', () => {
    // The backend already resolved this in the VENUE's timezone. Parsing it as
    // UTC midnight would render Jul 27 anywhere west of Greenwich.
    expect(formatNextShowDate('2026-07-28')).toBe('Tue, Jul 28')
  })

  it('is empty for a missing date', () => {
    expect(formatNextShowDate(undefined)).toBe('')
    expect(formatNextShowDate(null)).toBe('')
    expect(formatNextShowDate('')).toBe('')
  })

  it('is empty for a malformed date rather than "Invalid Date"', () => {
    expect(formatNextShowDate('2026-07-28T21:00:00Z')).toBe('')
    expect(formatNextShowDate('nope')).toBe('')
  })
})

// ── Venue panel (PSY-1540) ────────────────────────────────────────────────

describe('formatPanelShowDate', () => {
  it('renders the date column in the VENUE timezone, not the viewer’s', () => {
    // 2026-08-01T02:00:00Z is 9pm on JUL 31 in Austin. A panel describing
    // Hotel Vegas's calendar must say FRI 7/31 whatever zone the reader is
    // in — the venue-timezone convention (PSY-985/986).
    expect(
      formatPanelShowDate('2026-08-01T02:00:00Z', 'TX', 'America/Chicago'),
    ).toBe('FRI 7/31')
  })

  it('applies the zone rather than deferring to the viewer', () => {
    // Same instant read in two venue zones lands on two different local days.
    // If the zone were being ignored these would agree.
    const instant = '2026-08-01T04:30:00Z'
    expect(formatPanelShowDate(instant, 'TX', 'America/Chicago')).toBe(
      'FRI 7/31',
    )
    expect(formatPanelShowDate(instant, 'NY', 'Europe/Berlin')).toBe('SAT 8/1')
  })

  it('falls back to the state map when the venue has no IANA zone yet', () => {
    // Pre-backfill rows carry a null timezone; resolveShowTimezone maps the
    // state rather than silently using the viewer's zone.
    expect(formatPanelShowDate('2026-08-01T02:00:00Z', 'TX', null)).toBe(
      'FRI 7/31',
    )
  })

  it('is empty for a missing or unparseable timestamp, never "Invalid Date"', () => {
    expect(formatPanelShowDate(undefined, 'TX', 'America/Chicago')).toBe('')
    expect(formatPanelShowDate(null, 'TX', 'America/Chicago')).toBe('')
    expect(formatPanelShowDate('nope', 'TX', 'America/Chicago')).toBe('')
  })
})

describe('venuePanelIdentityLine', () => {
  it('joins the address, capacity and place', () => {
    expect(
      venuePanelIdentityLine({
        address: '1502 E 6th St',
        capacity: 250,
        city: 'Austin',
        state: 'TX',
      }),
    ).toBe('1502 E 6th St · cap ~250 · Austin, TX')
  })

  it('omits the address an unverified venue’s API response withheld', () => {
    // PRIVACY GATE (PSY-1536): the backend nulls `address` for unverified
    // venues exactly as it withholds their street coordinates. The panel must
    // publish neither — a leak here would defeat the map-side gate.
    expect(
      venuePanelIdentityLine({
        address: null,
        capacity: null,
        city: 'Austin',
        state: 'TX',
      }),
    ).toBe('Austin, TX')
  })

  it('omits a blank address rather than emitting an empty segment', () => {
    expect(
      venuePanelIdentityLine({
        address: '   ',
        capacity: 250,
        city: 'Austin',
        state: 'TX',
      }),
    ).toBe('cap ~250 · Austin, TX')
  })

  it('drops the place segment rather than printing "Location Unknown"', () => {
    // `formatLocation`'s placeholder is right for a location FIELD and wrong
    // mid-line; an unplaceable venue must not read "1502 E 6th St · Location
    // Unknown".
    expect(
      venuePanelIdentityLine({
        address: '1502 E 6th St',
        capacity: null,
        city: '',
        state: '',
      }),
    ).toBe('1502 E 6th St')
  })

  it('omits a missing or nonsensical capacity', () => {
    const base = { address: '1502 E 6th St', city: 'Austin', state: 'TX' }
    expect(venuePanelIdentityLine({ ...base, capacity: null })).toBe(
      '1502 E 6th St · Austin, TX',
    )
    expect(venuePanelIdentityLine({ ...base, capacity: 0 })).toBe(
      '1502 E 6th St · Austin, TX',
    )
  })
})

describe('venuePanelShowCount', () => {
  it('counts what it actually listed when the page was complete', () => {
    // 12 rows came back under the 50 cap, two of them duplicates. Claiming
    // the API's 12 would double-count rows the reader can see are gone.
    expect(
      venuePanelShowCount({ total: 12, listed: 10, fetched: 12 }),
    ).toBe(10)
  })

  it('trusts the API total when rows exist beyond the fetched page', () => {
    expect(
      venuePanelShowCount({ total: 137, listed: 50, fetched: 50 }),
    ).toBe(137)
  })

  // Regression (code review): the truncation test used to be `fetched >= limit`,
  // which is only CORRELATED with "more rows exist". At the exact boundary
  // where a venue has precisely `limit` shows and some of them de-duplicated,
  // that heuristic called a complete page truncated and printed the raw total
  // over a shorter list — "50 shows" above 48 rows, with no "view all" link to
  // explain the gap. `total > fetched` is the real signal.
  it('counts the deduped rows when the page is exactly the limit but complete', () => {
    expect(
      venuePanelShowCount({ total: 50, listed: 48, fetched: 50 }),
    ).toBe(48)
  })

  it('falls back to the listed count when the API sent no total', () => {
    expect(
      venuePanelShowCount({ total: undefined, listed: 50, fetched: 50 }),
    ).toBe(50)
  })

  it('never claims fewer shows than it is listing', () => {
    // A total smaller than the page (shouldn't happen, but the count drives
    // "view all N" copy) must not produce a link promising less than is on
    // screen.
    expect(
      venuePanelShowCount({ total: 2, listed: 5, fetched: 5 }),
    ).toBe(5)
  })

  it('is zero for a venue with nothing booked', () => {
    expect(
      venuePanelShowCount({ total: 0, listed: 0, fetched: 0 }),
    ).toBe(0)
  })
})

describe('cityContributionCounts', () => {
  const withProvenance = (
    id: number,
    edit_count: number,
    contributor_count: number,
    confirmation_count: number,
  ) =>
    venue({
      id,
      provenance: {
        updated_at: '2026-07-25T00:00:00Z',
        edit_count,
        contributor_count,
        confirmation_count,
        sources: ['community'],
      },
    })

  it('sums edits and confirmations across the listed venues', () => {
    expect(
      cityContributionCounts([
        withProvenance(1, 3, 2, 4),
        withProvenance(2, 1, 1, 2),
      ]),
    ).toEqual({ editCount: 4, confirmationCount: 6 })
  })

  it('treats a venue without a stamp as zero rather than skipping the page', () => {
    expect(
      cityContributionCounts([venue({ id: 1 }), withProvenance(2, 5, 1, 1)]),
    ).toEqual({ editCount: 5, confirmationCount: 1 })
  })

  it('is zero for an empty city', () => {
    expect(cityContributionCounts([])).toEqual({
      editCount: 0,
      confirmationCount: 0,
    })
  })
})

describe('venueProvenanceSegments', () => {
  const stamp = (overrides: Record<string, unknown> = {}) => ({
    updated_at: '2026-07-25T00:00:00Z',
    edit_count: 0,
    contributor_count: 0,
    confirmation_count: 0,
    sources: [] as string[],
    ...overrides,
  })

  it('renders nothing when there is no stamp at all', () => {
    expect(venueProvenanceSegments(undefined)).toEqual([])
  })

  it('omits zero counts rather than claiming "0 edits"', () => {
    expect(venueProvenanceSegments(stamp())).toEqual([])
  })

  it('pairs edits with their distinct contributors', () => {
    expect(
      venueProvenanceSegments(stamp({ edit_count: 4, contributor_count: 2 })),
    ).toEqual(['4 edits by 2 contributors'])
  })

  it('singularises one edit by one contributor', () => {
    expect(
      venueProvenanceSegments(stamp({ edit_count: 1, contributor_count: 1 })),
    ).toEqual(['1 edit by 1 contributor'])
  })

  it('states edits alone when the contributor count is unavailable', () => {
    expect(
      venueProvenanceSegments(stamp({ edit_count: 2, contributor_count: 0 })),
    ).toEqual(['2 edits'])
  })

  it('lists confirmations and the source tail in a stable order', () => {
    expect(
      venueProvenanceSegments(
        stamp({
          edit_count: 2,
          contributor_count: 1,
          confirmation_count: 7,
          sources: ['ingest', 'community'],
        }),
      ),
    ).toEqual(['2 edits by 1 contributor', '7 confirmations', 'ingest + community'])
  })
})

describe('cityContributionSegments', () => {
  it('omits zero counts rather than claiming "0 edits"', () => {
    expect(
      cityContributionSegments({ editCount: 0, confirmationCount: 0 }),
    ).toEqual([])
  })

  it('states edits and confirmations in a stable order', () => {
    expect(
      cityContributionSegments({ editCount: 4, confirmationCount: 6 }),
    ).toEqual(['4 edits', '6 confirmations'])
  })

  it('singularises a lone edit and confirmation', () => {
    expect(
      cityContributionSegments({ editCount: 1, confirmationCount: 1 }),
    ).toEqual(['1 edit', '1 confirmation'])
  })
})

describe('mergeVenueConfirmation', () => {
  const base = {
    updated_at: '2026-07-20T00:00:00Z',
    edit_count: 3,
    contributor_count: 2,
    confirmation_count: 5,
    last_confirmed_at: '2026-07-25T00:00:00Z',
    sources: ['community'],
  }

  it('is a pass-through before any confirmation lands', () => {
    expect(mergeVenueConfirmation(base, undefined, '2026-07-20T00:00:00Z')).toBe(base)
  })

  it('takes the just-returned count while it is the fresher one', () => {
    const merged = mergeVenueConfirmation(
      base,
      { confirmation_count: 6, last_confirmed_at: '2026-07-27T00:00:00Z' },
      '2026-07-20T00:00:00Z',
    )
    expect(merged?.confirmation_count).toBe(6)
    expect(merged?.last_confirmed_at).toBe('2026-07-27T00:00:00Z')
  })

  it('lets a refetched list overtake the stale mutation result', () => {
    // Someone else confirmed the same venue while this panel stayed open. The
    // rail beside it would show the higher count; the panel must not sit on
    // the number from the viewer's own tap.
    const fresher = {
      ...base,
      confirmation_count: 9,
      last_confirmed_at: '2026-07-28T00:00:00Z',
    }
    const merged = mergeVenueConfirmation(
      fresher,
      { confirmation_count: 6, last_confirmed_at: '2026-07-27T00:00:00Z' },
      '2026-07-20T00:00:00Z',
    )
    expect(merged?.confirmation_count).toBe(9)
    expect(merged?.last_confirmed_at).toBe('2026-07-28T00:00:00Z')
  })

  it('builds a stamp for a venue that had none, and calls it community', () => {
    const merged = mergeVenueConfirmation(
      undefined,
      { confirmation_count: 1, last_confirmed_at: '2026-07-27T00:00:00Z' },
      '2026-07-20T00:00:00Z',
    )
    expect(merged).toEqual({
      updated_at: '2026-07-20T00:00:00Z',
      edit_count: 0,
      contributor_count: 0,
      confirmation_count: 1,
      last_confirmed_at: '2026-07-27T00:00:00Z',
      sources: ['community'],
    })
  })

  it('does not duplicate an existing community source', () => {
    const merged = mergeVenueConfirmation(
      base,
      { confirmation_count: 6, last_confirmed_at: '2026-07-27T00:00:00Z' },
      '2026-07-20T00:00:00Z',
    )
    expect(merged?.sources).toEqual(['community'])
  })
})

// ── Field note attribution (PSY-1590) ─────────────────────────────────────

describe('venueFieldNoteAttribution', () => {
  it('names the show and the month it happened', () => {
    expect(
      venueFieldNoteAttribution(
        'Doom Night',
        [],
        '2024-06-15T04:00:00Z',
        'TX',
        'America/Chicago',
      ),
    ).toBe('Doom Night, Jun 2024')
  })

  // The case that dominates real data: most shows carry no title of their own,
  // so the bill is what names the night. Dropping these would have hidden the
  // teaser on the majority of venues.
  it('falls back to the bill when the show has no title', () => {
    expect(
      venueFieldNoteAttribution(
        '',
        ['Neckbeard', 'Gel'],
        '2024-06-15T04:00:00Z',
        'TX',
        'America/Chicago',
      ),
    ).toBe('Neckbeard, Gel, Jun 2024')
  })

  it('caps a long bill the way the panel rows do', () => {
    expect(
      venueFieldNoteAttribution(
        '',
        ['A', 'B', 'C', 'D', 'E'],
        '2024-06-15T04:00:00Z',
        'TX',
        null,
      ),
    ).toBe('A, B, C +2 more, Jun 2024')
  })

  // Never returns '' — a note is never dropped for want of a name.
  it('still names an untitled show with no bill at all', () => {
    expect(
      venueFieldNoteAttribution('', [], '2024-06-15T04:00:00Z', 'TX', null),
    ).toBe('Untitled Show, Jun 2024')
    expect(
      venueFieldNoteAttribution(null, null, '2024-06-15T04:00:00Z', 'TX', null),
    ).toBe('Untitled Show, Jun 2024')
  })

  it('reads the month in the VENUE timezone, not the viewer\u2019s', () => {
    // 2024-07-01T03:00:00Z is 10pm on JUN 30 in Austin. The panel describes the
    // venue's calendar, so this is a June note however the reader's clock is
    // set — the same rule formatPanelShowDate follows.
    const instant = '2024-07-01T03:00:00Z'
    expect(
      venueFieldNoteAttribution('Late One', [], instant, 'TX', 'America/Chicago'),
    ).toBe('Late One, Jun 2024')
    expect(
      venueFieldNoteAttribution('Late One', [], instant, 'NY', 'Europe/Berlin'),
    ).toBe('Late One, Jul 2024')
  })

  it('degrades to the name when the date is unreadable', () => {
    // Only the age hint is lost. Never "Invalid Date".
    expect(
      venueFieldNoteAttribution('Doom Night', [], 'nonsense', 'TX', null),
    ).toBe('Doom Night')
    expect(venueFieldNoteAttribution('Doom Night', [], null, 'TX', null)).toBe(
      'Doom Night',
    )
    expect(venueFieldNoteAttribution('Doom Night', [], '', 'TX', null)).toBe(
      'Doom Night',
    )
  })
})

// ── Phone layout: the bottom-sheet family ─────────────────────────────────

describe('the sheet layout geometry', () => {
  it('reserves the status row and a two-line credit above every sheet', () => {
    // 16 inset + 36 row + 10 gap + 40 credit + 10 gap.
    expect(ATLAS_SHEET_TOP_INSET_PX).toBe(112)
  })
})

describe('countPinsInBounds', () => {
  const pins = [
    { lng: -87.63, lat: 41.88 },
    { lng: -87.7, lat: 41.95 },
    { lng: -88.2, lat: 41.88 },
  ]
  it('counts pins inside the box, edges inclusive', () => {
    expect(
      countPinsInBounds(pins, { west: -87.7, south: 41.8, east: -87.5, north: 41.95 }),
    ).toBe(2)
  })
  it('handles a box that spans the antimeridian', () => {
    expect(
      countPinsInBounds([{ lng: 179.5, lat: 0 }, { lng: -179.5, lat: 0 }, { lng: 0, lat: 0 }], {
        west: 179,
        south: -1,
        east: -179,
        north: 1,
      }),
    ).toBe(2)
  })
})

describe('venuePinStacks', () => {
  it('groups venues that pin at the same point, and only those', () => {
    const stacks = venuePinStacks([
      venue({ id: 1 }),
      venue({ id: 2 }),
      venue({ id: 3, street_latitude: 30.26, street_longitude: -97.74 }),
      venue({ id: 4, latitude: undefined, longitude: undefined }),
    ])
    expect(stacks).toHaveLength(1)
    expect(stacks[0]).toMatchObject({
      venueIds: [1, 2],
      atCentroid: true,
      lng: -97.7431,
      lat: 30.2672,
    })
  })

  it('is not a centroid stack when a member pins by street geocode', () => {
    const [stack] = venuePinStacks([
      venue({ id: 1, street_latitude: 30.2672, street_longitude: -97.7431 }),
      venue({ id: 2 }),
    ])
    expect(stack.atCentroid).toBe(false)
    expect(venueStackLabel(stack)).toBe('2 venues')
    expect(venueStackScopeLine(stack)).toBe('2 venues at this point')
  })

  it('words a centroid stack as the city centre', () => {
    const [stack] = venuePinStacks([venue({ id: 1 }), venue({ id: 2 }), venue({ id: 3 })])
    expect(venueStackLabel(stack)).toBe('3 venues · city centre')
    expect(venueStackScopeLine(stack)).toBe('3 venues at the city centre point')
  })
})

describe('venuePinTooltipLines', () => {
  const pin = { name: 'Empty Bottle', upcomingShowCount: 9, nextShowLabel: 'next Fri, Jul 31' }

  it('names a lone pin and gives its count and next show', () => {
    expect(venuePinTooltipLines(pin, null)).toEqual({
      title: 'Empty Bottle',
      meta: '9 upcoming · next Fri, Jul 31',
      showsCta: true,
    })
  })

  it('gives the count alone when nothing is booked next', () => {
    expect(venuePinTooltipLines({ ...pin, nextShowLabel: '' }, null)).toEqual({
      title: 'Empty Bottle',
      meta: '9 upcoming',
      showsCta: true,
    })
  })

  it('titles a stacked pin by the stack alone, with no member counts and no shows CTA', () => {
    expect(venuePinTooltipLines(pin, '2 venues at this point')).toEqual({
      title: '2 venues at this point',
      meta: null,
      showsCta: false,
    })
  })
})

describe('venueSheetTitle', () => {
  it('names the city and counts the venues', () => {
    expect(venueSheetTitle('Chicago', 42, false)).toBe('Chicago · 42 venues')
    expect(venueSheetTitle('Phoenix', 1, false)).toBe('Phoenix · 1 venue')
    expect(venueSheetTitle('Phoenix', 12, true)).toBe('Phoenix · 12 metro venues')
  })
})

describe('venueSheetPeekLine', () => {
  const centroid = { key: 'a', lng: 0, lat: 0, venueIds: [1, 2, 3], atCentroid: true }
  const street = { key: 'b', lng: 1, lat: 1, venueIds: [4, 5], atCentroid: false }

  it('reads as the board draws it', () => {
    expect(venueSheetPeekLine({ inViewCount: 6, stacks: [centroid, street] })).toBe(
      '6 in view · 3 share the city centre point',
    )
  })
  it('drops the in-view half until the map reports bounds', () => {
    expect(venueSheetPeekLine({ inViewCount: null, stacks: [centroid] })).toBe(
      '3 share the city centre point',
    )
  })
  it('drops the centroid half when nothing stacks at a centroid', () => {
    expect(venueSheetPeekLine({ inViewCount: 4, stacks: [street] })).toBe('4 in view')
  })
  it('counts several centroid points without calling them one', () => {
    expect(
      venueSheetPeekLine({
        inViewCount: 2,
        stacks: [centroid, { ...centroid, key: 'c', venueIds: [6, 7] }],
      }),
    ).toBe('2 in view · 5 share 2 city centre points')
  })
})

