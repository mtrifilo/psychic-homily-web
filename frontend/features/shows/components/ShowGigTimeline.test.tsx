import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ShowGigTimeline } from './ShowGigTimeline'
import type { ShowTimelineEntry } from '../types'

function makeEntry(overrides: Partial<ShowTimelineEntry> = {}): ShowTimelineEntry {
  return {
    show_id: 2,
    show_slug: 'metro-aug-9',
    // 9:00 PM Aug 9 in Chicago.
    event_date: '2025-08-10T02:00:00Z',
    timezone: 'America/Chicago',
    venue_name: 'Metro',
    venue_slug: 'metro',
    city: 'Chicago',
    state: 'IL',
    ...overrides,
  }
}

/** The glyphs the module paints for each direction, as rendered characters. */
const LEFT_ARROW = '←'
const RIGHT_ARROW = '→'

/**
 * The show being read, as a stop on its own spine. The module formats it with
 * the same helpers it formats the neighbours with, so this is raw payload
 * rather than pre-built label strings: 9:00 PM Aug 12 in Chicago renders as
 * `AUG 12 · SALT SHED`, and its year is what the neighbours' dates are compared
 * against.
 *
 * Accessible-name assertions below match the direction prefix with `\s*` rather
 * than a literal space: the prefix and the label are separate text nodes and
 * the computed name concatenates each node's TRIMMED text.
 */
const current = {
  event_date: '2025-08-13T02:00:00Z',
  timezone: 'America/Chicago',
  venue_name: 'Salt Shed',
  city: 'Chicago',
  state: 'IL',
}

describe('ShowGigTimeline', () => {
  it('renders nothing when there is no neighbour in either direction', () => {
    const { container } = render(
      <ShowGigTimeline current={current} previous={null} next={null} />
    )

    expect(container).toBeEmptyDOMElement()
    expect(screen.queryByTestId('show-gig-timeline')).not.toBeInTheDocument()
  })

  it('renders with only a previous neighbour', () => {
    render(
      <ShowGigTimeline current={current} previous={makeEntry()} next={null} />
    )

    expect(screen.getByTestId('show-gig-timeline')).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: /^Previous show:\s*AUG 9 METRO, CHICAGO$/ })
    ).toBeInTheDocument()
  })

  it('renders with only a next neighbour', () => {
    render(
      <ShowGigTimeline
        current={current}
        previous={null}
        next={makeEntry({
          show_slug: 'royal-oak-aug-14',
          event_date: '2025-08-15T02:00:00Z',
          venue_name: '',
          city: 'Royal Oak',
          state: 'MI',
        })}
      />
    )

    expect(screen.getByTestId('show-gig-timeline')).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: /^Next show:\s*AUG 14 ROYAL OAK, MI$/ })
    ).toBeInTheDocument()
  })

  it('links each neighbour to its own show page', () => {
    render(
      <ShowGigTimeline
        current={current}
        previous={makeEntry()}
        next={makeEntry({
          show_id: 3,
          show_slug: 'salt-shed-aug-14',
          event_date: '2025-08-15T02:00:00Z',
          venue_name: 'Salt Shed',
        })}
      />
    )

    expect(
      screen.getByRole('link', { name: /Previous show/ })
    ).toHaveAttribute('href', '/shows/metro-aug-9')
    expect(screen.getByRole('link', { name: /Next show/ })).toHaveAttribute(
      'href',
      '/shows/salt-shed-aug-14'
    )
  })

  // `/shows/` is the shows INDEX, so an unguarded href would silently take the
  // reader off the page instead of failing visibly.
  it('renders a slug-less neighbour as unlinked text', () => {
    const { container } = render(
      <ShowGigTimeline
        current={current}
        previous={makeEntry({ show_slug: '' })}
        next={null}
      />
    )

    expect(screen.queryAllByRole('link')).toHaveLength(0)
    expect(container.querySelector('a[href="/shows/"]')).toBeNull()
    expect(container.querySelector('a[href="/shows"]')).toBeNull()
    expect(container.textContent).toContain('AUG 9 · METRO, CHICAGO')
  })

  // The marker names the room and nothing else: the city is what tells two
  // neighbours apart, and the lead line above already carries the address.
  it('renders the current date and room as text, never as a link', () => {
    render(
      <ShowGigTimeline current={current} previous={makeEntry()} next={null} />
    )

    const marker = screen.getByTestId('gig-timeline-current')
    expect(marker).toHaveTextContent('AUG 12 · SALT SHED')
    expect(marker.closest('a')).toBeNull()
    expect(marker.querySelector('a')).toBeNull()
  })

  // The group is labelled for what it is; the landmark keeps its longer name.
  it('labels the group ON THIS TOUR', () => {
    render(
      <ShowGigTimeline current={current} previous={makeEntry()} next={null} />
    )

    expect(
      screen.getByRole('navigation', { name: 'Gig timeline' })
    ).toHaveTextContent(/^ON THIS TOUR/)
  })

  // Stacked at every width: the current stop sits between its neighbours, so
  // it is never hidden at one breakpoint and shown at another.
  it('lists previous, current, next in that order with the current stop always shown', () => {
    render(
      <ShowGigTimeline
        current={current}
        previous={makeEntry()}
        next={makeEntry({
          show_id: 3,
          show_slug: 'royal-oak-aug-14',
          event_date: '2025-08-15T02:00:00Z',
          venue_name: '',
          city: 'Royal Oak',
          state: 'MI',
        })}
      />
    )

    const [previous, next] = screen.getAllByRole('link')
    const marker = screen.getByTestId('gig-timeline-current')
    expect(marker.className).not.toMatch(/(^|\s)hidden(\s|$)/)
    expect(
      previous.compareDocumentPosition(marker) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    expect(
      marker.compareDocumentPosition(next) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })

  // The separator between date and place is decoration.
  it('hides the middot between date and place from assistive tech', () => {
    render(
      <ShowGigTimeline current={current} previous={makeEntry()} next={null} />
    )

    for (const dot of screen.getAllByText('·')) {
      expect(dot).toHaveAttribute('aria-hidden', 'true')
    }
  })

  // The arrows are aria-hidden decoration, so the direction has to be in the
  // announced text of each stop or it is not in the document at all.
  it('announces the direction of each stop to a screen reader', () => {
    render(
      <ShowGigTimeline
        current={current}
        previous={makeEntry()}
        next={makeEntry({
          show_id: 3,
          show_slug: 'salt-shed-aug-14',
          event_date: '2025-08-15T02:00:00Z',
          venue_name: 'Salt Shed',
        })}
      />
    )

    const [previous, next] = screen.getAllByRole('link')
    expect(previous).toHaveAccessibleName(/^Previous show:/)
    expect(next).toHaveAccessibleName(/^Next show:/)
  })

  // A neighbour in a different venue-local year carries its year; the subject
  // year is the one the spine compares against.
  it('carries the year on a neighbour outside the subject year', () => {
    render(
      <ShowGigTimeline
        current={current}
        previous={makeEntry({
          event_date: '2024-12-31T04:00:00Z',
          venue_name: 'Empty Bottle',
        })}
        next={null}
      />
    )

    expect(
      screen.getByRole('link', {
        name: /^Previous show:\s*DEC 30 2024 EMPTY BOTTLE, CHICAGO$/,
      })
    ).toBeInTheDocument()
  })

  // Each glyph lives inside its own direction's guard, so a one-sided spine
  // renders no arrow pointing at a date that is not there.
  describe('arrows', () => {
    it('renders no forward arrow when there is no next show', () => {
      const { container } = render(
        <ShowGigTimeline current={current} previous={makeEntry()} next={null} />
      )

      expect(container.textContent).not.toContain(RIGHT_ARROW)
      expect(container.textContent).toContain(LEFT_ARROW)
    })

    it('renders no backward arrow when there is no previous show', () => {
      const { container } = render(
        <ShowGigTimeline current={current} previous={null} next={makeEntry()} />
      )

      expect(container.textContent).not.toContain(LEFT_ARROW)
      expect(container.textContent).toContain(RIGHT_ARROW)
    })
  })

  // The heading above prints every curated headliner while these dates belong
  // to exactly one of them, so the landmark says whose route this is.
  describe('landmark name', () => {
    it('names the act the spine follows', () => {
      render(
        <ShowGigTimeline
          current={current}
          previous={makeEntry()}
          next={null}
          headlinerName="Modest Mouse"
        />
      )

      expect(
        screen.getByRole('navigation', { name: 'Gig timeline for Modest Mouse' })
      ).toBeInTheDocument()
    })

    it('falls back to the bare landmark label when no act is named', () => {
      render(
        <ShowGigTimeline current={current} previous={makeEntry()} next={null} />
      )

      expect(
        screen.getByRole('navigation', { name: 'Gig timeline' })
      ).toBeInTheDocument()
    })
  })

  // Each stop is marked on ITS OWN zone, including the stop the reader is on.
  // A spine that marked per-row but left its own middle marker unmarked would
  // print the header's guessed day twice, once qualified and once not.
  describe('the guessed-day marker', () => {
    const zoneless = { timezone: null, state: 'England', city: 'London' }

    it('marks the current stop when its own zone is unnameable', () => {
      render(
        <ShowGigTimeline
          current={{ ...current, ...zoneless, venue_name: 'The Windmill' }}
          previous={makeEntry()}
          next={null}
        />
      )

      expect(screen.getByTestId('gig-timeline-current')).toHaveTextContent(
        '~AUG 12 · THE WINDMILL'
      )
      // The neighbour keeps its own answer; the marking is not a page mode.
      expect(
        screen.getByRole('link', { name: /Previous show:\s*AUG 9 METRO, CHICAGO/ })
      ).toBeInTheDocument()
    })

    it('leaves the current stop unmarked when the state map answers', () => {
      render(
        <ShowGigTimeline
          current={{ ...current, timezone: null }}
          previous={makeEntry()}
          next={null}
        />
      )

      expect(screen.getByTestId('gig-timeline-current')).toHaveTextContent(
        'AUG 12 · SALT SHED'
      )
      expect(screen.queryByText(/~AUG 12/)).not.toBeInTheDocument()
    })

    it('marks a neighbour whose own zone is unnameable', () => {
      render(
        <ShowGigTimeline
          current={current}
          previous={makeEntry({ ...zoneless, venue_name: 'The Windmill' })}
          next={null}
        />
      )

      expect(
        screen.getByRole('link', {
          name: /Previous show:\s*~AUG 9 THE WINDMILL, LONDON/,
        })
      ).toBeInTheDocument()
    })
  })
})
