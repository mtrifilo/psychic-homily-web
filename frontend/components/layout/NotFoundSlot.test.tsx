import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { NotFoundSlot } from './NotFoundSlot'

const segment = vi.fn<() => string | null>()
vi.mock('next/navigation', () => ({ useSelectedLayoutSegment: () => segment() }))

describe('NotFoundSlot', () => {
  it.each([
    ['the route of a URL that matches nothing', '/_not-found', 'missing'],
    ['a page reached from it by a link', 'shows', 'page'],
    ['the home page, whose segment is null', null, 'page'],
  ])('at %s', (_where, selected, shown) => {
    segment.mockReturnValue(selected)
    const { container } = render(<NotFoundSlot notFound="missing">page</NotFoundSlot>)
    expect(container).toHaveTextContent(new RegExp(`^${shown}$`))
    expect(screen.getByText(shown)).toBeVisible()
  })
})
