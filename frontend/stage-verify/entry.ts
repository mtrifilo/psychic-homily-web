import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { z } from 'zod'
import { formatIssues, hasPositiveCheck, RoleSchema, sequenceProblems, StepListSchema, type Role, type Step } from './steps'

/**
 * One feature of the product from a user's point of view, as a file the driver
 * runs. Entries live one per file in features/, named `<name>.json`, so two
 * people adding entries never edit the same file.
 *
 *  name        stable id, `<area>.<feature>` (lower case, dots between parts)
 *  title       what a person would call it
 *  roles       who sees the feature; the driver runs reach + checks as each
 *  seed        the seed scenario the feature needs on the target, or null
 *  reach       how a user gets there, as steps (start with a goto)
 *  checks      what must be true once there (at least one positive expect)
 *  transitions navigation sequences to exercise for features with state
 *              (arrive, leave, Back, arrive again); each runs after reach in a
 *              fresh page
 *  refusedFor  groups of roles that must NOT get the feature, each with the
 *              steps that prove they are turned away (a visitor is sent to
 *              sign in, a user is told no; the proofs differ)
 *  notes       free text for the next person
 */

const NAME_PATTERN = /^[a-z0-9]+(?:-[a-z0-9]+)*(?:\.[a-z0-9]+(?:-[a-z0-9]+)*)+$/

const TransitionSchema = z.strictObject({
  name: z.string().regex(/^[a-z0-9][a-z0-9-]{0,40}$/),
  steps: StepListSchema,
})

export const EntrySchema = z.strictObject({
  name: z.string().regex(NAME_PATTERN, 'use <area>.<feature>, lower case, for example notifications.venue-alert'),
  title: z.string().min(1).max(120),
  roles: z.array(RoleSchema).min(1),
  seed: z.string().regex(/^[a-z0-9]+(?:-[a-z0-9]+)*$/).nullable(),
  reach: StepListSchema,
  checks: StepListSchema,
  transitions: z.array(TransitionSchema).default([]),
  refusedFor: z.array(z.strictObject({ roles: z.array(RoleSchema).min(1), steps: StepListSchema })).default([]),
  notes: z.string().max(2000).optional(),
})

export type Entry = z.infer<typeof EntrySchema>

export interface Sequence {
  phase: string
  roles: Role[]
  steps: Step[]
  /** Reach + checks run in every theme and width; the rest test navigation. */
  everyLayout: boolean
}

/** The sequences the driver runs for one entry. */
export function entrySequences(entry: Entry): Sequence[] {
  const out: Sequence[] = [{ phase: 'checks', roles: entry.roles, steps: [...entry.reach, ...entry.checks], everyLayout: true }]
  for (const t of entry.transitions) {
    out.push({ phase: `transition-${t.name}`, roles: entry.roles, steps: [...entry.reach, ...t.steps], everyLayout: false })
  }
  for (const group of entry.refusedFor) out.push({ phase: 'refused', roles: group.roles, steps: group.steps, everyLayout: false })
  return out
}

/** Rules beyond the schema. An empty list means the entry is valid. */
export function entryProblems(entry: Entry, fileName?: string): string[] {
  const where = entry.name
  const problems: string[] = []
  if (fileName !== undefined && fileName !== `${entry.name}.json`) {
    problems.push(`${where}: the file must be named ${entry.name}.json, not ${fileName}`)
  }
  if (new Set(entry.roles).size !== entry.roles.length) problems.push(`${where}: roles repeat`)
  if (entry.reach[0].action !== 'goto') problems.push(`${where}: reach must start with a goto`)
  if (!hasPositiveCheck(entry.checks)) problems.push(`${where}: checks need at least one positive expect`)
  const transitionNames = entry.transitions.map(t => t.name)
  if (new Set(transitionNames).size !== transitionNames.length) problems.push(`${where}: transition names repeat`)
  for (const t of entry.transitions) {
    if (!t.steps.some(s => s.action === 'expect')) problems.push(`${where}: transition ${t.name} checks nothing`)
  }
  const refused = entry.refusedFor.flatMap(g => g.roles)
  const overlap = refused.filter(r => entry.roles.includes(r))
  if (overlap.length) problems.push(`${where}: ${overlap.join(', ')} is both allowed and refused`)
  if (new Set(refused).size !== refused.length) problems.push(`${where}: a role is in more than one refusedFor group`)
  entry.refusedFor.forEach((group, i) => {
    if (group.steps[0].action !== 'goto') problems.push(`${where}: refusedFor group ${i + 1} must start with a goto`)
    if (!hasPositiveCheck(group.steps)) problems.push(`${where}: refusedFor group ${i + 1} needs at least one positive expect`)
  })
  for (const { phase, steps } of entrySequences(entry)) problems.push(...sequenceProblems(steps, `${where} ${phase}`))
  return problems
}

export interface LoadedEntries {
  entries: Entry[]
  problems: string[]
}

export const FEATURES_DIR = join(__dirname, 'features')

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
    const found = entryProblems(parsed.data, file)
    if (found.length) problems.push(...found)
    else entries.push(parsed.data)
  }
  const names = entries.map(e => e.name)
  for (const name of names.filter((n, i) => names.indexOf(n) !== i)) problems.push(`${name}: defined twice`)
  return { entries, problems }
}

/** The roles an entry runs as: its own roles and those it must refuse. */
export function entryRoles(entry: Entry): Role[] {
  return [...entry.roles, ...entry.refusedFor.flatMap(g => g.roles)]
}
