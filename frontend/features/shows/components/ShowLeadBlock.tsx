'use client'

import Link from 'next/link'
import { cn } from '@/lib/utils'
import { entityHref } from '@/lib/entity-slug'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { MiddotSegments } from './MiddotSegments'
import { venueFactSegments } from './showVenueFacts'
import { ticketLineSegments } from './showTicketLine'
import { showLeadLine, venueAddressParts } from './showHeaderRules'
import type { TicketOffer } from '@/lib/tickets/ticketVendors'
import type { ShowLifecycleState } from '@/lib/utils/showTiming'
import type { ShowResponse, VenueResponse } from '../types'

interface ShowLeadBlockProps {
  show: ShowResponse
  /**
   * Server-computed, threaded from the route. The status line's sale state is
   * a present-tense claim, and only the lifecycle can say whether the present
   * tense applies.
   */
  lifecycle: ShowLifecycleState
  /**
   * `showTicketOffer(show, lifecycle)`, derived ONCE by the header and handed
   * to both this block and the action rows: the vendor named on the status
   * line and the Buy Tickets anchor are mutually exclusive, and two
   * derivations would agree only by coincidence.
   */
  offer: TicketOffer | null
}

/**
 * When and where, then what it costs: the information block directly under
 * the bill.
 *
 * Four lines, each degrading to omission when its data is absent: the lead
 * line (`8PM at {venue}`), the venue's address, the venue facts line
 * (capacity, age, doors and music), and the ticket status line (sale state,
 * prices, seller).
 *
 * Every venue fact is read from `show.venues[0]` HERE rather than accepted as
 * a prop, so the facts line (whose age and doors segments read the SHOW) can
 * never be printed beside a venue the show does not belong to.
 */
export function ShowLeadBlock({ show, lifecycle, offer }: ShowLeadBlockProps) {
  const lead = showLeadLine(show)
  const venue = show.venues[0]
  const address = venue ? venueAddressParts(venue) : null
  const factSegments = venue ? venueFactSegments(show, venue) : []
  const ticketSegments = ticketLineSegments(show, lifecycle, offer)

  if (!lead && !address && factSegments.length === 0 && ticketSegments.length === 0) {
    return null
  }

  return (
    <div className="mt-5 flex flex-col gap-1" data-testid="show-lead-block">
      {lead && (
        <p
          data-testid="show-lead-line"
          className="text-xl font-semibold break-words"
        >
          {/* Proportional numerals: the line is set in the body face, whose
              tabular figures also widen the colon, so "7:30PM" would print as
              "7 : 30PM". Nothing here lines up in a column. */}
          {lead.startTime && <span>{lead.startTime}</span>}
          {/* "at" is real text, not decoration: it is the word that makes the
              line read as one statement, aloud as on screen. The spaces are
              their own text nodes so the words never run together. */}
          {lead.startTime && lead.venue && (
            <>
              {' '}
              <span className="font-medium text-muted-foreground">at</span>{' '}
            </>
          )}
          {lead.venue && <LeadVenueName venue={lead.venue} />}
        </p>
      )}

      {/* `venue-location` and `venue-address` address the slots, not the
          strings: the bill above prints each act's hometown, so city and state
          text is not unique on this page. */}
      {address && (
        <span
          data-testid="venue-location"
          className="text-sm text-muted-foreground break-words"
        >
          {address.address && (
            <span data-testid="venue-address">{address.address}</span>
          )}
          {address.address && address.cityState && ', '}
          {address.cityState}
        </span>
      )}

      <MiddotSegments
        segments={factSegments}
        data-testid="venue-facts"
        className="font-data text-sm text-muted-foreground"
      />

      <MiddotSegments
        segments={ticketSegments}
        data-testid="ticket-line"
        className="mt-1 font-data text-sm font-medium break-words"
      />
    </div>
  )
}

/**
 * The venue's name in the lead line, linked to its page. A venue with no slug
 * prints as text in the same colour: `venues.slug` can be empty, and
 * `/venues/` is the directory, not this room.
 */
function LeadVenueName({ venue }: { venue: VenueResponse }) {
  const href = entityHref('/venues', venue.slug)
  if (!href) {
    return <span className="text-link">{venue.name}</span>
  }
  return (
    <Link
      href={href}
      // The line's own weight: the venue is half of one statement here, not a
      // name set apart from it.
      className={cn(ENTITY_LINK_CLASS.accent, 'font-semibold')}
    >
      {venue.name}
    </Link>
  )
}
