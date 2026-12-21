import { describe, expect, it } from 'vitest'

import type { SceneMap, SceneMapNode } from './sceneMap'
import { findLabelHub } from './sceneMapLabelHub'

function node(overrides: Partial<SceneMapNode> & Pick<SceneMapNode, 'id' | 'slug'>): SceneMapNode {
  return {
    kind: 'artist',
    name: overrides.slug,
    x: 0,
    y: 0,
    community: 1,
    degree: 1,
    rank: 0,
    hasUpcomingShow: false,
    hasPlayableAudio: false,
    homeCaption: null,
    appear: 0,
    ...overrides,
  }
}

const map = {
  nodes: [
    node({ id: 1, slug: 'pavement' }),
    node({ id: 900001, slug: 'matador-records', kind: 'label' }),
  ],
} as SceneMap

describe('findLabelHub', () => {
  it('finds the label hub the slug names', () => {
    expect(findLabelHub(map, 'matador-records')?.id).toBe(900001)
  })

  it('finds nothing for an artist slug', () => {
    expect(findLabelHub(map, 'pavement')).toBeNull()
  })

  it('finds nothing for a slug the map does not draw', () => {
    expect(findLabelHub(map, 'siltbreeze')).toBeNull()
  })
})
