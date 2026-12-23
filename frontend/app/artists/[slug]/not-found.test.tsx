import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import ArtistNotFound from './not-found'
import { reloadPage } from '@/components/shared/pageReload'

vi.mock('next/link', () => import('@/test/mocks/nextLink'))
vi.mock('@/components/shared/pageReload', () => ({ reloadPage: vi.fn() }))

function documentLoadedAt(path: string): void {
  vi.spyOn(performance, 'getEntriesByType').mockReturnValue([
    { name: `http://localhost${path}` },
  ] as unknown as PerformanceEntryList)
}

describe('artist route not-found', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.mocked(reloadPage).mockClear()
  })

  it('reloads instead of showing not found after a client-side navigation', () => {
    documentLoadedAt('/artists')
    window.history.replaceState(null, '', '/artists/calexico')

    render(<ArtistNotFound />)

    expect(reloadPage).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('Page not found')).not.toBeInTheDocument()
  })

  it('shows the site not-found page on a page loaded at this path', () => {
    documentLoadedAt('/artists/calexico')
    window.history.replaceState(null, '', '/artists/calexico')

    render(<ArtistNotFound />)

    expect(reloadPage).not.toHaveBeenCalled()
    expect(screen.getByText('Page not found')).toBeInTheDocument()
  })
})
