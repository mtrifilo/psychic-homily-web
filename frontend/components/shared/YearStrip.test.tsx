import { describe, it, expect, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { YearStrip, type YearStripEntry } from './YearStrip'

const years: YearStripEntry[] = [
  { year: 2026, count: 34, href: '/venues/rebel?year=2026#past-shows' },
  { year: 2025, count: 161, href: '/venues/rebel?year=2025#past-shows' },
  { year: 2024, count: 98, href: '/venues/rebel?year=2024#past-shows' },
]

type StripProps = React.ComponentProps<typeof YearStrip>

function renderStrip(props: Partial<StripProps> = {}) {
  return render(
    <YearStrip
      years={years}
      allYearsHref="/venues/rebel#past-shows"
      ariaLabel="Filter shows by year"
      {...props}
    />
  )
}

describe('YearStrip', () => {
  it('renders nothing when no year has rows', () => {
    const { container } = renderStrip({
      years: [{ year: 2026, count: 0, href: '/x' }],
    })
    expect(container).toBeEmptyDOMElement()
  })

  it('renders nothing when the years list is empty', () => {
    const { container } = renderStrip({ years: [] })
    expect(container).toBeEmptyDOMElement()
  })

  it('labels the nav landmark with the consumer-supplied name', () => {
    renderStrip()
    expect(
      screen.getByRole('navigation', { name: 'Filter shows by year' })
    ).toBeInTheDocument()
  })

  it('renders each year as a real <a href> with its count', () => {
    renderStrip()
    const link = screen.getByRole('link', { name: '2025 (161)' })
    expect(link).toHaveAttribute('href', '/venues/rebel?year=2025#past-shows')
  })

  it('strikes a cancelled year, keeps its link and says so instead of a count', () => {
    renderStrip({
      years: [years[0], { ...years[1], cancelled: true }],
      currentYear: 2026,
    })
    const link = screen.getByRole('link', { name: '2025 (cancelled)' })
    expect(link).toHaveAttribute('href', years[1].href)
    expect(link.querySelector('s')).toHaveTextContent('2025')
    expect(within(link).getByText('(cancelled)')).toHaveClass('hidden', 'sm:inline')
    expect(document.querySelectorAll('s')).toHaveLength(1)
  })

  it('names a cancelled current year at every width, without a strike', () => {
    renderStrip({ years: [{ ...years[0], cancelled: true }, years[1]], currentYear: 2026 })
    const link = screen.getByRole('link', { name: '2026 (cancelled)' })
    expect(link.querySelector('s')).toBeNull()
    expect(within(link).getByText('(cancelled)')).not.toHaveClass('hidden')
  })

  it('leads with an all-years link', () => {
    renderStrip()
    expect(screen.getByRole('link', { name: 'All years' })).toHaveAttribute(
      'href',
      '/venues/rebel#past-shows'
    )
  })

  it('honors a custom all-years label', () => {
    renderStrip({ allYearsLabel: 'Everything' })
    expect(screen.getByRole('link', { name: 'Everything' })).toBeInTheDocument()
  })

  it('never renders a zero-count year', () => {
    renderStrip({
      years: [...years, { year: 2023, count: 0, href: '/venues/rebel?year=2023' }],
    })
    expect(screen.queryByRole('link', { name: /2023/ })).not.toBeInTheDocument()
  })

  it('marks the current year with aria-current and keeps it a link', () => {
    renderStrip({ currentYear: 2025 })
    const current = screen.getByRole('link', { name: '2025 (161)' })
    expect(current).toHaveAttribute('aria-current', 'page')
    expect(current).toHaveAttribute('href', '/venues/rebel?year=2025#past-shows')
    expect(current.className).toContain('font-bold')
    expect(current.className).toContain('underline')
  })

  it('marks all-years current when no year is selected', () => {
    renderStrip()
    expect(screen.getByRole('link', { name: 'All years' })).toHaveAttribute(
      'aria-current',
      'page'
    )
    expect(
      screen.getByRole('link', { name: '2025 (161)' })
    ).not.toHaveAttribute('aria-current')
  })

  it('drops the all-years aria-current once a year is selected', () => {
    renderStrip({ currentYear: 2024 })
    expect(
      screen.getByRole('link', { name: 'All years' })
    ).not.toHaveAttribute('aria-current')
  })

  it('preserves the consumer ordering rather than sorting', () => {
    renderStrip({ years: [...years].reverse() })
    const rendered = within(screen.getByRole('list'))
      .getAllByRole('link')
      .map((link) => link.textContent)
    expect(rendered).toEqual(['All years', '2024 (98)', '2025 (161)', '2026 (34)'])
  })

  it('structures the years as a list', () => {
    renderStrip()
    expect(
      within(screen.getByRole('list')).getAllByRole('listitem')
    ).toHaveLength(4)
  })

  it('separates years with a decorative dot', () => {
    renderStrip()
    screen.getAllByText('·').forEach((dot) => {
      expect(dot).toHaveAttribute('aria-hidden', 'true')
    })
  })

  it('fires onNavigate with the year, and null for all years', async () => {
    const user = userEvent.setup()
    const onNavigate = vi.fn()
    renderStrip({ onNavigate })
    await user.click(screen.getByRole('link', { name: '2024 (98)' }))
    expect(onNavigate).toHaveBeenCalledWith(2024)
    await user.click(screen.getByRole('link', { name: 'All years' }))
    expect(onNavigate).toHaveBeenCalledWith(null)
  })

  it('renders no disclosure when collapseAfter is unset', () => {
    renderStrip()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('renders no disclosure when it would hide a single year', () => {
    // 3 years with collapseAfter=2 would hide exactly one; the toggle costs
    // more than it saves.
    renderStrip({ collapseAfter: 2 })
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('hides the tail behind a disclosure past collapseAfter', () => {
    renderStrip({ collapseAfter: 1 })
    const toggle = screen.getByRole('button', { name: /older/ })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(screen.getByRole('link', { name: '2026 (34)' })).toBeVisible()
    // Collapsed years leave the accessibility tree entirely, so they are only
    // reachable with `hidden: true`.
    expect(
      screen.queryByRole('link', { name: '2025 (161)' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: '2025 (161)', hidden: true })
    ).not.toBeVisible()
  })

  it('keeps collapsed years in the DOM as crawlable links', () => {
    const { container } = renderStrip({ collapseAfter: 1 })
    expect(
      container.querySelector('a[href="/venues/rebel?year=2024#past-shows"]')
    ).toBeInTheDocument()
  })

  it('expands and collapses the tail on toggle', async () => {
    const user = userEvent.setup()
    renderStrip({ collapseAfter: 1 })
    await user.click(screen.getByRole('button', { name: /older/ }))
    const toggle = screen.getByRole('button', { name: /fewer/ })
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('link', { name: '2025 (161)' })).toBeVisible()
    await user.click(toggle)
    expect(
      screen.getByRole('link', { name: '2025 (161)', hidden: true })
    ).not.toBeVisible()
  })

  it('points the disclosure at the year list it controls', () => {
    renderStrip({ collapseAfter: 1 })
    const toggle = screen.getByRole('button', { name: /older/ })
    const controls = toggle.getAttribute('aria-controls')
    expect(controls).toBeTruthy()
    expect(screen.getByRole('list')).toHaveAttribute('id', controls as string)
  })

  it('starts expanded when the selected year sits in the hidden tail', () => {
    renderStrip({ collapseAfter: 1, currentYear: 2024 })
    expect(
      screen.getByRole('button', { name: /fewer/ })
    ).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('link', { name: '2024 (98)' })).toBeVisible()
  })

  it('starts collapsed when the selected year is already visible', () => {
    renderStrip({ collapseAfter: 1, currentYear: 2026 })
    expect(
      screen.getByRole('button', { name: /older/ })
    ).toHaveAttribute('aria-expanded', 'false')
  })

  it('opens the disclosure when a soft navigation selects a tail year', () => {
    // Soft navigation re-renders rather than remounting, so the mount-time
    // initializer never runs again.
    const { rerender } = renderStrip({ collapseAfter: 1, currentYear: 2026 })
    expect(screen.getByRole('button', { name: /older/ })).toBeInTheDocument()
    rerender(
      <YearStrip
        years={years}
        allYearsHref="/venues/rebel#past-shows"
        ariaLabel="Filter shows by year"
        collapseAfter={1}
        currentYear={2024}
      />
    )
    expect(screen.getByRole('button', { name: /fewer/ })).toHaveAttribute(
      'aria-expanded',
      'true'
    )
    expect(screen.getByRole('link', { name: '2024 (98)' })).toBeVisible()
  })

  it('does not reopen a manually collapsed strip on unrelated re-renders', async () => {
    const user = userEvent.setup()
    const { rerender } = renderStrip({ collapseAfter: 1, currentYear: 2024 })
    await user.click(screen.getByRole('button', { name: /fewer/ }))
    rerender(
      <YearStrip
        years={years}
        allYearsHref="/venues/rebel#past-shows"
        ariaLabel="Filter shows by year"
        collapseAfter={1}
        currentYear={2024}
      />
    )
    expect(screen.getByRole('button', { name: /older/ })).toHaveAttribute(
      'aria-expanded',
      'false'
    )
  })

  it('groups large counts deterministically rather than by runtime locale', () => {
    renderStrip({
      years: [{ year: 2025, count: 12345, href: '/venues/rebel?year=2025' }],
    })
    expect(
      screen.getByRole('link', { name: '2025 (12,345)' })
    ).toBeInTheDocument()
  })

  it('treats a non-numeric current year as no selection instead of looping', () => {
    renderStrip({ currentYear: NaN })
    expect(screen.getByRole('link', { name: 'All years' })).toHaveAttribute(
      'aria-current',
      'page'
    )
  })

  it('stays quiet on a cmd-click, which navigates a different tab', async () => {
    const user = userEvent.setup()
    const onNavigate = vi.fn()
    renderStrip({ onNavigate })
    await user.keyboard('{Meta>}')
    await user.click(screen.getByRole('link', { name: '2024 (98)' }))
    await user.keyboard('{/Meta}')
    expect(onNavigate).not.toHaveBeenCalled()
  })

  it('forwards custom className onto the nav', () => {
    renderStrip({ className: 'mb-4' })
    expect(screen.getByTestId('year-strip').className).toContain('mb-4')
  })

  describe('for years that each have their own page', () => {
    it('leads with plain text when there is no all-years view', () => {
      render(<YearStrip years={years} allYearsLabel="Years" ariaLabel="Years" />)
      expect(screen.getByText('Years')).toBeInTheDocument()
      expect(screen.queryByRole('link', { name: 'Years' })).not.toBeInTheDocument()
      expect(screen.getAllByRole('link')).toHaveLength(3)
    })

    it('keeps a year with nothing in it when asked to', () => {
      renderStrip({
        keepEmptyYears: true,
        years: [...years, { year: 2023, count: 0, href: '/festivals/x-2023' }],
      })
      const empty = screen.getByRole('link', { name: '2023' })
      expect(empty).toHaveTextContent(/^2023$/)
    })

    it('folds the tail only from sm up, and unfolds it', async () => {
      const user = userEvent.setup()
      renderStrip({ scrollAllOnPhone: true, collapseAfter: 1 })
      const tail = screen.getByRole('link', { name: '2024 (98)' }).closest('li')
      expect(tail).not.toHaveAttribute('hidden')
      expect(tail).toHaveClass('sm:hidden')
      await user.click(screen.getByRole('button', { name: /older/ }))
      expect(tail).not.toHaveClass('sm:hidden')
    })

    it('opens scrolled so the current year is centred', () => {
      const rect = vi
        .spyOn(Element.prototype, 'getBoundingClientRect')
        .mockImplementation(function (this: Element) {
          if (this.tagName === 'NAV') return new DOMRect(16, 0, 300, 16)
          const left = this.textContent?.startsWith('2024') ? 516 : 216
          return new DOMRect(left, 0, 40, 16)
        })
      try {
        const strip = (currentYear: number) => (
          <YearStrip
            years={years}
            allYearsLabel="Years"
            ariaLabel="Years"
            scrollAllOnPhone
            currentYear={currentYear}
          />
        )
        const { rerender } = render(strip(2024))
        expect(screen.getByTestId('year-strip').scrollLeft).toBe(370)
        // The boxes are fixed here, so the second year's offset adds on.
        rerender(strip(2025))
        expect(screen.getByTestId('year-strip').scrollLeft).toBe(440)
      } finally {
        rect.mockRestore()
      }
    })
  })
})
