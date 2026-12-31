import { describe, it, expect, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { stubAllImagesLoadState } from '@/test/stubAllImagesLoadState'
import {
  FALLBACK_SHOW_TIMEZONE,
  combineDateTimeToUTC,
} from '@/lib/utils/timeUtils'
import type {
  ArtistResponse,
  SetType,
  ShowResponse,
  ShowTimelineEntry,
  ShowTimelineResponse,
} from '../types'

vi.mock('next/link', () => import('@/test/mocks/nextLink'))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ isAuthenticated: false, user: undefined }),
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

// The first-save hint reads the query client, which this render-only test
// does not mount; the hint's own behaviour is covered in
// SaveButton.firstSaveHint.test and useFirstSaveHint.test.
vi.mock('../hooks/useFirstSaveHint', async importOriginal => ({
  ...(await importOriginal<typeof import('../hooks/useFirstSaveHint')>()),
  useShouldOpenFirstSaveHint: () => async () => false,
  useStampFirstSaveHint: () => ({ mutate: vi.fn() }),
}))

// The ticket row's save bracket reads the router for its login redirect;
// there is no app router mounted in a render-only test.
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn() }),
  usePathname: () => '/shows/test-show',
}))

// The venue module and ticket row pull in follow / notify / collection
// affordances whose hooks need a QueryClientProvider these render-only tests
// don't mount. Mocked at the component boundary, same convention as
// VenueDetail.test / ArtistDetail.test; each primitive's own behaviour is
// covered in its own test file.
vi.mock('@/components/shared/FollowButton', () => ({
  FollowButton: ({ subject }: { subject?: string }) => (
    <button data-testid="follow-venue">[Follow{subject ? ` ${subject}` : ''}]</button>
  ),
}))

// See ShowDetail.test: the `@/features/notifications` mock here served only
// ShowVenueModule's retired [Notify me] bracket (PSY-1905).

// The player is a third-party iframe behind a query; the listen module's own
// cards are covered in ShowListenModule.test, and these tests only need to know
// whether the right column holds one.
vi.mock('@/components/shared', async importOriginal => ({
  ...(await importOriginal<typeof import('@/components/shared')>()),
  AddToCollectionButton: () => (
    <button data-testid="add-to-collection">[Add to collection]</button>
  ),
  MusicEmbed: () => <div data-testid="music-embed" />,
}))

import { ShowHeader } from './ShowHeader'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'

function makeArtist(overrides: Partial<ArtistResponse> = {}): ArtistResponse {
  return {
    id: 1,
    slug: 'artist',
    name: 'Artist',
    set_type: 'performer',
    position: 0,
    socials: {},
    ...overrides,
  }
}

function makeShow(overrides: Partial<ShowResponse> = {}): ShowResponse {
  return {
    id: 1,
    slug: 'test-show',
    title: 'Test Show',
    event_date: '2026-08-15T03:00:00Z',
    city: 'Phoenix',
    state: 'AZ',
    price: 12,
    age_requirement: '21+',
    description: null,
    status: 'approved',
    is_sold_out: false,
    is_cancelled: false,
    venues: [
      {
        id: 1,
        slug: 'the-venue',
        name: 'The Venue',
        city: 'Phoenix',
        state: 'AZ',
        verified: true,
      },
    ],
    artists: [],
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    ...overrides,
  }
}

/** The "w/ ..." support line, read as flat text for order assertions. */
function supportLineText(): string {
  const marker = screen.getByText('w/')
  return marker.parentElement?.textContent ?? ''
}

/** The grid that decides whether the right column exists at all. */
function layoutGrid(): HTMLElement {
  const grid = screen.getByRole('heading', { level: 1 }).closest('.grid')
  if (!grid) throw new Error('layout grid not found')
  return grid as HTMLElement
}

const TWO_COLUMN_CLASS = 'lg:grid-cols-[minmax(0,540px)_minmax(0,1fr)]'

/** A bill act with a Spotify artist page, which is enough for a player card. */
function playableArtist(overrides: Partial<ArtistResponse> = {}): ArtistResponse {
  return makeArtist({
    socials: { spotify: 'https://open.spotify.com/artist/1a2b3c4d5e6f7g8h9i0jkl' },
    ...overrides,
  })
}

/** Each element opens after the one before it in the document. */
function expectInDocumentOrder(elements: Element[]) {
  for (let i = 1; i < elements.length; i++) {
    expect(
      elements[i - 1].compareDocumentPosition(elements[i]) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  }
}

describe('ShowHeader SOLD OUT badge', () => {
  // `getAllByText`, because an upcoming sold-out show says SOLD OUT TWICE:
  // the badge here and the ticket line's sale-state segment below it. That
  // duplication is pre-existing and out of scope; what matters for the shared
  // derivation is that BOTH appear together and, in the cases below, that
  // both disappear together.
  it('prints the badge for a sold-out show that has not happened yet', () => {
    render(
      <ShowHeader lifecycle="upcoming" show={makeShow({ is_sold_out: true })} />
    )

    expect(screen.getAllByText('SOLD OUT')).toHaveLength(2)
  })

  // SOLD OUT asserts the event is happening and tickets are gone. The page
  // makes that claim twice — here and in the ticket line — through one
  // derivation, so the badge cannot survive a state the line refuses:
  // a past sold-out show would otherwise print the badge directly above
  // `NO LONGER AVAILABLE`, and a cancelled one above the CANCELLED stripe.
  it.each([
    ['a past show', 'past' as const, {}],
    ['a cancelled show', 'upcoming' as const, { is_cancelled: true }],
  ])('withholds the badge on %s', (_label, lifecycle, overrides) => {
    render(
      <ShowHeader
        lifecycle={lifecycle}
        show={makeShow({ is_sold_out: true, ...overrides })}
      />
    )

    expect(screen.queryByText('SOLD OUT')).not.toBeInTheDocument()
  })

  // The lifecycle calls an undateable show `past` on a default that is not
  // evidence of anything, so a TRUE sold-out flag still stands. Both the badge
  // and the ticket-line segment appear, from the one derivation: `is_sold_out`
  // is a stored fact that owes nothing to the calendar.
  it('keeps the badge when the date cannot be read', () => {
    render(
      <ShowHeader
        lifecycle="past"
        show={makeShow({ is_sold_out: true, event_date: 'not-a-date' })}
      />
    )

    // Badge and ticket-line segment together, the same pair an upcoming
    // sold-out show renders: both flow from the one predicate, so both stand
    // or both go.
    expect(screen.getAllByText('SOLD OUT')).toHaveLength(2)
  })
})

describe('ShowHeader date register', () => {
  // One register in every state. A year-on-past variant would route through
  // `formatShowDate`'s include-year path, which throws on an unparseable
  // date — and the lifecycle calls exactly that show `past`.
  it.each(['past', 'today', 'upcoming'] as const)(
    'renders the same unqualified date on a %s show',
    lifecycle => {
      render(<ShowHeader lifecycle={lifecycle} show={makeShow()} />)

      expect(screen.getByText('Fri, Aug 14')).toBeInTheDocument()
    }
  )
})

describe('ShowHeader layout', () => {
  // With no flyer and no player there is nothing for a right column to hold,
  // and the details keep the full width rather than sharing it with a gutter.
  it('keeps one full-width column with neither a flyer nor a player', () => {
    render(<ShowHeader lifecycle="upcoming" show={makeShow({ image_url: null })} />)

    expect(screen.queryByTestId('show-flyer-plate')).not.toBeInTheDocument()
    expect(screen.queryByTestId('show-header-aside')).not.toBeInTheDocument()
    expect(layoutGrid()).not.toHaveClass(TWO_COLUMN_CLASS)
  })

  it('renders the flyer in the right column when the show has one', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({ image_url: 'https://flyers.example/poster.jpg' })}
      />
    )

    expect(screen.getByTestId('show-flyer-image')).toHaveAttribute(
      'src',
      'https://flyers.example/poster.jpg'
    )
    expect(screen.getByTestId('show-header-aside')).toContainElement(
      screen.getByTestId('show-flyer-plate')
    )
    expect(layoutGrid()).toHaveClass(TWO_COLUMN_CLASS)
  })

  // The owner's option B: the players sit beside the details on a wide
  // screen, so a show with a player and no flyer still has a right column.
  it('puts the players in the right column when the show has no flyer', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({ image_url: null, artists: [playableArtist()] })}
      />
    )

    expect(screen.getByTestId('show-header-aside')).toContainElement(
      screen.getByTestId('show-listen-module')
    )
    expect(screen.queryByTestId('show-flyer-plate')).not.toBeInTheDocument()
    expect(layoutGrid()).toHaveClass(TWO_COLUMN_CLASS)
  })

  // The owner's call: the flyer at the top of the right column, then
  // "Listen / Before you go".
  it('stacks the flyer above the players in the right column', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({
          image_url: 'https://flyers.example/poster.jpg',
          artists: [playableArtist()],
        })}
      />
    )

    expectInDocumentOrder([
      screen.getByTestId('show-flyer-plate'),
      screen.getByRole('heading', { level: 2, name: 'Listen / Before you go' }),
    ])
  })

  // The right column is LAST in the DOM so a phone gets the bill, the facts,
  // the actions and the history before the poster and the players, and a
  // screen reader hears the content before the supplement.
  it('reads after the whole details column in the document', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({
          image_url: 'https://flyers.example/poster.jpg',
          artists: [playableArtist()],
        })}
        timeline={{
          headliner_artist_id: 1,
          previous: {
            show_id: 9,
            show_slug: 'earlier',
            event_date: '2026-08-01T03:00:00Z',
            timezone: 'America/Phoenix',
            venue_name: 'Earlier Room',
            venue_slug: 'earlier-room',
            city: 'Mesa',
            state: 'AZ',
          },
          next: null,
          recurrence: [],
        }}
        actions={<button type="button">Edit</button>}
      />
    )

    expectInDocumentOrder([
      screen.getByRole('heading', { level: 1 }),
      screen.getByTestId('show-action-rows'),
      screen.getByTestId('show-gig-timeline'),
      screen.getByTestId('show-admin-row'),
      screen.getByTestId('show-header-aside'),
    ])
  })

  // The backend stores `image_url` untrimmed, so the padded form genuinely
  // reaches the client; the rendered src is the normalised URL, not the input.
  it('normalises a padded flyer url instead of putting whitespace in the src', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({ image_url: '  https://flyers.example/poster.jpg  ' })}
      />
    )

    expect(screen.getByTestId('show-flyer-image')).toHaveAttribute(
      'src',
      'https://flyers.example/poster.jpg'
    )
  })

  // `image_url` is writable by any email-verified submitter, so an unusable
  // value must collapse the column rather than emit an <img src> built from it.
  it.each([
    ['a whitespace-only url', '   '],
    ['a relative path', '/uploads/flyer.jpg'],
    ['a non-http scheme', 'data:image/png;base64,AAAA'],
    ['an unparseable value', 'not a url at all'],
  ])('collapses the column for %s', (_label, imageUrl) => {
    render(<ShowHeader lifecycle="upcoming" show={makeShow({ image_url: imageUrl })} />)

    expect(screen.queryByTestId('show-flyer-plate')).not.toBeInTheDocument()
    expect(layoutGrid()).not.toHaveClass(TWO_COLUMN_CLASS)
  })

  // A dead hotlink is the same situation as no flyer: collapse, rather than
  // leave a broken-image glyph in a reserved 18rem gutter.
  it('collapses the column when the flyer fails to load', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({ image_url: 'https://flyers.example/gone.jpg' })}
      />
    )

    fireEvent.error(screen.getByTestId('show-flyer-image'))

    expect(screen.queryByTestId('show-flyer-plate')).not.toBeInTheDocument()
    expect(layoutGrid()).not.toHaveClass(TWO_COLUMN_CLASS)
  })

  // The page is server-rendered, so a dead hotlink can 404 while the HTML is
  // still parsing, before React attaches its onError handler. Verified in a
  // browser against a 404 flyer: without the mount-time check the column
  // stayed reserved and the bill sat in the second column beside a blank
  // gutter, because that error event was fired at nobody.
  it('collapses the column for a flyer that already failed before hydration', () => {
    stubAllImagesLoadState({ complete: true, naturalWidth: 0 })

    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({ image_url: 'https://flyers.example/gone.jpg' })}
      />
    )

    expect(screen.queryByTestId('show-flyer-plate')).not.toBeInTheDocument()
    expect(layoutGrid()).not.toHaveClass(TWO_COLUMN_CLASS)
  })

  // An admin can fix a bad `image_url` from the edit drawer on this very page.
  // The failure is keyed to the URL that failed, so a new one is not suppressed.
  it('shows a replacement flyer after the previous one failed', () => {
    const { rerender } = render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({ image_url: 'https://flyers.example/gone.jpg' })}
      />
    )
    fireEvent.error(screen.getByTestId('show-flyer-image'))

    rerender(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({ image_url: 'https://flyers.example/fixed.jpg' })}
      />
    )

    expect(screen.getByTestId('show-flyer-image')).toHaveAttribute(
      'src',
      'https://flyers.example/fixed.jpg'
    )
  })

  // The only provenance a show row carries is the venue slug a discovery run
  // scraped the listing from; the credit prints that venue's display NAME.
  it('credits the venue the listing was scraped from', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({
          image_url: 'https://flyers.example/poster.jpg',
          source_venue: 'the-venue',
        })}
      />
    )

    expect(screen.getByTestId('show-flyer-credit')).toHaveTextContent(
      'flyer via The Venue'
    )
  })

  it.each([
    ['a user-submitted show with no source', undefined],
    ['a source venue that matches nothing on the show', 'some-other-venue'],
  ])('credits nobody for %s', (_label, sourceVenue) => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({
          image_url: 'https://flyers.example/poster.jpg',
          source_venue: sourceVenue,
        })}
      />
    )

    expect(screen.queryByTestId('show-flyer-credit')).not.toBeInTheDocument()
  })

  // A matched venue whose name is blank credits nobody rather than printing
  // "flyer via " with nothing after it.
  it('credits nobody when the matched venue has a blank name', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({
          image_url: 'https://flyers.example/poster.jpg',
          source_venue: 'the-venue',
          venues: [
            {
              id: 1,
              slug: 'the-venue',
              name: '   ',
              city: 'Phoenix',
              state: 'AZ',
              verified: true,
            },
          ],
        })}
      />
    )

    expect(screen.queryByTestId('show-flyer-credit')).not.toBeInTheDocument()
  })

  // The venue line goes through the same location helper as the bill above it.
  // The hand-written template it replaced printed "Phoenix, " for a venue with
  // no state.
  it('renders a stateless venue location without a trailing comma', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={makeShow({
          venues: [
            {
              id: 1,
              slug: 'the-venue',
              name: 'The Venue',
              city: 'Berlin',
              state: '',
              verified: true,
            },
          ],
        })}
      />
    )

    expect(screen.getByTestId('venue-location')).toHaveTextContent('Berlin')
    expect(
      screen.getByTestId('venue-location').textContent?.trim()
    ).toBe('Berlin')
  })

  // The venue is where the show happens, so its state decides the calendar the
  // date is read on. The status stripe resolves the zone the same way; a header
  // that used the denormalized show row could print a different day inches
  // away from the band.
  it('dates the show on the venue calendar, not the show row', () => {
    const show = makeShow({
      // 12:30 AM Aug 15 in Chicago, still 10:30 PM Aug 14 in Phoenix. The
      // venue has no resolved timezone, so the state is what decides.
      event_date: '2026-08-15T05:30:00Z',
      state: 'AZ',
      venues: [
        {
          id: 1,
          slug: 'the-venue',
          name: 'The Venue',
          city: 'Chicago',
          state: 'IL',
          verified: true,
        },
      ],
    })

    render(<ShowHeader lifecycle="upcoming" show={show} />)

    expect(screen.getByText(/Sat, Aug 15/)).toBeInTheDocument()
    expect(screen.queryByText(/Fri, Aug 14/)).not.toBeInTheDocument()
  })

  // PSY-1696. The null-timezone path: a venue with no resolved `timezone` AND a
  // state the US map does not list, which is every non-US venue that has not
  // geocoded. `resolveShowTimezone` answers FALLBACK_SHOW_TIMEZONE there, and
  // the policy is stated at the call site in ShowHeader: print the date, and
  // nothing that depends on the hour.
  describe('when the venue timezone cannot be resolved', () => {
    // Composed rather than hardcoded so this fixture and the sibling round-trip
    // case in show-form-utils.test.ts move together if the constant ever does.
    // `doors_at` / `music_at` are present ON PURPOSE: without them
    // `doorsMusicFactSegment` returns null at its own date guard, and the
    // no-clock assertion below would pass whether or not its zone gate exists.
    const berlinShow = () =>
      makeShow({
        event_date: combineDateTimeToUTC('2026-08-15', '20:00', FALLBACK_SHOW_TIMEZONE),
        doors_at: combineDateTimeToUTC('2026-08-15', '19:00', FALLBACK_SHOW_TIMEZONE),
        music_at: combineDateTimeToUTC('2026-08-15', '20:00', FALLBACK_SHOW_TIMEZONE),
        city: 'Berlin',
        state: '',
        venues: [
          {
            id: 1,
            slug: 'the-venue',
            name: 'The Venue',
            city: 'Berlin',
            state: '',
            verified: true,
          },
        ],
      })

    it("renders the fallback zone's calendar day, not the UTC one", () => {
      render(<ShowHeader lifecycle="upcoming" show={berlinShow()} />)

      expect(screen.getByText(/Sat, Aug 15/)).toBeInTheDocument()
      expect(screen.queryByText(/Sun, Aug 16/)).not.toBeInTheDocument()
    })

    it('marks the guessed day with the tilde the page uses for estimates', () => {
      // PSY-1964. The same register as the stripe's ENDS ~11PM and the venue
      // facts' CAP ~500: the date is the one claim this page still makes on
      // the fallback, and unmarked it reads as a checked fact.
      render(<ShowHeader lifecycle="upcoming" show={berlinShow()} />)

      expect(screen.getByText('~Sat, Aug 15')).toBeInTheDocument()
    })

    it('leaves the day unmarked once the venue carries its own zone', () => {
      // The marker has to be caused by the missing zone and nothing else.
      const show = berlinShow()
      render(
        <ShowHeader
          lifecycle="upcoming"
          show={{
            ...show,
            venues: [{ ...show.venues[0], timezone: 'Europe/Berlin' }],
          }}
        />
      )

      expect(screen.queryByText(/~/)).toBeNull()
    })

    it('names no hour anywhere in the header', () => {
      render(<ShowHeader lifecycle="upcoming" show={berlinShow()} />)

      // The fallback zone is at most a day out on a date but hours out on a
      // clock, so the page declines to print a clock at all: the lead line's
      // start time and the facts line's DOORS / MUSIC both refuse on the same
      // test one level down (`startTimeFactSegment`, `doorsMusicFactSegment`).
      //
      // Case-SENSITIVE. The clock register is uppercase ("8PM"), and a
      // case-insensitive match would fire on a date abutting any bill entry
      // beginning "am"/"pm" ("...AUG 15" + "Ambient Rot") once the matcher
      // walks an ancestor whose textContent concatenates them. `queryByText`
      // does test ancestors too, which is why the flag matters here rather
      // than the query choice.
      expect(screen.queryByText(/\d{1,2}(:\d{2})?(AM|PM)/)).toBeNull()
      expect(screen.queryByText(/DOORS/)).toBeNull()
    })

    it('still prints the clock and the doors line with a resolved timezone', () => {
      // The refusal has to be caused by the missing zone and nothing else: the
      // same fixture with a zone must show both, or the assertions above would
      // keep passing after either stopped rendering for any reason.
      const show = berlinShow()
      render(
        <ShowHeader
          lifecycle="upcoming"
          show={{
            ...show,
            venues: [{ ...show.venues[0], timezone: 'Europe/Berlin' }],
          }}
        />
      )

      // The start time once, on the lead line: the fixture's MUSIC time is the
      // start instant, so the facts line keeps DOORS and drops MUSIC rather
      // than printing the hour a second time.
      expect(screen.getByText('5AM')).toBeInTheDocument()
      expect(screen.getByTestId('show-lead-line')).toHaveTextContent(
        '5AM at The Venue'
      )
      expect(screen.getByText('DOORS 4AM')).toBeInTheDocument()
      expect(screen.queryByText(/MUSIC/)).toBeNull()
    })
  })
})

describe('ShowHeader bill rendering', () => {
  // Support acts are a discovery list: the accent tier, from the one shared
  // definition. The H1 headliner keeps its own treatment.
  it('gives support-act links the accent entity-link treatment', () => {
    const show = makeShow({
      artists: [
        makeArtist({ id: 1, name: 'Top Bill', slug: 'top', set_type: 'headliner', position: 0 }),
        makeArtist({ id: 2, name: 'Opener', slug: 'opener', position: 1 }),
      ],
    })

    render(<ShowHeader lifecycle="upcoming" show={show} />)

    const support = screen.getByRole('link', { name: 'Opener' })
    expect(support).toHaveAttribute('href', '/artists/opener')
    expect(support.className).toBe(ENTITY_LINK_CLASS.accent)
    const headliner = screen.getByRole('link', { name: 'Top Bill' })
    expect(headliner.className).toBe('hover:text-link transition-colors')
  })

  it('prefetches the whole artist page from every bill link', () => {
    const show = makeShow({
      artists: [
        makeArtist({ id: 1, name: 'Top Bill', slug: 'top', set_type: 'headliner', position: 0 }),
        makeArtist({ id: 2, name: 'Opener', slug: 'opener', position: 1 }),
      ],
    })

    render(<ShowHeader lifecycle="upcoming" show={show} />)

    expect(screen.getByRole('link', { name: 'Top Bill' })).toHaveAttribute('data-prefetch', 'true')
    expect(screen.getByRole('link', { name: 'Opener' })).toHaveAttribute('data-prefetch', 'true')
  })

  it('prefetches the whole artist page from the first 10 artists of the bill only', () => {
    // Two headliners and ten support acts: bill positions 0-9 get a full
    // prefetch, counting headliners first; the last two support acts keep
    // the default.
    const show = makeShow({
      artists: [
        makeArtist({ id: 1, name: 'Head 1', slug: 'head-1', set_type: 'headliner', position: 0 }),
        makeArtist({ id: 2, name: 'Head 2', slug: 'head-2', set_type: 'headliner', position: 1 }),
        ...Array.from({ length: 10 }, (_, i) =>
          makeArtist({ id: 10 + i, name: `Support ${i + 1}`, slug: `support-${i + 1}`, position: 2 + i })
        ),
      ],
    })

    render(<ShowHeader lifecycle="upcoming" show={show} />)

    for (const name of ['Head 1', 'Head 2', 'Support 1', 'Support 8']) {
      expect(screen.getByRole('link', { name })).toHaveAttribute('data-prefetch', 'true')
    }
    for (const name of ['Support 9', 'Support 10']) {
      expect(screen.getByRole('link', { name })).toHaveAttribute('data-prefetch', 'default')
    }
  })

  it('counts an artist without a page toward the first 10 of the bill', () => {
    const show = makeShow({
      artists: [
        makeArtist({ id: 1, name: 'Unlinked Head', slug: '', set_type: 'headliner', position: 0 }),
        ...Array.from({ length: 10 }, (_, i) =>
          makeArtist({ id: 10 + i, name: `Support ${i + 1}`, slug: `support-${i + 1}`, position: 1 + i })
        ),
      ],
    })

    render(<ShowHeader lifecycle="upcoming" show={show} />)

    expect(screen.getByRole('link', { name: 'Support 9' })).toHaveAttribute('data-prefetch', 'true')
    expect(screen.getByRole('link', { name: 'Support 10' })).toHaveAttribute('data-prefetch', 'default')
  })

  describe('bill order', () => {
    it('renders support artists in position order, not API array order', () => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 1, name: 'Top Bill', slug: 'top', set_type: 'headliner', position: 0 }),
          // Deliberately out of order relative to `position`.
          makeArtist({ id: 4, name: 'Third Support', slug: 'third', position: 3 }),
          makeArtist({ id: 2, name: 'First Support', slug: 'first', position: 1 }),
          makeArtist({ id: 3, name: 'Second Support', slug: 'second', position: 2 }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(supportLineText()).toMatch(
        /First Support.*Second Support.*Third Support/s
      )
    })

    it('renders multiple headliners in position order', () => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 2, name: 'Co Headliner', slug: 'co', set_type: 'headliner', position: 1 }),
          makeArtist({ id: 1, name: 'Main Headliner', slug: 'main', set_type: 'headliner', position: 0 }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(screen.getByRole('heading', { level: 1 }).textContent ?? '').toMatch(
        /Main Headliner.*Co Headliner/s
      )
    })

    it('picks the lowest-position artist as the implicit headliner when none is flagged', () => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 2, name: 'Later Act', slug: 'later', position: 1 }),
          makeArtist({ id: 1, name: 'Opening Slot Zero', slug: 'zero', position: 0 }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Opening Slot Zero')
      expect(supportLineText()).toContain('Later Act')
    })

    // Nothing enforces one position per show (the index is non-unique) and the
    // backend's ORDER BY has no tiebreaker, so the client must impose one.
    it('breaks position ties on id so tied artists render deterministically', () => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 1, name: 'Alpha', slug: 'alpha', set_type: 'headliner', position: 0 }),
          makeArtist({ id: 3, name: 'Charlie', slug: 'charlie', position: 0 }),
          makeArtist({ id: 2, name: 'Bravo', slug: 'bravo', position: 0 }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(supportLineText()).toMatch(/Bravo.*Charlie/s)
    })

    it('does not mutate the artists array it was handed', () => {
      const artists = [
        makeArtist({ id: 2, name: 'Second', slug: 'second', position: 2 }),
        makeArtist({ id: 1, name: 'First', slug: 'first', position: 1 }),
      ]
      const show = makeShow({ artists })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(artists.map(a => a.name)).toEqual(['Second', 'First'])
    })
  })

  describe('label and hometown annotations', () => {
    /** The headliner line, read as flat text. */
    function headlineText(): string {
      return screen.getByRole('heading', { level: 1 }).textContent ?? ''
    }

    it('annotates the headliner with its labels and hometown', () => {
      const show = makeShow({
        artists: [
          makeArtist({
            id: 1,
            name: 'Modest Mouse',
            slug: 'modest-mouse',
            set_type: 'headliner',
            position: 0,
            city: 'Issaquah',
            state: 'WA',
            country: 'USA',
            labels: [{ id: 10, name: 'Epic', slug: 'epic' }],
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      // Exact, so the mock's locked SEQUENCE is pinned: name, then labels,
      // then hometown, with nothing interposed.
      expect(headlineText()).toBe(
        'Modest Mouse on [Epic] based in Issaquah, WA'
      )
      // Locked location rule: the country is suppressed for a US state.
      expect(headlineText()).not.toContain('USA')
      // The accessible name is the assertion that actually pins the a11y
      // decisions: it honours `aria-hidden` (so the brackets vanish) and keeps
      // `sr-only` (so the label connective stays). The hometown connective is
      // VISIBLE copy, so it appears in both strings and cannot drift from what
      // is on screen. Deleting either would leave the textContent assertion
      // above green.
      expect(screen.getByRole('heading', { level: 1 })).toHaveAccessibleName(
        'Modest Mouse on Epic based in Issaquah, WA'
      )
      expect(screen.getByRole('link', { name: 'Epic' })).toHaveAttribute(
        'href',
        '/labels/epic'
      )
    })

    // Two labels are ONE fact about one band, so they share one bracket pair
    // with a middot between them, not a bracket each.
    it('renders multiple labels middot-separated inside a single bracket', () => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 1, name: 'Top Bill', slug: 'top', set_type: 'headliner', position: 0 }),
          makeArtist({
            id: 2,
            name: 'Califone',
            slug: 'califone',
            position: 1,
            city: 'Chicago',
            state: 'IL',
            labels: [
              { id: 20, name: 'Jealous Butcher', slug: 'jealous-butcher' },
              { id: 21, name: 'Dead Oceans', slug: 'dead-oceans' },
            ],
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(supportLineText()).toContain(
        '[Jealous Butcher · Dead Oceans]'
      )
      expect(supportLineText()).toContain('Chicago, IL')
      expect(
        screen.getByRole('link', { name: 'Dead Oceans' })
      ).toHaveAttribute('href', '/labels/dead-oceans')
    })

    // A co-headline bill runs two annotated names through one heading. The
    // bullet between them is decoration and must not be announced, while the
    // spaces around it must survive.
    it('annotates every headliner on a co-headline bill', () => {
      const show = makeShow({
        artists: [
          makeArtist({
            id: 1,
            name: 'First Name',
            slug: 'first',
            set_type: 'headliner',
            position: 0,
            city: 'Chicago',
            state: 'IL',
            labels: [{ id: 10, name: 'Label One', slug: 'label-one' }],
          }),
          makeArtist({
            id: 2,
            name: 'Second Name',
            slug: 'second',
            set_type: 'headliner',
            position: 1,
            city: 'Melbourne',
            country: 'Australia',
            labels: [{ id: 11, name: 'Label Two', slug: 'label-two' }],
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      // textContent ignores aria-hidden, so the bullet is in this string; what
      // matters is that the SPACES around it are their own text nodes, outside
      // the hidden span, and that the span itself is hidden.
      expect(headlineText()).toBe(
        'First Name on [Label One] based in Chicago, IL • ' +
          'Second Name on [Label Two] based in Melbourne, Australia'
      )
      expect(screen.getByText('•')).toHaveAttribute('aria-hidden', 'true')
      expect(screen.getByRole('link', { name: 'Label Two' })).toHaveAttribute(
        'href',
        '/labels/label-two'
      )
    })

    it('renders an unsigned artist with no brackets at all', () => {
      const show = makeShow({
        artists: [
          makeArtist({
            id: 1,
            name: 'No Label Band',
            slug: 'no-label',
            set_type: 'headliner',
            position: 0,
            city: 'Phoenix',
            state: 'AZ',
            labels: [],
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(headlineText()).toBe('No Label Band based in Phoenix, AZ')
    })

    // The list endpoints omit the key entirely (absent means "not looked up").
    it('renders no brackets when labels were never looked up', () => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 1, name: 'Unknown Signing', slug: 'unknown', set_type: 'headliner', position: 0 }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(headlineText()).toBe('Unknown Signing')
    })

    // `labels.slug` is nullable in the database and flattened to "" on the
    // wire; linking it would build a link to `/labels/`.
    it('renders a label with no slug as plain text', () => {
      const show = makeShow({
        artists: [
          makeArtist({
            id: 1,
            name: 'Top Bill',
            slug: 'top',
            set_type: 'headliner',
            position: 0,
            labels: [{ id: 30, name: 'Unslugged Records', slug: '' }],
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      // Also the labels-without-hometown case: pins the spacing when
      // BillLabels is the last thing on the line.
      expect(headlineText()).toBe('Top Bill on [Unslugged Records]')
      expect(
        screen.queryByRole('link', { name: 'Unslugged Records' })
      ).not.toBeInTheDocument()
    })

    it('keeps the country for an artist outside the US', () => {
      const show = makeShow({
        artists: [
          makeArtist({
            id: 1,
            name: 'Rolling Blackouts',
            slug: 'rbcf',
            set_type: 'headliner',
            position: 0,
            city: 'Melbourne',
            country: 'Australia',
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(headlineText()).toBe(
        'Rolling Blackouts based in Melbourne, Australia'
      )
    })

    // `formatLocation`'s placeholder is designed to stand alone in a location
    // field, not to be read mid-line as part of the bill.
    it('prints no placeholder when an artist has no placeable location', () => {
      const show = makeShow({
        artists: [
          makeArtist({
            id: 1,
            name: 'Placeless',
            slug: 'placeless',
            set_type: 'headliner',
            position: 0,
            city: null,
            state: null,
            country: null,
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(headlineText()).toBe('Placeless')
    })

    // The drop is decided on the PARTS. A string comparison against the
    // formatter's placeholder would also silence a band whose city is
    // literally that placeholder, which is what an extraction run writes when
    // it does not know.
    it('still prints a hometown for a city named like the unknown placeholder', () => {
      const show = makeShow({
        artists: [
          makeArtist({
            id: 1,
            name: 'Edge Case',
            slug: 'edge-case',
            set_type: 'headliner',
            position: 0,
            city: 'Location Unknown',
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(headlineText()).toBe('Edge Case based in Location Unknown')
    })
  })

  describe('set_type annotations', () => {
    // The locked mock renders NO role labels on the bill: support acts are
    // `w/` lines and nothing more. `set_type` is curated and authoritative
    // since PSY-1673, so the data exists and adding annotations is now a
    // DESIGN decision rather than a data-quality one. This table is what makes
    // that decision cost a failing test instead of a one-line map entry.
    it.each([
      ['opener', 'opener'],
      ['direct_support', 'direct_support'],
      ['dj', 'dj'],
      ['performer', 'performer'],
    ])('leaves a %s unannotated', (_label, setType) => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 1, name: 'Top Bill', slug: 'top', set_type: 'headliner', position: 0 }),
          makeArtist({
            id: 2,
            name: 'The Support',
            slug: 'the-support',
            set_type: setType as SetType,
            position: 1,
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(supportLineText()).toBe('w/ The Support')
    })

    // The one exception, and it predates the mock. Kept because removing a
    // shipped annotation is as much a design change as adding one, but pinned
    // LAST on the line so the mock's name-labels-hometown sequence survives.
    it('annotates special guests, after the labels and hometown', () => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 1, name: 'Top Bill', slug: 'top', set_type: 'headliner', position: 0 }),
          makeArtist({
            id: 2,
            name: 'The Guest',
            slug: 'guest',
            set_type: 'special_guest',
            position: 1,
            city: 'Chicago',
            state: 'IL',
            labels: [{ id: 40, name: 'Dead Oceans', slug: 'dead-oceans' }],
          }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(screen.getByText('(special guest)')).toBeInTheDocument()
      expect(supportLineText()).toBe(
        'w/ The Guest on [Dead Oceans] based in Chicago, IL (special guest)'
      )
    })

    // `set_type` is a bare string on the wire over an unconstrained VARCHAR
    // column, so a hostile/corrupt value must not resolve through the
    // prototype chain and crash the render.
    it('renders no annotation for a set_type that is not in the label map', () => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 1, name: 'Top Bill', slug: 'top', set_type: 'headliner', position: 0 }),
          makeArtist({
            id: 2,
            name: 'Odd One',
            slug: 'odd',
            set_type: '__proto__' as SetType,
            position: 1,
          }),
        ],
      })

      expect(() => render(<ShowHeader lifecycle="upcoming" show={show} />)).not.toThrow()
      expect(supportLineText()).toContain('Odd One')
      expect(supportLineText()).not.toMatch(/\(/)
    })

    it('leaves generic performers unannotated', () => {
      const show = makeShow({
        artists: [
          makeArtist({ id: 1, name: 'Top Bill', slug: 'top', set_type: 'headliner', position: 0 }),
          makeArtist({ id: 2, name: 'Just A Band', slug: 'band', set_type: 'performer', position: 1 }),
        ],
      })

      render(<ShowHeader lifecycle="upcoming" show={show} />)

      expect(supportLineText()).toContain('Just A Band')
      expect(supportLineText()).not.toMatch(/\(/)
    })
  })
})

describe('ShowHeader history groups', () => {
  const billedShow = makeShow({
    artists: [
      makeArtist({
        id: 1,
        name: 'Modest Mouse',
        slug: 'modest-mouse',
        set_type: 'headliner',
        position: 0,
      }),
      makeArtist({ id: 2, name: 'Califone', slug: 'califone', position: 1 }),
    ],
  })

  function makeNeighbour(
    overrides: Partial<ShowTimelineEntry> = {}
  ): ShowTimelineEntry {
    return {
      show_id: 9,
      show_slug: 'metro-aug-9',
      // 9:00 PM Aug 9 in Chicago.
      event_date: '2026-08-10T02:00:00Z',
      timezone: 'America/Chicago',
      venue_name: 'Metro',
      venue_slug: 'metro',
      city: 'Chicago',
      state: 'IL',
      ...overrides,
    }
  }

  function makeTimeline(
    overrides: Partial<ShowTimelineResponse> = {}
  ): ShowTimelineResponse {
    return {
      headliner_artist_id: 1,
      previous: makeNeighbour(),
      next: null,
      recurrence: [
        { artist_id: 1, is_hometown: false, last_played: makeNeighbour() },
      ],
      ...overrides,
    }
  }

  /** Whether `first` opens before `second` in the rendered document. */
  function precedes(first: Element, second: Element): boolean {
    return Boolean(
      first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING
    )
  }

  it('renders both history groups, labelled, for a populated timeline', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={billedShow}
        timeline={makeTimeline()}
      />
    )

    expect(screen.getByTestId('show-bill-recurrence')).toBeInTheDocument()
    expect(screen.getByTestId('show-gig-timeline')).toBeInTheDocument()
    expect(screen.getByText('ON THIS TOUR')).toBeInTheDocument()
    expect(screen.getByText('LAST TIME HERE')).toBeInTheDocument()
  })

  // History comes AFTER the information and the actions: the owner's order is
  // information first, then actions, then history. ON THIS TOUR leads it.
  it('places history after the action rows, the tour before last time here', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={billedShow}
        timeline={makeTimeline()}
      />
    )

    const actions = screen.getByTestId('show-action-rows')
    const spine = screen.getByTestId('show-gig-timeline')
    const recurrence = screen.getByTestId('show-bill-recurrence')

    expect(precedes(screen.getByTestId('show-lead-line'), actions)).toBe(true)
    expect(precedes(actions, spine)).toBe(true)
    expect(precedes(spine, recurrence)).toBe(true)
  })

  // A label hides with its content: with only a tour neighbour, LAST TIME
  // HERE is absent label and all, and the reverse.
  it('hides each history label with its own content', () => {
    const { rerender } = render(
      <ShowHeader
        lifecycle="upcoming"
        show={billedShow}
        timeline={makeTimeline({ recurrence: [] })}
      />
    )
    expect(screen.getByText('ON THIS TOUR')).toBeInTheDocument()
    expect(screen.queryByText('LAST TIME HERE')).not.toBeInTheDocument()

    rerender(
      <ShowHeader
        lifecycle="upcoming"
        show={billedShow}
        timeline={makeTimeline({ previous: null, next: null })}
      />
    )
    expect(screen.queryByText('ON THIS TOUR')).not.toBeInTheDocument()
    expect(screen.getByText('LAST TIME HERE')).toBeInTheDocument()
  })

  // The scene link closes LAST TIME HERE when that group renders, and stays
  // in THE VENUE row when it does not, so it is on the page exactly once.
  it('puts More shows in {city} under LAST TIME HERE, or in THE VENUE row without it', () => {
    const withScene = {
      ...billedShow,
      scene: { slug: 'chicago-il', city: 'Chicago', state: 'IL' },
    }
    const { rerender } = render(
      <ShowHeader
        lifecycle="upcoming"
        show={withScene}
        timeline={makeTimeline()}
      />
    )
    const inHistory = screen.getAllByRole('link', { name: /More shows in Chicago/ })
    expect(inHistory).toHaveLength(1)
    expect(screen.getByTestId('show-bill-recurrence')).toContainElement(
      inHistory[0]
    )

    rerender(<ShowHeader lifecycle="upcoming" show={withScene} />)
    const inVenueRow = screen.getAllByRole('link', { name: /More shows in Chicago/ })
    expect(inVenueRow).toHaveLength(1)
    expect(
      screen.getByRole('group', { name: 'THE VENUE' })
    ).toContainElement(inVenueRow[0])
  })

  // With no scene there is no link to close the group with, and nothing may
  // stand in for it: the last child is the last act's line.
  it('ends LAST TIME HERE on its last line when the venue has no scene', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={billedShow}
        timeline={makeTimeline()}
      />
    )

    const group = screen.getByTestId('show-bill-recurrence')
    const lines = screen.getAllByTestId('bill-recurrence-line')
    expect(group.lastElementChild).toBe(lines[lines.length - 1])
  })

  // The spine follows ONE act. On a co-headline bill the heading names several,
  // so the landmark has to say which of them these dates belong to, and it must
  // be the act the payload resolved rather than the first one printed.
  it('names the payload headliner in the spine landmark, not the first billed act', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={billedShow}
        timeline={makeTimeline({ headliner_artist_id: 2 })}
      />
    )

    expect(
      screen.getByRole('navigation', { name: 'Gig timeline for Califone' })
    ).toBeInTheDocument()
  })

  // The show payload and the timeline are two independently cached reads, so a
  // bill edit can leave the id pointing at an act this render does not hold.
  // Naming the rendered lead is the honest answer; naming nobody is not.
  it('falls back to the rendered lead when the headliner id is not on the bill', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={billedShow}
        timeline={makeTimeline({ headliner_artist_id: 999 })}
      />
    )

    expect(
      screen.getByRole('navigation', { name: 'Gig timeline for Modest Mouse' })
    ).toBeInTheDocument()
  })

  // The caller may not fetch the archive at all, and it is in flight on the
  // first paint of every page that does. The header is complete without it,
  // and no label paints ahead of what it labels.
  it('renders neither group nor label when there is no timeline', () => {
    render(<ShowHeader lifecycle="upcoming" show={billedShow} />)

    expect(screen.queryByTestId('show-bill-recurrence')).not.toBeInTheDocument()
    expect(screen.queryByTestId('show-gig-timeline')).not.toBeInTheDocument()
    expect(screen.queryByText('ON THIS TOUR')).not.toBeInTheDocument()
    expect(screen.queryByText('LAST TIME HERE')).not.toBeInTheDocument()
  })

  // The marker is dated on the room's clock, the same one the date line above
  // it uses. A spine that read the wire's clock would print a different day
  // than the heading a few lines up.
  it('dates the current marker on the venue calendar, not UTC', () => {
    const show = makeShow({
      artists: billedShow.artists,
      // 7:30 PM Aug 15 in Chicago, already Aug 16 in UTC.
      event_date: '2026-08-16T00:30:00Z',
      venues: [
        {
          id: 1,
          slug: 'the-venue',
          name: 'The Venue',
          city: 'Chicago',
          state: 'IL',
          timezone: 'America/Chicago',
          verified: true,
        },
      ],
    })

    render(
      <ShowHeader lifecycle="upcoming" show={show} timeline={makeTimeline()} />
    )

    expect(screen.getByTestId('gig-timeline-current')).toHaveTextContent(
      'AUG 15 · THE VENUE'
    )
    expect(screen.queryByText(/AUG 16/)).not.toBeInTheDocument()
  })
})

describe('ShowHeader information before actions', () => {
  // 8 PM Aug 14 in Phoenix, in the venue's own zone.
  const phoenixShow = (overrides: Partial<ShowResponse> = {}) =>
    makeShow({
      event_date: '2026-08-15T03:00:00Z',
      venues: [
        {
          id: 1,
          slug: 'the-venue',
          name: 'The Venue',
          address: '717 S Central Ave, Phoenix, AZ 85003',
          city: 'Phoenix',
          state: 'AZ',
          timezone: 'America/Phoenix',
          verified: true,
        },
      ],
      ...overrides,
    })

  it('reads the time and the venue as one lead line under the bill', () => {
    render(<ShowHeader lifecycle="upcoming" show={phoenixShow()} />)

    expect(screen.getByTestId('show-lead-line')).toHaveTextContent(
      '8PM at The Venue'
    )
  })

  // The hour is said once in the header block: on the lead line, not again on
  // the status line.
  it('states the start time once in the header', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={phoenixShow({ price: 25, ticket_url: 'https://tix.example/1' })}
      />
    )

    expect(screen.getAllByText(/\b8PM\b/)).toHaveLength(1)
    expect(screen.getByTestId('ticket-line')).toHaveTextContent(
      'ON SALE · $25 · tix.example'
    )
  })

  it('prints the address with the city and state once', () => {
    render(<ShowHeader lifecycle="upcoming" show={phoenixShow()} />)

    expect(screen.getByTestId('venue-location').textContent).toBe(
      '717 S Central Ave, Phoenix, AZ 85003'
    )
  })

  // The description is information, so it reads with the facts and before
  // anything asks the reader to act.
  it('places the description after the status line and before the actions', () => {
    render(
      <ShowHeader
        lifecycle="upcoming"
        show={phoenixShow({ price: 25, description: 'An early all-ages set.' })}
      />
    )

    expectInDocumentOrder([
      screen.getByTestId('ticket-line'),
      screen.getByText('An early all-ages set.'),
      screen.getByTestId('show-action-rows'),
    ])
  })

  // No link sits between two blocks of information: every verb is inside one
  // of the two labelled rows, and the rows follow the information block.
  it('puts every public verb inside the THIS SHOW or THE VENUE row', () => {
    render(<ShowHeader lifecycle="upcoming" show={phoenixShow()} />)

    const thisShow = screen.getByRole('group', { name: 'THIS SHOW' })
    const theVenue = screen.getByRole('group', { name: 'THE VENUE' })
    expect(thisShow).toContainElement(screen.getByText('Save'))
    expect(thisShow).toContainElement(screen.getByText('Add to calendar'))
    expect(thisShow).toContainElement(screen.getByTestId('add-to-collection'))
    expect(theVenue).toContainElement(screen.getByTestId('follow-venue'))
    expect(theVenue).toContainElement(
      screen.getByRole('link', { name: /More at The Venue/ })
    )
    expect(
      screen
        .getByTestId('show-lead-block')
        .querySelectorAll('button, a:not([href^="/venues/"])')
    ).toHaveLength(0)
  })

  // The moderation controls are the last row of the details column, behind a
  // small label, and reserve nothing for anybody else.
  it('renders the ADMIN row only when the caller passes controls', () => {
    const { rerender } = render(
      <ShowHeader lifecycle="upcoming" show={phoenixShow()} />
    )
    expect(screen.queryByTestId('show-admin-row')).not.toBeInTheDocument()
    expect(screen.queryByText('ADMIN')).not.toBeInTheDocument()

    rerender(
      <ShowHeader
        lifecycle="upcoming"
        show={phoenixShow()}
        actions={<button type="button">Edit</button>}
      />
    )
    const admin = screen.getByRole('group', { name: 'ADMIN' })
    expect(admin).toContainElement(screen.getByRole('button', { name: 'Edit' }))
    expectInDocumentOrder([screen.getByTestId('show-action-rows'), admin])
  })
})

describe('ShowHeader without an artist, and with text-only names', () => {
  const heading = () => screen.getByRole('heading', { level: 1 })

  it('heads the page with the title and the kind of night', () => {
    render(
      <ShowHeader
        show={makeShow({ title: 'Gimme Gimme Disco', night_kind: 'dance party' })}
        lifecycle="upcoming"
      />
    )
    expect(heading()).toHaveTextContent(/^Gimme Gimme Disco \(dance party\)$/)
    expect(heading().querySelector('a')).toBeNull()
    expect(screen.queryByText('w/')).toBeNull()
  })

  it('lists a text-only name under the title as plain text', () => {
    render(
      <ShowHeader
        show={makeShow({
          title: 'Emo Night',
          text_acts: [{ name: 'DJ Bemo Rouge', kind: null, position: 0 }],
        })}
        lifecycle="upcoming"
      />
    )
    expect(heading()).toHaveTextContent(/^Emo Night$/)
    expect(supportLineText()).toBe('w/ DJ Bemo Rouge')
    expect(screen.getByText('DJ Bemo Rouge').closest('a')).toBeNull()
  })

  it('lists everyone on a mixed bill, headed by the artist and not the title', () => {
    render(
      <ShowHeader
        show={makeShow({
          title: 'A Titled Concert',
          night_kind: 'dance party',
          artists: [
            makeArtist({ set_type: 'headliner' }),
            makeArtist({ id: 2, name: 'Second', slug: 'second', position: 1 }),
          ],
          text_acts: [{ name: 'Sample Comedian', kind: 'comedy', position: 9 }],
        })}
        lifecycle="upcoming"
      />
    )
    expect(heading()).toHaveTextContent(/^Artist$/)
    expect(supportLineText()).toBe('w/ SecondSample Comedian (comedy)')
    expect(screen.getByRole('link', { name: 'Second' })).toBeInTheDocument()
    expect(screen.getByText('Sample Comedian').closest('a')).toBeNull()
    expect(screen.queryByText('A Titled Concert')).toBeNull()
  })

  it('renders an artists-only header the same whatever the new fields say', () => {
    const artists = [
      makeArtist({ set_type: 'headliner' }),
      makeArtist({ id: 2, name: 'Second', slug: 'second', position: 1 }),
    ]
    const before = render(
      <ShowHeader show={makeShow({ artists })} lifecycle="upcoming" />
    )
    const bill = () =>
      heading().outerHTML + heading().nextElementSibling!.outerHTML
    const html = bill()
    before.unmount()
    render(
      <ShowHeader
        show={makeShow({ artists, text_acts: [], night_kind: 'dance party' })}
        lifecycle="upcoming"
      />
    )
    expect(bill()).toBe(html)
  })
})
