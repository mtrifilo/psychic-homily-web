import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { FestivalLineup } from './FestivalLineup'
import type { FestivalArtist } from '../types'

function makeArtist(overrides: Partial<FestivalArtist> = {}): FestivalArtist {
  return {
    id: 1,
    // One artist per row unless a test says otherwise.
    artist_id: overrides.id ?? 1,
    artist_slug: 'artist-one',
    artist_name: 'Artist One',
    text_only: false,
    act_kind: null,
    billing_tier: 'not_stated',
    position: 1,
    day_date: null,
    stage: null,
    set_time: null,
    venue_id: null,
    cancelled: false,
    cancelled_source_url: null,
    ...overrides,
  }
}

describe('FestivalLineup', () => {
  it('renders nothing when there are no artists', () => {
    const { container } = render(<FestivalLineup artists={[]} />)
    expect(container.firstChild).toBeNull()
  })

  it('renders artist names linking to artist pages', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, artist_name: 'Headliner', artist_slug: 'headliner', billing_tier: 'headliner' }),
        ]}
      />
    )
    const link = screen.getByRole('link', { name: 'Headliner' })
    expect(link).toHaveAttribute('href', '/artists/headliner')
  })

  it.each([false, true])('renders text-only acts by name with no link (multiDay %s)', multiDay => {
    const textOnly = { artist_id: null, artist_slug: '', text_only: true }
    render(
      <FestivalLineup
        multiDay={multiDay}
        artists={[
          makeArtist({ id: 1, artist_name: 'Band', artist_slug: 'band' }),
          makeArtist({ id: 2, artist_name: 'Jane Doe', act_kind: 'comedy', ...textOnly }),
          makeArtist({ id: 3, artist_name: 'John Roe', billing_tier: 'headliner', ...textOnly }),
        ]}
      />
    )
    expect(screen.getAllByRole('link').map(l => l.textContent)).toEqual(['Band'])
    expect(screen.getByText('Jane Doe')).toBeInTheDocument()
    expect(screen.getByText('John Roe')).toBeInTheDocument()
    // The kind follows the name only when the source states one.
    expect(screen.getByText('(comedy)')).toBeInTheDocument()
    expect(screen.getAllByText(/\(.*\)/)).toHaveLength(1)
  })

  it('lists a text-only act once when days are not shown', () => {
    const row = { artist_name: 'Jane Doe', artist_id: null, artist_slug: '', text_only: true }
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, day_date: '2026-06-12', ...row }),
          makeArtist({ id: 2, day_date: '2026-06-13', ...row }),
        ]}
      />
    )
    expect(screen.getAllByText('Jane Doe')).toHaveLength(1)
  })

  it('renders artists without a slug as plain text (href #)', () => {
    render(
      <FestivalLineup
        artists={[makeArtist({ artist_name: 'No Slug', artist_slug: '' })]}
      />
    )
    const link = screen.getByText('No Slug').closest('a')
    expect(link).toHaveAttribute('href', '#')
  })

  it('groups artists under their stated billing headings in display order', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, artist_name: 'Big', billing_tier: 'headliner' }),
          makeArtist({ id: 2, artist_name: 'Spinner', billing_tier: 'dj' }),
        ]}
      />
    )
    const headings = screen.getAllByRole('heading', { level: 3 })
    expect(headings.map((h) => h.textContent)).toEqual(['Headliner', 'DJ'])
    expect(screen.getByText('Big')).toBeInTheDocument()
    expect(screen.getByText('Spinner')).toBeInTheDocument()
  })

  it('lists acts with no stated level under no heading, in the order given', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, artist_name: 'Big', billing_tier: 'headliner' }),
          makeArtist({ id: 2, artist_name: 'Zebra', artist_slug: 'zebra', billing_tier: 'not_stated' }),
          makeArtist({ id: 3, artist_name: 'Apple', artist_slug: 'apple', billing_tier: 'not_stated' }),
        ]}
      />
    )
    const headings = screen.getAllByRole('heading', { level: 3 })
    expect(headings.map((h) => h.textContent)).toEqual(['Headliner'])
    expect(screen.queryByText(/not stated/i)).not.toBeInTheDocument()
    // The API's order (the source's order) is kept, not re-sorted.
    const names = screen.getAllByRole('link').map((a) => a.textContent)
    expect(names).toEqual(['Big', 'Zebra', 'Apple'])
  })

  it('treats a missing billing_tier as not stated', () => {
    render(
      <FestivalLineup
        artists={[makeArtist({ artist_name: 'Untiered', billing_tier: '' })]}
      />
    )
    expect(screen.queryByRole('heading', { level: 3 })).not.toBeInTheDocument()
    expect(screen.getByText('Untiered')).toBeInTheDocument()
  })

  it('never shows a stored value outside the vocabulary as a level', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, artist_name: 'Old Guess', artist_slug: 'old-guess', billing_tier: 'mid_card' }),
          makeArtist({ id: 2, artist_name: 'Plain', artist_slug: 'plain', billing_tier: 'not_stated' }),
        ]}
      />
    )
    expect(screen.queryByRole('heading', { level: 3 })).not.toBeInTheDocument()
    expect(screen.queryByText(/mid card/i)).not.toBeInTheDocument()
    const names = screen.getAllByRole('link').map((a) => a.textContent)
    expect(names).toEqual(['Old Guess', 'Plain'])
  })

  it('names an artist once when no days are shown, at the highest level', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, artist_id: 7, artist_name: 'Phish', billing_tier: 'headliner', day_date: '2025-05-09' }),
          makeArtist({ id: 2, artist_id: 7, artist_name: 'Phish', billing_tier: 'not_stated' }),
        ]}
      />
    )
    expect(screen.getAllByText('Phish')).toHaveLength(1)
    expect(screen.getByRole('heading', { level: 3 })).toHaveTextContent('Headliner')
  })

  it.each([
    ['source', 'Listed in poster order.'],
    ['set_time', 'Listed by set time.'],
    ['unknown', 'Listed A to Z. The poster order is not known.'],
  ])('says where the order comes from for %s', (lineupOrder, line) => {
    render(<FestivalLineup artists={[makeArtist()]} lineupOrder={lineupOrder} />)
    expect(screen.getByRole('heading', { level: 2, name: 'Lineup' })).toBeInTheDocument()
    expect(screen.getByText(line)).toBeInTheDocument()
  })

  it('shows no order line for a value it does not know', () => {
    render(<FestivalLineup artists={[makeArtist()]} lineupOrder="some_new_order" />)
    expect(screen.getByText('Artist One')).toBeInTheDocument()
    expect(screen.queryByText(/listed/i)).not.toBeInTheDocument()
  })

  it('names the headliner group for how many it holds', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, billing_tier: 'headliner' }),
          makeArtist({ id: 2, billing_tier: 'headliner' }),
        ]}
      />
    )
    expect(screen.getByRole('heading', { level: 3 })).toHaveTextContent(/^Headliners$/)
  })

  it('lists every act of a long lineup', () => {
    render(
      <FestivalLineup
        artists={Array.from({ length: 300 }, (_, i) =>
          makeArtist({ id: i + 1, artist_name: `Act ${i + 1}` })
        )}
      />
    )
    expect(screen.getAllByRole('link')).toHaveLength(300)
  })

  it('splits acts with no stated level by stage once half the acts have a stage', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, artist_name: 'Top', billing_tier: 'headliner', stage: 'Main stage' }),
          makeArtist({ id: 2, artist_name: 'Nowhere', stage: ' ' }),
          makeArtist({ id: 3, artist_name: 'First', stage: 'Main stage' }),
          makeArtist({ id: 4, artist_name: 'Second', stage: 'Second stage' }),
          makeArtist({ id: 5, artist_name: 'Third', stage: 'Main stage' }),
        ]}
      />
    )
    expect(
      screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)
    ).toEqual(['Headliner', 'Main stage', 'Second stage', 'Stage not known'])
    expect(screen.getAllByRole('link').map((a) => a.textContent)).toEqual([
      'Top', 'First', 'Third', 'Second', 'Nowhere',
    ])
  })

  it('uses a stage stated on any of an act\'s collapsed rows', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, artist_id: 7, artist_name: 'Phish', day_date: '2025-05-09' }),
          makeArtist({ id: 2, artist_id: 7, artist_name: 'Phish', stage: 'Main stage' }),
          makeArtist({ id: 3, artist_name: 'Wilco', stage: 'Second stage' }),
        ]}
      />
    )
    expect(screen.getAllByText('Phish')).toHaveLength(1)
    expect(
      screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)
    ).toEqual(['Main stage', 'Second stage'])
  })

  it('keeps one list, in order, when only one stage is known', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, artist_name: 'Zebra', stage: 'Main stage' }),
          makeArtist({ id: 2, artist_name: 'Nowhere' }),
          makeArtist({ id: 3, artist_name: 'Apple', stage: 'Main stage' }),
        ]}
      />
    )
    expect(screen.queryByRole('heading', { level: 3 })).not.toBeInTheDocument()
    expect(screen.getAllByRole('link').map((a) => a.textContent)).toEqual([
      'Zebra', 'Nowhere', 'Apple',
    ])
  })

  it('keeps one list, in order, when fewer than half the acts have a stage', () => {
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, artist_name: 'Zebra' }),
          makeArtist({ id: 2, artist_name: 'Staged', stage: 'Main stage' }),
          makeArtist({ id: 3, artist_name: 'Apple' }),
          makeArtist({ id: 4, artist_name: 'Elsewhere', stage: 'Second stage' }),
          makeArtist({ id: 5, artist_name: 'Mango' }),
        ]}
      />
    )
    expect(screen.queryByRole('heading', { level: 3 })).not.toBeInTheDocument()
    expect(screen.queryByText('Stage not known')).not.toBeInTheDocument()
    expect(screen.getAllByRole('link').map((a) => a.textContent)).toEqual([
      'Zebra', 'Staged', 'Apple', 'Elsewhere', 'Mango',
    ])
  })

  it('counts stages over the acts under stage headings, not the headliners', () => {
    // Four of seven acts have a stage, but only two of the five listed by stage.
    const staged = { stage: 'Main stage' }
    render(
      <FestivalLineup
        artists={[
          makeArtist({ id: 1, billing_tier: 'headliner', ...staged }),
          makeArtist({ id: 2, billing_tier: 'headliner', ...staged }),
          makeArtist({ id: 3, ...staged }),
          makeArtist({ id: 4, stage: 'Second stage' }),
          makeArtist({ id: 5 }),
          makeArtist({ id: 6 }),
          makeArtist({ id: 7 }),
        ]}
      />
    )
    expect(screen.queryByText('Main stage')).not.toBeInTheDocument()
    expect(screen.queryByText('Stage not known')).not.toBeInTheDocument()
  })

  it('says headliners stand apart from an A to Z list', () => {
    render(
      <FestivalLineup
        lineupOrder="unknown"
        artists={[makeArtist({ id: 1, billing_tier: 'headliner' }), makeArtist({ id: 2 })]}
      />
    )
    expect(
      screen.getByText(
        'Headliners as stated; everyone else A to Z, because the poster order is not known.'
      )
    ).toBeInTheDocument()
  })

  it('does not mention stages when none is known', () => {
    render(<FestivalLineup artists={[makeArtist()]} />)
    expect(screen.queryByText('Stage not known')).not.toBeInTheDocument()
  })

  describe('multiDay grouping', () => {
    it('renders a day header per distinct day_date', () => {
      render(
        <FestivalLineup
          multiDay
          artists={[
            makeArtist({ id: 1, artist_name: 'Day1 Act', day_date: '2025-05-09' }),
            makeArtist({ id: 2, artist_name: 'Day2 Act', day_date: '2025-05-10' }),
          ]}
        />
      )
      // Friday May 9 / Saturday May 10, 2025 — assert on the weekday+month text.
      expect(screen.getByText(/May 9/)).toBeInTheDocument()
      expect(screen.getByText(/May 10/)).toBeInTheDocument()
      expect(screen.getByText('Day1 Act')).toBeInTheDocument()
      expect(screen.getByText('Day2 Act')).toBeInTheDocument()
    })

    it('lists an artist under each day played, without a duplicate-key warning', () => {
      const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
      render(
        <FestivalLineup
          multiDay
          artists={[
            makeArtist({ id: 1, artist_id: 9, artist_name: 'Phish', day_date: '2025-05-09' }),
            makeArtist({ id: 2, artist_id: 9, artist_name: 'Phish', day_date: '2025-05-11' }),
          ]}
        />
      )
      expect(
        screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)
      ).toEqual(['Friday, May 9', 'Sunday, May 11'])
      expect(screen.getAllByRole('link', { name: 'Phish' })).toHaveLength(2)
      expect(consoleError).not.toHaveBeenCalled()
      consoleError.mockRestore()
    })

    it('buckets day-less artists under Day not known, after the days', () => {
      render(
        <FestivalLineup
          multiDay
          artists={[
            makeArtist({ id: 1, artist_name: 'Unscheduled', day_date: null }),
            makeArtist({ id: 2, artist_name: 'Scheduled', day_date: '2025-05-09' }),
          ]}
        />
      )
      expect(
        screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)
      ).toEqual(['Friday, May 9', 'Day not known'])
      expect(screen.getByText('Unscheduled')).toBeInTheDocument()
    })

    it('puts level headings under the day heading', () => {
      render(
        <FestivalLineup
          multiDay
          artists={[makeArtist({ billing_tier: 'headliner', day_date: '2025-05-09' })]}
        />
      )
      expect(screen.getByRole('heading', { level: 4 })).toHaveTextContent('Headliner')
    })
  })

  describe('cancellations', () => {
    const source = 'https://example.com/news'
    const friday = { day_date: '2025-06-13', source_url: `${source}/friday` }
    const names = () => screen.getAllByRole('link').map((a) => a.textContent)
    const struckNames = () =>
      Array.from(document.querySelectorAll('s'), (name) => name.textContent)
    const headings = () =>
      screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)

    it('strikes a single cancelled act and keeps its link, with no source beside it', () => {
      render(
        <FestivalLineup
          artists={[
            makeArtist({ id: 1, artist_name: 'Off', artist_slug: 'off', cancelled_source_url: source }),
            makeArtist({ id: 2, artist_name: 'On', artist_slug: 'on' }),
            makeArtist({
              id: 3, artist_id: null, artist_name: 'Jane Doe', text_only: true, act_kind: 'comedy',
              cancelled_source_url: source,
            }),
          ]}
        />
      )
      expect(screen.getByRole('link', { name: 'Off cancelled' })).toHaveAttribute(
        'href',
        '/artists/off'
      )
      expect(struckNames()).toEqual(['Off', 'Jane Doe'])
      expect(screen.getByText(/comedy/).parentElement).toHaveTextContent(
        'Jane Doe (comedy) cancelled'
      )
      expect(names()).toEqual(['Off cancelled', 'On'])
    })

    it.each([
      [null, []],
      [source, ['Phish']],
    ])('without days, an act whose other row is marked %s strikes %j', (other, struck) => {
      render(
        <FestivalLineup
          artists={[
            makeArtist({ id: 1, artist_id: 7, artist_name: 'Phish', cancelled_source_url: source }),
            makeArtist({ id: 2, artist_id: 7, artist_name: 'Phish', cancelled_source_url: other }),
          ]}
        />
      )
      expect(screen.getAllByText('Phish')).toHaveLength(1)
      expect(struckNames()).toEqual(struck)
    })

    it('gives a cancelled day one badge and its source, and strikes no name under it', () => {
      render(
        <FestivalLineup
          multiDay
          cancelledDays={[friday]}
          artists={[
            makeArtist({ id: 1, artist_name: 'Thursday Act', day_date: '2025-06-12' }),
            makeArtist({
              id: 2, artist_name: 'Friday Act', day_date: '2025-06-13', cancelled_source_url: source,
            }),
          ]}
        />
      )
      expect(headings()).toEqual(['Thursday, June 12', 'Friday, June 13 Cancelled'])
      expect(
        screen.getByText(/This day did not take place\. These acts had been announced for it\./)
      ).toBeInTheDocument()
      expect(screen.getByText('Source')).toHaveAttribute('href', friday.source_url)
      expect(screen.getByText('Friday Act')).toHaveClass('text-muted-foreground')
      expect(struckNames()).toEqual([])
      expect(screen.getByText('Thursday Act')).not.toHaveClass('text-muted-foreground')
      expect(screen.queryByText('cancelled')).not.toBeInTheDocument()
    })

    it('without day headings, shows the cancelled day after one list of the others', () => {
      render(
        <FestivalLineup
          cancelledDays={[friday]}
          artists={[
            makeArtist({ id: 1, artist_name: 'Friday Act', day_date: '2025-06-13' }),
            makeArtist({ id: 2, artist_name: 'Saturday Act', day_date: '2025-06-14' }),
            makeArtist({ id: 3, artist_name: 'Undated' }),
          ]}
        />
      )
      expect(headings()).toEqual(['Friday, June 13 Cancelled'])
      expect(names()).toEqual(['Saturday Act', 'Undated', 'Source', 'Friday Act'])
    })

    it('shows a cancelled day no act is dated to, without claiming acts for it', () => {
      render(<FestivalLineup artists={[]} lineupOrder="source" cancelledDays={[friday]} />)
      expect(headings()).toEqual(['Friday, June 13 Cancelled'])
      expect(screen.getByText(/This day did not take place\./)).toBeInTheDocument()
      expect(screen.queryByText(/had been announced/)).not.toBeInTheDocument()
      expect(screen.queryByText(/poster order/)).not.toBeInTheDocument()
    })

    it('shows a cancelled edition as announced, with no mark on a day or an act', () => {
      render(
        <FestivalLineup
          multiDay
          editionCancelled
          lineupOrder="source"
          cancelledDays={[friday]}
          artists={[
            makeArtist({ id: 1, artist_name: 'One', day_date: '2025-06-12' }),
            makeArtist({ id: 2, artist_name: 'Two', day_date: '2025-06-13', cancelled_source_url: source }),
          ]}
        />
      )
      expect(screen.getByRole('heading', { level: 2 })).toHaveTextContent('Announced lineup')
      expect(screen.getByText('Announced before the cancellation.')).toBeInTheDocument()
      expect(screen.queryByText(/poster order/)).not.toBeInTheDocument()
      expect(headings()).toEqual(['Thursday, June 12', 'Friday, June 13'])
      expect(names()).toEqual(['One', 'Two'])
      expect(screen.getByText('One')).toHaveClass('text-muted-foreground')
      expect(struckNames()).toEqual([])
    })

    it('says that nobody played once the festival is over', () => {
      render(<FestivalLineup editionCancelled ended artists={[makeArtist()]} />)
      expect(screen.getByText('Announced before the cancellation. Nobody played.')).toBeInTheDocument()
    })
  })
})
