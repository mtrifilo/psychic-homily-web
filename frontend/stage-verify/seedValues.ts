/**
 * Values a seeded scenario hands to the entries that need it. stage-seed ends
 * every scenario run with one line,
 *
 *   result scenario=venue-alert instance=a dry_run=false venue_id=168 venue_slug=... day=2026-12-12 listed=...
 *
 * and an entry may name any of its scenario's keys as `{seed.<key>}` in any
 * string of its steps (a path, a text, a pattern). The driver puts the values
 * in before it runs the entry, so an entry follows whichever instance and day
 * were seeded instead of naming one that a later seed moves.
 */

/** The keys each scenario's result line carries (backend/cmd/stage-seed). */
export const SEED_KEYS: Readonly<Record<string, readonly string[]>> = {
  'venue-alert': ['instance', 'venue_id', 'venue_slug', 'day', 'listed'],
  'saved-shows': ['instance', 'venue_id', 'venue_slug', 'saved', 'other_saves'],
  'party-nights': ['instance', 'venue_id', 'venue_slug', 'disco_slug', 'dj_night_slug', 'concert_slug', 'mixed_slug'],
}

const PLACEHOLDER = /\{seed\.([a-z_]+)\}/g

export interface SeedResult {
  scenario: string
  values: Record<string, string>
}

/**
 * Reads one stage-seed result line. A dry run's line is refused: its ids are
 * 0 and its rows do not exist.
 */
export function parseSeedResult(line: string): SeedResult {
  const trimmed = line.trim()
  if (!trimmed.startsWith('result ')) throw new Error('a seed result is the line stage-seed prints that starts with "result "')
  const values: Record<string, string> = {}
  for (const pair of trimmed.slice('result '.length).split(/\s+/)) {
    const eq = pair.indexOf('=')
    if (eq <= 0) throw new Error(`seed result field ${JSON.stringify(pair)} is not key=value`)
    values[pair.slice(0, eq)] = pair.slice(eq + 1)
  }
  const scenario = values.scenario
  if (!scenario || !SEED_KEYS[scenario]) throw new Error(`seed result names no known scenario (${Object.keys(SEED_KEYS).join(', ')})`)
  if (values.dry_run !== 'false') throw new Error('that seed result is from a dry run; seed with --confirm and pass the confirmed line')
  for (const key of SEED_KEYS[scenario]) {
    if (values[key] === undefined) throw new Error(`seed result for ${scenario} has no ${key}`)
    // The values go into paths and patterns: slugs, days, ids and letters only.
    if (!/^[a-z0-9,-]*$/.test(values[key])) throw new Error(`seed result value ${key}=${JSON.stringify(values[key])} has unexpected characters`)
  }
  return { scenario, values }
}

/** A copy of a JSON value with every string passed through fn. */
function mapStrings(value: unknown, fn: (s: string) => string): unknown {
  if (typeof value === 'string') return fn(value)
  if (Array.isArray(value)) return value.map(v => mapStrings(v, fn))
  if (value && typeof value === 'object') return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, mapStrings(v, fn)]))
  return value
}

/** Every `{seed.<key>}` named anywhere in a JSON value. */
export function placeholdersIn(value: unknown): string[] {
  const found = new Set<string>()
  mapStrings(value, s => {
    for (const m of s.matchAll(PLACEHOLDER)) found.add(m[1])
    return s
  })
  return [...found].sort()
}

/** Why the placeholders of an entry cannot be filled by its seed, or none. */
export function placeholderProblems(name: string, seed: string | null, value: unknown): string[] {
  const used = placeholdersIn(value)
  if (!used.length) return []
  if (!seed) return [`${name}: {seed.${used[0]}} needs a seed scenario; set seed`]
  const keys = SEED_KEYS[seed]
  if (!keys) return [`${name}: seed ${seed} is not a scenario the driver knows (${Object.keys(SEED_KEYS).join(', ')})`]
  return used.filter(k => !keys.includes(k)).map(k => `${name}: {seed.${k}} is not in the ${seed} result (${keys.join(', ')})`)
}

/** A copy of value with every `{seed.<key>}` replaced; a missing key throws. */
export function fillSeedValues<T>(value: T, values: Record<string, string>): T {
  return mapStrings(value, s =>
    s.replace(PLACEHOLDER, (_, key: string) => {
      if (values[key] === undefined) throw new Error(`no seed value for {seed.${key}}`)
      return values[key]
    })
  ) as T
}
