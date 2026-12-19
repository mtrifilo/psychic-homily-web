import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ShowBillRecurrence as Recurrence } from './ShowBillRecurrence'
import { billRecurrenceSegments } from './showTimelineCopy'
import type { ShowTimelineEntry, ShowTimelineRecurrence } from '../types'

/**
 * The group as the show header mounts it: the lines derived by the caller
 * from the archive read and the bill.
 */
function ShowBillRecurrence({
  recurrence,
  artists,
  onward,
}: {
  recurrence: ShowTimelineRecurrence[]
  artists: { id: number; name: string }[]
  onward?: React.ReactNode
}) {
  return (
    <Recurrence
      segments={billRecurrenceSegments(recurrence, artists)}
      onward={onward}
    />
  )
}

const artists = [
  { id: 1, name: 'Modest Mouse' },
  { id: 2, name: 'Califone' },
]

function makeStop(overrides: Partial<ShowTimelineEntry> = {}): ShowTimelineEntry {
  return {
    show_id: 9,
    show_slug: 'aragon-nov-2023',
    // 8:00 PM Nov 14 2023 in Chicago.
    event_date: '2023-11-15T02:00:00Z',
    timezone: 'America/Chicago',
    venue_name: 'Aragon Ballroom',
    venue_slug: 'aragon-ballroom',
    city: 'Chicago',
    state: 'IL',
    ...overrides,
  }
}

function makeEntry(
  overrides: Partial<ShowTimelineRecurrence> = {}
): ShowTimelineRecurrence {
  return {
    artist_id: 1,
    is_hometown: false,
    last_played: makeStop(),
    ...overrides,
  }
}

/** Each act's line as one string, which is how the reader receives it. */
function lines(): string[] {
  return screen
    .getAllByTestId('bill-recurrence-line')
    .map(line => line.textContent ?? '')
}

describe('ShowBillRecurrence', () => {
  it('renders nothing, label included, when the archive has nothing to say', () => {
    const { container } = render(
      <ShowBillRecurrence recurrence={[]} artists={artists} />
    )

    expect(container).toBeEmptyDOMElement()
    expect(screen.queryByTestId('show-bill-recurrence')).not.toBeInTheDocument()
    expect(screen.queryByText('LAST TIME HERE')).not.toBeInTheDocument()
  })

  it('labels its group LAST TIME HERE', () => {
    render(<ShowBillRecurrence recurrence={[makeEntry()]} artists={artists} />)

    expect(
      screen.getByRole('group', { name: 'LAST TIME HERE' })
    ).toBeInTheDocument()
  })

  it('states where and when an act last played this city', () => {
    render(<ShowBillRecurrence recurrence={[makeEntry()]} artists={artists} />)

    expect(lines()).toEqual(['Modest Mouse · Chicago, Nov 2023, Aragon Ballroom'])
  })

  // The separator between the name and the detail is decoration; the spaces
  // around it are real text, so the two are not announced run together.
  it('hides the middot from assistive tech', () => {
    render(<ShowBillRecurrence recurrence={[makeEntry()]} artists={artists} />)

    expect(screen.getByText('·')).toHaveAttribute('aria-hidden', 'true')
  })

  // "Califone last played Chicago" is true of every Chicago band and says
  // nothing; living here is the fact worth stating. The touring act rides
  // along because a group of nothing but hometown lines does not render.
  it('states the hometown claim instead of a prior date when both are known', () => {
    render(
      <ShowBillRecurrence
        recurrence={[
          makeEntry(),
          makeEntry({ artist_id: 2, is_hometown: true, last_played: makeStop() }),
        ]}
        artists={artists}
      />
    )

    expect(lines()).toContain('Califone · hometown show')
    expect(lines().join('\n')).not.toContain('Califone · Chicago')
  })

  it('states the hometown claim for an act with no prior date on record', () => {
    render(
      <ShowBillRecurrence
        recurrence={[
          makeEntry(),
          makeEntry({ artist_id: 2, is_hometown: true, last_played: null }),
        ]}
        artists={artists}
      />
    )

    expect(lines()).toContain('Califone · hometown show')
  })

  // An all-local bill has no recurrence story: the group would repeat one
  // phrase per act, and the bill above it already labels each act's hometown.
  it('renders nothing when every act on the bill is a hometown act', () => {
    const { container } = render(
      <ShowBillRecurrence
        recurrence={[
          makeEntry({ artist_id: 1, is_hometown: true, last_played: null }),
          makeEntry({ artist_id: 2, is_hometown: true, last_played: makeStop() }),
        ]}
        artists={artists}
      />
    )

    expect(container).toBeEmptyDOMElement()
    expect(screen.queryByTestId('show-bill-recurrence')).not.toBeInTheDocument()
  })

  it('gives each act its own line, in bill order', () => {
    render(
      <ShowBillRecurrence
        recurrence={[
          makeEntry(),
          makeEntry({ artist_id: 2, is_hometown: true, last_played: null }),
        ]}
        artists={artists}
      />
    )

    expect(lines()).toEqual([
      'Modest Mouse · Chicago, Nov 2023, Aragon Ballroom',
      'Califone · hometown show',
    ])
  })

  // Names come from the bill, so an entry the bill cannot name is dropped
  // rather than rendered nameless.
  it('drops an entry for an act that is not on the bill', () => {
    render(
      <ShowBillRecurrence
        recurrence={[
          makeEntry({ artist_id: 404 }),
          makeEntry(),
          makeEntry({ artist_id: 405, is_hometown: true }),
        ]}
        artists={artists}
      />
    )

    expect(lines()).toEqual(['Modest Mouse · Chicago, Nov 2023, Aragon Ballroom'])
  })

  it('renders nothing when no entry names an act on the bill', () => {
    const { container } = render(
      <ShowBillRecurrence
        recurrence={[makeEntry({ artist_id: 404 })]}
        artists={artists}
      />
    )

    expect(container).toBeEmptyDOMElement()
  })

  // An act with neither a hometown claim nor a prior date contributes no
  // line at all.
  it('drops an entry with no hometown claim and no prior date', () => {
    const { container } = render(
      <ShowBillRecurrence
        recurrence={[makeEntry({ is_hometown: false, last_played: null })]}
        artists={artists}
      />
    )

    expect(container).toBeEmptyDOMElement()
  })

  // The backend matches prior dates across a whole METRO, so the room on the
  // entry can sit in a different city than the show. The city named is the
  // entry's, or the line claims a date in a city the act did not play.
  it('names the city on the entry, not the city of the show being read', () => {
    render(
      <ShowBillRecurrence
        recurrence={[makeEntry({ last_played: makeStop({ city: 'Evanston' }) })]}
        artists={artists}
      />
    )

    expect(lines()).toEqual(['Modest Mouse · Evanston, Nov 2023, Aragon Ballroom'])
  })

  it('drops the city without a dangling comma for a place-less room', () => {
    render(
      <ShowBillRecurrence
        recurrence={[makeEntry({ last_played: makeStop({ city: '' }) })]}
        artists={artists}
      />
    )

    expect(lines()).toEqual(['Modest Mouse · Nov 2023, Aragon Ballroom'])
    expect(lines()[0]).not.toMatch(/ {2}|· ,/)
  })

  // The venue's scene link closes the group when the caller hands it over,
  // after every act's line.
  it('closes the group with the onward link after the lines', () => {
    render(
      <ShowBillRecurrence
        recurrence={[makeEntry()]}
        artists={artists}
        onward={<button type="button">More shows in Chicago</button>}
      />
    )

    const onward = screen.getByRole('button', { name: 'More shows in Chicago' })
    const [line] = screen.getAllByTestId('bill-recurrence-line')
    expect(
      line.compareDocumentPosition(onward) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })
})
