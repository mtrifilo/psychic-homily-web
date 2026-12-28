import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { FestivalCard } from './FestivalCard'
import type { FestivalListItem } from '../types'

function makeFestival(overrides: Partial<FestivalListItem> = {}): FestivalListItem {
  return {
    id: 1,
    name: 'FORM Arcosanti',
    slug: 'form-arcosanti-2025',
    series_slug: 'form-arcosanti',
    edition_year: 2025,
    city: 'Mayer',
    state: 'AZ',
    start_date: '2025-05-09',
    end_date: '2025-05-11',
    status: 'confirmed',
    artist_count: 12,
    venue_count: 1,
    ...overrides,
  }
}

describe('FestivalCard', () => {
  it('renders as an article with the festival name linking to its page', () => {
    render(<FestivalCard festival={makeFestival()} />)
    expect(screen.getByRole('article')).toBeInTheDocument()
    const link = screen.getByRole('link', { name: 'FORM Arcosanti' })
    expect(link).toHaveAttribute('href', '/festivals/form-arcosanti-2025')
  })

  it('renders the status badge label', () => {
    render(<FestivalCard festival={makeFestival({ status: 'announced' })} />)
    expect(screen.getByText('Announced')).toBeInTheDocument()
  })

  it('renders the city/state location', () => {
    render(<FestivalCard festival={makeFestival()} />)
    expect(screen.getByText('Mayer, AZ')).toBeInTheDocument()
  })

  it('renders the formatted date range and edition year', () => {
    render(<FestivalCard festival={makeFestival()} />)
    expect(screen.getByText('May 9–11, 2025')).toBeInTheDocument()
    expect(screen.getByText('2025')).toBeInTheDocument()
  })

  it.each(['compact', 'comfortable', 'expanded'] as const)(
    'strikes the dates of a cancelled edition and says so beside them (%s)',
    (density) => {
      const { rerender } = render(
        <FestivalCard festival={makeFestival({ status: 'cancelled' })} density={density} />
      )
      const dates = screen.getByText('May 9–11, 2025')
      expect(dates.tagName).toBe('S')
      expect(dates.parentElement).toHaveTextContent(/^May 9–11, 2025 \(cancelled\)$/)
      // getByText throws on a second copy, which would be read out twice.
      const word = screen.getByText('(cancelled)')
      expect(word.closest('[class*="sr-only"], [aria-hidden="true"]')).toBeNull()

      rerender(<FestivalCard festival={makeFestival({ status: 'completed' })} density={density} />)
      expect(screen.getByText('May 9–11, 2025').tagName).toBe('SPAN')
      expect(screen.queryByText(/\(cancelled\)/)).not.toBeInTheDocument()
    }
  )

  it('singularizes the artist count', () => {
    render(<FestivalCard festival={makeFestival({ artist_count: 1 })} />)
    expect(screen.getByText('1 artist')).toBeInTheDocument()
  })

  it('pluralizes the artist count', () => {
    render(<FestivalCard festival={makeFestival({ artist_count: 12 })} />)
    expect(screen.getByText('12 artists')).toBeInTheDocument()
  })

  it('omits location when neither city nor state is set', () => {
    render(
      <FestivalCard festival={makeFestival({ city: null, state: null })} />
    )
    expect(screen.queryByText(/, AZ/)).not.toBeInTheDocument()
  })

  describe('compact density', () => {
    it('renders the name as a link and the artist count', () => {
      render(<FestivalCard festival={makeFestival()} density="compact" />)
      const link = screen.getByRole('link', { name: 'FORM Arcosanti' })
      expect(link).toHaveAttribute('href', '/festivals/form-arcosanti-2025')
      expect(screen.getByText('12 artists')).toBeInTheDocument()
    })

    // jsdom applies no stylesheet, so the phone-only and wide-only parts are
    // told apart by their breakpoint classes.
    const facts = () => screen.getByText('12 artists').parentElement!
    const factsWithout = (hiddenClass: string) =>
      Array.from(facts().children)
        .filter((fact) => !fact.classList.contains(hiddenClass))
        .map((fact) => fact.textContent)
    const phoneFacts = () => factsWithout('max-sm:hidden')

    it('wraps the name on a phone and cuts it only from sm up', () => {
      render(<FestivalCard festival={makeFestival()} density="compact" />)
      const link = screen.getByRole('link', { name: 'FORM Arcosanti' })
      expect(link).toHaveClass('sm:truncate', 'max-sm:break-words')
      expect(link).not.toHaveClass('truncate')
    })

    it('lists dates, place and artist count on a phone, without the year column', () => {
      render(<FestivalCard festival={makeFestival()} density="compact" />)
      expect(phoneFacts()).toEqual(['May 9–11, 2025 ·', 'Mayer, AZ ·', '12 artists'])
      expect(screen.getByText('2025')).toHaveClass('max-sm:hidden')
      for (const dot of screen.getAllByText('·')) {
        expect(dot).toHaveClass('sm:hidden')
        expect(dot).toHaveAttribute('aria-hidden', 'true')
      }
    })

    it('keeps the facts as columns of the row from sm up, the place before the dates', () => {
      render(<FestivalCard festival={makeFestival()} density="compact" />)
      expect(facts()).toHaveClass('flex', 'flex-wrap', 'sm:contents')
      // The dots are text here; `sm:hidden` on each is asserted above.
      expect(factsWithout('sm:hidden')).toEqual(['Mayer, AZ', 'May 9–11, 2025 ·', '12 artists'])
    })

    it('lists two facts for a festival with no place', () => {
      render(
        <FestivalCard festival={makeFestival({ city: null, state: null })} density="compact" />
      )
      expect(phoneFacts()).toEqual(['May 9–11, 2025 ·', '12 artists'])
    })

    it('puts the cancelled word with the dates in the phone facts', () => {
      render(<FestivalCard festival={makeFestival({ status: 'cancelled' })} density="compact" />)
      expect(phoneFacts()).toEqual([
        'May 9–11, 2025 (cancelled) ·',
        'Mayer, AZ ·',
        '12 artists',
      ])
    })
  })

  describe('expanded density', () => {
    it('shows the venue count when present', () => {
      render(
        <FestivalCard
          festival={makeFestival({ venue_count: 3 })}
          density="expanded"
        />
      )
      expect(screen.getByText('3 venues')).toBeInTheDocument()
    })

    it('hides the venue count when zero', () => {
      render(
        <FestivalCard
          festival={makeFestival({ venue_count: 0 })}
          density="expanded"
        />
      )
      expect(screen.queryByText(/venue/)).not.toBeInTheDocument()
    })
  })
})
