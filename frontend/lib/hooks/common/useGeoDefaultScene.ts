'use client'

import type { GeoLocation } from '@/lib/geo-default'
import { useVisitorGeo } from './useVisitorGeo'

/**
 * Client-side geo suggestion for surfaces that key on the visitor's place
 * rather than on a city filter (the homepage graph's default scene, the
 * Observatory's nightly link).
 *
 * Non-blocking, exactly like `useGeoDefaultCity`: it returns `null` until geo
 * arrives, so the section renders its liveliest-scene default immediately and
 * swaps to the visitor's scene when the suggestion resolves (via the section's
 * existing scene-rotation path). A warm session cache is returned
 * synchronously, so the common case shows the geo scene on the first render
 * with no swap.
 *
 * CALLER CONTRACT: the returned value can differ between a server render and
 * the hydration render that follows it, because a warm sessionStorage cache is
 * visible only to the browser. A caller that is server-rendered must therefore
 * not let this value reach its markup until after hydration — the homepage
 * section is client-only lazy-mounted so the question never arises for it, but
 * the Observatory's nightly link IS server-rendered and gates on hydration for
 * exactly this reason.
 *
 * Deliberately NOT auth/favorites-gated (unlike `useGeoDefaultCity`): the graph
 * has no per-user "favorite scene", so geo is an overridable default for every
 * visitor. Precedence is the component's job — a "Surprise me" pick (or any
 * scene the visitor already selected) always wins over this suggestion.
 */
export function useGeoDefaultScene(): GeoLocation | null {
  return useVisitorGeo(true) ?? null
}
