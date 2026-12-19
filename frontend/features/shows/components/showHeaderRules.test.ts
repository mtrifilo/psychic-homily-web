import { describe, it, expect } from 'vitest'
import type { TicketOffer } from '@/lib/tickets/ticketVendors'
import type { ShowResponse, VenueResponse } from '../types'
import {
  showActionRows,
  showHeaderHasAside,
  showHistoryGroups,
  showLeadLine,
  showSceneLink,
  showStartTime,
  venueAddressParts,
  venueDirectionsUrl,
} from './showHeaderRules'

function makeVenue(overrides: Partial<VenueResponse> = {}): VenueResponse {
  return {
    id: 1,
    slug: 'last-exit-live',
    name: 'Last Exit Live',
    address: '717 S Central Ave',
    city: 'Phoenix',
    state: 'AZ',
    timezone: 'America/Phoenix',
    verified: true,
    ...overrides,
  }
}

function makeShow(overrides: Partial<ShowResponse> = {}): ShowResponse {
  return {
    id: 1,
    slug: 'test-show',
    title: '',
    // 8 PM Jan 16 in Phoenix.
    event_date: '2027-01-17T03:00:00Z',
    state: 'AZ',
    status: 'approved',
    is_sold_out: false,
    is_cancelled: false,
    venues: [makeVenue()],
    artists: [],
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    ...overrides,
  }
}

const LINKED_OFFER: TicketOffer = {
  href: 'https://rsvp.example/1',
  linked: true,
  sponsored: false,
  ugc: true,
  vendorName: null,
}

const UNLINKED_OFFER: TicketOffer = {
  linked: false,
  vendorName: 'Eventbrite',
}

describe('showStartTime', () => {
  // The stripe's register, so one page never spells one clock two ways.
  it('prints the venue-local start time in the stripe register', () => {
    expect(showStartTime(makeShow())).toBe('8PM')
  })

  // Same refusal rule as the stripe and the venue facts line: a venue whose
  // timezone is a guess gets no confidently wrong hour.
  it('prints no clock when the venue timezone is a guess', () => {
    expect(
      showStartTime(
        makeShow({
          state: '',
          venues: [makeVenue({ timezone: null, city: 'Berlin', state: 'Berlin' })],
        })
      )
    ).toBeNull()
  })
})

describe('showLeadLine', () => {
  const guessedZone = makeVenue({ timezone: null, city: 'Berlin', state: 'Berlin' })

  it.each<[string, Partial<ShowResponse>, string | null, string | null]>([
    ['time and venue', {}, '8PM', 'Last Exit Live'],
    ['the venue alone when no hour can be printed', { state: '', venues: [guessedZone] }, null, 'Last Exit Live'],
    ['the time alone for a venue-less show', { venues: [] }, '8PM', null],
    ['the time alone for a venue with a blank name', { venues: [makeVenue({ name: '  ' })] }, '8PM', null],
  ])('%s', (_label, overrides, startTime, venueName) => {
    const lead = showLeadLine(makeShow(overrides))
    expect(lead?.startTime ?? null).toBe(startTime)
    expect(lead?.venue?.name ?? null).toBe(venueName)
  })

  it('is null with neither an hour nor a venue', () => {
    expect(showLeadLine(makeShow({ state: '', venues: [] }))).toBeNull()
  })
})

describe('venueAddressParts', () => {
  // Every row's reason is its label. The production defect behind the rule:
  // "717 S Central Ave, Phoenix, AZ 85003, Phoenix, AZ".
  it.each<[string, Partial<VenueResponse>, { address: string | null; cityState: string | null } | null]>([
    ['appends the city and state to a street address', {}, { address: '717 S Central Ave', cityState: 'Phoenix, AZ' }],
    ['prints them once when the address ends with them and a ZIP', { address: '717 S Central Ave, Phoenix, AZ 85003' }, { address: '717 S Central Ave, Phoenix, AZ 85003', cityState: null }],
    ['prints them once when the address ends with them, no ZIP', { address: '717 S Central Ave, Phoenix, AZ' }, { address: '717 S Central Ave, Phoenix, AZ', cityState: null }],
    ['compares without case or comma spacing', { address: '717 S Central Ave PHOENIX AZ 85003-1234' }, { address: '717 S Central Ave PHOENIX AZ 85003-1234', cityState: null }],
    ['appends only the state when the address already ends with the city', { address: '717 S Central Ave, Phoenix' }, { address: '717 S Central Ave, Phoenix', cityState: 'AZ' }],
    ['ignores periods in the city', { address: '1 Market St, St Louis, MO 63101', city: 'St. Louis', state: 'MO' }, { address: '1 Market St, St Louis, MO 63101', cityState: null }],
    ['joins dotted abbreviations (D.C.)', { address: '740 Water St SW, Washington, D.C. 20024', city: 'Washington', state: 'DC' }, { address: '740 Water St SW, Washington, D.C. 20024', cityState: null }],
    ['allows a dotted U.S.A. after the ZIP', { address: '717 S Central Ave, Phoenix, AZ 85003, U.S.A.' }, { address: '717 S Central Ave, Phoenix, AZ 85003, U.S.A.', cityState: null }],
    // `Phoenix 85003, AZ` would be the wrong postal order.
    ['appends nothing when a ZIP follows the city without a state', { address: '717 S Central Ave, Phoenix 85003' }, { address: '717 S Central Ave, Phoenix 85003', cityState: null }],
    ['allows a US country name after the ZIP',{ address: '717 S Central Ave, Phoenix, AZ 85003, USA' }, { address: '717 S Central Ave, Phoenix, AZ 85003, USA', cityState: null }],
    // A suffix on a word boundary, not a substring: a street can contain the
    // place's words without being the place.
    ['still appends when the words are part of the street', { address: '100 Phoenix, AZ Rd' }, { address: '100 Phoenix, AZ Rd', cityState: 'Phoenix, AZ' }],
    ['degrades to city and state with no address', { address: null }, { address: null, cityState: 'Phoenix, AZ' }],
    ['treats a whitespace-only address as absent', { address: '   ' }, { address: null, cityState: 'Phoenix, AZ' }],
    ['drops the Location Unknown placeholder', { city: '', state: '' }, { address: '717 S Central Ave', cityState: null }],
    ['is null with nothing at all', { address: null, city: '', state: '' }, null],
  ])('%s', (_label, overrides, expected) => {
    expect(venueAddressParts(makeVenue(overrides))).toEqual(expected)
  })
})

describe('venueDirectionsUrl', () => {
  it('searches the venue by name and address', () => {
    expect(venueDirectionsUrl(makeVenue())).toContain(
      encodeURIComponent('Last Exit Live, 717 S Central Ave, Phoenix, AZ')
    )
  })

  it.each<[string, Partial<VenueResponse>]>([
    ['an unverified venue', { verified: false }],
    ['a venue with nothing to search for', { name: ' ', address: null, city: '', state: '' }],
  ])('is null for %s', (_label, overrides) => {
    expect(venueDirectionsUrl(makeVenue(overrides))).toBeNull()
  })
})

describe('showSceneLink', () => {
  it('links the venue scene by its slug', () => {
    expect(
      showSceneLink(
        makeShow({ scene: { slug: 'phoenix-az', city: 'Phoenix', state: 'AZ' } })
      )
    ).toEqual({ href: '/scenes/phoenix-az', city: 'Phoenix' })
  })

  it('is null without a scene or with a blank slug', () => {
    expect(showSceneLink(makeShow())).toBeNull()
    expect(
      showSceneLink(makeShow({ scene: { slug: ' ', city: 'Phoenix', state: 'AZ' } }))
    ).toBeNull()
  })
})

describe('showActionRows', () => {
  const scene = { slug: 'phoenix-az', city: 'Phoenix', state: 'AZ' }

  it.each<[string, Partial<ShowResponse>, TicketOffer | null, boolean, ReturnType<typeof showActionRows>]>([
    ['no ticket link', {}, null, false,
      { show: ['save', 'calendar', 'collection', 'share'], venue: ['directions', 'follow', 'more-at'] }],
    ['a linked ticket offer leads with Buy Tickets', {}, LINKED_OFFER, false,
      { show: ['buy', 'save', 'calendar', 'collection', 'share'], venue: ['directions', 'follow', 'more-at'] }],
    // The status line names the vendor instead; the anchor is withheld.
    ['an unpaid referral renders no Buy Tickets', {}, UNLINKED_OFFER, false,
      { show: ['save', 'calendar', 'collection', 'share'], venue: ['directions', 'follow', 'more-at'] }],
    ['a venue-less show has no venue row', { venues: [] }, null, false,
      { show: ['save', 'calendar', 'collection', 'share'], venue: [] }],
    ['an unverified venue offers no directions', { venues: [makeVenue({ verified: false })] }, null, false,
      { show: ['save', 'calendar', 'collection', 'share'], venue: ['follow', 'more-at'] }],
    ['a slug-less venue has no more-at link', { venues: [makeVenue({ slug: '' })] }, null, false,
      { show: ['save', 'calendar', 'collection', 'share'], venue: ['directions', 'follow'] }],
    // `More at →` with nothing between the words and the arrow names nothing.
    ['a venue with a blank name has no more-at link', { venues: [makeVenue({ name: '  ' })] }, null, false,
      { show: ['save', 'calendar', 'collection', 'share'], venue: ['directions', 'follow'] }],
    ['the scene closes the venue row when history has no LAST TIME HERE', { scene }, null, false,
      { show: ['save', 'calendar', 'collection', 'share'], venue: ['directions', 'follow', 'more-at', 'scene'] }],
    ['the scene goes to history when LAST TIME HERE renders', { scene }, null, true,
      { show: ['save', 'calendar', 'collection', 'share'], venue: ['directions', 'follow', 'more-at'] }],
  ])('%s', (_label, overrides, offer, sceneInHistory, expected) => {
    expect(showActionRows({ show: makeShow(overrides), offer, sceneInHistory })).toEqual(expected)
  })
})

describe('showHeaderHasAside', () => {
  it.each<[boolean, boolean, boolean]>([
    [true, true, true],
    [true, false, true],
    [false, true, true],
    [false, false, false],
  ])('flyer %s, players %s: right column %s', (hasFlyer, hasPlayers, expected) => {
    expect(showHeaderHasAside({ hasFlyer, hasPlayers })).toBe(expected)
  })
})

describe('showHistoryGroups', () => {
  // A label hides with its content, and both are hidden while the archive read
  // is in flight (no neighbours, no lines).
  it.each<[boolean, number, { onThisTour: boolean; lastTimeHere: boolean }]>([
    [false, 0, { onThisTour: false, lastTimeHere: false }],
    [true, 0, { onThisTour: true, lastTimeHere: false }],
    [false, 2, { onThisTour: false, lastTimeHere: true }],
    [true, 1, { onThisTour: true, lastTimeHere: true }],
  ])('neighbour %s, %i lines', (hasPreviousOrNext, recurrenceLineCount, expected) => {
    expect(showHistoryGroups({ hasPreviousOrNext, recurrenceLineCount })).toEqual(expected)
  })
})
