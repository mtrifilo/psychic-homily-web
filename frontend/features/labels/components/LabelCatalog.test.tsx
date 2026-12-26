import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import { renderWithProviders } from '@/test/utils'
import type { LabelCatalogPage, LabelCatalogRelease } from '../types'

vi.mock('next/link', () => ({
  default: ({ href, children, ...rest }: { href: string; children: React.ReactNode }) => (
    <a href={href} {...rest}>
      {children}
    </a>
  ),
}))

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import { LabelCatalog } from './LabelCatalog'

function release(id: number, overrides: Partial<LabelCatalogRelease> = {}): LabelCatalogRelease {
  return {
    id,
    slug: `release-${id}`,
    title: `Release ${id}`,
    release_type: 'lp',
    release_year: null,
    release_date: null,
    cover_art_url: null,
    catalog_number: null,
    artists: [{ id: 100 + id, slug: `artist-${id}`, name: `Artist ${id}` }],
    ...overrides,
  }
}

function serve(body: LabelCatalogPage) {
  mockApiRequest.mockResolvedValue(body)
}

function rowOf(title: string): HTMLElement {
  return screen.getByRole('link', { name: title }).closest('tr') as HTMLElement
}

describe('LabelCatalog', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
  })

  it('asks for the newest ten under its own read', async () => {
    serve({ releases: [release(1)], count: 1, total: 1 })
    renderWithProviders(<LabelCatalog labelIdOrSlug="dais" labelId={9} />)
    await screen.findByText('Release 1')
    expect(String(mockApiRequest.mock.calls[0][0])).toMatch(/\/labels\/dais\/releases\?limit=10$/)
  })

  it('prints the year of the release date, else the stored year', async () => {
    serve({
      releases: [
        release(1, { release_date: '2024-03-01', release_year: 2023 }),
        release(2, { release_year: 2019 }),
        release(3),
      ],
      count: 3,
      total: 3,
    })
    renderWithProviders(<LabelCatalog labelIdOrSlug="dais" labelId={9} />)
    await screen.findByText('Release 1')

    expect(within(rowOf('Release 1')).getByText('2024')).toBeInTheDocument()
    expect(within(rowOf('Release 1')).queryByText('2023')).toBeNull()
    expect(within(rowOf('Release 2')).getByText('2019')).toBeInTheDocument()
    expect(rowOf('Release 3').textContent).not.toMatch(/\d{4}/)
  })

  it('names each release artist and adds the catalog number column only when a row has one', async () => {
    serve({ releases: [release(1), release(2)], count: 2, total: 2 })
    const { unmount } = renderWithProviders(<LabelCatalog labelIdOrSlug="dais" labelId={9} />)
    await screen.findByText('Release 1')
    expect(within(rowOf('Release 1')).getByRole('link', { name: 'Artist 1' })).toHaveAttribute(
      'href',
      '/artists/artist-1'
    )
    expect(screen.queryByRole('columnheader', { name: 'Cat. No.' })).toBeNull()
    unmount()

    mockApiRequest.mockReset()
    serve({
      releases: [release(1, { catalog_number: 'EX 041' }), release(2)],
      count: 2,
      total: 2,
    })
    renderWithProviders(<LabelCatalog labelIdOrSlug="dais" labelId={9} />)
    await screen.findByText('EX 041')
    expect(screen.getByRole('columnheader', { name: 'Cat. No.' })).toBeInTheDocument()
  })

  it('links the rest of a long catalog to the releases list for this label', async () => {
    serve({ releases: Array.from({ length: 10 }, (_, i) => release(i + 1)), count: 10, total: 921 })
    renderWithProviders(<LabelCatalog labelIdOrSlug="dais" labelId={9} />)
    expect(await screen.findByRole('link', { name: 'Show all 921 releases →' })).toHaveAttribute(
      'href',
      '/releases?label_id=9'
    )
  })

  it('renders nothing for an empty catalog', async () => {
    serve({ releases: [], count: 0, total: 0 })
    const { container } = renderWithProviders(<LabelCatalog labelIdOrSlug="dais" labelId={9} />)
    await waitFor(() => expect(mockApiRequest).toHaveBeenCalled())
    await waitFor(() => expect(container.querySelector('.animate-spin')).toBeNull())
    expect(container.querySelector('section')).toBeNull()
  })

  it('renders nothing when its read fails', async () => {
    mockApiRequest.mockRejectedValue(new Error('500'))
    const { container } = renderWithProviders(<LabelCatalog labelIdOrSlug="dais" labelId={9} />)

    await waitFor(() => expect(container.querySelector('.animate-spin')).toBeNull())
    expect(container).toBeEmptyDOMElement()
  })
})
