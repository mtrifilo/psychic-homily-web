import { z } from 'zod'

/**
 * Steps are data. A step list is a JSON array; each step is an object whose
 * `action` names what it does. Objects are strict: an unknown or misspelt key
 * is a validation error, never a silently ignored option, because an ignored
 * option is how a check passes without checking anything.
 */

export const ROLES = ['visitor', 'user', 'admin'] as const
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
export type AriaRole = (typeof ARIA_ROLES)[number]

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

const TextSchema = z.string().min(1).max(500)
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
export const TargetSchema: z.ZodType<TargetSpec> = z.lazy(() =>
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

const ExpectSchema = z.discriminatedUnion('check', [
  z.strictObject({ action: z.literal('expect'), check: z.literal('visible'), target: TargetSchema, ...timeout }),
  z.strictObject({ action: z.literal('expect'), check: z.literal('absent'), target: TargetSchema, ...timeout }),
  z
    .strictObject({
      action: z.literal('expect'),
      check: z.literal('text'),
      target: TargetSchema,
      equals: z.string().optional(),
      contains: TextSchema.optional(),
      matches: PatternSchema.optional(),
      ...timeout,
    })
    .refine(s => [s.equals, s.contains, s.matches].filter(v => v !== undefined).length === 1, {
      message: 'a text check needs exactly one of equals, contains, matches',
    }),
  z
    .strictObject({
      action: z.literal('expect'),
      check: z.literal('attribute'),
      target: TargetSchema,
      name: z.string().regex(/^[a-z][a-z0-9-]*$/),
      equals: z.string().optional(),
      matches: PatternSchema.optional(),
      missing: z.literal(true).optional(),
      ...timeout,
    })
    .refine(s => [s.equals, s.matches, s.missing].filter(v => v !== undefined).length === 1, {
      message: 'an attribute check needs exactly one of equals, matches, missing',
    }),
  z.strictObject({ action: z.literal('expect'), check: z.literal('focused'), target: TargetSchema, ...timeout }),
  z
    .strictObject({
      action: z.literal('expect'),
      check: z.literal('url'),
      path: z.string().startsWith('/').optional(),
      pathMatches: PatternSchema.optional(),
      hash: z.string().optional(),
      hashMatches: PatternSchema.optional(),
      ...timeout,
    })
    .refine(s => [s.path, s.pathMatches, s.hash, s.hashMatches].some(v => v !== undefined), {
      message: 'a url check needs at least one of path, pathMatches, hash, hashMatches',
    })
    .refine(s => !(s.path !== undefined && s.pathMatches !== undefined) && !(s.hash !== undefined && s.hashMatches !== undefined), {
      message: 'use path or pathMatches (and hash or hashMatches), not both',
    }),
  z
    .strictObject({
      action: z.literal('expect'),
      check: z.literal('count'),
      target: TargetSchema,
      equals: z.number().int().min(0).optional(),
      min: z.number().int().min(0).optional(),
      max: z.number().int().min(0).optional(),
      ...timeout,
    })
    .refine(s => s.equals !== undefined || s.min !== undefined || s.max !== undefined, {
      message: 'a count check needs equals, min or max',
    })
    .refine(s => s.equals === undefined || (s.min === undefined && s.max === undefined), {
      message: 'use equals, or min and max, not both',
    }),
  z
    .strictObject({
      action: z.literal('expect'),
      check: z.literal('scroll'),
      equalsSaved: NameSchema.optional(),
      y: z.number().int().min(0).optional(),
      tolerance: z.number().int().min(0).max(200).optional(),
      ...timeout,
    })
    .refine(s => (s.equalsSaved === undefined) !== (s.y === undefined), {
      message: 'a scroll check needs exactly one of equalsSaved, y',
    }),
])

// A site path on the target. "//host" and "/\host" parse to another host;
// resolvePath refuses them again at run time.
const SitePathSchema = z
  .string()
  .startsWith('/')
  .max(500)
  .refine(p => !p.startsWith('//') && !p.includes('\\'), 'a path must stay on the target: no leading "//" and no backslash')

export const StepSchema = z.discriminatedUnion('action', [
  z.strictObject({ action: z.literal('goto'), path: SitePathSchema, ...timeout }),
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
  z.strictObject({ action: z.literal('screenshot'), name: NameSchema, ...timeout }),
  ExpectSchema,
])

export type Step = z.infer<typeof StepSchema>
export type ExpectStep = Extract<Step, { action: 'expect' }>

export const StepListSchema = z.array(StepSchema).min(1).max(200)

/** A check that can pass on a page where nothing the author meant is there. */
export function isNegativeCheck(step: ExpectStep): boolean {
  if (step.check === 'absent') return true
  if (step.check === 'count') {
    if (step.equals !== undefined) return step.equals === 0
    return (step.min ?? 0) === 0
  }
  return false
}

const RESETS = new Set(['goto', 'back', 'forward'])

/**
 * Rules a schema cannot express, for one sequence of steps:
 *  - a negative check (absent, a count that may be 0) needs a positive check
 *    earlier in the same page state, so a mistyped target or a page that
 *    never loaded cannot make it pass;
 *  - a scroll check against a saved value needs that value saved earlier;
 *  - screenshot names are unique.
 * `saved` carries names saved by an earlier sequence of the same run.
 */
export function sequenceProblems(steps: readonly Step[], where: string, saved: ReadonlySet<string> = new Set()): string[] {
  const problems: string[] = []
  const names = new Set<string>()
  const savedHere = new Set(saved)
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
    if (isNegativeCheck(step)) {
      if (!positiveSinceReset) problems.push(`${at}: a ${step.check} check needs a positive check before it on the same page, or it passes on a page that never loaded`)
    } else {
      positiveSinceReset = true
    }
    if (step.check === 'scroll' && step.equalsSaved !== undefined && !savedHere.has(step.equalsSaved)) {
      problems.push(`${at}: scroll value ${step.equalsSaved} is never saved before this check`)
    }
  })
  return problems
}

export function hasPositiveCheck(steps: readonly Step[]): boolean {
  return steps.some(s => s.action === 'expect' && !isNegativeCheck(s))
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
      return `goto ${step.path}`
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
