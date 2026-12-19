import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { ShowLifecycleState } from '@/lib/utils/showTiming'
import type { ShowResponse, VenueResponse } from '../types'
import { ShowLeadBlock } from './ShowLeadBlock'
import { showTicketOffer } from './showTicketLine'
import { venueFactSegments } from './showVenueFacts'

function makeVenue(overrides: Partial<VenueResponse> = {}): VenueResponse {
  return {
    id: 1,
    slug: 'salt-shed',
    name: 'Salt Shed',
    address: '1357 N Elston Ave',
    city: 'Chicago',
    state: 'IL',
    timezone: 'America/Chicago',
    verified: true,
    ...overrides,
  }
}

function makeShow(overrides: Partial<ShowResponse> = {}): ShowResponse {
  return {
    id: 1,
    slug: 'test-show',
    title: 'Test Show',
    event_date: '2026-08-13T01:00:00Z',
    status: 'approved',
    is_sold_out: false,
    is_cancelled: false,
    venues: [makeVenue()],
    artists: [],
    created_at: '2026-07-12T12:00:00Z',
    updated_at: '2026-07-12T12:00:00Z',
    ...overrides,
  }
}

/** A show whose only venue is `venue`, the shape the block reads. */
function showAt(
  venue: VenueResponse,
  overrides: Partial<ShowResponse> = {}
): ShowResponse {
  return makeShow({ venues: [venue], ...overrides })
}

describe('venueFactSegments', () => {
  it('renders capacity with a grouping comma and the ~ that marks a community estimate', () => {
    const venue = makeVenue({ capacity: 3600 })
    expect(venueFactSegments(showAt(venue), venue)).toContain('CAP ~3,600')
  })

  it('omits capacity when unknown or zero', () => {
    const unknown = makeVenue({ capacity: null })
    expect(venueFactSegments(showAt(unknown), unknown)).toEqual([])
    const zero = makeVenue({ capacity: 0 })
    expect(venueFactSegments(showAt(zero), zero)).toEqual([])
  })

  it('marks the event age as an override over the house default when they differ', () => {
    const venue = makeVenue({ age_policy: 'all ages' })
    expect(
      venueFactSegments(showAt(venue, { age_requirement: '17+' }), venue)
    ).toContain('17+ (event override; house default all ages)')
  })

  it('collapses the age fragment when override and house default agree', () => {
    const venue = makeVenue({ age_policy: '21+' })
    const segments = venueFactSegments(
      showAt(venue, { age_requirement: '21+' }),
      venue
    )
    expect(segments).toContain('21+')
    expect(segments.join(' ')).not.toContain('override')
  })

  it('renders the house default alone when the show has no override', () => {
    const venue = makeVenue({ age_policy: 'all ages' })
    expect(venueFactSegments(showAt(venue), venue)).toContain('all ages')
  })

  // Same copy rules as the status stripe: venue-local clock register, and the
  // line hangs off doors; see doorsMusicFactSegment.
  it('renders announced doors and a later music time venue-local in the stripe register', () => {
    const venue = makeVenue()
    const segments = venueFactSegments(
      showAt(venue, {
        // 7 PM / 9 PM Aug 12 in Chicago; the show itself starts at 8 PM.
        doors_at: '2026-08-13T00:00:00Z',
        music_at: '2026-08-13T02:00:00Z',
      }),
      venue
    )
    expect(segments).toContain('DOORS 7PM / MUSIC 9PM')
  })

  // The header states the start time once, on its lead line; a MUSIC time at
  // the start instant would print it a second time four lines down.
  it('drops a MUSIC time equal to the start time and keeps doors', () => {
    const venue = makeVenue()
    const segments = venueFactSegments(
      showAt(venue, {
        doors_at: '2026-08-13T00:00:00Z',
        music_at: '2026-08-13T01:00:00Z',
      }),
      venue
    )
    expect(segments).toContain('DOORS 7PM')
    expect(segments.join(' ')).not.toContain('MUSIC')
  })

  it('renders doors alone when only doors is announced', () => {
    const venue = makeVenue()
    expect(
      venueFactSegments(showAt(venue, { doors_at: '2026-08-13T00:00:00Z' }), venue)
    ).toContain('DOORS 7PM')
  })

  it('drops a lone music time; half a schedule is not a statement', () => {
    const venue = makeVenue()
    expect(
      venueFactSegments(showAt(venue, { music_at: '2026-08-13T01:00:00Z' }), venue)
    ).toEqual([])
  })

  it('prints no clock when the venue timezone is a guess', () => {
    // No resolvable zone: no venue timezone and a state outside the US map.
    const venue = makeVenue({ timezone: null, state: 'Berlin' })
    expect(
      venueFactSegments(showAt(venue, { doors_at: '2026-08-13T00:00:00Z' }), venue)
    ).toEqual([])
  })
})

/** The block as the header renders it: the offer derived from the same show. */
function renderBlock(
  show: ShowResponse,
  lifecycle: ShowLifecycleState = 'upcoming'
) {
  return render(
    <ShowLeadBlock
      show={show}
      lifecycle={lifecycle}
      offer={showTicketOffer(show, lifecycle)}
    />
  )
}

describe('ShowLeadBlock', () => {
  describe('the lead line', () => {
    // The owner's option B: the time, then the venue as a link, as one line
    // directly under the bill.
    it('reads the time, then the venue as a link', () => {
      renderBlock(makeShow())

      expect(screen.getByTestId('show-lead-line')).toHaveTextContent(
        '8PM at Salt Shed'
      )
      expect(
        screen.getByRole('link', { name: 'Salt Shed' })
      ).toHaveAttribute('href', '/venues/salt-shed')
    })

    // The page refuses an hour on a guessed zone; the line is the venue alone
    // rather than "at Salt Shed" with nothing before it.
    it('is the venue alone when there is no hour to print', () => {
      renderBlock(showAt(makeVenue({ timezone: null, state: 'Berlin' })))

      expect(screen.getByTestId('show-lead-line').textContent).toBe(
        'Salt Shed'
      )
    })

    // The body face's tabular figures widen the colon ("7 : 30PM"), and no
    // other number sits above or below this one to line up with.
    it('sets the time in proportional numerals', () => {
      renderBlock(makeShow())

      // On the time, on the line, or on anything around the line: tabular
      // figures on an ancestor would widen the venue's punctuation too.
      const line = screen.getByTestId('show-lead-line')
      expect(line.querySelector('.tabular-nums')).toBeNull()
      expect(line.closest('.tabular-nums')).toBeNull()
    })

    it('is the time alone for a venue-less show', () => {
      renderBlock(makeShow({ venues: [], state: 'IL' }))

      expect(screen.getByTestId('show-lead-line').textContent).toBe('8PM')
    })

    it('is absent with neither an hour nor a venue', () => {
      renderBlock(makeShow({ venues: [], state: '' }))

      expect(screen.queryByTestId('show-lead-line')).not.toBeInTheDocument()
    })

    // A venue row whose name is blank is a modelled case; "8PM at" with
    // nothing after it would be a sentence with a hole in it.
    it('drops a venue with a blank name', () => {
      renderBlock(showAt(makeVenue({ name: '   ' })))

      expect(screen.getByTestId('show-lead-line').textContent).toBe('8PM')
    })

    // `/venues/` is the directory, not this room.
    it('prints a slug-less venue as text in the link colour', () => {
      renderBlock(showAt(makeVenue({ slug: '' })))

      expect(
        screen.queryByRole('link', { name: 'Salt Shed' })
      ).not.toBeInTheDocument()
      const name = screen.getByText('Salt Shed')
      expect(name.tagName).toBe('SPAN')
      expect(name.className.split(' ')).toContain('text-link')
    })
  })

  describe('the address line', () => {
    it('prints the street address with the city and state after it', () => {
      renderBlock(makeShow())

      expect(screen.getByTestId('venue-address')).toHaveTextContent(
        '1357 N Elston Ave'
      )
      expect(screen.getByTestId('venue-location')).toHaveTextContent(
        '1357 N Elston Ave, Chicago, IL'
      )
    })

    // The production defect the owner reported: an ingested address that
    // already carries the postal line printed the city and state twice.
    it('prints the city and state once when the address already ends with them', () => {
      renderBlock(
        showAt(
          makeVenue({
            address: '717 S Central Ave, Phoenix, AZ 85003',
            city: 'Phoenix',
            state: 'AZ',
          })
        )
      )

      expect(screen.getByTestId('venue-location').textContent).toBe(
        '717 S Central Ave, Phoenix, AZ 85003'
      )
    })

    // An unverified venue's street address arrives redacted server-side; the
    // line says less rather than leaving a stray comma.
    it('degrades to city and state when the address is absent', () => {
      renderBlock(showAt(makeVenue({ address: null })))

      expect(screen.queryByTestId('venue-address')).not.toBeInTheDocument()
      expect(screen.getByTestId('venue-location').textContent?.trim()).toBe(
        'Chicago, IL'
      )
    })

    // formatLocation's stand-alone placeholder must not be spliced into the
    // middle of an address line.
    it('drops the location segment rather than printing Location Unknown mid-line', () => {
      renderBlock(showAt(makeVenue({ city: '', state: '' })))

      expect(screen.getByTestId('venue-location')).toHaveTextContent(
        '1357 N Elston Ave'
      )
      expect(screen.getByTestId('venue-location').textContent).not.toContain(
        'Location Unknown'
      )
      expect(
        screen.getByTestId('venue-location').textContent?.trim().endsWith(',')
      ).toBe(false)
    })
  })

  describe('the facts and status lines', () => {
    it('hides the facts line entirely when no fact survives', () => {
      renderBlock(makeShow())
      expect(screen.queryByTestId('venue-facts')).not.toBeInTheDocument()
    })

    it('separates surviving facts with middots', () => {
      renderBlock(
        showAt(makeVenue({ capacity: 3600 }), { age_requirement: '17+' })
      )
      expect(screen.getByTestId('venue-facts')).toHaveTextContent(
        'CAP ~3,600 · 17+'
      )
    })

    it('renders the price split into the status line the page shows', () => {
      renderBlock(makeShow({ price: 35, door_price: 40 }))
      expect(screen.getByTestId('ticket-line')).toHaveTextContent(
        '$35 ADV · DOOR $40'
      )
    })

    // The hour is said once, on the lead line; the status line carries the
    // sale state, the prices and the seller.
    it('states the start time on the lead line and nowhere else in the block', () => {
      renderBlock(
        makeShow({ price: 25, ticket_url: 'https://www.ticketweb.com/event/2' })
      )

      expect(screen.getByTestId('ticket-line')).toHaveTextContent(
        'ON SALE · $25 · TicketWeb'
      )
      expect(screen.getAllByText(/\b8PM\b/)).toHaveLength(1)
      expect(screen.getByTestId('show-lead-line')).toHaveTextContent('8PM')
    })

    // Information order: when and where, the address, the facts, then the
    // status line.
    it('reads lead line, address, facts, status line in that order', () => {
      renderBlock(
        showAt(makeVenue({ capacity: 3600 }), { price: 25 })
      )
      const order = [
        screen.getByTestId('show-lead-line'),
        screen.getByTestId('venue-location'),
        screen.getByTestId('venue-facts'),
        screen.getByTestId('ticket-line'),
      ]
      for (let i = 1; i < order.length; i++) {
        expect(
          order[i - 1].compareDocumentPosition(order[i]) &
            Node.DOCUMENT_POSITION_FOLLOWING
        ).toBeTruthy()
      }
    })
  })
})
