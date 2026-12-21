import type { SceneMap, SceneMapNode } from './sceneMap'

/**
 * The label hub this map draws under `slug`, or null when the slug names no
 * label on it (an artist, or nothing at all).
 *
 * ONE rule for "does `?label=` name something the whole map can zoom to": the
 * host reads it to decide whether to drop the param and the map card reads it
 * to decide what to zoom, so the two cannot disagree.
 */
export function findLabelHub(map: SceneMap, slug: string): SceneMapNode | null {
  return map.nodes.find(node => node.kind === 'label' && node.slug === slug) ?? null
}
