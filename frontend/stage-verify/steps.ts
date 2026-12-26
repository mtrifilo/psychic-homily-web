import { z } from 'zod'
import { sitePathProblem } from './targets'

/**
 * Steps are data. A step list is a JSON array; each step is an object whose
 * `action` names what it does. Objects are strict: an unknown or misspelt key
 * is a validation error, never a silently ignored option, because an ignored
 * option is how a check passes without checking anything.
 */

export const ROLES = ['visitor', 'user', 'admin', 'user2', 'unverified'] as const
export type Role = (typeof ROLES)[number]
export const RoleSchema = z.enum(ROLES)

// The roles Playwright's getByRole accepts. A misspelt role is caught by
// `validate` instead of at run time on stage.
const ARIA_ROLES = [
  'alert', 'alertdialog', 'application', 'article', 'banner', 'blockquote', 'button', 'caption', 'cell',
  'checkbox', 'code', 'columnheader', 'combobox', 'complementary', 'contentinfo', 'definition', 'deletion',
  'dialog', 'directory', 'document', 'emphasis', 'feed', 'figure', 'form', 'generic', 'grid', 'gridcell',
  'group', 'heading', 'img', 'insertion', 'link', 'list', 'listbox', 'listitem', 'log', 'main', 'marquee',
  'math', 'meter', 'menu', 'menubar', 'menuitem', 'menuitemcheckbox', 'menuitemradio', 'navigation', 'none',
  'note', 'option', 'paragraph', 'presentation', 'progressbar', 'radio', 'radiogroup', 'region', 'row',
  'rowgroup', 'rowheader', 'scrollbar', 'search', 'searchbox', 'separator', 'slider', 'spinbutton', 'status',
  'strong', 'subscript', 'superscript', 'switch', 'tab', 'table', 'tablist', 'tabpanel', 'term', 'textbox',
  'time', 'timer', 'toolbar', 'tooltip', 'tree', 'treegrid', 'treeitem',
] as const
type AriaRole = (typeof ARIA_ROLES)[number]

/** A name for a screenshot or a saved value; it becomes part of a file name. */
const NameSchema = z.string().regex(/^[a-z0-9][a-z0-9-]{0,40}$/, 'use lower-case letters, digits and "-"')

/**
 * A regular expression in a step. It must compile and must not match the
 * empty string: a pattern such as ".*" matches anything and checks nothing.
 */
const PatternSchema = z
  .string()
  .min(1)
  .max(300)
  .superRefine((source, ctx) => {
    let re: RegExp
    try {
      re = new RegExp(source)
    } catch {
      ctx.addIssue({ code: 'custom', message: `not a valid regular expression: ${source}` })
      return
    }
    if (re.test('')) ctx.addIssue({ code: 'custom', message: `pattern ${source} matches the empty string, so it checks nothing` })
  })

// Playwright collapses whitespace, so text with no visible character matches
// almost anything.
const TextSchema = z.string().max(500).regex(/\S/, 'needs at least one visible character')
const TimeoutSchema = z.number().int().min(100).max(60_000)

export interface TargetSpec {
  role?: AriaRole
  name?: string
  nameMatches?: string
  exact?: boolean
  text?: string
  textMatches?: string
  label?: string
  testId?: string
  css?: string
  within?: TargetSpec
  has?: TargetSpec
  nth?: number
}

const BASE_KEYS = ['role', 'text', 'textMatches', 'label', 'testId', 'css'] as const

/**
 * Which element a step means. Exactly one base selector (role, text,
 * textMatches, label, testId or css); `name`/`nameMatches` narrow a role;
 * `within` scopes to inside another target, `has` keeps only elements that
 * contain one, and `nth` picks one of several matches (0 is the first).
 */
const TargetSchema: z.ZodType<TargetSpec> = z.lazy(() =>
  z
    .strictObject({
      role: z.enum(ARIA_ROLES).optional(),
      name: TextSchema.optional(),
      nameMatches: PatternSchema.optional(),
      exact: z.boolean().optional(),
      text: TextSchema.optional(),
      textMatches: PatternSchema.optional(),
      label: TextSchema.optional(),
      testId: TextSchema.optional(),
      css: TextSchema.optional(),
      within: TargetSchema.optional(),
      has: TargetSchema.optional(),
      nth: z.number().int().min(0).max(500).optional(),
    })
    .superRefine((t, ctx) => {
      const bases = BASE_KEYS.filter(k => t[k] !== undefined)
      if (bases.length !== 1) {
        ctx.addIssue({ code: 'custom', message: `a target needs exactly one of ${BASE_KEYS.join(', ')}; got ${bases.join(', ') || 'none'}` })
      }
      if ((t.name !== undefined || t.nameMatches !== undefined) && t.role === undefined) {
        ctx.addIssue({ code: 'custom', message: 'name and nameMatches narrow a role; add role' })
      }
      if (t.name !== undefined && t.nameMatches !== undefined) {
        ctx.addIssue({ code: 'custom', message: 'use name or nameMatches, not both' })
      }
      if (t.exact !== undefined && t.name === undefined && t.text === undefined && t.label === undefined) {
        ctx.addIssue({ code: 'custom', message: 'exact applies to name, text or label' })
      }
    })
)

const timeout = { timeoutMs: TimeoutSchema.optional() }
const expectBase = { action: z.literal('expect'), ...timeout }

const ExpectSchema = z.discriminatedUnion('check', [
  z.strictObject({ ...expectBase, check: z.literal('visible'), target: TargetSchema }),
  z.strictObject({ ...expectBase, check: z.literal('absent'), target: TargetSchema }),
  z.strictObject({ ...expectBase, check: z.literal('noPageErrors') }),
  z
    .strictObject({
      ...expectBase,
      check: z.literal('text'),
      target: TargetSchema,
      equals: TextSchema.optional(),
      contains: TextSchema.optional(),
      matches: PatternSchema.optional(),
    })
    .refine(s => [s.equals, s.contains, s.matches].filter(v => v !== undefined).length === 1, {
      message: 'a text check needs exactly one of equals, contains, matches',
    }),
  z
    .strictObject({
      ...expectBase,
      check: z.literal('attribute'),
      target: TargetSchema,
      name: z.string().regex(/^[a-z][a-z0-9-]*$/),
      equals: z.string().optional(),
      matches: PatternSchema.optional(),
      missing: z.literal(true).optional(),
    })
    .refine(s => [s.equals, s.matches, s.missing].filter(v => v !== undefined).length === 1, {
      message: 'an attribute check needs exactly one of equals, matches, missing',
    }),
  z.strictObject({ ...expectBase, check: z.literal('focused'), target: TargetSchema }),
  z
    .strictObject({
      ...expectBase,
      check: z.literal('url'),
      path: z.string().startsWith('/').optional(),
      pathMatches: PatternSchema.optional(),
      hash: z.string().optional(),
      hashMatches: PatternSchema.optional(),
    })
    .refine(s => [s.path, s.pathMatches, s.hash, s.hashMatches].some(v => v !== undefined), {
      message: 'a url check needs at least one of path, pathMatches, hash, hashMatches',
    })
    .refine(s => !(s.path !== undefined && s.pathMatches !== undefined) && !(s.hash !== undefined && s.hashMatches !== undefined), {
      message: 'use path or pathMatches (and hash or hashMatches), not both',
    }),
  z
    .strictObject({
      ...expectBase,
      check: z.literal('count'),
      target: TargetSchema,
      equals: z.number().int().min(0).optional(),
      min: z.number().int().min(0).optional(),
      max: z.number().int().min(0).optional(),
    })
    .refine(s => s.equals !== undefined || s.min !== undefined || s.max !== undefined, {
      message: 'a count check needs equals, min or max',
    })
    .refine(s => s.equals === undefined || (s.min === undefined && s.max === undefined), {
      message: 'use equals, or min and max, not both',
    }),
  z
    .strictObject({
      ...expectBase,
      check: z.literal('scroll'),
      equalsSaved: NameSchema.optional(),
      y: z.number().int().min(0).optional(),
      tolerance: z.number().int().min(0).max(200).optional(),
    })
    .refine(s => (s.equalsSaved === undefined) !== (s.y === undefined), {
      message: 'a scroll check needs exactly one of equalsSaved, y',
    }),
])

const SitePathSchema = z
  .string()
  .max(500)
  .superRefine((path, ctx) => {
    const problem = sitePathProblem(path)
    if (problem) ctx.addIssue({ code: 'custom', message: problem })
  })

// The driver names these itself (the screenshot after the last step, and the
// one where an action failed), so a step may not.
const ScreenshotNameSchema = NameSchema.refine(n => n !== 'end' && !n.startsWith('failed-step-'), 'end and failed-step-N are the driver\'s own screenshot names')

export const StepSchema = z.discriminatedUnion('action', [
  // `status` is for a page whose right answer is 404: the step then fails on
  // any other status, and the run accepts that one document.
  z.strictObject({ action: z.literal('goto'), path: SitePathSchema, status: z.literal(404).optional(), ...timeout }),
  z.strictObject({ action: z.literal('click'), target: TargetSchema, ...timeout }),
  z.strictObject({ action: z.literal('type'), target: TargetSchema, text: z.string().max(500), ...timeout }),
  z.strictObject({
    action: z.literal('press'),
    key: z.string().regex(/^[A-Za-z0-9+]{1,40}$/, 'a key such as Escape, Enter, ArrowDown or Shift+Tab'),
    target: TargetSchema.optional(),
    ...timeout,
  }),
  z.strictObject({ action: z.literal('waitForText'), text: TextSchema, ...timeout }),
  z.strictObject({ action: z.literal('back'), ...timeout }),
  z.strictObject({ action: z.literal('forward'), ...timeout }),
  z
    .strictObject({
      action: z.literal('scroll'),
      to: z.enum(['top', 'bottom']).optional(),
      y: z.number().int().min(0).optional(),
      target: TargetSchema.optional(),
      ...timeout,
    })
    .refine(s => [s.to, s.y, s.target].filter(v => v !== undefined).length === 1, {
      message: 'a scroll step needs exactly one of to, y, target',
    }),
  z.strictObject({ action: z.literal('saveScroll'), as: NameSchema }),
  z.strictObject({ action: z.literal('wait'), ms: z.number().int().min(50).max(10_000) }),
  z.strictObject({ action: z.literal('screenshot'), name: ScreenshotNameSchema, ...timeout }),
  ExpectSchema,
])

export type Step = z.infer<typeof StepSchema>
export type ExpectStep = Extract<Step, { action: 'expect' }>

export const StepListSchema = z.array(StepSchema).min(1).max(200)

/**
 * What a check proves about the page:
 *  - positive: an element the author meant is there (visible, text,
 *    attribute, focused, a count that needs a match);
 *  - negative: something is absent (absent, noPageErrors, a count that may be
 *    0), which a blank page also satisfies;
 *  - neutral: the URL or the scroll position, which hold the moment a
 *    navigation starts, before any content renders.
 */
export function checkKind(step: ExpectStep): 'positive' | 'negative' | 'neutral' {
  switch (step.check) {
    case 'absent':
    case 'noPageErrors':
      return 'negative'
    case 'count':
      if (step.equals !== undefined) return step.equals === 0 ? 'negative' : 'positive'
      return (step.min ?? 0) === 0 ? 'negative' : 'positive'
    case 'url':
    case 'scroll':
      return 'neutral'
    default:
      return 'positive'
  }
}

// Steps after which the page may show something else, so an earlier positive
// check no longer vouches for it.
const RESETS = new Set(['goto', 'back', 'forward', 'click', 'press', 'type'])

/**
 * Rules a schema cannot express, for one sequence of steps:
 *  - a negative check needs a positive check earlier in the same page state
 *    (since the last goto, back, forward, click, press or type), so a
 *    mistyped target or a page that never loaded cannot make it pass;
 *  - a scroll check against a saved value needs that value saved earlier;
 *  - screenshot names are unique.
 */
export function sequenceProblems(steps: readonly Step[], where: string): string[] {
  const problems: string[] = []
  const names = new Set<string>()
  const savedHere = new Set<string>()
  let positiveSinceReset = false
  steps.forEach((step, i) => {
    const at = `${where} step ${i + 1}`
    if (RESETS.has(step.action)) positiveSinceReset = false
    if (step.action === 'saveScroll') savedHere.add(step.as)
    if (step.action === 'screenshot') {
      if (names.has(step.name)) problems.push(`${at}: screenshot name ${step.name} is used twice`)
      names.add(step.name)
    }
    if (step.action !== 'expect') return
    const kind = checkKind(step)
    if (kind === 'negative' && !positiveSinceReset) {
      problems.push(`${at}: a ${step.check} check needs a positive check (an element that is there) before it on the same page, or it passes on a page that never loaded`)
    }
    if (kind === 'positive') positiveSinceReset = true
    if (step.check === 'scroll' && step.equalsSaved !== undefined && !savedHere.has(step.equalsSaved)) {
      problems.push(`${at}: scroll value ${step.equalsSaved} is never saved before this check`)
    }
  })
  return problems
}

export function hasPositiveCheck(steps: readonly Step[]): boolean {
  return steps.some(s => s.action === 'expect' && checkKind(s) === 'positive')
}

/** Formats zod issues as "path: message" lines. */
export function formatIssues(error: z.ZodError, where: string): string[] {
  return error.issues.map(issue => `${where}${issue.path.length ? ' ' + issue.path.join('.') : ''}: ${issue.message}`)
}

export function parseStepList(value: unknown, where: string): { steps?: Step[]; problems: string[] } {
  const result = StepListSchema.safeParse(value)
  if (!result.success) return { problems: formatIssues(result.error, where) }
  const problems = sequenceProblems(result.data, where)
  return problems.length ? { problems } : { steps: result.data, problems: [] }
}

function describeTarget(t: TargetSpec): string {
  const parts: string[] = []
  if (t.within) parts.push(`within(${describeTarget(t.within)})`)
  if (t.role) parts.push(`role=${t.role}`)
  if (t.name !== undefined) parts.push(`name=${JSON.stringify(t.name)}`)
  if (t.nameMatches !== undefined) parts.push(`name~/${t.nameMatches}/`)
  if (t.text !== undefined) parts.push(`text=${JSON.stringify(t.text)}`)
  if (t.textMatches !== undefined) parts.push(`text~/${t.textMatches}/`)
  if (t.label !== undefined) parts.push(`label=${JSON.stringify(t.label)}`)
  if (t.testId !== undefined) parts.push(`testId=${JSON.stringify(t.testId)}`)
  if (t.css !== undefined) parts.push(`css=${JSON.stringify(t.css)}`)
  if (t.has) parts.push(`has(${describeTarget(t.has)})`)
  if (t.nth !== undefined) parts.push(`nth=${t.nth}`)
  return parts.join(' ')
}

/** A one-line description of a step for the facts file and the summary. */
export function describeStep(step: Step): string {
  switch (step.action) {
    case 'goto':
      return `goto ${step.path}${step.status ? ` expecting ${step.status}` : ''}`
    case 'click':
    case 'type':
      return `${step.action} ${describeTarget(step.target)}`
    case 'press':
      return `press ${step.key}${step.target ? ' on ' + describeTarget(step.target) : ''}`
    case 'waitForText':
      return `waitForText ${JSON.stringify(step.text)}`
    case 'back':
    case 'forward':
      return step.action
    case 'scroll':
      return `scroll ${step.to ?? (step.y !== undefined ? 'y=' + step.y : describeTarget(step.target!))}`
    case 'saveScroll':
      return `saveScroll as ${step.as}`
    case 'wait':
      return `wait ${step.ms}ms`
    case 'screenshot':
      return `screenshot ${step.name}`
    case 'expect': {
      const { check } = step
      if (check === 'noPageErrors') return 'expect noPageErrors'
      if (check === 'url') {
        const want = [
          step.path !== undefined && `path=${step.path}`,
          step.pathMatches !== undefined && `path~/${step.pathMatches}/`,
          step.hash !== undefined && `hash=${JSON.stringify(step.hash)}`,
          step.hashMatches !== undefined && `hash~/${step.hashMatches}/`,
        ].filter(Boolean)
        return `expect url ${want.join(' ')}`
      }
      if (check === 'scroll') return `expect scroll ${step.equalsSaved !== undefined ? '= saved ' + step.equalsSaved : 'y=' + step.y}`
      const target = describeTarget(step.target)
      if (check === 'text') {
        const want = step.equals !== undefined ? `= ${JSON.stringify(step.equals)}` : step.contains !== undefined ? `contains ${JSON.stringify(step.contains)}` : `~/${step.matches}/`
        return `expect text of ${target} ${want}`
      }
      if (check === 'attribute') {
        const want = step.missing ? 'missing' : step.equals !== undefined ? `= ${JSON.stringify(step.equals)}` : `~/${step.matches}/`
        return `expect ${step.name} of ${target} ${want}`
      }
      if (check === 'count') {
        const want = step.equals !== undefined ? `= ${step.equals}` : [step.min !== undefined && `>= ${step.min}`, step.max !== undefined && `<= ${step.max}`].filter(Boolean).join(' ')
        return `expect count of ${target} ${want}`
      }
      return `expect ${check} ${target}`
    }
  }
}
