import type { Metadata } from 'next'
import { BarMarkStudy } from '../_components/BarMarkStudy'
import { BAR_MARK_CANDIDATES } from '../_lib/barMarkCandidates'

// Internal design-exploration surface: keep it out of search indexes.
export const metadata: Metadata = {
  title: 'Hero Lab: bar mark on phones',
  robots: { index: false, follow: false },
}

/**
 * The bar-mark study alone, without the rest of Hero Lab's animations: lighter
 * to open on a phone, and the page its costs are measured on. `?only=<id>`
 * shows one candidate; `?renderer=canvas2d` starts the rig candidates on
 * Canvas 2D. Admin-only through the admin layout's guard.
 */
export default async function BarMarkStudyPage({
  searchParams,
}: {
  searchParams: Promise<{ only?: string; renderer?: string }>
}) {
  const { only, renderer } = await searchParams
  const candidate = BAR_MARK_CANDIDATES.find(entry => entry.id === only)?.id
  return (
    <div className="min-h-screen w-full bg-background">
      <BarMarkStudy
        standalone
        only={candidate}
        initialRenderer={renderer === 'canvas2d' ? 'canvas2d' : 'webgl2'}
      />
    </div>
  )
}
