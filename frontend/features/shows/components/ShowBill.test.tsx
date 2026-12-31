import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { ShowBill } from './ShowBill'

const BILL = [
  { id: 1, slug: 'lead', name: 'Lead Act' },
  { id: 2, slug: 'opener', name: 'Opening Act' },
]

describe('ShowBill link treatment', () => {
  it('keeps its own hover styling when no treatment is asked for', () => {
    render(<ShowBill artists={BILL} isCancelled={false} isSoldOut={false} />)
    expect(screen.getByRole('link', { name: 'Lead Act' }).className).toBe(
      'hover:text-link hover:underline'
    )
    expect(screen.getByRole('link', { name: 'Opening Act' }).className).toBe(
      'hover:text-foreground hover:underline'
    )
  })

  it('applies the restrained entity-link treatment to every name on opt-in', () => {
    render(
      <ShowBill
        artists={BILL}
        isCancelled={false}
        isSoldOut={false}
        linkTreatment="restrained"
      />
    )
    for (const name of ['Lead Act', 'Opening Act']) {
      expect(screen.getByRole('link', { name }).className).toBe(
        ENTITY_LINK_CLASS.restrained
      )
    }
  })
})

// A caller reorders `afterBill` with flex `order` and `basis` (the artist
// table's stacked phone row), which holds only while it is a direct item of
// the bill's wrapping flex row.
describe('ShowBill afterBill slot', () => {
  it('is a direct item of the wrapping flex row, before the badges', () => {
    render(
      <ShowBill
        artists={BILL}
        isCancelled
        isSoldOut={false}
        afterBill={<span data-testid="after">· The Room</span>}
      />
    )
    const after = screen.getByTestId('after')
    const row = after.parentElement!
    expect(row).toHaveClass('flex', 'flex-wrap')
    const items = [...row.children]
    expect(items.indexOf(after)).toBeLessThan(
      items.indexOf(screen.getByText('CANCELLED'))
    )
  })
})

describe('ShowBill without an artist, and with text-only names', () => {
  const flags = { isCancelled: false, isSoldOut: false }

  it('leads with the title and its kind, neither of them a link', () => {
    const { container } = render(
      <ShowBill
        title="Gimme Gimme Disco"
        night_kind="dance party"
        artists={[]}
        {...flags}
      />
    )
    expect(container).toHaveTextContent('Gimme Gimme Disco (dance party)')
    expect(screen.queryByRole('link')).toBeNull()
  })

  it('puts text-only names under the title', () => {
    const { container } = render(
      <ShowBill
        title="Emo Night"
        artists={[]}
        text_acts={[{ name: 'DJ Bemo Rouge', kind: null, position: 0 }]}
        {...flags}
      />
    )
    expect(container.textContent).toMatch(/^Emo Night\s*w\/ DJ Bemo Rouge$/)
    expect(screen.queryByRole('link')).toBeNull()
  })

  it('links only the artists of a mixed bill, and leaves its title off', () => {
    const { container } = render(
      <ShowBill
        title="A Titled Concert"
        artists={BILL}
        text_acts={[{ name: 'Sample Comedian', kind: 'comedy', position: 9 }]}
        {...flags}
      />
    )
    expect(container).toHaveTextContent('w/ Opening Act, Sample Comedian (comedy)')
    expect(container).not.toHaveTextContent('A Titled Concert')
    expect(screen.getAllByRole('link').map(link => link.textContent)).toEqual([
      'Lead Act',
      'Opening Act',
    ])
  })

  it('renders a bill of artists only the same with and without the new fields', () => {
    const plain = render(<ShowBill artists={BILL} {...flags} />)
    const html = plain.container.innerHTML
    plain.unmount()
    const full = render(
      <ShowBill
        title="A Titled Concert"
        night_kind="dance party"
        text_acts={[]}
        artists={BILL}
        {...flags}
      />
    )
    expect(full.container.innerHTML).toBe(html)
  })

  it('keeps the dash for a show nothing names', () => {
    const { container } = render(<ShowBill title="" artists={[]} {...flags} />)
    expect(container).toHaveTextContent('–')
  })
})
