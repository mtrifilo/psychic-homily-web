import { describe, it, expect } from 'vitest'
import type { ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { Loader2 } from 'lucide-react'
import VenuePage from '@/app/venues/[slug]/page'
import { PageLoadingFallback } from './PageLoadingFallback'

describe('PageLoadingFallback', () => {
  it('renders the same markup as the venue page spinner', () => {
    const venueRoute = VenuePage({ params: Promise.resolve({ slug: 'any-venue' }) })
    const venueFallback = (venueRoute.props as { fallback: ReactElement }).fallback

    expect(renderToStaticMarkup(<PageLoadingFallback />)).toBe(
      renderToStaticMarkup(venueFallback)
    )
  })

  it('renders the entity pages’ centred spinner in a 60vh box', () => {
    expect(renderToStaticMarkup(<PageLoadingFallback />)).toBe(
      renderToStaticMarkup(
        <div className="flex min-h-[60vh] items-center justify-center">
          <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
        </div>
      )
    )
  })
})
