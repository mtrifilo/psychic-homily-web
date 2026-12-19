/**
 * Switches for features that are built but hidden until there is demand for
 * them. Each is OFF unless its variable is set to a true value, so a deploy
 * that never heard of a switch hides its feature.
 *
 *   NEXT_PUBLIC_DISCUSSIONS_ENABLED  the Discussion thread on entity pages
 *   NEXT_PUBLIC_FIELD_NOTES_ENABLED  field notes on shows, the Atlas venue
 *                                    panel and public profiles
 *
 * The backend reads DISCUSSIONS_ENABLED and FIELD_NOTES_ENABLED (config
 * `Features`) and answers 404 on the feature's public routes when off; set
 * both sides together, or the page and the API disagree.
 *
 * Where the value comes from: Next inlines a literal `process.env.NEXT_PUBLIC_*`
 * read into the server AND the client bundles at BUILD time, but only for a
 * variable that is set at build. Set, both renders agree and a change takes a
 * rebuild (a redeploy), not a restart. Unset at build, the client reads
 * undefined (off) while the server reads its runtime environment, so a
 * variable must never be set at runtime alone: hydration would disagree. On
 * Vercel build and runtime share one environment per deployment. Each read
 * below must stay a literal member access; Next does not inline a computed one.
 * Reading inside a function rather than at module load lets tests flip a
 * switch with `vi.stubEnv`; in a build the body is the inlined constant.
 *
 * Isomorphic on purpose: no directive and no client-only import, so a server
 * module may import these as values.
 */

/** The values Go's strconv.ParseBool reads as true, so both sides agree. */
const TRUE_VALUES = new Set(['1', 't', 'T', 'true', 'TRUE', 'True'])

function isOn(value: string | undefined): boolean {
  return value !== undefined && TRUE_VALUES.has(value)
}

/** The Discussion thread (comments) on entity pages. */
export function discussionsEnabled(): boolean {
  return isOn(process.env.NEXT_PUBLIC_DISCUSSIONS_ENABLED)
}

/** Field notes: show reviews, the Atlas venue teaser, the profile list. */
export function fieldNotesEnabled(): boolean {
  return isOn(process.env.NEXT_PUBLIC_FIELD_NOTES_ENABLED)
}

/**
 * Either kind of comment can be written. Gates what both kinds share: the
 * default reply permission, reply and mention notifications, and the tier copy
 * that names commenting.
 */
export function anyCommentsEnabled(): boolean {
  return discussionsEnabled() || fieldNotesEnabled()
}
