/**
 * The signed-in home's section registry and the pure layout algebra over it.
 *
 * ISOMORPHIC ON PURPOSE: no `'use client'` here, and nothing in this file may
 * import a client module. `SignedInHome` is a server component, and a runtime
 * value imported from a `'use client'` module arrives in a server module as a
 * client REFERENCE (a function) rather than the value. Component identity
 * therefore stays out of this file; only ids, copy, the default order and pure
 * functions live here.
 *
 * The id set and the document shape are DERIVED from the generated API
 * contract, not restated: the backend owns the whitelist, and a hand-written
 * union would let a sixth id ship on the backend and be silently dropped here
 * (see resolveHomeLayout) instead of failing the build. The only ids removed
 * from it are the ones named retired below. The order, the copy and the
 * default visibility are this module's own; they are not in the contract.
 */

import type { components } from '@/types/api'

/** The only document version this reader understands. */
const HOME_LAYOUT_VERSION = 1

/** The Settings card that mirrors the home popover, and the route to it.
 *  Declared here rather than beside the card so the popover can link to it
 *  without features/home depending on features/auth. */
export const HOME_LAYOUT_SETTINGS_ANCHOR = 'home-layout'
export const HOME_LAYOUT_SETTINGS_HREF = `/profile?tab=settings#${HOME_LAYOUT_SETTINGS_ANCHOR}`

/** Every id the backend accepts in a stored document. */
type StoredHomeSectionId = components['schemas']['HomeLayoutSection']['id']

/**
 * Ids the backend still accepts but the page no longer renders. A stored
 * document may still name one; the reader drops it, and the next save writes
 * the document without it. `community_stats`: the stats band's two counts
 * live in the dateline above the sections.
 */
type RetiredHomeSectionId = 'community_stats'

/** `Exclude` that refuses to compile when a retired id is not a stored id,
 *  so a backend rename cannot leave a stale name here unnoticed. */
type WithoutRetired<Stored, Retired extends Stored> = Exclude<Stored, Retired>

/** A section the page renders: one registry entry, one component. */
export type HomeSectionId = WithoutRetired<StoredHomeSectionId, RetiredHomeSectionId>

export interface HomeSectionDefinition {
  id: HomeSectionId
  /** Row label in the customize list. Static: the list must name the same
   *  section on every render, and the graph section's own heading names a city
   *  that rotates under "Surprise me". */
  title: string
  description: string
  defaultVisible: boolean
  /** The section renders nothing in a normal, non-error state (it has nothing
   *  to show), so being visible in the layout does not mean it is on screen.
   *  A section that hides only on a failed read is not flagged. */
  mayRenderNothing?: true
}

/**
 * Default order and default visibility, as shipped.
 *
 * Array position IS the default slot: a section a stored document omits (a
 * section shipped after that document was written) is restored at its index
 * here, not appended at the end.
 */
export const HOME_SECTIONS: readonly HomeSectionDefinition[] = [
  {
    id: 'saved_shows',
    title: 'Your upcoming shows',
    description: 'Shows you saved, soonest first.',
    defaultVisible: true,
  },
  {
    id: 'library_updates',
    title: 'From your library',
    description: 'What changed for the artists and venues you follow.',
    defaultVisible: true,
    mayRenderNothing: true,
  },
  {
    id: 'nearby_shows',
    title: 'Shows near you this week',
    description: 'Upcoming shows near you that you have not saved yet.',
    defaultVisible: true,
  },
  {
    id: 'nearby_venues',
    title: 'Venues near you',
    description: 'A map of the rooms in your city. Tap a dot to see what is on.',
    defaultVisible: true,
    // Self-hides when the viewer's area has no rooms.
    mayRenderNothing: true,
  },
  {
    id: 'radio_shows',
    title: 'Latest radio shows',
    description: 'Live freeform stations and what they are playing.',
    defaultVisible: true,
  },
  {
    id: 'city_graph',
    title: 'Scene graph',
    // True only while SignedInHome mounts HomeSceneGraph with
    // narrowForm="linkRow"; change the two together.
    description:
      'The scene, mapped. A link on phones, the graph on larger screens.',
    defaultVisible: true,
    // Self-hides when the viewer's area has no scenes.
    mayRenderNothing: true,
  },
]

// Keyed by every stored id, so a retired id misses the lookup.
const SECTIONS_BY_ID: ReadonlyMap<StoredHomeSectionId, HomeSectionDefinition> =
  new Map(HOME_SECTIONS.map(section => [section.id, section]))

export type HomeLayoutSectionEntry = components['schemas']['HomeLayoutSection']

/** The stored document, exactly as `user_preferences.home_layout` holds it. */
export type HomeLayoutDocument = components['schemas']['HomeLayout']

/** A registry entry with this viewer's visibility applied, in render order. */
export interface ResolvedHomeSection extends HomeSectionDefinition {
  visible: boolean
}

/**
 * Whether an unknown value is a document this reader understands. The version
 * check lives here rather than at each boundary so a v2 document is refused in
 * one place instead of half-accepted at the edge and discarded later.
 */
export function isHomeLayoutDocument(
  value: unknown
): value is HomeLayoutDocument {
  if (!value || typeof value !== 'object') return false
  const document = value as HomeLayoutDocument
  return (
    document.version === HOME_LAYOUT_VERSION &&
    (document.sections === null || Array.isArray(document.sections))
  )
}

function defaultSections(): ResolvedHomeSection[] {
  return HOME_SECTIONS.map(section => ({
    ...section,
    visible: section.defaultVisible,
  }))
}

/**
 * Merge a stored document with the registry into the order the page renders.
 *
 * Three rules, each of which a viewer would notice if it were dropped:
 *   - Ids the registry no longer knows are DROPPED. A retired section must not
 *     hold a slot nobody can fill.
 *   - Known ids the document omits are restored AT THEIR DEFAULT INDEX, so a
 *     section shipped after the viewer last saved lands where everyone else
 *     sees it instead of at the bottom.
 *   - A document whose version this reader does not understand is ignored
 *     entirely. Guessing at unknown semantics is worse than the default.
 *
 * Duplicate ids keep their first occurrence: array order is placement, and a
 * second entry for the same section has no placement to give.
 */
export function resolveHomeLayout(
  document: HomeLayoutDocument | null | undefined
): ResolvedHomeSection[] {
  if (!isHomeLayoutDocument(document)) return defaultSections()
  const stored = document.sections
  if (!stored || stored.length === 0) return defaultSections()

  const seen = new Set<HomeSectionId>()
  const resolved: ResolvedHomeSection[] = []
  for (const entry of stored) {
    if (!entry) continue
    const definition = SECTIONS_BY_ID.get(entry.id)
    // An id the registry no longer knows is dropped here, by the lookup.
    if (!definition || seen.has(definition.id)) continue
    seen.add(definition.id)
    resolved.push({ ...definition, visible: entry.visible !== false })
  }

  if (resolved.length === 0) return defaultSections()

  // Restore omitted sections at their registry index. Walking the registry in
  // order keeps two newcomers in their own relative order too.
  HOME_SECTIONS.forEach((definition, index) => {
    if (seen.has(definition.id)) return
    resolved.splice(Math.min(index, resolved.length), 0, {
      ...definition,
      visible: definition.defaultVisible,
    })
  })

  return resolved
}

/** The document to PUT for a resolved list. Always stamped with the version
 *  this module writes, never the one it read. */
export function toHomeLayoutDocument(
  sections: readonly ResolvedHomeSection[]
): HomeLayoutDocument {
  return {
    version: HOME_LAYOUT_VERSION,
    sections: sections.map(({ id, visible }) => ({ id, visible })),
  }
}

/**
 * Swap one section with its neighbour, or `null` when the row is already at
 * that end. Callers distinguish the two: only a real move is worth animating,
 * announcing and persisting.
 */
export function moveHomeSection(
  sections: readonly ResolvedHomeSection[],
  id: HomeSectionId,
  direction: 'up' | 'down'
): ResolvedHomeSection[] | null {
  const from = sections.findIndex(section => section.id === id)
  if (from === -1) return null
  const to = direction === 'up' ? from - 1 : from + 1
  if (to < 0 || to >= sections.length) return null
  const next = [...sections]
  ;[next[from], next[to]] = [next[to], next[from]]
  return next
}

/** Toggle visibility in place. Position never changes: a hidden section keeps
 *  its slot so re-showing puts it back where the viewer left it. */
export function setHomeSectionVisibility(
  sections: readonly ResolvedHomeSection[],
  id: HomeSectionId,
  visible: boolean
): ResolvedHomeSection[] {
  return sections.map(section =>
    section.id === id ? { ...section, visible } : section
  )
}

/**
 * Where the "All upcoming shows in {city} →" link renders for a given layout.
 *
 * The link lives on the nearby section's header. Hiding that section would
 * take the only path from the home page to the full show list with it, so it
 * falls back to the saved-shows footer and then to the page-end row (the one
 * carrying "Customize home →"), which is always present for a signed-in
 * viewer.
 */
export type HomeCityLinkSlot = 'nearby' | 'saved' | 'pageEnd'

export function resolveCityLinkSlot(
  sections: readonly ResolvedHomeSection[]
): HomeCityLinkSlot {
  const isVisible = (id: HomeSectionId) =>
    sections.some(section => section.id === id && section.visible)
  if (isVisible('nearby_shows')) return 'nearby'
  if (isVisible('saved_shows')) return 'saved'
  return 'pageEnd'
}

/**
 * Where the Discover links row renders. It takes the city link's slot, with
 * one stop further: when no section renders at all, it sits under the
 * empty-state line rather than in the page-end row.
 */
export type HomeDiscoverLinksSlot = HomeCityLinkSlot | 'empty'

/** Every link row that relocates when the section carrying it is hidden,
 *  resolved together so the rows cannot answer from different layouts. */
export interface HomeLinkSlots {
  cityLink: HomeCityLinkSlot
  discoverLinks: HomeDiscoverLinksSlot
}

/**
 * `layout` is the viewer's sections with their visibility. `onScreen` names
 * the sections still painted, including any mid-transition, and `lastStaged`
 * is the section whose show or hide was staged most recently and is still in
 * flight (null when none is).
 *
 * The empty state renders only once nothing is on screen, so between the hide
 * that empties the layout and the end of its collapse, the layout says every
 * section is hidden while some are still painted. For that window the Discover
 * row stays exactly where it was just before that hide: the slot the layout
 * gives when `lastStaged`, the only section visible before it, is counted as
 * visible. It neither stops in the page-end row on its way to the empty-state line
 * nor moves between sections that are collapsing together.
 */
export function resolveHomeLinkSlots(
  layout: readonly ResolvedHomeSection[],
  onScreen: readonly HomeSectionId[],
  lastStaged: HomeSectionId | null
): HomeLinkSlots {
  const cityLink = resolveCityLinkSlot(layout)
  if (onScreen.length === 0) return { cityLink, discoverLinks: 'empty' }
  const isEmptying = !layout.some(section => section.visible)
  if (!isEmptying || !lastStaged) return { cityLink, discoverLinks: cityLink }
  return {
    cityLink,
    discoverLinks: resolveCityLinkSlot(
      setHomeSectionVisibility(layout, lastStaged, true)
    ),
  }
}

/**
 * The section the passkey offer renders under: saved shows while it is
 * visible, otherwise the first visible section that always paints, so the
 * offer never sits above the viewer's own shows and never above every
 * section. `null` when no visible section always paints (none is visible, or
 * only sections that may render nothing); the caller then places the offer
 * after them.
 *
 * `sections` is what is on screen, in order, with the visibility the caller
 * wants the offer to follow.
 */
export function resolvePasskeyOfferSlot(
  sections: readonly ResolvedHomeSection[]
): HomeSectionId | null {
  // A section that may render nothing is skipped as the fallback: anchored
  // under an empty slot, the offer would sit above every painted section.
  const anchor =
    sections.find(section => section.id === 'saved_shows' && section.visible) ??
    sections.find(section => section.visible && !section.mayRenderNothing)
  return anchor?.id ?? null
}
