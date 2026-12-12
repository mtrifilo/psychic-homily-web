import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { z } from 'zod'
import { globToRegExp } from './coverage'
import { fillSeedValues, placeholderProblems, placeholdersIn, SEED_KEYS, type SeedResult } from './seedValues'
import { formatIssues, hasPositiveCheck, RoleSchema, sequenceProblems, StepListSchema, type Role, type Step } from './steps'

/**
 * One feature of the product from a user's point of view, as a file the driver
 * runs. Entries live one per file in features/, named `<name>.json`, so two
 * people adding entries never edit the same file.
 *
 *  name        stable id, `<area>.<feature>` (lower case, dots between parts)
 *  title       what a person would call it
 *  roles       who sees the feature; the driver runs reach + checks as each
 *  seed        the seed scenario the feature needs on the target, or null;
 *              any string of the steps may name a value of its result line
 *              as {seed.<key>} (seedValues.ts)
 *  covers      repository paths (globs) whose change this entry checks; the
 *              `affected` and `post-merge` commands run it when one changes
 *  viewports   the widths the feature exists at, when not both (the bell is
 *              hidden on a phone)
 *  reach       how a user gets there, as steps (start with a goto)
 *  checks      what must be true once there (at least one positive expect)
 *  transitions navigation sequences to exercise for features with state
 *              (arrive, leave, Back, arrive again); each runs after reach in a
 *              fresh page, once, at its `viewport` if it names one
 *  refusedFor  groups of roles that must NOT get the feature, each with the
 *              steps that prove they are turned away (a visitor is sent to
 *              sign in, a user is told no; the proofs differ), optionally at
 *              a `viewport`
 *  notes       free text for the next person
 */

const NAME_PATTERN = /^[a-z0-9]+(?:-[a-z0-9]+)*(?:\.[a-z0-9]+(?:-[a-z0-9]+)*)+$/

// A transition that uses chrome shown at only one width (the desktop primary
// navigation, the phone tab bar) names that width.
const ViewportSchema = z.union([z.literal(1440), z.literal(390)])

// A covered path is a repository path under frontend/ or backend/, as git
// prints it, and the glob must compile.
const CoverSchema = z
  .string()
  .regex(/^(frontend|backend)\/[^\s]+$/, 'a glob over a repository path under frontend/ or backend/, such as frontend/features/venues/**')
  .superRefine((glob, ctx) => {
    try {
      globToRegExp(glob)
    } catch (err) {
      ctx.addIssue({ code: 'custom', message: (err as Error).message })
    }
  })

const TransitionSchema = z.strictObject({
  name: z.string().regex(/^[a-z0-9][a-z0-9-]{0,40}$/),
  viewport: ViewportSchema.optional(),
  steps: StepListSchema,
})

const EntryShape = z.strictObject({
  name: z.string().regex(NAME_PATTERN, 'use <area>.<feature>, lower case, for example notifications.venue-alert'),
  title: z.string().min(1).max(120),
  roles: z.array(RoleSchema).min(1),
  seed: z.string().regex(/^[a-z0-9]+(?:-[a-z0-9]+)*$/).nullable(),
  covers: z.array(CoverSchema).min(1),
  viewports: z.array(ViewportSchema).min(1).optional(),
  reach: StepListSchema,
  checks: StepListSchema,
  transitions: z.array(TransitionSchema).default([]),
  refusedFor: z
    .array(z.strictObject({ roles: z.array(RoleSchema).min(1), viewport: ViewportSchema.optional(), steps: StepListSchema }))
    .default([]),
  notes: z.string().max(2000).optional(),
})

export type Entry = z.infer<typeof EntryShape>

/** An entry that parses is valid: the cross-field rules are part of the schema. */
export const EntrySchema = EntryShape.superRefine((entry, ctx) => {
  for (const message of entryRules(entry)) ctx.addIssue({ code: 'custom', message })
})

export interface Sequence {
  phase: string
  roles: Role[]
  steps: Step[]
  /** Reach + checks run in every theme and width; the rest test navigation. */
  everyLayout: boolean
  /** The width a navigation sequence needs, when it names one. */
  viewport?: 1440 | 390
}

/** The sequences the driver runs for one entry. */
export function entrySequences(entry: Entry): Sequence[] {
  const out: Sequence[] = [{ phase: 'checks', roles: entry.roles, steps: [...entry.reach, ...entry.checks], everyLayout: true }]
  for (const t of entry.transitions) {
    out.push({
      phase: `transition-${t.name}`,
      roles: entry.roles,
      steps: [...entry.reach, ...t.steps],
      everyLayout: false,
      viewport: t.viewport,
    })
  }
  for (const group of entry.refusedFor) {
    out.push({ phase: 'refused', roles: group.roles, steps: group.steps, everyLayout: false, viewport: group.viewport })
  }
  return out
}

/**
 * Whether the page the steps end on is proven by a positive check: one comes
 * after the last step that may change the page.
 */
function endsProven(steps: readonly Step[]): boolean {
  const lastChange = steps.findLastIndex(s => ['goto', 'back', 'forward', 'click', 'press', 'type'].includes(s.action))
  return hasPositiveCheck(steps.slice(lastChange + 1))
}

/** Every field of an entry that holds steps: where {seed.<key>} may appear. */
function stepGroups(entry: Entry): unknown[] {
  return [entry.reach, entry.checks, entry.transitions, entry.refusedFor]
}

/** The rules no single field can express. */
function entryRules(entry: Entry): string[] {
  const where = entry.name
  const problems: string[] = []
  if (new Set(entry.roles).size !== entry.roles.length) problems.push(`${where}: roles repeat`)
  if (entry.viewports && new Set(entry.viewports).size !== entry.viewports.length) problems.push(`${where}: viewports repeat`)
  if (new Set(entry.covers).size !== entry.covers.length) problems.push(`${where}: covers repeats a glob`)
  // post-merge passes seed to stage-seed with --confirm, so only a scenario
  // the driver knows may appear here (stage-seed's clean is a command too).
  if (entry.seed !== null && !Object.hasOwn(SEED_KEYS, entry.seed)) problems.push(`${where}: seed ${entry.seed} is not a scenario the driver knows (${Object.keys(SEED_KEYS).join(', ')})`)
  problems.push(...placeholderProblems(where, entry.seed, stepGroups(entry)))
  const named = [...entry.transitions.map(t => t.viewport), ...entry.refusedFor.map(g => g.viewport)]
  for (const width of named) {
    if (width !== undefined && entry.viewports && !entry.viewports.includes(width)) problems.push(`${where}: a transition or refusal runs at ${width}, which viewports leaves out`)
  }
  if (entry.reach[0].action !== 'goto') problems.push(`${where}: reach must start with a goto`)
  if (!endsProven([...entry.reach, ...entry.checks])) {
    problems.push(`${where}: checks must end with a positive check after the last navigation or click`)
  }
  const transitionNames = entry.transitions.map(t => t.name)
  if (new Set(transitionNames).size !== transitionNames.length) problems.push(`${where}: transition names repeat`)
  for (const t of entry.transitions) {
    if (!endsProven(t.steps)) problems.push(`${where}: transition ${t.name} must end with a positive check after its last navigation or click`)
  }
  const refused = entry.refusedFor.flatMap(g => g.roles)
  const overlap = refused.filter(r => entry.roles.includes(r))
  if (overlap.length) problems.push(`${where}: ${overlap.join(', ')} is both allowed and refused`)
  if (new Set(refused).size !== refused.length) problems.push(`${where}: a role is in more than one refusedFor group`)
  entry.refusedFor.forEach((group, i) => {
    if (group.steps[0].action !== 'goto') problems.push(`${where}: refusedFor group ${i + 1} must start with a goto`)
    if (!endsProven(group.steps)) problems.push(`${where}: refusedFor group ${i + 1} must end with a positive check after its last navigation or click`)
  })
  for (const { phase, steps } of entrySequences(entry)) problems.push(...sequenceProblems(steps, `${where} ${phase}`))
  return problems
}

interface LoadedEntries {
  entries: Entry[]
  problems: string[]
}

const FEATURES_DIR = join(__dirname, 'features')

/** Reads, parses and checks every entry in dir. */
export function loadEntries(dir: string = FEATURES_DIR): LoadedEntries {
  const entries: Entry[] = []
  const problems: string[] = []
  const files = readdirSync(dir).filter(f => f.endsWith('.json')).sort()
  for (const file of files) {
    let raw: unknown
    try {
      raw = JSON.parse(readFileSync(join(dir, file), 'utf8'))
    } catch (err) {
      problems.push(`${file}: not valid JSON (${(err as Error).message})`)
      continue
    }
    const parsed = EntrySchema.safeParse(raw)
    if (!parsed.success) {
      problems.push(...formatIssues(parsed.error, file))
      continue
    }
    if (file !== `${parsed.data.name}.json`) {
      problems.push(`${file}: the file must be named ${parsed.data.name}.json`)
      continue
    }
    entries.push(parsed.data)
  }
  // Names are unique because each file is named after its entry.
  return { entries, problems }
}

/**
 * The entry with a seed run's values in place of its {seed.<key>}
 * placeholders, checked again as a whole entry.
 */
export function withSeedValues(entry: Entry, seed: SeedResult): Entry {
  if (seed.scenario !== entry.seed) throw new Error(`${entry.name} needs seed ${entry.seed ?? 'none'}; the result line is for ${seed.scenario}`)
  const parsed = EntrySchema.safeParse(fillSeedValues(entry, seed.values))
  if (!parsed.success) throw new Error(formatIssues(parsed.error, entry.name).join('\n'))
  return parsed.data
}

/** Whether the entry names seed values that must be filled before it runs. */
export function needsSeedValues(entry: Entry): boolean {
  return placeholdersIn(stepGroups(entry)).length > 0
}

/** The roles an entry runs as: its own roles and those it must refuse. */
export function entryRoles(entry: Entry): Role[] {
  return [...entry.roles, ...entry.refusedFor.flatMap(g => g.roles)]
}
