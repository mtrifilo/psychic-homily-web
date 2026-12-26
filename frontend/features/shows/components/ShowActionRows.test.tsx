import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import type { ShowLifecycleState } from '@/lib/utils/showTiming'
import type { ShowResponse, VenueResponse } from '../types'

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ isAuthenticated: false, user: undefined }),
}))

// The first-save hint reads the query client, which this render-only test
// does not mount; the hint's own behaviour is covered in
// SaveButton.firstSaveHint.test and useFirstSaveHint.test.
vi.mock('../hooks/useFirstSaveHint', async importOriginal => ({
  ...(await importOriginal<typeof import('../hooks/useFirstSaveHint')>()),
  useShouldOpenFirstSaveHint: () => async () => false,
  useStampFirstSaveHint: () => ({ mutate: vi.fn() }),
}))

// The save bracket reads the router for its login redirect; there is no app
// router mounted in a render-only test.
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn() }),
  usePathname: () => '/shows/test-show',
}))

vi.mock('../hooks/useSavedShows', async importOriginal => ({
  // A superset of the real module: partial mocks fail at import for any
  // constant a transitive reader takes at module scope.
  ...(await importOriginal<typeof import('../hooks/useSavedShows')>()),
  useSaveShow: () => ({ mutate: vi.fn(), isPending: false }),
  useShowSaveCount: () => ({ data: undefined }),
  useSaveShowToggle: () => ({
    isLoading: false,
    toggle: vi.fn(),
    error: null,
  }),
}))

// The collection affordance needs a QueryClientProvider this render-only
// test doesn't mount, and the share affordance self-hides in jsdom (no
// clipboard/share capability); both behaviours are covered in their own
// test files.
vi.mock('@/components/shared', async importOriginal => ({
  ...(await importOriginal<typeof import('@/components/shared')>()),
  AddToCollectionButton: ({ entityName }: { entityName: string }) => (
    <button data-testid="add-to-collection" data-entity-name={entityName}>
      [Add to collection]
    </button>
  ),
  ShareButton: ({ path }: { path: string | null }) => (
    <button data-testid="share-button" data-path={path ?? ''}>
      [Share]
    </button>
  ),
}))

// The venue row's follow affordance needs a QueryClientProvider; its own
// behaviour is covered in FollowButton.test. The mock surfaces the props this
// row is responsible for getting right, the follow ENTITY TYPE especially,
// which must be the PLURAL route segment.
vi.mock('@/components/shared/FollowButton', () => ({
  FollowButton: ({
    entityType,
    bracketLabel,
  }: {
    entityType: string
    bracketLabel?: string
  }) => (
    <button data-testid="follow-venue" data-entity-type={entityType}>
      [{bracketLabel ?? 'Follow'}]
    </button>
  ),
}))

import { ShowActionRows } from './ShowActionRows'
import { ShowLeadBlock } from './ShowLeadBlock'
import { showTicketOffer } from './showTicketLine'

/**
 * The status line and the action rows as the header composes them: ONE offer,
 * derived from the same show and lifecycle, handed to both. The vendor named
 * on the line and the Buy Tickets anchor in the row are mutually exclusive, so
 * these tests read both halves together.
 */
function TicketBlocks({
  show,
  lifecycle,
  sceneInHistory = false,
}: {
  show: ShowResponse
  lifecycle: ShowLifecycleState
  sceneInHistory?: boolean
}) {
  const offer = showTicketOffer(show, lifecycle)
  return (
    <>
      <ShowLeadBlock show={show} lifecycle={lifecycle} offer={offer} />
      <ShowActionRows
        show={show}
        lifecycle={lifecycle}
        offer={offer}
        sceneInHistory={sceneInHistory}
      />
    </>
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

/** A show whose only venue is `venue`, the shape the venue row reads. */
function showAt(
  venue: VenueResponse,
  overrides: Partial<ShowResponse> = {}
): ShowResponse {
  return makeShow({ venues: [venue], ...overrides })
}

/** Renders the rows alone, with no ticket offer. */
function renderRows(show: ShowResponse, sceneInHistory = false) {
  return render(
    <ShowActionRows
      show={show}
      lifecycle="upcoming"
      offer={null}
      sceneInHistory={sceneInHistory}
    />
  )
}

/** Each element opens after the one before it in the document. */
function expectInOrder(elements: HTMLElement[]) {
  for (let i = 1; i < elements.length; i++) {
    expect(
      elements[i - 1].compareDocumentPosition(elements[i]) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  }
}

describe('the ticket offer across the status line and the THIS SHOW row', () => {
  /** The status line above the action rows, read as flat text. */
  function ticketLine(): string {
    return screen.getByTestId('ticket-line').textContent ?? ''
  }

  // THE PAID-REFERRAL RULE, with no partner ID configured: an outbound vendor
  // anchor is withheld and the vendor is NAMED on the line instead, so the
  // reader still knows where the ticket is sold.
  it('names a known vendor and renders no link without a partner ID', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 25, ticket_url: 'https://www.ticketweb.com/event/2' })}
      />
    )

    expect(
      screen.queryByRole('link', { name: /Buy tickets/i })
    ).not.toBeInTheDocument()
    expect(ticketLine()).toContain('$25')
    expect(ticketLine()).toContain('TicketWeb')
  })

  // An unrecognized host has no name written down, so the line states the
  // hostname, which is a fact about the URL rather than a claim about a
  // company. `www.` is not part of how a reader names a site.
  it('names an unknown vendor by hostname', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 25, ticket_url: 'https://www.tix.example/1' })}
      />
    )

    expect(
      screen.queryByRole('link', { name: /Buy tickets/i })
    ).not.toBeInTheDocument()
    expect(ticketLine()).toMatch(/(^|·\s)tix\.example($|\s)/)
  })

  // FREE ADMISSION IS THE EXEMPTION: an RSVP link on a show that states a
  // price of zero is not a ticket referral, nobody is paid either way, and the
  // click is the reader's only route in. It links whatever the vendor is.
  it('keeps a free show RSVP link for any vendor', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 0, ticket_url: 'https://rsvp.example/1' })}
      />
    )

    const buy = screen.getByRole('link', { name: /^Buy tickets\b/i })
    expect(buy).toHaveAttribute('href', 'https://rsvp.example/1')
    expect(buy).toHaveAttribute('data-visitor-action', 'ticket_click')
    expect(buy).toHaveAttribute('target', '_blank')
    // `ugc`, not `sponsored`: the destination is contributor-chosen and earns
    // the site nothing, and this is the only outbound ticket link that renders
    // on a build with no partner ID.
    expect(buy).toHaveAttribute('rel', 'noopener noreferrer ugc')
    // Anchored above so the ↗ cannot drift into the announced name, and the
    // new-tab claim must be present exactly once.
    expect(
      buy.getAttribute('aria-label')?.match(/opens in a new tab/g)
    ).toHaveLength(1)
    // The vendor segment belongs to the unlinked state: the locked mock's
    // linked row is the bracket alone.
    expect(ticketLine()).not.toContain('rsvp.example')
  })

  // The ticket link is one bracket among the row's verbs, never louder than
  // the page's internal entity links: no accent colour, no extra weight.
  it('renders Buy Tickets as a plain bracket, no louder than the entity links', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 0, ticket_url: 'https://rsvp.example/1' })}
      />
    )

    const buy = screen.getByRole('link', { name: /^Buy tickets\b/i })
    expect(buy.className).toContain('text-muted-foreground')
    expect(buy.className).not.toMatch(/(^|\s)text-(primary|link)/)
    expect(buy.className).not.toMatch(/(^|\s)font-(medium|semibold|bold)/)
  })

  // Zero is a price, but an unpriced show is not a free one: with no price
  // column stated at all the referral is a referral like any other.
  it('withholds the link for an unpriced show', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ ticket_url: 'https://rsvp.example/1' })}
      />
    )

    expect(
      screen.queryByRole('link', { name: /Buy tickets/i })
    ).not.toBeInTheDocument()
  })

  // A zero advance price beside a real door price still charges for entry.
  it('withholds the link when only the advance price is zero', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 0, door_price: 15, ticket_url: 'https://rsvp.example/1' })}
      />
    )

    expect(
      screen.queryByRole('link', { name: /Buy tickets/i })
    ).not.toBeInTheDocument()
  })

  // Affiliate tagging is a config flip, not a markup change: the same row
  // withholds the anchor today and renders a tagged, qualified one once the
  // environment carries a partner ID.
  describe('with an affiliate partner ID configured', () => {
    beforeEach(() => {
      process.env.NEXT_PUBLIC_IMPACT_PARTNER_ID = '1234567'
    })
    afterEach(() => {
      delete process.env.NEXT_PUBLIC_IMPACT_PARTNER_ID
    })

    it('tags a configured vendor on its own domain and qualifies the link', () => {
      render(
        <TicketBlocks
          lifecycle="upcoming"
          show={makeShow({ ticket_url: 'https://www.ticketweb.com/event/2' })}
        />
      )

      const buy = screen.getByRole('link', { name: /^Buy tickets\b/i })
      expect(buy).toHaveAttribute(
        'href',
        'https://www.ticketweb.com/event/2?irmp=1234567'
      )
      expect(buy).toHaveAttribute('rel', 'noopener noreferrer sponsored')
      expect(ticketLine()).not.toContain('TicketWeb')
    })

    // A planted tag credits somebody else, so `ticketLink` refuses to append
    // ours and the click is not paid for: the anchor is withheld on a vendor
    // that is otherwise configured, and the row names the vendor instead.
    it('withholds the link for a planted tag', () => {
      render(
        <TicketBlocks
          lifecycle="upcoming"
          show={makeShow({
            id: 4242,
            ticket_url: 'https://www.ticketweb.com/event/2?irmp=9999999',
          })}
        />
      )

      expect(
        screen.queryByRole('link', { name: /Buy tickets/i })
      ).not.toBeInTheDocument()
      expect(ticketLine()).toContain('TicketWeb')
    })

    // The partner ID is per NETWORK, and a vendor outside every program can
    // never carry one: a configured build still withholds its link.
    it('withholds the link for a vendor with no affiliate entry', () => {
      render(
        <TicketBlocks
          lifecycle="upcoming"
          show={makeShow({ ticket_url: 'https://tix.example/1' })}
        />
      )

      expect(
        screen.queryByRole('link', { name: /Buy tickets/i })
      ).not.toBeInTheDocument()
      expect(ticketLine()).toMatch(/(^|·\s)tix\.example($|\s)/)
    })
  })

  // The backend stores ticket urls as typed; the repair is scheme-anchored
  // and case-insensitive, not a bare prefix test. Asserted on FREE shows,
  // which are the case where an arbitrary host still renders an anchor to
  // read the repaired href off.
  it('repairs a scheme-less ticket url to https', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 0, ticket_url: 'tix.example/1' })}
      />
    )

    expect(screen.getByRole('link', { name: /Buy tickets/i })).toHaveAttribute(
      'href',
      'https://tix.example/1'
    )
  })

  it('leaves an uppercase scheme alone and repairs protocol-relative urls', () => {
    const { rerender } = render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 0, ticket_url: 'HTTPS://tix.example/1' })}
      />
    )
    expect(screen.getByRole('link', { name: /Buy tickets/i })).toHaveAttribute(
      'href',
      'HTTPS://tix.example/1'
    )

    rerender(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 0, ticket_url: '//tix.example/1' })}
      />
    )
    expect(screen.getByRole('link', { name: /Buy tickets/i })).toHaveAttribute(
      'href',
      'https://tix.example/1'
    )
  })

  // A prefix-passing non-scheme would otherwise ship as a RELATIVE href
  // resolving under /shows/.
  it('prefixes a value that merely starts with the letters http', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 0, ticket_url: 'httpfoo.example/1' })}
      />
    )
    expect(screen.getByRole('link', { name: /Buy tickets/i })).toHaveAttribute(
      'href',
      'https://httpfoo.example/1'
    )
  })

  it('renders no Buy Tickets bracket without a ticket url', () => {
    render(<TicketBlocks lifecycle="upcoming" show={makeShow()} />)
    expect(
      screen.queryByRole('link', { name: /Buy tickets/i })
    ).not.toBeInTheDocument()
  })

  // Shared derivation with the sale-state segment: the bracket must not
  // offer tickets the line above just said are gone or moot.
  it.each([
    ['a sold-out show', { is_sold_out: true }],
    ['a cancelled show', { is_cancelled: true }],
    ['a whitespace-only ticket url', { ticket_url: '   ' }],
  ])('renders no Buy Tickets bracket for %s', (_label, overrides) => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ ticket_url: 'https://tix.example/1', ...overrides })}
      />
    )
    expect(
      screen.queryByRole('link', { name: /Buy tickets/i })
    ).not.toBeInTheDocument()
  })

  // The affordance is the half a stale claim costs a reader money on.
  it('renders no Buy Tickets bracket on a past show', () => {
    render(
      <TicketBlocks
        lifecycle="past"
        show={makeShow({ ticket_url: 'https://tix.example/1' })}
      />
    )
    expect(
      screen.queryByRole('link', { name: /Buy tickets/i })
    ).not.toBeInTheDocument()
  })

  // The calendar affordance (which saves as a side effect) and the save
  // bracket share this row and the same query key.
  it('renders the full THIS SHOW row: save, calendar, collection, share', () => {
    render(<TicketBlocks lifecycle="upcoming" show={makeShow()} />)

    const row = screen.getByRole('group', { name: 'THIS SHOW' })
    expect(within(row).getByText('Add to calendar')).toBeInTheDocument()
    expect(within(row).getByText('Save')).toBeInTheDocument()
    expect(within(row).getByTestId('add-to-collection')).toBeInTheDocument()
    expect(within(row).getByTestId('share-button')).toHaveAttribute(
      'data-path',
      '/shows/test-show'
    )
    expectInOrder([
      within(row).getByText('Save'),
      within(row).getByText('Add to calendar'),
      within(row).getByTestId('add-to-collection'),
      within(row).getByTestId('share-button'),
    ])
  })

  // The owner's option B: Buy Tickets leads the row when there is a link the
  // page may render.
  it('leads the THIS SHOW row with Buy Tickets when there is a link', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({ price: 0, ticket_url: 'https://rsvp.example/1' })}
      />
    )

    const row = screen.getByRole('group', { name: 'THIS SHOW' })
    expectInOrder([
      within(row).getByRole('link', { name: /^Buy tickets\b/i }),
      within(row).getByText('Save'),
      within(row).getByText('Add to calendar'),
      within(row).getByTestId('add-to-collection'),
      within(row).getByTestId('share-button'),
    ])
  })

  // The past register's row: the forward-looking verb goes, the archive verbs
  // stay. Attendance is out of scope and its absence is deliberately NOT
  // asserted — nothing in this tree renders it, so the query could not fail.
  it('drops the calendar verb on a past show and keeps the archive row', () => {
    // Priced, so the rendered line actually carries the past register rather
    // than testing the archive row beside an empty one.
    render(<TicketBlocks lifecycle="past" show={makeShow({ price: 35 })} />)

    expect(screen.getByTestId('ticket-line')).toHaveTextContent(
      'NO LONGER AVAILABLE'
    )
    expect(screen.queryByText('Add to calendar')).not.toBeInTheDocument()
    expect(screen.getByText('Save')).toBeInTheDocument()
    expect(screen.getByTestId('add-to-collection')).toBeInTheDocument()
    expect(screen.getByTestId('share-button')).toBeInTheDocument()
  })

  it('names the collection entry from the bill when the show has no title', () => {
    render(
      <TicketBlocks
        lifecycle="upcoming"
        show={makeShow({
          title: '',
          artists: [
            {
              id: 1,
              slug: 'modest-mouse',
              name: 'Modest Mouse',
              set_type: 'headliner',
              position: 0,
              socials: {},
            },
          ],
        })}
      />
    )

    expect(screen.getByTestId('add-to-collection')).toHaveAttribute(
      'data-entity-name',
      'Modest Mouse'
    )
  })
})

describe('THE VENUE row', () => {
  it('labels its group and holds directions, follow and more-at in that order', () => {
    renderRows(makeShow())

    const row = screen.getByRole('group', { name: 'THE VENUE' })
    expectInOrder([
      within(row).getByRole('link', { name: /^Directions to Salt Shed/ }),
      within(row).getByTestId('follow-venue'),
      within(row).getByRole('link', { name: /More at Salt Shed/ }),
    ])
  })

  // A label hides with its content: no venue, no row and no label.
  it('renders no row and no label for a venue-less show', () => {
    renderRows(makeShow({ venues: [] }))

    expect(
      screen.getByRole('group', { name: 'THIS SHOW' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('group', { name: 'THE VENUE' })
    ).not.toBeInTheDocument()
    expect(screen.queryByText('THE VENUE')).not.toBeInTheDocument()
  })

  it('links Directions to a Google Maps search in a new tab', () => {
    renderRows(showAt(makeVenue()))

    // Names the venue AND the destination app: the component-owned suffix says
    // a new tab opens, but only the call site can say where it lands.
    const directions = screen.getByRole('link', {
      name: /^Directions to Salt Shed on Google Maps\b/,
    })
    expect(directions).toHaveAttribute('target', '_blank')
    expect(directions).toHaveAttribute('rel', 'noopener noreferrer')
    expect(
      directions.getAttribute('aria-label')?.match(/opens in a new tab/g)
    ).toHaveLength(1)
    expect(directions.getAttribute('href')).toBe(
      `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(
        'Salt Shed, 1357 N Elston Ave, Chicago, IL'
      )}`
    )
  })

  // The venue page refuses to map an unverified venue (a name + city search
  // narrows a house show to a door); the show page must apply the same rule.
  it('offers no Directions for an unverified venue', () => {
    renderRows(showAt(makeVenue({ verified: false, address: null })))
    expect(
      screen.queryByRole('link', { name: /Directions/ })
    ).not.toBeInTheDocument()
  })

  // Blank venue names are a modeled case; a Directions bracket pointing at
  // an EMPTY maps query is a dead verb, not an affordance.
  it('offers no Directions when there is nothing to search for', () => {
    renderRows(
      showAt(makeVenue({ name: '  ', address: null, city: '', state: '' }))
    )
    expect(
      screen.queryByRole('link', { name: /Directions/ })
    ).not.toBeInTheDocument()
  })

  // The follow ROUTE segment is plural. Getting it wrong 400s every click,
  // which is the exact bug this pins.
  it('follows through the plural route segment', () => {
    renderRows(makeShow())

    expect(screen.getByTestId('follow-venue')).toHaveAttribute(
      'data-entity-type',
      'venues'
    )
  })

  it('labels the follow affordance with the venue, not the show', () => {
    renderRows(makeShow())
    expect(screen.getByTestId('follow-venue')).toHaveTextContent(
      '[Follow venue]'
    )
  })

  // Following a venue subscribes on its own, so the retired [Notify me]
  // bracket must not come back beside it.
  it('offers one subscribe bracket, not a Follow/Notify pair', () => {
    renderRows(makeShow())
    expect(screen.queryByTestId('notify-me')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /notify/i })
    ).not.toBeInTheDocument()
  })

  it('renders the more-at link only when the venue has a slug', () => {
    const { rerender } = renderRows(makeShow())
    expect(
      screen.getByRole('link', { name: /More at Salt Shed/ })
    ).toHaveAttribute('href', '/venues/salt-shed')

    rerender(
      <ShowActionRows
        show={showAt(makeVenue({ slug: '' }))}
        lifecycle="upcoming"
        offer={null}
        sceneInHistory={false}
      />
    )
    expect(
      screen.queryByRole('link', { name: /More at Salt Shed/ })
    ).not.toBeInTheDocument()
  })

  // With no LAST TIME HERE group to close, the scene link keeps its place
  // beside More at rather than vanishing from the page.
  it('carries More shows in {city} after More at when history has no LAST TIME HERE', () => {
    renderRows(
      makeShow({ scene: { slug: 'chicago-il', city: 'Chicago', state: 'IL' } })
    )
    const moreAt = screen.getByRole('link', { name: /More at Salt Shed/ })
    const sceneLink = screen.getByRole('link', { name: /More shows in Chicago/ })
    expect(sceneLink).toHaveAttribute('href', '/scenes/chicago-il')
    expect(sceneLink).toHaveTextContent('More shows in Chicago →')
    // Siblings: same row, same treatment, More at first.
    expect(sceneLink.parentElement).toBe(moreAt.parentElement)
    expect(sceneLink.className).toBe(moreAt.className)
    expectInOrder([moreAt, sceneLink])
  })

  it('leaves the scene link to LAST TIME HERE when that group renders', () => {
    renderRows(
      makeShow({ scene: { slug: 'chicago-il', city: 'Chicago', state: 'IL' } }),
      true
    )
    expect(
      screen.queryByRole('link', { name: /More shows in/ })
    ).not.toBeInTheDocument()
  })

  it('omits the scene link when no scene serves, keeping More at', () => {
    renderRows(makeShow())
    expect(
      screen.queryByRole('link', { name: /More shows in/ })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: /More at Salt Shed/ })
    ).toBeInTheDocument()
  })

  it('keeps the scene link when the venue has no slug', () => {
    renderRows(
      showAt(makeVenue({ slug: '' }), {
        scene: { slug: 'chicago-il', city: 'Chicago', state: 'IL' },
      })
    )
    expect(
      screen.getByRole('link', { name: /More shows in Chicago/ })
    ).toHaveAttribute('href', '/scenes/chicago-il')
  })

  // The phone frame draws every verb with a 44px touch target; the class is
  // the contract, since jsdom has no layout to measure.
  it('gives the brackets and onward links the phone touch target', () => {
    renderRows(makeShow())

    for (const control of [
      screen.getByRole('link', { name: /^Directions to Salt Shed/ }),
      screen.getByRole('link', { name: /More at Salt Shed/ }),
      screen.getByRole('button', { name: /^Add to calendar/ }),
      screen.getByRole('button', { name: /^Save show/ }),
    ]) {
      expect(control.className.split(' ')).toContain('min-h-11')
    }
  })
})
