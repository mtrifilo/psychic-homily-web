import { describe, it, expect } from 'vitest'
import type { ShowLifecycleState } from '@/lib/utils/showTiming'
import type { ShowResponse } from '../types'
import {
  showTicketOffer,
  ticketLineSegments as ticketLineSegmentsWithOffer,
} from './showTicketLine'

/**
 * The line as the row renders it: the offer derived from the same show and
 * lifecycle, which is the only pairing the production caller ever passes.
 */
function ticketLineSegments(
  show: ShowResponse,
  lifecycle: ShowLifecycleState
): string[] {
  return ticketLineSegmentsWithOffer(
    show,
    lifecycle,
    showTicketOffer(show, lifecycle)
  )
}

function makeShow(overrides: Partial<ShowResponse> = {}): ShowResponse {
  return {
    id: 1,
    slug: 'test-show',
    title: '',
    // 8 PM Aug 12 in Chicago.
    event_date: '2026-08-13T01:00:00Z',
    status: 'approved',
    is_sold_out: false,
    is_cancelled: false,
    venues: [
      {
        id: 1,
        slug: 'salt-shed',
        name: 'Salt Shed',
        city: 'Chicago',
        state: 'IL',
        timezone: 'America/Chicago',
        verified: true,
      },
    ],
    artists: [],
    created_at: '2026-07-12T12:00:00Z',
    updated_at: '2026-07-12T12:00:00Z',
    ...overrides,
  }
}

describe('ticketLineSegments', () => {
  // The hour is the lead line's (`8PM at {venue}`), so the header states it
  // once. This line carries what getting in costs and where; the start time's
  // own register and refusal rules are tested with `showStartTime`.
  it('carries no start time, even when the venue zone is known', () => {
    const segments = ticketLineSegments(
      makeShow({ price: 35, ticket_url: 'https://tix.example/1' }),
      'upcoming'
    )
    expect(segments).toEqual(['ON SALE', '$35', 'tix.example'])
    expect(segments.some(segment => /\d(AM|PM)/.test(segment))).toBe(false)
  })

  it('claims ON SALE only when there is somewhere to buy', () => {
    expect(ticketLineSegments(makeShow(), 'upcoming')).not.toContain('ON SALE')
    expect(
      ticketLineSegments(makeShow({ ticket_url: 'https://tix.example/1' }), 'upcoming')
    ).toContain('ON SALE')
  })

  it('swaps the sale state for SOLD OUT', () => {
    const segments = ticketLineSegments(makeShow({ ticket_url: 'https://tix.example/1', is_sold_out: true }), 'upcoming')
    expect(segments).toContain('SOLD OUT')
    expect(segments).not.toContain('ON SALE')
  })

  // The stripe says CANCELLED at the top of the page; this line must not
  // argue with it.
  it('never claims ON SALE for a cancelled show', () => {
    expect(
      ticketLineSegments(makeShow({ ticket_url: 'https://tix.example/1', is_cancelled: true }), 'upcoming')
    ).not.toContain('ON SALE')
  })

  // Cancellation outranks sold-out: "SOLD OUT" asserts the event is
  // happening, and the stripe above says it is not.
  it('makes no sale claim at all for a cancelled show that is also sold out', () => {
    const segments = ticketLineSegments(
      makeShow({
        ticket_url: 'https://tix.example/1',
        is_cancelled: true,
        is_sold_out: true,
      }),
      'upcoming'
    )
    expect(segments).not.toContain('SOLD OUT')
    expect(segments).not.toContain('ON SALE')
  })

  // Both sale-state claims are present tense; the archive is most of the
  // corpus and stale flags/urls survive the date.
  it('makes no sale claim on a past show, sold out included', () => {
    expect(
      ticketLineSegments(makeShow({ ticket_url: 'https://tix.example/1' }), 'past')
    ).not.toContain('ON SALE')
    expect(
      ticketLineSegments(makeShow({ is_sold_out: true }), 'past')
    ).not.toContain('SOLD OUT')
  })

  // The locked PAST mock's line: what entry cost, then the closed door,
  // in that order.
  it('closes a past line with NO LONGER AVAILABLE after the price', () => {
    const segments = ticketLineSegments(
      makeShow({ price: 35, ticket_url: 'https://tix.example/1' }),
      'past'
    )
    expect(segments).toEqual(['$35', 'NO LONGER AVAILABLE'])
  })

  // NO LONGER AVAILABLE is the past tense of ON SALE, so it is said when a
  // past line has a purchase to close out and stays silent when it does not:
  // a line that never said ON SALE has nothing to un-say. Every row's reason
  // is its label.
  const SOLD = { price: 35, ticket_url: 'https://tix.example/1' }
  it.each<[string, Partial<ShowResponse>, ShowLifecycleState, boolean]>([
    ['a stored ticket url alone is a purchase', { ticket_url: 'https://tix.example/1' }, 'past', true],
    ['a price alone is a purchase', { price: 35 }, 'past', true],
    ['a free show with no link never opened a sale', { price: 0 }, 'past', false],
    // A link outranks a zero price: a free RSVP or guestlist IS a reservation
    // to close out, so this is the one "Free" line that closes.
    ['a free show with an rsvp link did open one', { price: 0, ticket_url: 'https://rsvp.example/1' }, 'past', true],
    ['neither field means no commerce to close', {}, 'past', false],
    // The flag this test matrix most easily forgets: an ingested show an
    // admin marked sold out can carry no price and no link, and its line read
    // `SOLD OUT` until the show ended. It must close, not fall silent.
    ['a sold-out flag alone is a sale to close', { is_sold_out: true }, 'past', true],
    // getShowLifecycleState returns 'past' for an unreadable date. The stripe
    // renders nothing at all for that show, so this line must not announce a
    // closed door the page cannot date.
    ['an unreadable date is not evidence of pastness', { ...SOLD, event_date: 'not-a-date' }, 'past', false],
    ['an empty date is not evidence of pastness', { ...SOLD, event_date: '' }, 'past', false],
    ['a whitespace-only url is storable, and is not a purchase', { ticket_url: '   ' }, 'past', false],
    // Cancellation outranks the past register exactly as it outranks the
    // present-tense pair: the stripe says CANCELLED and never PAST SHOW, so
    // this line must not answer in the other state's words.
    ['cancellation outranks the past register', { ...SOLD, is_cancelled: true }, 'past', false],
    // The closing statement is the PAST register's alone; both live states
    // still have a sale state of their own to make.
    ['an upcoming show still has a live sale state', SOLD, 'upcoming', false],
    ['a show tonight still has a live sale state', SOLD, 'today', false],
  ])('%s', (_reason, overrides, lifecycle, saysIt) => {
    const segments = ticketLineSegments(makeShow(overrides), lifecycle)
    expect(segments.includes('NO LONGER AVAILABLE')).toBe(saysIt)
  })

  // The backend stores the field untrimmed and ingest skips the validator,
  // so a whitespace-only url is storable, and is not somewhere to buy.
  it('never claims ON SALE on a whitespace-only ticket url', () => {
    expect(
      ticketLineSegments(makeShow({ ticket_url: '   ' }), 'upcoming')
    ).not.toContain('ON SALE')
  })

  it('renders the single price, whole dollars without cents', () => {
    expect(ticketLineSegments(makeShow({ price: 35 }), 'upcoming')).toContain('$35')
    expect(
      ticketLineSegments(makeShow({ price: 12.5 }), 'upcoming')
    ).toContain('$12.50')
  })

  it('renders a zero price as Free', () => {
    expect(ticketLineSegments(makeShow({ price: 0 }), 'upcoming')).toContain('Free')
  })

  it('omits the price segment when no price is known', () => {
    const segments = ticketLineSegments(
      makeShow({ price: null, door_price: null }),
      'upcoming'
    )
    expect(segments.join(' ')).not.toContain('$')
  })

  // PSY-1864: the advance/door split. ADV and DOOR are disambiguators, so
  // they appear only when there are two numbers to tell apart.
  it('qualifies the pair as ADV and DOOR when both prices are known', () => {
    const segments = ticketLineSegments(
      makeShow({ price: 35, door_price: 40 }),
      'upcoming'
    )
    expect(segments).toContain('$35 ADV')
    expect(segments).toContain('DOOR $40')
    // The mock's order: advance leads, door follows.
    expect(segments.indexOf('$35 ADV')).toBeLessThan(
      segments.indexOf('DOOR $40')
    )
  })

  it('leaves a lone advance price bare', () => {
    const segments = ticketLineSegments(
      makeShow({ price: 35, door_price: null }),
      'upcoming'
    )
    expect(segments).toContain('$35')
    expect(segments.join(' ')).not.toContain('ADV')
    expect(segments.join(' ')).not.toContain('DOOR')
  })

  it('leaves a lone door price bare', () => {
    const segments = ticketLineSegments(
      makeShow({ price: null, door_price: 40 }),
      'upcoming'
    )
    expect(segments).toContain('$40')
    expect(segments.join(' ')).not.toContain('DOOR')
  })

  // Zero is a price, not silence, on either side of the split.
  it('spells a free advance against a paid door', () => {
    const segments = ticketLineSegments(
      makeShow({ price: 0, door_price: 10 }),
      'upcoming'
    )
    expect(segments).toContain('Free ADV')
    expect(segments).toContain('DOOR $10')
  })

  it('spells a free door against a paid advance', () => {
    const segments = ticketLineSegments(
      makeShow({ price: 10, door_price: 0 }),
      'upcoming'
    )
    expect(segments).toContain('$10 ADV')
    expect(segments).toContain('DOOR Free')
  })

  // Nothing stops a curator (or an importer) recording the same number twice.
  // `$35 ADV · DOOR $35` spends two qualifiers to say one thing.
  it('collapses an equal advance and door price to one bare segment', () => {
    const segments = ticketLineSegments(
      makeShow({ price: 35, door_price: 35 }),
      'upcoming'
    )
    expect(segments).toContain('$35')
    expect(segments.join(' ')).not.toContain('ADV')
    expect(segments.join(' ')).not.toContain('DOOR')
  })

  it('collapses an equal free advance and free door', () => {
    const segments = ticketLineSegments(
      makeShow({ price: 0, door_price: 0 }),
      'upcoming'
    )
    expect(segments).toContain('Free')
    expect(segments.join(' ')).not.toContain('ADV')
  })

  it('drops the cents on both halves of the split', () => {
    const segments = ticketLineSegments(
      makeShow({ price: 12.5, door_price: 15 }),
      'upcoming'
    )
    expect(segments).toContain('$12.50 ADV')
    expect(segments).toContain('DOOR $15')
  })

  // The venue facts line owns the age fact, but a venue-less show prints no
  // facts line, so this line falls back and "21+" cannot vanish from the page.
  it('carries the age requirement only for a venue-less show', () => {
    expect(
      ticketLineSegments(makeShow({ venues: [], age_requirement: '21+' }), 'upcoming')
    ).toContain('21+')
    expect(
      ticketLineSegments(makeShow({ age_requirement: '21+' }), 'upcoming')
    ).not.toContain('21+')
  })
})

// A stored value that names no HOST is not somewhere to buy: there is no
// anchor to render and no vendor to name, so the line must not claim ON SALE
// and then point the reader nowhere. `ticket_url` is open contribution, and
// `repairTicketUrl` turns a script-bearing value into an absolute-looking one.
describe('ticketLineSegments with a hostless ticket url', () => {
  it.each(['https://', '/', 'javascript:alert(1)'])(
    'says nothing about a sale for %s',
    ticket_url => {
      const segments = ticketLineSegments(
        makeShow({ ticket_url, price: 25 }),
        'upcoming'
      )
      expect(segments).not.toContain('ON SALE')
      expect(segments).toEqual(['$25'])
    }
  )

  // NO LONGER AVAILABLE is the past tense of ON SALE, so the two must agree
  // about what counted as a sale. A priceless past show whose only commerce
  // was a hostless url has nothing to un-say.
  it.each(['https://', '/', 'javascript:alert(1)'])(
    'has nothing to close out in the past register for %s',
    ticket_url => {
      const segments = ticketLineSegments(
        makeShow({ ticket_url }),
        'past'
      )
      expect(segments).not.toContain('NO LONGER AVAILABLE')
    }
  )
})

describe('showTicketOffer with an admin-approved link', () => {
  const link = 'https://www.ticketweb.com/event/a/1?pl=x'
  const approved = { price: 15, ticket_url: link, show_ticket_link: true }

  it('links it, and drops the vendor name the link replaces', () => {
    const show = makeShow(approved)
    expect(showTicketOffer(show, 'upcoming')).toMatchObject({
      linked: true,
      href: link,
    })
    expect(ticketLineSegments(show, 'upcoming')).toEqual(['ON SALE', '$15'])
  })

  it('stays withheld without the approval', () => {
    const show = makeShow({ ...approved, show_ticket_link: false })
    expect(showTicketOffer(show, 'upcoming')?.linked).toBe(false)
  })

  it('offers nothing on a past, cancelled or sold-out show', () => {
    expect(showTicketOffer(makeShow(approved), 'past')).toBeNull()
    for (const state of [{ is_cancelled: true }, { is_sold_out: true }]) {
      const show = makeShow({ ...approved, ...state })
      expect(showTicketOffer(show, 'upcoming')).toBeNull()
    }
  })
})
