/**
 * The `/graph` deep-link shapes: `/graph?artist=<slug>` and
 * `/graph?label=<slug>`.
 *
 * The param names live here and are imported by both halves, so the surfaces
 * that build the links and the Observatory that reads them cannot drift onto
 * different spellings. A slug rather than an id because a shared URL has to be
 * readable, and because it is the form every other entity link already uses.
 *
 * When a URL carries both params the artist wins and the Observatory drops
 * the label param: "Center here" moves from a label's graph to an artist's.
 *
 * KEEP THIS MODULE DEPENDENCY-FREE. It is imported by `features/scenes`, whose
 * chunk must not pull the Observatory (and the force-graph canvas behind it)
 * in through a link helper.
 */

const GRAPH_PATH = '/graph'

/** The query key naming the artist the Observatory opens rooted on. */
export const GRAPH_ROOT_PARAM = 'artist'

/** The query key naming the label whose own graph the Observatory opens on. */
export const GRAPH_LABEL_PARAM = 'label'

const BACKEND_SLUG_PATTERN = /^[a-z0-9]+(?:-[a-z0-9]+)*$/

/**
 * A backend slug: lowercase alphanumerics joined by single hyphens
 * (`utils.GenerateSlug`).
 *
 * ONE rule for both halves of the link. The reader needs it because the artist
 * endpoint interpolates the value straight into a request path, so a value
 * carrying `/` or `?` would aim that request somewhere else. The writer needs
 * the SAME rule or it can emit links the reader will silently refuse.
 */
export function isArtistSlug(value: string): boolean {
  return BACKEND_SLUG_PATTERN.test(value)
}

/**
 * The label param's slug rule: the same backend slug rule as the artist's.
 * The label endpoint interpolates the value into a request path too.
 */
export function isLabelSlug(value: string): boolean {
  return BACKEND_SLUG_PATTERN.test(value)
}

/** The node kind the Observatory can centre on. */
const ARTIST_ENTITY_TYPE = 'artist'

/**
 * Whether a payload node is a candidate for the root param, as an ALLOWLIST.
 *
 * ONE rule for every surface that roots its link, for the reason `isArtistSlug`
 * is one rule: a denylist would hand the next node kind a payload gains to an
 * artist endpoint that 404s it, and the link would stop working with nothing to
 * catch it. Payloads that draw artists only carry no discriminator, so an
 * absent one is an artist.
 */
export function isArtistNode(node: { entity_type?: string }): boolean {
  return node.entity_type === undefined || node.entity_type === ARTIST_ENTITY_TYPE
}

/**
 * The map's URL, rooted on `slug` when there is one to root on.
 *
 * Anything that is not a slug yields the plain path: entity slugs are nullable
 * in this schema, and a param the Observatory will refuse is worse than no
 * param, because the link still looks rooted. `encodeURIComponent` stays as a
 * second line of defence for a slug rule that later widens.
 */
export function graphRootHref(slug?: string | null): string {
  if (!slug || !isArtistSlug(slug)) return GRAPH_PATH
  return `${GRAPH_PATH}?${GRAPH_ROOT_PARAM}=${encodeURIComponent(slug)}`
}

/**
 * The URL of a label's own graph, or the plain path when `slug` is not a slug,
 * for the reason `graphRootHref` gives.
 */
export function graphLabelHref(slug?: string | null): string {
  if (!slug || !isLabelSlug(slug)) return GRAPH_PATH
  return `${GRAPH_PATH}?${GRAPH_LABEL_PARAM}=${encodeURIComponent(slug)}`
}
