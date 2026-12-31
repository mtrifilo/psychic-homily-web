import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderHook } from '@testing-library/react'
import type { CollectionGraphNode } from '@/features/collections/types'

const useVenueShows = vi.fn()
const useShow = vi.fn()
const idle = { data: undefined, isLoading: false, isError: false }

vi.mock('@/features/venues/hooks/useVenues', () => ({
  useVenueShows: (options: unknown) => useVenueShows(options),
}))
vi.mock('@/features/shows/hooks/useShows', () => ({
  useShow: (slug: string) => useShow(slug),
}))
vi.mock('@/features/releases/hooks/useReleases', () => ({ useRelease: () => idle }))
vi.mock('@/features/labels/hooks/useLabels', () => ({
  useLabel: () => idle,
  useLabelCatalog: () => idle,
}))
vi.mock('@/features/festivals/hooks/useFestivals', () => ({
  useFestival: () => idle,
}))

import { useCollectionEntityPanelModel } from './useCollectionEntityPanelModel'

const nodes: CollectionGraphNode[] = []
const links: never[] = []

function primaryText(entityType: 'venue' | 'show') {
  const selected = {
    id: 1,
    entity_type: entityType,
    name: 'Sample',
    slug: 'sample',
    state: 'AZ',
  } as unknown as CollectionGraphNode
  const { result } = renderHook(() =>
    useCollectionEntityPanelModel({ selected, nodes, links })
  )
  const primary = result.current?.primary
  return primary?.kind === 'labeled' ? primary.text : null
}

const textActs = [{ name: 'Sample Comedian', kind: 'comedy', position: 1 }]

describe('useCollectionEntityPanelModel', () => {
  beforeEach(() => {
    useVenueShows.mockReturnValue(idle)
    useShow.mockReturnValue(idle)
  })

  it('names the next show of a venue by its title, and asks for no party nights', () => {
    useVenueShows.mockReturnValue({
      ...idle,
      data: {
        total: 1,
        shows: [
          {
            title: 'Variety Hour',
            event_date: '2027-01-02T03:00:00Z',
            state: 'AZ',
            artists: [],
            text_acts: textActs,
          },
        ],
      },
    })
    expect(primaryText('venue')).toMatch(/ · Variety Hour$/)
    expect(useVenueShows).toHaveBeenCalledWith(
      expect.objectContaining({ excludePartyNights: true })
    )
  })

  it('lists everyone on the bill of a show', () => {
    useShow.mockReturnValue({
      ...idle,
      data: { artists: [{ name: 'Sample Band One' }], text_acts: textActs },
    })
    expect(primaryText('show')).toBe('Sample Band One · Sample Comedian (comedy)')
  })
})
